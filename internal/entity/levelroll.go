package entity

// The levels of a camp's creatures. A row of npcs gives its creature one level, and until this
// it had that level every life: 361 camps of four creatures and more were all of one level (the
// owner, 2026-12-30: "level variance amongst camps is sometimes lacking, like some will all be
// the same level"; Live petition 8281). The live game's players found that "most static spawn
// points will spawn creatures of three different levels (though this is not necessarily the case
// everywhere)" (the AFK guide, 2010), and that a creature that vanished without dying came back
// "at the exact same level" (the charm guide): a level is a life's.
//
// So at each return from a death, and at the server's start, an ordinary creature's level is
// drawn afresh within world.level_spread levels of its row's, each as likely (1: one under, its
// row's or one over, a third each; the average is the row's). Its hit points, its hits, its
// consider face and its experience are that level's, as a row of that level's are. What it drops
// goes by its row's level still (LootLevel): the camps' loot was set by it, and does not move.
//
// What keeps its row's level (levelBandLocked):
//
//   - one of a kind, a name on fewer than levelRollRows rows, and a named creature (a
//     capitalised name on at most held_named_rows of them, heldgear.go): the guides give theirs
//   - a town's guards, a raid's boss, a placeholder's rare
//   - a creature whose class template gives it levelRollRaidPct of a creature's hit points or
//     more: a raid's, tuned for its level
//   - rows under levelRollFrom: the first yards, whose creatures grow half as hard again from
//     one level to the next at some of those levels (balancelevel), are tuned a level at a time
//   - every world but the four lands (rollLands)
//   - the NPCs one talks to, spawn-only originals, training dummies, sieges
//   - what no row spawns: copies (a quest's, a trigger's, a GM's), pets, mercenaries, adds, an
//     instance's creatures
//   - The Hunt's raging rhinoceroses, which have bands of their own (huntrhino.go)
//
// A GM's row of table npclevelrange, by name or by npcs row ("#n"), is over all of that but the
// last three: how far under and over its row's level it goes, 0 and 0 its row's always.
//
// A copy of a creature standing (SpawnNPCCopy, a quest's spawn) is made at the row's level; the
// corpse one leaves is of the life that ended (corpselinger.go). A GM's edit of a row stands at the
// level typed until its next return. A keep restart's file carries the level of a creature it
// carries anyway, a charmed one's among them (keepnpc.go, keeppet.go); every other one is drawn
// afresh, as at any start.

import (
	"fmt"
	"log"
	"math/rand/v2"
	"strings"
	"unicode"

	"github.com/eqoa/server/internal/database"
)

const (
	// levelRollFrom is the lowest row's level the server's own rule varies.
	levelRollFrom = 10
	// levelRollRows is the fewest rows a name stands on to be a camp's creature.
	levelRollRows = 3
	// levelRollRaidPct is the share of its level's hit points, in percent, from which a class
	// template's creature is a raid's.
	levelRollRaidPct = 200
	// rollLands is the lands' last world: Tunaria, Rathe Mountains, Odus and Lavastorm.
	rollLands uint8 = 3
)

// levelRolls is the world's level rule (the file's doc).
type levelRolls struct {
	spread int                            // world.level_spread, 0 none
	ranges map[string]database.LevelRange // npclevelrange, by NPCClassKey or "#row"
	// rows counts the rows of each name (NPCClassKey): RollLevels' whole count, a name it lacks
	// counted when first asked for; cleared when a row comes or goes
	rows map[string]int
}

// levelIntn is the level's draw, 0 to n-1 (a test's own).
var levelIntn = rand.IntN

// SetLevelSpread sets how many levels an ordinary creature's may be from its row's
// (world.level_spread): 0 none, every creature its row's.
func (w *World) SetLevelSpread(n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.levels.spread = min(max(n, 0), database.LevelRangeMost)
}

