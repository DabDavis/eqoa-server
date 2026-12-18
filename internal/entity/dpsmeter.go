package entity

import (
	"encoding/binary"
	"log"
	"slices"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// dpsmeter.go — a damage meter (the owner, 2026-11-10: "lets add dps meters,
// will work solo, group, raid"): who in a player's group did how much damage in
// the fight under way, and how fast, for a client that draws one
// (eqoa-rust-client-vanilla's DPS Meter; claude-notes/dps-meter-20261110.md).
// CLIENT has no meter, so it is offered as the number tags are
// (handlers/dpsmeter.go): OpcodeDPSMeterOffer once the player is in the world, a
// client that draws one answers OpcodeDPSMeterAnswer 1, and from then on it is
// sent OpcodeDPSMeterData (protocol/opcodes.go has the layout). A PS2 ignores the
// offer and is sent nothing; its player's damage still counts on the meters of
// its group's others.
//
// What counts is what the player is told it did, at the figure told: each 0x00DB
// of damage the server sends a player of its own or its pet's making
// (sendDamageIndication: a negative amount of a tagged numberKind, numbertags.go's
// table: a swing or a bow's shot, a spell's or an ability's hit, an area's
// others, a thrown potion, a damage over time's tick, a damage shield's answer, a
// proc's hit; its pet's the same, charmed or summoned), counted once, for the
// player the figure is told to, the pet's share kept apart within it. So a
// training dummy's hits count (the place a meter is wanted most), and so does a
// duel's or a PvP fight's damage on another player (halved as told). Heals do
// not, nor a figure on the player itself, nor one on its own pet (an alchemist's
// Destroy Contraption: friendlyFigureLocked), nor any figure another made (a
// creature's, the sun's, a price paid: all untagged). What is done and NOT told
// counts all the same, as told it would (dpsUntoldLocked, since 2026-12-18):
// a figure is told only to a client that holds its target, so a creature past
// the view's channel slots (a big pull, an area spell's others), a pet's or a
// merc's fight out of its owner's view, a damage over time ticking on with its
// caster's session gone, each counted nothing before; and the necromancer's
// zombie, mummy and spectre fight untold, as the reference server's did
// (petrotation.go), their hits counted as the pet's share (petLandHitLocked).
//
// The scope is the group as the server holds it at each figure, and the fight
// is the group's (the owner, 2026-11-11: "[a player] came in the raid late and
// the dps meter was not the same as other players. we should sync it up per
// group and raid"): one fight per group, a raid group's too (Group.dps), and
// alone the player's own (Player.dpsSolo). A figure counts on its maker's group's
// fight (counted whatever its members' clients draw), and every member's meter
// is shown that same fight: the same number, length, lines and whole, each
// receiver's own line flagged. So a member who joins mid-fight is shown the
// group's fight under way at once, every line from its first figure; one who
// leaves counts no more on it, its line kept, marked, until the fight ends, and
// its own meter's view of it ends there (one last message, over: its client keeps
// it as the last fight) and goes on to its own fight (alone, or its new group's)
// at its next figure. A group formed or disbanded mid-fight is the same: its
// members' views of the fights they were shown end, and the new scope's fight
// starts at its next figure. A fight starts at the first figure counted on it and
// ends DPSMeterIdle after the last, longer than anything that keeps a fight going
// leaves quiet (a damage over time's six-second tick, effectTick; a round of six
// seconds; a long cast), or, while any member of the group (or its pet) is still
// on a living creature's hate list (dpsEngagedLocked), DPSMeterHeld after it: a
// boss fight's quiet stretch is the same fight. A reset is the client's own: it
// drops the fight under way from its view only (nothing more is sent of it to
// that client; the group's others go on being shown it) and it is shown the
// group's next fight; alone, the fight is its own and ends there.
// Its length is from its first figure to its latest, so a fight's quiet end adds
// nothing, and the client divides each line's damage by it (at least a second):
// every line over the same span, so DPS ranks as damage does and a healer's one
// strike is no burst. Every member of the group in the world has a line, of no
// damage too; at most DPSMeterLinesMost are sent, the most damage first, the
// receiver's own always among them, with the count of all and their whole.
// Nothing is kept over a restart but the client's answer (keep.go): a fight on
// then ends there, and the next figure starts another.
//
// Layout 2 (since 2026-11-25, Heirloom petition 3030) adds each line's healing,
// what its heals restored, and the power it gave others (dpsheal.go), counted on
// the same fight: neither starts a fight nor lengthens one.

// DPSMeterLinesMost is the most lines a message carries: a raid's top, the
// receiver's own taking the last place when it is not among them. With names of
// at most dpsNameBytes the body stays under a message (protocol.DefaultMessageSize).
const DPSMeterLinesMost = 24

// DPSMeterIdle is how long a fight goes on with no damage in its group before it
// ends: past a damage over time's tick (effectTick, six seconds), a round of six
// seconds and a long cast with room to spare, and well short of the next pull.
const DPSMeterIdle = 10 * time.Second

// DPSMeterHeld is how long a fight goes on with no damage in its group while the
// group is still in it: a living creature has one of its members (or a member's
// pet) on its hate list (groupsInCombatLocked; alone, the player or its pet). A
// boss fight's quiet stretch (the caster dead, the tanks only taunting: Lord
// Nagafen, 2026-11-11, 11 s and 16 s of no damage while he fought on) is the same
// fight; a creature holding hate on a group that left it does not keep the fight
// open past this.
const DPSMeterHeld = 60 * time.Second

// dpsMeterEvery is the least time between two messages of a fight under way: a
// raid's meter changes at every hit, and its client is told a second's worth at a
// time. A fight's end is told at once.
const dpsMeterEvery = time.Second

// dpsMeterTicks is how often the system looks: half a second.
const dpsMeterTicks = 5

// dpsMeterLayout is OpcodeDPSMeterData's first layout, damage alone: every
// client that asked before 2026-11-25 reads it.
const dpsMeterLayout = 1

// DPSMeterLayoutNewest is the newest layout the server writes, the one its
// offer names. Layout 4 includes mercenary contributions on each player's
// row so the client can show or hide them without losing the split to paging.
// Layout 5 (Heirloom petition 3136) is layout 4 with each merc's own figures
// after the rows, for a client that shows each merc as a row of its own.
// Layout 6 (Heirloom petition 3397) is layout 5 with the damage each line took
// (dpstaken.go) and a merc row for every merc out in the group, none of
// anything too.
const DPSMeterLayoutNewest = 6

// dpsMeterLayoutMercRows is the first layout with each merc's figures after
// layout 4's rows (encodeDPSMeterBody).
const dpsMeterLayoutMercRows = 5

// dpsMeterLayoutTaken is the first layout with the damage each line took
// (dpstaken.go) and a merc row for every merc out (dpsIdleMercRows).
const dpsMeterLayoutTaken = 6

// dpsNameBytes is the most bytes of a name sent, as a roster's (writeName8).
const dpsNameBytes = 23

// dpsMeterNow is the meter's clock, a test's own.
var dpsMeterNow = time.Now

// dpsLine is one maker's damage in a fight: its name and class as they were
// when it first counted (it may leave the world before the fight ends), its
// damage and its pet's share of it; and (layout 2) its healing, what its heals
// restored (healPet its pet's and merc's share of it), and the power it gave
// others (dpsheal.go).
type dpsLine struct {
	name    string
	class   int
	damage  int64
	pet     int64
	heal    int64
	healPet int64
	power   int64
	// Mercenary contributions to damage, healing and power, in dpsWhat order.
	merc [3]int64
	// taken: the damage it took (dpstaken.go), takenMerc its mercs' share of it
	taken     int64
	takenMerc int64
}

// dpsFight is one fight of a group (a raid group's too) or of a player alone:
// its number, under way (live) from its first figure to its latest, and each
// maker's line. group: the group it is of, when it is one's (it may have been
// disbanded since); solo: else the player.
type dpsFight struct {
	number      uint32
	live        bool
	start, last time.Time
	lines       map[EntityID]*dpsLine
	group       *Group
	solo        *Player
	// mercs is each merc's own line (dpsmerc.go), its counts its owner's
	// line's too
	mercs map[EntityID]*dpsMercLine
}

// dpsMeter is a client's meter: the fight it is shown (view, its player's
// group's or its own), the number of that fight told and not yet told over
// (shown), the number of a fight the client reset (dropped: nothing more of it is
// sent), and what it was last sent of its view (due: send at the next pass, just
// asked).
type dpsMeter struct {
	// layout: the data's layout the client answered (1, damage alone; 2,
	// healing and power too; 3, separate mercs; 4, per-player mercenary shares)
	layout  uint8
	view    *dpsFight
	shown   uint32
	dropped uint32
	sent    string
	sentAt  time.Time
	due     bool
}

// SetDPSMeter makes sess's player's client be sent the meter (on), in layout 1,
// or stop (off): SetDPSMeterLayout's 1 or 0.
func (w *World) SetDPSMeter(sess *session.Session, on bool) bool {
	layout := uint8(0)
	if on {
		layout = dpsMeterLayout
	}
	return w.SetDPSMeterLayout(sess, layout)
}

// SetDPSMeterLayout makes sess's player's client be sent the meter in layout
// (1 damage alone, 2 healing and power too; one past the newest is the
// newest), or stop (0, its fight forgotten); on, a fight under way goes out at
// the next pass. False when sess has no player.
func (w *World) SetDPSMeterLayout(sess *session.Session, layout uint8) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	layout = min(layout, DPSMeterLayoutNewest)
	switch {
	case layout == 0:
		p.dps = nil
	case p.dps == nil:
		p.dps = &dpsMeter{layout: layout}
	default:
		p.dps.layout = layout
		p.dps.sent, p.dps.due = "", true
	}
	return true
}

