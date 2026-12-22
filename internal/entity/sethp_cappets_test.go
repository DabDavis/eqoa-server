package entity

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// dreadPets is the dreadnaught's curse holding players' pets too (cap_pets:
// jib, 2026-12-22, work board 3578, "dread should affect pets and charm pets").
func dreadPets() database.TemplateAbility {
	m := dreadCurse
	m.CapPets = true
	return m
}

// pet puts owner's pet by the dreadnaught, charmed or summoned.
func (r *setHPRig) pet(id EntityID, name string, owner *Player, hp, maxHP int, charmed bool) *NPC {
	n := r.f().npc(id, name, 50, creationBody, 1012, 1002)
	n.HP, n.MaxHP, n.Owner = hp, maxHP, owner.ServerID
	if charmed {
		n.Charm = &charmHold{}
	}
	if r.w.pets == nil {
		r.w.pets = map[EntityID]*petState{}
	}
	r.w.pets[owner.ServerID] = &petState{owner: owner, npc: n}
	return n
}

func capOn(n *NPC) []*ActiveEffect {
	var es []*ActiveEffect
	for _, e := range n.Effects {
		if e.SpellID == setHPCapSpellID {
			es = append(es, e)
		}
	}
	return es
}

// A summoned pet and a charmed one are held at 750 as a player is: the fall,
// the maximum, then heals and regeneration within it, the regeneration's share
// still of their own maximum; at the end of its 24 s the maximum is theirs
// again and the hit points stay. A creature, and a creature's own pet, fall as
// before and are not held.
func TestASetHPCapHoldsPlayersPets(t *testing.T) {
	resistRand = func() float64 { return 0.5 }
	defer func() { resistRand = rand.Float64 }()
	r := newSetHPRig(t, dreadPets())
	summoned := r.pet(3201, "a skeleton", r.p, 3000, 4000, false)
	other, sess := r.player(1003, "Charmer", 5000, 1005, 995)
	charmed := r.pet(3202, "a crab", other, 2000, 2000, true)
	wild := r.f().npc(3203, "dread wolf", 50, creationBody, 1015, 1005)
	wild.HP, wild.MaxHP = 20000, 20000
	cub := r.f().npc(3204, "dread cub", 50, creationBody, 1008, 1008)
	cub.HP, cub.MaxHP, cub.Owner = 5000, 5000, wild.ServerID
	r.at(0)
	r.at(2 * time.Second)

	for _, n := range []*NPC{summoned, charmed} {
		cs := capOn(n)
		if n.HP != 600 || n.MaxHP != 750 || len(cs) != 1 || !cs[0].Until.Equal(r.now.Add(26*time.Second)) || cs[0].Name != "Dread Curse" {
			t.Fatalf("%s: HP %d/%d, ceilings %d", n.Name, n.HP, n.MaxHP, len(cs))
		}
	}
	if wild.HP != 600 || wild.MaxHP != 20000 || len(capOn(wild)) != 0 {
		t.Fatalf("the creature: %d/%d", wild.HP, wild.MaxHP)
	}
	if cub.HP != 600 || cub.MaxHP != 5000 || len(capOn(cub)) != 0 {
		t.Fatalf("a creature's own pet: %d/%d", cub.HP, cub.MaxHP)
	}
	if ls := strings.Join(lines(sess), "|"); !strings.Contains(ls, "Dread Curse holds a crab's maximum hit points at 750 for 24 seconds") {
		t.Fatalf("the owner's lines %q", ls)
	}

	// regeneration: a fiftieth of its own 4000 (80), never past the ceiling
	summoned.petRegen()
	if summoned.HP != 680 {
		t.Fatalf("regenerated to %d, want 680", summoned.HP)
	}
	for range 5 {
		summoned.petRegen()
	}
	if summoned.HP != 750 {
		t.Fatalf("regenerated to %d, want 750 at most", summoned.HP)
	}
	// a heal over time within it too (the pet's own tick)
	charmed.Effects = append(charmed.Effects, &ActiveEffect{SpellID: 4242, Name: "Mend", HPTick: 5000, NextTick: r.now.Add(3 * time.Second),
		Until: r.now.Add(40 * time.Second)})
	r.w.mu.Lock()
	r.w.petEffectsLocked(r.w.pets[other.ServerID], r.now.Add(3*time.Second))
	r.w.mu.Unlock()
	if charmed.HP != 750 || charmed.MaxHP != 750 {
		t.Fatalf("healed to %d/%d", charmed.HP, charmed.MaxHP)
	}

	// the control: still held just before its end, then the maximum is theirs
	r.effects(26*time.Second - time.Millisecond)
	if summoned.MaxHP != 750 {
		t.Fatalf("gone early: %d", summoned.MaxHP)
	}
	summoned.HP = 700
	r.effects(26 * time.Second)
	r.w.mu.Lock()
	r.w.petEffectsLocked(r.w.pets[other.ServerID], r.now.Add(26*time.Second))
	r.w.mu.Unlock()
	if summoned.MaxHP != 4000 || summoned.HP != 700 || len(capOn(summoned)) != 0 {
		t.Fatalf("at its end: %d/%d", summoned.HP, summoned.MaxHP)
	}
	if charmed.MaxHP != 2000 || len(capOn(charmed)) != 0 {
		t.Fatalf("the charmed at its end: %d/%d", charmed.HP, charmed.MaxHP)
	}
}

