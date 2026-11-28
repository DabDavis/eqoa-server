package entity

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// The Totemcaller's totems (totem.go): planted by their spell's landing, no
// count limit, rooted and never a target, draining to nothing in hp/drain
// regen ticks, pulsing their spell as their owner's, on the pet bar after a
// pet and before a familiar, gone at their owner's death, world change and
// logout, refused in the CTF arena, carried by a keep restart.

const (
	totemSpellMend  = 9100 // plants the mending totem
	totemSpellEmber = 9101 // plants the ember totem
)

// totemDefsForTest are two totems: a group heal of 50 each 6 s, and a fire
// pulse of 40 on creatures each 6 s, the second short-lived (1000 HP).
func totemDefsForTest(t *testing.T) {
	t.Helper()
	heal := spellOf(9200, 0, "Mending Pulse", "Target, Increase Hitpoints by 50")
	fire := spellOf(9201, 0, "Ember Pulse", "Target, Decrease Hitpoints by 40")
	SetTotemDefs([]TotemDef{
		{Spell: totemSpellMend, Name: "Totem of Mending", Model: 0xE7155302, Size: 0.6, HP: 5000, Drain: 100, Pulse: &heal,
			Every: 6 * time.Second, Radius: 20, Targets: database.TotemGroup},
		{Spell: totemSpellEmber, Name: "Ember Totem", Model: 0x8A41623F, Size: 0.6, HP: 1000, Drain: 100, Pulse: &fire,
			Every: 6 * time.Second, Radius: 8, Targets: database.TotemCreatures},
	})
	t.Cleanup(func() { SetTotemDefs(nil) })
}

// totemCast is a totem spell as the book casts it.
func totemCast(id int) CastSpell {
	return CastSpell{SpellID: id, DisplayIndex: id % 200, Level: 1, Name: fmt.Sprint("Totem ", id), CastTime: 2 * time.Second,
		Recast: time.Second, PowerCost: 10, Def: ParseSpellText("Self, summon a totem")}
}

// plant casts a totem spell at at and lands it.
func (r *petRig) plant(t *testing.T, id int, at time.Duration) *totemState {
	t.Helper()
	r.p.Power = r.p.MaxPower
	if !r.w.StartCast(r.sess, totemCast(id), 0xFFFFFFFF, r.at(at)) {
		t.Fatalf("the totem's cast did not begin: %q", linesOf(r.sent()))
	}
	r.w.mu.Lock()
	r.w.castSystem(r.at(at + 2*time.Second + castLand))
	r.w.mu.Unlock()
	list := r.w.totems[r.p.ServerID]
	if len(list) == 0 {
		t.Fatal("no totem after its cast landed")
	}
	return list[len(list)-1]
}

// totemTick runs one tick of the pets', familiars' and totems' systems at d,
// the tick count n (a regen tick each 60).
func (r *petRig) totemTick(n uint64, d time.Duration) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.TickCount = n
	r.w.petSystem(r.at(d))
	r.w.familiarSystem(r.at(d))
	r.w.totemSystem(r.at(d))
}

func TestATotemIsPlantedRootedAndNeverATarget(t *testing.T) {
	totemDefsForTest(t)
	r := newPetRig(t)
	r.sent()
	a := r.plant(t, totemSpellMend, 0)
	n := a.npc
	if n.NPCType != 0x80 || n.Owner != 0 || !n.Temporary || n.HP != 5000 || n.MaxHP != 5000 || uint32(n.ModelID) != 0xE7155302 {
		t.Fatalf("the totem: type %#x owner %d temp %v HP %d/%d body %#x", n.NPCType, n.Owner, n.Temporary, n.HP, n.MaxHP, uint32(n.ModelID))
	}
	if r.w.petOfLocked(r.p) != nil || r.w.familiars[r.p.ServerID] != nil {
		t.Fatal("a totem is a pet or a familiar")
	}
	if !r.w.isFamiliarIDLocked(n.ServerID) {
		t.Error("a totem would draw hate")
	}
	buf := SerializeNPCUpdate(1, n)
	if buf[26] != 0 || buf[142] != 3 || buf[143] != 0 {
		t.Errorf("its channel: 26=%d 142=%d 143=%d, want never a target", buf[26], buf[142], buf[143])
	}
	id := r.w.objectIDForEntityLocked(r.sess, n.ServerID)
	if ids := setPetIDs(r.sent()); id == 0 || len(ids) != 1 || ids[0] != id {
		t.Fatalf("the bar: 0x007E %v, want the totem's %#x", ids, id)
	}
	// no count limit: a second, the newest on the bar; both stand where planted
	x, z := n.X, n.Z
	b := r.plant(t, totemSpellMend, 10*time.Second)
	if len(r.w.totems[r.p.ServerID]) != 2 || a.npc.Dead {
		t.Fatal("a second totem took the first's place")
	}
	bid := r.w.objectIDForEntityLocked(r.sess, b.npc.ServerID)
	if ids := setPetIDs(r.sent()); len(ids) != 1 || ids[0] != bid {
		t.Errorf("the newest on the bar: %v, want %#x", ids, bid)
	}
	r.p.X += 30
	for i := uint64(1); i < 30; i++ {
		r.totemTick(i, 12*time.Second+time.Duration(i)*100*time.Millisecond)
	}
	if a.npc.X != x || a.npc.Z != z {
		t.Errorf("a totem moved: (%.1f, %.1f) to (%.1f, %.1f)", x, z, a.npc.X, a.npc.Z)
	}
}

