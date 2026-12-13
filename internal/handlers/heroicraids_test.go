package handlers

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/ground"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/worlds"
)

// The Heroic Raids board and Mythic Lord Nagafen's island (work board 2429): the request's "Before publishing"
// checks at the board, and its layout on the ground.

// mythicRecipe is the repository's recipe of the island (tools/worlds/mythic_nagafen.json).
func mythicRecipe(t *testing.T) worlds.Recipe {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tools", "worlds", "mythic_nagafen.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r worlds.Recipe
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// mythicLayout is the recipe's layout block.
type mythicLayout struct {
	Boss      [3]float32 `json:"boss"`
	Landing   [3]float32 `json:"landing"`
	Exit      [3]float32 `json:"exit"`
	EastValve [3]float32 `json:"east_valve"`
	WestValve [3]float32 `json:"west_valve"`
	Guard     [3]float32 `json:"guard"`
	Pool      [3]float32 `json:"pool"`
	Lanes     struct {
		West [3]float32 `json:"west"`
		East [3]float32 `json:"east"`
	} `json:"lanes"`
	Board struct {
		World   int
		X, Y, Z float32
	} `json:"-"`
}

func readMythicLayout(t *testing.T, r worlds.Recipe) mythicLayout {
	t.Helper()
	var ds []struct {
		Layout json.RawMessage `json:"layout"`
	}
	if err := json.Unmarshal(r.Dungeons, &ds); err != nil || len(ds) != 1 {
		t.Fatalf("the dungeons block: %v (%d)", err, len(ds))
	}
	var l mythicLayout
	if err := json.Unmarshal(ds[0].Layout, &l); err != nil {
		t.Fatal(err)
	}
	var b map[string]float32
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(ds[0].Layout, &raw)
	_ = json.Unmarshal(raw["heroic_raids"], &b)
	l.Board.World, l.Board.X, l.Board.Y, l.Board.Z = int(b["world"]), b["x"], b["y"], b["z"]
	return l
}

func mythicDistXZ(a, b [3]float32) float32 {
	return float32(math.Hypot(float64(a[0]-b[0]), float64(a[2]-b[2])))
}

// The recipe: world 18, Lavastorm's zone record 0 (its cell (2, 2)), one hidden dungeon entered only at the Heroic
// Raids board, its encounter, the guard and the pool left to it; every staged place inside its box, the landing
// and the way out beyond the boss's aggro (21), the valves on opposite sides of him, the lanes clear of
// the landing, the way out and the valves.
func TestMythicNagafenRecipe(t *testing.T) {
	r := mythicRecipe(t)
	if r.World != 18 || len(r.Zones) != 1 || r.Zones[0].From != "LAVASTM.ESF" || r.Zones[0].Zone != 0 {
		t.Fatalf("the recipe: world %d zones %+v", r.World, r.Zones)
	}
	defs, err := ReadDungeons(worlds.Built{Recipe: r})
	if err != nil || len(defs) != 1 {
		t.Fatalf("its dungeons: %v %+v", err, defs)
	}
	d := defs[0]
	if d.Key != "mythic_nagafen" || d.Name != "Mythic Lord Nagafen" || d.World != 18 || d.Via != HeroicRaidsName ||
		d.Encounter != entity.EncounterMythicNagafen || len(d.Spawned) != 2 || !d.Hidden() {
		t.Fatalf("the dungeon: %+v", d)
	}
	l := readMythicLayout(t, r)
	in := func(p [3]float32) bool {
		for _, b := range d.Boxes {
			if p[0] >= b.X0 && p[0] <= b.X1 && p[2] >= b.Z0 && p[2] <= b.Z1 {
				return true
			}
		}
		return false
	}
	for name, p := range map[string][3]float32{"boss": l.Boss, "landing": l.Landing, "exit": l.Exit, "east valve": l.EastValve,
		"west valve": l.WestValve, "guard": l.Guard, "pool": l.Pool, "west lane": l.Lanes.West, "east lane": l.Lanes.East} {
		if !in(p) {
			t.Errorf("%s %v outside the dungeon's box", name, p)
		}
	}
	if e := d.Entrance; e.X != l.Landing[0] || e.Z != l.Landing[2] {
		t.Errorf("the entrance %+v is not the layout's landing %v", e, l.Landing)
	}
	for name, p := range map[string][3]float32{"landing": l.Landing, "exit": l.Exit} {
		if dd := mythicDistXZ(p, l.Boss); dd < entity.DefaultAggroRadius+20 {
			t.Errorf("the %s is %.1f from the boss: in his aggro", name, dd)
		}
	}
	if !(l.WestValve[0] < l.Boss[0] && l.EastValve[0] > l.Boss[0]) || mythicDistXZ(l.EastValve, l.WestValve) < 60 {
		t.Errorf("the valves are not on opposite sides: west %v east %v boss %v", l.WestValve, l.EastValve, l.Boss)
	}
	if !(l.Lanes.West[0] < l.Boss[0] && l.Lanes.East[0] > l.Boss[0]) {
		t.Errorf("the lanes are not on opposite flanks: %v %v", l.Lanes.West, l.Lanes.East)
	}
	pads := map[string][4]float32{"landing": {l.Landing[0], 0, l.Landing[2], 6}, "exit": {l.Exit[0], 0, l.Exit[2], 5},
		"east valve": {l.EastValve[0], 0, l.EastValve[2], 5}, "west valve": {l.WestValve[0], 0, l.WestValve[2], 5}}
	for _, lane := range [][3]float32{l.Lanes.West, l.Lanes.East} {
		for name, p := range pads {
			if dd := mythicDistXZ(lane, [3]float32{p[0], 0, p[2]}); dd < p[3]+5+0.5 {
				t.Errorf("the lane %v is %.1f from the %s pad: a pool there would reach it", lane, dd, name)
			}
		}
		if dd := mythicDistXZ(lane, l.Boss); dd > float32(entity.RunSpeed)*5 {
			t.Errorf("the lane %v is %.1f from him: more than 5 s at a run", lane, dd)
		}
	}
	if l.Board.World != 0 || l.Board.Z < 4000 || math.Hypot(float64(l.Board.X-5520), float64(l.Board.Z-3950)) > 100 {
		t.Errorf("the board %+v is not by (5520, 3950) on Tunaria", l.Board)
	}
}

func TestSkyTwinsRecipe(t *testing.T) {
	r, err := worlds.ReadRecipe(filepath.Join("..", "..", "tools", "worlds", "mythic_sky_twins.json"))
	if err != nil {
		t.Fatal(err)
	}
	if r.World != 19 || len(r.Zones) != 1 || r.Zones[0].From != "PLANESKY.ESF" || r.Zones[0].Zone != 0 {
		t.Fatalf("the twins' source cell: world %d zones %+v", r.World, r.Zones)
	}
	defs, err := ReadDungeons(worlds.Built{Recipe: r})
	if err != nil || len(defs) != 1 {
		t.Fatalf("the twins' dungeon: %v %+v", err, defs)
	}
	d := defs[0]
	if d.Key != entity.EncounterMythicSkyTwins || d.Encounter != entity.EncounterMythicSkyTwins ||
		d.World != 19 || d.Via != entity.HeroicRaidTestBoardName || d.Cap != 10 || !d.Hidden() || len(d.Spawned) != 0 {
		t.Fatalf("the twins' dungeon: %+v", d)
	}
	var rooms []struct {
		Board struct {
			World   uint8
			X, Y, Z float64
		} `json:"test_board"`
	}
	if err := json.Unmarshal(r.Dungeons, &rooms); err != nil {
		t.Fatal(err)
	}
	// clear of the first board, so that each can be picked
	b := rooms[0].Board
	if apart := math.Hypot(b.X-5520, b.Z-4012); b.World != 0 || apart < 8 || apart > 15 || math.Abs(b.Y-132.21) > 1 {
		t.Errorf("the test board %+v is not beside the first Heroic Raids board", b)
	}
}

func TestHeroicRaidsIcetombEntry(t *testing.T) {
	ice, err := worlds.ReadRecipe(filepath.Join("..", "..", "tools", "worlds", "icetomb.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, board, _ := heroicPortalRig(t, mythicRecipe(t), nil, ice)
	r.group(t, r.anna, r.pa, r.cora, r.pc)
	for _, c := range r.gw.DungeonViaChoices(r.anna, entity.HeroicRaidTestBoardName) {
		if c.Key == "icetomb" {
			t.Fatal("Icetomb still appears on the test board")
		}
	}
	if _, ok := r.gw.DungeonEnterVia(r.anna, "icetomb", entity.HeroicRaidTestBoardName, time.Now()); ok {
		t.Fatal("the test board still opens Icetomb")
	}
	r.drain()
	r.talk(r.anna, board)
	ask := askOf(t, r.msgs(r.anna))
	heroicRaids.mu.Lock()
	asked := heroicRaids.asked[r.pa.CharServerID]
	heroicRaids.mu.Unlock()
	labels := strings.Split(ask, "|")[1:]
	i := slices.Index(labels, "Icetomb Raid Arena")
	if asked.board != HeroicRaidsName || i < 0 || i >= len(asked.keys) || asked.keys[i] != "icetomb" ||
		!slices.Contains(labels, "Mythic Lord Nagafen") {
		t.Fatalf("regular board: %q, keys %q", ask, asked.keys)
	}
	r.ih.answerHeroicRaids(r.anna, r.pa, asked.box, byte(i))
	r.travel()
	if r.pa.World != 20 || r.pc.World != 20 || r.pa.InstanceKey() == 0 || r.pa.InstanceKey() != r.pc.InstanceKey() {
		t.Fatalf("party did not enter Icetomb together: %d/%d and %d/%d", r.pa.World, r.pa.InstanceKey(), r.pc.World, r.pc.InstanceKey())
	}
}

// Each board has its own raids and marks: the players' has Nagafen's, and the
// test board the twins'. Neither opens the other's raid.
func TestHeroicRaidBoardsAreSeparate(t *testing.T) {
	twins, err := worlds.ReadRecipe(filepath.Join("..", "..", "tools", "worlds", "mythic_sky_twins.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, board, _ := heroicPortalRig(t, mythicRecipe(t), nil, twins)
	test := &entity.NPC{ServerID: 7812, Name: " test heroic raids ", X: 5002, Y: 50, Z: 5003, World: 0, Level: 60, HP: 1, MaxHP: 1, NPCType: 0x80}
	r.gw.NPCs[test.ServerID] = test
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "boards.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	seedHeroicMarkPrerequisites(t, db)
	if err := r.gw.LoadHeroicMarks(db); err != nil {
		t.Fatal(err)
	}
	r.ih.heroicMarkInventory = database.NewInventoryStore(db)
	r.pa.Class, r.pa.Level = 10, 60
	r.anna.SetInventoryList(newInvList(nil))
	for _, tc := range []struct {
		npc               *entity.NPC
		name, raid, stone string
		others            []string
	}{
		{board, HeroicRaidsName, "Nagafen", "Solusek Bridge Stone", []string{"Twins", "Sky", "Test"}},
		{test, entity.HeroicRaidTestBoardName, "Sky Twins", "Sky Isle Stone", []string{"Nagafen", "Solusek"}},
	} {
		check := func(what, got string, want ...string) {
			t.Helper()
			for _, w := range want {
				if !strings.Contains(got, w) {
					t.Errorf("%s, %s: no %q in %q", tc.name, what, w, got)
				}
			}
			for _, o := range tc.others {
				if strings.Contains(got, o) {
					t.Errorf("%s, %s: the other board's %q in %q", tc.name, what, o, got)
				}
			}
		}
		r.drain()
		r.talk(r.anna, tc.npc)
		ask := askOf(t, r.msgs(r.anna))
		check("the board", ask, ":"+tc.name+": ", tc.raid, "|Spend marks")
		heroicRaids.mu.Lock()
		box, keys := heroicRaids.asked[r.pa.CharServerID].box, heroicRaids.asked[r.pa.CharServerID].keys
		heroicRaids.mu.Unlock()
		if len(keys) != 2 {
			t.Fatalf("%s offers %q, want its one raid and its marks", tc.name, keys)
		}
		r.drain()
		r.ih.answerHeroicRaids(r.anna, r.pa, box, 1)
		check("its marks", askOf(t, r.msgs(r.anna)), tc.stone)
	}
	for raid, via := range map[string]string{
		entity.EncounterMythicSkyTwins: HeroicRaidsName,
		entity.EncounterMythicNagafen:  entity.HeroicRaidTestBoardName,
	} {
		if _, ok := r.gw.DungeonEnterVia(r.anna, raid, via, time.Now()); ok {
			t.Errorf("%s opened at %s", raid, via)
		}
	}
	r.talk(r.anna, test)
	heroicRaids.mu.Lock()
	box := heroicRaids.asked[r.pa.CharServerID].box
	heroicRaids.mu.Unlock()
	r.ih.answerHeroicRaids(r.anna, r.pa, box, 0)
	r.travel()
	if r.pa.World != 19 || r.pa.InstanceKey() == 0 {
		t.Errorf("the test board sent its leader to world %d, instance %d", r.pa.World, r.pa.InstanceKey())
	}
}

// Every boss's marks are spent at the board its raid is entered at.
func TestHeroicMarksAreSpentAtTheirRaidsBoard(t *testing.T) {
	for _, file := range []string{"mythic_nagafen.json", "mythic_sky_twins.json"} {
		r, err := worlds.ReadRecipe(filepath.Join("..", "..", "tools", "worlds", file))
		if err != nil {
			t.Fatal(err)
		}
		defs, err := ReadDungeons(worlds.Built{Recipe: r})
		if err != nil || len(defs) != 1 {
			t.Fatalf("%s: %v %+v", file, err, defs)
		}
		if set := database.HeroicMarksFor(defs[0].Encounter); set == nil || set.Board != defs[0].Via {
			t.Errorf("%s is entered at %q, and its marks are %+v", file, defs[0].Via, set)
		}
	}
}

// The hint sign as tools/mythic_sky_twins.py makes its nodes: each within
// what a dialogue box, its question and its answers hold.
func TestSkyTwinsSignFitsItsBoxes(t *testing.T) {
	r, err := worlds.ReadRecipe(filepath.Join("..", "..", "tools", "worlds", "mythic_sky_twins.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rooms []struct {
		Hints struct {
			Prompt string
			Topics []struct{ Label, Text string }
		} `json:"sign_hints"`
	}
	if err := json.Unmarshal(r.Dungeons, &rooms); err != nil || len(rooms) != 1 || len(rooms[0].Hints.Topics) != 5 {
		t.Fatalf("the sign's hints: %v %+v", err, rooms)
	}
	check := func(says string, choices []database.TalkChoice) {
		t.Helper()
		b, err := json.Marshal(choices)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range database.TalkNodeProblems(says, string(b)) {
			t.Errorf("%q: %s", says, p)
		}
		lines := strings.Split(says, "\n")
		for _, l := range lines[:len(lines)-1] { // the last is the question
			if n := len(splitSay(entity.SkyTwinsSignName+": "+l, questBoxChars)); n != 1 {
				t.Errorf("%q takes %d boxes", l, n)
			}
		}
	}
	hints := rooms[0].Hints
	var topics []database.TalkChoice
	for i, topic := range hints.Topics {
		topics = append(topics, database.TalkChoice{Text: topic.Label, Next: i + 2})
		check(topic.Text, []database.TalkChoice{{Text: "Back to hints", Next: 1}})
	}
	check(hints.Prompt, topics)
}

// mythicPortalRig is the portal rig with the dungeons on: a test dungeon in world 14 and the island in world 18 (its
// boss, valves and way out as rows), the Heroic Raids board beside Anna, a Dungeon Warden beside her too.
func mythicPortalRig(t *testing.T) (*portalRig, *entity.NPC, *entity.NPC) {
	t.Helper()
	return heroicPortalRig(t, mythicRecipe(t), []*entity.NPC{
		{ServerID: 7801, Name: entity.MythicBossName, X: 4841.72, Y: -28.25, Z: 4369.27, World: 18, Level: 65, HP: entity.MythicBossHP, MaxHP: entity.MythicBossHP},
		{ServerID: 7802, Name: entity.MythicEastValveName, X: 4884, Y: -28.72, Z: 4398, World: 18, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1},
		{ServerID: 7803, Name: entity.MythicWestValveName, X: 4798, Y: -29.09, Z: 4398, World: 18, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1},
		{ServerID: 7804, Name: entity.DungeonWardenName, X: 4852, Y: -29.08, Z: 4430, World: 18, NPCType: 0x80, Level: 60, HP: 1, MaxHP: 1},
	})
}

// skyTwinsPortalRig is mythicPortalRig for the twins' raid, in world 19.
func skyTwinsPortalRig(t *testing.T) (*portalRig, *entity.NPC, *entity.NPC) {
	t.Helper()
	recipe, err := worlds.ReadRecipe(filepath.Join("..", "..", "tools", "worlds", "mythic_sky_twins.json"))
	if err != nil {
		t.Fatal(err)
	}
	return heroicPortalRig(t, recipe, []*entity.NPC{
		{ServerID: 7801, Name: entity.SkyTwinsTalonName, X: 5105, Y: 236.78, Z: 5748, World: 19, Level: 65, HP: 1000, MaxHP: 1000},
		{ServerID: 7802, Name: entity.SkyTwinsBulwarkName, X: 5105, Y: 235.85, Z: 5768, World: 19, Level: 65, HP: 1000, MaxHP: 1000},
		{ServerID: 7804, Name: entity.DungeonWardenName, X: 5114, Y: 235.79, Z: 5711, World: 19, NPCType: 0x80, Level: 60, HP: 1, MaxHP: 1},
	})
}

func heroicPortalRig(t *testing.T, raid worlds.Recipe, npcs []*entity.NPC, more ...worlds.Recipe) (*portalRig, *entity.NPC, *entity.NPC) {
	t.Helper()
	world := uint8(raid.World)
	r := newPortalRig(t)
	block := `[{"key":"bb","name":"Test Burrow","boxes":[[900,900,1100,1100]],"entrance":{"x":1000,"y":50,"z":1150,"toward":[1000,1000]}}]`
	built := []worlds.Built{{Recipe: worlds.Recipe{World: 14, Name: "the Test Dungeons", Dungeons: json.RawMessage(block)}},
		{Recipe: raid}}
	slots, known := []int{raid.World}, []uint8{14, world}
	for _, recipe := range more {
		built, slots, known = append(built, worlds.Built{Recipe: recipe}), append(slots, recipe.World), append(known, uint8(recipe.World))
	}
	SetServerWorlds(built)
	t.Cleanup(func() {
		SetServerWorlds(nil)
		r.gw.SetDungeons(false, 14, nil, entity.DungeonSettings{})
		for _, slot := range slots {
			entity.SetInstancedWorld(uint8(slot), false)
		}
	})
	for _, n := range npcs {
		n.SpawnX, n.SpawnY, n.SpawnZ = n.X, n.Y, n.Z
		r.gw.NPCs[n.ServerID] = n
	}
	if !SetupDungeons(r.gw, config.DungeonsConfig{Enabled: true, Worlds: slots}, nil) {
		t.Fatal("the dungeons are not on")
	}
	if !r.gw.InDungeonWorld(world) {
		t.Fatalf("world %d is not a dungeon's", world)
	}
	for _, s := range []*session.Session{r.anna, r.cora, r.bert} {
		s.SetServerWorlds(known)
	}
	name := ""
	for _, d := range r.gw.DungeonDefs() {
		if d.World == world {
			name = d.Via
		}
	}
	board := &entity.NPC{ServerID: 7810, Name: name, X: 5001, Y: 50, Z: 5002, World: 0, Level: 60, HP: 1, MaxHP: 1, NPCType: 0x80}
	warden := &entity.NPC{ServerID: 7811, Name: entity.DungeonWardenName, X: 5002, Y: 50, Z: 5001, World: 0, Level: 60, HP: 1, MaxHP: 1, NPCType: 0x80}
	r.gw.NPCs[board.ServerID], r.gw.NPCs[warden.ServerID] = board, warden
	r.drain()
	return r, board, warden
}

// askOf is the board's question as Anna was sent it ("ask#id:text|answers").
func askOf(t *testing.T, got []string) string {
	t.Helper()
	for _, m := range got {
		if strings.HasPrefix(m, "ask#") {
			return m
		}
	}
	t.Fatalf("no question: %q", got)
	return ""
}

// An ordinary player at the board: its box offers Mythic Lord Nagafen alone; the answer takes her (and her group's
// member beside her) into their instance on the island; the board's box is its own mark.
func TestHeroicRaidsBoardEntry(t *testing.T) {
	r, board, _ := mythicPortalRig(t)
	r.group(t, r.anna, r.pa, r.cora, r.pc)
	r.drain()
	if !r.ih.heroicRaidsTalk(r.anna, r.pa, board) {
		t.Fatal("the board did not answer")
	}
	ask := askOf(t, r.msgs(r.anna))
	if !strings.HasSuffix(ask, "|Mythic Lord Nagafen") || strings.Count(ask, "|") != 1 {
		t.Fatalf("the board's box: %q", ask)
	}
	heroicRaids.mu.Lock()
	asked := heroicRaids.asked[r.pa.CharServerID]
	heroicRaids.mu.Unlock()
	if asked.box&0xFF000000 != heroicRaidsBoxMark || len(asked.keys) != 1 || asked.keys[0] != "mythic_nagafen" {
		t.Fatalf("asked: %+v", asked)
	}
	r.ih.answerHeroicRaids(r.anna, r.pa, asked.box, 0)
	r.travel()
	if r.pa.World != 18 || r.pa.InstanceKey() == 0 {
		t.Fatalf("Anna not on the island: world %d instance %d (%q)", r.pa.World, r.pa.InstanceKey(), r.msgs(r.anna))
	}
	if r.pc.World != 18 || r.pc.InstanceKey() != r.pa.InstanceKey() {
		t.Fatalf("Cora not taken along: world %d instance %d", r.pc.World, r.pc.InstanceKey())
	}
	if st, ok := r.gw.MythicStateOf(r.pa.InstanceKey()); !ok || st.Phase != "staging" || st.Boss == 0 {
		t.Fatalf("the fight: %+v %v", st, ok)
	}
	// inside, the warden standing there offers the fight's hints and the way out, nothing more
	inner := r.gw.NPCByID(7804)
	r.drain()
	r.pa.X, r.pa.Z = inner.X+1, inner.Z+1
	dungeonsH.Load().askRoot(r.anna, r.pa, inner, 0)
	dungeonsH.Load().mu.Lock()
	in := dungeonsH.Load().asked[r.pa.CharServerID]
	dungeonsH.Load().mu.Unlock()
	if len(in.answers) != 2 || in.answers[0].do != dungeonsDoHints || in.answers[1].do != dungeonsDoOut {
		t.Fatalf("the island's warden offers %+v", in.answers)
	}
	if ask := askOf(t, r.msgs(r.anna)); !strings.Contains(ask, heroicRaidsAskIn) ||
		!strings.HasSuffix(ask, "|"+dungeonsAnsHints+"|"+dungeonsAnsOut) {
		t.Fatalf("the island's warden asks %q", ask)
	}

	// the hints: each a box of its own, and she stays where she is
	hints := heroicRaidHintsOf[entity.EncounterMythicNagafen]
	r.ih.answerDungeons(r.anna, r.pa, in.box, 0)
	r.travel()
	var boxes []string
	for _, m := range r.msgs(r.anna) {
		if strings.Contains(m, entity.DungeonWardenName+": ") {
			boxes = append(boxes, m)
		}
	}
	if len(boxes) != len(hints) {
		t.Fatalf("%d boxes for %d hints: %q", len(boxes), len(hints), boxes)
	}
	for i, hint := range hints {
		if !strings.HasSuffix(boxes[i], entity.DungeonWardenName+": "+hint) {
			t.Errorf("box %d is %q, want %q", i, boxes[i], hint)
		}
	}
	if r.pa.World != 18 {
		t.Fatalf("the hints moved her to world %d", r.pa.World)
	}

	// and the way out, now the second answer, still leaves
	r.pa.X, r.pa.Z = inner.X+1, inner.Z+1
	dungeonsH.Load().askRoot(r.anna, r.pa, inner, 0)
	dungeonsH.Load().mu.Lock()
	in = dungeonsH.Load().asked[r.pa.CharServerID]
	dungeonsH.Load().mu.Unlock()
	r.ih.answerDungeons(r.anna, r.pa, in.box, 1)
	r.travel()
	if r.pa.World == 18 {
		t.Fatalf("the way out left her on the island: %q", r.msgs(r.anna))
	}
}

// A raid's hints are a general guide: each fits one box under the warden's name and gives no number (a GM's request,
// 2026-11-28: "don't say explicit percentages"). Only the raid's own world has them, so no other warden offers any.
func TestHeroicRaidHints(t *testing.T) {
	r, _, warden := mythicPortalRig(t)
	hints := heroicRaidHints(r.gw, 18)
	if len(hints) == 0 {
		t.Fatal("the island has no hints")
	}
	for _, hint := range hints {
		if strings.ContainsAny(hint, "0123456789%") {
			t.Errorf("a number in %q", hint)
		}
		if got := splitSay(entity.DungeonWardenName+": "+hint, questBoxChars); len(got) != 1 {
			t.Errorf("%d boxes for %q", len(got), hint)
		}
	}
	if n := len([]rune(entity.DungeonWardenName + ": " + heroicRaidsAskIn)); n > questAskChars {
		t.Errorf("the question is %d characters, %d at most", n, questAskChars)
	}
	for _, world := range []uint8{0, 14} {
		if got := heroicRaidHints(r.gw, world); got != nil {
			t.Errorf("world %d has hints: %q", world, got)
		}
		r.pa.World = world
		dungeonsH.Load().askRoot(r.anna, r.pa, warden, 0)
		dungeonsH.Load().mu.Lock()
		a := dungeonsH.Load().asked[r.pa.CharServerID]
		dungeonsH.Load().mu.Unlock()
		if len(a.answers) == 0 {
			t.Errorf("world %d's warden offers nothing", world)
		}
		for _, x := range a.answers {
			if x.do == dungeonsDoHints {
				t.Errorf("world %d's warden offers the hints", world)
			}
		}
	}
}

// A dialogue left open and answered from afar does nothing (the answer's own distance check); a talk from beyond
// reach gets no box.
func TestHeroicRaidsStaleDialogueDistance(t *testing.T) {
	r, board, _ := mythicPortalRig(t)
	r.ih.heroicRaidsTalk(r.anna, r.pa, board)
	heroicRaids.mu.Lock()
	asked := heroicRaids.asked[r.pa.CharServerID]
	heroicRaids.mu.Unlock()
	if asked.box == 0 {
		t.Fatal("no box asked")
	}
	r.pa.X += heroicRaidsReach + 5 // walked off with the box open
	r.drain()
	r.ih.answerHeroicRaids(r.anna, r.pa, asked.box, 0)
	r.travel()
	if r.pa.World != 0 || r.pa.InstanceKey() != 0 {
		t.Fatalf("an answer from %.0f away took her in", heroicRaidsReach+5)
	}
	if got := r.msgs(r.anna); !hasMsg(got, "colour:"+heroicRaidsTooFar) {
		t.Fatalf("not told: %q", got)
	}
	// and a talk from beyond reach is no talk
	r.drain()
	r.ih.heroicRaidsTalk(r.anna, r.pa, board)
	for _, m := range r.msgs(r.anna) {
		if strings.HasPrefix(m, "ask#") {
			t.Fatalf("a talk from afar got a box: %q", m)
		}
	}
}

// Nothing else names the raid or lets a party in by its key: /dungeon enter by key or name is answered as no dungeon
// at all, /dungeon's help names no hidden key, a Dungeon Warden's and the Heroic Dungeons board's boxes leave it out.
func TestHeroicRaidsRemoteKeyRefused(t *testing.T) {
	r, _, warden := mythicPortalRig(t)
	for _, key := range []string{"mythic_nagafen", "Mythic Lord Nagafen"} {
		r.drain()
		dungeonCommand(r.gw, r.anna, "enter "+key)
		r.travel()
		if r.pa.World != 0 {
			t.Fatalf("/dungeon enter %s took her in", key)
		}
		if got := r.msgs(r.anna); !hasMsg(got, "colour:There is no dungeon named*") {
			t.Fatalf("/dungeon enter %s: %q", key, got)
		}
	}
	if line := dungeonsHelpLine(r.gw); strings.Contains(line, "mythic") || !strings.Contains(line, "bb") {
		t.Fatalf("/dungeon's help: %q", line)
	}
	board := &entity.NPC{ServerID: 7812, Name: entity.DungeonRaidBoardName, X: 5000, Y: 50, Z: 5001, Level: 60, HP: 1, MaxHP: 1, NPCType: 0x80}
	r.gw.NPCs[board.ServerID] = board
	for _, npc := range []*entity.NPC{warden, board} {
		dungeonsH.Load().askRoot(r.anna, r.pa, npc, 0)
		dungeonsH.Load().mu.Lock()
		a := dungeonsH.Load().asked[r.pa.CharServerID]
		dungeonsH.Load().mu.Unlock()
		for _, x := range a.answers {
			if strings.Contains(x.label, "Nagafen") || x.key == "mythic_nagafen" {
				t.Fatalf("%s offers %+v", npc.Name, x)
			}
		}
	}
}

// The island's places on the baked ground (EQOA_GROUND_DIR with world 18 baked; world 0's too for the board):
// each stands on the terrain, dry (no lava at its feet), the landing reaches every valve, the way out and both lanes
// over dry ground a player walks, from the ground round him a lane is reached in the brand's 6 s at a run, and
// from every dry place in his breath's cone (aimed at each staged place) dry ground outside it is reached in the
// warning's 7 s.
func TestMythicNagafenLayoutOnTheGround(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names the baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	env, err := ground.OpenEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !env.Knows(18) {
		t.Skip("world 18 is not baked here")
	}
	l := readMythicLayout(t, mythicRecipe(t))
	dry := func(w uint8, x, y, z float32) (float32, bool) {
		h, placed, roofed, ok := g.Stand(w, x, y+2, z)
		if !ok || placed || roofed {
			return h, false
		}
		f, known := env.Flags(w, x, h+0.1, z)
		return h, known && f&4 == 0
	}
	spots := map[string][3]float32{"boss": l.Boss, "landing": l.Landing, "exit": l.Exit, "east valve": l.EastValve,
		"west valve": l.WestValve, "guard": l.Guard, "west lane": l.Lanes.West, "east lane": l.Lanes.East}
	for name, p := range spots {
		h, ok := dry(18, p[0], p[1], p[2])
		if !ok || math.Abs(float64(h-p[1])) > 0.5 {
			t.Errorf("the %s %v: floor %.2f dry %v", name, p, h, ok)
		}
	}
	if env.Knows(0) {
		if h, ok := dry(0, l.Board.X, l.Board.Y, l.Board.Z); !ok || math.Abs(float64(h-l.Board.Y)) > 0.5 {
			t.Errorf("the Heroic Raids board %+v: floor %.2f dry %v", l.Board, h, ok)
		}
	}
	// the dry ground a player walks from the landing: a grid of 1, a step no steeper than 1:1 plus 1.3
	const step = 1.0
	type cell struct{ i, j int }
	x0, z0 := float32(4740), float32(4280)
	at := func(c cell) (float32, float32) { return x0 + float32(c.i)*step, z0 + float32(c.j)*step }
	of := func(x, z float32) cell {
		return cell{int(math.Round(float64((x - x0) / step))), int(math.Round(float64((z - z0) / step)))}
	}
	height := map[cell]float32{}
	dist := map[cell]float32{}
	start := of(l.Landing[0], l.Landing[2])
	height[start], _ = dry(18, l.Landing[0], l.Landing[1], l.Landing[2])
	dist[start] = 0
	queue := []cell{start}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			n := cell{c.i + d[0], c.j + d[1]}
			if _, seen := height[n]; seen || n.i < 0 || n.j < 0 || n.i > 220 || n.j > 200 {
				continue
			}
			x, z := at(n)
			h, ok := dry(18, x, height[c], z)
			if !ok || h-height[c] > step*1.0+1.3 {
				continue
			}
			if cx, cz := at(c); !g.Sees(18, cx, height[c]+1.2, cz, x, h+1.2, z) {
				continue // a rock between
			}
			height[n], dist[n] = h, dist[c]+step
			queue = append(queue, n)
		}
	}
	for name, p := range spots {
		if name == "boss" || name == "guard" {
			continue
		}
		if _, ok := dist[of(p[0], p[2])]; !ok {
			t.Errorf("the %s %v is not reached over dry ground from the landing", name, p)
		}
	}
	t.Logf("%d dry places reached from the landing", len(dist))
	// a walk's length between two places over the dry ground (a breadth-first search on the grid)
	walk := func(from cell, done func(cell) bool, most float32) (float32, bool) {
		d := map[cell]float32{from: 0}
		q := []cell{from}
		for len(q) > 0 {
			c := q[0]
			q = q[1:]
			if done(c) {
				return d[c], true
			}
			if d[c] >= most {
				continue
			}
			for _, o := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				n := cell{c.i + o[0], c.j + o[1]}
				if _, ok := dist[n]; !ok {
					continue
				}
				if _, seen := d[n]; seen {
					continue
				}
				d[n] = d[c] + step
				q = append(q, n)
			}
		}
		return 0, false
	}
	run := float32(entity.RunSpeed)
	// from the ground round him (8 to 20 off his middle) a lane in 6 s at a run (less a second to react)
	for c := range dist {
		x, z := at(c)
		r := math.Hypot(float64(x-l.Boss[0]), float64(z-l.Boss[2]))
		if r < 8 || r > 20 || c.i%4 != 0 || c.j%4 != 0 {
			continue
		}
		lane := func(n cell) bool {
			nx, nz := at(n)
			return math.Hypot(float64(nx-l.Lanes.West[0]), float64(nz-l.Lanes.West[2])) <= 2 ||
				math.Hypot(float64(nx-l.Lanes.East[0]), float64(nz-l.Lanes.East[2])) <= 2
		}
		if d, ok := walk(c, lane, run*5); !ok {
			t.Errorf("from (%.0f, %.0f) no lane within %.0f (5 s at a run)", x, z, run*5)
		} else if d > run*5 {
			t.Errorf("from (%.0f, %.0f) a lane is %.0f off", x, z, d)
		}
	}
	// the breath's cone aimed at each staged place: from each dry place in it, out of it in 6 s
	for name, p := range spots {
		if name == "boss" {
			continue
		}
		dx, dz := p[0]-l.Boss[0], p[2]-l.Boss[2]
		n := float32(math.Hypot(float64(dx), float64(dz)))
		dx, dz = dx/n, dz/n
		cos := float32(math.Cos(50 * math.Pi / 180))
		inCone := func(c cell) bool {
			x, z := at(c)
			ox, oz := x-l.Boss[0], z-l.Boss[2]
			d := float32(math.Hypot(float64(ox), float64(oz)))
			return d <= 35 && (d < 0.01 || (ox*dx+oz*dz)/d >= cos)
		}
		for c := range dist {
			if !inCone(c) || c.i%3 != 0 || c.j%3 != 0 {
				continue
			}
			if _, ok := walk(c, func(n cell) bool { return !inCone(n) }, run*6); !ok {
				x, z := at(c)
				t.Errorf("breath toward the %s: from (%.0f, %.0f) no dry way out of the cone in 6 s", name, x, z)
			}
		}
	}
}

func gukBoardPortalRig(t *testing.T) (*portalRig, *entity.NPC) {
	t.Helper()
	r, _, _ := mythicPortalRig(t)
	defs := r.gw.DungeonDefs()
	d := defs[0]
	d.Key, d.Name, d.World = "guk", "Heroic Guk", 14
	r.gw.ConfigureGukWard("heirloom")
	r.gw.SetDungeons(true, 14, append(defs, d), entity.DungeonSettings{})
	var board *entity.NPC
	for _, n := range r.gw.NPCs {
		if r.gw.IsGukTestBoard(n.ServerID) {
			board = n
			break
		}
	}
	if board == nil {
		t.Fatal("test board missing")
	}
	return r, board
}

func TestGukTestBoardPartyEntry(t *testing.T) {
	r, board := gukBoardPortalRig(t)
	if r.ih.heroicRaidsTalk(r.anna, r.pa, &entity.NPC{Name: entity.GukTestBoardName}) {
		t.Fatal("unregistered board opened the test dungeon")
	}
	r.group(t, r.anna, r.pa, r.cora, r.pc)
	for _, p := range []*entity.Player{r.pa, r.pc} {
		p.X, p.Y, p.Z = board.X, board.Y, board.Z
	}
	r.drain()
	if !r.ih.heroicRaidsTalk(r.anna, r.pa, board) {
		t.Fatal("test board did not answer")
	}
	ask := askOf(t, r.msgs(r.anna))
	if !strings.HasSuffix(ask, "|Heroic Guk (Test)") || strings.Count(ask, "|") != 1 {
		t.Fatalf("test board menu: %s", ask)
	}
	heroicRaids.mu.Lock()
	asked := heroicRaids.asked[r.pa.CharServerID]
	heroicRaids.mu.Unlock()
	r.ih.answerHeroicRaids(r.anna, r.pa, asked.box, 0)
	r.travel()
	if r.pa.World != 14 || r.pa.InstanceKey() == 0 || r.pc.InstanceKey() != r.pa.InstanceKey() {
		t.Fatal("test board did not take the group into its instance")
	}
}

func TestGukTestBoardFreshGMAnswer(t *testing.T) {
	r, board := gukBoardPortalRig(t)
	r.group(t, r.anna, r.pa, r.cora, r.pc)
	r.drain()
	for _, p := range []*entity.Player{r.pa, r.pc} {
		p.X, p.Y, p.Z = board.X, board.Y, board.Z
	}
	allowed := true
	r.ih.isGM = func(s *session.Session) bool { return s == r.anna && allowed }
	r.gw.SetPlayerGM(r.anna, true)
	ask := func() uint32 {
		t.Helper()
		if !r.ih.heroicRaidsTalk(r.anna, r.pa, board) {
			t.Fatal("board did not answer")
		}
		msg := askOf(t, r.msgs(r.anna))
		if !strings.HasSuffix(msg, "|Heroic Guk (Test)|Start a fresh test instance (GM)") {
			t.Fatalf("GM menu: %s", msg)
		}
		heroicRaids.mu.Lock()
		defer heroicRaids.mu.Unlock()
		return heroicRaids.asked[r.pa.CharServerID].box
	}
	box := ask()
	allowed = false // the account was demoted while the menu was open
	r.ih.answerHeroicRaids(r.anna, r.pa, box, 1)
	r.travel()
	if r.pa.InstanceKey() != 0 || r.pc.InstanceKey() != 0 {
		t.Fatal("used revoked GM access")
	}
	allowed = true
	box = ask()
	r.ih.answerHeroicRaids(r.anna, r.pa, box, 1)
	r.travel()
	id := r.pa.InstanceKey()
	if id == 0 || r.pc.InstanceKey() != id || r.pa.World != 14 {
		t.Fatal("fresh answer did not take the party to Guk")
	}
	r.ih.answerHeroicRaids(r.anna, r.pa, box, 1)
	r.travel()
	if r.pa.InstanceKey() != id {
		t.Fatal("replayed board answer opened another instance")
	}
}
