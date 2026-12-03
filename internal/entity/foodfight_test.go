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
	if err := w.Consume(sess, Consumable{Name: "bread", Amount: 100, Also: 7}, now); err != nil {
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

// A meal eaten in a fight heals nothing, first tick included (its power still
// comes); its ticks are paused while the fight lasts and run again after.
func TestFoodHealsNothingInAFight(t *testing.T) {
	w, sess, p, now := newEater(t)
	foodRunsThroughFights = true // the meal kept through the fight, to see it paused
	defer func() { foodRunsThroughFights = false }()
	p.LastCombatTime = now // a blow just given or taken
	if err := w.Consume(sess, Consumable{Name: "bread", Amount: 100, Also: 7}, now); err != nil {
		t.Fatal(err)
	}
	if p.HP != 500 || p.Power != 107 {
		t.Fatalf("eaten in a fight: %d HP, %d power; want 500 (no heal), 107", p.HP, p.Power)
	}
	regenOnce(w, now.Add(time.Second))
	if p.HP != 520 {
		t.Fatalf("a tick in a fight: %d HP; want 520 (its own HoT alone)", p.HP)
	}
	regenOnce(w, now.Add(CombatMusicHold+time.Second))
	if p.HP != 640 {
		t.Fatalf("a tick after the fight: %d HP; want 640 (the meal again)", p.HP)
	}
	// a fight beginning pauses it again: auto-attack on
	p.AttackTarget, p.AutoAttack = 99, true
	regenOnce(w, now.Add(CombatMusicHold+2*time.Second))
	if p.HP != 660 {
		t.Fatalf("a tick swinging: %d HP; want 660", p.HP)
	}
}

// A drink's heal over time is food's too: none in a fight; its power runs.
func TestDrinkHealsNothingInAFight(t *testing.T) {
	w, sess, p, now := newEater(t)
	p.LastCombatTime = now
	if err := w.Consume(sess, Consumable{Drink: true, Name: "wine", Amount: 9, Also: 100}, now); err != nil {
		t.Fatal(err)
	}
	if p.HP != 500 || p.Power != 109 {
		t.Fatalf("drunk in a fight: %d HP, %d power; want 500, 109", p.HP, p.Power)
	}
	regenOnce(w, now.Add(time.Second))
	if p.HP != 520 {
		t.Fatalf("a tick in a fight: %d HP; want 520", p.HP)
	}
}

// In a duel, counting down or fighting, food heals nothing (Smitezilla's meal
// ran its 880 a tick through a duel begun 24 s after it).
func TestFoodHealsNothingInADuel(t *testing.T) {
	d := newDuelists(t)
	d.a.HP, d.a.MaxHP = 500, 1000
	d.w.DuelChallenge(d.sa, d.aSeesB, "", 0, d.at(0))
	if err := d.w.Consume(d.sa, Consumable{Name: "Crafted meal", Amount: 100}, d.at(0)); err != nil {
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
