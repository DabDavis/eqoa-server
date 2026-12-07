package entity

import (
	"math"
	"testing"

	"github.com/eqoa/server/internal/session"
)

// The worth of a condition: whole to 90%, sliding in a straight line to 80%
// at the X (25%), a tenth once X'd, nothing worn out (condition 0).
func TestItemWorthCurve(t *testing.T) {
	for _, c := range []struct{ cond, want float64 }{
		{1, 1}, {0.95, 1}, {0.90, 1}, {0.5, 0.8 + 0.2*0.25/0.65}, {0.25, 0.8},
		{0.2499, 0.10}, {0.01, 0.10}, {0.0001, 0.10}, {0, 0},
	} {
		if got := ItemWorth(c.cond); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("ItemWorth(%v) = %v, want %v", c.cond, got, c.want)
		}
	}
	// a row of 0 was never set: whole, as the server has always read it; no maximum: whole
	for _, c := range []struct{ hp, max int }{{0, 1000}, {1000, 1000}, {1200, 1000}, {5, 0}} {
		if got := ItemCondition(c.hp, c.max); got != 1 {
			t.Errorf("ItemCondition(%d, %d) = %v, want 1", c.hp, c.max, got)
		}
	}
	if got := ItemCondition(250, 1000); got != 0.25 {
		t.Errorf("ItemCondition(250, 1000) = %v", got)
	}
	// worn out: the last hit point wear leaves, which gives nothing
	if got := ItemCondition(1, 1000); got != 0 || ItemWorth(got) != 0 {
		t.Errorf("worn out: condition %v, worth %v", got, ItemWorth(got))
	}
	if got := ItemCondition(2, 1000); got != 0.002 || ItemWorth(got) != 0.10 {
		t.Errorf("a hit point above worn out: condition %v, worth %v", got, ItemWorth(got))
	}
}

// wearRig is a player wearing a chest, a shield, a helm, a ring, a weapon in
// each hand and an item that never wears, with wear on and every DUR roll taken.
type wearRig struct {
	*caster
	written [][]ItemHP
	pieces  map[int]*WornPiece
}

const (
	wearChestID  = 501
	wearShieldID = 502
	wearHelmID   = 503
	wearRingID   = 504
	wearMainID   = 505
	wearOffID    = 506
	wearCharmID  = 507 // no maximum: never wears
	wearCapeID   = 508 // DUR 100: never wears
)

func newWearRig(t *testing.T) *wearRig {
	t.Helper()
	r := &wearRig{caster: newCaster(t)}
	r.w.SetWear(WearRule{On: true})
	r.w.wear.intn = func(int) int { return 0 } // every DUR roll wears
	r.w.OnItemWear(func(_ *session.Session, _ uint32, items []ItemHP) { r.written = append(r.written, items) })
	g := Gear{WeaponDamage: 100, WeaponSlot: 14, WeaponType: 1, WeaponItem: wearMainID, OffItem: wearOffID, OffArmed: true,
		Pieces: []WornPiece{
			NewWornPiece(wearChestID, 5, 10000, 10000, 50, map[int]int{14: 100, 0: 10, 5: -5}),
			NewWornPiece(wearShieldID, 17, 10000, 10000, 50, map[int]int{14: 40}),
			NewWornPiece(wearHelmID, 0, 10000, 10000, 50, nil),
			NewWornPiece(wearRingID, 9, 10000, 10000, 50, nil),
			NewWornPiece(wearMainID, 14, 10000, 10000, 50, nil),
			NewWornPiece(wearOffID, 15, 10000, 10000, 50, nil),
			NewWornPiece(wearCharmID, 4, 0, 0, 50, map[int]int{8: 50}),
			NewWornPiece(wearCapeID, 21, 10000, 10000, 100, nil),
		}}
	g.SumPieces()
	r.w.SetGear(r.p.ServerID, g, false)
	r.index()
	return r
}

// index points pieces at the player's own (SetGear copied them).
func (r *wearRig) index() {
	r.pieces = map[int]*WornPiece{}
	for i := range r.p.Gear.Pieces {
		r.pieces[r.p.Gear.Pieces[i].ItemID] = &r.p.Gear.Pieces[i]
	}
}

func (r *wearRig) hp(id int) int { return r.pieces[id].HP }

