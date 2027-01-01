package handlers

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// lvSpot is spotAt with a level and a height.
func lvSpot(id int, name string, level int, x, y, z float32) entity.NPCSpot {
	s := spotAt(id, name, 0, x, z)
	s.Level, s.Y = level, y
	return s
}

// lvCamp is a camp of three.
func lvCamp(id int, name string, level int, x, y, z float32) []entity.NPCSpot {
	return []entity.NPCSpot{lvSpot(id, name, level, x, y, z), lvSpot(id+1, name, level, x+10, y, z), lvSpot(id+2, name, level, x+20, y, z)}
}

// Which camps a hunt is marked at: see questmarkshunt.go. The player stands at
// 0, 0, height 50. A camp of three is marked at
// its middle one.
func TestHuntMarksTheCampForThePlayer(t *testing.T) {
	snakes := &database.QuestStep{Kind: database.StepLoot, Target: "grass snake", Also: []string{"moss snake"}}
	many := func(groups ...[]entity.NPCSpot) map[string][]entity.NPCSpot {
		out := map[string][]entity.NPCSpot{}
		for _, g := range groups {
			for _, s := range g {
				out[foldName(s.Name)] = append(out[foldName(s.Name)], s)
			}
		}
		return out
	}
	lone := func(id int, name string, level int, x, y float32) []entity.NPCSpot {
		return []entity.NPCSpot{lvSpot(id, name, level, x, y, 0)}
	}
	far := lvCamp(200, "grass snake", 4, 20000, 50, 0) // makes the creature one of many places
	for _, c := range []struct {
		what  string
		level int
		spots map[string][]entity.NPCSpot
		want  []int // best first
	}{
		{"a level 4: the lone level 1 by the gate, not the level 9 camp", 4,
			many(lone(1, "grass snake", 1, 370, 50), lvCamp(100, "moss snake", 9, 1200, 50, 0), far), []int{1}},
		{"a level 9 has the camp", 9,
			many(lone(100, "grass snake", 1, 370, 50), lvCamp(1, "grass snake", 9, 1200, 50, 0), far), []int{2}},
		{"a camp all too hard is marked where nothing easier is near", 4,
			many(lvCamp(1, "grass snake", 9, 300, 50, 0), lvCamp(100, "grass snake", 4, 4000, 50, 0), far), []int{2}},
		{"but not one it would die to", 4,
			many(lvCamp(100, "grass snake", 30, 300, 50, 0), lvCamp(1, "grass snake", 4, 4000, 50, 0), far), []int{2}},
		{"the same level: the camp on the ground, not the nearer one up a hill", 4,
			many(lvCamp(100, "grass snake", 4, 400, 200, 0), lvCamp(1, "grass snake", 4, 900, 50, 0), far), []int{2, 101}},
		{"the creature the step names before another it counts", 4,
			many(lvCamp(100, "moss snake", 4, 100, 50, 0), lvCamp(1, "grass snake", 4, 500, 50, 0), far), []int{2, 101}},
		{"the other where the named one is far off", 4,
			many(lvCamp(1, "moss snake", 4, 100, 50, 0), lvCamp(100, "grass snake", 4, 3000, 50, 0), far), []int{2}},
		{"no second camp thousands farther", 4,
			many(lvCamp(1, "grass snake", 4, 300, 50, 0), lvCamp(100, "grass snake", 4, 8000, 50, 0), far), []int{2}},
		{"a named creature in two places: both, for either may be the one", 15,
			many(lone(1, "grass snake", 15, 300, 50), lone(2, "grass snake", 15, 9000, 50)), []int{1, 2}},
	} {
		q := &QuestEngine{}
		kind, at := q.stepSpotsFor(c.spots, snakes, 0, markEye{level: c.level, y: 50, high: true})
		var got []int
		for _, s := range at {
			got = append(got, int(s.ID))
		}
		if kind != markHunt || !slices.Equal(got, c.want) {
			t.Errorf("%s: kind %d, marked %+v, want %v", c.what, kind, at, c.want)
		}
	}
}

// A step with a place of its own is marked at the camp nearest that place,
// wherever the player stands (the ghouls' patch the line names, not the strays
// 800 west of it on the player's road).
func TestHuntMarkIsNearestTheStepsPlace(t *testing.T) {
	q := &QuestEngine{}
	spots := map[string][]entity.NPCSpot{"tomb rat": lvCamp(1, "tomb rat", 10, 5000, 50, 0), "wolf rat": {lvSpot(9, "wolf rat", 10, 4200, 50, 0)}}
	st := &database.QuestStep{Kind: database.StepLoot, Target: "tomb rat", Also: []string{"wolf rat"}, X: 5010, Z: 5}
	if _, at := q.stepSpotsFor(spots, st, 0, markEye{level: 10, x: 4000}); len(at) != 1 || at[0].Name != "tomb rat" {
		t.Errorf("marked %+v, want the tomb rats alone", at)
	}
}

