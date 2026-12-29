package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// petAggroFix is a player with a pet: the player at (1000, 1000), the pet 60
// east, past every creature's reach of its owner.
func petAggroFix(t *testing.T, level int) (*aggroFix, *NPC) {
	t.Helper()
	f := newAggroFix(t, level)
	pet := f.npc(4001, "Fire Elemental", level, bearBody, 1060, 1000)
	pet.Owner = f.p.ServerID
	f.w.pets = map[EntityID]*petState{f.p.ServerID: {owner: f.p, npc: pet, stance: petPassive}}
	return f, pet
}

// calm puts a creature's fight out, for another look.
func calm(ns ...*NPC) {
	for _, n := range ns {
		n.Threats, n.CurrentEnemy = nil, 0
	}
}

// A creature that attacks the owner on sight attacks the pet that comes near
// it, within the same radius and with the same threat, and goes for the pet.
func TestAPetDrawsCreaturesAsItsOwnerDoes(t *testing.T) {
	f, pet := petAggroFix(t, 30)
	near := f.npc(2001, "Brown Bear", 25, bearBody, 1060+DefaultAggroRadius-1, 1000)
	far := f.npc(2002, "Brown Bear", 25, bearBody, 1060+DefaultAggroRadius+1, 1000)
	green := f.npc(2003, "Brown Bear", 12, bearBody, 1065, 1000)
	town := f.npc(2004, "Citizen", 25, humanBody, 1062, 1000)
	f.look()
	if near.CurrentEnemy != pet.ServerID {
		t.Fatalf("the bear near the pet fights %d, want the pet", near.CurrentEnemy)
	}
	if near.Threats[pet.ServerID] != 1 || near.Threats[f.p.ServerID] != 0 {
		t.Errorf("threats %v, want 1 on the pet and none on its owner", near.Threats)
	}
	for _, n := range []*NPC{far, green, town} {
		if n.CurrentEnemy != 0 {
			t.Errorf("%s (level %d) at %.0f set on %d, want no one", n.Name, n.Level, n.X, n.CurrentEnemy)
		}
	}
}

// The owner's standing is the pet's: kill on sight to the one, to the other
// too, and a neutral one leaves both alone.
func TestAPetIsHatedAsItsOwnerIs(t *testing.T) {
	for _, c := range []struct {
		standing int
		drawn    bool
	}{{0, false}, {FactionKOSAt + 1, false}, {FactionKOSAt, true}, {-1000, true}} {
		f, pet := petAggroFix(t, 30)
		f.w.SetFactionDefaults([]database.FactionDefault{{Name: "Test Wardens", Standing: 0}})
		f.w.SetNPCFactions([]database.NPCFactionRow{{Name: "test warden", World: -1, Faction: "Test Wardens"}})
		f.p.Factions = map[string]int{"Test Wardens": c.standing}
		guard := f.npc(2001, "test warden", 30, humanBody, 1065, 1000)
		f.look()
		if got := guard.CurrentEnemy == pet.ServerID; got != c.drawn {
			t.Errorf("standing %d: set on the pet %v, want %v", c.standing, got, c.drawn)
		}
	}
}

// Invisibility is each one's own: it hides a pet from all but those that see
// it, and the owner's does not hide the pet.
func TestInvisibilityHidesAPet(t *testing.T) {
	f, pet := petAggroFix(t, 30)
	bear := f.npc(2001, "Brown Bear", 25, bearBody, 1065, 1000)
	larva := f.npc(2002, "moth larva", 25, bearBody, 1055, 1000)
	f.w.SetAggroRules(map[string]AggroRule{"moth larva": {NoWord: true, SeeInvis: true}})
	pet.Effects = []*ActiveEffect{{SpellID: 99, Name: "Invisibility", Invis: true}}
	f.look()
	if bear.CurrentEnemy != 0 {
		t.Error("a creature noticed an invisible pet")
	}
	if larva.CurrentEnemy != pet.ServerID {
		t.Error("a creature that sees invisible missed the invisible pet")
	}
	if !pet.invisible() {
		t.Error("being seen ended the pet's invisibility")
	}
	calm(bear, larva)
	pet.Effects = nil
	invisible(f.p)
	f.look()
	if bear.CurrentEnemy != pet.ServerID {
		t.Error("the owner's invisibility hid the pet in plain sight")
	}
}