// 5000 HP, 100 a regen tick: 50 regen ticks (five minutes) and it goes; its
// hit points never come back.
func TestATotemDrainsToNothingInFiveMinutes(t *testing.T) {
	totemDefsForTest(t)
	r := newPetRig(t)
	ts := r.plant(t, totemSpellMend, 0)
	for k := uint64(1); k <= 49; k++ {
		r.totemTick(60*k, time.Duration(k)*RegenInterval)
	}
	if ts.npc.Dead || ts.npc.HP != 100 {
		t.Fatalf("after 49 regen ticks: dead %v HP %d, want 100", ts.npc.Dead, ts.npc.HP)
	}
	r.w.mu.Lock()
	r.w.npcRegenSystem(r.at(49 * RegenInterval))
	r.w.mu.Unlock()
	if ts.npc.HP != 100 {
		t.Fatalf("something healed the totem: %d", ts.npc.HP)
	}
	r.sent()
	r.totemTick(60*50, 50*RegenInterval)
	if !ts.npc.Dead || r.w.NPCs[ts.npc.ServerID] != nil || len(r.w.totems) != 0 {
		t.Fatal("the totem stands after its five minutes")
	}
	if opIndex(r.sent(), protocol.OpcodeClearPet) < 0 {
		t.Error("its bar was not cleared")
	}
}

// A friendly pulse lands on its owner (its group) within its radius, as the
// owner's heal, at the planting and every 6 s; a harmful one on the creature
// in its radius, the hate its owner's; the control, a creature outside it,
// untouched.
func TestATotemPulsesAsItsOwner(t *testing.T) {
	totemDefsForTest(t)
	r := newPetRig(t)
	r.p.MaxHP, r.p.HP = 900, 500
	r.plant(t, totemSpellMend, 0)
	if r.p.HP != 550 {
		t.Fatalf("the first pulse at the planting: HP %d, want 550", r.p.HP)
	}
	r.totemTick(1, 3*time.Second)
	if r.p.HP != 550 {
		t.Fatalf("a pulse before its 6 s: %d", r.p.HP)
	}
	r.totemTick(2, 6*time.Second+2*time.Second+castLand)
	if r.p.HP != 600 {
		t.Fatalf("the second pulse: HP %d, want 600", r.p.HP)
	}
	// out of its radius: no pulse reaches
	r.p.X += 25
	r.totemTick(3, 14*time.Second+2*time.Second+castLand)
	if r.p.HP != 600 {
		t.Errorf("a pulse reached its owner 25 away: %d", r.p.HP)
	}
	r.p.X -= 25

	crab := r.enemy
	far := &NPC{ServerID: 3201, Name: "Far Crab", Level: 34, HP: 2040, MaxHP: 2040, ModelID: 0x55432169, Size: 1,
		NPCType: 0x0100, X: crab.X + 30, Y: crab.Y, Z: crab.Z, World: 2}
	r.w.NPCs[far.ServerID] = far
	r.w.SpatialIndex.Insert(far.ServerID, far.X, far.Z)
	r.p.X = crab.X - 3
	before := crab.HP
	r.plant(t, totemSpellEmber, 30*time.Second)
	if crab.HP != before-40 || crab.Threats[r.p.ServerID] == 0 {
		t.Fatalf("the ember pulse: crab HP %d -> %d, its hate on the owner %d", before, crab.HP, crab.Threats[r.p.ServerID])
	}
	if far.HP != far.MaxHP {
		t.Error("a creature outside the radius was hit")
	}
}

