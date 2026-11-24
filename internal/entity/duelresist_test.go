package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/elemental"
)

func TestDuelElementalProcSources(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental, Mode: elemental.ModeResistanceScaled, Partial: true})()
	defer withDice(0.75)() // 175 resistance holds, taking half the damage
	defer func(old func(int) int) { procIntn = old }(procIntn)
	for _, source := range []string{"weapon tap", "offensive buff", "damage shield", "weapon DoT"} {
		t.Run(source, func(t *testing.T) {
			d := newDuelists(t)
			fight := d.start(t)
			d.b.FireR, d.b.ColdR = 175, 0
			d.a.HP = d.a.MaxHP - 400
			before, casterHP := d.b.HP, d.a.HP
			now, target := d.at(10*time.Second), duelMark{t: d.b}
			procIntn = dice(0, 99)
			switch source {
			case "offensive buff":
				d.a.Effects = []*ActiveEffect{{Proc: 400, ProcMax: 400, Until: now.Add(time.Minute), Rules: EffectRules{ProcChance: 100, Resist: StatFR}}}
				d.w.duelProcsLocked(fight, d.a, target, now)
			case "damage shield":
				d.a.Effects = []*ActiveEffect{{Shield: &Shield{Min: 400, Max: 400}, Until: now.Add(time.Minute), Rules: EffectRules{Resist: StatFR}}}
				d.w.duelAnswerLocked(fight, d.a, target, now)
			default:
				kind := ProcTap
				if source == "weapon DoT" {
					kind = ProcDoT
				}
				d.a.RoundHits = 1
				d.a.Gear.MainProc = &WeaponProc{Kind: kind, Damage: 400, Resist: StatFR, Chance: 100}
				d.w.duelProcsLocked(fight, d.a, target, now)
			}
			if got := before - d.b.HP; got != 100 {
				t.Errorf("target lost %d HP, want 100", got)
			}
			if source == "weapon tap" && d.a.HP-casterHP != 100 {
				t.Errorf("tap returned %d HP, want 100", d.a.HP-casterHP)
			}
		})
	}
}

func TestDuelPetSpellComponents(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	for _, kind := range []string{database.AbilityLifetap, database.AbilityDoT} {
		t.Run(kind, func(t *testing.T) {
			d := newDuelists(t)
			d.start(t)
			d.a.FireR, d.a.ColdR = 175, 0
			pet := &NPC{ServerID: 4010, Owner: d.b.ServerID, HP: 100, MaxHP: 1000}
			d.w.NPCs[pet.ServerID] = pet
			ps := &petState{owner: d.b, npc: pet}
			ability := &templateAbility{}
			ability.Kind = kind
			spell := &CastSpell{SpellID: 710, resist: StatFR}
			effect := EffectHP
			if kind == database.AbilityDoT {
				effect = EffectHPTick
			}
			spell.Def = SpellDef{Workbook: true, Duration: time.Minute, Effects: []SpellEffect{
				{Kind: effect, Amount: -400, AmountMax: -400, Resist: StatFR, Drain: DrainCaster},
				{Kind: effect, Amount: -200, AmountMax: -200, Resist: StatCR},
			}}
			before := d.a.HP
			now := d.at(10 * time.Second)
			d.w.duelPetLandLocked(&petCast{ps: ps, a: ability, spell: spell, target: d.a.ServerID}, now)
			if got := before - d.a.HP; got != 200 {
				t.Errorf("target lost %d HP, want 100 fire + 100 cold", got)
			}
			if kind == database.AbilityLifetap && pet.HP != 200 {
				t.Errorf("pet gained %d HP, want 100 from fire alone", pet.HP-100)
			}
			if kind == database.AbilityDoT {
				before, d.a.FireR, d.a.ColdR = d.a.HP, 0, 175
				d.w.tickEffectLocked(d.a, d.a.Effects[len(d.a.Effects)-1], now.Add(effectTick))
				if got := before - d.a.HP; got != 250 {
					t.Errorf("next tick took %d HP, want 200 fire + 50 cold", got)
				}
			}
		})
	}
}

