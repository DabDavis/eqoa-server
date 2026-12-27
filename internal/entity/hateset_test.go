package entity

import (
	"maps"
	"math/rand/v2"
	"testing"
)

// fightingByAll and dropByAll are the count and the drop as they were made
// before the hate set, of every NPC in the world.
func fightingByAll(w *World, p *Player) (n int) {
	for _, npc := range w.NPCs {
		if npc.fights(p) {
			n++
		}
	}
	return n
}

type hates struct {
	threats map[EntityID]int64
	enemy   EntityID
}

func dropByAll(w *World, id EntityID) map[EntityID]hates {
	want := map[EntityID]hates{}
	for _, npc := range w.NPCs {
		h := hates{maps.Clone(npc.Threats), npc.CurrentEnemy}
		delete(h.threats, id)
		if h.enemy == id {
			h.enemy = 0
			var top int64
			for other, th := range h.threats {
				if th > top {
					h.enemy, top = other, th
				}
			}
		}
		want[npc.ServerID] = h
	}
	return want
}

// Asking the hate set alone finds what asking every NPC did, whatever fights
// begin and end between: who fights a player, and, taken off every list, whom
// each creature hates then. The sets are checked against the map at each
// question (npcSetsCheck, as in all of this package's tests), and a change of
// what an NPC hates made without wakeNPCLocked is caught.
func TestTheHateSetIsEveryNPCThatHates(t *testing.T) {
	w := NewWorld()
	rng := rand.New(rand.NewPCG(7, 1227))
	var players []*Player
	for i := range 6 {
		p := &Player{ServerID: EntityID(1001 + i), Name: "Jedd", Level: 20, HP: 100, MaxHP: 300}
		w.Players[p.ServerID] = p
		players = append(players, p)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var all []*NPC
	for i := range 400 {
		n := &NPC{ServerID: EntityID(3001 + i), Name: "wolf", Level: 20, HP: 100, MaxHP: 100, ModelID: 0x1234, Size: 1}
		w.putNPCLocked(n)
		all = append(all, n)
	}
	fights, drops, moved := 0, 0, 0
	for turn := range 3000 {
		n, p := all[rng.IntN(len(all))], players[rng.IntN(len(players))]
		switch k := rng.IntN(20); {
		case k < 10: // a fight begins, or another joins it
			w.addThreatLocked(n, p.ServerID, 1+turn) // no two hates the same
		case k == 10:
			w.killNPC(n)
		case k == 11:
			n.Dead = false
			w.wakeNPCLocked(n)
		case k == 12 && w.NPCs[n.ServerID] == n:
			w.dropNPCLocked(n)
		case k == 13 && w.NPCs[n.ServerID] == nil:
			n.Threats, n.CurrentEnemy = nil, 0
			w.putNPCLocked(n)
		case k == 14:
			w.TickCount = uint64(turn)
			w.hateSweepSystem()
		}
		for _, p := range players {
			want := fightingByAll(w, p)
			if got := w.fightingLocked(p); got != want {
				t.Fatalf("turn %d: %d creatures fight %d, every NPC asked %d", turn, got, p.ServerID, want)
			}
			fights += want
		}
		if rng.IntN(12) == 0 { // the player dies
			want := dropByAll(w, p.ServerID)
			w.dropAggroLocked(p.ServerID)
			for id, npc := range w.NPCs {
				h := want[id]
				if npc.CurrentEnemy != h.enemy || !maps.Equal(npc.Threats, h.threats) {
					t.Fatalf("turn %d, %d taken off every list: %d fights %d with %v, want %d with %v",
						turn, p.ServerID, id, npc.CurrentEnemy, npc.Threats, h.enemy, h.threats)
				}
				if h.enemy != 0 {
					moved++
				}
			}
			drops++
		}
	}
	if fights < 3000 || drops < 100 || moved < 100 {
		t.Fatalf("the turns prove little: %d fights, %d drops, %d creatures with another left to fight", fights, drops, moved)
	}
	// once every list is empty the set is too
	for _, p := range players {
		w.dropAggroLocked(p.ServerID)
	}
	if w.eachHaterLocked(func(npc *NPC) { t.Errorf("%d still hates: %v", npc.ServerID, npc.Threats) }); len(w.sets.hate.m) != 0 {
		t.Errorf("%d NPCs kept in the hate set with no one to hate", len(w.sets.hate.m))
	}
	// the control: a hate nobody woke the NPC for is caught
	for _, n := range all {
		if w.NPCs[n.ServerID] == n && !n.Dead {
			n.Threats = map[EntityID]int64{players[0].ServerID: 5}
			break
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("a hate that no set was told of went unseen")
		}
	}()
	w.dropAggroLocked(players[1].ServerID)
}
