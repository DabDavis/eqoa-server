package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A step's runes (questrune.go, entity/port.go): a sea serpent with a port
// between its spawn at the shore and a place in the water, raised for a loot
// step by its group, bound by a rune its raiser brings up to it before anyone
// fights it; anyone else's rune, or one used once the fight is on, is taken for
// nothing.

// The serpent's places: its spawn (the step's spawn event's place, 30 east of
// the player) and its port's (27 further east).
const (
	runeSpawnX, runeSpawnZ = 25433, 15725
	runePortX              = 25460
)

type runeFixture struct {
	*questFixture
	earth, tide int // the runes' records
}

// runeFixture is a quest of a reach step at the player and a loot step whose
// start raises the serpent at its place, one set a group, with a bind event a
// rune (earth at its spawn, tide at its port's place); the spawn-only original
// stands at that place with its template's port. The quest is at its reach
// step: checkReach raises the serpent.
func newRuneFixture(t *testing.T) *runeFixture {
	t.Helper()
	f := &runeFixture{questFixture: newQuestFixture(t)}
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100 // alive
	f.earth = f.pattern("Rune of Earth", 1)
	f.tide = f.pattern("Rune of Tide", 1)
	scale := f.pattern("Serpent Scale", 1)
	f.exec(`INSERT INTO classtemplates (name, class, abilities) VALUES ('serpent', -1, ?)`,
		fmt.Sprintf(`[{"kind":"port","every":45,"first":45,"to":[0,%d,54,%d]}]`, runePortX, runeSpawnZ))
	f.exec(`INSERT INTO npctemplate (name, template) VALUES ('sea serpent', 'serpent')`)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (140, 'The Serpent', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, y, z, radius, journal) VALUES (140, 1, 'reach', 0, 25403, 54, 15725, 10, 'The shore.')`)
	events := fmt.Sprintf(`[{"on":"start","do":"spawn","npc":"Sea Serpent","group":true,"world":0,"x":%d,"y":54,"z":%d},`+
		`{"on":"start","do":"bind","npc":"Sea Serpent","items":"%d","to":"spawn","text":"%%n is held to the land. Your %%i crumbles."},`+
		`{"on":"start","do":"bind","npc":"Sea Serpent","items":"%d","to":"port"}]`, runeSpawnX, runeSpawnZ, f.earth, f.tide)
	if p := database.EventProblems(events, true); len(p) > 0 {
		t.Fatalf("the step's events: %v", p)
	}
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, chance, journal, events) VALUES (140, 2, 'loot', 'Sea Serpent', ?, 1, 'Its scale.', ?)`,
		fmt.Sprintf("%d", scale), events)
	f.qe.Reload()
	orig := &entity.NPC{ServerID: 122678, Name: "Sea Serpent", Level: 63, Size: 1, HP: 100, MaxHP: 100,
		SpawnX: runeSpawnX, SpawnY: 54, SpawnZ: runeSpawnZ, X: runeSpawnX, Y: 54, Z: runeSpawnZ}
	f.tw.w.NPCs[orig.ServerID] = orig
	f.tw.w.SpatialIndex.Insert(orig.ServerID, orig.X, orig.Z)
	if _, err := f.tw.w.LoadClassTemplates(f.db); err != nil {
		t.Fatal(err)
	}
	f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey("Sea Serpent"): true})
	if _, err := f.qe.SetCharacterQuest(f.sid, 140, QuestSetStep, 1); err != nil {
		t.Fatal(err)
	}
	return f
}

// serpent is the live copy (the step's spawn), nil for none.
func (f *runeFixture) serpent() *entity.NPC {
	for _, c := range f.questCopies() {
		if !c.Dead && c.Name == "Sea Serpent" {
			return c
		}
	}
	return nil
}

// at puts the player x east of where it stands at the start, then looks.
func (f *runeFixture) at(x float32) {
	f.tw.p.X = x
	f.qe.checkRunes()
}

func chats(msgs []string) string {
	var out []string
	for _, m := range msgs {
		if strings.HasPrefix(m, "chat:") {
			out = append(out, strings.TrimPrefix(m, "chat:"))
		}
	}
	return strings.Join(out, " | ")
}

