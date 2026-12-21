package entity

import (
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The resurrection spells (resurrect.go; a GM's review, F3 pass 19): a rez
// offers back its printed share of the debt its target's latest death added,
// once per death, to a target dead or released in range, and gives it on the
// target's Yes alone, with the trip its offer names (jibrish, 2026-12-07).

// rezRig is a level 50 cleric (Gnolie), a level 49 warrior (Bran) six steps
// off and a second cleric (Liss), each in a session and each in the others'
// view; beside them Liss's pet and a crab, in Gnolie's view.
type rezRig struct {
	w          *World
	sa, sb, sc *session.Session
	a, b, c    *Player
	t0         time.Time
}

// the ids the players see each other, the pet and the crab by
const (
	rezA    = 0x00AA0001
	rezB    = 0x00BB0002
	rezC    = 0x00CC0003
	rezPet  = 0x00DD0004
	rezCrab = 0x00EE0005
)

func newRezRig(t *testing.T) *rezRig {
	t.Helper()
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	enter := func(n byte, p *Player, own uint32) *session.Session {
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, n), Port: 7000 + int(n)}, uint32(n), 1, 1, 2, true)
		w.Players[p.ServerID] = p
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		s.SetPlayerObjectID(own)
		return s
	}
	a := &Player{ServerID: 1001, CharServerID: 71, Name: "Gnolie", Class: 9, Level: 50, HP: 900, MaxHP: 900, Power: 800, MaxPower: 800,
		X: 100, Y: 10, Z: 100}
	b := &Player{ServerID: 1002, CharServerID: 72, Name: "Bran", Class: 0, Level: 49, HP: 1200, MaxHP: 1200, Power: 300, MaxPower: 300,
		X: 106, Y: 10, Z: 100}
	c := &Player{ServerID: 1003, CharServerID: 73, Name: "Liss", Class: 9, Level: 50, HP: 900, MaxHP: 900, Power: 800, MaxPower: 800,
		X: 100, Y: 10, Z: 106}
	r := &rezRig{w: w, a: a, b: b, c: c, t0: time.Unix(1_800_000_000, 0)}
	r.sa, r.sb, r.sc = enter(21, a, rezA), enter(22, b, rezB), enter(23, c, rezC)
	pet := &NPC{ServerID: 3001, Name: "Fire Elemental ", Level: 39, HP: 2340, MaxHP: 2340, Owner: c.ServerID, X: 102, Y: 10, Z: 104}
	crab := &NPC{ServerID: 3002, Name: "Desert Crab", Level: 34, HP: 2040, MaxHP: 2040, NPCType: 0x0100, X: 98, Y: 10, Z: 98}
	w.NPCs[pet.ServerID], w.NPCs[crab.ServerID] = pet, crab
	see := func(s *session.Session, ids map[EntityID]uint32) {
		vs := GetOrCreateVisibility(s)
		i := 0
		for e, o := range ids {
			vs.ChannelEntity[i], vs.ChannelObjectID[i] = e, o
			i++
		}
	}
	see(r.sa, map[EntityID]uint32{b.ServerID: rezB, c.ServerID: rezC, pet.ServerID: rezPet, crab.ServerID: rezCrab})
	see(r.sb, map[EntityID]uint32{a.ServerID: rezA, c.ServerID: rezC})
	see(r.sc, map[EntityID]uint32{a.ServerID: rezA, b.ServerID: rezB})
	return r
}

func (r *rezRig) at(d time.Duration) time.Time { return r.t0.Add(d) }

// die is p's death at d, by the death path.
func (r *rezRig) die(p *Player, s *session.Session, d time.Duration) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.playerDiedLocked(s, p, r.at(d))
}

// respawn runs the respawn at d: the dead whose 15 s are over stand again.
// A risen player's slots are let go on every client (pvp.go pvpRiseLocked) and made
// anew by the next visibility pass; the rig puts them back under the ids it knows.
func (r *rezRig) respawn(d time.Duration) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	type slots struct {
		e []EntityID
		o []uint32
	}
	kept := map[*session.Session]slots{}
	for _, s := range []*session.Session{r.sa, r.sb, r.sc} {
		vs := GetOrCreateVisibility(s)
		kept[s] = slots{append([]EntityID(nil), vs.ChannelEntity...), append([]uint32(nil), vs.ChannelObjectID...)}
	}
	r.w.playerRespawnSystem(r.at(d))
	for s, k := range kept {
		vs := GetOrCreateVisibility(s)
		vs.ChannelEntity, vs.ChannelObjectID = k.e, k.o
	}
}

// land runs the casts whose landing has come by d.
func (r *rezRig) land(d time.Duration) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.castSystem(r.at(d))
}

// cast begins spell from s's player at target at d and lands it; it reports
// whether it began.
func (r *rezRig) cast(s *session.Session, spell CastSpell, target uint32, d time.Duration) bool {
	if !r.w.StartCast(s, spell, target, r.at(d)) {
		return false
	}
	r.land(d + spell.CastTime + castLand)
	return true
}

// wall stands a wall between Gnolie (x 100) and Bran (x 106), through
// everything: out of each other's sight (sight.go), Liss still in Gnolie's.
func (r *rezRig) wall() { r.w.SetGround(sightGround{wallAt(103)}) }

// answer is s's player's answer to its rez's offer at d (the 0x00D4).
func (r *rezRig) answer(s *session.Session, yes bool, d time.Duration) (world uint8, x, y, z float32, ok bool) {
	return r.w.TakeRezReturn(s, yes, r.at(d))
}

// prompts records each prompt the offer's hook shows Bran.
func (r *rezRig) prompts() *[]string {
	var out []string
	r.w.OnRezOffer(func(s *session.Session, prompt string) {
		if s == r.sb {
			out = append(out, prompt)
		}
	})
	return &out
}

// linesOf is every line in msgs, plain and coloured.
func linesOf(msgs [][]byte) []string {
	var out []string
	for _, m := range msgs {
		if op := opOfMsg(m); op == protocol.OpcodeClientMessage || op == protocol.OpcodeColoredChat {
			out = append(out, chatText(m))
		}
	}
	return out
}

// debtsOf is every debt 0x00D9 told in msgs.
func debtsOf(msgs [][]byte) []uint32 {
	var out []uint32
	for _, m := range msgs {
		if len(m) >= 6 && opOfMsg(m) == protocol.OpcodeExpDebt {
			out = append(out, binary.LittleEndian.Uint32(m[2:]))
		}
	}
	return out
}

func hasLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

// The rez spells as the production server's records have them (cast 5, recast 1, range
// 30, the 16880 of their record; Renew's range 0, no limit), with
// EQOA-Data's lines.
func rezSpell(id int, name, line string, power int, rng float32) CastSpell {
	return CastSpell{SpellID: id, DisplayIndex: id % 50, Level: 20, Scope: 1, Name: name, CastTime: 5 * time.Second,
		Recast: time.Second, PowerCost: power, Range: rng, Def: ParseSpellNamed(name, line, line)}
}

func revive() CastSpell {
	return rezSpell(700209, "Revive", "Target, Ressurect Player: restore 20% experience debt", 100, 30)
}

func renew() CastSpell {
	return rezSpell(453, "Renew", "Target, Ressurect Player: restore 10% experience debt", 100, 0)
}

func faithsRevival() CastSpell {
	return rezSpell(700887, "Faith's Revival", "Self, Ressurect Player: restore 20% experience debt", 100, 30)
}

