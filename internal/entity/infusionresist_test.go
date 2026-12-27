package entity

import (
	"fmt"
	"testing"
	"time"
)

// The alchemist's six Infusions as their effects JSON words them: a price
// that names poison resist, and the power each tick.
var infusionRanks = []struct {
	name             string
	level, hp, power int
}{
	{"Tainted Infusion", 5, 90, 75},
	{"Sickening Infusion", 15, 150, 150},
	{"Poisoned Infusion", 25, 400, 300},
	{"Venomous Infusion", 35, 800, 450},
	{"Virulent Infusion", 45, 1000, 600},
	{"Toxic Infusion", 54, 1600, 800},
}

func infusionJSON(level, hp, power int, resist string) string {
	return fmt.Sprintf(`{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":18,"stack":0,"level":%d,`+
		`"min_level":1,"req_equipment":"Any","sheet_type":"Dmg/Heal","effects":[`+
		`{"id":"01","type":"Dmg/Heal","kind":"hp","amount":%d%s,"scope":"self","target_type":"Self"},`+
		`{"id":"02","type":"Statistic Change","kind":"power_tick","amount":%d}]}`, level, -hp, resist, power)
}

// castInfusion casts an infusion on a caster of 5,000 hit points and is what
// it cost and gave once it has run out.
func castInfusion(t *testing.T, name, json string, set func(p *Player)) (cost, power int) {
	t.Helper()
	def, err := ParseSpellJSON(name, "", json)
	if err != nil {
		t.Fatal(err)
	}
	c := newCaster(t)
	c.p.HP, c.p.MaxHP, c.p.Power, c.p.MaxPower = 5000, 6000, 100, 9000
	set(c.p)
	s := infusion("")
	s.Name, s.Def = name, def
	if !c.w.StartCast(c.sess, s, 0xFFFFFFFF, c.at(0)) {
		t.Fatal("not begun")
	}
	for at := time.Duration(0); at <= 24*time.Second; at += 6 * time.Second {
		c.tick(2*time.Second + castLand + at)
		if at == 0 {
			cost = 5000 - c.p.HP
		}
	}
	if end := 5000 - c.p.HP; end != cost {
		t.Errorf("%s cost %d at its landing and %d by its end: the price is paid once", name, cost, end)
	}
	return cost, c.p.Power - 100
}

// An Infusion's price is cut by its caster's poison resist, as its draught's
// is (potion.go usePotion), paid once; no other resist cuts it, and its power
// is whole.
func TestAnInfusionsPriceIsCutByPoisonResist(t *testing.T) {
	for _, r := range infusionRanks {
		json := infusionJSON(r.level, r.hp, r.power, `,"resist":"pr"`)
		last := r.hp + 1
		for _, pr := range []int{0, 100, 200, 315} {
			want := resolvePlayerElemental(playerElem{d0: r.hp, resist: pr}).Taken
			cost, power := castInfusion(t, r.name, json, func(p *Player) { p.PoisonR = pr })
			if cost != want || cost >= last || power != 3*r.power {
				t.Errorf("%s at %d PR: cost %d (want %d, below %d), power %d (want %d)", r.name, pr, cost, want, last, power, 3*r.power)
			}
			t.Logf("%s at %d PR: %d health", r.name, pr, cost)
			last = cost
		}
		cost, _ := castInfusion(t, r.name, json, func(p *Player) {
			p.ArcaneR, p.FireR, p.ColdR, p.LightningR, p.DiseaseR = 315, 315, 315, 315, 315
		})
		if cost != r.hp {
			t.Errorf("%s with every resist but poison: cost %d, want %d", r.name, cost, r.hp)
		}
	}
}

// A self spell's price that names no resist is taken whole at any resist.
func TestASelfPriceOfNoResistIsWhole(t *testing.T) {
	for _, res := range []string{"", `,"resist":"none"`, `,"resist":"mind"`} {
		cost, _ := castInfusion(t, "Test Price", infusionJSON(25, 400, 300, res), func(p *Player) {
			p.PoisonR, p.ArcaneR = 315, 315
		})
		if cost != 400 {
			t.Errorf("resist %q: cost %d, want 400", res, cost)
		}
	}
}
