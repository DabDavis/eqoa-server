package entity

import (
	"testing"
	"time"
)

func TestCazicTouchRollsPerSwingWithCurrentINT(t *testing.T) {
	c := newCaster(t)
	c.npc.Name, c.npc.Level = "CazicThule", 65
	r := newTemplateRig(t)
	const touch = `[{"kind":"sethp","name":"Touch of Cazic","set_hp":10,"every":30,"first":10,"chance":25}]`
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, abilities) VALUES
		('iod cazicthule', 0, ?), ('heroic cazicthule', 0, ?)`, touch, touch); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT INTO npctemplate (name, template) VALUES ('cazicthule', 'iod cazicthule')`); err != nil {
		t.Fatal(err)
	}
	if _, err := c.w.LoadClassTemplates(r.db); err != nil {
		t.Fatal(err)
	}
	if c.npc.tmpl == nil || c.npc.tmpl.cazicTouch == nil || len(c.npc.tmpl.moments) != 0 {
		t.Fatal("the Isle of Dread template should load Touch of Cazic on swings only")
	}
	heroic := c.w.templates.byName["heroic cazicthule"]
	if heroic == nil || heroic.cazicTouch != nil || len(heroic.moments) != 1 {
		t.Fatal("the Heroic template's ability should still load as written")
	}

	c.npc.CurrentEnemy = c.p.ServerID
	c.p.HP, c.p.MaxHP = 5000, 5000
	originalDie := bossMomentIntn
	t.Cleanup(func() { bossMomentIntn = originalDie })
	roll, rolls := 0, 0
	bossMomentIntn = func(bound int) int {
		if bound != 10000 {
			t.Fatalf("the Touch rolled against %d, want 10000", bound)
		}
		rolls++
		return roll
	}
	c.w.bossMomentsLocked(c.npc, c.npc.fight(), c.at(0))
	c.w.bossMomentsLocked(c.npc, c.npc.fight(), c.at(10*time.Second))
	if rolls != 0 || c.p.HP != 5000 {
		t.Fatal("the old clock still triggers Touch of Cazic")
	}

	checkSwing := func(at time.Duration, die, wantHP int) {
		t.Helper()
		c.p.HP, roll = 5000, die
		before := rolls
		c.w.npcRoundAtLocked(c.npc, c.p.ServerID, c.at(at), func() bool { return false })
		if rolls != before+1 || c.p.HP != wantHP {
			t.Fatalf("at %v on roll %d: %d rolls and %d HP, want 1 roll and %d HP", at, die, rolls-before, c.p.HP, wantHP)
		}
	}
	checkSwing(11*time.Second, 1000, 5000)
	checkSwing(12*time.Second, 999, 10) // another swing in the same quad

	pe := NewPotionEffect(50106, "Transmutive Potion",
		"Target, Decrease STR by 125, Decrease STA by 125, Decrease AGI by 75, Decrease DEX by 75, Decrease WIS by 75, Decrease INT by 125, Decrease CHA by 75, Decrease AC by 300, 24sec",
		"", 0, "", 0, 0)
	pe.SetBody(2169562799)
	if refusal := c.use(t, pe, c.npcO, 13*time.Second); refusal != "" {
		t.Fatalf("potion refused: %q", refusal)
	}
	if mods := c.npc.creatureModsAt(c.at(13 * time.Second)); mods.Int != -125 {
		t.Fatalf("the potion changed INT by %d, want -125", mods.Int)
	}
	checkSwing(13*time.Second, 166, 5000) // 25 INT: 25*1000/150
	checkSwing(14*time.Second, 165, 10)

	c.npc.Effects = append(c.npc.Effects, &ActiveEffect{Until: c.at(20 * time.Second), Mods: StatMods{Int: -30}})
	checkSwing(17*time.Second, 150, 5000) // -5 INT: held at the 1.5% floor
	checkSwing(18*time.Second, 149, 10)
	checkSwing(37*time.Second, 999, 10) // the potion expired and the base rate is back
}
