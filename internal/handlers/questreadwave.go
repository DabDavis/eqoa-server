package handlers

import (
	"slices"
	"time"

	"github.com/eqoa/server/internal/database"
)

const questReadDelay = 15 * time.Second

// Only the reviewed opening waves, keyed by the step that owns the copies.
// The two catalogs have different IDs for some quests and different step
// numbers for Chardith. An ID without a hostile spawn has no effect.
// A kill's next wave, a recovered copy and encounter scripts bypass this list.
var readBeforeSpawn = map[int][]int{
	100239: {7},
	100275: {7},
	100345: {5},
	100353: {6},
	100403: {3, 4, 5},
	100424: {6},
	100513: {4},
	100514: {5},
	100523: {4},
	100525: {8},
	100543: {4},
	100544: {8, 10},
	100546: {12, 14, 16},
	100625: {7},
	100645: {8},
	100653: {8},
	100753: {2},
	100770: {2},
	100771: {2},
	100775: {10},
	100776: {2},
	100778: {3},
	100780: {6},
	100790: {8},
	100868: {3},
	100872: {5},
	100907: {2},
	100911: {8, 9},
	100916: {2},
	100925: {2},
	100926: {8, 9},
	100929: {3},
	100934: {2, 3},
	100940: {3},
	100946: {2},
	100950: {8, 9},
	101020: {4, 19, 21},
	101023: {4, 11},
	101025: {12},
	101026: {12},
	101028: {2, 9},
	101029: {4, 11, 23},
	101031: {1},
	101045: {5},
	101051: {2},
	101052: {2},
	101058: {5},
	101062: {4},
	101071: {2},
	101082: {4},
	101083: {2},
	101087: {5},
	101091: {4},
	101108: {5},
	101195: {3},
	101196: {2},
	101197: {2},
	101198: {2},
	101199: {2},
	101200: {2},
	101201: {2},
	101202: {2},
	101207: {5},
	101208: {2},
	101209: {2},
	101210: {3},
	101211: {2},
	101212: {2},
	101213: {4},
	101214: {2},
	101222: {4},
	101228: {3, 14},
	101229: {4},
	101230: {2},
	101231: {2, 7},
	101233: {5},
	101237: {6},
	101245: {4, 8},
	101246: {3},
	101247: {2},
	101248: {2},
	101249: {2},
	101250: {2, 4, 6},
	101263: {2, 9},
	101266: {9},
	101267: {6},
	101268: {2, 4, 9},
	101270: {4},
	101271: {4},
	101272: {3},
	101277: {2},
	101278: {3, 7},
	101279: {5},
	101280: {2, 5, 8},
	101282: {6, 9, 14},
	101283: {9},
	101285: {2, 6, 10, 14, 18, 22, 26},
	101286: {4},
	101288: {3, 7},
	101289: {4},
	101294: {2},
	101312: {2},
	101316: {2, 4, 6},
	101347: {2, 5},
	101353: {2},
	101354: {2, 6},
	101360: {2},
	101361: {2},
	101368: {2},
	101374: {2},
	101375: {6, 14},
	101381: {9},
	101391: {2, 6, 11},
	101444: {2},
	101489: {1},
	101490: {1, 6, 9, 13, 16},
	101492: {4, 7, 12, 14},
	101497: {1},
	101498: {2},
	101499: {1, 4},
	101500: {1},
	101658: {1},
	101659: {1, 6, 9, 13, 16},
	101661: {4, 7, 12, 14},
	101666: {1},
	101667: {2},
	101668: {1, 4},
	101669: {1},
	102908: {3},
	102912: {2},
	102913: {2},
	102917: {2},
	110164: {2},
	110165: {2},
	110169: {2},
}

func readsBeforeSpawn(quest, step int) bool {
	return slices.Contains(readBeforeSpawn[quest], step)
}

// KeptReadWave keeps just the deadline and event locations over a keep
// restart. The active catalog supplies the NPCs. A transition may have
// spawns both on the old step's completion and on the new step's start.
type KeptReadWave struct {
	Quest int       `json:"quest"`
	Step  int       `json:"step"`
	Done  int       `json:"done,omitempty"`
	Start bool      `json:"start,omitempty"`
	Due   time.Time `json:"due"`
}