// A creature's hit of 400 takes round(1.64 x 20 x the place's weight) from
// each worn item that wears: the chest 33, the shield twice it, the helm a
// tenth, a ring a quarter; nothing from the hands, from an item with no
// maximum, or from one of DUR 100.
func TestACreaturesHitWearsTheArmourByPlace(t *testing.T) {
	r := newWearRig(t)
	r.w.mu.Lock()
	r.w.wearArmourLocked(r.p, 400)
	r.w.mu.Unlock()
	for id, want := range map[int]int{wearChestID: 10000 - 33, wearShieldID: 10000 - 66, wearHelmID: 10000 - 3,
		wearRingID: 10000 - 8, wearMainID: 10000, wearOffID: 10000, wearCharmID: 0, wearCapeID: 10000} {
		if got := r.hp(id); got != want {
			t.Errorf("item %d: %d hit points, want %d", id, got, want)
		}
	}
}

// DUR is how seldom: an item of DUR 50 wears at a roll under 50 of 100, one
// of DUR 0 (none set) as one of 50, one of DUR 80 under 20.
func TestDURIsHowSeldomAnItemWears(t *testing.T) {
	for _, c := range []struct {
		dur, roll int
		wears     bool
	}{{50, 49, true}, {50, 50, false}, {0, 49, true}, {0, 50, false}, {80, 19, true}, {80, 20, false}, {99, 0, true}} {
		pc := NewWornPiece(1, 5, 100, 100, c.dur, nil)
		if got := pc.takes(func(int) int { return c.roll }); got != c.wears {
			t.Errorf("DUR %d, roll %d: wears %v, want %v", c.dur, c.roll, got, c.wears)
		}
	}
}

// Wear takes an item to 1 at the least, never 0 (a row of 0 reads whole);
// a row of 0 starts from its most.
func TestWearStopsAtOneHitPoint(t *testing.T) {
	pc := NewWornPiece(1, 5, 20, 1000, 50, nil)
	pc.lose(500)
	if pc.HP != 1 {
		t.Errorf("worn past its last: %d, want 1", pc.HP)
	}
	unset := NewWornPiece(2, 5, 0, 1000, 50, nil)
	unset.lose(30)
	if unset.HP != 970 {
		t.Errorf("a row of 0 worn by 30: %d, want 970", unset.HP)
	}
}

// What an item lists counts at its condition's worth, rounded: the chest at
// half (worth 0.877) gives AC 88 and STR 9; its penalty (INT -5) stays whole;
// X'd it gives a tenth, worn out nothing. The stats go out at the next tick.
func TestAWornItemGivesItsWorth(t *testing.T) {
	r := newWearRig(t)
	if r.p.Gear.AC != 140 || r.p.Gear.Str != 10 || r.p.Gear.Int != -5 || r.p.Gear.MaxHP != 50 {
		t.Fatalf("whole: AC %d STR %d INT %d HP %d", r.p.Gear.AC, r.p.Gear.Str, r.p.Gear.Int, r.p.Gear.MaxHP)
	}
	r.w.mu.Lock()
	r.p.StatsDirty = false
	r.pieces[wearChestID].lose(5000) // to half
	r.w.gearChangedLocked(r.p)
	r.w.mu.Unlock()
	if r.p.Gear.AC != 88+40 || r.p.Gear.Str != 9 || r.p.Gear.Int != -5 || !r.p.StatsDirty {
		t.Errorf("at half: AC %d STR %d INT %d, stats told %v", r.p.Gear.AC, r.p.Gear.Str, r.p.Gear.Int, r.p.StatsDirty)
	}
	r.w.mu.Lock()
	r.pieces[wearChestID].lose(4000) // to a tenth: X'd
	r.w.gearChangedLocked(r.p)
	r.w.mu.Unlock()
	if r.p.Gear.AC != 10+40 || r.p.Gear.Str != 1 {
		t.Errorf("X'd: AC %d STR %d", r.p.Gear.AC, r.p.Gear.Str)
	}
	r.w.mu.Lock()
	r.pieces[wearChestID].lose(5000) // worn out
	r.w.gearChangedLocked(r.p)
	r.w.mu.Unlock()
	if r.hp(wearChestID) != 1 || r.p.Gear.AC != 40 || r.p.Gear.Str != 0 || r.p.Gear.Int != -5 {
		t.Errorf("worn out: %d hit points, AC %d STR %d INT %d", r.hp(wearChestID), r.p.Gear.AC, r.p.Gear.Str, r.p.Gear.Int)
	}
}