// refusedNoRez checks a rez refused as it began: the fizzle's brief cast,
// the red line, nothing taken.
func refusedNoRez(t *testing.T, began bool, msgs [][]byte, want string, p *Player, power, lockouts int) {
	t.Helper()
	if began {
		t.Fatalf("begun; want %q", want)
	}
	if len(msgs) != 2 || opOfMsg(msgs[0]) != protocol.OpcodeCastingCombat || opOfMsg(msgs[1]) != protocol.OpcodeColoredChat {
		t.Fatalf("sent %x, want the fizzle and a line", msgs)
	}
	if ms := binary.LittleEndian.Uint32(msgs[0][11:]); ms != uint32(charmFizzle/time.Millisecond) {
		t.Errorf("the fizzle lasts %d ms", ms)
	}
	if got := chatText(msgs[1]); got != want || !strings.HasSuffix(string(msgs[1]), string(castRefusalRGB[:])) {
		t.Errorf("the line %q (%x), want %q in red", got, msgs[1], want)
	}
	if p.Power != power || len(p.Lockouts) != lockouts {
		t.Errorf("power %d (was %d), lockouts %d (were %d)", p.Power, power, len(p.Lockouts), lockouts)
	}
}

// jibrish, 2026-12-07: "The xp debt removal AND the travel should only apply
// on confirmation." Bran dies at level 49 (the chart's 6,137,969) and Gnolie's
// Revive lands on the body 8.4 s later: an offer, and nothing more. Bran owes
// all of it, the chance is whole and kept as table charrez keeps it, the body
// lies where it fell; Bran is told the offer in full and shown the prompt by
// its kind, Gnolie is told which kind it offered, its power spent. Bran's Yes
// then takes 20% off, spends the chance, sends 0x00D9 with the new debt and a
// line to each; a second Yes does nothing.
func TestARezTakesItsShareOnlyOnItsYes(t *testing.T) {
	r := newRezRig(t)
	prompts := r.prompts()
	r.die(r.b, r.sb, 0)
	if r.b.Debt != 6137969 || r.b.Rez.Debt != 6137969 {
		t.Fatalf("after the death: debt %d, chance %+v", r.b.Debt, r.b.Rez)
	}
	chance := r.b.Rez
	drain(r.sa)
	drain(r.sb)
	if !r.cast(r.sa, revive(), rezB, 2*time.Second) {
		t.Fatal("the rez at the body did not begin")
	}
	if r.b.Debt != 6137969 || r.b.Rez != chance || !r.b.IsDead() {
		t.Fatalf("after the cast: Bran owes %d, chance %+v, dead %v; want all of it, the chance whole, the body down", r.b.Debt, r.b.Rez, r.b.IsDead())
	}
	if row, _ := r.w.SavedRez(r.b.ServerID, r.at(8*time.Second)); row.Debt != 6137969 {
		t.Errorf("the chance kept as %+v while the offer waits", row)
	}
	if r.a.Power != 700 {
		t.Errorf("Gnolie's power %d, want 700: the cast spends it", r.a.Power)
	}
	toB, toA := drain(r.sb), drain(r.sa)
	if d := debtsOf(toB); len(d) != 0 {
		t.Errorf("0x00D9 to Bran at the cast: %v", d)
	}
	if !hasLine(linesOf(toB), "Gnolie offers to resurrect you here at their side, giving back 1227594 of your experience debt. Yes takes it; No keeps your chance for a later rez.") {
		t.Errorf("Bran told %q", linesOf(toB))
	}
	if !hasLine(linesOf(toA), "Your Revive offers Bran a resurrection here at your side.") {
		t.Errorf("Gnolie told %q", linesOf(toA))
	}
	if len(*prompts) != 1 || (*prompts)[0] != "Here, beside the caster: Gnolie " {
		t.Errorf("the prompts %q", *prompts)
	}

	if _, _, _, _, ok := r.answer(r.sb, true, 10*time.Second); !ok {
		t.Fatal("the Yes led nowhere")
	}
	want := 6137969 - 1227594 // 20% of the death's debt, rounded
	if r.b.Debt != want || r.b.Rez != (RezChance{}) {
		t.Fatalf("after the Yes: Bran owes %d (want %d), chance %+v", r.b.Debt, want, r.b.Rez)
	}
	toB, toA = drain(r.sb), drain(r.sa)
	if d := debtsOf(toB); len(d) != 1 || d[0] != uint32(want) {
		t.Errorf("0x00D9 to Bran %v, want [%d]", d, want)
	}
	if !hasLine(linesOf(toB), "Gnolie's Revive took 1227594 off your experience debt (4910375 left).") {
		t.Errorf("Bran told %q", linesOf(toB))
	}
	if !hasLine(linesOf(toA), "Your Revive took 1227594 off Bran's experience debt.") {
		t.Errorf("Gnolie told %q", linesOf(toA))
	}
	if _, _, _, _, ok := r.answer(r.sb, true, 11*time.Second); ok || r.b.Debt != want {
		t.Errorf("a second Yes: %v, Bran owes %d", ok, r.b.Debt)
	}
}

// The ticket: a player not ready for the trip said No and lost the rez. Now a
// No leaves the chance as it was: Bran owes all of it, is told the chance
// stays open, Gnolie that it was declined; Liss's rez a minute later offers
// again, and its Yes gives the share back. An offer that runs out unanswered
// leaves it too: a Yes past its time is told so and takes nothing, and a rez
// after it offers again.
func TestADeclinedRezLeavesTheChance(t *testing.T) {
	r := newRezRig(t)
	prompts := r.prompts()
	r.die(r.b, r.sb, 0)
	chance := r.b.Rez
	if !r.cast(r.sa, revive(), rezB, 2*time.Second) {
		t.Fatal("not begun")
	}
	drain(r.sa)
	drain(r.sb)
	if _, _, _, _, ok := r.answer(r.sb, false, 10*time.Second); ok {
		t.Fatal("the No led somewhere")
	}
	if r.b.HP != 0 || r.b.Power != 300 {
		t.Error("declining the offer changed HP or power")
	}
	if r.b.Debt != 6137969 || r.b.Rez != chance || r.b.RezReturn != (RezReturn{}) {
		t.Fatalf("after the No: Bran owes %d, chance %+v, offer %+v", r.b.Debt, r.b.Rez, r.b.RezReturn)
	}
	if !hasLine(linesOf(drain(r.sb)), "You decline Gnolie's resurrection. Your chance of one stays open for 30 more minutes.") {
		t.Error("Bran not told the chance stays")
	}
	if !hasLine(linesOf(drain(r.sa)), "Bran declines your resurrection.") {
		t.Error("Gnolie not told")
	}
	if !r.cast(r.sc, revive(), rezB, time.Minute) {
		t.Fatalf("a rez after the No was refused: %q", linesOf(drain(r.sc)))
	}
	if len(*prompts) != 2 || (*prompts)[1] != "Here, beside the caster: Liss " {
		t.Fatalf("the prompts %q", *prompts)
	}
	if _, _, _, _, ok := r.answer(r.sb, true, time.Minute+10*time.Second); !ok || r.b.Debt != 6137969-1227594 {
		t.Fatalf("the Yes to Liss's: %v, Bran owes %d", ok, r.b.Debt)
	}

	late := newRezRig(t)
	late.die(late.b, late.sb, 0)
	late.cast(late.sa, revive(), rezB, 2*time.Second)
	until := late.b.RezReturn.Until
	late.respawn(PlayerRespawnDelay)
	late.b.HP, late.b.Power = 875, 77
	drain(late.sb)
	if _, _, _, _, ok := late.w.TakeRezReturn(late.sb, true, until); ok || late.b.Debt != 6137969 || late.b.Rez.Debt != 6137969 {
		t.Fatalf("a Yes past its time: %v, Bran owes %d, chance %+v", ok, late.b.Debt, late.b.Rez)
	}
	if !hasLine(linesOf(drain(late.sb)), "That offer of a resurrection has passed.") {
		t.Error("Bran not told the offer passed")
	}
	if late.b.HP != 875 || late.b.Power != 77 {
		t.Error("expired offer changed HP or power")
	}
	if !late.cast(late.sa, revive(), rezB, 3*time.Minute) {
		t.Fatalf("a rez after an offer ran out was refused: %q", linesOf(drain(late.sa)))
	}
	if _, _, _, _, ok := late.answer(late.sb, true, 3*time.Minute+10*time.Second); !ok || late.b.Debt != 6137969-1227594 {
		t.Errorf("the Yes to the later rez: %v, Bran owes %d", ok, late.b.Debt)
	}
}

