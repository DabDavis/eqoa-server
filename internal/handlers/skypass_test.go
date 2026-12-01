package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// skyRig is the portal rig's Anna and Cora grouped on the Plane of Sky (Bert
// far off, ungrouped), a quest engine on a database holding the chains' steps
// the tests walk, and the essences of rain at their spots.
type skyRig struct {
	*portalRig
	db    *database.SQLiteDB
	inv   *database.InventoryStore
	keys  map[string]int
	npcs  map[string]*entity.NPC
	idSeq entity.EntityID
}

func newSkyRig(t *testing.T) *skyRig {
	t.Helper()
	r := &skyRig{portalRig: newPortalRig(t), keys: map[string]int{}, npcs: map[string]*entity.NPC{}, idSeq: 9000}
	db, err := database.NewSQLite(t.TempDir() + "/sky.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db, r.inv = db, database.NewInventoryStore(db)
	for _, p := range []*entity.Player{r.pa, r.pc, r.pb} {
		rec := &database.CharacterRecord{CharName: p.Name, AccountID: 1}
		if err := database.NewSQLiteCharacterStore(db).Create(rec); err != nil {
			t.Fatal(err)
		}
		p.CharServerID, p.Level = rec.ServerID, 60
	}
	for _, s := range r.sessions() {
		s.SetInventoryList(newInvList(nil))
	}
	for _, k := range []string{"rain key", "Rain Key 2", "Rain Key 3"} {
		res, err := db.Exec(`INSERT INTO itempattern
			(itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype, weapondamage, unk5, levelreq, maxstack,
			 maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
			VALUES (0, 0, 1342617881, 0, -1, 0, 1, 1, 0, 0, 0, 0, 0, 99, 0, 50, 0, 0, 0, 0, 0, 1, ?, '', 0, 0)`, k)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		r.keys[k] = int(id)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// the chain's steps at the essences, as imported (their teleports taken
	// off by tools/sky_keys_20261111.py), and a quest of another's at one
	exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel) VALUES (101301, 'The Key of Rain', 1, 'Liztin Misseliania', 50),
		(101302, 'Sterie Glitterlight', 1, 'Trixie Longwings', 50), (101303, 'The Necrologist of Rain', 1, 'Singe Burnfeathers', 50),
		(900001, 'A word with the rain', 1, 'Nobody', 1)`)
	exec(fmt.Sprintf(`INSERT INTO queststeps (questid, step, kind, target, items, journal, choices) VALUES
		(101301, 1, 'give', 'Liztin Misseliania', '', 'Buy a rain key.', ''),
		(101301, 2, 'show', 'essence of rain', '%d', 'Use the rain key on the essence of rain.',
		 '{"ask":"Place your key in it?","options":[{"answer":"Place the key in the hole.","says":"The key turns, and the light takes you."},{"answer":"Step back from the light.","says":"The essence dims and waits.","stay":true}]}'),
		(101301, 3, 'kill', 'Artiokanis', '', 'Kill Artiokanis.', ''),
		(101302, 5, 'talk', 'essence of rain', '', 'Use the wand''s keys on the essence of rain.', ''),
		(101302, 6, 'talk', 'Nobody', '', 'Then nothing.', ''),
		(101303, 4, 'give', 'Singe Burnfeathers', '', 'Bring the black gem to Singe Burnfeathers.', ''),
		(101303, 5, 'talk', 'essence of rain', '', 'Use the wand''s keys on the essence of rain down the road.', ''),
		(101303, 6, 'talk', 'Nobody', '', 'Then nothing.', ''),
		(900001, 1, 'talk', 'essence of rain', '', 'Speak to the essence of rain.', ''),
		(900001, 2, 'talk', 'Nobody', '', 'Then nothing.', '')`, r.keys["rain key"]))
	qe, err := NewQuestEngine(db, r.gw, r.sm, r.inv, database.NewSpellbookStore(db))
	if err != nil {
		t.Fatal(err)
	}
	qe.Start()
	t.Cleanup(qe.Stop)
	// the essences of rain: the main isle's, the second isle's, a third
	// nowhere a passage names; Granavik's portal
	r.essence("main", "essence of rain", 4482.5, 244.7, 5293.2)
	r.essence("rain2", "essence of rain", 4158.6, 180.9, 5122.5)
	r.essence("stray", "essence of day", 4000, 100, 4000)
	r.essence("portal", "Rain 3 Portal", 4310, -69, 4705)
	return r
}

func (r *skyRig) sessions() []*session.Session { return []*session.Session{r.anna, r.cora, r.bert} }

// essence puts an NPC of the name at its spawn in world 4.
func (r *skyRig) essence(key, name string, x, y, z float32) {
	r.idSeq++
	n := &entity.NPC{ServerID: r.idSeq, Name: name, World: 4, Level: 60, NPCType: 128, SpawnX: x, SpawnY: y, SpawnZ: z, X: x, Y: y, Z: z}
	r.gw.NPCs[n.ServerID] = n
	r.npcs[key] = n
}

// by stands the players at the NPC (Anna on it, Cora a step off), Bert far.
func (r *skyRig) by(key string) {
	n := r.npcs[key]
	for i, p := range []*entity.Player{r.pa, r.pc} {
		p.World = 4
		r.gw.UpdatePosition(p.ServerID, n.X+float32(i)*2, n.Y, n.Z+1, 0)
	}
	r.drain()
}

// own gives the player n of the key.
func (r *skyRig) own(p *entity.Player, key string, n int) {
	r.t.Helper()
	if _, err := r.inv.AddCharItem(p.CharServerID, r.keys[key], n, 0, 0, 0); err != nil {
		r.t.Fatal(err)
	}
	rows, err := r.inv.GetCharacterItems(p.CharServerID)
	if err != nil {
		r.t.Fatal(err)
	}
	r.gw.FindSessionByEntityID(p.ServerID).SetInventoryList(newInvList(rows))
}

func (r *skyRig) held(p *entity.Player, key string) int {
	var n int
	r.db.QueryRow(`SELECT COALESCE(SUM(stackleft), 0) FROM charinventory WHERE serverid = ? AND patternid = ?`, p.CharServerID, r.keys[key]).Scan(&n)
	return n
}

// on puts the character on a quest's step.
func (r *skyRig) on(p *entity.Player, quest, step int) {
	r.t.Helper()
	if _, err := r.db.Exec(`INSERT OR REPLACE INTO charquests (serverid, questid, step, slot) VALUES (?, ?, ?, ?)`, p.CharServerID, quest, step, quest%100); err != nil {
		r.t.Fatal(err)
	}
	if err := Quests().Reload(); err != nil {
		r.t.Fatal(err)
	}
}

func (r *skyRig) step(p *entity.Player, quest int) (int, int) {
	var step, done int
	if err := r.db.QueryRow(`SELECT step, done FROM charquests WHERE serverid = ? AND questid = ?`, p.CharServerID, quest).Scan(&step, &done); err != nil {
		return -1, -1
	}
	return step, done
}

func (r *skyRig) group() {
	r.t.Helper()
	r.gw.GroupInvite(r.anna, r.gw.IDSeenBy(r.anna, r.pc))
	r.gw.GroupAccept(r.cora, r.gw.IDSeenBy(r.cora, r.pa))
	if n := len(r.gw.GroupMembers(r.pa)); n != 2 {
		r.t.Fatalf("the group: %d members", n)
	}
}

// Petition 1608 (at the second isle of rain's essence): without its
// boss's key the essence says what it wants and sends no one, its quest step
// waiting; with it, it takes one key and sends the giver and the group by it to
// the third isle's landing, each one's step of the chain done there.
func TestTheSecondIsleOfRainsEssenceTakesItsKey(t *testing.T) {
	r := newSkyRig(t)
	r.group()
	r.on(r.pa, 101302, 5)
	r.on(r.pc, 101302, 5)
	r.by("rain2")
	r.talk(r.anna, r.npcs["rain2"])
	got := r.msgs(r.anna)
	if !hasMsg(got, "box:The essence of rain wants a Key of Mists before it will take you on.") || hasMsg(got, "teleport") {
		t.Fatalf("no key: %q", got)
	}
	if s, _ := r.step(r.pa, 101302); s != 5 {
		t.Errorf("the step without the key: %d", s)
	}

	r.own(r.pa, "Rain Key 2", 3)
	r.drain()
	r.talk(r.anna, r.npcs["rain2"])
	got = r.msgs(r.anna)
	if !hasMsg(got, "chat:essence of rain: your Rain Key 2 turns in the light, and it takes you to the third isle of rain. The key stays with you.") || !hasMsg(got, "teleport") {
		t.Fatalf("with the key: %q", got)
	}
	if r.pa.World != 4 || r.pa.X != 4397.54 || r.pa.Y != 110.80 || r.pa.Z != 4559.93 {
		t.Errorf("Anna landed at world %d (%.2f, %.2f, %.2f)", r.pa.World, r.pa.X, r.pa.Y, r.pa.Z)
	}
	if n := r.held(r.pa, "Rain Key 2"); n != 3 {
		t.Errorf("Anna holds %d keys, want 3 (kept: Heirloom petition 3584)", n)
	}
	if s, d := r.step(r.pa, 101302); s != 6 || d != 0 {
		t.Errorf("Anna's step: %d done %d, want 6", s, d)
	}
	cora := r.msgs(r.cora)
	if !hasMsg(cora, "chat:essence of rain takes the group to the third isle of rain.") || !hasMsg(cora, "teleport") ||
		r.pc.X != r.pa.X || r.pc.Z != r.pa.Z {
		t.Errorf("Cora was not taken along: %q at (%.1f, %.1f)", cora, r.pc.X, r.pc.Z)
	}
	if s, _ := r.step(r.pc, 101302); s != 6 {
		t.Errorf("Cora's step: %d, want 6", s)
	}
	if hasMsg(r.msgs(r.bert), "teleport") || r.pb.X != 20000 {
		t.Errorf("Bert, far off and ungrouped, was moved")
	}
}

// The main isle's essence shows the key Liztin sells and keeps it with the
// player (Heirloom petition 3563), the chain's show step done, its question
// answered by the passage.
func TestTheMainIslesEssenceTakesTheRainKeyOnce(t *testing.T) {
	r := newSkyRig(t)
	r.on(r.pa, 101301, 2)
	r.own(r.pa, "rain key", 2)
	r.by("main")
	r.talk(r.anna, r.npcs["main"])
	got := r.msgs(r.anna)
	if !hasMsg(got, "teleport") || r.pa.X != 4225.0 || r.pa.Z != 5500.0 {
		t.Fatalf("the first isle: %q at (%.1f, %.1f)", got, r.pa.X, r.pa.Z)
	}
	if n := r.held(r.pa, "rain key"); n != 2 {
		t.Errorf("Anna holds %d rain keys, want 2 (kept)", n)
	}
	if !hasMsg(got, "chat:essence of rain: your rain key turns in the light, and it takes you to the first isle of rain. The key stays with you.") {
		t.Errorf("the kept key's words: %q", got)
	}
	if s, _ := r.step(r.pa, 101301); s != 3 {
		t.Errorf("the show step: at %d, want 3", s)
	}
	// with no quest at all, the key alone, kept
	r.by("main")
	r.talk(r.anna, r.npcs["main"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") || r.held(r.pa, "rain key") != 2 {
		t.Errorf("no quest: %q, %d keys left", got, r.held(r.pa, "rain key"))
	}
}

// Granavik's portal (petition 1612) takes a Rain Key 3 to the fourth isle and
// does the chain's step at the third isle's essence; another isle's key does
// nothing there.
func TestGranaviksPortalTakesARainKey3(t *testing.T) {
	r := newSkyRig(t)
	r.on(r.pa, 101303, 5)
	r.own(r.pa, "Rain Key 2", 1)
	r.by("portal")
	r.talk(r.anna, r.npcs["portal"])
	if got := r.msgs(r.anna); !hasMsg(got, "box:The Rain 3 Portal wants a Key of Torrents before it will take you on.") || hasMsg(got, "teleport") {
		t.Fatalf("the wrong key: %q", got)
	}
	r.own(r.pa, "Rain Key 3", 20)
	r.talk(r.anna, r.npcs["portal"])
	got := r.msgs(r.anna)
	if !hasMsg(got, "teleport") || r.pa.X != 4242.0 || r.pa.Z != 4305.3 {
		t.Fatalf("the fourth isle: %q at (%.1f, %.1f)", got, r.pa.X, r.pa.Z)
	}
	if r.held(r.pa, "Rain Key 3") != 20 || r.held(r.pa, "Rain Key 2") != 1 {
		t.Errorf("keys: %d Rain Key 3, %d Rain Key 2", r.held(r.pa, "Rain Key 3"), r.held(r.pa, "Rain Key 2"))
	}
	if s, _ := r.step(r.pa, 101303); s != 6 {
		t.Errorf("the essence's step: %d, want 6", s)
	}
}

// Petition 2451: the cave's way out stands where the black gem drops; a player
// of the chain who has yet to bring it to the hut (step 4) is taken back out,
// the group by it along, and keeps the key, the step waiting for him there
// (since the owner's board answer of 2026-12-01, to the isle's arrival, not the
// hut); once it is done the portal takes the key on to the fourth isle. The
// portal's old name, as a restart that keeps the sessions may carry one over.
func TestGranaviksPortalTakesTheGemBackOut(t *testing.T) {
	r := newSkyRig(t)
	r.group()
	r.on(r.pa, 101303, 4)
	r.own(r.pa, "Rain Key 3", 20)
	r.by("portal")
	r.talk(r.anna, r.npcs["portal"])
	got := r.msgs(r.anna)
	if !hasMsg(got, `chat:Rain 3 Portal: the light takes you back to the third isle of rain: "The Necrologist of Rain" is not done there yet. Your key stays with you.`) ||
		!hasMsg(got, "teleport") {
		t.Fatalf("the way back: %q", got)
	}
	if r.pa.X != 4397.54 || r.pa.Y != 110.80 || r.pa.Z != 4559.93 {
		t.Errorf("Anna landed at (%.2f, %.2f, %.2f)", r.pa.X, r.pa.Y, r.pa.Z)
	}
	if n := r.held(r.pa, "Rain Key 3"); n != 20 {
		t.Errorf("Anna holds %d keys, want all 20", n)
	}
	if s, _ := r.step(r.pa, 101303); s != 4 {
		t.Errorf("Anna's step: %d, want 4 still", s)
	}
	if cora := r.msgs(r.cora); !hasMsg(cora, "chat:Rain 3 Portal takes the group to the third isle of rain.") || r.pc.Z != r.pa.Z {
		t.Errorf("Cora was not taken along: %q", cora)
	}

	r.on(r.pa, 101303, 5)
	forgetQuestChar(r.pa)
	r.by("portal")
	r.talk(r.anna, r.npcs["portal"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") || r.pa.X != 4242.0 || r.held(r.pa, "Rain Key 3") != 20 {
		t.Errorf("at step 5: %q at (%.1f, %.1f), %d keys", got, r.pa.X, r.pa.Z, r.held(r.pa, "Rain Key 3"))
	}
}

// A quest step at an essence that no passage does goes as its quest has it,
// key or none; an essence of a passage's name where none stands, with no trip
// of its own, is dim.
func TestAnEssencesOtherBusiness(t *testing.T) {
	r := newSkyRig(t)
	r.on(r.pa, 900001, 1)
	r.own(r.pa, "Rain Key 2", 1)
	r.by("rain2")
	r.talk(r.anna, r.npcs["rain2"])
	got := r.msgs(r.anna)
	if hasMsg(got, "teleport") || r.held(r.pa, "Rain Key 2") != 1 {
		t.Errorf("another quest's step took the passage: %q", got)
	}
	if s, _ := r.step(r.pa, 900001); s != 2 {
		t.Errorf("its step: %d, want 2", s)
	}
	r.by("stray")
	r.talk(r.anna, r.npcs["stray"])
	if got := r.msgs(r.anna); !hasMsg(got, "box:The essence of day is dim: it takes no one from here.") || hasMsg(got, "teleport") {
		t.Errorf("a stray essence: %q", got)
	}
}

// Petition 2434 and a GM's board entry 1758: Madam
// Watrya's isle, where the sun key lands, has an essence of day of its own
// that takes anyone, keyless, and the group by it, to the brightstar fairies'
// isle (Day Chain 1); a stray essence of day is still dim.
func TestWatryasEssenceOfDayTakesAnyoneOn(t *testing.T) {
	r := newSkyRig(t)
	r.group()
	r.essence("watrya", "essence of day", 5656.6, 280.9, 5107.4)
	r.by("watrya")
	r.talk(r.anna, r.npcs["watrya"])
	got := r.msgs(r.anna)
	if !hasMsg(got, "chat:essence of day: the light takes you to the first isle of day.") || !hasMsg(got, "teleport") {
		t.Fatalf("no key needed: %q", got)
	}
	if r.pa.World != 4 || r.pa.X != 5597.0 || r.pa.Y != 235.06 || r.pa.Z != 5330.0 {
		t.Errorf("Anna landed at world %d (%.2f, %.2f, %.2f)", r.pa.World, r.pa.X, r.pa.Y, r.pa.Z)
	}
	cora := r.msgs(r.cora)
	if !hasMsg(cora, "teleport") || r.pc.X != r.pa.X || r.pc.Z != r.pa.Z {
		t.Errorf("Cora was not taken along: %q at (%.1f, %.1f)", cora, r.pc.X, r.pc.Z)
	}
	if eventKey("") {
		t.Errorf("an item with no name counts as an event key")
	}
	r.by("stray")
	r.talk(r.anna, r.npcs["stray"])
	if got := r.msgs(r.anna); !hasMsg(got, "box:The essence of day is dim: it takes no one from here.") {
		t.Errorf("a stray essence: %q", got)
	}
}

// Every passage lands in world 4 on a spot a passage of the same chain does
// not stand on, takes a key with a name, and each essence spot is one of a
// kind; the steps they do are each one passage's or the portal's twin.
func TestThePassagesTable(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range skyPasses {
		if p.At.World != 4 || p.Key == "" && len(p.Steps) > 0 || p.To == "" {
			t.Errorf("%s at (%.0f, %.0f): %+v", p.NPC, p.X, p.Z, p)
		}
		k := fmt.Sprintf("%s@%.0f,%.0f", strings.ToLower(p.NPC), p.X, p.Z)
		if seen[k] {
			t.Errorf("two passages at %s", k)
		}
		seen[k] = true
		if _, err := ValidateTeleport(p.At.X, p.At.Y, p.At.Z, p.At.World); err != nil {
			t.Errorf("%s's landing: %v", k, err)
		}
	}
	if len(skyPassSteps()) != 23 {
		t.Errorf("%d steps, want the 23 the tool takes the teleports off", len(skyPassSteps()))
	}
}

// Petitions 2077-2079: the main isle's essence of snow
// takes the snow key the Mark of the Majestic gives and sends the giver and
// the group by it to the first isle of snow, where he stood; the first isle's
// own essence, beside the landing, has no passage and is dim.
func TestTheMainIslesSnowEssenceTakesTheSnowKey(t *testing.T) {
	r := newSkyRig(t)
	res, err := r.db.Exec(`INSERT INTO itempattern
		(itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype, weapondamage, unk5, levelreq, maxstack,
		 maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (0, 0, -441710123, 0, -1, 0, 1, 1, 0, 0, 0, 0, 0, 999, 0, 50, 0, 0, 0, 0, 0, 0, 'snow key', '', 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	r.keys["snow key"] = int(id)
	r.essence("snow", "essence of snow", 4888.59, 274.32, 5858.41)
	r.essence("snow1", "essence of snow", 5682.43, 553.75, 6412.11)
	r.group()
	r.by("snow")
	r.talk(r.anna, r.npcs["snow"])
	if got := r.msgs(r.anna); !hasMsg(got, "box:The essence of snow wants a snow key before it will take you on.") || hasMsg(got, "teleport") {
		t.Fatalf("no key: %q", got)
	}
	r.own(r.pa, "snow key", 1)
	r.talk(r.anna, r.npcs["snow"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") || r.pa.X != 5682.72 || r.pa.Z != 6418.1 {
		t.Fatalf("the first isle of snow: %q at (%.1f, %.1f)", got, r.pa.X, r.pa.Z)
	}
	if r.held(r.pa, "snow key") != 1 {
		t.Errorf("the snow key was taken (the main isle's keys are kept: Heirloom petition 3563)")
	}
	if r.pc.X != 5682.72 || r.pc.Z != 6418.1 {
		t.Errorf("Cora, grouped by the essence, at (%.1f, %.1f)", r.pc.X, r.pc.Z)
	}
	r.own(r.pa, "snow key", 1)
	r.by("snow1")
	r.talk(r.anna, r.npcs["snow1"])
	if got := r.msgs(r.anna); !hasMsg(got, "box:The essence of snow is dim: it takes no one from here.") || hasMsg(got, "teleport") {
		t.Errorf("the first isle's essence: %q", got)
	}
	if r.held(r.pa, "snow key") != 2 {
		t.Errorf("the first isle's essence took a key")
	}
}

// The owner, 2026-11-15 ("the plane of sky key vendor should just show the
// keys in the shop menu not the menu prompts"): with the chain's first step
// at the main isle's essence (Liztin's tunar step gone, the quest given by
// the essence), a key bought from her shop takes the chain up there and does
// its step: one key taken, the giver and a grouped member holding its own key
// both on the kill step after; Liztin offers nothing; one below the chain's
// level is sent on by the key alone; a finished run is taken up again.
func TestTheMainIslesEssenceTakesUpTheChain(t *testing.T) {
	r := newSkyRig(t)
	for _, q := range []string{
		`DELETE FROM queststeps WHERE questid = 101301 AND step = 1`,
		`UPDATE quests SET giver = 'essence of rain', repeatable = 1 WHERE questid = 101301`,
	} {
		if _, err := r.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := Quests().Reload(); err != nil {
		t.Fatal(err)
	}
	r.essence("liztin", "Liztin Misseliania", 4600, 244.7, 5700)
	if Quests().AtWindow(r.anna, r.pa, r.npcs["liztin"]) {
		t.Errorf("Liztin's window answered with a quest")
	}
	r.group()
	r.own(r.pa, "rain key", 2)
	r.own(r.pc, "rain key", 1)
	r.by("main")
	r.talk(r.anna, r.npcs["main"])
	got := r.msgs(r.anna)
	if !hasMsg(got, "teleport") || r.pa.X != 4225.0 || r.pa.Z != 5500.0 {
		t.Fatalf("the first isle: %q at (%.1f, %.1f)", got, r.pa.X, r.pa.Z)
	}
	if s, d := r.step(r.pa, 101301); s != 3 || d != 0 {
		t.Errorf("Anna's chain: step %d done %d, want 3", s, d)
	}
	if n := r.held(r.pa, "rain key"); n != 2 {
		t.Errorf("Anna holds %d rain keys, want 2 (kept)", n)
	}
	// carried by the passage, Cora's own chain taken up and its show step done
	// with her own key, kept (each player's own steps: skygroup.go)
	if s, _ := r.step(r.pc, 101301); s != 3 || r.held(r.pc, "rain key") != 1 {
		t.Errorf("Cora's chain: step %d, %d keys, want 3 and her own key kept", s, r.held(r.pc, "rain key"))
	}
	if r.pc.X != r.pa.X || r.pc.Z != r.pa.Z {
		t.Errorf("Cora was not taken along")
	}

	// below level 50: the key alone
	r.pa.Level = 40
	if _, err := r.db.Exec(`DELETE FROM charquests WHERE serverid = ?`, r.pa.CharServerID); err != nil {
		t.Fatal(err)
	}
	forgetQuestChar(r.pa)
	r.gw.GroupLeave(r.anna)
	r.by("main")
	r.talk(r.anna, r.npcs["main"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") || r.held(r.pa, "rain key") != 2 {
		t.Errorf("below the level: %q, %d keys", got, r.held(r.pa, "rain key"))
	}
	if s, _ := r.step(r.pa, 101301); s != -1 {
		t.Errorf("below the level the chain was taken: step %d", s)
	}

	// a finished run, taken up again
	r.pa.Level = 60
	if _, err := r.db.Exec(`INSERT OR REPLACE INTO charquests (serverid, questid, step, done) VALUES (?, 101301, 0, 1)`, r.pa.CharServerID); err != nil {
		t.Fatal(err)
	}
	forgetQuestChar(r.pa)
	r.own(r.pa, "rain key", 1)
	r.by("main")
	r.talk(r.anna, r.npcs["main"])
	if s, d := r.step(r.pa, 101301); s != 3 || d != 1 {
		t.Errorf("the chain again: step %d done %d, want 3 done 1", s, d)
	}
}

// forgetQuestChar has the engine read the character's quests again (a row
// written behind its back).
func forgetQuestChar(p *entity.Player) {
	q := Quests()
	q.mu.Lock()
	delete(q.chars, p.CharServerID)
	q.mu.Unlock()
}

// Cucumber, 2026-11-26: a finished chain taken up again at the main isle's
// essence, its later isles crossed with keys kept from the run before, is
// brought up to each passage's step (it sat at its first kill step, the
// bishops' kills "told what comes first"); a first run crossing with a key it
// was handed is not moved past the isles it has not walked.
func TestAChainAgainCrossesWithKeptKeys(t *testing.T) {
	r := newSkyRig(t)
	if _, err := r.db.Exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (101302, 1, 'kill', 'ancient peasant', 'Kill the peasants.')`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT OR REPLACE INTO charquests (serverid, questid, step, done, slot) VALUES (?, 101302, 1, 1, 2)`, r.pa.CharServerID); err != nil {
		t.Fatal(err)
	}
	r.on(r.pc, 101302, 1)
	r.own(r.pa, "Rain Key 2", 1)
	r.own(r.pc, "Rain Key 2", 1)
	r.by("rain2")
	r.talk(r.anna, r.npcs["rain2"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") {
		t.Fatalf("no passage: %q", got)
	}
	if s, d := r.step(r.pa, 101302); s != 6 || d != 1 {
		t.Errorf("the run again: step %d done %d, want 6 done 1", s, d)
	}
	// a first run that has not seen Sterie through the maze and told Trixie is
	// not taken on (Heirloom petition 3588), its key kept
	r.by("rain2")
	r.talk(r.cora, r.npcs["rain2"])
	if got := r.msgs(r.cora); hasMsg(got, "teleport") || !hasMsg(got, "box:The essence of rain stays dark to you: see Sterie Glitterlight safely back through the maze, then speak with Trixie Longwings.") {
		t.Fatalf("a first run at the second isle's essence: %q", got)
	}
	if s, d := r.step(r.pc, 101302); s != 1 || d != 0 {
		t.Errorf("a first run: step %d done %d, want 1 done 0", s, d)
	}
}

// Heirloom petition 3562: the first isle of rain's essence takes no one, a
// Rain Key 1 held or not, until Artiokanis has died to the player (or its kill
// group); then the key takes the player on, and two hours after the kill it
// waits on him again.
func TestTheFirstIsleOfRainWaitsOnArtiokanis(t *testing.T) {
	r := newSkyRig(t)
	res, err := r.db.Exec(`INSERT INTO itempattern
		(itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype, weapondamage, unk5, levelreq, maxstack,
		 maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (0, 0, 1342617881, 0, -1, 0, 1, 1, 0, 0, 0, 0, 0, 99, 0, 50, 0, 0, 0, 0, 0, 1, 'Rain Key 1', '', 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	r.keys["Rain Key 1"] = int(id)
	r.essence("rain1", "essence of rain", 4222.7, 229.2, 5714.6)
	r.own(r.pa, "Rain Key 1", 2)
	r.by("rain1")

	r.talk(r.anna, r.npcs["rain1"])
	got := r.msgs(r.anna)
	if !hasMsg(got, "box:The essence of rain will not take you on while Artiokanis still guards this isle.") || hasMsg(got, "teleport") {
		t.Fatalf("Artiokanis alive, a key held: %q", got)
	}
	if n := r.held(r.pa, "Rain Key 1"); n != 2 {
		t.Errorf("a key was taken while he lived: %d left", n)
	}

	// another creature's death opens nothing; Artiokanis's to Anna does
	noteSkyBossKill(entity.KillCredit{NPCName: "flesh fiend", Died: time.Now(), Players: []entity.KillPlayer{{ServerID: r.pa.CharServerID}}})
	r.talk(r.anna, r.npcs["rain1"])
	if got := r.msgs(r.anna); hasMsg(got, "teleport") {
		t.Fatalf("a flesh fiend's death opened it: %q", got)
	}
	noteSkyBossKill(entity.KillCredit{NPCName: "Artiokanis", Died: time.Now(), Players: []entity.KillPlayer{{ServerID: r.pa.CharServerID}}})
	r.talk(r.anna, r.npcs["rain1"])
	got = r.msgs(r.anna)
	if !hasMsg(got, "chat:essence of rain: your Rain Key 1 turns in the light, and it takes you to the second isle of rain. The key stays with you.") || !hasMsg(got, "teleport") {
		t.Fatalf("Artiokanis dead, the key held: %q", got)
	}
	if n := r.held(r.pa, "Rain Key 1"); n != 2 {
		t.Errorf("Anna holds %d keys, want 2 (kept)", n)
	}

	// a kill older than the window opens nothing
	noteSkyBossKill(entity.KillCredit{NPCName: "Artiokanis", Died: time.Now().Add(-skyBossWithin - time.Minute), Players: []entity.KillPlayer{{ServerID: r.pa.CharServerID}}})
	r.by("rain1")
	r.talk(r.anna, r.npcs["rain1"])
	if got := r.msgs(r.anna); !hasMsg(got, "box:The essence of rain will not take you on while Artiokanis still guards this isle.") {
		t.Fatalf("a kill past the window: %q", got)
	}
}

// Heirloom petition 3564: the rain isles' keys are named for their isles'
// shards (the second isle's Kaglanor drops the Shard of Mists and the Key of
// Mists); a key still under its old name is taken as well.
func TestTheRainKeysGoByTheirShardsNames(t *testing.T) {
	r := newSkyRig(t)
	res, err := r.db.Exec(`INSERT INTO itempattern
		(itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype, weapondamage, unk5, levelreq, maxstack,
		 maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (0, 0, 1342617881, 0, -1, 0, 1, 1, 0, 0, 0, 0, 0, 99, 0, 50, 0, 0, 0, 0, 0, 1, 'Key of Mists', '', 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	r.keys["Key of Mists"] = int(id)
	if !eventKey("Key of Mists") || !eventKey("Rain Key 2") {
		t.Errorf("the key's names are not event keys")
	}
	r.own(r.pa, "Key of Mists", 2)
	r.on(r.pa, 101302, 5)
	r.by("rain2")
	r.talk(r.anna, r.npcs["rain2"])
	got := r.msgs(r.anna)
	if !hasMsg(got, "chat:essence of rain: your Key of Mists turns in the light, and it takes you to the third isle of rain. The key stays with you.") || !hasMsg(got, "teleport") {
		t.Fatalf("the Key of Mists: %q", got)
	}
	if n := r.held(r.pa, "Key of Mists"); n != 2 {
		t.Errorf("Anna holds %d Keys of Mists, want 2 (kept)", n)
	}
}