// DPSMeterLayout is the layout sess's player's client is sent the meter in, 0
// when it asked for none.
func (w *World) DPSMeterLayout(sess *session.Session) uint8 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if p := w.sessionPlayerLocked(sess); p != nil && p.dps != nil {
		return max(p.dps.layout, dpsMeterLayout)
	}
	return 0
}

// DPSMeter is whether sess's player's client asked for a damage meter.
func (w *World) DPSMeter(sess *session.Session) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	return p != nil && p.dps != nil
}

// ResetDPSMeter drops the fight under way from sess's player's meter: nothing
// more is sent of it to that client, and it is shown its group's next fight. The
// group's other members' meters go on with it; a player alone's fight is its own
// and ends there, so its next figure starts another under another number. False
// when sess has no player or its client never asked for a meter.
func (w *World) ResetDPSMeter(sess *session.Session) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.dps == nil {
		return false
	}
	m := p.dps
	if f := *w.dpsScopeLocked(p); f != nil && f.live {
		if f.group == nil {
			f.live, f.lines = false, nil // the system drops it from dpsLive
		} else {
			m.dropped = f.number
		}
	}
	m.shown, m.sent, m.due = 0, "", false
	return true
}

// dpsScopeLocked is where p's fight is kept: its group's (a raid group's too)
// when it is in one, else its own. Must be called with the lock held.
func (w *World) dpsScopeLocked(p *Player) **dpsFight {
	if g := w.groups[p.GroupID]; p.GroupID != 0 && g != nil {
		return &g.dps
	}
	return &p.dpsSolo
}

