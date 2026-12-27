package entity

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// Food and drink against a world with one player: a 50 of its maxima is its
// own HoT and PoT (20 and 10 here), the meal's and the drink's on top.

func newEater(t *testing.T) (*World, *session.Session, *Player, time.Time) {
	t.Helper()
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	sess := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 9), Port: 7000}, 1, 1, 1, 2, true)
	p := &Player{ServerID: 1001, Name: "Eater", Class: 0, Level: 20, HP: 500, MaxHP: 1000, Power: 100, MaxPower: 500}
	w.Players[p.ServerID] = p
	sess.SetECSEntity(p)
	return w, sess, p, time.Unix(1_800_000_000, 0)
}

// eatNow is a use of food or drink whose cast has run: Consume begun at now
// and landed at once, as mealCastSystem lands it ConsumeCastTime later, so
// what follows it reads its effect at now. Consume's refusal is returned.
func eatNow(w *World, sess *session.Session, c Consumable, now time.Time) error {
	if err := w.Consume(sess, c, now); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.sessionPlayerLocked(sess); p != nil {
		w.landMealLocked(p, now)
	}
	return nil
}

const (
	breadIcon = 0x5A0D1B33
	waterIcon = 0xB10ADA3A
)

func TestMerchantFoodAndDrinkInDuel(t *testing.T) {
	d := newDuelists(t)
	d.a.HP, d.a.Power = 500, 100
	meal := Consumable{Name: "Market bread", Amount: 20, Merchant: true}
	drink := Consumable{Name: "Market water", Drink: true, Amount: 10, Merchant: true}
	d.w.DuelChallenge(d.sa, d.aSeesB, "", 0, d.at(0))
	match := d.w.duels.of[d.a.ServerID]
	if match == nil {
		t.Fatal("duel invitation missing")
	}
	for i, c := range []Consumable{meal, drink} {
		if err := eatNow(d.w, d.sa, c, d.at(time.Duration(i)*ConsumeCooldown)); err != nil {
			t.Fatalf("a pending invitation blocked %s: %v", c.Name, err)
		}
	}
	// A logout and return preserve the vendor classification on both buffs.
	rows, _ := d.w.SavedEffects(d.a.ServerID, d.at(0))
	d.a.Effects, d.a.Buffs = nil, nil
	if n := d.w.RestoreEffects(d.sa, rows, d.at(0)); n != 2 {
		t.Fatalf("restored %d effects, want 2", n)
	}
	d.w.DuelBoxAnswer(d.sb, DuelBoxID(match.ID), 0, d.at(time.Second))
	if match.Phase != duelCountdown || len(d.a.Effects) != 0 || len(d.a.Buffs) != 0 {
		t.Fatalf("accepting the duel left vendor effects: %+v", d.a.Buffs)
	}
	assertBlocked := func(at time.Time) {
		t.Helper()
		hp, power := d.a.HP, d.a.Power
		for _, c := range []Consumable{meal, drink} {
			if err := eatNow(d.w, d.sa, c, at); err != ErrConsumeDueling {
				t.Fatalf("duel use of %s: %v", c.Name, err)
			}
		}
		if d.a.HP != hp || d.a.Power != power || len(d.a.Effects) != 0 {
			t.Fatal("a refused consumable restored resources or applied an effect")
		}
	}
	assertBlocked(d.at(time.Second))
	d.countDown(t, match, time.Second)
	assertBlocked(d.at(time.Second))
	// a meal not store-bought is eaten in a duel (the owner, 2026-12-03
	// later: "they can"), its first tick at once
	hp := d.a.HP
	if err := eatNow(d.w, d.sa, Consumable{Name: "Crafted meal", Amount: 15}, d.at(2*time.Second)); err != nil {
		t.Fatalf("a non-merchant meal in a duel: %v", err)
	}
	if d.a.HP != hp+15 || len(d.a.Effects) != 1 {
		t.Fatalf("a meal in a duel: HP %d, %d effects; want %d, 1", d.a.HP, len(d.a.Effects), hp+15)
	}
	d.w.DuelCancel(d.sa, d.at(3*time.Second))
	if err := eatNow(d.w, d.sa, drink, d.at(4*time.Second)); err != nil {
		t.Fatalf("vendor drink still blocked after the duel: %v", err)
	}
}

func TestMerchantFoodBlockedWhileDuelArenaLoads(t *testing.T) {
	d, match := privateDuel(t)
	if !match.Starts.IsZero() {
		t.Fatal("arena countdown already started")
	}
	if err := eatNow(d.w, d.sa, Consumable{Name: "Outfitter rations", Merchant: true, Genie: true, Ration: true}, d.at(time.Second)); err != ErrConsumeDueling {
		t.Fatalf("vendor ration in the arena before the countdown: %v", err)
	}
}