// Its raiser comes within reach (25) holding a rune of the land before anyone
// fights it: it is bound at its spawn, the rune taken, the line said in white.
// Coming within holding none does nothing; a second rune is never taken while
// it stays within; one bound takes no more.
func TestARuneBindsTheSerpentForItsRaiser(t *testing.T) {
	f := newRuneFixture(t)
	f.qe.checkReach()
	g := f.serpent()
	if g == nil || g.X != runeSpawnX {
		t.Fatalf("the serpent raised: %+v", g)
	}
	f.msgs()
	f.at(25415) // 18 off, no rune
	if g.PortBound() {
		t.Fatal("bound with no rune")
	}
	f.own(f.earth, 1)
	f.own(f.tide, 1)
	f.qe.checkRunes() // still within: no coming in
	if g.PortBound() || f.held(f.earth) != 1 {
		t.Fatal("a rune used without coming within again")
	}
	f.at(25400) // out
	f.at(25412) // in again, 21 off
	if !g.PortBound() || g.X != runeSpawnX {
		t.Fatalf("bound %v at x %.1f: want bound at its spawn", g.PortBound(), g.X)
	}
	if f.held(f.earth) != 0 || f.held(f.tide) != 1 {
		t.Fatalf("held earth %d, tide %d: want the earth rune taken, the tide kept", f.held(f.earth), f.held(f.tide))
	}
	msgs := f.msgs()
	if got := chats(msgs); got != "Sea Serpent is held to the land. Your Rune of Earth crumbles." {
		t.Errorf("said %q", got)
	}
	if !hasMsg(msgs, "take:*") {
		t.Errorf("no 0x003C for the rune: %v", msgs)
	}
	f.at(25400)
	f.at(25412)
	if f.held(f.tide) != 1 {
		t.Fatal("a rune taken by a bound serpent")
	}
}

// The tide rune binds it at its port's place: put there first.
func TestATideRuneBindsItInTheWater(t *testing.T) {
	f := newRuneFixture(t)
	f.qe.checkReach()
	g := f.serpent()
	if g == nil {
		t.Fatal("no serpent raised")
	}
	f.own(f.tide, 1)
	f.at(25412)
	if !g.PortBound() || g.X != runePortX {
		t.Fatalf("bound %v at x %.1f: want bound at its port's place, %d", g.PortBound(), g.X, runePortX)
	}
	if got := chats(f.msgs()); got != "Sea Serpent is held fast. Your Rune of Tide crumbles." {
		t.Errorf("said %q", got)
	}
}

// Once its fight is on, its raiser's rune is taken for nothing and it is not
// bound.
func TestARuneUsedInTheFightIsLost(t *testing.T) {
	f := newRuneFixture(t)
	f.qe.checkReach()
	g := f.serpent()
	f.own(f.earth, 1)
	f.tw.p.X = 25412
	if _, why := f.tw.w.QuestAttack("Sea Serpent", f.tw.p); why != "" {
		t.Fatalf("no fight: %s", why)
	}
	f.msgs()
	f.qe.checkRunes()
	if g.PortBound() || f.held(f.earth) != 0 {
		t.Fatalf("in its fight: bound %v, earth held %d; want not bound, the rune gone", g.PortBound(), f.held(f.earth))
	}
	if got := chats(f.msgs()); got != "Sea Serpent swallows your Rune of Earth. Nothing happens." {
		t.Errorf("said %q", got)
	}
}

