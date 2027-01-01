package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// An ability's hate_add (database.TemplateAbility.HateAdd; work board 4223, Slagbreath petition 8892):
// flat hate a pet's taunt or harmful spell adds once a cast that lands, on top of what it adds
// without it. Every figure, player, creature and spell here is made up.

func TestHateAddIsATauntsOrAHarmfulSpells(t *testing.T) {
	for _, text := range []string{
		`[{"kind":"taunt","every":12,"first":1,"hate_add":750,"hits":[[1,0,0]]}]`,
		`[{"kind":"nuke","every":12,"hate_add":1},{"kind":"aoe","every":20,"hate_add":0}]`,
		`[{"kind":"lifetap","every":12,"hate_add":100000}]`,
		`[{"kind":"root","every":12,"hate_add":5},{"kind":"dot","every":9,"hate_add":5},{"kind":"debuff","every":9,"spell":"x","hate_add":5}]`,
	} {
		if _, err := database.ParseTemplateAbilities(text); err != nil {
			t.Errorf("%s refused: %v", text, err)
		}
	}
	for _, text := range []string{
		`[{"kind":"heal","every":12,"hate_add":5}]`,
		`[{"kind":"buff","every":12,"stat":"ac","hate_add":5}]`,
		`[{"kind":"summon","every":12,"npc":"x","count":1,"hate_add":5}]`,
		`[{"kind":"taunt","every":12,"hate_add":-1}]`,
		`[{"kind":"nuke","every":12,"hate_add":100001}]`,
		`[{"kind":"taunt","every":12,"hate_add":7.5}]`,
	} {
		if _, err := database.ParseTemplateAbilities(text); err == nil {
			t.Errorf("%s taken", text)
		}
	}
}

// hateAddTaunt casts a pet's first taunt, with add as its hate_add, on a creature another player
// has 5,000 hate on, at the server's setting, and gives the pet's hate after its cuts.
func hateAddTaunt(t *testing.T, setting, level int, kind string, add int) (int64, int) {
	t.Helper()
	r := newTagRig(t)
	setTauntAdd(t, r.w, setting)
	r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
	const other EntityID = 7777
	r.npc.Threats = map[EntityID]int64{other: 5000}
	r.npc.CurrentEnemy = other
	r.pet.Level = level
	r.ps.earth, r.ps.enchanter = kind == "earth", kind == "enchanter"
	taunts := twoTaunts()
	taunts[0].HateAdd = add
	r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: taunts}}
	r.w.mu.Lock()
	cast := r.w.petCastLocked(r.ps, 0, r.npc, r.t0)
	r.w.mu.Unlock()
	if !cast {
		t.Fatal("not cast")
	}
	return r.npc.Threats[r.pet.ServerID], petTauntHatePermille(r.ps)
}

// Above 0 the figure it goes onto is the taunt's, before the record's and the setting's percents;
// at 0 it goes onto the margin above the top. The pet's own cut takes its share of the whole, and
// without hate_add the figures are as before.
func TestHateAddOnATaunt(t *testing.T) {
	for _, kind := range []string{"other", "earth", "enchanter"} {
		for _, setting := range []int{100, 220} {
			plain, permille := hateAddTaunt(t, setting, 46, kind, 0)
			with, _ := hateAddTaunt(t, setting, 46, kind, 750)
			want := petTauntHateKept(pctOf(int64(playerTauntHate(petTauntAddAmount(46, false)+750)), setting), permille)
			before := petTauntHateKept(pctOf(int64(playerTauntHate(petTauntAddAmount(46, false))), setting), permille)
			if plain != before || with != want || with <= plain {
				t.Errorf("setting %d, %s pet: %d without (want %d), %d with (want %d)", setting, kind, plain, before, with, want)
			}
		}
		plain, permille := hateAddTaunt(t, 0, 46, kind, 0)
		with, _ := hateAddTaunt(t, 0, 46, kind, 750)
		margin := int64(46 * petTauntMarginPerLevel) // above a tenth of the 5,000
		if want := petTauntHateKept(5000+margin, permille); plain != want {
			t.Errorf("setting 0, %s pet: %d without, want %d", kind, plain, want)
		}
		if want := petTauntHateKept(5000+margin+750, permille); with != want {
			t.Errorf("setting 0, %s pet: %d with, want %d", kind, with, want)
		}
	}
}