func TestGenieRationReducesBothRestoresByTwentyPercent(t *testing.T) {
	w, sess, p, now := newEater(t)
	if err := eatNow(w, sess, Consumable{Name: "Food", Ration: true, Merchant: true, Genie: true}, now); err != nil {
		t.Fatal(err)
	}
	// The unscaled ration gives 100 HP and 50 power. The as-eaten restore
	// and each later food tick get 80% of that, alongside natural regen.
	if p.HP != 580 || p.Power != 140 || p.HoTNow() != 100 || p.PoTNow() != 50 {
		t.Fatalf("after eating: HP/power %d/%d, HoT/PoT %d/%d", p.HP, p.Power, p.HoTNow(), p.PoTNow())
	}
	p.regenTick()
	if p.HP != 680 || p.Power != 190 {
		t.Fatalf("after a tick: HP/power %d/%d, want 680/190", p.HP, p.Power)
	}
}

// A meal adds its HoT and a drink its PoT to the six-second regen and to the
// stat channel's HoT and PoT, each shown on the effects channel by its
// item's name and icon; a new meal replaces the last, and a meal and a drink
// stay on together.
func TestConsumeAddsToTheRegen(t *testing.T) {
	w, sess, p, now := newEater(t)
	if p.HoTNow() != 20 || p.PoTNow() != 10 {
		t.Fatalf("the control: its own HoT %d, PoT %d; want 20, 10", p.HoTNow(), p.PoTNow())
	}
	if err := eatNow(w, sess, Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}, now); err != nil {
		t.Fatal(err)
	}
	if err := eatNow(w, sess, Consumable{Drink: true, Name: "well water", Icon: waterIcon, Amount: 2}, now.Add(ConsumeCooldown)); err != nil {
		t.Fatal(err)
	}
	if p.HoTNow() != 30 || p.PoTNow() != 12 {
		t.Fatalf("with bread and water: HoT %d, PoT %d; want 30, 12", p.HoTNow(), p.PoTNow())
	}
	if len(p.Buffs) != 2 || p.Buffs[0] != (BuffSlot{Icon: breadIcon, Name: "hearty bread"}) ||
		p.Buffs[1] != (BuffSlot{Icon: waterIcon, Name: "well water"}) {
		t.Fatalf("effects channel %+v", p.Buffs)
	}
	// each one's first tick at once (petition 1942): 500+10, 100+2
	if p.HP != 510 || p.Power != 102 {
		t.Errorf("eaten and drunk: %d HP, %d power; want 510, 102", p.HP, p.Power)
	}
	p.regenTick()
	if p.HP != 540 || p.Power != 114 {
		t.Errorf("a tick: %d HP, %d power; want 540, 114", p.HP, p.Power)
	}
	b := SerializeStatUpdate(p)
	// CLIENT's stat 12 (offset 48) is HoT, 13 (52) PoT (petition 1091)
	if hot, pot := int32(binary.LittleEndian.Uint32(b[48:])), int32(binary.LittleEndian.Uint32(b[52:])); pot != 12 || hot != 30 {
		t.Errorf("stat channel HoT %d PoT %d; want 30, 12", hot, pot)
	}

	// a better meal replaces the bread: its HoT alone, the drink kept
	eatNow(w, sess, Consumable{Name: "pie", Icon: 0x1234, Amount: 49}, now.Add(10*time.Second))
	if p.HoTNow() != 20+49 || p.PoTNow() != 12 || len(p.Effects) != 2 {
		t.Errorf("after pie: HoT %d PoT %d, %d effects; want 69, 12, 2", p.HoTNow(), p.PoTNow(), len(p.Effects))
	}
	if p.Buffs[len(p.Buffs)-1].Name != "pie" {
		t.Errorf("the new meal goes last on the channel: %+v", p.Buffs)
	}

	// nothing for the dead; nothing changes
	p.HP = 0
	if err := eatNow(w, sess, Consumable{Name: "boiled egg", Amount: 14}, now); err != ErrConsumeNoPlayer {
		t.Errorf("dead: %v, want ErrConsumeNoPlayer", err)
	}
	if p.HoTNow() != 20+49 || len(p.Effects) != 2 {
		t.Errorf("after the refusals: HoT %d, %d effects", p.HoTNow(), len(p.Effects))
	}
	// a drink in a fight is drunk (the owner, 2026-12-03: "they can"): its
	// first tick lands, then the next swing ends every meal and drink
	p.AttackTarget, p.HP = 2002, 500
	at := now.Add(10*time.Second + ConsumeCooldown)
	power := p.Power
	if err := eatNow(w, sess, Consumable{Drink: true, Name: "Elven Wine", Amount: 5}, at); err != nil {
		t.Fatalf("a drink in a fight: %v", err)
	}
	if p.Power != power+5 {
		t.Errorf("a drink in a fight: power %d; want %d (its first tick)", p.Power, power+5)
	}
	w.mu.Lock()
	w.ownHitLocked(p, "a swing")
	w.mu.Unlock()
	if p.PoTNow() != 10 || p.HoTNow() != 20 || len(p.Effects) != 0 {
		t.Errorf("swinging after it: HoT %d, PoT %d, %d effects; want 20, 10, 0", p.HoTNow(), p.PoTNow(), len(p.Effects))
	}
}

