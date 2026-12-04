package entity

import (
	"testing"
	"time"
)

// Food never heals in a fight or a duel (foodfight.go, the owner 2026-12-03).
// The eater (newEater): 500/1000 HP, its own HoT 20, so a tick with no food
// is +20 and with a 100 HoT meal +120.

func regenOnce(w *World, now time.Time) {
	w.mu.Lock()
	w.TickCount = 0
	w.regenSystem(now)
	w.mu.Unlock()
}

// The control: out of a fight a meal's first tick and its ticks heal.
func TestFoodHealsOutOfAFight(t *testing.T) {
	w, sess, p, now := newEater(t)
	if err := eatNow(w, sess, Consumable{Name: "bread", Amount: 100, Also: 7}, now); err != nil {
		t.Fatal(err)
	}
	if p.HP != 600 || p.Power != 107 {
		t.Fatalf("eaten out of a fight: %d HP, %d power; want 600, 107", p.HP, p.Power)
	}
	regenOnce(w, now.Add(time.Second))
	if p.HP != 720 {
		t.Fatalf("a tick out of a fight: %d HP; want 720", p.HP)
	}
}

// A meal eaten just before a fight: its ticks are paused while the fight
// lasts and run again after (eaten in the fight, its first tick lands and a
// hostile act ends it, TestAMealInAFightIsEaten).
func TestFoodHealsNothingInAFight(t *testing.T) {
	w, sess, p, now := newEater(t)
	foodRunsThroughFights = true // the meal kept through the fight, to see it paused
	defer func() { foodRunsThroughFights = false }()
	if err := eatNow(w, sess, Consumable{Name: "bread", Amount: 100, Also: 7}, now); err != nil {
		t.Fatal(err)
	}
	if p.HP != 600 || p.Power != 107 {
		t.Fatalf("eaten out of a fight: %d HP, %d power; want 600, 107", p.HP, p.Power)
	}
	p.LastCombatTime = now.Add(time.Second) // a blow given or taken
	regenOnce(w, now.Add(2*time.Second))
	if p.HP != 620 {
		t.Fatalf("a tick in a fight: %d HP; want 620 (its own HoT alone)", p.HP)
	}
	regenOnce(w, now.Add(time.Second+CombatMusicHold+time.Second))
	if p.HP != 740 {
		t.Fatalf("a tick after the fight: %d HP; want 740 (the meal again)", p.HP)
	}
	// a fight beginning pauses it again: auto-attack on
	p.AttackTarget, p.AutoAttack = 99, true
	regenOnce(w, now.Add(time.Second+CombatMusicHold+2*time.Second))
	if p.HP != 760 {
		t.Fatalf("a tick swinging: %d HP; want 760", p.HP)
	}
}

// A drink's heal over time is food's too: drunk before a fight, none of its
// ticks in the fight. One drunk in the fight is taken, its first tick of
// health and power at once (the owner, 2026-12-03 later: "the BUFF it gives
// AFTER the initial heal or mana tick dispels").
func TestDrinkHealsNothingInAFight(t *testing.T) {
	w, sess, p, now := newEater(t)
	if err := eatNow(w, sess, Consumable{Drink: true, Name: "wine", Amount: 9, Also: 100}, now); err != nil {
		t.Fatal(err)
	}
	if p.HP != 600 || p.Power != 109 {
		t.Fatalf("drunk out of a fight: %d HP, %d power; want 600, 109", p.HP, p.Power)
	}
	p.LastCombatTime = now.Add(time.Second)
	regenOnce(w, now.Add(2*time.Second))
	if p.HP != 620 {
		t.Fatalf("a tick in a fight: %d HP; want 620", p.HP)
	}
	power := p.Power
	if err := eatNow(w, sess, Consumable{Drink: true, Name: "wine", Amount: 9, Also: 100}, now.Add(3*time.Second)); err != nil {
		t.Fatalf("a drink in a fight: %v", err)
	}
	if p.HP != 720 || p.Power != power+9 {
		t.Fatalf("a drink in a fight: %d HP, %d power; want 720, %d (its first tick)", p.HP, p.Power, power+9)
	}
}

// In a duel, counting down or fighting, food heals nothing (Smitezilla's meal
// ran its 880 a tick through a duel begun 24 s after it).
func TestFoodHealsNothingInADuel(t *testing.T) {
	d := newDuelists(t)
	d.a.HP, d.a.MaxHP = 500, 1000
	d.w.DuelChallenge(d.sa, d.aSeesB, "", 0, d.at(0))
	if err := eatNow(d.w, d.sa, Consumable{Name: "Crafted meal", Amount: 100}, d.at(0)); err != nil {
		t.Fatal(err)
	}
	if d.a.HP != 600 {
		t.Fatalf("eaten before the duel's acceptance: %d HP; want 600", d.a.HP)
	}
	match := d.w.duels.of[d.a.ServerID]
	d.w.DuelBoxAnswer(d.sb, DuelBoxID(match.ID), 0, d.at(time.Second))
	if match.Phase != duelCountdown {
		t.Fatalf("phase %d, want the countdown", match.Phase)
	}
	own := d.a.HoTNow() - d.a.foodHoT()
	hp := d.a.HP
	regenOnce(d.w, d.at(2*time.Second))
	if d.a.HP != hp+own {
		t.Fatalf("a tick in the countdown: %d HP; want %d (no food)", d.a.HP, hp+own)
	}
	d.countDown(t, match, time.Second)
	hp = d.a.HP
	regenOnce(d.w, d.at(DuelCountdown+3*time.Second))
	if d.a.HP != hp+own {
		t.Fatalf("a tick in the duel: %d HP; want %d (no food)", d.a.HP, hp+own)
	}
}