// The stats are summed again when a hit moves an item's worth a whole percent,
// not at every hit point (above 90% nothing moves at all).
func TestStatsFollowTheWorthsSteps(t *testing.T) {
	r := newWearRig(t)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.p.StatsDirty = false
	r.w.wearArmourLocked(r.p, 400)
	if r.p.StatsDirty {
		t.Error("a hit above 90% told the stats")
	}
	r.pieces[wearChestID].HP = 7800 // 78%: worth 96%, a step from 75.4% to 78.6%
	r.p.StatsDirty = false
	r.w.wearArmourLocked(r.p, 400) // 33 off the chest: under a step
	if r.p.StatsDirty {
		t.Error("33 hit points under a step told the stats")
	}
	for range 10 {
		r.w.wearArmourLocked(r.p, 400)
	}
	if !r.p.StatsDirty || r.p.Gear.AC >= 140 {
		t.Errorf("a step down: stats told %v, AC %d", r.p.StatsDirty, r.p.Gear.AC)
	}
}

// A weapon wears by round(0.92 x a root of the damage it landed): the main
// hand's at the round's first hit, the off hand's at its second.
func TestAWeaponWearsAsItLands(t *testing.T) {
	r := newWearRig(t)
	r.w.mu.Lock()
	r.w.wearWeaponLocked(r.p, 1, 400)
	r.w.wearWeaponLocked(r.p, 2, 100)
	r.w.mu.Unlock()
	if got := r.hp(wearMainID); got != 10000-18 {
		t.Errorf("main hand: %d, want %d", got, 10000-18)
	}
	if got := r.hp(wearOffID); got != 10000-9 {
		t.Errorf("off hand: %d, want %d", got, 10000-9)
	}
	if r.hp(wearChestID) != 10000 {
		t.Error("the player's own hit wore its armour")
	}
}

// A GM's gear never wears, nor anyone's with wear off.
func TestNoWearForAGMOrWithWearOff(t *testing.T) {
	r := newWearRig(t)
	r.p.GM = true
	r.w.mu.Lock()
	r.w.wearArmourLocked(r.p, 400)
	r.w.wearWeaponLocked(r.p, 1, 400)
	r.p.GM = false
	r.w.wear.rule.On = false
	r.w.wearArmourLocked(r.p, 400)
	r.w.wearWeaponLocked(r.p, 1, 400)
	r.w.mu.Unlock()
	if r.hp(wearChestID) != 10000 || r.hp(wearMainID) != 10000 {
		t.Errorf("worn: chest %d, weapon %d", r.hp(wearChestID), r.hp(wearMainID))
	}
}

// A merc's body (a player of its kit, not the World's) never wears: its gear
// is its handlers' (a tank's armour floor is put on after its items' sums).
func TestAMercsBodyNeverWears(t *testing.T) {
	r := newWearRig(t)
	body := &Player{ServerID: 3001, Gear: r.p.Gear}
	body.Gear.Pieces = append([]WornPiece(nil), r.p.Gear.Pieces...)
	body.Gear.AC = 900
	r.w.mu.Lock()
	r.w.wearArmourLocked(body, 400)
	r.w.wearWeaponLocked(body, 1, 400)
	r.w.mu.Unlock()
	for _, pc := range body.Gear.Pieces {
		if pc.MaxHP > 0 && pc.HP != pc.MaxHP {
			t.Errorf("the merc's item %d worn to %d", pc.ItemID, pc.HP)
		}
	}
	if body.Gear.AC != 900 {
		t.Errorf("the merc's AC summed again: %d", body.Gear.AC)
	}
}

// A weapon's DMG rolls at its condition's worth: one X'd rolls as a whole one
// of a tenth of its DMG, one worn out as one of none.
func TestAWornWeaponRollsAtItsWorth(t *testing.T) {
	npc := &NPC{Level: 30}
	mk := func(dmg int, cond float64) *Player {
		p := &Player{Class: classWarrior, Level: 30, Str: 200, Dex: 200}
		p.Gear.WeaponDamage, p.Gear.WeaponCond = dmg, cond
		return p
	}
	f1, l1, h1 := playerMeleeRoll(mk(1000, 0.2), npc)
	f2, l2, h2 := playerMeleeRoll(mk(100, 1), npc)
	if f1 != f2 || l1 != l2 || h1 != h2 {
		t.Errorf("X'd 1000: %d %d-%d; whole 100: %d %d-%d", f1, l1, h1, f2, l2, h2)
	}
	f1, l1, h1 = playerMeleeRoll(mk(1000, 0), npc)
	f2, l2, h2 = playerMeleeRoll(mk(0, 1), npc)
	if f1 != f2 || l1 != l2 || h1 != h2 {
		t.Errorf("worn out 1000: %d %d-%d; none: %d %d-%d", f1, l1, h1, f2, l2, h2)
	}
}