// dpsMembersLocked is who a fight is of now, in the world or not: its group's
// members while the group stands, its player alone's, and the makers of its lines
// for a group disbanded since. Must be called with the lock held.
func (w *World) dpsMembersLocked(f *dpsFight) []EntityID {
	switch {
	case f.group != nil && w.groups[f.group.ID] == f.group:
		return f.group.Members
	case f.group == nil && f.solo != nil:
		return []EntityID{f.solo.ServerID}
	}
	out := make([]EntityID, 0, len(f.lines))
	for id := range f.lines {
		out = append(out, id)
	}
	return out
}

// dpsFigureLocked counts n of damage told to sess's player as kind's
// (sendDamageIndication) on target, the id sess's client knows it by: one that
// hurts something of the player's own (friendlyFigureLocked) does not count.
// Must be called with the lock held.
func (w *World) dpsFigureLocked(sess *session.Session, n int, kind numberKind, target uint32) {
	p := w.sessionPlayerLocked(sess)
	if p == nil || n <= 0 || w.friendlyFigureLocked(sess, p, target) {
		return
	}
	w.dpsAddByLocked(p, dpsDamage, n, kind, w.dpsFigureMercLocked(p, kind), dpsMeterNow())
}

// dpsUntoldLocked counts a figure of amount on target (an entity id) that
// maker made, as kind, and that no client of maker's was told: its session is
// gone, or its client does not hold target (a creature past its view's
// channel slots in a big pull, an area spell's others out there, a pet or a
// merc fighting out of its owner's sight, a damage over time ticking on a
// creature it left behind). The meter counts what was done, not what was
// shown (the owner, 2026-12-18: the meter "is not catching everything
// accurately"), so each place that tells maker a figure only when its client
// holds the target counts it here when it does not: once either way, as
// sendDamageIndication would have counted it told. Damage (amount < 0) counts
// as dpsFigureLocked's, never on maker itself nor on its own pet or merc
// (friendlyFigureLocked); a heal (amount > 0) as dpsHealFigureLocked's, at
// most the heal's worth (dpsWorthLocked). A caster that is a merc's body
// counts for the merc's owner as its merc's. A figure of no kind counts
// nothing, as told. Must be called with the lock held.
func (w *World) dpsUntoldLocked(maker *Player, target EntityID, amount int, kind numberKind) {
	if maker == nil || amount == 0 || !kind.tagged() {
		return
	}
	merc := EntityID(0)
	if owner, ok := w.dpsMercBodyLocked(maker); ok {
		merc, kind = maker.ServerID, kind.byMerc()
		maker = owner
	} else {
		merc = w.dpsFigureMercLocked(maker, kind)
	}
	if amount > 0 {
		w.dpsHealCountLocked(maker, amount, kind, merc)
		return
	}
	if target == maker.ServerID || merc == target {
		return
	}
	if n := w.NPCs[target]; n != nil && n.Owner != 0 && n.Owner == maker.ServerID {
		return // its own pet's or merc's hurt (friendlyFigureLocked)
	}
	w.dpsAddByLocked(maker, dpsDamage, -amount, kind, merc, dpsMeterNow())
}

// friendlyFigureLocked is whether a figure on target (the id sess's client knows
// it by) hurts the player itself or its own pet: the alchemist's Destroy
// Contraption, -20000 on its own contraption (landOnPetLocked), is no damage a
// meter counts. Must be called with the lock held.
func (w *World) friendlyFigureLocked(sess *session.Session, p *Player, target uint32) bool {
	if target == sess.PlayerObjectID() {
		return true
	}
	vs, ok := sess.VisibilityState().(*VisibilityState)
	if !ok || vs == nil {
		return false
	}
	for i, id := range vs.ChannelObjectID {
		if id == target && i < len(vs.ChannelEntity) {
			npc := w.NPCs[vs.ChannelEntity[i]]
			return npc != nil && npc.Owner != 0 && npc.Owner == p.ServerID
		}
	}
	return false
}