// Eating or drinking plays the reference server's visual on the player: its own 0x00B1
// at itself, 0xCF84F260 (the cheer, its sound and particles), in the
// reference server's bytes with this player's id, but for its cast time: the
// reference server's 0, here ConsumeCastTime (1 s, e8030000; the owner,
// 2026-12-03). The control: a dead player's
// plays nothing.
func TestConsumedPlaysTheCheer(t *testing.T) {
	w, sess, p, _ := newEater(t)
	sess.SetCharacterInWorld(true)
	sess.SetPlayerObjectID(0x284AEFD9)
	w.Consumed(sess)
	msgs := sess.Queue().GetPending()
	if len(msgs) != 1 || hex.EncodeToString(msgs[0].Data()) != "b100d9ef4a28d9ef4a2800e8030000"+"60f284cf" {
		var got []string
		for _, m := range msgs {
			got = append(got, hex.EncodeToString(m.Data()))
		}
		t.Fatalf("sent %v, want b100d9ef4a28d9ef4a2800e803000060f284cf", got)
	}
	p.HP = 0
	w.Consumed(sess)
	if n := len(sess.Queue().GetPending()); n != 0 {
		t.Errorf("a dead player's: %d messages", n)
	}
}

// A meal lasts a minute, then its HoT is gone.
func TestConsumableLastsAMinute(t *testing.T) {
	w, sess, p, now := newEater(t)
	eatNow(w, sess, Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}, now)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.effectSystem(now.Add(ConsumableDuration - time.Second))
	if p.HoTNow() != 30 {
		t.Fatalf("a second short of the minute: HoT %d, want 30", p.HoTNow())
	}
	w.effectSystem(now.Add(ConsumableDuration))
	if p.HoTNow() != 20 || len(p.Buffs) != 0 {
		t.Errorf("after the minute: HoT %d, %d on the channel; want 20, 0", p.HoTNow(), len(p.Buffs))
	}
}

// A meal and a drink end once their eater lands a blow or a harmful spell, or
// is hit, after eating (LastCombatTime moves past the meal), not at the press
// that engages (TestADrinkOutlastsAPressOutOfReach); since
// 2026-12-03 (the owner: "This buff should drop the moment someone commits a
// hostile act or receives one") the drink too, where the reference server's
// Elven Wine gave its power through its owner's fight. The control: a fight
// that ended before the meal leaves both on.
func TestConsumableEndsInAFight(t *testing.T) {
	// the fight-ending rule, switched off since 2026-11-13 (foodRunsThroughFights)
	defer func(v bool) { foodRunsThroughFights = v }(foodRunsThroughFights)
	foodRunsThroughFights = false
	for _, c := range []struct {
		name   string
		fight  func(p *Player, at time.Time)
		broken bool
	}{
		{"a fight before the meal", func(p *Player, at time.Time) { p.LastCombatTime = at.Add(-10 * time.Second) }, false},
		{"nothing", func(*Player, time.Time) {}, false},
		{"auto-attack engaged", func(p *Player, _ time.Time) { p.AttackTarget = 2002 }, false},
		{"hit, or a blow landed", func(p *Player, at time.Time) { p.LastCombatTime = at.Add(5 * time.Second) }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, sess, p, now := newEater(t)
			eatNow(w, sess, Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}, now)
			eatNow(w, sess, Consumable{Drink: true, Name: "well water", Icon: waterIcon, Amount: 2}, now.Add(ConsumeCooldown))
			c.fight(p, now)
			w.mu.Lock()
			w.consumableSystem(now.Add(6 * time.Second))
			w.mu.Unlock()
			if c.broken {
				if len(p.Effects) != 0 || len(p.Buffs) != 0 || p.HoTNow() != 20 || p.PoTNow() != 10 {
					t.Errorf("the meal or the drink still on: %d effects, %d on the channel, HoT %d PoT %d", len(p.Effects), len(p.Buffs), p.HoTNow(), p.PoTNow())
				}
				return
			}
			if len(p.Effects) != 2 || p.HoTNow() != 30 || p.PoTNow() != 12 {
				t.Errorf("ended: %d effects, HoT %d PoT %d", len(p.Effects), p.HoTNow(), p.PoTNow())
			}
		})
	}
}

// A fight ends a meal but no spell's effect.
func TestConsumableBreakLeavesSpells(t *testing.T) {
	// the fight-ending rule, switched off since 2026-11-13 (foodRunsThroughFights)
	defer func(v bool) { foodRunsThroughFights = v }(foodRunsThroughFights)
	foodRunsThroughFights = false
	w, sess, p, now := newEater(t)
	eatNow(w, sess, Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}, now)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.addEffectLocked(p, &ActiveEffect{SpellID: 458, Name: "Rockskin", Icon: 7, Until: now.Add(30 * time.Minute), Mods: StatMods{AC: 15}}, now)
	p.LastCombatTime = now.Add(time.Second)
	w.consumableSystem(now.Add(2 * time.Second))
	if len(p.Effects) != 1 || p.Effects[0].SpellID != 458 || p.Mods.AC != 15 || p.Mods.HoT != 0 {
		t.Errorf("after the fight: %d effects (%+v), mods %+v", len(p.Effects), p.Effects, p.Mods)
	}
}

