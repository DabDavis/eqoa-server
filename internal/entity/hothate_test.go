package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A magician's pet buff heals the pet each regen tick by its HoT stat (Burnout, Agitate), a cleric's heal over time by
// its own tick: either is the pet's hate, not its caster's (petitions 8547, 8639), on each creature fighting the pet
// and on no other. The creature, which the pet has barely struck, stays on the pet.
func TestAHealTickOnAPetIsThePetsHate(t *testing.T) {
	for _, c := range []struct {
		name string
		tick func(r *tagRig, caster EntityID)
	}{
		{"a HoT stat", func(r *tagRig, caster EntityID) {
			r.pet.Effects = []*ActiveEffect{{SpellID: 716, Caster: caster, Until: r.at(time.Hour), Mods: StatMods{HoT: 230}}}
			r.w.TickCount = uint64(RegenInterval / (100 * time.Millisecond))
			r.w.npcRegenSystem(r.t0)
		}},
		{"a heal over time", func(r *tagRig, caster EntityID) {
			r.pet.Effects = []*ActiveEffect{{SpellID: 9200, Caster: caster, HPTick: 230, Until: r.at(time.Hour), NextTick: r.t0}}
			r.w.petEffectsLocked(r.ps, r.t0)
		}},
	} {
		for _, by := range []string{"its owner", "another"} {
			r := newTagRig(t)
			caster := r.p.ServerID
			if by == "another" {
				caster = r.friend.ServerID
			}
			idle := &NPC{ServerID: 2602, World: r.npc.World, X: r.npc.X, Z: r.npc.Z, HP: 500, MaxHP: 500, Level: 20}
			r.w.mu.Lock()
			r.w.putNPCLocked(idle)
			r.w.addThreatLocked(r.npc, r.pet.ServerID, 10)
			r.w.addThreatLocked(idle, 7777, 10)
			c.tick(r, caster)
			r.w.mu.Unlock()
			if pet, his := r.npc.Threats[r.pet.ServerID], r.npc.Threats[caster]; pet != 240 || his != 0 || r.npc.CurrentEnemy != r.pet.ServerID {
				t.Errorf("%s cast by %s: the pet's hate %d, its caster's %d, enemy %d: want 240, 0 and the pet", c.name, by, pet, his, r.npc.CurrentEnemy)
			}
			if idle.Threats[r.pet.ServerID] != 0 {
				t.Errorf("%s: a creature not fighting the pet hates it", c.name)
			}
		}
	}
}

// A Ghilan Noble's buff on its owner heals the owner each tick: the Ghilan's hate (petition 9046), by a tick or by a
// HoT stat; once the Ghilan is dead, the owner's. The owner's own heal over time is the owner's.
func TestAPetsBuffOnItsOwnerTicksAsThePetsHate(t *testing.T) {
	for _, kind := range []string{"tick", "stat"} {
		for _, c := range []struct {
			name     string
			own, die bool
		}{{"the pet's", false, false}, {"the pet's, the pet dead", false, true}, {"the owner's own", true, false}} {
			r := newTagRig(t)
			e := SpellEffect{Kind: EffectHPTick, Amount: 130, AmountMax: 130}
			if kind == "stat" {
				e = SpellEffect{Kind: EffectStat, Stat: StatHoT, Amount: 130, AmountMax: 130}
			}
			s := &CastSpell{SpellID: 902167, Name: "Ghilan's Blessing", Level: 60, Scope: 1,
				Def: SpellDef{Effects: []SpellEffect{e}, Duration: 30 * time.Minute, Workbook: true}}
			r.w.mu.Lock()
			if c.own {
				r.w.landOnPlayerLocked(&castState{spell: *s, caster: r.p.ServerID, targets: []EntityID{r.p.ServerID}}, r.p, r.sess, r.p, r.t0)
			} else {
				a := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityBuff, Target: database.AbilityOnOwner, WhileOut: true}}
				r.w.petLandLocked(&petCast{ps: r.ps, a: a, spell: s, target: r.p.ServerID}, r.t0)
			}
			if len(r.p.Effects) != 1 {
				t.Fatalf("%s, %s: %d effects on the owner, want the buff", kind, c.name, len(r.p.Effects))
			}
			r.pet.Dead = c.die
			r.npc.Threats = nil
			r.w.addThreatLocked(r.npc, r.p.ServerID, 10)
			if kind == "stat" {
				r.w.statHoTHateLocked(r.p.ServerID, r.p.Effects)
			} else {
				r.p.Effects[0].NextTick = r.t0
				r.w.tickEffectLocked(r.p, r.p.Effects[0], r.t0)
			}
			r.w.mu.Unlock()
			wantPet, wantOwner := int64(130), int64(10)
			if c.own || c.die {
				wantPet, wantOwner = 0, 140
			}
			if pet, owner := r.npc.Threats[r.pet.ServerID], r.npc.Threats[r.p.ServerID]; pet != wantPet || owner != wantOwner {
				t.Errorf("%s, %s: the pet's hate %d, the owner's %d: want %d and %d", kind, c.name, pet, owner, wantPet, wantOwner)
			}
		}
	}
}

// A heal cast at a pet, not a tick of one, stays its caster's hate.
func TestAHealCastAtAPetIsItsCastersHate(t *testing.T) {
	r := newTagRig(t)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.addThreatLocked(r.npc, r.pet.ServerID, 1000)
	cs := &castState{spell: CastSpell{SpellID: 9201, Name: "Mend Pet", Level: 20,
		Def: SpellDef{Effects: []SpellEffect{{Kind: EffectHP, Amount: 100, AmountMax: 100}}}}, caster: r.p.ServerID, targets: []EntityID{r.pet.ServerID}}
	r.w.landOnPetLocked(cs, r.p, r.sess, r.pet, r.t0)
	if pet, owner := r.npc.Threats[r.pet.ServerID], r.npc.Threats[r.p.ServerID]; pet != 1000 || owner != 100 {
		t.Errorf("the pet's hate %d, the caster's %d: want 1000 and 100", pet, owner)
	}
}

// A heal over time on a merc is its caster's hate, as one on a player is.
func TestAHealTickOnAMercIsItsCastersHate(t *testing.T) {
	r := newTagRig(t)
	r.pet.merc = &mercState{npc: r.pet, owner: r.p}
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if got := r.w.hotHaterLocked(&ActiveEffect{Caster: r.friend.ServerID}, r.pet.ServerID); got != r.friend.ServerID {
		t.Errorf("a tick on a merc is %d's hate, want its caster's", got)
	}
}