// What changed is written once a second at most, each item once, and taken:
// the next write has only what changed since.
func TestWearIsWrittenOnceASecond(t *testing.T) {
	r := newWearRig(t)
	r.w.mu.Lock()
	r.w.wearArmourLocked(r.p, 400)
	r.w.wearArmourLocked(r.p, 400)
	r.w.TickCount = 1
	r.w.wearFlushSystem() // not a second's tick
	queued := r.p.wear.queued
	r.w.mu.Unlock()
	if queued {
		t.Fatal("written off the second")
	}
	r.w.FlushWear(r.p.ServerID)
	if len(r.written) != 1 || len(r.written[0]) != 4 {
		t.Fatalf("written %v, want one write of the 4 worn pieces", r.written)
	}
	for _, it := range r.written[0] {
		if it.HP != r.hp(it.ItemID) {
			t.Errorf("item %d written %d, holds %d", it.ItemID, it.HP, r.hp(it.ItemID))
		}
	}
	r.w.FlushWear(r.p.ServerID)
	if len(r.written) != 1 {
		t.Errorf("a second write with nothing changed: %v", r.written)
	}
}

// Gear made again from rows not yet written keeps the worn hit points; an item
// taken off before its write is written after.
func TestNewGearKeepsWearNotYetWritten(t *testing.T) {
	r := newWearRig(t)
	r.w.mu.Lock()
	r.w.wearArmourLocked(r.p, 400)
	r.w.mu.Unlock()
	// the rows as the database still has them, the ring taken off
	g := Gear{Pieces: []WornPiece{NewWornPiece(wearChestID, 5, 10000, 10000, 50, map[int]int{14: 100})}}
	g.SumPieces()
	r.w.SetGear(r.p.ServerID, g, false)
	r.index()
	if got := r.hp(wearChestID); got != 10000-33 {
		t.Errorf("the chest made again: %d, want %d", got, 10000-33)
	}
	r.w.FlushWear(r.p.ServerID)
	got := map[int]int{}
	for _, it := range r.written[0] {
		got[it.ItemID] = it.HP
	}
	if got[wearChestID] != 10000-33 || got[wearRingID] != 10000-8 || got[wearShieldID] != 10000-66 {
		t.Errorf("written %v", got)
	}
}

// A repair makes a worn item whole and its stats with it.
func TestARepairMakesAWornItemWhole(t *testing.T) {
	r := newWearRig(t)
	r.w.mu.Lock()
	r.pieces[wearChestID].lose(9000)
	r.w.gearChangedLocked(r.p)
	r.w.mu.Unlock()
	r.w.SetWornItemHP(r.p.ServerID, wearChestID, 10000)
	if r.hp(wearChestID) != 10000 || r.p.Gear.AC != 140 {
		t.Errorf("repaired: %d hit points, AC %d", r.hp(wearChestID), r.p.Gear.AC)
	}
	r.w.FlushWear(r.p.ServerID)
	if len(r.written) != 0 {
		t.Errorf("a repair written again as wear: %v", r.written)
	}
}

// Through the game's own paths: a creature's melee hit that lands wears the
// armour by what it landed, and the player's hit that lands wears its weapon.
func TestTheGamesHitsWear(t *testing.T) {
	r := newWearRig(t)
	was := meleeIntn
	meleeIntn = func(n int) int { return n - 1 }
	defer func() { meleeIntn = was }()
	npc := r.npc
	npc.Level, npc.HP, npc.MaxHP = 30, 1_000_000, 1_000_000
	r.p.HP, r.p.MaxHP = 100_000, 100_000
	r.w.mu.Lock()
	before := r.p.HP
	r.w.npcMeleeOnPlayerLocked(npc, r.p, 100, false, r.at(0))
	landed := before - r.p.HP
	hpBefore := npc.HP
	r.w.playerHitLocked(r.sess, r.p, npc, r.npcO)
	dealt := hpBefore - npc.HP
	r.w.mu.Unlock()
	if landed <= 0 || dealt <= 0 {
		t.Fatalf("landed %d, dealt %d", landed, dealt)
	}
	if want := 10000 - int(math.Round(1.64*math.Sqrt(float64(landed)))); r.hp(wearChestID) != want {
		t.Errorf("the creature's hit of %d: chest %d, want %d", landed, r.hp(wearChestID), want)
	}
	if want := 10000 - int(math.Round(0.92*math.Sqrt(float64(dealt)))); r.hp(wearMainID) != want {
		t.Errorf("the player's hit of %d: weapon %d, want %d", dealt, r.hp(wearMainID), want)
	}
}
