package entity

import (
	"testing"
	"time"
)

func TestBuffRefreshKeepsResourcesUntilFinalCaps(t *testing.T) {
	const baseHP, basePower = 3000, 1500
	spell := t277Stat(700828, 60, 1, "Tunare's Blessing", "target", 1, "ac:750,maxhp:150,maxpower:300")
	for _, tc := range []struct {
		name      string
		hp, power int
	}{
		{"full", 3150, 1800}, {"above base", 3110, 1550}, {"below base", 700, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCaster(t)
			c.p.MaxHP, c.p.MaxPower = baseHP, basePower
			// A different caster pays the cost. The recipient should neither lose
			// nor gain any resources when its active rank is refreshed.
			other := &Player{ServerID: 42, Level: 60, HP: 200}
			land := func(sp CastSpell, at time.Duration) {
				c.w.landOnPlayerLocked(&castState{spell: sp}, other, nil, c.p, c.at(at))
			}
			land(spell, 0)
			c.p.HP, c.p.Power = tc.hp, tc.power
			land(spell, 10*time.Second)
			if c.p.HP != tc.hp || c.p.Power != tc.power || c.p.MaxHPNow() != 3150 || c.p.MaxPowerNow() != 1800 || len(c.p.Effects) != 1 {
				t.Fatalf("refresh: HP %d/%d, power %d/%d, %d effects", c.p.HP, c.p.MaxHPNow(), c.p.Power, c.p.MaxPowerNow(), len(c.p.Effects))
			}
			// A refresh with lower real bonuses must still honor the new caps.
			land(t277Stat(700828, 60, 1, "Tunare's Blessing", "target", 1, "ac:600,maxhp:80,maxpower:90"), 20*time.Second)
			if c.p.HP != min(tc.hp, 3080) || c.p.Power != min(tc.power, 1590) {
				t.Fatalf("lower cap: HP %d, power %d", c.p.HP, c.p.Power)
			}
			c.tick(c.p.Effects[0].Until.Sub(c.at(0)) + time.Millisecond)
			if c.p.HP != min(tc.hp, baseHP) || c.p.Power != min(tc.power, basePower) {
				t.Fatalf("expiry: HP %d, power %d", c.p.HP, c.p.Power)
			}
		})
	}
}

func TestBuffUpgradeAndRefreshDoNotHealOrDrain(t *testing.T) {
	c := newCaster(t)
	c.p.MaxHP, c.p.HP = 3000, 3000
	resolution := t277Stat(700639, 49, 1, "Resolution", "target", 700189, "ac:500,maxhp:500")
	order := t277Stat(700805, 60, 1, "Order", "target", 700189, "ac:650,maxhp:650")
	c.castOn(t, resolution, 0)
	c.p.HP = 3500
	c.castOn(t, order, 10*time.Second)
	if c.p.HP != 3500 || c.p.MaxHPNow() != 3650 {
		t.Fatalf("upgrade: %d/%d", c.p.HP, c.p.MaxHPNow())
	}
	c.p.HP = 3650
	c.castOn(t, order, 20*time.Second)
	if c.p.HP != 3650 || c.p.MaxHPNow() != 3650 {
		t.Fatalf("refresh: %d/%d", c.p.HP, c.p.MaxHPNow())
	}
	c.w.removeEffectLocked(c.p, order.SpellID)
	if c.p.HP != 3000 || c.p.MaxHPNow() != 3000 {
		t.Fatalf("dispel: %d/%d", c.p.HP, c.p.MaxHPNow())
	}
}

func TestPetNestedStatsUseStrongestAndResume(t *testing.T) {
	spirit := t277Stat(701245, 60, 0, "Tribal Spirit", "player_aoe", 700149, "str:65,sta:65,agi:65,dex:65")
	acumen := t277Stat(700713, 55, 2, "Group Acumen", "group", 700149, "agi:60,dex:60")
	spirit.Def.Duration = time.Minute
	for _, pair := range [][2]CastSpell{{spirit, acumen}, {acumen, spirit}} {
		c := newCaster(t)
		pet := &NPC{ServerID: 5000, Name: "Pet", HP: 1000, MaxHP: 1000, Level: 60}
		for j, sp := range pair {
			c.w.landOnPetLocked(&castState{spell: sp}, c.p, c.sess, pet, c.at(time.Duration(j)*10*time.Second))
		}
		if m := pet.effectMods(); m.Agi != 65 || m.Dex != 65 || m.Str != 65 || m.Sta != 65 || len(pet.Effects) != 2 {
			t.Fatalf("%s first: %+v, %d effects", pair[0].Name, m, len(pet.Effects))
		}
		c.w.petEffectsLocked(&petState{owner: c.p, npc: pet}, c.at(80*time.Second))
		if m := pet.effectMods(); m.Agi != 60 || m.Dex != 60 || m.Str != 0 || m.Sta != 0 {
			t.Fatalf("after expiry: %+v", m)
		}
	}
}

func TestPetNestedMaxHP(t *testing.T) {
	pet := &NPC{HP: 1000, MaxHP: 1000, Level: 60}
	a := &ActiveEffect{SpellID: 11, Line: "stack1 player +AC +maxHP", Mods: StatMods{AC: 150, MaxHP: 100}}
	b := &ActiveEffect{SpellID: 12, Line: "stack1 player +maxHP", Mods: StatMods{MaxHP: 200}}
	pet.Effects = []*ActiveEffect{a, b}
	pet.syncEffectMaxHP()
	if pet.MaxHP != 1200 || pet.HP != 1000 || pet.effectMods().AC != 150 {
		t.Fatalf("addition: %d/%d, %+v", pet.HP, pet.MaxHP, pet.effectMods())
	}
	pet.HP = 1200
	pet.Effects = pet.Effects[:1]
	pet.syncEffectMaxHP()
	if pet.MaxHP != 1100 || pet.HP != 1100 {
		t.Fatalf("removal: %d/%d", pet.HP, pet.MaxHP)
	}
}
