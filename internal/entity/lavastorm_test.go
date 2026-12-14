package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

func lavaSources(w *World) map[string]bool {
	add := func(id EntityID, name string, x float32) {
		w.NPCs[id] = &NPC{
			ServerID: id, Name: name, World: 3, Level: 65, HP: 270000, MaxHP: 270000,
			SpawnX: x, SpawnY: 9, SpawnZ: 40, SpawnFacing: 1, ModelID: 1234, RoamRadius: 10,
		}
	}
	add(lavaMega, "Megametamilipizon", 10)
	add(lavaProtector, "fire imp protector", 20)
	for id := EntityID(lavaFirstPatrol); id <= lavaLastPatrol; id++ {
		add(id, "gargoyle patroller", 30+float32(id-lavaFirstPatrol))
	}
	return map[string]bool{
		database.NPCClassKey("Megametamilipizon"):  true,
		database.NPCClassKey("fire imp protector"): true,
		database.NPCClassKey("gargoyle patroller"): true,
	}
}

func TestLavaRequiresEveryNamedRootHeld(t *testing.T) {
	w := NewWorld()
	holds := lavaSources(w)
	w.SetSpawnOnlyStands(holds, map[int64]bool{lavaFirstPatrol: true})
	if !w.LavaReady(lavaMega) || w.LavaReady(lavaProtector) {
		t.Fatal("a standing patroller must disable only the protector encounter")
	}
	if _, ok := w.SpawnLava(lavaLastPatrol, 0, 0, nil); ok {
		t.Fatal("spawn must respect the entire encounter's source gate")
	}
	w.SetSpawnOnlyStands(holds, nil)
	if !w.LavaReady(lavaProtector) {
		t.Fatal("held protector and patrollers did not enable the encounter")
	}
	source := w.NPCs[lavaLastPatrol]
	id, ok := w.SpawnLava(lavaLastPatrol, 0, 0, nil)
	if n := w.NPCs[id]; !ok || n.Row() != source.Row() || n.X != source.SpawnX ||
		n.Y != source.SpawnY || n.Z != source.SpawnZ || n.Facing != source.SpawnFacing || !n.CorpseOfNothing() {
		t.Fatalf("patroller placement or loot differs from its rules: %+v", n)
	}
	w.NPCs[lavaMega].World = 2
	if w.LavaReady(lavaMega) {
		t.Fatal("a source in the wrong world must disable the encounter")
	}
}

func TestLavaWaveSpawnUsesPlainMeleeAndFreshStats(t *testing.T) {
	w := NewWorld()
	w.SetSpawnOnly(lavaSources(w))
	root := w.NPCs[lavaMega]
	root.SpawnX, root.SpawnY = 1000, 100
	w.SetGround(slopeGround{})
	root.tmpl = &ClassTemplate{}
	for tier, spec := range lavaWaves {
		for seat := 0; seat < 2; seat++ {
			id, ok := w.SpawnLava(lavaMega, tier+1, seat, nil)
			if !ok {
				t.Fatal("wave spawn failed")
			}
			n := w.NPCs[id]
			if n.Name != spec.name || n.HP != spec.hp || n.MaxHP != spec.hp || n.Level != spec.level ||
				n.ModelID != root.ModelID || n.X != root.SpawnX+float32(6*seat-3) || n.Z != root.SpawnZ ||
				n.Y != 100+0.5*(n.X-1000) ||
				!n.Temporary || !n.QuestSpawn || !n.EventAggro || !n.CorpseOfNothing() || n.RoamRadius != 0 ||
				n.tmpl != nil || w.templateForLocked(n) != nil {
				t.Fatalf("wave %d seat %d has incorrect placement or stats: %+v", tier+1, seat, n)
			}
		}
	}
	if _, ok := w.SpawnLava(lavaMega, 1, 2, nil); ok {
		t.Fatal("invalid seat accepted")
	}
}

func TestLavaKillRewardsRequireAnEligibleRosterMember(t *testing.T) {
	for _, tc := range []struct {
		name        string
		tier        int
		far         bool
		enroll      bool
		wantNotice  bool
		wantRewards bool
	}{
		{name: "wave still sends a kill notice", tier: 1, wantNotice: true},
		{name: "unrelated group"},
		{name: "enrolled group mate out of range", enroll: true, far: true},
		{name: "enrolled group mate shares kill", enroll: true, wantNotice: true, wantRewards: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := newKillWorld(t, 60, 60)
			w := k.w
			w.SetSpawnOnly(lavaSources(w))
			roster := map[uint32]bool{}
			if tc.enroll {
				roster[uint32(k.players[1].ServerID)] = true
			}
			id, ok := w.SpawnLava(lavaMega, tc.tier, 0, roster)
			if !ok {
				t.Fatal("spawn failed")
			}
			n := w.NPCs[id]
			for _, p := range k.players {
				p.CharServerID, p.World = uint32(p.ServerID), lavaWorld
				p.X, p.Z = n.X, n.Z
			}
			mate := k.players[1]
			if tc.far {
				mate.X += 2 * KillShareRange
			}
			// The caller's map can change independently after spawning.
			roster[k.players[0].CharServerID] = true
			var notices []KillCredit
			w.OnKill(func(k KillCredit) { notices = append(notices, k) })
			w.killNPC(n)
			w.awardKillXPLocked(k.sess[0], k.players[0], n)
			w.factionKillLocked(k.sess[0], k.players[0], n)
			if exists, dead := w.LavaState(id); !exists || !dead {
				t.Fatal("the encounter should see a dead copy")
			}
			if (len(notices) == 1) != tc.wantNotice || len(notices) == 1 &&
				(notices[0].NPCID != id || notices[0].OriginalRow != lavaMega) {
				t.Fatalf("unexpected kill notices: %+v", notices)
			}
			if n.CorpseOfNothing() == tc.wantRewards || (earned(k.players[0], 0) > 0) != tc.wantRewards {
				t.Fatalf("lootable %t, XP %d, want rewards %t", !n.CorpseOfNothing(), earned(k.players[0], 0), tc.wantRewards)
			}
			w.DespawnNPC(id)
			if exists, _ := w.LavaState(id); exists {
				t.Fatal("removed copy still reported as present")
			}
		})
	}
}