// A meal is kept over a logout with what is left of it, as spells' effects
// are (buffsave.go), and its HoT comes back with it.
func TestConsumableKeptOverALogout(t *testing.T) {
	// the fight-ending rule, switched off since 2026-11-13 (foodRunsThroughFights)
	defer func(v bool) { foodRunsThroughFights = v }(foodRunsThroughFights)
	foodRunsThroughFights = false
	w, sess, p, now := newEater(t)
	eatNow(w, sess, Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}, now)
	rows, ok := w.SavedEffects(p.ServerID, now.Add(20*time.Second))
	if !ok || len(rows) != 1 || rows[0].SpellID != FoodEffectID || rows[0].LeftMS != 40_000 {
		t.Fatalf("saved %+v", rows)
	}
	w2, sess2, p2, later := newEater(t)
	if n := w2.RestoreEffects(sess2, rows, later); n != 1 {
		t.Fatalf("restored %d", n)
	}
	if p2.HoTNow() != 30 || len(p2.Buffs) != 1 || p2.Buffs[0].Name != "hearty bread" {
		t.Errorf("restored: HoT %d, channel %+v", p2.HoTNow(), p2.Buffs)
	}
	// it still ends in the next fight
	p2.LastCombatTime = later.Add(time.Second)
	w2.mu.Lock()
	w2.consumableSystem(later.Add(2 * time.Second))
	w2.mu.Unlock()
	if p2.HoTNow() != 20 {
		t.Errorf("restored meal through a fight: HoT %d", p2.HoTNow())
	}
}

// A meal or a drink with a foodeffect row (EQOAEmu's workbook, the import of
// 2026-11-01): its own time, ended by any spell its eater casts when its row
// says so, and by a fight when its row says so, a drink too, which is then
// refused in a fight; kept over a logout with its rule. A drink whose row
// says no contact ends in a fight all the same since 2026-12-03 (the owner:
// every meal and drink drops at a hostile act); no cast ends it.
func TestConsumableRuleFromItsRow(t *testing.T) {
	// the fight-ending rule, switched off since 2026-11-13 (foodRunsThroughFights)
	defer func(v bool) { foodRunsThroughFights = v }(foodRunsThroughFights)
	foodRunsThroughFights = false
	w, sess, p, now := newEater(t)
	ale := Consumable{Drink: true, Name: "pale ale", Icon: waterIcon, Amount: 12, Duration: 2 * time.Minute,
		Rule: &FoodRule{EndsOnCast: true, EndsOnContact: true}}
	cider := Consumable{Drink: true, Name: "plain cider", Icon: waterIcon, Amount: 5, Duration: 2 * time.Minute,
		Rule: &FoodRule{}}
	if err := eatNow(w, sess, ale, now); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.effectSystem(now.Add(ConsumableDuration + time.Second))
	w.mu.Unlock()
	if p.PoTNow() != 22 {
		t.Fatalf("a second past the minute: PoT %d, want 22 (its row's two minutes)", p.PoTNow())
	}
	// a cast ends it
	w.mu.Lock()
	w.endFoodOnCastLocked(p)
	w.mu.Unlock()
	if p.PoTNow() != 10 || len(p.Effects) != 0 {
		t.Fatalf("after a cast: PoT %d, %d effects", p.PoTNow(), len(p.Effects))
	}
	// a fight ends a drink whose row says contact, and refuses one in a fight
	eatNow(w, sess, ale, now)
	p.LastCombatTime = now.Add(time.Second)
	w.mu.Lock()
	w.consumableSystem(now.Add(2 * time.Second))
	w.mu.Unlock()
	if len(p.Effects) != 0 {
		t.Fatalf("a contact drink through a fight: %d effects", len(p.Effects))
	}
	// a drink in a fight is drunk (the owner, 2026-12-03 later), its effect
	// gone at the next swing
	p.AttackTarget = 2002
	if err := eatNow(w, sess, ale, now.Add(3*time.Second)); err != nil {
		t.Fatalf("a contact drink in a fight: %v", err)
	}
	w.mu.Lock()
	w.ownHitLocked(p, "a swing")
	w.mu.Unlock()
	if len(p.Effects) != 0 {
		t.Fatalf("a contact drink swinging: %d effects", len(p.Effects))
	}
	p.AttackTarget = 0
	p.LastCombatTime = time.Time{}
	at := now.Add(3*time.Second + ConsumeCooldown)
	if err := eatNow(w, sess, cider, at); err != nil {
		t.Fatalf("a drink of no rule, out of a fight: %v", err)
	}
	w.mu.Lock()
	w.endFoodOnCastLocked(p) // its row says no cast
	w.mu.Unlock()
	if p.PoTNow() != 15 {
		t.Fatalf("the cider through a cast: PoT %d, want 15", p.PoTNow())
	}
	// and no contact, but a hostile act ends every drink all the same (the
	// owner, 2026-12-03)
	p.LastCombatTime = at.Add(time.Second)
	w.mu.Lock()
	w.consumableSystem(at.Add(time.Second))
	w.mu.Unlock()
	if p.PoTNow() != 10 || len(p.Effects) != 0 {
		t.Fatalf("the cider through a fight: PoT %d, %d effects; want 10, 0", p.PoTNow(), len(p.Effects))
	}
	// over a logout the rule comes back with it, drunk once the fight is over
	p.LastCombatTime = time.Time{}
	eatNow(w, sess, ale, at.Add(ConsumeCooldown))
	rows, _ := w.SavedEffects(p.ServerID, at.Add(10*time.Second))
	w2, sess2, p2, later := newEater(t)
	w2.RestoreEffects(sess2, rows, later)
	if p2.PoTNow() != 22 {
		t.Fatalf("restored: PoT %d, want 22", p2.PoTNow())
	}
	w2.mu.Lock()
	w2.endFoodOnCastLocked(p2)
	w2.mu.Unlock()
	if p2.PoTNow() != 10 || len(p2.Effects) != 0 {
		t.Errorf("a restored ale through a cast: PoT %d, %d effects; want 10, 0", p2.PoTNow(), len(p2.Effects))
	}
}