// Without cap_pets a pet falls and is not held, as before; a pet already below
// the figure takes the ceiling of a curse with no tick; landing again replaces
// it.
func TestASetHPCapsPetsSwitch(t *testing.T) {
	r := newSetHPRig(t, dreadCurse)
	pet := r.pet(3201, "a skeleton", r.p, 3000, 4000, false)
	r.at(0)
	r.at(2 * time.Second)
	if pet.MaxHP != 4000 || len(capOn(pet)) != 0 || pet.HP != 600 {
		t.Fatalf("no cap_pets: %d/%d", pet.HP, pet.MaxHP)
	}

	m := dreadPets()
	m.Tick, m.TickAtCap, m.Resist = 0, 0, ""
	r = newSetHPRig(t, m)
	low := r.pet(3201, "a skeleton", r.p, 300, 4000, false)
	r.at(0)
	r.at(2 * time.Second)
	if low.HP != 300 || low.MaxHP != 750 || len(capOn(low)) != 1 {
		t.Fatalf("one below: %d/%d, %d ceilings", low.HP, low.MaxHP, len(capOn(low)))
	}
	r.w.mu.Lock()
	r.w.setHPMomentLocked(r.boss, &r.boss.tmpl.moments[0], r.now.Add(12*time.Second))
	r.w.mu.Unlock()
	if cs := capOn(low); len(cs) != 1 || !cs[0].Until.Equal(r.now.Add(36*time.Second)) || low.MaxHP != 750 {
		t.Fatalf("again: %d ceilings, max %d", len(cs), low.MaxHP)
	}
}

// A mercenary and a mercenary's pet are no player's pets to the curse.
func TestASetHPCapSparesMercenaries(t *testing.T) {
	r := newSetHPRig(t, dreadPets())
	if r.w.playersPetLocked(&NPC{Owner: r.p.ServerID, merc: &mercState{}}) {
		t.Error("a mercenary")
	}
	if r.w.playersPetLocked(&NPC{Owner: r.p.ServerID, mercPet: &mercState{}}) {
		t.Error("a mercenary's pet")
	}
	if !r.w.playersPetLocked(&NPC{Owner: r.p.ServerID}) {
		t.Error("the control: a summoned pet")
	}
}

// A template landing on a held creature keeps its own maximum as its base:
// the ceiling stays while it lasts and the template's maximum is there after.
func TestASetHPCapKeptThroughATemplate(t *testing.T) {
	r := newSetHPRig(t, dreadPets())
	n := r.f().npc(3205, "desert crab", 30, creationBody, 1012, 1002)
	n.HP, n.MaxHP = 3000, 4000
	n.Effects = []*ActiveEffect{{SpellID: setHPCapSpellID, Until: r.now.Add(time.Hour), Rules: EffectRules{HPCap: 750, HPCapped: true}}}
	n.syncEffectMaxHP()
	r.w.templates.byName = map[string]*ClassTemplate{"crab": {ClassTemplate: database.ClassTemplate{Name: "crab", Class: -1, HPPct: 200,
		TakenPct: 100, MeleePct: 100}}}
	r.w.templates.use = map[string]string{database.NPCClassKey("desert crab"): "crab"}
	r.w.mu.Lock()
	r.w.applyTemplateLocked(n)
	r.w.mu.Unlock()
	if n.MaxHP != 750 || n.tbase.maxHP != 4000 {
		t.Fatalf("held through the template: %d/%d, base %d", n.HP, n.MaxHP, n.tbase.maxHP)
	}
	n.Effects = nil
	n.syncEffectMaxHP()
	if n.MaxHP != 8000 {
		t.Fatalf("after it: %d, want the template's 8000", n.MaxHP)
	}
}

// cap_pets is a cap_max_hp's.
func TestASetHPCapPetsField(t *testing.T) {
	m := dreadPets()
	if err := database.CheckTemplateAbilities([]database.TemplateAbility{m}); err != nil {
		t.Fatal(err)
	}
	m.CapMaxHP, m.CapFor = false, 0
	if err := database.CheckTemplateAbilities([]database.TemplateAbility{m}); err == nil || !strings.Contains(err.Error(), "cap_pets") {
		t.Fatalf("without cap_max_hp: %v", err)
	}
}