// A table kept for one spawn ("#id") marks that one, not its namesakes.
func TestDropHuntOfOneSpawn(t *testing.T) {
	q, h := dropFeathers()
	q.dropLevels = map[int]map[string][]database.DropLevels{4882: {"crow": {{Min: 1, Max: 60, NPC: 7}}}}
	spots := map[string][]entity.NPCSpot{"crow": append(lvCamp(1, "crow", 3, 100, 0, 0), lvSpot(7, "crow", 3, 3000, 0, 0))}
	if _, at := q.dropSpotsLocked(spots, h, 0, 3, 0, 0, 0); len(at) != 1 || at[0].ID != 7 {
		t.Errorf("marked %+v, want spawn 7 alone", at)
	}
}

// Of trips that all end in the target's world, the way is the one with the least
// to walk in all, not the nearest to board; a GM's portal is one of them, and not
// for a player below its level.
func TestWayIsTheLeastToWalk(t *testing.T) {
	coach := wayHop{from: lvSpot(1, "Coachman Nioclas", 1, 500, 0, 0), to: 1, name: "Dark Solace", at: wayNode{world: 0}, lands: wayNode{world: 1}, landX: 17000, coach: true}
	near := coach
	near.name, near.landX = "Kerplunk", 300
	gate := wayHop{from: lvSpot(2, "Shimmering Portal", 1, 900, 0, 0), to: 1, name: "Oggok", at: wayNode{world: 0}, lands: wayNode{world: 1}, landX: 100, portal: true, minLevel: 5}
	target := entity.NPCSpot{World: 1}
	h, ok := wayBy([]wayHop{coach, near}, wayNode{}, target, 0, 0)
	if !ok || h.name != "Kerplunk" {
		t.Errorf("one coachman's two stops: %+v, want the one by the target", h)
	}
	h, _ = wayBy([]wayHop{coach, gate}, wayNode{}, target, 0, 0)
	if got := wayLine(h, ""); got != "Take the Shimmering Portal to Oggok" {
		t.Errorf("the portal: %q", got)
	}
	f := newQuestFixture(t)
	f.tw.p.Level = 4
	f.qe.mu.Lock()
	defer f.qe.mu.Unlock()
	if allow := f.qe.wayAllowLocked(f.sid); allow(gate) {
		t.Error("a level 4 is sent by a portal of level 5")
	}
	f.tw.p.Level = 5
	if allow := f.qe.wayAllowLocked(f.sid); !allow(gate) {
		t.Error("a level 5 is not sent by it")
	}
}

// A GM's portal switched on is a trip of the ways; switched off it is none.
func TestPortalsAreWays(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Shimmering Portal", SpawnX: 25500, SpawnY: 54.1, SpawnZ: 15700, X: 25500, Z: 15700})
	f.exec(`INSERT INTO gmportals (npc_id, npc_name, place, world, x, y, z, enabled) VALUES (702, 'Shimmering Portal', 'Oggok', 1, 8800, 54, 7300, 1)`)
	find := func() bool {
		f.qe.mu.Lock()
		defer f.qe.mu.Unlock()
		f.qe.hops = nil
		return slices.ContainsFunc(f.qe.wayHopsLocked(nil), func(h wayHop) bool {
			return h.portal && h.from.ID == 702 && h.to == 1 && h.name == "Oggok" && h.landX == 8800
		})
	}
	if !find() {
		t.Error("the portal is no trip")
	}
	f.exec(`UPDATE gmportals SET enabled = 0`)
	if find() {
		t.Error("a portal switched off is a trip")
	}
}

// A hand-in's item that only creatures of another world drop: the mark there, and
// the way at the travel NPC here with the item's name; and a filter the quest is
// not of hides none of it.
func TestDropHuntInAnotherWorldMarksTheWay(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Dockmaster Yarnning", SpawnX: 25500, SpawnY: 54.1, SpawnZ: 15700})
	f.tw.add(3, &entity.NPC{ServerID: 703, Name: "Dockmaster Killeron", SpawnX: 5000, SpawnY: 54.1, SpawnZ: 5000})
	f.tw.add(4, &entity.NPC{ServerID: 704, Name: "elder weregator", Level: 5, SpawnX: 6000, SpawnY: 54.1, SpawnZ: 6000})
	f.tw.w.NPCs[703].World, f.tw.w.NPCs[704].World = 2, 2
	f.exec(`INSERT INTO loottables (tablename, patternid) VALUES ('tails', ?)`, f.pincer)
	f.exec(`INSERT INTO npcloot (npc_name, tablename, chance) VALUES ('elder weregator', 'tails', 50)`)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel) VALUES (20052, 'Four tails', 1, 'Malsis', 1, 10)`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal) VALUES (20052, 1, 'give', 'Malsis', ?, 'Bring four tails.')`, fmt.Sprintf("%d*4", f.pincer))
	f.reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 20052, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []uint8{0, markFilterEpic} {
		f.msgs()
		f.qe.SetMarkersFiltered(f.tw.s, f.tw.p, true, filter)
		marks, _ := sentMarks(t, f.tw.s)
		hunt, way := false, false
		for _, m := range marks {
			hunt = hunt || m.kind == markHunt && m.world == 2 && m.x == 6000
			way = way || m.kind == markStep && m.npc == "Dockmaster Yarnning" && strings.Contains(m.quests[0].detail, ", for: ")
		}
		if !hunt || !way {
			t.Errorf("filter %#x: hunt %v, way %v: %+v", filter, hunt, way, marks)
		}
	}
}