// An item with both a HoT and a PoT (the workbook's Blessed Fish) gives both
// from the meal's slot: a drink beside it adds its own, another meal
// replaces it whole.
func TestConsumableGivesBoth(t *testing.T) {
	w, sess, p, now := newEater(t)
	eatNow(w, sess, Consumable{Name: "blessed fish", Icon: breadIcon, Amount: 33, Also: 33}, now)
	if p.HoTNow() != 53 || p.PoTNow() != 43 {
		t.Fatalf("the fish: HoT %d PoT %d, want 53, 43", p.HoTNow(), p.PoTNow())
	}
	eatNow(w, sess, Consumable{Drink: true, Name: "well water", Icon: waterIcon, Amount: 2}, now.Add(ConsumeCooldown))
	if p.PoTNow() != 45 {
		t.Fatalf("the fish and a drink: PoT %d, want 45", p.PoTNow())
	}
	eatNow(w, sess, Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}, now.Add(2*ConsumeCooldown))
	if p.HoTNow() != 30 || p.PoTNow() != 12 {
		t.Errorf("bread after the fish: HoT %d PoT %d, want 30, 12", p.HoTNow(), p.PoTNow())
	}
}

// A ration's HoT and PoT are its eater's (the user, 2026-11-06: "scale with
// level, and doesnt take too long to restore"): a tenth of its most health
// and power a tick, whatever the ration's own figures, so with the regen's
// own fiftieth an empty bar is full within the minute; at least its level
// each, and no power for one with none. The control: a meal of the same
// figures without the flag gives its own.
func TestARationIsItsEatersTenth(t *testing.T) {
	w, sess, p, now := newEater(t) // level 20, 1000 HP, 500 power
	if err := eatNow(w, sess, Consumable{Name: "Food", Amount: 1, Ration: true}, now); err != nil {
		t.Fatal(err)
	}
	if p.HoTNow() != 20+100 || p.PoTNow() != 10+50 {
		t.Fatalf("a ration at 1000 HP and 500 power: HoT %d PoT %d; want 120, 60", p.HoTNow(), p.PoTNow())
	}
	p.HP, p.Power = 0+1, 0
	for i := 0; i < 9; i++ {
		p.regenTick()
	}
	if p.HP != 1000 || p.Power != 500 {
		t.Errorf("nine ticks from empty (54 s): %d HP, %d power; want both full", p.HP, p.Power)
	}
	// a level 5 warrior of 40 HP and no power: its level, no PoT
	w2, sess2, low, _ := newEater(t)
	low.Level, low.MaxHP, low.HP, low.MaxPower, low.Power = 5, 40, 10, 0, 0
	if err := eatNow(w2, sess2, Consumable{Name: "Food", Amount: 1, Ration: true}, now); err != nil {
		t.Fatal(err)
	}
	// (its own PoT is the regen's least, 1: nothing of the ration's)
	if hot, pot := RationRestore(low); hot != 5 || pot != 0 || low.HoTNow() != 1+5 || low.PoTNow() != 1 {
		t.Errorf("a level 5 of 40 HP and no power: ration %d/%d, HoT %d PoT %d; want 5/0, 6, 1", hot, pot, low.HoTNow(), low.PoTNow())
	}
	// the control: the same figures as a meal
	w3, sess3, q, _ := newEater(t)
	if err := eatNow(w3, sess3, Consumable{Name: "bread", Amount: 1}, now); err != nil {
		t.Fatal(err)
	}
	if q.HoTNow() != 20+1 || q.PoTNow() != 10 {
		t.Errorf("a meal of 1: HoT %d PoT %d; want 21, 10", q.HoTNow(), q.PoTNow())
	}
}

// A creature's hate alone, no blow traded in the last moments and no attack
// on, is no fight: a meal and a drink are taken (the owner, 2026-11-13). A
// fight takes them too (the owner, 2026-12-03 later: TestAMealInAFightIsEaten).
func TestConsumeMealTakenWhileFought(t *testing.T) {
	w, sess, p, now := newEater(t)
	frog := &NPC{ServerID: 3003, Name: "froglok zol knight", Level: 62, HP: 100, MaxHP: 100, Threats: map[EntityID]int64{p.ServerID: 50}}
	w.mu.Lock()
	w.putNPCLocked(frog)
	w.mu.Unlock()
	if err := eatNow(w, sess, Consumable{Name: "Food", Icon: breadIcon, Amount: 10}, now); err != nil {
		t.Errorf("a meal while fought: %v, want it eaten (the owner, 2026-11-13)", err)
	}
	if err := eatNow(w, sess, Consumable{Drink: true, Name: "well water", Icon: waterIcon, Amount: 2}, now.Add(ConsumeCooldown)); err != nil {
		t.Errorf("a drink while fought: %v", err)
	}
	w.mu.Lock()
	delete(frog.Threats, p.ServerID)
	w.mu.Unlock()
	if err := eatNow(w, sess, Consumable{Name: "Food", Icon: breadIcon, Amount: 10}, now.Add(2*ConsumeCooldown)); err != nil {
		t.Errorf("a meal out of the fight: %v", err)
	}
}