// A group mate's serpent (the group's one, raised by the mate): the player's
// rune is taken for nothing and it is not bound. A serpent of another group
// takes nothing.
func TestARuneOfOneWhoDidNotRaiseItIsLost(t *testing.T) {
	f := newRuneFixture(t)
	mate := &entity.Player{ServerID: 2009, CharServerID: f.sid + 1000, Name: "Mate"}
	mates := []*entity.Player{f.tw.p, mate}
	f.qe.mates = func(*entity.Player) []*entity.Player { return mates }
	theirs, _, ok := f.tw.w.SpawnNPCCopy("Sea Serpent", runeSpawnX, 54, runeSpawnZ, 0, 0)
	if !ok {
		t.Fatal("no copy for the mate")
	}
	f.qe.mu.Lock()
	f.qe.spawns = map[uint32][]questSpawn{mate.CharServerID: {{id: theirs, quest: 140, step: 2, until: time.Now().Add(time.Minute), npc: "Sea Serpent", group: true}}}
	f.qe.mu.Unlock()
	f.qe.checkReach()
	if s, _ := f.progress(140); s != 2 || len(f.questCopies()) != 0 {
		t.Fatalf("step %d, %d serpents of the player's own: want step 2 and the mate's alone", s, len(f.questCopies()))
	}
	f.own(f.earth, 1)
	f.own(f.tide, 1)
	f.msgs()
	f.at(25412)
	g := f.tw.w.NPCByID(theirs)
	if g.PortBound() || f.held(f.earth) != 0 || f.held(f.tide) != 1 {
		t.Fatalf("the mate's serpent: bound %v, earth %d, tide %d; want it free, the earth rune alone gone", g.PortBound(), f.held(f.earth), f.held(f.tide))
	}
	if got := chats(f.msgs()); got != "Sea Serpent swallows your Rune of Earth. Nothing happens." {
		t.Errorf("said %q", got)
	}

	// the mate gone from the group: its serpent is another group's, and nothing is taken
	mates = []*entity.Player{f.tw.p}
	f.at(25400)
	f.at(25412)
	if f.held(f.tide) != 1 {
		t.Fatal("a rune taken at another group's serpent")
	}
}

// A restart that keeps the sessions carries the serpent's place and bind: the
// one made again in its place (respawnLost) stands on its port's place, bound.
func TestAKeepRestartCarriesTheBindAndThePlace(t *testing.T) {
	f := newRuneFixture(t)
	f.qe.checkReach()
	g := f.serpent()
	f.own(f.tide, 1)
	f.at(25412)
	if !g.PortBound() {
		t.Fatal("not bound")
	}
	steps := f.qe.standingSpawns(f.sid)
	ports := f.qe.standingPorts(f.sid)
	if len(ports) != 1 || ports[0] != (KeptQuestPort{Quest: 140, Step: 2, Away: true, Bound: true}) {
		t.Fatalf("carried %+v", ports)
	}
	// the restart: no quest spawn comes through; the new process owes them
	f.tw.w.DespawnNPC(g.ServerID)
	f.qe.mu.Lock()
	f.qe.spawns = nil
	f.qe.mu.Unlock()
	f.qe.oweSpawns(f.sid, steps)
	f.qe.owePorts(f.sid, ports)
	f.qe.respawnLost()
	n := f.serpent()
	if n == nil || n.ServerID == g.ServerID {
		t.Fatal("no serpent made again")
	}
	if !n.PortBound() || n.X != runePortX {
		t.Fatalf("made again: bound %v at x %.1f; want bound at its port's place", n.PortBound(), n.X)
	}
	f.qe.mu.Lock()
	left := len(f.qe.owedPorts)
	f.qe.mu.Unlock()
	if left != 0 {
		t.Errorf("%d characters' ports still owed", left)
	}
}

// What a bind event must be (database.EventProblems): a step's on its start,
// an NPC, items, a radius within bounds, a side.
func TestABindEventsProblems(t *testing.T) {
	ok := `[{"on":"start","do":"bind","npc":"Sea Serpent","items":"719325","radius":25,"to":"port"}]`
	if p := database.EventProblems(ok, true); len(p) > 0 {
		t.Fatalf("a good bind: %v", p)
	}
	for _, bad := range []string{
		`[{"on":"done","do":"bind","npc":"Sea Serpent","items":"719325"}]`,
		`[{"on":"start","do":"bind","items":"719325"}]`,
		`[{"on":"start","do":"bind","npc":"Sea Serpent"}]`,
		`[{"on":"start","do":"bind","npc":"Sea Serpent","items":"719325","radius":500}]`,
		`[{"on":"start","do":"bind","npc":"Sea Serpent","items":"719325","to":"sea"}]`,
	} {
		if p := database.EventProblems(bad, true); len(p) == 0 {
			t.Errorf("passed: %s", bad)
		}
	}
	if p := database.EventProblems(ok, false); len(p) == 0 {
		t.Error("a quest's own bind passed")
	}
}
