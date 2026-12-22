package entity

import (
	"fmt"
	"log"
	"sort"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// totem.go — the Totemcaller's totems (the owner, 2026-11-28: "totems are
// classed like familiars, but with no count limit"; claude-notes/totemcaller-class-plan-20261128.md
// §7 and its Decisions). A totem is planted by a spell of table totems
// (database/totems.go: TotemDef): its landing, by the spell's id, puts the
// totem at its caster's feet, and nothing else of the spell lands.
//
// A totem is a familiar that stays where it stands:
//   - a Temporary NPC with the NPC bit (0x80), never owned (not on w.pets: a
//     pet, a charm, a familiar and the mercs go on as with none out), on no
//     hate list (isFamiliarIDLocked counts it), never a target: its channel a
//     monkey's (byte 26 not selectable, 142 a pet's name colour, 143 no fight's:
//     monkeyChannel), so Tab, the pick, area spells and creatures pass it by on
//     every client. Nothing lands on it: the plan's "most resists".
//   - its hit points start at its row's and fall by its drain every regen tick
//     (6 s: 5000 and 100 are five minutes), nothing heals it (noHeal), and at
//     0 it goes: out of the world, no corpse. On its owner's pet bar its hit
//     points are its owner's timer.
//   - no count limit: each landing plants one more; the spell's recast and the
//     totem's life are the only limits.
//   - every PulseEvery (the first at the planting) it casts its pulse spell as
//     its owner's proxy: the caster for every rule is its owner (its level, its
//     hate, its PvP and duel flags, its heal and damage meter lines), the centre
//     the totem, the visual from the totem. A friendly pulse lands on its owner's
//     group (its raid too) within its radius, their pets and the group's mercs
//     (TotemFriendly: every player near it no foe of its owner); a resurrection's
//     on the group's dead there too. A harmful pulse lands on the creatures in
//     its radius (the area spells' rules: areaCreaturesLocked) and its owner's
//     PvP or duel foes there; their hate is its owner's.
//   - it goes when its owner dies, logs out or leaves its world (the owner's
//     decision 7); it is never planted in capture the flag's arena (decision 8:
//     PvP and duels yes, CTF no) and goes if its owner enters it. A keep restart
//     carries it, its hit points and place (keep.go: KeptTotem).
//
// The pet bar (CLIENT has one m_petId): a real pet first, then the newest
// living totem, then the familiar (the owner's order). A pet's 0x007E takes the
// bar; with none out, the newest totem is told (0x007E) and a familiar keeps
// off it (familiarBarLocked); when the last totem goes, the bar is cleared and
// the familiar takes it after familiarBarGrace, as after a pet. Dismiss Pet on a
// totem sends that one away; any other command is answered that it does not
// fight.

// The Totemcaller's four totem masteries (the owner, 2026-11-28: lifetime,
// potency, recast, reach), each a percent its ranks add up to (cmcatalog
// effects "TotemLife:10" ...: CMRank.Totem, Player.CMTotem):
//   - life: a totem's hit points, so its life, that much more (its drain kept);
//   - potency: each pulse's figures that much more (hit points, power, stats,
//     a damage shield; never a speed or a resurrection's share);
//   - recast: a totem spell's recast that much shorter (at most 90%);
//   - reach: a pulse's radius that much farther.
const (
	totemLife = iota
	totemPotency
	totemRecast
	totemReach
	totemMasteries
)

// totemMasteryKeys are their effects' words (cmbuy.go's parseStatList keys).
var totemMasteryKeys = map[string]int{"totemlife": totemLife, "totempotency": totemPotency, "totemrecast": totemRecast, "totemreach": totemReach}

// morePct is n that many percent more (fewer for a negative pct, never below 0).
func morePct(n, pct int) int {
	if pct == 0 {
		return n
	}
	return max(n*(100+pct)/100, 0)
}

// totemPotent is a pulse spell with its figures pct percent more (the potency
// mastery): a copy, the row's own untouched.
func totemPotent(s CastSpell, pct int) CastSpell {
	if pct <= 0 {
		return s
	}
	s.Def.Effects = append([]SpellEffect(nil), s.Def.Effects...)
	for i := range s.Def.Effects {
		e := &s.Def.Effects[i]
		switch e.Kind {
		case EffectHP, EffectHPTick, EffectPower, EffectPowerTick, EffectStat, EffectShield:
			e.Amount, e.AmountMax = e.Amount*(100+pct)/100, e.AmountMax*(100+pct)/100
			e.LevelPct = e.LevelPct * (100 + pct) / 100
			e.ScalePct = e.ScalePct * (100 + pct) / 100
		}
	}
	return s
}

// TotemRecast is a totem spell's recast for its caster: shorter by its recast
// mastery, at most 90% (StartCast).
func TotemRecast(p *Player, s *CastSpell) {
	if p == nil || TotemDefOf(s.SpellID) == nil {
		return
	}
	if pct := min(p.CMTotem[totemRecast], 90); pct > 0 {
		s.Recast = s.Recast * time.Duration(100-pct) / 100
	}
}

// TotemDef is a totem as table totems has it, its pulse read.
type TotemDef struct {
	Spell   int // the spell that plants it
	Name    string
	Model   uint32
	Size    float32
	HP      int
	Drain   int
	Pulse   *CastSpell // nil: it pulses nothing
	Every   time.Duration
	Radius  float32
	Targets int // database.TotemGroup ...
	Aura    string
}

// totemDefs is the table as last read, by spell.
var totemDefs atomic.Pointer[map[int]*TotemDef]

// SetTotemDefs makes these the totems.
func SetTotemDefs(defs []TotemDef) {
	m := make(map[int]*TotemDef, len(defs))
	for i := range defs {
		d := defs[i]
		m[d.Spell] = &d
	}
	totemDefs.Store(&m)
}

// TotemDefOf is the totem a spell plants, nil for none.
func TotemDefOf(spell int) *TotemDef {
	if m := totemDefs.Load(); m != nil {
		return (*m)[spell]
	}
	return nil
}

// LoadTotems reads table totems and each pulse's spell (spellpattern and
// spelleffect): at the start and after a GM's edit. A row the game cannot use
// is left out with a line.
func LoadTotems(db *database.SQLiteDB) error {
	rows, err := db.TotemRows()
	if err != nil {
		return fmt.Errorf("totems: %w", err)
	}
	book := database.NewSpellbookStore(db)
	var defs []TotemDef
	for _, r := range rows {
		if why := database.CheckTotemRow(r); why != "" {
			log.Printf("totems: row %d (%q) left out: %s", r.SpellID, r.Name, why)
			continue
		}
		d := TotemDef{Spell: r.SpellID, Name: r.Name, Model: uint32(r.Model), Size: float32(r.Size), HP: r.HP, Drain: r.Drain,
			Every: time.Duration(r.PulseEvery) * time.Millisecond, Radius: float32(r.Radius), Targets: r.Targets, Aura: r.Aura}
		if r.PulseSpell > 0 {
			sp, err := book.SpellPattern(r.PulseSpell)
			if err != nil || sp == nil {
				log.Printf("totems: row %d (%q): its pulse spell %d: %v (it pulses nothing)", r.SpellID, r.Name, r.PulseSpell, err)
			} else {
				row, _, err := book.SpellEffectRow(r.PulseSpell)
				if err != nil {
					log.Printf("totems: row %d (%q): its pulse's effect: %v", r.SpellID, r.Name, err)
				}
				s := SpellOfRow(sp, -1, row.Line, row.Effects, row.FX)
				d.Pulse = &s
			}
		}
		defs = append(defs, d)
	}
	SetTotemDefs(defs)
	return nil
}

// totemState is one totem standing.
type totemState struct {
	owner     *Player
	npc       *NPC
	def       *TotemDef
	planted   time.Time
	nextPulse time.Time
}

// isTotem reports a totem.
func (n *NPC) isTotem() bool { return n != nil && n.totem != nil }

// totemPlaceSlot is where a totem goes: a step off its caster, on the floor
// (followPlaceLocked), as a familiar is put down.
const totemPlaceSlot = slotFamiliar

// plantTotemLocked is a totem spell's landing: one more totem at its caster's
// feet. sess is the caster's, or nil. Must be called with the lock held.
func (w *World) plantTotemLocked(p *Player, sess *session.Session, d *TotemDef, now time.Time) *totemState {
	if p.IsDead() || p.respawnPending() {
		return nil
	}
	if w.ctfKeepsOutLocked(p) || p.ctf.match != 0 {
		if sess != nil {
			w.sendChatToSession(sess, "The spirits will not answer in the arena.")
		}
		return nil
	}
	id := w.allocFreeIDLocked()
	n := &NPC{ServerID: id, Name: d.Name, World: p.World, Level: p.Level, ModelID: int64(int32(d.Model)), Size: NPCSize(d.Size),
		NPCType: 0x80, Faction: FactionFriendly, Temporary: true, RespawnTime: petCorpseTime, CorpseDecay: petCorpseTime,
		MaxHP: max(morePct(d.HP, p.CMTotem[totemLife]), 1), HP: max(morePct(d.HP, p.CMTotem[totemLife]), 1), noHeal: true}
	n.X, n.Y, n.Z = w.followPlaceLocked(n, p, totemPlaceSlot)
	n.Facing = p.Facing
	n.SpawnX, n.SpawnY, n.SpawnZ, n.SpawnFacing = n.X, n.Y, n.Z, n.Facing
	ts := &totemState{owner: p, npc: n, def: d, planted: now, nextPulse: now}
	n.totem = ts
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	if w.totems == nil {
		w.totems = make(map[EntityID][]*totemState)
	}
	w.totems[p.ServerID] = append(w.totems[p.ServerID], ts)
	log.Printf("Totem: %s plants %q (body %#x, size %.2f) at (%.1f, %.1f, %.1f): %d HP, -%d a tick, pulse %v every %v in %.0f",
		p.Name, n.Name, d.Model, n.Size, n.X, n.Y, n.Z, n.MaxHP, d.Drain, d.Pulse != nil, d.Every, d.Radius)
	w.totemBarLocked(p, sess)
	w.totemPulseLocked(ts, now) // the first pulse at the planting
	return ts
}

// totemGoesLocked takes a totem out of the world at once (no corpse), off its
// owner's bar. Must be called with the lock held.
func (w *World) totemGoesLocked(ts *totemState, why string) {
	n, p := ts.npc, ts.owner
	list := w.totems[p.ServerID]
	for i, t := range list {
		if t == ts {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(w.totems, p.ServerID)
	} else {
		w.totems[p.ServerID] = list
	}
	if w.NPCs[n.ServerID] == n {
		w.removeNPCLocked(n)
	}
	n.Dead = true
	log.Printf("Totem: %s's %q goes (%s)", p.Name, n.Name, why)
	if w.Players[p.ServerID] == p {
		w.totemBarLocked(p, w.findSessionByEntityIDLocked(p.ServerID))
	}
}

// totemsOfLocked is p's totems standing, oldest first. Must be called with the
// lock held.
func (w *World) totemsOfLocked(p *Player) []*totemState {
	if p == nil {
		return nil
	}
	return w.totems[p.ServerID]
}

// newestTotemLocked is p's newest living totem, nil for none. Must be called
// with the lock held.
func (w *World) newestTotemLocked(p *Player) *totemState {
	list := w.totemsOfLocked(p)
	for i := len(list) - 1; i >= 0; i-- {
		if t := list[i]; !t.npc.Dead && w.NPCs[t.npc.ServerID] == t.npc {
			return t
		}
	}
	return nil
}

// totemBarLocked keeps p's pet bar by the owner's order (the file's doc): with
// a pet out nothing is told; else the newest totem, told when the bar holds
// another id; with no totem left and the bar a totem's, it is cleared (the
// familiar takes it after its grace). Must be called with the lock held.
func (w *World) totemBarLocked(p *Player, sess *session.Session) {
	if w.pets[p.ServerID] != nil {
		p.totemTold = 0
		return
	}
	t := w.newestTotemLocked(p)
	if t == nil {
		if p.totemTold != 0 && sess != nil {
			sendClearPet(sess)
		}
		p.totemTold = 0
		return
	}
	if sess == nil {
		return
	}
	id := w.objectIDForEntityLocked(sess, t.npc.ServerID)
	if id == 0 {
		id = w.pinPetChannelLocked(sess, t.npc)
	}
	if id != 0 && id != p.totemTold {
		// CLIENT keeps the pet window's NAME from the first 0x007E until a
		// 0x007F (seen on the PCSX2 rig, 2026-11-28: a second totem's 0x007E
		// left "Totem of Mending" over Spirit of Red's bar), so the bar is
		// cleared first: it may hold another totem or the familiar (whose
		// told the familiar's tick has already let go of)
		sendClearPet(sess)
		sendSetPet(sess, id)
		p.totemTold = id
	}
}

// totemOnBarLocked is the totem p's client has as its pet, nil for none. Must
// be called with the lock held.
func (w *World) totemOnBarLocked(p *Player, sess *session.Session) *totemState {
	if p == nil || p.totemTold == 0 || sess == nil {
		return nil
	}
	for _, t := range w.totemsOfLocked(p) {
		if !t.npc.Dead && w.objectIDForEntityLocked(sess, t.npc.ServerID) == p.totemTold {
			return t
		}
	}
	return nil
}

// totemCommandLocked is a pet command (0x0041) to the totem on its owner's pet
// bar: Dismiss Pet sends it away; 0 and 6 are no command; any other is
// answered that it does not fight. Must be called with the lock held.
func (w *World) totemCommandLocked(ts *totemState, sess *session.Session, cmd byte) {
	switch cmd {
	case 0, 6:
	case petCmdDismiss:
		name := ts.npc.Name
		w.totemGoesLocked(ts, "dismissed")
		w.sendChatToSession(sess, fmt.Sprintf(familiarDismissed, name))
	default:
		w.sendChatToSession(sess, fmt.Sprintf(familiarNoFight, ts.npc.Name))
	}
}

// totemsLeavingLocked is the owner leaving the world: its totems go (decision
// 7: at a logout). Must be called with the lock held.
func (w *World) totemsLeavingLocked(p *Player) {
	for _, ts := range append([]*totemState(nil), w.totemsOfLocked(p)...) {
		w.totemGoesLocked(ts, "its owner left the world")
	}
}

// totemSystem drains every totem and pulses the due; a totem whose owner died,
// left, changed worlds or went into the arena goes. Every tick; must be called
// with the lock held.
func (w *World) totemSystem(now time.Time) {
	if len(w.totems) == 0 {
		return
	}
	regen := w.TickCount%uint64(RegenInterval/(100*time.Millisecond)) == 0
	owners := make([]EntityID, 0, len(w.totems))
	for id := range w.totems {
		owners = append(owners, id)
	}
	sort.Slice(owners, func(i, j int) bool { return owners[i] < owners[j] })
	for _, id := range owners {
		for _, ts := range append([]*totemState(nil), w.totems[id]...) {
			owner, n := ts.owner, ts.npc
			switch {
			case w.Players[id] != owner || w.NPCs[n.ServerID] != n || n.Dead:
				w.totemGoesLocked(ts, "its owner logged out or in again, or it was taken")
				continue
			case owner.IsDead() || owner.respawnPending():
				w.totemGoesLocked(ts, "its owner died")
				continue
			case owner.World != n.World:
				w.totemGoesLocked(ts, "its owner left its world")
				continue
			case w.ctfKeepsOutLocked(owner) || owner.ctf.match != 0:
				w.totemGoesLocked(ts, "its owner went into the arena")
				continue
			}
			if regen {
				n.HP -= ts.def.Drain
				if n.HP <= 0 {
					n.HP = 0
					w.totemGoesLocked(ts, "its time is up")
					continue
				}
			}
			n.Level = owner.Level
			if !now.Before(ts.nextPulse) {
				w.totemPulseLocked(ts, now)
			}
		}
		if p := w.Players[id]; p != nil {
			w.totemBarLocked(p, w.findSessionByEntityIDLocked(id))
		}
	}
}

// totemPulseLocked is one pulse of the totem's spell (the file's doc), the
// next set Every later. Must be called with the lock held.
func (w *World) totemPulseLocked(ts *totemState, now time.Time) {
	d := ts.def
	if d.Every > 0 {
		ts.nextPulse = now.Add(d.Every)
	} else {
		ts.nextPulse = now.Add(time.Hour * 24 * 365)
	}
	if d.Pulse == nil {
		return
	}
	owner, n := ts.owner, ts.npc
	cs := &castState{spell: totemPotent(*d.Pulse, owner.CMTotem[totemPotency]), caster: owner.ServerID, from: n}
	cs.spell.Def.Target = TargetSelf // its others are its targets, picked here
	cs.others = w.totemTargetsLocked(ts, cs, now)
	fx := d.Pulse.FX
	var shown []EntityID
	for _, id := range cs.others {
		if len(shown) == areaShown {
			break
		}
		shown = append(shown, id)
	}
	target := n.ServerID
	if len(shown) > 0 {
		target = shown[0]
	}
	w.broadcastNPCCastLocked(n, target, 0, fx, shown...)
	if len(cs.others) == 0 {
		return
	}
	w.landOthersLocked(cs, owner, w.findSessionByEntityIDLocked(owner.ServerID), now)
}

// totemTargetsLocked is who a pulse lands on (the file's doc), the nearest
// first. Must be called with the lock held.
func (w *World) totemTargetsLocked(ts *totemState, cs *castState, now time.Time) []EntityID {
	owner, n, d := ts.owner, ts.npc, ts.def
	r := d.Radius * float32(100+max(owner.CMTotem[totemReach], 0)) / 100
	near := func(world uint8, x, y, z float32) (float32, bool) {
		dd := dist3(x, y, z, n.X, n.Y, n.Z)
		return dd, world == n.World && dd <= r
	}
	var out []areaNear
	has := func(id EntityID) bool {
		for _, a := range out {
			if a.id == id {
				return true
			}
		}
		return false
	}
	add := func(id EntityID, world uint8, x, y, z float32) {
		if dd, ok := near(world, x, y, z); ok && !has(id) {
			out = append(out, areaNear{id, dd})
		}
	}
	harmful := cs.spell.Def.Harmful || d.Targets == database.TotemCreatures
	if harmful {
		cs.spell.Def.Harmful = true
		out = append(out, w.areaCreaturesLocked(owner, cs, n.X, n.Y, n.Z, r, now)...)
		for _, id := range w.SpatialIndex.QueryRadius(n.X, n.Z, r) {
			if t := w.Players[id]; t != nil && owner.pvpFoe(t) {
				add(t.ServerID, t.World, t.X, t.Y, t.Z)
			}
		}
	} else {
		rez := cs.spell.Def.Resurrects() > 0
		var members []*Player
		has := w.spellGroupHasLocked(owner) // in a raid its owner's group of four (raidgroupspells.go)
		if rez || d.Targets == database.TotemFriendly {
			has = nil // a rez is the whole raid's; a friendly totem's every friend near
		}
		if d.Targets == database.TotemFriendly {
			for _, id := range w.SpatialIndex.QueryRadius(n.X, n.Z, r) {
				if t := w.Players[id]; t != nil && !owner.pvpFoe(t) && SamePlace(t, owner) {
					members = append(members, t)
				}
			}
		} else {
			for _, m := range w.groupMembersLocked(owner) {
				if has == nil || has(m.ServerID) {
					members = append(members, m)
				}
			}
		}
		if len(members) == 0 {
			members = []*Player{owner}
		}
		for _, m := range append(members, owner) {
			if m.IsDead() && !rez {
				continue
			}
			if w.instanceOfLocked(m.ServerID) != owner.instanceKey() {
				continue
			}
			add(m.ServerID, m.World, m.X, m.Y, m.Z)
			if pet := w.petOfLocked(m); pet != nil && !pet.Dead {
				add(pet.ServerID, pet.World, pet.X, pet.Y, pet.Z)
			}
		}
		for _, id := range w.groupMercsOfLocked(owner, nil, 0, has) {
			if m := w.NPCs[id]; m != nil && !m.Dead {
				add(m.ServerID, m.World, m.X, m.Y, m.Z)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].dist < out[j].dist })
	ids := make([]EntityID, len(out))
	for i, a := range out {
		ids[i] = a.id
	}
	return ids
}

// KeptTotem is a totem as a keep restart carries it.
type KeptTotem struct {
	Spell int        `json:"spell"`
	HP    int        `json:"hp"`
	Place [4]float32 `json:"place"`
	World uint8      `json:"world"`
	// PulseIn is how long until its next pulse, ms
	PulseIn int64 `json:"pulse_in_ms"`
}

// keptTotemsLocked is p's totems as a restart carries them, oldest first. Must
// be called with the lock held.
func (w *World) keptTotemsLocked(p *Player, now time.Time) []KeptTotem {
	var out []KeptTotem
	for _, t := range w.totemsOfLocked(p) {
		n := t.npc
		if n.Dead {
			continue
		}
		out = append(out, KeptTotem{Spell: t.def.Spell, HP: n.HP, Place: [4]float32{n.X, n.Y, n.Z, n.Facing}, World: n.World,
			PulseIn: max(0, t.nextPulse.Sub(now).Milliseconds())})
	}
	return out
}

// RestoreTotems plants the session's player's totems a restart carried again,
// where they stood with their hit points, by their rows as they are now (a
// totem whose row is gone is not). It reports how many.
func (w *World) RestoreTotems(sess *session.Session, kept []KeptTotem, now time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() {
		return 0
	}
	n := 0
	for _, k := range kept {
		d := TotemDefOf(k.Spell)
		if d == nil || k.World != p.World || k.HP <= 0 {
			continue
		}
		d2 := *d
		d2.Pulse = nil // no pulse at the putting back: its next is kept
		ts := w.plantTotemLocked(p, nil, &d2, now)
		if ts == nil {
			continue
		}
		ts.def = d
		ts.npc.HP = min(k.HP, ts.npc.MaxHP)
		oldX, oldZ := ts.npc.X, ts.npc.Z
		ts.npc.X, ts.npc.Y, ts.npc.Z, ts.npc.Facing = k.Place[0], k.Place[1], k.Place[2], k.Place[3]
		ts.npc.SpawnX, ts.npc.SpawnY, ts.npc.SpawnZ, ts.npc.SpawnFacing = ts.npc.X, ts.npc.Y, ts.npc.Z, ts.npc.Facing
		w.SpatialIndex.Update(ts.npc.ServerID, oldX, oldZ, ts.npc.X, ts.npc.Z)
		ts.nextPulse = now.Add(time.Duration(k.PulseIn) * time.Millisecond)
		n++
	}
	w.totemBarLocked(p, sess)
	return n
}

// TotemsOf is the session's player's totems' names and hit points, oldest
// first (/totems, the tests).
func (w *World) TotemsOf(sess *session.Session) []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	var out []string
	for _, t := range w.totemsOfLocked(p) {
		out = append(out, fmt.Sprintf("%s %d/%d", t.npc.Name, t.npc.HP, t.npc.MaxHP))
	}
	return out
}
