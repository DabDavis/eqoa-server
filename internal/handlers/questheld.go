package handlers

import (
	"log"
	"slices"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A hunt step's hostile spawns with no place of their own are made before the
// player: where the fight is, since the kill that brings them is the player's.
// But a group's kill counts for a member who fell and stands at its bind point,
// and the next creatures rose there and killed it again (petition 7368,
// 2026-12-26: Lionell Redrick's siloths by the Freeport spiritmaster). So for a
// character away from the fight they are held: respawnLost makes them before it
// once it is back.

// questSpot is a place of a fight: where a creature whose kill is counted died.
type questSpot struct {
	World uint8   `json:"world"`
	X     float32 `json:"x"`
	Z     float32 `json:"z"`
}

// questFightReach is how far from that place a character still stands in the
// fight (past a caster's or an archer's distance, well short of a walk off).
const questFightReach = 200

func (s questSpot) near(world uint8, x, z float32) bool {
	dx, dz := x-s.X, z-s.Z
	return world == s.World && dx*dx+dz*dz <= questFightReach*questFightReach
}

// KeptQuestHeld is a held step's fight through a keep restart (keep.go).
type KeptQuestHeld struct {
	Quest int       `json:"quest"`
	Step  int       `json:"step"`
	Spot  questSpot `json:"spot"`
}

// holdSpawnLocked holds spawn event e of a hunt step for a character away from
// the fight whose kill brings it, and reports that it did. Must be called with
// q.mu held.
func (q *QuestEngine) holdSpawnLocked(p *entity.Player, c *questChar, qu *database.Quest, step int, e database.QuestEvent) bool {
	f := q.fight
	if f == nil || e.X != 0 || e.Z != 0 || !e.Hostile || e.Untouchable {
		return false
	}
	st := qu.Step(step)
	if st == nil {
		return false
	}
	evs, _ := stepSpawns(qu, st) // only what respawnLost makes again
	if !slices.ContainsFunc(evs, func(s database.QuestEvent) bool { return strings.EqualFold(s.NPC, e.NPC) }) {
		return false
	}
	world, x, _, z, ok := q.gw.PlayerPlace(p)
	if !ok || f.near(world, x, z) {
		return false
	}
	key := [2]int{qu.ID, step}
	if _, held := q.away[c.serverID][key]; !held {
		log.Printf("Quests: %q step %d: %s is away from the fight: its spawns wait for it there", qu.Name, step, p.Name)
	}
	q.holdSpotLocked(c.serverID, key, *f)
	return true
}

func (q *QuestEngine) holdSpotLocked(serverID uint32, key [2]int, at questSpot) {
	if q.away == nil {
		q.away = map[uint32]map[[2]int]questSpot{}
	}
	if q.away[serverID] == nil {
		q.away[serverID] = map[[2]int]questSpot{}
	}
	q.away[serverID][key] = at
}

// spawnAliveLocked reports a spawn of the step for the character alive.
func (q *QuestEngine) spawnAliveLocked(serverID uint32, quest, step int) bool {
	return slices.ContainsFunc(q.spawns[serverID], func(s questSpawn) bool {
		return s.quest == quest && s.step == step && q.gw.NPCAlive(s.id)
	})
}

// releaseHeldLocked forgets the holds of a quest's step (0: of all its steps).
func (q *QuestEngine) releaseHeldLocked(serverID uint32, quest, step int) {
	for k := range q.away[serverID] {
		if k[0] == quest && (step == 0 || k[1] == step) {
			delete(q.away[serverID], k)
		}
	}
	if len(q.away[serverID]) == 0 {
		delete(q.away, serverID)
	}
}

func (q *QuestEngine) keptHeld(serverID uint32) []KeptQuestHeld {
	q.mu.Lock()
	defer q.mu.Unlock()
	var kept []KeptQuestHeld
	for k, at := range q.away[serverID] {
		kept = append(kept, KeptQuestHeld{Quest: k[0], Step: k[1], Spot: at})
	}
	return kept
}

func (q *QuestEngine) restoreHeld(serverID uint32, kept []KeptQuestHeld) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, k := range kept {
		q.holdSpotLocked(serverID, [2]int{k.Quest, k.Step}, k.Spot)
	}
}