// A meal in a fight is eaten (the owner, 2026-12-03 later: "its saying they
// cant use in combat which is wrong, they can, but the BUFF it gives AFTER
// the initial heal or mana tick dispels on any hostile inbound or outbound
// action"; earlier that day refused, 2026-11-13 allowed, petition 1919
// refused): its first tick lands, and the effect after it ends at the next
// hostile act. The control: with no act after it, the effect stays.
func TestAMealInAFightIsEaten(t *testing.T) {
	w, sess, p, now := newEater(t)
	p.LastCombatTime = now.Add(-time.Second) // a blow just before
	if err := eatNow(w, sess, Consumable{Name: "Food", Icon: breadIcon, Amount: 10}, now); err != nil {
		t.Fatalf("a meal in a fight: %v", err)
	}
	if p.HP != 510 || len(p.Effects) != 1 {
		t.Fatalf("a meal in a fight: HP %d, %d effects; want 510 (its first tick), 1", p.HP, len(p.Effects))
	}
	w.mu.Lock()
	w.consumableSystem(now.Add(time.Second))
	w.mu.Unlock()
	if len(p.Effects) != 1 {
		t.Fatalf("no act since: %d effects; want the meal kept", len(p.Effects))
	}
	p.LastCombatTime = now.Add(2 * time.Second) // the next blow
	w.mu.Lock()
	w.consumableSystem(now.Add(2 * time.Second))
	w.mu.Unlock()
	if len(p.Effects) != 0 || p.HoTNow() != 20 || p.HP != 510 {
		t.Errorf("after the next blow: %d effects, HoT %d, HP %d; want 0, 20, 510", len(p.Effects), p.HoTNow(), p.HP)
	}
	// with auto-attack on, as well: eaten, its first tick, then gone at the
	// next swing
	p.AttackTarget, p.AutoAttack = 2002, true
	at := now.Add(2*time.Second + ConsumeCooldown)
	if err := eatNow(w, sess, Consumable{Name: "Food", Icon: breadIcon, Amount: 10}, at); err != nil {
		t.Fatalf("a meal swinging: %v", err)
	}
	w.mu.Lock()
	w.ownHitLocked(p, "a swing")
	w.mu.Unlock()
	if p.HP != 520 || len(p.Effects) != 0 {
		t.Errorf("a meal swinging: HP %d, %d effects; want 520, 0", p.HP, len(p.Effects))
	}
}

// Food and drink share a two-second recast that starts once a cast has run
// (the owner, 2026-12-03: "1 second cast, 2 second recast that starts after
// the cast"; a second from the use from 2026-11-29): during the cast and the
// two seconds after it neither is taken, whatever the item, and nothing is
// healed or changed, and a refused use starts no wait of its own. A hit
// during a cast does not stop it. The controls: one refused
// for its eater's death starts none, and another player's use is its own.
func TestConsumeCooldown(t *testing.T) {
	w, sess, p, now := newEater(t)
	bread := Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}
	ration := Consumable{Name: "Food", Ration: true, Merchant: true, Genie: true}
	water := Consumable{Drink: true, Name: "well water", Icon: waterIcon, Amount: 2}
	tick := func(at time.Time) {
		w.mu.Lock()
		w.consumableSystem(at)
		w.mu.Unlock()
	}
	refused := func(at time.Time, why string) {
		t.Helper()
		for _, c := range []Consumable{bread, ration, water} {
			if err := w.Consume(sess, c, at); err != ErrConsumeCooling {
				t.Fatalf("%s %s: %v, want ErrConsumeCooling", c.Name, why, err)
			}
		}
	}

	p.HP = 0
	if err := w.Consume(sess, bread, now); err != ErrConsumeNoPlayer {
		t.Fatalf("dead: %v, want ErrConsumeNoPlayer", err)
	}
	p.HP = 500
	if err := w.Consume(sess, bread, now); err != nil {
		t.Fatalf("after a use refused: %v", err)
	}
	refused(now.Add(ConsumeCastTime/2), "during the bread's cast")
	landed := now.Add(ConsumeCastTime)
	tick(landed)
	refused(landed, "as the bread lands")
	refused(landed.Add(ConsumeCooldown-time.Millisecond), "a millisecond short of the recast")
	if p.HP != 510 || p.Power != 100 || len(p.Effects) != 1 || p.HoTNow() != 30 {
		t.Fatalf("refused uses changed something: HP %d power %d, %d effects, HoT %d; want 510, 100, 1, 30",
			p.HP, p.Power, len(p.Effects), p.HoTNow())
	}

	other := &Player{ServerID: 1002, Name: "Other", Level: 20, HP: 500, MaxHP: 1000, Power: 100, MaxPower: 500}
	w.Players[other.ServerID] = other
	sess2 := w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 10), Port: 7000}, 3, 1, 3, 2, true)
	sess2.SetECSEntity(other)
	if err := w.Consume(sess2, bread, now.Add(100*time.Millisecond)); err != nil {
		t.Errorf("another player's bread: %v", err)
	}

	// the water at the recast's end; a hit does not stop its cast (the
	// owner, 2026-12-03 later: food and drink are taken in a fight), and the
	// next waits the recast from its end
	at := landed.Add(ConsumeCooldown)
	if err := w.Consume(sess, water, at); err != nil {
		t.Fatalf("water at the recast's end: %v", err)
	}
	w.mu.Lock()
	w.contactPlayerLocked(p)
	w.mu.Unlock()
	if p.eating == nil {
		t.Fatal("the hit stopped the water's cast")
	}
	tick(at.Add(ConsumeCastTime))
	if p.eating != nil || p.Power != 102 {
		t.Fatalf("the water after its cast: eating %v, power %d; want landed, 102", p.eating != nil, p.Power)
	}
	refused(at.Add(ConsumeCastTime+ConsumeCooldown-time.Millisecond), "after the water, short of its recast")
	if err := w.Consume(sess, bread, at.Add(ConsumeCastTime+ConsumeCooldown)); err != nil {
		t.Errorf("bread a recast after the stopped cast's end: %v", err)
	}
}