// dpsCountLocked counts n of maker's damage (byPet: its pet's) at now on the
// fight of maker's group as it is at this figure (alone, maker's own): one with
// no fight under way starts one, under a number no other fight of this process
// had. Every member's meter is shown that fight. Must be called with the lock
// held.
func (w *World) dpsCountLocked(maker *Player, n int, byPet bool, now time.Time) {
	w.dpsAddLocked(maker, dpsDamage, n, byPet, now)
}

// dpsWhat is which of a line's figures a count adds to.
type dpsWhat uint8

const (
	dpsDamage dpsWhat = iota
	dpsHeal
	dpsPower
	// dpsTaken: damage taken (dpstaken.go), counted only into a fight under way
	dpsTaken
)

// dpsAddLocked counts n of maker's what (byPet: its pet's or merc's) at now on
// the fight of maker's group as it is (alone, maker's own). Damage starts a
// fight when none is under way and is what its length runs to; healing and
// power count only on a fight under way, and neither starts one nor lengthens
// it: a heal out of a fight (a top-up, a long buff's heal over time) is no
// fight, and a fight's length is its damage's. Must be called with the lock
// held.
func (w *World) dpsAddLocked(maker *Player, what dpsWhat, n int, byPet bool, now time.Time) {
	var kind numberKind
	if byPet {
		kind = numberByPet
	}
	w.dpsAddByLocked(maker, what, n, kind, 0, now)
}

// dpsAddByLocked uses the figure's helper flags to attribute a contribution.
// The mercenary's ID is optional. Must be called with the lock held.
func (w *World) dpsAddByLocked(maker *Player, what dpsWhat, n int, kind numberKind, merc EntityID, now time.Time) {
	if maker == nil || n <= 0 {
		return
	}
	at := w.dpsScopeLocked(maker)
	f := *at
	if what != dpsDamage && (f == nil || !f.live) {
		return
	}
	if f == nil || !f.live {
		if w.dpsFight == 0 {
			// numbers from the clock's milliseconds: a restarted process's
			// differ from the last one's, so a client keeping a fight from
			// before a restart takes the first after it for another
			w.dpsFight = uint32(time.Now().UnixMilli())
		}
		w.dpsFight++
		if w.dpsFight == 0 {
			w.dpsFight++
		}
		f = &dpsFight{number: w.dpsFight, live: true, start: now, last: now, lines: map[EntityID]*dpsLine{}}
		if g := w.groups[maker.GroupID]; maker.GroupID != 0 && g != nil {
			f.group = g
		} else {
			f.solo = maker
		}
		*at = f
		w.dpsLive = append(w.dpsLive, f)
	}
	l := f.lines[maker.ServerID]
	if l == nil {
		l = &dpsLine{name: maker.Name, class: WireClass(maker.Class)}
		f.lines[maker.ServerID] = l
	}
	if kind&numberByMerc != 0 || merc != 0 {
		if what < dpsTaken {
			l.merc[what] += int64(n)
		}
		if merc != 0 {
			ml := w.dpsMercLineLocked(f, maker, merc)
			ml.add(what, n)
			if kind&numberByPet != 0 {
				ml.addPet(what, n) // the merc's own pet's (dpsmerc.go)
			}
		}
	}
	byPet := kind.byHelper()
	switch what {
	case dpsHeal:
		l.heal += int64(n)
		if byPet {
			l.healPet += int64(n)
		}
		return
	case dpsPower:
		l.power += int64(n)
		return
	case dpsTaken:
		l.taken += int64(n)
		if kind&numberByMerc != 0 || merc != 0 {
			l.takenMerc += int64(n)
		}
		return
	}
	l.damage += int64(n)
	if byPet {
		l.pet += int64(n)
	}
	if now.After(f.last) {
		f.last = now
	}
}

// dpsRow is one line of a message: the maker, its line and its flags.
type dpsRow struct {
	id    EntityID
	line  dpsLine
	flags byte
	// owner is a merc's line's owner's name (layout 3, dpsmerc.go)
	owner string
	// mercs is a player's line's mercs' own lines, the most damage first
	// (layout 5: dpsMercRows)
	mercs []dpsRow
}

