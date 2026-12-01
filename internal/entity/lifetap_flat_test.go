package entity

import (
	"testing"
	"time"
)

// flatStrike is a drain like the vampire's strike: 800 + 100% of INT, its
// caster healed a fixed 400 at each take that lands ("give_flat").
func flatStrike(amount int, give string) CastSpell {
	return wbSpell(9704, 40, 1, "Test Flat Strike", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"stack":0,"level":40,
		"effects":[{"id":"0957","type":"Drain","kind":"drain","amount":`+itoa(-amount)+`,"scale":"int","scale_pct":100`+give+`}]}`)
}

// A drain with a fixed give heals its caster exactly that at every take, at
// low and high INT and below that figure's damage; near full health it stops
// at the most; resisted, it heals nothing. The controls: a percent share and
// a plain drain give as before.
func TestADrainWithAFlatGive(t *testing.T) {
	for _, c := range []struct {
		name          string
		amount, int_  int
		give          string
		hp, wantGain  int
		wantTookAtMin int
	}{
		{"low INT", 800, 20, `,"give_flat":400`, 1000, 400, 820},
		{"high INT", 800, 400, `,"give_flat":400`, 1000, 400, 1150}, // INT counts to its cap
		{"below 400 damage", 100, 0, `,"give_flat":400`, 1000, 400, 100},
		{"near full health", 800, 20, `,"give_flat":400`, 2900, 100, 820},
		{"share control", 800, 20, `,"give_pct":50`, 1000, 410, 820},
		{"plain control", 800, 20, ``, 1000, 820, 820},
	} {
		t.Run(c.name, func(t *testing.T) {
			noResist(t)
			sp := flatStrike(c.amount, c.give)
			if c.amount == 100 {
				sp = wbSpell(9704, 40, 1, "Test Flat Strike", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"stack":0,"level":40,
					"effects":[{"id":"0957","type":"Drain","kind":"drain","amount":-100,"give_flat":400}]}`)
			}
			if len(sp.Def.Unsupported) != 0 {
				t.Fatalf("read with %v left over", sp.Def.Unsupported)
			}
			k := newCaster(t)
			k.p.Level, k.p.HP, k.p.MaxHP, k.p.Int = 40, c.hp, 3000, c.int_
			k.npc.HP, k.npc.MaxHP, k.npc.Level = 20000, 20000, 40
			k.landSeen(t, sp, k.npcO)
			if took, gained := 20000-k.npc.HP, k.p.HP-c.hp; took != c.wantTookAtMin || gained != c.wantGain {
				t.Errorf("the creature lost %d, the caster gained %d; want %d and %d", took, gained, c.wantTookAtMin, c.wantGain)
			}
		})
	}
}

// Resisted by a creature, a drain's damage lands at its least (its figure
// without its scale: workbook.go's leastHarm), a hit for damage that still
// gives the fixed heal; a take of nothing gives nothing (TestDrainShareFlat).
func TestAResistedFlatGiveHealsOnItsLeast(t *testing.T) {
	old := procIntn
	procIntn = func(int) int { return 0 }
	t.Cleanup(func() { procIntn = old })
	k := newCaster(t)
	k.p.Level, k.p.HP, k.p.MaxHP, k.p.Int = 40, 1000, 3000, 200
	k.npc.HP, k.npc.MaxHP, k.npc.Level = 20000, 20000, 60
	k.landSeen(t, flatStrike(800, `,"give_flat":400,"resist":"ar"`), k.npcO)
	if k.npc.HP != 19200 || k.p.HP != 1400 {
		t.Errorf("resisted: the creature has %d, the caster %d; want 19200 and 1400", k.npc.HP, k.p.HP)
	}
}

// drainShare with a fixed give: the give for any take, nothing for none.
func TestDrainShareFlat(t *testing.T) {
	for _, c := range []struct{ flat, pct, n, want int }{{400, 0, 1200, 400}, {400, 0, 50, 400}, {400, 50, 1200, 400}, {400, 0, 0, 0}, {0, 50, 1200, 600}} {
		if got := drainShare(SpellEffect{DrainFlat: c.flat, DrainPct: c.pct}, c.n); got != c.want {
			t.Errorf("drainShare(flat %d, %d%%, %d) = %d, want %d", c.flat, c.pct, c.n, got, c.want)
		}
	}
}

// In a duel a fixed give heals the caster that figure too, not the duel's
// share of it: the take (the hit at the duel's share) only has to land.
func TestAFlatGiveInADuel(t *testing.T) {
	d := newDuelists(t)
	d.start(t)
	sp := flatStrike(100, `,"give_flat":400`)
	sp.Range = 30
	d.b.MaxHP, d.b.HP = 5000, 1000
	a0 := d.a.HP
	at := d.at(2 * time.Second)
	if !d.w.StartCast(d.sb, sp, d.bSeesA, at) {
		t.Fatalf("the strike was refused: %q", duelLines(duelDrain(d.sb)))
	}
	d.w.mu.Lock()
	d.w.castSystem(at.Add(sp.CastTime + castLand))
	d.w.mu.Unlock()
	if d.a.HP >= a0 {
		t.Fatalf("the opponent took nothing")
	}
	if d.b.HP != 1400 {
		t.Errorf("the caster has %d after the duel's take of %d, want 1400", d.b.HP, a0-d.a.HP)
	}
}
