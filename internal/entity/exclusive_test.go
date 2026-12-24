package entity

import (
	"slices"
	"testing"
	"time"
)

// jibrish 2026-12-23 (petition 6659): Alarming Visage, Soothing Visage and
// Chaotic Flux must not stack. The records as Slagbreath holds them, with the
// set they are given; "" is the negative control.
func visages(set string) (alarming, flux, soothing CastSpell) {
	x := ""
	if set != "" {
		x = `"exclusive":"` + set + `",`
	}
	head := `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":300,"stack":1,"min_level":9,` + x
	alarming = CastSpell{SpellID: 700126, Name: "Alarming Visage", Level: 15, Scope: 1,
		Def: SpellDefFrom("Alarming Visage", "", "", head+`"level":15,"effects":[{"type":"Offensive Proc","kind":"proc","procs":[{"type":"Modify Hate","kind":"hate","amount":10,"on":"offense","scope":"target","target_type":"Enemy"}]}]}`)}
	flux = CastSpell{SpellID: 522, Name: "Chaotic Flux", Level: 16, Scope: 1,
		Def: SpellDefFrom("Chaotic Flux", "", "", head+`"level":16,"effects":[{"type":"Offensive Proc","kind":"proc","procs":[{"type":"Dmg/Heal","kind":"hp","amount":-80,"resist":"ar","on":"offense","scope":"target","target_type":"Enemy"}]}]}`)}
	bare := ""
	if set != "" {
		bare = `{"v":1,"exclusive":"` + set + `"}` // no effects: the line is read as before
	}
	soothing = CastSpell{SpellID: 700544, Name: "Soothing Visage", Level: 46, Scope: 1,
		Def: SpellDefFrom("Soothing Visage", "Group, Weapon proc, 5min", "", bare)}
	return alarming, flux, soothing
}

func TestARecordsSetIsReadWithAndWithoutEffects(t *testing.T) {
	alarming, flux, soothing := visages("visage")
	for _, s := range []CastSpell{alarming, flux, soothing} {
		if s.Def.Exclusive != "visage" || s.Def.Duration != 5*time.Minute {
			t.Errorf("%s: set %q for %v", s.Name, s.Def.Exclusive, s.Def.Duration)
		}
	}
	if len(alarming.Def.ProcSpells) != 1 || len(flux.Def.Effects) != 1 {
		t.Errorf("procs: Alarming %d cast, Flux %d effects", len(alarming.Def.ProcSpells), len(flux.Def.Effects))
	}
	// the set-only record changes nothing else of the line's reading
	read := ParseSpellNamed("Soothing Visage", "Group, Weapon proc, 5min", "")
	if soothing.Def.Target != read.Target || soothing.Def.Workbook || len(soothing.Def.Effects) != len(read.Effects) {
		t.Errorf("Soothing's line: target %v workbook %v, %d effects", soothing.Def.Target, soothing.Def.Workbook, len(soothing.Def.Effects))
	}
}

// putAll casts s on a player (lineTakesLocked, then lineDrops) and on a pet,
// and gives the ids each then bears.
func putAll(w *World, p *Player, pet *NPC, s *CastSpell) (onPlayer, onPet []int) {
	now := time.Unix(1000, 0)
	mk := func() *ActiveEffect {
		return &ActiveEffect{SpellID: s.SpellID, Name: s.Name, ProcSpells: s.Def.ProcSpells, Until: now.Add(s.Def.Duration)}
	}
	ae := mk()
	if w.lineTakesLocked(&Player{Name: "caster"}, nil, p, s, ae, now) {
		drop := lineDrops(p.Effects, ae)
		p.Effects = slices.DeleteFunc(p.Effects, func(e *ActiveEffect) bool { return e.SpellID == ae.SpellID || slices.Contains(drop, e.SpellID) })
		p.Effects = append(p.Effects, ae)
	}
	putOnPetLocked(pet, s, mk())
	for _, e := range p.Effects {
		onPlayer = append(onPlayer, e.SpellID)
	}
	for _, e := range pet.Effects {
		onPet = append(onPet, e.SpellID)
	}
	return onPlayer, onPet
}

func TestOneOfASetIsOnAtATime(t *testing.T) {
	alarming, flux, soothing := visages("visage")
	w, p, pet := &World{}, &Player{Name: "p", Level: 50}, &NPC{Owner: 1, Level: 50, HP: 100, MaxHP: 100}
	for _, c := range []struct {
		cast *CastSpell
		want int // the one borne after it
	}{
		{&alarming, 700126},
		{&flux, 522},        // a higher level takes the other off
		{&alarming, 522},    // a lower one is refused
		{&flux, 522},        // a recast
		{&soothing, 700544}, // the highest of the three
		{&flux, 700544},
		{&alarming, 700544},
	} {
		onPlayer, onPet := putAll(w, p, pet, c.cast)
		if !slices.Equal(onPlayer, []int{c.want}) || !slices.Equal(onPet, []int{c.want}) {
			t.Fatalf("after %s: player %v, pet %v, want %d alone", c.cast.Name, onPlayer, onPet, c.want)
		}
	}
}

// Without the set they stand beside each other, as they did: the control.
func TestWithoutTheSetTheyStack(t *testing.T) {
	alarming, flux, soothing := visages("")
	w, p, pet := &World{}, &Player{Name: "p", Level: 50}, &NPC{Owner: 1, Level: 50, HP: 100, MaxHP: 100}
	putAll(w, p, pet, &alarming)
	putAll(w, p, pet, &flux)
	onPlayer, onPet := putAll(w, p, pet, &soothing)
	if len(onPlayer) != 3 || len(onPet) != 3 {
		t.Fatalf("player %v, pet %v, want all three", onPlayer, onPet)
	}
}

// A proc buff outside the set keeps to its line: it takes Chaotic Flux's place
// as before (one offensive proc), and stands beside Alarming Visage as before.
func TestAProcOutsideTheSetIsAsBefore(t *testing.T) {
	alarming, flux, _ := visages("visage")
	_, other, _ := visages("")
	other.SpellID, other.Name, other.Level, other.Def.StackLevel = 9000, "Other Flux", 30, 30
	w, p, pet := &World{}, &Player{Name: "p", Level: 50}, &NPC{Owner: 1, Level: 50, HP: 100, MaxHP: 100}
	putAll(w, p, pet, &alarming)
	onPlayer, _ := putAll(w, p, pet, &other)
	if !slices.Equal(onPlayer, []int{700126, 9000}) {
		t.Fatalf("Alarming and another proc: %v", onPlayer)
	}
	p.Effects, pet.Effects = nil, nil
	putAll(w, p, pet, &flux)
	onPlayer, onPet := putAll(w, p, pet, &other)
	if !slices.Equal(onPlayer, []int{9000}) || !slices.Equal(onPet, []int{9000}) {
		t.Fatalf("a higher proc over Flux: player %v, pet %v", onPlayer, onPet)
	}
}