// dpsRowsLocked is every line of fight f as p's meter is sent it, in the order
// sent (the most damage first, then by name): each maker counted, and each member
// of f's group in the world, none of damage too; p's own flagged 1, one no longer
// in f's group flagged 2. Every member is sent the same lines but for flag 1.
// Must be called with the lock held.
func (w *World) dpsRowsLocked(p *Player, m *dpsFight) []dpsRow {
	scope := map[EntityID]bool{}
	for _, id := range w.dpsMembersLocked(m) {
		if w.Players[id] != nil || id == p.ServerID {
			scope[id] = true
		}
	}
	rows := make([]dpsRow, 0, len(m.lines)+len(scope))
	for id, l := range m.lines {
		rows = append(rows, dpsRow{id: id, line: *l})
	}
	for id := range scope {
		if m.lines[id] == nil {
			o := w.Players[id]
			if id == p.ServerID {
				o = p
			}
			if o == nil {
				continue
			}
			rows = append(rows, dpsRow{id: id, line: dpsLine{name: o.Name, class: WireClass(o.Class)}})
		}
	}
	for i := range rows {
		if rows[i].id == p.ServerID {
			rows[i].flags |= 1
		}
		if !scope[rows[i].id] {
			rows[i].flags |= 2
		}
	}
	sortDPSRows(rows)
	return rows
}

// dpsRowsForLocked is dpsRowsLocked's in layout: in 3, each merc's line
// apart (dpsSplitMercs). Must be called with the lock held.
func (w *World) dpsRowsForLocked(p *Player, f *dpsFight, layout uint8) []dpsRow {
	rows := w.dpsRowsLocked(p, f)
	switch {
	case layout == 3:
		rows = dpsSplitMercs(rows, f, p)
	case layout >= dpsMeterLayoutMercRows:
		dpsMercRows(rows, f, p)
		if layout >= dpsMeterLayoutTaken {
			w.dpsIdleMercRowsLocked(rows, p)
		}
	}
	return rows
}

// dpsName is a name as a line carries it: at most dpsNameBytes bytes, cut on a
// character's edge.
func dpsName(s string) string {
	end := 0
	for end < len(s) {
		_, size := utf8.DecodeRuneInString(s[end:])
		if end+size > dpsNameBytes {
			break
		}
		end += size
	}
	return s[:end]
}

// encodeDPSMeter is OpcodeDPSMeterData's body (past its opcode) in layout 1
// (encodeDPSMeterLayout's).
func encodeDPSMeter(fight uint32, over bool, length time.Duration, rows []dpsRow) []byte {
	return encodeDPSMeterLayout(dpsMeterLayout, fight, over, length, rows)
}

// encodeDPSMeterLayout is OpcodeDPSMeterData's body (past its opcode) in layout
// for a fight of number fight, over or not, length long, of rows in
// their order (the most damage first). Layout 1: the first DPSMeterLinesMost,
// the receiver's own (flag 1) in the last place when it is not among them, its
// place among all of them said (0 for none). Layout 2: the same header, then the
// healing and the power of all lines and the receiver's own places by each, and
// the lines sent are those with the best place by any of the three (so a raid's
// top healers and power givers are among them whatever their damage), still in
// the order of damage, the receiver's own always among them; each line its
// healing, its pet's share of it and its power after its pet's damage.
//
// Layout 3 (Heirloom petition 3134) is layout 2 with each merc's line apart
// (dpsSplitMercs: flag 4, 8 the receiver's own merc), and each line its owner's
// name after its own (u8 bytes and UTF-8; none but a merc's line's). The owners'
// names are left out (each none) of a message they would make longer than
// dpsMeterBodyMost.
//
// Layout 4 sends player rows with the combined totals in the layout 2 header.
// Before the row count it adds three merc-free u32 totals and three u16 places
// (damage, healing, power). Each row shows the player and their regular pet.
// If flag 4 is set, three u32 mercenary contributions follow the player name.
//
// Layout 5 (Heirloom petition 3136: "Can we keep the option to see each merc's
// DPS individually?") is layout 4's encoding of the rows (chosen with each
// row's merc lines counted in the message's room), then a u8 count and each merc
// line of the rows sent: u8 flags (4, 8 the receiver's own merc, 2 its owner
// no longer in the group), u8 class, five u32s as a row's (damage, its own
// pet's share, healing, its pet's share, power), u8 its owner's place among
// the rows sent (0 the first), then its name (u8 bytes and UTF-8). An owner's
// row's merc shares are its mercs' figures summed, so a client draws each merc
// apart by taking them off it. The rows chosen leave room for their mercs; one
// that still would not fit (dpsMeterBodyMost) is left out, the most damage kept,
// and stays in its owner's merc shares.
func encodeDPSMeterLayout(layout uint8, fight uint32, over bool, length time.Duration, rows []dpsRow) []byte {
	out := encodeDPSMeterBody(layout, fight, over, length, rows, true)
	if layout == 3 && len(out) > dpsMeterBodyMost {
		out = encodeDPSMeterBody(layout, fight, over, length, rows, false)
	}
	return out
}

// dpsMeterBodyMost is the longest OpcodeDPSMeterData body a message carries
// with room to spare (protocol.DefaultMessageSize, its opcode and more).
const dpsMeterBodyMost = protocol.DefaultMessageSize - 16

