package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/elemental"
)

// Use the spell's workbook components so the test also checks that its disease
// element reaches the active pet buff alongside its stat and healing effects.
func soulMasteryPlusOn(t *testing.T, owner *Player, now time.Time) *ActiveEffect {
	t.Helper()
	const effects = `{"v":1,"scope":"pet","duration_s":1800,"effects":[
		{"kind":"stat","stat":"str","amount":90},{"kind":"stat","stat":"sta","amount":90},
		{"kind":"stat","stat":"dex","amount":90},{"kind":"stat","stat":"hot","amount":150},
		{"kind":"proc","procs":[{"kind":"hp","amount":-2350,"resist":"dr","on":"offense","scope":"target","target_type":"Enemy"}]}]}`
	def, err := ParseSpellJSON("Soul Mastery +", "", effects)
	if err != nil {
		t.Fatal(err)
	}
	spell := CastSpell{SpellID: 900977, Name: "Soul Mastery +", Level: 51, Def: def}
	buff := lasting(&castState{spell: spell, caster: owner.ServerID}, owner, now)
	if buff == nil || buff.Proc != 2350 || buff.Rules.Resist != StatDR {
		t.Fatalf("Soul Mastery + landed as %+v", buff)
	}
	return buff
}

func TestSoulMasteryProcAgainstMob(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	defer func(old func(int) int) { procIntn = old }(procIntn)
	r := newTagRig(t)
	r.pet.Effects = []*ActiveEffect{soulMasteryPlusOn(t, r.p, r.t0)}
	r.npc.tmpl = &ClassTemplate{}
	for _, tc := range []struct {
		element string
		resist  int
		want    int
	}{
		{"DR", 0, 2350},
		{"DR", 50, 1175},
		{"DR", 100, 0},
		{"FR", 100, 2350},
	} {
		r.npc.tmpl.ResistKind, r.npc.tmpl.ResistPct = tc.element, tc.resist
		r.npc.HP = r.npc.MaxHP
		procIntn = dice(0, 99)
		r.w.petProcsLocked(r.ps, r.npc, r.t0)
		if got := r.npc.MaxHP - r.npc.HP; got != tc.want {
			t.Errorf("%s %d: mob took %d, want %d", tc.element, tc.resist, got, tc.want)
		}
	}
}

func TestSoulMasteryProcInDuel(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental, Mode: elemental.ModeResistanceScaled, Partial: true})()
	defer func(old func(int) int) { procIntn = old }(procIntn)
	defer func(old func() float64) { resistRand = old }(resistRand)
	d := newDuelists(t)
	duel := d.start(t)
	pet := &NPC{ServerID: 4005, Name: "Haunting Death", Owner: d.b.ServerID, Level: 54}
	d.w.NPCs[pet.ServerID] = pet
	pet.Effects = []*ActiveEffect{soulMasteryPlusOn(t, d.b, d.t0)}
	ps := &petState{owner: d.b, npc: pet}
	d.a.MaxHP, d.a.FireR = 5000, 315
	for _, tc := range []struct {
		name  string
		dr    int
		rolls []float64
		want  int
	}{
		{"zero disease resist", 0, nil, 1175},
		{"held", 175, []float64{0.75}, 588},
		{"partial", 175, []float64{0.1, 0.25, 0.5}, 881},
		{"failed", 175, []float64{0.1, 0.9}, 1175},
		{"lowered", -35, nil, 1293},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d.a.HP, d.a.DiseaseR = d.a.MaxHP, tc.dr
			rolls := tc.rolls
			resistRand = func() float64 {
				if len(rolls) == 0 {
					t.Fatal("unexpected elemental resist roll")
				}
				roll := rolls[0]
				rolls = rolls[1:]
				return roll
			}
			procIntn = dice(0, 99)
			d.w.duelPetProcsLocked(duel, ps, duelMark{t: d.a}, d.at(time.Second))
			if got := d.a.MaxHP - d.a.HP; got != tc.want || len(rolls) != 0 {
				t.Errorf("duelist took %d, want %d (%d unused resist rolls)", got, tc.want, len(rolls))
			}
		})
	}
}

func TestDuelPetTemplateProcUsesItsOwnElement(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	defer func(old func(int) int) { templateIntn = old }(templateIntn)
	templateIntn = dice(0)
	d := newDuelists(t)
	duel := d.start(t)
	pet := &NPC{ServerID: 4005, Owner: d.b.ServerID}
	d.w.NPCs[pet.ServerID] = pet
	tmpl := &ClassTemplate{}
	tmpl.ProcChance, tmpl.ProcDamage = 100, 400
	ps := &petState{owner: d.b, npc: pet, tmpl: &petTemplate{tmpl: tmpl}}
	d.a.DiseaseR = 175
	for _, tc := range []struct {
		element string
		want    int
	}{{"DR", 100}, {"FR", 200}, {"", 200}} {
		tmpl.ProcResist = tc.element
		d.a.HP = d.a.MaxHP
		d.w.duelPetProcsLocked(duel, ps, duelMark{t: d.a}, d.at(time.Second))
		if got := d.a.MaxHP - d.a.HP; got != tc.want {
			t.Errorf("template proc with element %q took %d, want %d", tc.element, got, tc.want)
		}
	}
}