// The bar: a pet first, then the newest totem, then the familiar; Dismiss Pet
// on a totem sends that one away and tells the next; any other command is
// answered that it does not fight.
func TestTheBarIsPetThenTotemThenFamiliar(t *testing.T) {
	totemDefsForTest(t)
	r := newPetRig(t)
	fs := r.barFamiliar(t, 0)
	if fs.told == 0 {
		t.Fatal("the familiar alone is not on the bar")
	}
	r.sent()
	a := r.plant(t, totemSpellMend, 5*time.Second)
	aid := r.w.objectIDForEntityLocked(r.sess, a.npc.ServerID)
	r.totemTick(1, 8*time.Second)
	if ids := setPetIDs(r.sent()); len(ids) != 1 || ids[0] != aid || fs.told != 0 {
		t.Fatalf("a totem with the familiar out: %v (the totem's %#x), familiar told %#x", ids, aid, fs.told)
	}
	b := r.plant(t, totemSpellMend, 10*time.Second)
	bid := r.w.objectIDForEntityLocked(r.sess, b.npc.ServerID)
	// CLIENT keeps the window's name until a 0x007F (the PCSX2 rig): the bar
	// cleared, then the newest totem told
	sw := r.sent()
	if c, set := opIndex(sw, protocol.OpcodeClearPet), opIndex(sw, protocol.OpcodeSetPet); c < 0 || set < c || setPetIDs(sw)[0] != bid {
		t.Fatalf("the second totem: 0x007F at %d, 0x007E at %d (%v, want %#x)", c, set, setPetIDs(sw), bid)
	}
	r.w.PetCommand(r.sess, byte(petAggressive), 0, r.at(13*time.Second))
	if lines := linesOf(r.sent()); len(lines) != 1 || lines[0] != fmt.Sprintf(familiarNoFight, b.npc.Name) {
		t.Errorf("a stance to a totem: %q", lines)
	}
	r.w.PetCommand(r.sess, petCmdDismiss, 0, r.at(14*time.Second))
	msgs := r.sent()
	if !b.npc.Dead || a.npc.Dead || len(r.w.totems[r.p.ServerID]) != 1 {
		t.Fatalf("Dismiss Pet: the bar's totem gone %v, the other gone %v", b.npc.Dead, a.npc.Dead)
	}
	if ids := setPetIDs(msgs); len(ids) != 1 || ids[0] != aid {
		t.Fatalf("after Dismiss Pet: 0x007E %v, want the older totem's %#x (bid %#x)", ids, aid, bid)
	}
	// a pet takes the bar from the totem; once it goes, the totem again
	pet, _ := r.summon(t, fireElemental(), 20*time.Second)
	r.totemTick(2, 30*time.Second)
	if ids := setPetIDs(r.sent()); len(ids) != 0 || r.p.totemTold != 0 {
		t.Fatalf("with a pet out a totem told %v", ids)
	}
	r.w.PetCommand(r.sess, petCmdDismiss, 0, r.at(31*time.Second))
	if r.w.petOfLocked(r.p) != nil || a.npc.Dead {
		t.Fatalf("Dismiss Pet with a pet out: pet %v, totem gone %v", pet, a.npc.Dead)
	}
	r.sent()
	r.totemTick(3, 32*time.Second)
	aid = r.w.objectIDForEntityLocked(r.sess, a.npc.ServerID)
	if ids := setPetIDs(r.sent()); len(ids) != 1 || ids[0] != aid {
		t.Fatalf("the pet gone: 0x007E %v, want the totem's %#x", ids, aid)
	}
	// the last totem goes: the bar cleared, the familiar after its grace
	r.w.PetCommand(r.sess, petCmdDismiss, 0, r.at(33*time.Second))
	if opIndex(r.sent(), protocol.OpcodeClearPet) < 0 {
		t.Fatal("the last totem's going left the bar")
	}
	r.totemTick(4, 34*time.Second)
	if fs.told != 0 {
		t.Fatal("the familiar took the bar inside its grace")
	}
	r.totemTick(5, 34*time.Second+familiarBarGrace+time.Second)
	if fs.told == 0 {
		t.Fatal("the familiar never took the bar back")
	}
}

// Totems go at their owner's death and world change (and logout:
// totemsLeavingLocked), and none is planted in the CTF arena.
func TestTotemsGoWithTheirOwner(t *testing.T) {
	totemDefsForTest(t)
	r := newPetRig(t)
	a := r.plant(t, totemSpellMend, 0)
	r.p.World = 3
	r.totemTick(1, 3*time.Second)
	if !a.npc.Dead || len(r.w.totems) != 0 {
		t.Fatal("a totem stayed through its owner's world change")
	}
	r.p.World = 2
	b := r.plant(t, totemSpellMend, 10*time.Second)
	r.p.HP = 0
	r.totemTick(2, 13*time.Second)
	if !b.npc.Dead {
		t.Fatal("a totem stayed after its owner died")
	}
	r.p.HP = r.p.MaxHP
	c := r.plant(t, totemSpellMend, 20*time.Second)
	r.w.mu.Lock()
	r.w.totemsLeavingLocked(r.p)
	r.w.mu.Unlock()
	if !c.npc.Dead {
		t.Fatal("a totem stayed after its owner logged out")
	}
	r.p.ctf.match = 1
	r.p.Power = r.p.MaxPower
	r.w.StartCast(r.sess, totemCast(totemSpellMend), 0xFFFFFFFF, r.at(30*time.Second))
	r.w.mu.Lock()
	r.w.castSystem(r.at(30*time.Second + 2*time.Second + castLand))
	r.w.mu.Unlock()
	if len(r.w.totems) != 0 {
		t.Fatal("a totem was planted in the arena")
	}
}

