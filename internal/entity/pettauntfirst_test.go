package entity

import (
	"testing"
	"time"
)

// A magician's earth pet taunts before it casts (petition 7327 on the third
// server). Sent at the crab from 25 off with its nuke and its taunt due, its
// nuke listed first, it runs in without casting, taunts, and only then casts.
// Without the rule it stopped to cast from where it stood (the control). A foe
// that stays out of its reach it casts at after petTauntRunIn.
func TestAnEarthPetRunsInAndTauntsBeforeItCasts(t *testing.T) {
	type result struct {
		taunt, nuke int     // ms of each, 0 never
		at          float32 // how far off the nuke was begun
	}
	run := func(first, flee bool) result {
		r, db := magePetRig(t, false)
		if _, err := db.Exec(`INSERT INTO petstats (spellid, sheet_pet_id, name, model, level, type, element, ac, str, sta,
			agi, dex, wis, intelligence, cha, hp, power, hot, pot, ar, cr, lr, fr, pr, dr, str_max, sta_max, agi_max, dex_max,
			wis_max, int_max, cha_max, hp_factor, off_mod, def_mod, wpn1_dmg, wpn1_type, wpn2_dmg, wpn2_type, abilities, size,
			source) VALUES (693, '0027', 'Earth Elemental', 515091180, 34, 'tank', 'earth', 1000, 300, 300, 300, 200, 200,
			200, 200, 3000, 3000, 50, 50, 30, 30, 30, 30, 30, 30, 600, 600, 600, 600, 600, 600, 600, 30, 0, 1, 100, 'blunt', 0,
			'', ?, 0, 'test')`, `[{"every":12.0,"first":1.0,"kind":"nuke","spell_id":905450},`+
			`{"every":12.0,"first":1.0,"kind":"taunt","hits":[[1,0,0]]}]`); err != nil {
			t.Fatal(err)
		}
		if _, err := r.w.LoadClassTemplates(db); err != nil {
			t.Fatal(err)
		}
		pet, _ := r.summon(t, earthElemental, 0)
		ps := r.w.pets[r.p.ServerID]
		if !ps.tauntsFirst {
			t.Fatal("the magician's earth elemental is not one that taunts first")
		}
		ps.tauntsFirst = first
		for i := range ps.petAbilities() {
			a := &ps.petAbilities()[i]
			a.first = 0
			if s := a.spellFor(petSpellClass(a, pet), pet.Level); s != nil {
				s.Range = 30
			}
		}
		r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
		ox, oz := pet.X, pet.Z
		pet.X, pet.Y, pet.Z = r.enemy.X-25, r.enemy.Y, r.enemy.Z
		r.w.SpatialIndex.Update(pet.ServerID, ox, oz, pet.X, pet.Z)
		r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(9600*time.Millisecond))
		var out result
		for ms := 9700; ms <= 30000; ms += 100 {
			r.w.mu.Lock()
			if flee {
				ex, ez := r.enemy.X, r.enemy.Z
				r.enemy.X = pet.X + 25
				r.w.SpatialIndex.Update(r.enemy.ServerID, ex, ez, r.enemy.X, r.enemy.Z)
			}
			r.w.petSystem(r.at(time.Duration(ms) * time.Millisecond))
			if out.taunt == 0 && r.enemy.Threats[pet.ServerID] > 0 {
				out.taunt = ms
			}
			if out.nuke == 0 {
				for _, c := range r.w.petCasts {
					if c.spell.SpellID == 905450 {
						out.nuke, out.at = ms, distXZ(pet.X, pet.Z, r.enemy.X, r.enemy.Z)
					}
				}
			}
			r.w.mu.Unlock()
			if out.taunt != 0 && out.nuke != 0 {
				break
			}
		}
		return out
	}

	got := run(true, false)
	if got.taunt == 0 || got.nuke == 0 || got.nuke < got.taunt || got.at > petReach {
		t.Errorf("an earth pet: taunt at %d ms, nuke at %d ms %.1f off; want the taunt first and the nuke in reach (%g)",
			got.taunt, got.nuke, got.at, petReach)
	}
	old := run(false, false)
	if old.nuke == 0 || old.at <= petReach || (old.taunt != 0 && old.taunt < old.nuke) {
		t.Errorf("without the rule: taunt at %d ms, nuke at %d ms %.1f off; want the nuke from range first", old.taunt,
			old.nuke, old.at)
	}
	if fled := run(true, true); fled.nuke == 0 || fled.at <= petReach || fled.nuke < 9600+int(petTauntRunIn/time.Millisecond) {
		t.Errorf("a foe out of reach: nuke at %d ms %.1f off; want it cast from range after %s", fled.nuke, fled.at,
			petTauntRunIn)
	}
}