// With both in reach the owner is the one attacked, as before.
func TestTheOwnerIsNoticedBeforeItsPet(t *testing.T) {
	f, pet := petAggroFix(t, 30)
	pet.X = 1003
	f.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	bear := f.npc(2001, "Brown Bear", 25, bearBody, 1008, 1000)
	f.look()
	if !f.attacks(bear) || bear.Threats[pet.ServerID] != 0 {
		t.Errorf("the bear fights %d with threats %v, want the owner alone", bear.CurrentEnemy, bear.Threats)
	}
}

// What spares the owner spares the pet; a merc's pet, a dead one and one in
// another world draw no one; a self-heal of the owner's draws none to the pet.
func TestWhoseAndWhichPetsAreLeftAlone(t *testing.T) {
	for name, set := range map[string]func(*aggroFix, *NPC){
		"aggro off":     func(f *aggroFix, _ *NPC) { f.w.SetAggroIgnored(f.sess, true) },
		"safe mode":     func(f *aggroFix, _ *NPC) { f.w.aggro.safe = map[uint32]bool{f.p.CharServerID: true} },
		"hidden GM":     func(f *aggroFix, _ *NPC) { f.p.GMHidden = true },
		"dead owner":    func(f *aggroFix, _ *NPC) { f.p.HP = 0 },
		"dead pet":      func(_ *aggroFix, pet *NPC) { pet.Dead = true },
		"another world": func(_ *aggroFix, pet *NPC) { pet.World = 3 },
		"a merc's pet":  func(f *aggroFix, _ *NPC) { f.w.pets = nil },
		"held":          func(f *aggroFix, _ *NPC) { f.w.NPCs[2001].questHeld = f.now.Add(time.Minute) },
	} {
		f, pet := petAggroFix(t, 30)
		bear := f.npc(2001, "Brown Bear", 25, bearBody, 1065, 1000)
		set(f, pet)
		f.look()
		if bear.CurrentEnemy != 0 {
			t.Errorf("%s: the bear set on %d", name, bear.CurrentEnemy)
		}
	}
	f, _ := petAggroFix(t, 30)
	bear := f.npc(2001, "Brown Bear", 25, bearBody, 1065, 1000)
	f.p.HP = 500
	f.selfHeal(100)
	if bear.CurrentEnemy != 0 {
		t.Error("the owner's self-heal, far off, drew a creature by its pet")
	}
}

// The animal a stacking charm keeps beside the pet draws them too.
func TestTheAnimalBesideAPetDrawsToo(t *testing.T) {
	f, pet := petAggroFix(t, 30)
	f.w.pets, f.w.sidePets = nil, map[EntityID]*petState{f.p.ServerID: {owner: f.p, npc: pet, side: true}}
	bear := f.npc(2001, "Brown Bear", 25, bearBody, 1065, 1000)
	f.look()
	if bear.CurrentEnemy != pet.ServerID {
		t.Errorf("the bear fights %d, want the charmed animal", bear.CurrentEnemy)
	}
}

// A pet that never fights draws no one; any that can fight does, on passive too.
func TestOnlyAPetThatFightsDraws(t *testing.T) {
	for _, c := range []struct {
		row   database.PetStats
		drawn bool
	}{
		{database.PetStats{Name: "Crazy Contraption", Type: database.PetTypeNonCombat}, false},
		{database.PetStats{Name: "Swamp Friend", Type: database.PetTypeNonCombat}, false},
		{database.PetStats{Name: "Undead Servant", Type: database.PetTypeMelee, NeverAttacks: true}, false},
		{database.PetStats{Name: "Arch Familiar", Type: database.PetTypeMelee}, false},
		{database.PetStats{Name: "Arch Guardian", Type: database.PetTypeMelee}, true},
		{database.PetStats{Name: "Fire Elemental", Type: database.PetTypeMelee}, true},
		{database.PetStats{Name: "Water Elemental", Type: database.PetTypePriest}, true},
	} {
		f, pet := petAggroFix(t, 30) // its stance passive
		pet.sheet = &petSheet{PetStats: c.row}
		bear := f.npc(2001, "Brown Bear", 25, bearBody, 1065, 1000)
		f.look()
		if got := bear.CurrentEnemy == pet.ServerID; got != c.drawn {
			t.Errorf("%s: drew the bear %v, want %v", c.row.Name, got, c.drawn)
		}
	}
}