// Each taunt has its own: the 30 s one's hate_add is not the 12 s one's.
func TestHateAddOfEachTauntIsItsOwn(t *testing.T) {
	for i, add := range []int{400, 1200} {
		r := newTagRig(t)
		setTauntAdd(t, r.w, 220)
		r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
		r.npc.Threats = map[EntityID]int64{7777: 1_000_000}
		r.pet.Level = 46
		taunts := twoTaunts()
		taunts[0].HateAdd, taunts[1].HateAdd = 400, 1200
		r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: taunts}}
		r.w.mu.Lock()
		r.w.petCastLocked(r.ps, i, r.npc, r.t0)
		r.w.mu.Unlock()
		want := pctOf(int64(playerTauntHate(petTauntAddAmount(46, i == 1)+add)), 220)
		if got := r.npc.Threats[r.pet.ServerID]; got != want {
			t.Errorf("taunt %d: %d hate, want %d", i+1, got, want)
		}
	}
}

// The exceptions stand with hate_add: a Metal Moogie keeps to his challenger, and a creature a
// grouped tank holds is not taunted off them.
func TestHateAddKeepsTheExceptions(t *testing.T) {
	for _, setting := range []int{0, 220} {
		for _, tank := range []bool{false, true} {
			r := newTagRig(t)
			setTauntAdd(t, r.w, setting)
			if tank {
				r.p.GroupID, r.friend.GroupID = 77, 77
			} else {
				r.npc.challenge = &npcChallenge{}
			}
			r.npc.Threats = map[EntityID]int64{r.friend.ServerID: 10}
			r.npc.CurrentEnemy = r.friend.ServerID
			taunts := twoTaunts()
			taunts[0].HateAdd = 750
			r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: taunts}}
			r.w.mu.Lock()
			r.w.petCastLocked(r.ps, 0, r.npc, r.t0)
			r.w.mu.Unlock()
			if got := r.npc.Threats[r.pet.ServerID]; got != 0 || r.npc.CurrentEnemy != r.friend.ServerID {
				t.Errorf("setting %d, grouped tank %v: the pet's hate %d, enemy %d; want none and the friend", setting, tank, got, r.npc.CurrentEnemy)
			}
		}
	}
}

// A dummy's hate is its own: no hate_add on it, in either mode.
func TestHateAddLeavesADummyAlone(t *testing.T) {
	for _, setting := range []int{0, 220} {
		var got [2]int64
		for i, add := range []int{0, 750} {
			r := newTagRig(t)
			setTauntAdd(t, r.w, setting)
			r.npc.Dummy = TrainingDummy
			taunts := twoTaunts()
			taunts[0].HateAdd = add
			r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: taunts}}
			r.w.mu.Lock()
			r.w.petCastLocked(r.ps, 0, r.npc, r.t0)
			r.w.mu.Unlock()
			got[i] = r.npc.Threats[r.pet.ServerID]
		}
		if got[0] != got[1] {
			t.Errorf("setting %d: a dummy's hate %d without, %d with hate_add", setting, got[0], got[1])
		}
	}
}