// A use of food or drink is a cast of a second (the owner, 2026-12-03,
// "including whats on the genie", then "1 second cast"): nothing is on and nothing healed until it
// has run, then the meal is on with its first tick, as before; the genie's
// ration the same.
func TestEatingIsACast(t *testing.T) {
	for _, c := range []Consumable{
		{Name: "hearty bread", Icon: breadIcon, Amount: 10},
		{Name: "Food", Ration: true, Merchant: true, Genie: true},
		{Drink: true, Name: "well water", Icon: waterIcon, Amount: 2},
	} {
		t.Run(c.Name, func(t *testing.T) {
			w, sess, p, now := newEater(t)
			if err := w.Consume(sess, c, now); err != nil {
				t.Fatal(err)
			}
			w.mu.Lock()
			w.consumableSystem(now.Add(ConsumeCastTime - time.Millisecond))
			w.mu.Unlock()
			if p.HP != 500 || p.Power != 100 || len(p.Effects) != 0 || p.eating == nil {
				t.Fatalf("before the cast ends: HP %d power %d, %d effects, eating %v; want 500, 100, 0, on",
					p.HP, p.Power, len(p.Effects), p.eating != nil)
			}
			w.mu.Lock()
			w.consumableSystem(now.Add(ConsumeCastTime))
			w.mu.Unlock()
			if len(p.Effects) != 1 || p.eating != nil || p.HP == 500 && p.Power == 100 {
				t.Fatalf("at the cast's end: HP %d power %d, %d effects, eating %v; want it on with its first tick",
					p.HP, p.Power, len(p.Effects), p.eating != nil)
			}
		})
	}
	if ConsumeCastTime != time.Second || ConsumeCooldown != 2*time.Second {
		t.Errorf("cast %v, recast %v; want 1 s and 2 s", ConsumeCastTime, ConsumeCooldown)
	}
}

// A hostile act before the cast has run does not stop it (the owner,
// 2026-12-03 later: "they can [eat and drink in combat], but the BUFF it
// gives AFTER the initial heal or mana tick dispels on any hostile inbound or
// outbound action"): the meal lands with its first tick whatever came during
// its cast, and its effect stays but for an act after it lands. The control:
// no act.
func TestAHostileActDoesNotStopEating(t *testing.T) {
	for _, c := range []struct {
		name string
		act  func(w *World, p *Player, at time.Time)
	}{
		{"nothing", func(*World, *Player, time.Time) {}},
		{"its own swing", func(w *World, p *Player, _ time.Time) { w.ownHitLocked(p, "a swing") }},
		{"a hit taken", func(w *World, p *Player, _ time.Time) { w.contactPlayerLocked(p) }},
		{"a blow the tick finds", func(_ *World, p *Player, at time.Time) { p.LastCombatTime = at }},
		{"auto-attack engaged", func(_ *World, p *Player, _ time.Time) { p.AttackTarget = 2002 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, sess, p, now := newEater(t)
			sess.SetCharacterInWorld(true)
			if err := w.Consume(sess, Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}, now); err != nil {
				t.Fatal(err)
			}
			w.mu.Lock()
			c.act(w, p, now.Add(ConsumeCastTime/2))
			w.consumableSystem(now.Add(ConsumeCastTime / 2))
			w.mu.Unlock()
			if p.eating == nil {
				t.Fatal("the cast was stopped")
			}
			w.mu.Lock()
			w.consumableSystem(now.Add(ConsumeCastTime))
			w.mu.Unlock()
			if p.HP != 510 || p.eating != nil || len(p.Effects) != 1 {
				t.Errorf("after the cast: HP %d, eating %v, %d effects; want 510, landed, 1",
					p.HP, p.eating != nil, len(p.Effects))
			}
		})
	}
}

