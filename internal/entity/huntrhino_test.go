package entity

import (
	"math"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func huntSpawn(t *testing.T, level int) (*World, *NPC) {
	t.Helper()
	w := NewWorld()
	const name = "raging rhinoceros"
	crit := &ClassTemplate{ClassTemplate: database.ClassTemplate{
		Name: "hunt", Class: -1, HPPct: 1638, MeleePct: 100, TakenPct: 100,
		Special: "Critical Hit", SpecialDamage: 7.4, SpecialFirst: 15, SpecialEvery: 30,
	}}
	w.templates.byName = map[string]*ClassTemplate{"hunt": crit}
	w.templates.use = map[string]string{name: "hunt"}
	w.SetCharmRules(map[string]database.CharmRule{name: {Charmable: true, Template: "charm rhino"}})
	_, err := w.UpsertNPC(&database.NPCRecord{ID: 9001, World: 2, NPCName: name, NPCLevel: level,
		XCoord: 5250, YCoord: 61.25, ZCoord: 10700, ModelID: 2909774932}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return w, w.NPCs[9001]
}

func TestHuntRhinoLives(t *testing.T) {
	for _, band := range [][2]int{{46, 47}, {48, 50}} {
		w, n := huntSpawn(t, band[0])
		seen := map[int]bool{}
		for i := 0; i < 128; i++ {
			l := n.Level
			seen[l] = true
			if l < band[0] || l > band[1] || n.Dead {
				t.Fatalf("life %d outside %v: %d, dead=%v", i, band, l, n.Dead)
			}
			want := int(math.Round(float64(w.balance.NPCMaxHP(l)) * 16.38))
			if n.HP != want || n.MaxHP != want || n.OffMod != NPCOffMod(l) ||
				n.DefMod != NPCDefMod(l) || n.WeaponDamage != NPCWeaponDamage(l) ||
				n.tmpl == nil || n.tmpl.SpecialDamage != 7.4 || n.tmpl.SpecialEvery != 30 {
				t.Fatalf("life %d level %d: HP %d/%d want %d, or stale combat stats", i, l, n.HP, n.MaxHP, want)
			}
			n.Dead, n.HP = true, 0
			w.respawnNPCLocked(n)
		}
		if len(seen) != band[1]-band[0]+1 {
			t.Fatalf("pool %v produced %v", band, seen)
		}
	}
}

func TestHuntRhinoCharm(t *testing.T) {
	w, n := huntSpawn(t, 46)
	spell := entrancing("Allure", 60, "Target, Charm")
	for l := 46; l <= 50; l++ {
		n.Level = l
		start := w.charmStartLocked(&spell, []EntityID{n.ServerID})
		r, ok := w.charmRuleLocked(n)
		if l < 48 {
			if start != "" || !ok || !r.Charmable || r.Template != "charm rhino" {
				t.Fatalf("level %d lost its ordinary charm rule: %q, %+v", l, start, r)
			}
		} else if start != charmCannot || r.Charmable || w.charmResistLocked(n, time.Now()) != 100 ||
			w.conCharmRefusalLocked(&Player{Level: 60}, n, &spell) != charmCannot {
			t.Fatalf("level %d could be charmed", l)
		}
	}
}

func TestHuntRhinoScope(t *testing.T) {
	_, n := huntSpawn(t, 48)
	n.X, n.Z = 6800, 13400
	if !n.huntRhinoImmune() {
		t.Fatal("pulled across the border")
	}
	for _, change := range []func(*NPC){
		func(n *NPC) { n.Name = "charging rhinoceros" },
		func(n *NPC) { n.ServerID, n.Level = 118691, 46 },
		func(n *NPC) { n.Temporary = true },
		func(n *NPC) { n.World = 0 },
		func(n *NPC) { n.SpawnX = 6000 },
		func(n *NPC) { n.SpawnZ = 9999 },
		func(n *NPC) { n.Level = 56 },
	} {
		other := *n
		change(&other)
		if low, _ := other.huntRhinoBand(); low != 0 {
			t.Fatalf("unrelated spawn in pool %d", low)
		}
	}
}

func TestHuntRhinoKeep(t *testing.T) {
	for _, l := range []int{46, 47, 48, 49, 50} {
		w, n := huntSpawn(t, l)
		n.setHuntRhinoLevel(l)
		w.applyBalanceLocked(n)
		kept := w.KeepNPCs()
		if len(kept) != 1 || kept[0].HuntLevel != l {
			t.Fatalf("lost level %d while idle on spawn", l)
		}
		back, m := huntSpawn(t, l)
		back.RestoreNPCs(kept)
		if m.Level != l || m.MaxHP != n.MaxHP || m.HP != n.HP {
			t.Fatalf("restored %d at %d HP, want %d at %d", m.Level, m.HP, l, n.HP)
		}
		if l < 48 {
			upper, moved := huntSpawn(t, 50)
			upper.RestoreNPCs(kept)
			if !moved.huntRhinoImmune() {
				t.Fatal("old snapshot overrode a changed band")
			}
		}
	}
}

func TestHuntRhinoKeptCharm(t *testing.T) {
	r, _, _ := charmRig(t)
	n := r.enemy
	n.Name, n.SpawnX, n.SpawnZ, n.World = "raging rhinoceros", 5100, 10800, 2
	k := KeptPet{NPC: uint32(n.ServerID), Name: n.Name, World: 2, Home: 2, HPPct: 1, HuntLevel: 47}
	n.Level = 49
	if r.w.RestorePet(r.sess, k, nil, r.at(0)) {
		t.Fatal("restored an old charm onto a now immune rhino")
	}
	n.Level = 46
	if !r.w.RestorePet(r.sess, k, nil, r.at(0)) || n.Level != 47 {
		t.Fatal("lost a kept pet's level")
	}
	n.World = 0
	if p := r.w.keptPetLocked(r.p, r.at(0)); p == nil || p.HuntLevel != 47 {
		t.Fatal("lost the charm's original level away from Odus")
	}
}
