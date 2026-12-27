package entity

import (
	"math/rand"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// The aggro scan's look on the tick's workers (aggroSystem) draws whom a look at
// each player's creatures one after another does, each drawn by a player who
// may draw it: over factions, colours, levels, invisible and safe players, a
// GM's rules, creatures held, fighting and out of sight, and packs between two
// players; and it learns no creature's nature on a worker (-race).
func TestAggroLookIsEveryPlayers(t *testing.T) {
	defer tickWorkersSet.Store(tickWorkersSet.Load())
	now := time.Unix(1_800_000_000, 0)
	make := func() *World {
		rnd := rand.New(rand.NewSource(5))
		w := NewWorld()
		mgr := session.NewManager()
		w.SessionManager = mgr
		w.playerModels = map[uint32]bool{humanBody: true}
		w.SetGround(wavyGround{})
		w.SetAggroRules(map[string]AggroRule{
			"calm bear":  {Aggressive: false},
			"angry bear": {Aggressive: true, Greens: true, Radius: 45},
			"seer":       {Aggressive: true, SeeInvis: true},
		})
		for i := range 60 {
			sess := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 1, byte(i)), Port: 7000 + i}, 1, 1, 1, 2, true)
			p := &Player{ServerID: EntityID(1 + i), CharServerID: uint32(1 + i), Name: "Walker", Level: 5 + rnd.Intn(55), HP: 1000, MaxHP: 1000,
				X: 700 + rnd.Float32()*900, Y: 5, Z: 700 + rnd.Float32()*900, Race: rnd.Intn(10), Class: rnd.Intn(15)}
			switch i % 9 {
			case 0:
				p.Effects = append(p.Effects, &ActiveEffect{Invis: true, Until: now.Add(time.Hour)})
			case 1:
				w.aggro.safe = map[uint32]bool{p.CharServerID: true}
			case 2:
				p.HP = 0
			}
			w.Players[p.ServerID] = p
			w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
			sess.SetECSEntity(p)
			sess.SetCharacterInWorld(true)
			sess.SetPlayerObjectID(0x1424A1D0)
		}
		names := []string{"brown bear", "calm bear", "angry bear", "seer", "orc", "beetle", "guard"}
		for i := range 6000 {
			x, z := 680+rnd.Float32()*940, 680+rnd.Float32()*940
			npc := &NPC{ServerID: EntityID(1000 + i), Name: names[rnd.Intn(len(names))], Level: 1 + rnd.Intn(60), ModelID: int64(bearBody), HP: 500, MaxHP: 500,
				X: x, Z: z, SpawnX: x, SpawnZ: z, Faction: FactionNeutral, AggroRadius: 10 + rnd.Float32()*30, LeashRadius: DefaultLeash}
			npc.Y, _ = wavyGround{}.Floor(0, x, 50, z)
			npc.SpawnY = npc.Y
			switch rnd.Intn(12) {
			case 0:
				npc.ModelID = int64(humanBody)
			case 1:
				npc.NPCType = 0x80
			case 2:
				npc.chase.returning = true
			case 3:
				npc.CurrentEnemy = 9999
			case 4:
				npc.Dead = true
			case 5:
				npc.HiddenUntil = now.Add(time.Hour)
			}
			w.NPCs[npc.ServerID] = npc
			w.SpatialIndex.Insert(npc.ServerID, x, z)
		}
		w.TickCount = aggroScanTicks + aggroScanPhase
		return w
	}
	// what one player after another draws, creature by creature
	base := make()
	base.mu.Lock()
	may := map[EntityID][]EntityID{} // whom each creature may set on
	for id, npc := range base.NPCs {
		for _, p := range base.Players {
			if base.noticeableSeenLocked(p) && !base.safeLocked(p) && base.drawsLocked(npc, p, now, true) {
				may[id] = append(may[id], p.ServerID)
			}
		}
	}
	base.mu.Unlock()
	shared := 0
	for _, by := range may {
		if len(by) > 1 {
			shared++
		}
	}
	if len(may) < 100 || shared < 10 {
		t.Fatalf("%d creatures to draw, %d of them by two players: the test proves too little", len(may), shared)
	}
	for _, workers := range []int32{1, 4} {
		w := make()
		tickWorkersSet.Store(workers)
		w.mu.Lock()
		w.aggroSystem(now)
		w.mu.Unlock()
		drawn := 0
		for id, npc := range w.NPCs {
			if npc.CurrentEnemy == 0 || npc.CurrentEnemy == 9999 {
				if len(may[id]) > 0 {
					t.Errorf("%d workers: %s %d, which %d players draw, sets on none", workers, npc.Name, id, len(may[id]))
				}
				continue
			}
			drawn++
			ok := false
			for _, by := range may[id] {
				ok = ok || by == npc.CurrentEnemy
			}
			if !ok {
				t.Errorf("%d workers: %s %d set on player %d, who draws it not", workers, npc.Name, id, npc.CurrentEnemy)
			}
		}
		t.Logf("%d workers: %d creatures drawn, %d of them by two players or more", workers, drawn, shared)
	}
}