// A harmful spell's goes on once a cast on each foe it lands on (an area spell's others too), none
// for a resisted one, on top of what its damage or debuff gives; a damage over time's once as it
// lands, not with its ticks.
func TestHateAddOnAPetsSpells(t *testing.T) {
	gust := `{"v":1,"scope":"target_aoe","target_type":"Enemy","harmful":true,"stack":0,"level":40,"radius":15,
		"effects":[{"id":"0001","type":"Dmg/Heal","kind":"hp","amount":-100,"resist":"cr"},{"id":"0001","type":"Dmg/Heal","kind":"hp2","amount":-40,"resist":"cr"}]}`
	hold := `{"v":1,"scope":"target_aoe","target_type":"Enemy","harmful":true,"duration_s":10,"stack":0,"level":40,"radius":15,
		"effects":[{"id":"0002","type":"Statistic Absolute","kind":"speed","amount":-50,"absolute":true}]}`
	burn := `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":24,"stack":0,"level":40,
		"effects":[{"kind":"hp_tick","amount":-100}]}`
	weak := `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":60,"stack":0,"level":40,
		"effects":[{"id":"0003","type":"Statistic Change","kind":"stat","stat":"str","amount":-10}]}`
	defer func(f func(int) int) { rootIntn = f }(rootIntn)
	rootIntn = func(int) int { return 9999 } // no root resisted
	// hate is what a cast leaves on the target, the foe 8 off and the one 40 off; with immune the
	// two near foes take nothing of it (a cold nuke at the cold immune, a root at raid bosses).
	hate := func(kind, line string, add int, immune bool) (on, near, far int64) {
		t.Helper()
		r := newPetRig(t)
		pet, _ := r.summon(t, fireElemental(), 0)
		ps := r.w.pets[r.p.ServerID]
		mk := func(id EntityID, dx float32) *NPC {
			n := &NPC{ServerID: id, Name: "Test Crab", Level: 40, HP: 50000, MaxHP: 50000, X: pet.X + 3 + dx, Y: pet.Y, Z: pet.Z, World: pet.World}
			r.w.NPCs[id] = n
			r.w.SpatialIndex.Insert(id, n.X, n.Z)
			return n
		}
		target, by, off := mk(7101, 0), mk(7102, 8), mk(7103, 40)
		for _, n := range []*NPC{target, by} {
			n.coldImmune, n.listedRaidBoss = immune, immune
		}
		spell := wbSpell(9611, 40, 1, "Test Cast", line)
		a := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: kind, HateAdd: add}}
		r.w.mu.Lock()
		r.w.petLandLocked(&petCast{ps: ps, tmpl: ps.tmpl, a: a, spell: &spell, target: target.ServerID}, r.at(20*time.Second))
		r.w.mu.Unlock()
		return target.Threats[pet.ServerID], by.Threats[pet.ServerID], off.Threats[pet.ServerID]
	}
	for _, c := range []struct {
		kind, line string
		splash     bool
	}{
		{database.AbilityNuke, gust, true}, // two hits, one hate_add
		{database.AbilityLifetap, gust, true},
		{database.AbilityRoot, hold, true},
		{database.AbilityDoT, burn, false},
		{database.AbilityDebuff, weak, false},
	} {
		on0, near0, far0 := hate(c.kind, c.line, 0, false)
		on1, near1, far1 := hate(c.kind, c.line, 750, false)
		if on1-on0 != 750 || far1 != 0 || far0 != 0 {
			t.Errorf("%s: the target %d without, %d with (want 750 more), 40 off %d/%d", c.kind, on0, on1, far0, far1)
		}
		if c.splash && near1-near0 != 750 {
			t.Errorf("%s: 8 off %d without, %d with, want 750 more", c.kind, near0, near1)
		}
		if !c.splash && (near0 != 0 || near1 != 0) {
			t.Errorf("%s: a foe 8 off got %d/%d hate", c.kind, near0, near1)
		}
	}
	for _, c := range []struct{ kind, line string }{{database.AbilityNuke, gust}, {database.AbilityRoot, hold}} {
		if on, near, _ := hate(c.kind, c.line, 750, true); on != 0 || near != 0 {
			t.Errorf("a %s they take nothing of gave %d and %d hate", c.kind, on, near)
		}
	}
}

// A damage over time's later ticks add their damage's hate alone.
func TestHateAddOfADamageOverTimeIsNotEachTicks(t *testing.T) {
	var second [2]int64
	for i, add := range []int{0, 750} {
		r := newPetRig(t)
		pet, _ := r.summon(t, fireElemental(), 0)
		ps := r.w.pets[r.p.ServerID]
		crab := &NPC{ServerID: 7201, Name: "Test Crab", Level: 40, HP: 50000, MaxHP: 50000, X: pet.X + 3, Y: pet.Y, Z: pet.Z, World: pet.World}
		r.w.NPCs[crab.ServerID] = crab
		r.w.SpatialIndex.Insert(crab.ServerID, crab.X, crab.Z)
		burn := wbSpell(9612, 40, 1, "Test Burn", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":24,"stack":0,"level":40,
			"effects":[{"kind":"hp_tick","amount":-100}]}`)
		a := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityDoT, HateAdd: add}}
		r.w.mu.Lock()
		r.w.petLandLocked(&petCast{ps: ps, tmpl: ps.tmpl, a: a, spell: &burn, target: crab.ServerID}, r.at(20*time.Second))
		first := crab.Threats[pet.ServerID]
		for _, e := range crab.Effects {
			w := r.at(20*time.Second + tickDuration)
			r.w.tickNPCEffectLocked(crab, e, w)
		}
		second[i] = crab.Threats[pet.ServerID] - first
		r.w.mu.Unlock()
		if add != 0 && first < int64(add) {
			t.Errorf("as it lands: %d hate, want at least its hate_add %d", first, add)
		}
	}
	if second[0] <= 0 || second[0] != second[1] {
		t.Errorf("the second tick's hate %d without, %d with hate_add: want the same, above 0", second[0], second[1])
	}
}