func TestDuelTargetResistProfiles(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	for _, profile := range []string{"sheet", "debuffed sheet", "immune sheet", "over cap", "merc", "charm", "immune charm", "unresistable", "legacy"} {
		t.Run(profile, func(t *testing.T) {
			d := newDuelists(t)
			d.start(t)
			pet := &NPC{ServerID: 4011, Owner: d.a.ServerID, HP: 100, MaxHP: 100}
			d.w.NPCs[pet.ServerID] = pet
			pet.sheet = &petSheet{}
			pet.sheet.FR = 50
			spell := CastSpell{duel: true, Def: SpellDef{Effects: []SpellEffect{{Kind: EffectHP, Amount: -5, AmountMax: -5, Resist: StatFR}}}}
			want := 1 // 5 x 0.5 x 0.5, rounded once
			switch profile {
			case "debuffed sheet":
				pet.sheet.FR = 100
				pet.Effects = []*ActiveEffect{{Until: d.at(time.Hour), Mods: StatMods{FR: -105}}}
				spell.Def.Effects[0].Amount, spell.Def.Effects[0].AmountMax = -100, -100
				want = 13 // 75% effective fire resist; round after the duel share
			case "immune sheet":
				pet.sheet.FR, want = 100, 0
			case "over cap":
				pet.sheet.FR, want = 315, 0
			case "merc":
				pet.sheet = nil
				pet.merc = &mercState{body: &Player{FireR: 175}}
			case "charm", "immune charm":
				pet.Charm = &charmHold{resists: &ClassTemplate{}}
				pet.Charm.resists.ResistKind, pet.Charm.resists.ResistPct = "FR", 50
				if profile == "immune charm" {
					pet.Charm.resists.ResistPct, want = 100, 0
				}
			case "unresistable":
				pet.sheet.FR = 100
				spell.unresistable, want = true, 3
			case "legacy":
				defer withResistModel(ResistModel{Version: ResistModelLegacy})()
				pet.sheet.FR, want = 100, 0
			}
			d.w.duelLandPetLocked(&castState{spell: spell}, d.b, pet, d.at(10*time.Second))
			if got := 100 - pet.HP; got != want {
				t.Errorf("target lost %d HP, want %d", got, want)
			}
		})
	}
}

func TestPetSpellResistBasisInDuel(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental, Mode: elemental.ModeResistanceScaled, Partial: true})()
	defer withDice(0.5)()
	for _, tc := range []struct {
		name, school string
		flagged      bool
		want         int
	}{
		{"missing school on plague", "", false, 60},
		{"disease overrides caster stat scaling", "dr", false, 60},
		{"cold on a disease-resistant player", "cr", false, 600},
		{"explicit physical hit", "blunt", false, 600},
		{"explicitly unresistable component", "none", false, 600},
		{"explicitly unresistable spell", "dr", true, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDuelists(t)
			d.start(t)
			d.a.HP, d.a.MaxHP, d.a.DiseaseR = 5000, 5000, 315
			pet := &NPC{ServerID: 4010, Owner: d.b.ServerID, HP: 100, MaxHP: 100}
			e := effectOf(EffectHP, effectJSON{Amount: -1200, Resist: tc.school})
			e.Scale = StatStr
			spell := &CastSpell{Name: "Swarming Plague", unresistable: tc.flagged, Def: SpellDef{Workbook: true, Effects: []SpellEffect{e}}}
			a := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityNuke}}
			d.w.duelPetLandLocked(&petCast{ps: &petState{owner: d.b, npc: pet}, a: a, spell: spell, target: d.a.ServerID}, d.at(time.Minute))
			if lost := 5000 - d.a.HP; lost != tc.want {
				t.Fatalf("lost %d HP, want %d", lost, tc.want)
			}
		})
	}
}

func TestPetCreatureResistsInWorldAndDuel(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental, Mode: elemental.ModeResistanceScaled, Partial: true})()
	previous := resistRand
	defer func() { resistRand = previous }()
	resistRand = func() float64 { t.Fatal("pet defense rolled player resistance"); return 0 }
	d := newDuelists(t)
	fight := d.start(t)
	now := d.at(time.Minute)
	for _, tc := range []struct{ base, world, duel int }{
		{-30, 1200, 600}, {0, 1200, 600}, {50, 600, 300}, {74, 312, 156},
		{99, 12, 6}, {100, 0, 0}, {315, 0, 0},
	} {
		pet := &NPC{Owner: d.a.ServerID, sheet: &petSheet{PetStats: database.PetStats{DR: tc.base}}}
		world, _ := pet.petElementalHit(StatDR, 1200, now, 1)
		change := creatureResists(StatDR, pet, -1200, now)
		duel := (duelMark{pet: pet}).hit(fight, 1200, StatDR, now)
		if world != tc.world || change != -tc.world || duel != tc.duel {
			t.Errorf("DR %d: world hit %d, signed change %d, duel hit %d", tc.base, world, change, duel)
		}
	}
	pet := &NPC{Owner: d.a.ServerID, sheet: &petSheet{PetStats: database.PetStats{DR: 74}},
		Effects: []*ActiveEffect{{Until: now.Add(time.Minute), Mods: StatMods{DR: 26}}}}
	if got, _ := pet.petElementalHit(StatDR, 1200, now, 1); got != 0 {
		t.Fatalf("74 DR plus active 26-point buff: took %d", got)
	}
	if got, _ := pet.petElementalHit(StatDR, 1200, now.Add(time.Minute), 1); got != 312 {
		t.Fatalf("expired DR buff: took %d, want 312", got)
	}
}