// A keep restart carries a totem with its hit points and place, its next pulse
// kept.
func TestAKeepRestartCarriesTotems(t *testing.T) {
	totemDefsForTest(t)
	r := newPetRig(t)
	ts := r.plant(t, totemSpellMend, 0)
	for k := uint64(1); k <= 3; k++ {
		r.totemTick(60*k, time.Duration(k)*RegenInterval)
	}
	r.w.mu.Lock()
	kept := r.w.keptTotemsLocked(r.p, r.at(19*time.Second))
	r.w.totemsLeavingLocked(r.p)
	r.w.mu.Unlock()
	if len(kept) != 1 || kept[0].HP != 4700 || kept[0].Spell != totemSpellMend {
		t.Fatalf("kept %+v", kept)
	}
	if n := r.w.RestoreTotems(r.sess, kept, r.at(20*time.Second)); n != 1 {
		t.Fatalf("restored %d", n)
	}
	back := r.w.totems[r.p.ServerID][0]
	if back.npc.HP != 4700 || back.npc.X != ts.npc.X || back.npc.Z != ts.npc.Z || back.def.Pulse == nil {
		t.Fatalf("back: HP %d at (%.1f, %.1f), want (%.1f, %.1f); pulse %v", back.npc.HP, back.npc.X, back.npc.Z, ts.npc.X, ts.npc.Z, back.def.Pulse != nil)
	}
	if got := r.w.TotemsOf(r.sess); len(got) != 1 || got[0] != "Totem of Mending 4700/5000" {
		t.Errorf("TotemsOf: %q", got)
	}
}

// The four totem masteries (the owner, 2026-11-28): life +10% plants 5500, potency
// +10% heals 55 for 50, reach +10% reaches 21 away (22 for 20), recast -50% halves
// the planting's recast; parsed from cmcatalog's effects words. The control: none,
// as the row says.
func TestTheTotemMasteries(t *testing.T) {
	totemDefsForTest(t)
	r := newPetRig(t)
	rank := ParseCMRank(database.CMRankRow{ID: 1, Classes: 1 << 15, Races: 2047, Effects: "TotemLife:10, TotemPotency:10, TotemRecast:50, TotemReach:10", Enabled: true})
	if rank.Totem != [totemMasteries]int{10, 10, 50, 10} {
		t.Fatalf("parsed %v", rank.Totem)
	}
	r.p.MaxHP, r.p.HP = 900, 500
	plain := r.plant(t, totemSpellMend, 0)
	if plain.npc.MaxHP != 5000 || r.p.HP != 550 {
		t.Fatalf("the control: %d HP, healed to %d", plain.npc.MaxHP, r.p.HP)
	}
	r.p.CMTotem = rank.Totem
	r.p.HP = 500
	r.p.X += 21
	r.p.Lockouts = nil
	ts := r.plant(t, totemSpellMend, 10*time.Second)
	if ts.npc.MaxHP != 5500 || ts.npc.HP != 5500 {
		t.Errorf("life: %d/%d, want 5500", ts.npc.HP, ts.npc.MaxHP)
	}
	if r.p.HP != 555 {
		t.Errorf("potency: healed to %d, want 555 (the new totem's 55; the old one 21 away out of its 20)", r.p.HP)
	}
	ts.nextPulse = r.at(0)
	ts.npc.X -= 21 // the new totem 21 off its owner: reached at 22
	r.p.HP = 500
	r.w.mu.Lock()
	r.w.totemPulseLocked(ts, r.at(11*time.Second))
	r.w.mu.Unlock()
	if r.p.HP != 555 {
		t.Errorf("reach: 21 away healed to %d, want 555", r.p.HP)
	}
	s := totemCast(totemSpellMend)
	s.Recast = 300 * time.Second
	TotemRecast(r.p, &s)
	if s.Recast != 150*time.Second {
		t.Errorf("recast: %v", s.Recast)
	}
	other := CastSpell{SpellID: 457, Recast: 10 * time.Second}
	TotemRecast(r.p, &other)
	if other.Recast != 10*time.Second {
		t.Error("recast: a spell no totem's shortened")
	}
}