func (q *QuestEngine) readingLocked(id uint32, quest, step int) bool {
	w, ok := q.readWaves[id][quest]
	return ok && w.Step == step
}

func (q *QuestEngine) queueReadWaveLocked(id uint32, quest, step, source int) {
	w := q.readWaves[id][quest]
	if w.Step != step {
		w = KeptReadWave{Quest: quest, Step: step, Due: time.Now().Add(questReadDelay)}
	}
	if source == step {
		w.Start = true
	} else {
		w.Done = source
	}
	q.putReadWaveLocked(id, w)
}

func (q *QuestEngine) putReadWaveLocked(id uint32, w KeptReadWave) {
	if q.readWaves == nil {
		q.readWaves = make(map[uint32]map[int]KeptReadWave)
	}
	if q.readWaves[id] == nil {
		q.readWaves[id] = make(map[int]KeptReadWave)
	}
	q.readWaves[id][w.Quest] = w
	q.armReadTimerLocked(w.Due)
}

func (q *QuestEngine) dropReadWaveLocked(id uint32, quest int) {
	delete(q.readWaves[id], quest)
	if len(q.readWaves[id]) == 0 {
		delete(q.readWaves, id)
	}
}

// One timer for the engine. Cancellation may leave an earlier wakeup,
// which just checks the remaining deadlines again.
func (q *QuestEngine) armReadTimerLocked(at time.Time) {
	if q.readTimer != nil && (q.readNext.IsZero() || at.Before(q.readNext)) {
		q.readNext = at
		q.readTimer.Reset(time.Until(at))
	}
}

func (q *QuestEngine) releaseReadWaves(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.readNext = time.Time{}
	for id, waves := range q.readWaves {
		for quest, w := range waves {
			if now.Before(w.Due) {
				q.armReadTimerLocked(w.Due)
				continue
			}
			c, qu := q.chars[id], q.cat.byID[quest]
			if qu == nil || !qu.Enabled || qu.Step(w.Step) == nil {
				q.dropReadWaveLocked(id, quest)
				continue
			}
			if c == nil || q.gw == nil || q.sessionOf == nil || q.playerOf == nil {
				q.dropReadWaveLocked(id, quest)
				continue
			}
			if cq := c.quests[quest]; cq == nil || !cq.Active() || cq.Step != w.Step {
				q.dropReadWaveLocked(id, quest)
				continue
			}
			// On logout, leave normal lost-spawn recovery in charge. A dead
			// player still in the world keeps the wave until resurrection.
			sess := q.sessionOf(id)
			if sess == nil {
				q.dropReadWaveLocked(id, quest)
				continue
			}
			p := q.playerOf(sess)
			if p == nil || p.CharServerID != id {
				q.dropReadWaveLocked(id, quest)
				continue
			}
			if _, _, _, _, ok := q.gw.PlayerPlace(p); !ok {
				q.armReadTimerLocked(now.Add(time.Second))
				continue
			}
			q.dropReadWaveLocked(id, quest)
			run := func(st *database.QuestStep, on string) {
				if st == nil {
					return
				}
				evs := database.EventsOn(st.Events, on)
				slots := eventSpawnSlots(evs)
				for i, e := range evs {
					if e.Do == database.EventSpawn && e.Hostile && !e.Untouchable {
						// As on restart, preserve the configured world even
						// if the player zoned during the delay.
						q.spawnLocked(p, c, qu, w.Step, e, true, slots[i])
					}
				}
			}
			if w.Done != 0 {
				run(qu.Step(w.Done), database.EventDone)
			}
			if w.Start {
				run(qu.Step(w.Step), database.EventStart)
			}
		}
	}
}

func (q *QuestEngine) keepReadWaves(id uint32) []KeptReadWave {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []KeptReadWave
	for _, w := range q.readWaves[id] {
		out = append(out, w)
	}
	return out
}

func (q *QuestEngine) restoreReadWaves(id uint32, waves []KeptReadWave) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, w := range waves {
		if readsBeforeSpawn(w.Quest, w.Step) {
			q.putReadWaveLocked(id, w)
		}
	}
}