// encodeDPSMeterBody is encodeDPSMeterLayout's, owners false leaving layout 3's
// owners' names out.
func encodeDPSMeterBody(layout uint8, fight uint32, over bool, length time.Duration, rows []dpsRow, owners bool) []byte {
	var total, heal, power, taken int64
	var withoutMercs [3]int64
	mine := -1
	for i, r := range rows {
		total += r.line.damage
		heal += r.line.heal
		power += r.line.power
		taken += r.line.taken
		if layout >= 4 {
			withoutMercs[dpsDamage] += r.line.damage - r.line.merc[dpsDamage]
			withoutMercs[dpsHeal] += r.line.heal - r.line.merc[dpsHeal]
			withoutMercs[dpsPower] += r.line.power - r.line.merc[dpsPower]
		}
		if r.flags&1 != 0 && mine < 0 {
			mine = i
		}
	}
	shown := rows
	healPlace, powerPlace, takenPlace := 0, 0, 0
	var withoutMercPlaces [3]int
	if layout >= 2 {
		var keep []int
		keep, healPlace, powerPlace, withoutMercPlaces, takenPlace = dpsBestRows(rows, mine, layout >= 4, layout >= dpsMeterLayoutMercRows, layout >= dpsMeterLayoutTaken)
		shown = make([]dpsRow, len(keep))
		for k, i := range keep {
			shown[k] = rows[i]
		}
	} else if len(shown) > DPSMeterLinesMost {
		shown = append([]dpsRow(nil), rows[:DPSMeterLinesMost]...)
		if mine >= DPSMeterLinesMost {
			shown[DPSMeterLinesMost-1] = rows[mine]
		}
	}
	clamp := func(v int64) uint32 { return uint32(max(0, min(v, 0xFFFFFFFF))) }
	state := byte(0)
	if over {
		state = 1
	}
	out := []byte{max(layout, dpsMeterLayout)}
	out = binary.LittleEndian.AppendUint32(out, fight)
	out = append(out, state)
	out = binary.LittleEndian.AppendUint32(out, clamp(length.Milliseconds()))
	out = binary.LittleEndian.AppendUint32(out, clamp(total))
	out = binary.LittleEndian.AppendUint16(out, uint16(min(len(rows), 0xFFFF)))
	out = binary.LittleEndian.AppendUint16(out, uint16(min(mine+1, 0xFFFF)))
	if layout >= 2 {
		out = binary.LittleEndian.AppendUint32(out, clamp(heal))
		out = binary.LittleEndian.AppendUint32(out, clamp(power))
		out = binary.LittleEndian.AppendUint16(out, uint16(min(healPlace, 0xFFFF)))
		out = binary.LittleEndian.AppendUint16(out, uint16(min(powerPlace, 0xFFFF)))
	}
	if layout >= 4 {
		for _, amount := range withoutMercs {
			out = binary.LittleEndian.AppendUint32(out, clamp(amount))
		}
		for _, place := range withoutMercPlaces {
			out = binary.LittleEndian.AppendUint16(out, uint16(min(place, 0xFFFF)))
		}
	}
	if layout >= dpsMeterLayoutTaken {
		out = binary.LittleEndian.AppendUint32(out, clamp(taken))
		out = binary.LittleEndian.AppendUint16(out, uint16(min(takenPlace, 0xFFFF)))
	}
	out = append(out, byte(len(shown)))
	for _, r := range shown {
		l := r.line
		name := dpsName(l.name)
		if layout >= 4 {
			l.damage -= l.merc[dpsDamage]
			l.pet -= l.merc[dpsDamage]
			l.heal -= l.merc[dpsHeal]
			l.healPet -= l.merc[dpsHeal]
			l.power -= l.merc[dpsPower]
			if l.merc != [3]int64{} {
				r.flags |= 4
			}
		}
		out = append(out, r.flags, byte(max(0, min(r.line.class, 255))))
		out = binary.LittleEndian.AppendUint32(out, clamp(l.damage))
		out = binary.LittleEndian.AppendUint32(out, clamp(l.pet))
		if layout >= 2 {
			out = binary.LittleEndian.AppendUint32(out, clamp(l.heal))
			out = binary.LittleEndian.AppendUint32(out, clamp(l.healPet))
			out = binary.LittleEndian.AppendUint32(out, clamp(l.power))
		}
		out = append(out, byte(len(name)))
		out = append(out, name...)
		if layout == 3 {
			owner := ""
			if owners {
				owner = dpsName(r.owner)
			}
			out = append(out, byte(len(owner)))
			out = append(out, owner...)
		}
		if layout >= 4 && r.flags&4 != 0 {
			for _, amount := range l.merc {
				out = binary.LittleEndian.AppendUint32(out, clamp(amount))
			}
		}
		if layout >= dpsMeterLayoutTaken {
			out = binary.LittleEndian.AppendUint32(out, clamp(l.taken-l.takenMerc))
			out = binary.LittleEndian.AppendUint32(out, clamp(l.takenMerc))
		}
	}
	if layout >= dpsMeterLayoutMercRows {
		out = appendDPSMercRows(out, shown, clamp, layout >= dpsMeterLayoutTaken)
	}
	return out
}