// Every meal and drink on a player drops the moment it commits a hostile act
// or receives one (the owner, 2026-12-03), at the act itself, before any
// tick: its own swing or throw, a hit taken, a harmful spell begun or taken
// in a duel. A row's no-contact rule keeps none of them.
func TestFoodDropsAtAHostileAct(t *testing.T) {
	for _, c := range []struct {
		name string
		act  func(w *World, p *Player)
	}{
		{"its own swing", func(w *World, p *Player) { w.ownHitLocked(p, "a swing") }},
		{"a throw", func(w *World, p *Player) { w.ownHitLocked(p, "a throw") }},
		{"a hit taken", func(w *World, p *Player) { w.contactPlayerLocked(p) }},
		{"a harmful spell", func(w *World, p *Player) { w.foodHostileLocked(p, "a harmful spell") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, sess, p, now := newEater(t)
			eatNow(w, sess, Consumable{Name: "hearty bread", Icon: breadIcon, Amount: 10}, now)
			eatNow(w, sess, Consumable{Drink: true, Name: "plain cider", Icon: waterIcon, Amount: 5, Rule: &FoodRule{}},
				now.Add(ConsumeCooldown))
			if len(p.Effects) != 2 {
				t.Fatalf("eaten and drunk: %d effects", len(p.Effects))
			}
			w.mu.Lock()
			c.act(w, p)
			w.mu.Unlock()
			if len(p.Effects) != 0 || len(p.Buffs) != 0 || p.HoTNow() != 20 || p.PoTNow() != 10 {
				t.Errorf("after the act: %d effects, %d on the channel, HoT %d PoT %d; want 0, 0, 20, 10",
					len(p.Effects), len(p.Buffs), p.HoTNow(), p.PoTNow())
			}
		})
	}
}

// A press at a foe out of reach ends no drink (Slagbreath petition 7618: a
// magician's ale gone at a press meant for a corpse, which went to a goblin 35
// off): its client swings at nothing and says so with a 0x00D8, as at the
// board's wolf and invisibility. The control: the foe in reach, the next
// round's swing ends it.
func TestADrinkOutlastsAPressOutOfReach(t *testing.T) {
	f := newFight(t)
	f.npc.X = 40 // far beyond the reach of 4.5
	eatNow(f.w, f.sess, Consumable{Drink: true, Name: "Ginger Root Ale", Icon: waterIcon, Amount: 127, Duration: 2 * time.Minute,
		Rule: &FoodRule{EndsOnCast: true, EndsOnContact: true}}, f.t0)
	tick := func(at time.Duration) {
		f.tick(at)
		f.w.mu.Lock()
		f.w.consumableSystem(f.t0.Add(at))
		f.w.mu.Unlock()
	}
	if !f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0.Add(2*time.Second)) {
		t.Fatal("not engaged")
	}
	f.p.AutoAttack = true
	tick(2100 * time.Millisecond)
	f.w.SwingOutOfReach(f.sess, f.t0.Add(2200*time.Millisecond))
	for _, at := range []time.Duration{2300 * time.Millisecond, 3 * time.Second, 4 * time.Second} {
		tick(at)
	}
	if !f.p.hasEffect(DrinkEffectID) {
		t.Fatal("a press at a foe out of reach ended the drink")
	}
	f.npc.X = 102 // the foe comes into reach: the next round's swing ends it
	for _, at := range []time.Duration{5 * time.Second, 6 * time.Second, 7 * time.Second} {
		tick(at)
	}
	if f.p.hasEffect(DrinkEffectID) {
		t.Error("a swing that reached its foe left the drink on")
	}
}

// The HoT figure a player is told counts its HP per tic effects' heals (jibrish, 2026-12-07, board jib #1243 item 8;
// Live petition 5860): a bard's Celebration of Health's 176 a tick shows on the stat channel's stat 12 with the HoT
// stat's, a damage over time's tick does not lower it, and the regen itself is unchanged. The control: with the song
// off, the figure is HoTNow's.
func TestHoTShownCountsHealTicks(t *testing.T) {
	p := &Player{ServerID: 1001, Name: "Spoony", Class: 5, Level: 25, BaseSta: 100, HP: 100, MaxHP: 2000}
	p.RecalcStats(true)
	p.Mods.HoT = 10 // a meal
	plain := p.HoTNow()
	read := func() int32 { return int32(binary.LittleEndian.Uint32(SerializeStatUpdate(p)[48:])) }
	if got := read(); got != int32(plain) {
		t.Fatalf("no song: stat 12 %d, want HoTNow's %d", got, plain)
	}
	now := time.Now()
	p.Effects = []*ActiveEffect{
		{SpellID: 700046, Name: "Celebration of Health", HPTick: 176, NextTick: now.Add(effectTick), Until: now.Add(time.Minute)},
		{SpellID: 9002, Name: "Poison", HPTick: -30, Until: now.Add(time.Minute)},
	}
	if got := read(); got != int32(plain+176) {
		t.Errorf("with the song: stat 12 %d, want %d", got, plain+176)
	}
	if p.HoTNow() != plain {
		t.Errorf("the regen's HoT moved: %d, want %d", p.HoTNow(), plain)
	}
}