// LoadLevelRanges reads table npclevelrange at the start and after a GM's edit: each creature
// takes it up at its next return from a death. Call it without the database held. It reports how
// many names and rows it read.
func (w *World) LoadLevelRanges(db *database.SQLiteDB) (int, error) {
	ranges, err := db.NPCLevelRanges()
	if err != nil {
		return 0, fmt.Errorf("npclevelrange: %w", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.levels.ranges = ranges
	return len(ranges), nil
}

// ownLevel is the level n's row gives it, whatever level this life of its drew.
func (n *NPC) ownLevel() int { return n.Level - n.levelDraw }

// LootLevel is the level n's corpse's loot goes by: its row's (ownLevel).
func (n *NPC) LootLevel() int { return n.ownLevel() }

// setNPCLevelLocked gives an NPC a level as its own: its combat figures and hit points as a row of
// that level's (fromRecord's, applyBalanceLocked's), whole. Must be called with the lock held.
func (w *World) setNPCLevelLocked(npc *NPC, level int) {
	npc.Level, npc.levelDraw = level, 0
	npc.OffMod, npc.DefMod, npc.WeaponDamage = NPCOffMod(level), NPCDefMod(level), NPCWeaponDamage(level)
	w.applyBalanceLocked(npc)
}

// drawnLevelLocked gives an NPC a level for this life of its, its row's kept in mind. Must be
// called with the lock held.
func (w *World) drawnLevelLocked(npc *NPC, level int) {
	if own := npc.ownLevel(); level != npc.Level {
		w.setNPCLevelLocked(npc, level)
		npc.levelDraw = level - own
	}
}

// levelBandLocked is how many levels under and over its row's a life of npc's may be (the file's
// doc), 0 and 0 its row's always. Must be called with the lock held.
func (w *World) levelBandLocked(npc *NPC) (below, above int) {
	l := &w.levels
	if l.spread == 0 && len(l.ranges) == 0 || npc.Temporary || npc.Owner != 0 || npc.Charm != nil || npc.petOf != 0 ||
		npc.add != nil || npc.Instance != 0 || npc.SpawnOnly || npc.NPCType&0x80 != 0 || !balanced(npc) {
		return 0, 0
	}
	if low, _ := npc.huntRhinoBand(); low != 0 {
		return 0, 0
	}
	if len(l.ranges) > 0 {
		r, ok := l.ranges[RowKey(npc.row())]
		if !ok {
			r, ok = l.ranges[npc.classKey()]
		}
		if ok {
			return min(r.Below, npc.ownLevel()-1), r.Above
		}
	}
	if npc.World > rollLands || npc.ownLevel() < levelRollFrom || npc.RareRow != 0 ||
		npc.tmpl != nil && npc.tmpl.HPPct >= levelRollRaidPct || npc.raidBossCombat() ||
		w.oneOfAKindLocked(npc) || w.townGuardLocked(npc) {
		return 0, 0
	}
	return l.spread, l.spread
}

// oneOfAKindLocked reports a creature of a name on few rows: one of a kind, or named. Must be
// called with the lock held.
func (w *World) oneOfAKindLocked(npc *NPC) bool {
	rows := w.nameRowsLocked(npc.classKey())
	if rows < levelRollRows {
		return true
	}
	if rows > w.heldRulesLocked().NamedRows {
		return false
	}
	first := []rune(strings.TrimSpace(npc.Name))
	return len(first) > 0 && unicode.IsUpper(first[0])
}

// nameRowsLocked is how many rows' NPCs have the name of key. Must be called with the lock held.
func (w *World) nameRowsLocked(key string) int {
	if n, ok := w.levels.rows[key]; ok {
		return n
	}
	n := 0
	w.eachNamedLocked(key, false, func(o *NPC) {
		if !o.Temporary && o.Owner == 0 && o.classKey() == key {
			n++
		}
	})
	if w.levels.rows == nil {
		w.levels.rows = map[string]int{}
	}
	w.levels.rows[key] = n
	return n
}

// rollLevelLocked draws npc's level for the life it begins, and gives it. Must be called with the
// lock held.
func (w *World) rollLevelLocked(npc *NPC) {
	level := npc.ownLevel()
	if below, above := w.levelBandLocked(npc); below+above > 0 {
		level += levelIntn(below+above+1) - below
	}
	w.drawnLevelLocked(npc, level)
}

// keepLevelLocked gives npc the level a restart's file says this life of its has, 0 for its
// row's: its row's too when the band no longer goes there (a row or a rule changed since). Must be
// called with the lock held.
func (w *World) keepLevelLocked(npc *NPC, level int) {
	own := npc.ownLevel()
	if below, above := w.levelBandLocked(npc); level == 0 || level < own-below || level > own+above {
		level = own
	}
	w.drawnLevelLocked(npc, level)
}

// keptLevel is the level of this life of npc's as a restart's file carries it: 0 for its row's.
func (n *NPC) keptLevel() int {
	if n.levelDraw == 0 {
		return 0
	}
	return n.Level
}

// LevelsRolled is what RollLevels did.
type LevelsRolled struct {
	Of           int // the rows' NPCs
	Vary         int // whose level is drawn each life
	Under, Above int // drawn under and over their rows' this time
}

// RollLevels draws the level of every NPC of the rows for its first life, once everything that
// says which vary is loaded (the templates, the guards, the raid bosses, npclevelrange) and
// before ArmNPCs, whose loot is asked for at that level, and a keep restart's file (RestoreNPCs).
func (w *World) RollLevels() LevelsRolled {
	w.mu.Lock()
	defer w.mu.Unlock()
	var c LevelsRolled
	if w.levels.spread == 0 && len(w.levels.ranges) == 0 {
		log.Printf("Levels: every creature has its row's (world.level_spread 0, no npclevelrange)")
		return c
	}
	w.levels.rows = make(map[string]int, 4096)
	for _, npc := range w.NPCs {
		if !npc.Temporary && npc.Owner == 0 {
			w.levels.rows[npc.classKey()]++
		}
	}
	for _, npc := range w.NPCs {
		if npc.Temporary || npc.Owner != 0 {
			continue
		}
		c.Of++
		below, above := w.levelBandLocked(npc)
		if below+above == 0 {
			continue
		}
		c.Vary++
		w.rollLevelLocked(npc)
		switch {
		case npc.levelDraw < 0:
			c.Under++
		case npc.levelDraw > 0:
			c.Above++
		}
	}
	log.Printf("Levels: %d of %d creatures draw theirs each life, within %d of their rows' (%d names and rows by npclevelrange): %d under and %d over now",
		c.Vary, c.Of, w.levels.spread, len(w.levels.ranges), c.Under, c.Above)
	return c
}