// jibrish, 2026-12-07: "if in line of site rez you on top of the casters head
// briefly". Gnolie sees Bran's body six steps off: the offer is here beside
// the caster, and its Yes, Gnolie a step away from where it cast, brings Bran
// back to life over where Gnolie stands now, rezAbove over its feet, to drop
// beside it. Gnolie gone from the world by the Yes: where it stood as it cast.
func TestARezInSightSetsItsTargetBesideItsCaster(t *testing.T) {
	r := newRezRig(t)
	r.die(r.b, r.sb, 0)
	r.cast(r.sa, revive(), rezB, 2*time.Second)
	if o := r.b.RezReturn; o.Kind != RezHere || o.X != 100 || o.Z != 100 || o.CasterID != r.a.ServerID {
		t.Fatalf("the offer %+v, want here beside Gnolie", o)
	}
	r.a.X, r.a.Y, r.a.Z = 101, 11, 99
	world, x, y, z, ok := r.answer(r.sb, true, 10*time.Second)
	if !ok || world != 0 || x != 101 || y != 11+rezAbove || z != 99 {
		t.Fatalf("the Yes: %v to (%v, %v, %v) world %d, want over Gnolie at (101, %v, 99)", ok, x, y, z, world, 11+rezAbove)
	}
	if r.b.respawnPending() || r.b.HP != 240 || r.b.Power != 0 || r.b.Debt != 6137969-1227594 {
		t.Errorf("after the Yes: dead %v, HP %d, power %d, owes %d", r.b.respawnPending(), r.b.HP, r.b.Power, r.b.Debt)
	}

	gone := newRezRig(t)
	gone.die(gone.b, gone.sb, 0)
	gone.cast(gone.sa, revive(), rezB, 2*time.Second)
	delete(gone.w.Players, gone.a.ServerID)
	if world, x, y, z, ok := gone.answer(gone.sb, true, 10*time.Second); !ok || world != 0 || x != 100 || y != 10+rezAbove || z != 100 {
		t.Errorf("Gnolie gone: %v to (%v, %v, %v) world %d, want where it cast", ok, x, y, z, world)
	}
}

// jibrish, 2026-12-07: "it should if OUT OF LINE OF SITE OF THE REZZER send you
// back when accepted". A wall stands between Gnolie and Bran's body: the offer
// is back to where Bran died, its prompt says so, and its Yes leads there with
// the share. Bran, risen at its bind point and the way back to the body taken
// at a town's board since (TakeDeathPlace), out of sight still: the offer is
// where it stands, and its Yes gives the share and moves no one.
func TestARezOutOfSightSendsItsTargetBack(t *testing.T) {
	r := newRezRig(t)
	r.wall()
	prompts := r.prompts()
	r.die(r.b, r.sb, 0)
	drain(r.sb)
	r.cast(r.sa, revive(), rezB, 2*time.Second)
	if o := r.b.RezReturn; o.Kind != RezBack || o.X != 106 || o.Z != 100 {
		t.Fatalf("the offer %+v, want back to the body", o)
	}
	if len(*prompts) != 1 || (*prompts)[0] != "Back to where you died: Gnolie " {
		t.Errorf("the prompts %q", *prompts)
	}
	if !hasLine(linesOf(drain(r.sb)), "Gnolie offers to resurrect you back to where you died, giving back 1227594 of your experience debt. Yes takes it; No keeps your chance for a later rez.") {
		t.Error("Bran not told the kind")
	}
	world, x, y, z, ok := r.answer(r.sb, true, 10*time.Second)
	if !ok || world != 0 || x != 106 || y != 10 || z != 100 || r.b.respawnPending() || r.b.Debt != 6137969-1227594 {
		t.Fatalf("the Yes: %v to (%v, %v, %v) world %d; dead %v, owes %d", ok, x, y, z, world, r.b.respawnPending(), r.b.Debt)
	}

	s := newRezRig(t)
	s.wall()
	stays := s.prompts()
	s.die(s.b, s.sb, 0)
	s.respawn(PlayerRespawnDelay)
	s.b.Rez.Placed = false // the board's way back taken (TakeDeathPlace)
	s.b.HP, s.b.Power = 800, 14
	s.cast(s.sa, revive(), rezB, 20*time.Second)
	if o := s.b.RezReturn; o.Kind != RezStay || len(*stays) != 1 || (*stays)[0] != "Where you stand: Gnolie " {
		t.Fatalf("no place left: the offer %+v, prompts %q", o, *stays)
	}
	if _, _, _, _, ok := s.answer(s.sb, true, 30*time.Second); ok || s.b.Debt != 6137969-1227594 || s.b.Rez != (RezChance{}) {
		t.Errorf("its Yes: moved %v, owes %d, chance %+v", ok, s.b.Debt, s.b.Rez)
	}
	if s.b.HP != 240 || s.b.Power != 0 {
		t.Errorf("rez in place gave %d HP and %d power", s.b.HP, s.b.Power)
	}
}

// The prompt's text: its kind first, the caster's name, a space for the one
// Msg00D3 loses, and never more than its 63 bytes, the kind whole.
func TestTheRezPromptNamesItsKind(t *testing.T) {
	for _, c := range []struct {
		caster string
		kind   RezKind
		want   string
	}{
		{"Gnolie", RezBack, "Back to where you died: Gnolie "},
		{"Gnolie", RezHere, "Here, beside the caster: Gnolie "},
		{"Gnolie", RezStay, "Where you stand: Gnolie "},
		{strings.Repeat("x", 80), RezHere, "Here, beside the caster: " + strings.Repeat("x", 37) + " "},
	} {
		got := RezPrompt(c.caster, c.kind)
		if got != c.want || len(got) > rezPromptRoom {
			t.Errorf("%q %d: %q (%d bytes), want %q", c.caster, c.kind, got, len(got), c.want)
		}
	}
}