// appendDPSMercRows is layout 5's merc lines after the rows (encodeDPSMeterLayout):
// those of the rows shown, the most damage first, while they fit.
func appendDPSMercRows(out []byte, shown []dpsRow, clamp func(int64) uint32, taken bool) []byte {
	type merc struct {
		r     dpsRow
		owner int
	}
	var all []merc
	for i, r := range shown {
		if i > 0xFF {
			break
		}
		for _, m := range r.mercs {
			all = append(all, merc{r: m, owner: i})
		}
	}
	sort.SliceStable(all, func(a, b int) bool { return all[a].r.line.damage > all[b].r.line.damage })
	at := len(out)
	out = append(out, 0)
	n := 0
	for _, m := range all {
		name := dpsName(m.r.line.name)
		size := 24 + len(name)
		if taken {
			size += 4
		}
		if n == 0xFF || len(out)+size > dpsMeterBodyMost {
			break
		}
		l := m.r.line
		out = append(out, m.r.flags, byte(max(0, min(l.class, 255))))
		for _, v := range []int64{l.damage, l.pet, l.heal, l.healPet, l.power} {
			out = binary.LittleEndian.AppendUint32(out, clamp(v))
		}
		out = append(out, byte(m.owner), byte(len(name)))
		out = append(out, name...)
		if taken {
			out = binary.LittleEndian.AppendUint32(out, clamp(l.taken))
		}
		n++
	}
	out[at] = byte(n)
	return out
}

// dpsBestRows selects the highest-ranked rows across metrics and reserves a
// row for the receiver. Layout 4 considers ranks with mercenaries hidden too;
// layout 5 (mercRows) counts each row's merc lines (appendDPSMercRows) in its
// room, so the rows sent carry their mercs.
func dpsBestRows(rows []dpsRow, mine int, mercShares, mercRows, takenRows bool) (keep []int, healPlace, powerPlace int, withoutMercPlaces [3]int, takenPlace int) {
	n := len(rows)
	healRank, powerRank := dpsRanks(rows, func(l *dpsLine) int64 { return l.heal }), dpsRanks(rows, func(l *dpsLine) int64 { return l.power })
	var takenRank []int
	if takenRows {
		takenRank = dpsRanks(rows, func(l *dpsLine) int64 { return l.taken - l.takenMerc })
	}
	if mine >= 0 {
		healPlace, powerPlace = healRank[mine]+1, powerRank[mine]+1
		if takenRows {
			takenPlace = takenRank[mine] + 1
		}
	}
	keep = make([]int, n)
	for i := range keep {
		keep[i] = i
	}
	var withoutMercRanks [3][]int
	if mercShares {
		withoutMercRanks = [3][]int{
			dpsRanks(rows, func(l *dpsLine) int64 { return l.damage - l.merc[dpsDamage] }),
			dpsRanks(rows, func(l *dpsLine) int64 { return l.heal - l.merc[dpsHeal] }),
			dpsRanks(rows, func(l *dpsLine) int64 { return l.power - l.merc[dpsPower] }),
		}
		if mine >= 0 {
			for metric, ranks := range withoutMercRanks {
				withoutMercPlaces[metric] = ranks[mine] + 1
			}
		}
	} else if n <= DPSMeterLinesMost {
		return keep, healPlace, powerPlace, withoutMercPlaces, takenPlace
	}
	best := func(i int) int {
		rank := min(i, healRank[i], powerRank[i])
		if mercShares {
			rank = min(rank, withoutMercRanks[dpsDamage][i], withoutMercRanks[dpsHeal][i], withoutMercRanks[dpsPower][i])
		}
		if takenRows {
			rank = min(rank, takenRank[i])
		}
		return rank
	}
	sort.SliceStable(keep, func(a, b int) bool { return best(keep[a]) < best(keep[b]) })
	if mercShares {
		// 49 bytes for the layout 4 header, including the row count (and
		// layout 5's merc count after the rows; layout 6's taken whole and
		// place).
		budget := dpsMeterBodyMost - 49
		size := func(i int) int { return dpsLayout4RowBytes(rows[i].line) }
		if mercRows {
			budget--
			size = func(i int) int { return dpsLayout4RowBytes(rows[i].line) + dpsMercRowsBytes(rows[i].mercs) }
		}
		if takenRows {
			budget -= 6
			size = func(i int) int {
				return dpsLayout4RowBytes(rows[i].line) + 8 + dpsMercRowsBytes(rows[i].mercs) + 4*len(rows[i].mercs)
			}
		}
		limit := DPSMeterLinesMost
		if mine >= 0 {
			budget -= size(mine)
			limit--
		}
		selected := keep[:0]
		for _, i := range keep {
			if len(selected) == limit {
				break
			}
			if i == mine {
				continue
			}
			if n := size(i); n <= budget {
				selected = append(selected, i)
				budget -= n
			}
		}
		if mine >= 0 {
			selected = append(selected, mine)
		}
		sort.Ints(selected)
		return selected, healPlace, powerPlace, withoutMercPlaces, takenPlace
	}
	keep = keep[:DPSMeterLinesMost]
	if mine >= 0 && !slices.Contains(keep, mine) {
		keep[DPSMeterLinesMost-1] = mine
	}
	sort.Ints(keep)
	return keep, healPlace, powerPlace, withoutMercPlaces, takenPlace
}