func TestDuelPlayerTickElements(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	d := newDuelists(t)
	d.start(t)
	d.a.FireR, d.a.ColdR = 175, 0
	spell := CastSpell{duel: true, SpellID: 711, Def: SpellDef{Harmful: true, Duration: time.Minute, Effects: []SpellEffect{
		{Kind: EffectHPTick, Amount: -400, AmountMax: -400, Resist: StatFR, EndsOnCast: true},
		{Kind: EffectHPTick, Amount: -200, AmountMax: -200, Resist: StatCR},
	}}}
	now, before := d.at(10*time.Second), d.a.HP
	d.w.duelLandLocked(&castState{spell: spell, caster: d.b.ServerID}, d.b, d.sb, d.a, now)
	if got := before - d.a.HP; got != 200 {
		t.Errorf("first tick took %d HP, want 100 fire + 100 cold", got)
	}
	ae := d.a.Effects[len(d.a.Effects)-1]
	ae.endParts(partOnCast)
	before = d.a.HP
	d.w.tickEffectLocked(d.a, ae, now.Add(effectTick))
	if got := before - d.a.HP; got != 100 {
		t.Errorf("after fire ended, tick took %d HP, want 100 cold", got)
	}
}

func TestDuelTickResistRolls(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental, Mode: elemental.ModeResistanceScaled, Partial: true})()
	defer func(old func() float64) { resistRand = old }(resistRand)
	rolls := []float64{0.5, 0.05, 0.5, 0.5, 0.05, 0.95}
	resistRand = func() float64 {
		if len(rolls) == 0 {
			t.Fatal("unexpected resist roll")
		}
		r := rolls[0]
		rolls = rolls[1:]
		return r
	}
	d := newDuelists(t)
	d.start(t)
	d.a.HP, d.a.MaxHP, d.a.FireR = 5000, 5000, 315
	spell := CastSpell{duel: true, SpellID: 712, Def: SpellDef{Duration: time.Minute, Effects: []SpellEffect{
		{Kind: EffectHPTick, Amount: -1000, AmountMax: -1000, Resist: StatFR},
	}}}
	now, before := d.at(10*time.Second), d.a.HP
	d.w.duelLandLocked(&castState{spell: spell, caster: d.b.ServerID}, d.b, d.sb, d.a, now)
	if got := before - d.a.HP; got != 50 {
		t.Fatalf("held resist took %d HP, want 50", got)
	}
	ae := d.a.Effects[len(d.a.Effects)-1]
	for _, tc := range []struct{ resist, want int }{{315, 275}, {315, 500}, {-35, 550}, {0, 500}} {
		d.a.FireR, before = tc.resist, d.a.HP
		d.w.tickEffectLocked(d.a, ae, ae.NextTick)
		if got := before - d.a.HP; got != tc.want {
			t.Errorf("tick at fire resist %d took %d HP, want %d", tc.resist, got, tc.want)
		}
	}
	if len(rolls) != 0 {
		t.Errorf("%d unused resist rolls", len(rolls))
	}
}

func TestDuelPowerTapResist(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	for _, tc := range []struct {
		name        string
		element     Stat
		bypass      bool
		power, want int
	}{
		{"elemental", StatAR, false, 400, 100},
		{"untyped", StatNone, false, 400, 200},
		{"unresistable", StatAR, true, 400, 200},
		{"limited by target power", StatAR, false, 17, 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDuelists(t)
			d.start(t)
			d.a.ArcaneR, d.a.Power, d.b.Power = 175, tc.power, 10
			spell := CastSpell{duel: true, unresistable: tc.bypass, Def: SpellDef{Effects: []SpellEffect{
				{Kind: EffectPower, Amount: -400, AmountMax: -400, Resist: tc.element, Drain: DrainCaster},
			}}}
			d.w.duelLandLocked(&castState{spell: spell, caster: d.b.ServerID}, d.b, d.sb, d.a, d.at(10*time.Second))
			if taken, returned := tc.power-d.a.Power, d.b.Power-10; taken != tc.want || returned != tc.want {
				t.Errorf("took %d power, returned %d, want %d for both", taken, returned, tc.want)
			}
		})
	}
}