// One offer at a time, and once per death: a second rez while the first's
// offer waits is refused as it begins (the fizzle, the red line, no power, no
// lockout), so no later rez can change the box Bran is answering; after the
// Yes a third is refused as having nothing to recover. Of two begun before
// either lands, the second lands on the first's offer: its power spent, its
// caster told, the first's offer and Bran's debt as they were.
func TestASecondRezDoesNothing(t *testing.T) {
	r := newRezRig(t)
	r.die(r.b, r.sb, 0)
	if !r.cast(r.sa, revive(), rezB, 2*time.Second) {
		t.Fatal("the first rez did not begin")
	}
	drain(r.sc)
	power, lockouts := r.c.Power, len(r.c.Lockouts)
	began := r.w.StartCast(r.sc, revive(), rezB, r.at(10*time.Second))
	refusedNoRez(t, began, drain(r.sc), "Bran already has a resurrection offered, waiting for their answer.", r.c, power, lockouts)
	if r.b.RezReturn.Caster != "Gnolie" || r.b.Debt != 6137969 {
		t.Errorf("after the refused rez: offer %+v, Bran owes %d", r.b.RezReturn, r.b.Debt)
	}
	r.respawn(PlayerRespawnDelay) // standing again: a Yes raises no body, which every view would make anew
	r.answer(r.sb, true, 16*time.Second)
	debt := r.b.Debt
	if debt != 6137969-1227594 {
		t.Errorf("after the Yes Bran owes %d", debt)
	}
	drain(r.sa)
	power, lockouts = r.a.Power, len(r.a.Lockouts)
	began = r.w.StartCast(r.sa, revive(), rezB, r.at(20*time.Second))
	refusedNoRez(t, began, drain(r.sa), "Bran has no experience to recover.", r.a, power, lockouts)
	if r.b.Debt != debt {
		t.Errorf("Bran owes %d after the third rez, want %d", r.b.Debt, debt)
	}

	r2 := newRezRig(t)
	r2.die(r2.b, r2.sb, 0)
	if !r2.w.StartCast(r2.sa, revive(), rezB, r2.at(time.Second)) || !r2.w.StartCast(r2.sc, revive(), rezB, r2.at(2*time.Second)) {
		t.Fatal("the two rezzes did not both begin")
	}
	r2.land(7400 * time.Millisecond) // Gnolie's
	offer := r2.b.RezReturn
	drain(r2.sc)
	r2.land(8400 * time.Millisecond) // Liss's
	if offer.Caster != "Gnolie" || r2.b.RezReturn != offer || r2.b.Debt != 6137969 {
		t.Errorf("after the second landed: offer %+v (was %+v), Bran owes %d", r2.b.RezReturn, offer, r2.b.Debt)
	}
	if r2.c.Power != 700 {
		t.Errorf("Liss's power %d, want 700: a rez that lands spends it", r2.c.Power)
	}
	if !hasLine(linesOf(drain(r2.sc)), "Bran already has a resurrection offered, waiting for their answer.") {
		t.Error("Liss was not told hers found an offer waiting")
	}
	if _, _, _, _, ok := r2.answer(r2.sb, true, 9*time.Second); !ok || r2.b.Debt != 6137969-1227594 {
		t.Errorf("the Yes to Gnolie's: %v, Bran owes %d", ok, r2.b.Debt)
	}
}

// The latest death alone: Bran dies at 30 (738,036), stands again, and dies
// at 31 (862,615). A rez's Yes gives back 20% of the second death's debt, not
// of both and not of the first. So does one begun on the first death's chance
// that lands after the second death.
func TestASecondDeathRetiresTheFirst(t *testing.T) {
	want := 738036 + 862615 - 172523
	r := newRezRig(t)
	r.b.Level = 30
	r.die(r.b, r.sb, 0)
	r.respawn(15 * time.Second)
	r.b.Level = 31
	r.die(r.b, r.sb, time.Minute)
	if r.b.Debt != 738036+862615 || r.b.Rez.Debt != 862615 {
		t.Fatalf("after two deaths: debt %d, chance %+v", r.b.Debt, r.b.Rez)
	}
	if !r.cast(r.sa, revive(), rezB, time.Minute+2*time.Second) {
		t.Fatal("not begun")
	}
	r.answer(r.sb, true, time.Minute+10*time.Second)
	if r.b.Debt != want {
		t.Errorf("Bran owes %d, want %d: 20%% of the latest death's 862615 alone", r.b.Debt, want)
	}

	r2 := newRezRig(t)
	r2.b.Level = 30
	r2.die(r2.b, r2.sb, 0)
	r2.respawn(15 * time.Second)
	if !r2.w.StartCast(r2.sa, revive(), rezB, r2.at(20*time.Second)) {
		t.Fatal("the rez on the first death's chance did not begin")
	}
	r2.b.Level = 31
	r2.die(r2.b, r2.sb, 22*time.Second)
	r2.land(26400 * time.Millisecond)
	r2.answer(r2.sb, true, 30*time.Second)
	if r2.b.Debt != want {
		t.Errorf("a rez landing after the second death: Bran owes %d, want %d", r2.b.Debt, want)
	}
}

// Below level 6 a death adds no debt, and a rez still offers its target the
// way back to where it died (petition 1051: "Even if the character
// has no debt to clear, they should still get the popup to get back to where
// they last died IF eligible to rez"): the cast lands out of Gnolie's sight,
// CLIENT's prompt goes (the hook) by its kind, the chance kept; a Yes in its
// time leads back to the body (the target back to life when it still lies
// dead) and spends it, a No or a late answer nowhere. The control: a player
// who never died has nothing to offer, and is refused as ever.
func TestARezOffersTheWayBackDebtOrNone(t *testing.T) {
	r := newRezRig(t)
	r.wall()
	offered := r.prompts()
	r.b.Level = 5
	r.die(r.b, r.sb, 0)
	if r.b.Debt != 0 || !r.b.Rez.returns(r.at(time.Second)) || r.b.Rez.X != 106 || r.b.Rez.Z != 100 {
		t.Fatalf("a level 5 death: debt %d, chance %+v", r.b.Debt, r.b.Rez)
	}
	chance := r.b.Rez
	drain(r.sa)
	drain(r.sb)
	if !r.cast(r.sa, revive(), rezB, 2*time.Second) {
		t.Fatalf("the rez was refused: %q", linesOf(drain(r.sa)))
	}
	if len(*offered) != 1 || (*offered)[0] != "Back to where you died: Gnolie " || r.b.RezReturn.Until.IsZero() || r.b.Rez != chance {
		t.Fatalf("the offer: %q, return %+v, chance %+v", *offered, r.b.RezReturn, r.b.Rez)
	}
	if !hasLine(linesOf(drain(r.sb)), "Gnolie offers to resurrect you back to where you died, with no experience debt to give back. Yes takes it; No keeps your chance for a later rez.") {
		t.Error("Bran not told the offer")
	}
	if !r.b.respawnPending() {
		t.Fatal("not dead before the answer")
	}
	world, x, _, z, ok := r.w.TakeRezReturn(r.sb, true, r.at(10*time.Second))
	if !ok || world != 0 || x != 106 || z != 100 || r.b.respawnPending() || r.b.HP != 240 || r.b.Power != 0 || r.b.Rez != (RezChance{}) {
		t.Fatalf("the Yes: %v (%v, %v) world %d; dead %v, HP %d, power %d, chance %+v", ok, x, z, world, r.b.respawnPending(), r.b.HP, r.b.Power, r.b.Rez)
	}
	if _, _, _, _, ok := r.w.TakeRezReturn(r.sb, true, r.at(11*time.Second)); ok {
		t.Fatal("a second Yes led back again")
	}

	r2 := newRezRig(t)
	r2.w.OnRezOffer(func(*session.Session, string) {})
	r2.die(r2.b, r2.sb, 0)
	r2.cast(r2.sa, revive(), rezB, 2*time.Second)
	if _, _, _, _, ok := r2.w.TakeRezReturn(r2.sb, false, r2.at(5*time.Second)); ok {
		t.Fatal("a No led back")
	}
	r2.cast(r2.sa, revive(), rezB, time.Minute+2*time.Second) // the chance kept by the No
	if until := r2.b.RezReturn.Until; until.IsZero() {
		t.Fatal("no offer after the No")
	} else if _, _, _, _, ok := r2.w.TakeRezReturn(r2.sb, true, until.Add(time.Second)); ok {
		t.Fatal("a late Yes led back")
	}

	r3 := newRezRig(t)
	drain(r3.sa)
	began := r3.w.StartCast(r3.sa, revive(), rezB, r3.at(2*time.Second))
	refusedNoRez(t, began, drain(r3.sa), "Bran has no experience to recover.", r3.a, 800, 0)
}