// dpsMercRowsBytes is the bytes layout 5's merc lines of a row take.
func dpsMercRowsBytes(mercs []dpsRow) int {
	n := 0
	for _, m := range mercs {
		n += 24 + len(dpsName(m.line.name))
	}
	return n
}

func dpsLayout4RowBytes(l dpsLine) int {
	// Flags, class, five metric fields, name length, and name.
	size := 23 + len(dpsName(l.name))
	if l.merc != [3]int64{} {
		size += 12
	}
	return size
}

// dpsRanks is each row's place (0 the first) by of: the most first, a tie in
// the rows' own order.
func dpsRanks(rows []dpsRow, of func(*dpsLine) int64) []int {
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return of(&rows[order[a]].line) > of(&rows[order[b]].line) })
	rank := make([]int, len(rows))
	for place, i := range order {
		rank[i] = place
	}
	return rank
}

// dpsMeterSystem ends the fights gone quiet, DPSMeterIdle after the last figure
// (DPSMeterHeld while one of its members is engaged), and tells each client with
// a meter its group's fight: as it goes, when something in it changed and at
// most every dpsMeterEvery (at once after the ask or a change of group), and once
// more as it ends; a client whose player left the fight's group is told its view
// is over. Every dpsMeterTicks; must be called with the lock held.
func (w *World) dpsMeterSystem(now time.Time) {
	if w.TickCount%dpsMeterTicks != 0 || w.SessionManager == nil {
		return
	}
	var engaged map[EntityID]bool // dpsEngagedLocked, once a pass and only if asked
	ending := map[*dpsFight]bool{}
	live := w.dpsLive[:0]
	for _, f := range w.dpsLive {
		if !f.live {
			continue
		}
		quiet := now.Sub(f.last)
		over := quiet >= DPSMeterIdle
		if over && quiet < DPSMeterHeld {
			if engaged == nil {
				engaged = w.dpsEngagedLocked()
			}
			over = true
			for _, id := range w.dpsMembersLocked(f) {
				if engaged[id] {
					over = false
					break
				}
			}
		}
		if over {
			ending[f] = true
		} else {
			live = append(live, f)
		}
	}
	clear(w.dpsLive[len(live):])
	w.dpsLive = live
	send := func(s *session.Session, m *dpsMeter, body []byte) {
		m.sent, m.sentAt, m.due = string(body), now, false
		sendGroupMsg(s, protocol.OpcodeDPSMeterData, func(b *buffer.Writer) { b.WriteBytes(body) })
	}
	w.SessionManager.ForEach(func(s *session.Session) bool {
		p := w.sessionPlayerLocked(s)
		if p == nil || p.dps == nil {
			return true
		}
		m := p.dps
		f := *w.dpsScopeLocked(p)
		if m.view != f {
			// another group, or none: the view of the last fight ends, told
			// once more as it stands, over, when it was being told
			if old := m.view; old != nil && old.live && m.shown == old.number {
				send(s, m, encodeDPSMeterLayout(m.layout, old.number, true, old.last.Sub(old.start), w.dpsRowsForLocked(p, old, m.layout)))
			}
			m.view, m.shown, m.sent, m.due = f, 0, "", true
		}
		if f == nil || !f.live || f.number == m.dropped {
			return true
		}
		over := ending[f]
		body := encodeDPSMeterLayout(m.layout, f.number, over, f.last.Sub(f.start), w.dpsRowsForLocked(p, f, m.layout))
		switch {
		case over:
			log.Printf("DPSMeter: %s's fight %d over (%d ms)", p.Name, f.number, f.last.Sub(f.start).Milliseconds())
		case m.due:
		case string(body) == m.sent || now.Sub(m.sentAt) < dpsMeterEvery:
			return true
		}
		send(s, m, body)
		m.shown = f.number
		if over {
			m.shown = 0
		}
		return true
	})
	for f := range ending {
		f.live, f.lines = false, nil
	}
}

// dpsEngagedLocked is every player still in a fight now: one on a living
// creature's hate list, or whose pet is, and every member of a group that is
// (groupsInCombatLocked's rule). Must be called with the lock held.
func (w *World) dpsEngagedLocked() map[EntityID]bool {
	w.syncNPCSetsLocked()
	out := map[EntityID]bool{}
	groups := map[uint32]bool{}
	for id, npc := range w.sets.ai.m {
		if npc = w.setMember(w.sets.ai.m, id, npc); npc == nil || npc.Dead || len(npc.Threats) == 0 {
			continue
		}
		for t := range npc.Threats {
			pid := t
			if n := w.NPCs[t]; n != nil && n.Owner != 0 {
				pid = n.Owner
			}
			if p := w.Players[pid]; p != nil {
				out[pid] = true
				if p.GroupID != 0 {
					groups[p.GroupID] = true
				}
			}
		}
	}
	for gid := range groups {
		if g := w.groups[gid]; g != nil {
			for _, id := range g.Members {
				out[id] = true
			}
		}
	}
	return out
}
