package entity

import (
	"testing"
	"time"
)

func TestProphetRenewalsSurviveLethalBursts(t *testing.T) {
	r := newTemplateRig(t)
	const abilities = `[
		{"kind":"thresholdheal","name":"Envaric Renewal","below":10},
		{"kind":"thresholdheal","name":"Envaric Renewal","below":10},
		{"kind":"thresholdheal","name":"Envaric Renewal","below":5}
	]`
	if _, err := r.db.Exec("INSERT INTO classtemplates (name, class, abilities) VALUES ('prophet of envar', 0, ?)", abilities); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll brute", "prophet of envar")
	boss := r.npc("Gnoll Brute")
	if boss.tmpl == nil || len(boss.tmpl.thresholdHeals) != 3 {
		t.Fatal("the Prophet did not load all three threshold heals")
	}
	const full = 200004
	boss.MaxHP, boss.HP = full, full
	p, _ := r.player("Climber", 2001.5, 100)
	r.fight(boss, p.ServerID)

	applyHit := func(damage int, class hitClass, now time.Time) int {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		landed := r.w.npcTakesAsLocked(boss, damage, now, class)
		boss.HP = max(0, boss.HP-landed)
		return landed
	}

	const lethal = 300000
	if got := applyHit(10000, hitMelee, r.at(0)); got != 10000 {
		t.Fatalf("ordinary hit landed %d, want 10000", got)
	}
	for i, phase := range []struct {
		hp   int
		kind hitClass
	}{
		{20000, hitMelee},
		{20000, hitSpell},
		{10000, hitMelee},
	} {
		elapsed := time.Duration(i) * time.Second
		applyHit(lethal, phase.kind, r.at(elapsed))
		if boss.HP != phase.hp {
			t.Fatalf("phase %d clipped lethal hit to %d HP, want %d", i+1, boss.HP, phase.hp)
		}
		if got := applyHit(lethal, hitSpell, r.at(elapsed)); got != 0 {
			t.Fatalf("phase %d let %d damage through before its heal", i+1, got)
		}
		r.tick(elapsed + 100*time.Millisecond)
		if boss.HP != full || boss.tfight.thresholdHealsUsed != i+1 {
			t.Fatalf("phase %d left %d HP after %d heals", i+1, boss.HP, boss.tfight.thresholdHealsUsed)
		}
	}
	if got := applyHit(lethal, hitSpell, r.at(3*time.Second)); got != lethal || boss.HP != 0 {
		t.Fatalf("lethal hit after the third heal landed %d and left %d HP", got, boss.HP)
	}

	boss.endTemplateFight()
	boss.HP = full
	r.fight(boss, p.ServerID)
	applyHit(lethal, hitSpell, r.at(4*time.Second))
	if boss.HP != 20000 {
		t.Fatalf("a new fight reached %d HP, want its first threshold", boss.HP)
	}
}