// Kept over a save and load, its time counted in the world only: Bran logs
// out ten minutes after its death (twenty left), and logs in three days
// later. A rez 19 minutes into that session offers the way back to the body,
// and its Yes a minute later, past the chance's 30 minutes, still takes the
// share; in another session from the same row, one 20 minutes and a second
// in is refused (ours: 30 minutes in the world). A chance spent is kept as no
// row at all.
func TestTheChanceIsKeptOverASaveAndLoad(t *testing.T) {
	db, err := database.NewSQLite(t.TempDir() + "/rez.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := database.NewSQLiteCharacterStore(db)

	r := newRezRig(t)
	r.die(r.b, r.sb, 0)
	row, ok := r.w.SavedRez(r.b.ServerID, r.at(10*time.Minute))
	if !ok || row != (database.RezRow{Debt: 6137969, LeftMS: 20 * 60 * 1000, Placed: true, X: 106, Y: 10, Z: 100}) {
		t.Fatalf("kept %+v (%v), want the death's debt, its place and twenty minutes", row, ok)
	}
	if err := store.SaveRez(r.b.CharServerID, row); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadRez(r.b.CharServerID)
	if err != nil || loaded != row {
		t.Fatalf("loaded %+v (%v), want %+v", loaded, err, row)
	}

	login := func() *rezRig {
		n := newRezRig(t)
		n.t0 = r.t0.Add(72 * time.Hour)
		n.b.Debt = 6137969 // characters.debt, as the logout kept it
		if !n.w.RestoreRez(n.sb, loaded, n.t0) {
			t.Fatal("the kept chance does not count at the login")
		}
		return n
	}
	r2 := login()
	r2.wall()
	if !r2.cast(r2.sa, revive(), rezB, 19*time.Minute) {
		t.Fatalf("a rez 19 minutes after the login was refused: %q", linesOf(drain(r2.sa)))
	}
	if b := r2.b.RezReturn; b.Kind != RezBack || b.X != 106 || b.Y != 10 || b.Z != 100 || b.Until.IsZero() { // petition 1130
		t.Fatalf("the way back after the login: %+v", b)
	}
	// the Yes as the chance's 30 minutes run out: judged as the offer was made
	if _, _, _, _, ok := r2.answer(r2.sb, true, 20*time.Minute+time.Second); !ok || r2.b.Debt != 6137969-1227594 {
		t.Fatalf("the Yes after the login: %v, Bran owes %d", ok, r2.b.Debt)
	}
	r3 := login()
	drain(r3.sa)
	began := r3.w.StartCast(r3.sa, revive(), rezB, r3.at(20*time.Minute+time.Second))
	// its window run out with its debt still owed: the caster is told so (Live petition 5414)
	refusedNoRez(t, began, drain(r3.sa), "Bran died too long ago: a resurrection gives back experience only within 30 minutes of a death.", r3.a, 800, 0)

	spent, ok := r2.w.SavedRez(r2.b.ServerID, r2.at(20*time.Minute))
	if !ok || spent != (database.RezRow{}) {
		t.Fatalf("a spent chance kept as %+v", spent)
	}
	if err := store.SaveRez(r2.b.CharServerID, spent); err != nil {
		t.Fatal(err)
	}
	if got, err := store.LoadRez(r2.b.CharServerID); err != nil || got != (database.RezRow{}) {
		t.Errorf("after a spent chance's save the row is %+v (%v)", got, err)
	}
	r4 := newRezRig(t)
	if r4.w.RestoreRez(r4.sb, database.RezRow{}, r4.t0) || r4.b.Rez != (RezChance{}) {
		t.Errorf("no row restores %+v", r4.b.Rez)
	}
}

// Petition 1130: "Resurrect spells should work on all levels, including
// level 60 res on level 1." A rez the workbook gives a lowest level still lands on a
// level 1, whose death left no debt: the way back is offered. The control: a buff of
// that level and lowest level does not take on it.
func TestALevel60RezReachesLevel1(t *testing.T) {
	r := newRezRig(t)
	offered := 0
	r.w.OnRezOffer(func(*session.Session, string) { offered++ })
	r.a.Level, r.b.Level = 60, 1
	r.die(r.b, r.sb, 0)
	rez := wbSpell(700761, 60, 1, "Reclamation", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"min_level":55,
		"effects":[{"id":"021D","type":"Ressurect Player","kind":"resurrect","rez_pct":-60}]}`)
	if rez.Def.Resurrects() != 60 {
		t.Fatalf("the rez's share: %d", rez.Def.Resurrects())
	}
	drain(r.sa)
	if !r.cast(r.sa, rez, rezB, 2*time.Second) {
		t.Fatalf("refused: %q", linesOf(drain(r.sa)))
	}
	if offered != 1 || r.b.RezReturn.Until.IsZero() {
		t.Errorf("the offer: %d, %+v", offered, r.b.RezReturn)
	}
	buff := wbSpell(971, 60, 1, "Test Ward", `{"v":1,"scope":"target","target_type":"Friendly","min_level":55,"duration_s":600,
		"effects":[{"kind":"stat","stat":"ac","amount":10}]}`)
	alive := &Player{ServerID: 1009, Name: "Newbie", Level: 1, HP: 100, MaxHP: 100}
	r.w.mu.Lock()
	r.w.landOnPlayerLocked(&castState{spell: buff, caster: r.a.ServerID}, r.a, r.sa, alive, r.at(time.Minute))
	r.w.mu.Unlock()
	if len(alive.Effects) != 0 {
		t.Errorf("the level 60 buff took on level 1")
	}
}

// Petition 1130: "One rez per death, if they die again they lose the ability to get
// rez'd from the previous death. Only the latest rez death location is saved." A death
// ends the offer of the one before it, unanswered, and its share; the next rez
// offers the latest place and a share of the latest debt, given once on its Yes.
func TestOnlyTheLatestDeathCounts(t *testing.T) {
	r := newRezRig(t)
	r.wall()
	r.w.OnRezOffer(func(*session.Session, string) {})
	r.die(r.b, r.sb, 0)
	if !r.cast(r.sa, revive(), rezB, 2*time.Second) || r.b.RezReturn.X != 106 {
		t.Fatalf("the first rez: %+v", r.b.RezReturn)
	}
	first := r.b.Debt
	r.respawn(20 * time.Second)
	r.b.X, r.b.Z = 500, 600
	r.die(r.b, r.sb, 30*time.Second)
	if r.b.RezReturn != (RezReturn{}) {
		t.Fatalf("the second death left the first's offer: %+v", r.b.RezReturn)
	}
	if _, _, _, _, ok := r.w.TakeRezReturn(r.sb, true, r.at(31*time.Second)); ok {
		t.Fatal("a Yes to the first offer led somewhere after a later death")
	}
	if r.b.Debt <= first {
		t.Fatalf("the second death added no debt: %d, was %d", r.b.Debt, first)
	}
	added, owed := r.b.Debt-first, r.b.Debt
	if !r.cast(r.sa, renew(), rezB, 40*time.Second) { // no recast of its own, unlike Revive
		t.Fatalf("the rez of the latest death was refused: %q", linesOf(drain(r.sa)))
	}
	if b := r.b.RezReturn; b.X != 500 || b.Z != 600 {
		t.Errorf("the way back: %+v, want the latest death's place", b)
	}
	if world, x, _, z, ok := r.answer(r.sb, true, 50*time.Second); !ok || world != 0 || x != 500 || z != 600 {
		t.Errorf("the Yes: %v to (%v, %v) world %d", ok, x, z, world)
	}
	if want := owed - (added*10+50)/100; r.b.Debt != want {
		t.Errorf("the second rez left %d owed, want %d: 10%% of the latest death's", r.b.Debt, want)
	}
	if r.b.Rez != (RezChance{}) {
		t.Errorf("the chance not spent: %+v", r.b.Rez)
	}
	drain(r.sa)
	if r.w.StartCast(r.sa, renew(), rezB, r.at(55*time.Second)) {
		t.Error("a second rez of one death began")
	}
}

// The lines read: every resurrection of EQOA-Data's lists as the production server
// keeps them, with the target word each has, nothing left unread and nothing
// harmful; and the other words a line may use. The controls: lines that are
// no rez, the "Renewal" pet heal and "Restorative" among them, read none.
func TestTheRezLinesRead(t *testing.T) {
	for _, c := range []struct {
		name, line string
		pct        int
		target     SpellTarget
	}{
		{"Revive", "Target, Ressurect Player: restore 20% experience debt", 20, TargetSingle},
		{"Resuscitate", "Target, Ressurect Player: restore 30% experience debt", 30, TargetSingle},
		{"Resurrection", "Target, Ressurect Player: restore 40% experience debt", 40, TargetSingle},
		{"Reviviscence", "Target, Ressurect Player: restore 50% experience debt", 50, TargetSingle},
		{"Reclamation", "Ressurect Player: restore 60% experience debt", 60, TargetSingle},
		{"Divine Revival", "Target, 80% REZ", 80, TargetSingle},
		{"Renew", "Target, Ressurect Player: restore 10% experience debt", 10, TargetSingle},
		{"Nature's Renewal", "Target, Ressurect Player: restore 25% experience debt", 25, TargetSingle},
		{"Reanimate", "Target, Ressurect Player: restore 10% experience debt", 10, TargetSingle},
		{"Faith's Revival", "Self, Ressurect Player: restore 20% experience debt", 20, TargetSelf},
		{"Faith's Reward", "Self, Ressurect Player: restore 30% experience debt", 30, TargetSelf},
		{"Faith's Boon", "Self, Ressurect Player: restore 40% experience debt", 40, TargetSelf},
		{"Faith's Succor", "Self, Ressurect Player: restore 50% experience debt", 50, TargetSelf},
		{"Faith's Renewal", "Self, Ressurect Player: restore 60% experience debt", 60, TargetSelf},
		{"a", "Target, Resurrect Player: restore 35% experience debt", 35, TargetSingle},
		{"b", "Target, 35% reduction rez", 35, TargetSingle},
		{"c", "Target, Rez 15%", 15, TargetSingle},
		{"d", "Target, Resurrection: 90% debt", 90, TargetSingle},
	} {
		d := ParseSpellNamed(c.name, c.line, "")
		if d.Resurrects() != c.pct || d.Target != c.target || len(d.Unread) != 0 || d.Harmful || len(d.Effects) != 1 {
			t.Errorf("%s %q: share %d, target %d, unread %q, harmful %v, effects %+v; want %d%%",
				c.name, c.line, d.Resurrects(), d.Target, d.Unread, d.Harmful, d.Effects, c.pct)
		}
	}
	for _, line := range []string{
		"Dispel Effect x3", "Pet, Increase Hitpoints by 539", "Target, Increase HP by 100",
		"Group, Increase HP per tic by 76 ; Increase 10% based on CHA", "Self, Increase FR & CR by 20, 30min",
		"Target, Decrease Hitpoints by 26 ; Increase 8% based on DEX", "Target, Resist Fire 25%", "",
	} {
		if d := ParseSpellNamed("Renewal", line, "Player Resurrection."); d.Resurrects() != 0 {
			t.Errorf("%q reads as a rez of %d%%", line, d.Resurrects())
		}
	}
}

// Every line of EQOA-Data's lists that says resurrect or rez reads as one,
// and no other line does: 14 of them (EQOA_DATA, else a sibling checkout).
func TestEQOADataRezLinesRead(t *testing.T) {
	n := 0
	for _, s := range eqoaDataSpells(t) {
		low := strings.ToLower(s.Line)
		says := strings.Contains(low, "ressurect") || strings.Contains(low, "rez")
		d := ParseSpell(s.Line, "")
		if (d.Resurrects() > 0) != says {
			t.Errorf("%s %q: rez %d%%", s.Name, s.Line, d.Resurrects())
		}
		if says {
			n++
		}
	}
	if n != 14 {
		t.Errorf("%d resurrection lines, want EQOA-Data's 14", n)
	}
}

// rezChoiceBoxOf is the last 0x0034 in msgs as Msg0034 reads it: its id, its
// question and its answers.
func rezChoiceBoxOf(msgs [][]byte) (id uint32, question string, answers []string, ok bool) {
	for _, m := range msgs {
		if opOfMsg(m) != protocol.OpcodeQuestPopupMulti || len(m) < 6 {
			continue
		}
		at := 6
		wide := func() string {
			if at+4 > len(m) {
				return ""
			}
			n := int(binary.LittleEndian.Uint32(m[at:]))
			at += 4
			var r []rune
			for i := 0; i < n && at+1 < len(m); i++ {
				r = append(r, rune(binary.LittleEndian.Uint16(m[at:])))
				at += 2
			}
			return string(r)
		}
		id, question, answers, ok = binary.LittleEndian.Uint32(m[2:]), wide(), nil, true
		if at < len(m) {
			n := int(m[at])
			at++
			for range n {
				answers = append(answers, wide())
			}
		}
	}
	return id, question, answers, ok
}

// selfRezRig is Bran, a paladin of 40, dead (2,662,682 of debt) and standing
// again at its bind point, and Gnolie dead too; Bran's Faith's Revival is
// cast at d, with target, and lands.
func selfRezRig(t *testing.T, target uint32, d time.Duration) *rezRig {
	t.Helper()
	r := newRezRig(t)
	r.b.Class, r.b.Level = 2, 40
	r.die(r.b, r.sb, 0) // 2,662,682
	r.die(r.a, r.sa, 0) // 6,658,528
	r.respawn(15 * time.Second)
	r.b.X, r.b.Z = 300, 300 // its bind point
	r.b.Power = 250         // recovered enough at bind for the repeat casts below
	r.w.OnRezOffer(func(*session.Session, string) { t.Errorf("a self rez showed CLIENT's resurrect prompt") })
	drain(r.sb)
	if !r.cast(r.sb, faithsRevival(), target, d) {
		t.Fatalf("target %#x: not begun: %q", target, linesOf(drain(r.sb)))
	}
	return r
}

// jibrish, 2026-12-07: "Offer way back OR stay, paladins choice". A paladin's
// "Self" rez is its own, whatever is targeted (Gnolie, or nothing): as it lands
// it asks Bran in a question box (0x0034, a PS2's labelled answers) whether to
// go back to where he died or stay, its share in the question, nothing taken
// yet and no 0x00D3. "Go back" takes 20% off and leads to the body; "Stay
// here" takes 20% off and moves no one; either spends the chance. CLIENT's
// resurrect prompt is never shown (selfRezRig). Gnolie's chance is left whole.
func TestAPaladinsSelfRezAsksBackOrStay(t *testing.T) {
	for _, target := range []uint32{rezA, 0xFFFFFFFF} {
		for _, pick := range []byte{0, 1} {
			r := selfRezRig(t, target, 20*time.Second)
			toB := drain(r.sb)
			box, q, answers, ok := rezChoiceBoxOf(toB)
			if !ok || !IsRezChoiceBox(box) || q != "Your Faith's Revival gives back 532536 of your experience debt. Go back to where you died, or stay here?" ||
				len(answers) != 2 || answers[0] != "Go back to where I died" || answers[1] != "Stay here" {
				t.Fatalf("target %#x: the box %#x %q %q (%v)", target, box, q, answers, ok)
			}
			if r.b.Debt != 2662682 || r.b.Rez.Debt != 2662682 || !r.b.RezReturn.Choice {
				t.Fatalf("target %#x: before the answer Bran owes %d, chance %+v, offer %+v", target, r.b.Debt, r.b.Rez, r.b.RezReturn)
			}
			r.b.HP, r.b.Power = 900, 195
			world, x, _, z, did := r.w.TakeRezChoice(r.sb, box, pick, r.at(30*time.Second))
			if r.b.HP != 240 || r.b.Power != 0 {
				t.Errorf("self rez option %d gave %d HP and %d power", pick, r.b.HP, r.b.Power)
			}
			want := RezChoseBack
			if pick == 1 {
				want = RezChoseStay
			}
			if did != want || (pick == 0 && (world != 0 || x != 106 || z != 100)) {
				t.Errorf("target %#x, answer %d: %d to (%v, %v) world %d, want %d to the body at (106, 100)", target, pick, did, x, z, world, want)
			}
			if r.b.Debt != 2662682-532536 || r.b.Rez != (RezChance{}) || r.b.RezReturn != (RezReturn{}) {
				t.Errorf("target %#x, answer %d: Bran owes %d, chance %+v, offer %+v", target, pick, r.b.Debt, r.b.Rez, r.b.RezReturn)
			}
			if !hasLine(linesOf(drain(r.sb)), "Your Faith's Revival took 532536 off your experience debt (2130146 left).") {
				t.Errorf("target %#x, answer %d: Bran not told", target, pick)
			}
			if r.a.Debt != 6658528 || r.a.Rez.Debt != 6658528 {
				t.Errorf("target %#x: Gnolie's debt %d and chance %+v were touched", target, r.a.Debt, r.a.Rez)
			}
		}
	}
}

// Closing the box, or leaving it, keeps the chance, as a No to another's rez
// does: Bran closes it (a 255 after rezChoiceDeclinedWithin), is told the
// chance stays open, and his next Faith's Revival asks again; left unanswered
// past RezOfferFor, an answer then is told it has passed and takes nothing,
// and the next one asks again. A box CLIENT closed as it came (a 255 at once, a
// menu up) is no answer: Bran told once, the question waiting, the box sent
// again (ReshowRezChoice), and an answer to it then counts. While it waits a
// second self rez is refused as it begins (one at a time).
func TestASelfRezBoxClosedOrLeftKeepsTheChance(t *testing.T) {
	landed := 25500 * time.Millisecond // a cast at 20 s lands 5.5 s on
	r := selfRezRig(t, 0xFFFFFFFF, 20*time.Second)
	box, _, _, _ := rezChoiceBoxOf(drain(r.sb))
	if _, _, _, _, did := r.w.TakeRezChoice(r.sb, box, 255, r.at(landed+3*time.Second)); did != RezChoiceDeclined {
		t.Fatalf("the box closed: %d", did)
	}
	if r.b.Debt != 2662682 || r.b.Rez.Debt != 2662682 || !r.b.Rez.Placed || r.b.RezReturn != (RezReturn{}) {
		t.Fatalf("after it: Bran owes %d, chance %+v, offer %+v", r.b.Debt, r.b.Rez, r.b.RezReturn)
	}
	if !hasLine(linesOf(drain(r.sb)), "You close your Faith's Revival's choice. Your chance of a resurrection stays open for 30 more minutes.") {
		t.Error("Bran not told the chance stays")
	}
	if !r.cast(r.sb, faithsRevival(), 0xFFFFFFFF, time.Minute) {
		t.Fatalf("a self rez after the box closed was refused: %q", linesOf(drain(r.sb)))
	}
	if box2, _, _, ok := rezChoiceBoxOf(drain(r.sb)); !ok || box2 == box {
		t.Fatalf("the next self rez's box %#x (%v), the closed one %#x", box2, ok, box)
	}

	left := selfRezRig(t, 0xFFFFFFFF, 20*time.Second)
	box, _, _, _ = rezChoiceBoxOf(drain(left.sb))
	if _, _, _, _, did := left.w.TakeRezChoice(left.sb, box, 0, left.at(landed+RezOfferFor)); did != RezChoiceNone {
		t.Fatalf("an answer past its time: %d", did)
	}
	if left.b.Debt != 2662682 || left.b.Rez.Debt != 2662682 || !left.b.Rez.Placed {
		t.Fatalf("after it: Bran owes %d, chance %+v", left.b.Debt, left.b.Rez)
	}
	if !hasLine(linesOf(drain(left.sb)), "That offer of a resurrection has passed.") {
		t.Error("Bran not told it passed")
	}
	if !left.cast(left.sb, faithsRevival(), 0xFFFFFFFF, 3*time.Minute) {
		t.Fatalf("a self rez after the box was left was refused: %q", linesOf(drain(left.sb)))
	}

	menu := selfRezRig(t, 0xFFFFFFFF, 20*time.Second)
	box, _, _, _ = rezChoiceBoxOf(drain(menu.sb))
	for i := range 2 {
		if _, _, _, _, did := menu.w.TakeRezChoice(menu.sb, box, 255, menu.at(landed+500*time.Millisecond)); did != RezChoiceMenuUp {
			t.Fatalf("a box CLIENT closed at once (%d): %d", i, did)
		}
	}
	if lines := linesOf(drain(menu.sb)); len(lines) != 1 || lines[0] != "Your Faith's Revival asks where to take you: close your menu to choose." {
		t.Errorf("Bran told %q, want the menu line once", lines)
	}
	power, lockouts := menu.b.Power, len(menu.b.Lockouts)
	began := menu.w.StartCast(menu.sb, faithsRevival(), 0xFFFFFFFF, menu.at(30*time.Second))
	refusedNoRez(t, began, drain(menu.sb), "You already have a resurrection offered: answer it first.", menu.b, power, lockouts)
	menu.w.ReshowRezChoice(menu.sb, box, menu.at(31*time.Second))
	if again, _, _, ok := rezChoiceBoxOf(drain(menu.sb)); !ok || again != box {
		t.Fatalf("the box sent again: %#x (%v), want %#x", again, ok, box)
	}
	if _, _, _, _, did := menu.w.TakeRezChoice(menu.sb, box, 1, menu.at(35*time.Second)); did != RezChoseStay || menu.b.Debt != 2662682-532536 {
		t.Errorf("the answer once shown again: %d, Bran owes %d", did, menu.b.Debt)
	}
}

// With no place left to go back to (a town board's way back taken), a self
// rez has nothing to choose: its share comes off as it lands, no box. With
// neither a share nor a place it is refused as it begins.
func TestASelfRezWithNoPlaceTakesItsShareAtOnce(t *testing.T) {
	r := newRezRig(t)
	r.b.Class, r.b.Level = 2, 40
	r.die(r.b, r.sb, 0)
	r.respawn(15 * time.Second)
	r.b.Rez.Placed = false // the board's way back taken (TakeDeathPlace)
	r.b.HP, r.b.Power = 900, 275
	drain(r.sb)
	if !r.cast(r.sb, faithsRevival(), 0xFFFFFFFF, 20*time.Second) {
		t.Fatal("not begun")
	}
	toB := drain(r.sb)
	if _, _, _, ok := rezChoiceBoxOf(toB); ok || r.b.RezReturn != (RezReturn{}) {
		t.Errorf("a box with no place: offer %+v", r.b.RezReturn)
	}
	if r.b.HP != 240 || r.b.Power != 0 {
		t.Errorf("immediate self rez gave %d HP and %d power", r.b.HP, r.b.Power)
	}
	if r.b.Debt != 2662682-532536 || r.b.Rez != (RezChance{}) || !hasLine(linesOf(toB), "Your Faith's Revival took 532536 off your experience debt (2130146 left).") {
		t.Errorf("Bran owes %d, chance %+v, told %q", r.b.Debt, r.b.Rez, linesOf(toB))
	}

	n := newRezRig(t)
	n.b.Class, n.b.Level = 2, 40
	n.die(n.b, n.sb, 0)
	n.respawn(15 * time.Second)
	n.b.Power = 150                     // enough for the spell, so the refusal tests the spent chance
	n.b.Debt, n.b.Rez.Placed = 0, false // paid off since, and the place spent
	drain(n.sb)
	power, lockouts := n.b.Power, len(n.b.Lockouts)
	began := n.w.StartCast(n.sb, faithsRevival(), 0xFFFFFFFF, n.at(20*time.Second))
	refusedNoRez(t, began, drain(n.sb), "Bran has no experience to recover.", n.b, power, lockouts)
}

// Whom a rez reaches is castTargetsLocked's: Revive's 30, not 40 off ("Out
// of range.", nothing taken); Renew's range of 0 none; a creature is not
// friendly; a pet, which owes nothing, has nothing to recover.
func TestARezReachesAsAnySpellDoes(t *testing.T) {
	r := newRezRig(t)
	r.die(r.b, r.sb, 0)
	r.b.X = 140
	drain(r.sa)
	if r.w.StartCast(r.sa, revive(), rezB, r.at(2*time.Second)) || r.a.Power != 800 ||
		!hasLine(linesOf(drain(r.sa)), castOutOfRange) {
		t.Fatalf("Revive at 40 off began, or said otherwise (power %d)", r.a.Power)
	}
	if !r.cast(r.sa, renew(), rezB, 3*time.Second) {
		t.Fatal("Renew at 40 off did not begin")
	}
	if r.answer(r.sb, true, 10*time.Second); r.b.Debt != 6137969-613797 {
		t.Errorf("Renew at 40 off: Bran owes %d, want %d", r.b.Debt, 6137969-613797)
	}
	drain(r.sa)
	if r.w.StartCast(r.sa, revive(), rezCrab, r.at(20*time.Second)) || !hasLine(linesOf(drain(r.sa)), castNotFriendly) {
		t.Error("a rez at a crab is not refused as not friendly")
	}
	lockouts := len(r.a.Lockouts)
	began := r.w.StartCast(r.sa, revive(), rezPet, r.at(21*time.Second))
	refusedNoRez(t, began, drain(r.sa), "Fire Elemental has no experience to recover.", r.a, 700, lockouts)
}

// What it gives back is at most what is still owed: Bran, who has paid all
// but 1,000 of its death's debt, owes nothing after a Revive's Yes, and is
// told it is paid off.
func TestARezTakesNoMoreThanIsOwed(t *testing.T) {
	r := newRezRig(t)
	r.die(r.b, r.sb, 0)
	r.b.Debt = 1000
	drain(r.sb)
	if !r.cast(r.sa, revive(), rezB, 2*time.Second) {
		t.Fatal("not begun")
	}
	drain(r.sb)
	if r.answer(r.sb, true, 10*time.Second); r.b.Debt != 0 {
		t.Fatalf("Bran owes %d, want 0", r.b.Debt)
	}
	toB := drain(r.sb)
	if d := debtsOf(toB); len(d) != 1 || d[0] != 0 {
		t.Errorf("0x00D9 to Bran %v, want [0]", d)
	}
	if !hasLine(linesOf(toB), "Gnolie's Revive took 1000 off your experience debt, and it is paid off.") {
		t.Errorf("Bran told %q", linesOf(toB))
	}
}

// Live petition 5665 (2026-11-26), a player: "when sent rez before left where
// i died was sent rez and when got back to spiritmaster was unable to get
// rez". Gnolie's rez lands on Bran, out of its sight, 3 s before his respawn:
// the offer and its prompt (the hook), the chance kept. The respawn's dump
// closes CLIENT's prompt (Msg000D's SetMode(1)); RezOfferDumped, which the
// dump's sender runs, shows the offer again by its kind and Gnolie's name, its
// time as it was, and a Yes then leads back to the body, Bran standing, with
// the share. A dump after the Yes shows nothing. Controls: a dump once the
// offer's time is over shows nothing, nor one for a fallen Hardcore character
// (hardcore.go), whose offer stays gone; and a second rez while the offer
// waits is refused (one at a time).
func TestTheRespawnsDumpShowsTheRezOfferAgain(t *testing.T) {
	r := newRezRig(t)
	r.wall()
	offered := r.prompts()
	r.die(r.b, r.sb, 0)
	if !r.cast(r.sa, revive(), rezB, 5*time.Second) || len(*offered) != 1 {
		t.Fatalf("the rez: offered %q", *offered)
	}
	until := r.b.RezReturn.Until
	r.respawn(PlayerRespawnDelay)
	if r.b.respawnPending() {
		t.Fatal("Bran did not respawn")
	}
	if r.b.HP != r.b.MaxHPNow() || r.b.Power != r.b.MaxPowerNow() {
		t.Errorf("at bind with an unanswered offer: HP %d, power %d, want both full", r.b.HP, r.b.Power)
	}
	if r.b.RezReturn.Until != until {
		t.Fatalf("the respawn moved the offer: %+v", r.b.RezReturn)
	}
	r.w.RezOfferDumped(r.sb, r.at(PlayerRespawnDelay))
	if len(*offered) != 2 || (*offered)[1] != "Back to where you died: Gnolie " || r.b.RezReturn.Until != until {
		t.Fatalf("after the dump: offered %q, offer %+v (until %v)", *offered, r.b.RezReturn, until)
	}
	drain(r.sa)
	if began := r.w.StartCast(r.sa, revive(), rezB, r.at(20*time.Second)); began {
		t.Error("a second rez began while the offer waits")
	}
	world, x, _, z, ok := r.w.TakeRezReturn(r.sb, true, r.at(30*time.Second))
	if !ok || world != 0 || x != 106 || z != 100 || r.b.respawnPending() || r.b.Debt != 6137969-1227594 {
		t.Fatalf("the Yes: %v (%v, %v) world %d, owes %d", ok, x, z, world, r.b.Debt)
	}
	if r.b.HP != 240 || r.b.Power != 0 {
		t.Errorf("after accepting the spell: HP %d, power %d, want 240 and 0", r.b.HP, r.b.Power)
	}
	r.w.RezOfferDumped(r.sb, r.at(31*time.Second))
	if len(*offered) != 2 {
		t.Errorf("the Yes's dump showed the prompt again: %q", *offered)
	}

	late := newRezRig(t)
	n := 0
	late.w.OnRezOffer(func(*session.Session, string) { n++ })
	late.die(late.b, late.sb, 0)
	late.cast(late.sa, revive(), rezB, 2*time.Second)
	late.respawn(PlayerRespawnDelay)
	late.w.RezOfferDumped(late.sb, late.b.RezReturn.Until)
	if n != 1 {
		t.Errorf("a dump after the offer's time showed it: %d prompts", n)
	}

	hc := newRezRig(t)
	m := 0
	hc.w.OnRezOffer(func(*session.Session, string) { m++ })
	hc.die(hc.b, hc.sb, 0)
	hc.cast(hc.sa, revive(), rezB, 2*time.Second)
	hc.b.Fallen = true
	hc.w.RezOfferDumped(hc.sb, hc.at(3*time.Second))
	if m != 1 {
		t.Errorf("a fallen character's dump showed the offer: %d prompts", m)
	}
}
