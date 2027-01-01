package handlers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

func spotAt(id int, name string, world uint8, x, z float32) entity.NPCSpot {
	return entity.NPCSpot{ID: entity.EntityID(id), World: world, X: x, Z: z, Name: name}
}

// A name's spawns within huntCampLink of one another are one camp (linked, so a
// line of them is too), marked at the spawn nearest its middle; the biggest
// first; another world's spawns are never in a camp with these.
func TestCampsOfLinkSpawns(t *testing.T) {
	spots := []entity.NPCSpot{
		spotAt(1, "rat", 0, 0, 0), spotAt(2, "rat", 0, 100, 0), spotAt(3, "rat", 0, 200, 0), // a line: one camp
		spotAt(4, "rat", 0, 1000, 0), // alone
		spotAt(5, "rat", 2, 50, 0),   // another world
	}
	camps := campsOf(spots)
	if len(camps) != 3 || camps[0].n != 3 || camps[0].at.ID != 2 {
		t.Fatalf("camps %+v: want the line of three first, marked at its middle (2)", camps)
	}
	if camps[1].n != 1 || camps[2].n != 1 {
		t.Errorf("the lone one and the other world's: %+v", camps[1:])
	}
}

// A kill or loot step's mark is its creatures' nearest camp, not a stray nearer
// the player; every name the step counts makes the camps together; the world's
// biggest counts where none has huntCampFew; none in the player's world: the
// biggest elsewhere.
func TestHuntMarkIsTheCamp(t *testing.T) {
	q := &QuestEngine{}
	spots := map[string][]entity.NPCSpot{
		"orc pawn":  {spotAt(1, "orc pawn", 0, 10, 0), spotAt(2, "orc pawn", 0, 900, 0), spotAt(3, "orc pawn", 0, 960, 40)},
		"orc scout": {spotAt(4, "orc scout", 0, 930, 80), spotAt(5, "orc scout", 0, 3000, 0)},
		"gharial":   {spotAt(6, "gharial", 2, 0, 0), spotAt(7, "gharial", 2, 50, 0), spotAt(8, "gharial", 2, 5000, 0)},
	}
	st := &database.QuestStep{Kind: database.StepKill, Target: "orc pawn", Also: []string{"orc scout"}}
	kind, at := q.stepSpotsLocked(spots, st, 0, 0, 0, 0)
	if kind != markHunt || len(at) != 1 || at[0].World != 0 || at[0].X < 890 {
		t.Errorf("the pawns' and scouts' camp at 900-960, not the stray pawn at 10: %v", at)
	}
	// the control: only strays in the world: the nearest of them
	lone := &database.QuestStep{Kind: database.StepLoot, Target: "orc scout"}
	if _, at := q.stepSpotsLocked(spots, lone, 0, 0, 2900, 0); len(at) != 2 || at[0].ID != 5 {
		t.Errorf("only lone scouts: the nearest first: %v", at)
	}
	// none in the player's world: the biggest camp of another
	far := &database.QuestStep{Kind: database.StepKill, Target: "gharial"}
	if _, at := q.stepSpotsLocked(spots, far, 0, 0, 0, 0); len(at) != 1 || at[0].World != 2 || at[0].X > 100 {
		t.Errorf("gharials in world 2 only: their camp there: %v", at)
	}
	// a pinned spawn is marked
	pin := &database.QuestStep{Kind: database.StepKill, Target: "orc pawn", NPCID: 1}
	if _, at := q.stepSpotsLocked(spots, pin, 0, 0, 0, 0); len(at) != 1 || at[0].ID != 1 {
		t.Errorf("the pinned pawn: %v", at)
	}
}

// A talk, show or give step's mark is its NPC where one stands, before the
// spawn-only original of the name; a pinned spawn alone; the originals where
// none stands (the step's spawns come again by them).
func TestStepMarkPrefersStanding(t *testing.T) {
	q := &QuestEngine{}
	orig := spotAt(1, "Jarek", 0, 10, 0)
	orig.SpawnOnly = true
	spots := map[string][]entity.NPCSpot{
		"jarek": {orig, spotAt(2, "Jarek", 0, 500, 0)},
		"nox":   {orig},
		"armis": {spotAt(3, "Armis", 0, 0, 0), spotAt(4, "Armis", 0, 800, 0)},
	}
	st := &database.QuestStep{Kind: database.StepTalk, Target: "Jarek"}
	if _, at := q.stepSpotsLocked(spots, st, 0, 0, 0, 0); len(at) != 1 || at[0].ID != 2 {
		t.Errorf("the standing Jarek, not the original nearer: %v", at)
	}
	only := &database.QuestStep{Kind: database.StepTalk, Target: "nox"}
	if _, at := q.stepSpotsLocked(spots, only, 0, 0, 0, 0); len(at) != 1 || at[0].ID != 1 {
		t.Errorf("an original alone: it: %v", at)
	}
	pin := &database.QuestStep{Kind: database.StepGive, Target: "Armis", NPCID: 4}
	if _, at := q.stepSpotsLocked(spots, pin, 0, 0, 0, 0); len(at) != 1 || at[0].ID != 4 {
		t.Errorf("the pinned Armis: %v", at)
	}
	reach := &database.QuestStep{Kind: database.StepReach, World: 2, X: 5, Z: 6, Journal: "the cave"}
	if _, at := q.stepSpotsLocked(spots, reach, 0, 0, 0, 0); len(at) != 1 || at[0].World != 2 || at[0].X != 5 || at[0].Z != 6 {
		t.Errorf("a reach step's place: %v", at)
	}
}

// A step in another world: the way there is the nearest travel NPC of the
// player's world whose trips lead there in the fewest (wayRoutes: Freeport's
// Dockmaster Yarnning to Arcadin, where Dockmaster Killeron stands, in Odus);
// none where no trip leads.
func TestWayToAnotherWorld(t *testing.T) {
	q := &QuestEngine{}
	spots := map[string][]entity.NPCSpot{
		"dockmaster yarnning": {spotAt(1, "Dockmaster Yarnning", 0, 1000, 1000)},
		"dockmaster killeron": {spotAt(2, "Dockmaster Killeron", 2, 50, 50)},
		"dockmaster bibbin":   {spotAt(3, "Dockmaster Bibbin", 2, 70, 70)},
	}
	h, ok := q.wayToLocked(spots, wayNode{world: 0}, wayNode{world: 2}, 0, 0, nil)
	if !ok || h.from.ID != 1 || h.to != 2 {
		t.Fatalf("Freeport's dockmaster to Odus: %+v %v", h, ok)
	}
	if got := wayLine(h, ""); got != "Travel with Dockmaster Yarnning to Arcadin" {
		t.Errorf("its line %q", got)
	}
	if _, ok := q.wayToLocked(spots, wayNode{world: 0}, wayNode{world: 9}, 0, 0, nil); ok {
		t.Errorf("no trip to world 9: no way")
	}
	if _, ok := q.wayToLocked(spots, wayNode{world: 0}, wayNode{world: 0}, 0, 0, nil); ok {
		t.Errorf("the player's own world: no way")
	}
}

// A step in another world shows its mark there and, in the player's world, a
// "?" at the travel NPC whose trip leads there, saying the trip; the control:
// once the player stands in that world, no way mark.
func TestQuestMarksTheWayToAnotherWorld(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Dockmaster Yarnning", SpawnX: 25500, SpawnY: 54.1, SpawnZ: 15700})
	f.tw.add(3, &entity.NPC{ServerID: 703, Name: "Dockmaster Killeron", SpawnX: 5000, SpawnY: 54.1, SpawnZ: 5000})
	f.tw.w.NPCs[703].World = 2
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel) VALUES (20051, 'Over the sea', 1, 'Malsis', 1, 10)`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, world, x, y, z, radius, journal) VALUES
		(20051, 1, 'reach', '', 2, 6000, 50, 6000, 40, 'Find the shrine in Odus.')`)
	f.reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 20051, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	f.qe.SetMarkers(f.tw.s, f.tw.p, true)
	marks, _ := sentMarks(t, f.tw.s)
	var there, way *questMark
	for i := range marks {
		m := &marks[i]
		switch {
		case m.kind == markStep && m.world == 2:
			there = m
		case m.kind == markStep && m.world == 0:
			way = m
		}
	}
	if there == nil || there.x != 6000 || there.z != 6000 {
		t.Fatalf("the shrine's mark in Odus: %+v", marks)
	}
	if way == nil || way.npc != "Dockmaster Yarnning" || way.x != 25500 || len(way.quests) != 1 ||
		way.quests[0].line != "Find the shrine in Odus." || !strings.HasPrefix(way.quests[0].detail, "Travel with Dockmaster Yarnning to ") {
		t.Fatalf("the way mark at Freeport's dockmaster: %+v", way)
	}
	f.qe.SetMarkers(f.tw.s, f.tw.p, false)

	// in Odus: the shrine alone
	f.tw.p.World, f.tw.p.X, f.tw.p.Z = 2, 5000, 5000
	f.qe.SetMarkers(f.tw.s, f.tw.p, true)
	marks, _ = sentMarks(t, f.tw.s)
	for _, m := range marks {
		if m.kind == markStep && m.world == 0 {
			t.Fatalf("a way mark in Odus itself: %+v", marks)
		}
	}
}

// Creatures scattered in ones and twos are marked where the only proper camp
// stands far off (Freeport's level 3 "Further Training", 2026-12-22: the lone
// pawns outside the north gate had no mark, the four scouts 11,000 away had
// it), wherever the player stands; a stray by a proper camp is passed over
// still, just inside huntCampFar and not just outside it.
func TestHuntMarkScatteredFarFromTheCamp(t *testing.T) {
	q := &QuestEngine{}
	spots := map[string][]entity.NPCSpot{
		"orc pawn": {spotAt(621, "orc pawn", 0, 25315, 15280), spotAt(116469, "orc pawn", 0, 25097, 14909), spotAt(116471, "orc pawn", 0, 25656, 14878)},
		"orc scout": {spotAt(101762, "orc scout", 0, 17810, 7302), spotAt(101753, "orc scout", 0, 17941, 7167), spotAt(101760, "orc scout", 0, 17849, 7220),
			spotAt(101757, "orc scout", 0, 17860, 7108), spotAt(9, "orc scout", 0, 18900, 7200)},
	}
	st := &database.QuestStep{Kind: database.StepLoot, Target: "orc pawn", Also: []string{"orc scout"}}
	kind, at := q.stepSpotsLocked(spots, st, 0, 0, 25464, 15529)
	if kind != markHunt || len(at) != 2 || at[0].ID != 621 || at[1].Z < 14000 {
		t.Errorf("from Freeport: %v, want the pawns by the north gate, 621 first", at)
	}
	// by the camp: it, never the stray scout 1,000 from it nearer the player
	if _, at := q.stepSpotsLocked(spots, st, 0, 0, 18950, 7200); len(at) == 0 || at[0].X > 18000 {
		t.Errorf("by the scouts: %v, want their camp, not the stray (9)", at)
	}

	// the edge: strays each side of huntCampFar from a camp of three
	edge := []entity.NPCSpot{spotAt(1, "rat", 0, -50, 0), spotAt(2, "rat", 0, 0, 0), spotAt(3, "rat", 0, 50, 0),
		spotAt(4, "rat", 0, huntCampFar, 0), spotAt(5, "rat", 0, -huntCampFar-1, 0),
		spotAt(6, "rat", 2, 10, 0)} // alone in its world: that world's biggest
	for _, c := range campsOf(edge) {
		if want := c.at.ID != 4; c.counts != want {
			t.Errorf("camp at spawn %d (%d of them): counts %v, want %v", c.at.ID, c.n, c.counts, want)
		}
	}
}

// A hunt step with a place of its own marks the creatures' camps near it, of
// any size, before a bigger camp far off (petition 5104: Collonridge
// Cemetery's scattered widows, not Sslathis's six); with none near the place,
// the camps as before.
func TestHuntMarkAtTheStepsPlace(t *testing.T) {
	q := &QuestEngine{}
	spots := map[string][]entity.NPCSpot{"giant widow": {
		spotAt(1, "giant widow", 0, 22500, 29500), spotAt(2, "giant widow", 0, 22550, 29520), spotAt(3, "giant widow", 0, 22520, 29560),
		spotAt(4, "giant widow", 0, 22600, 29600), spotAt(5, "giant widow", 0, 22480, 29450), spotAt(6, "giant widow", 0, 22530, 29530),
		spotAt(7, "giant widow", 0, 23404, 9092), spotAt(8, "giant widow", 0, 22900, 9500),
	}}
	st := &database.QuestStep{Kind: database.StepLoot, Target: "giant widow", World: 0, X: 23100, Z: 9300}
	_, at := q.stepSpotsLocked(spots, st, 0, 0, 25000, 8800)
	if len(at) == 0 || at[0].Z > 10000 {
		t.Fatalf("the cemetery's widows, by the step's place: %v", at)
	}
	for _, s := range at {
		if s.Z > 10000 {
			t.Errorf("a mark at Sslathis's camp: %v", at)
		}
	}
	// the control: no place on the step: from by the camp of six, it; from by
	// the cemetery, its scattered ones, 20,000 off any camp (huntCampFar)
	plain := &database.QuestStep{Kind: database.StepLoot, Target: "giant widow"}
	if _, at := q.stepSpotsLocked(spots, plain, 0, 0, 22500, 29000); len(at) == 0 || at[0].Z < 20000 {
		t.Errorf("no place, by the camp of six: %v", at)
	}
	if _, at := q.stepSpotsLocked(spots, plain, 0, 0, 25000, 8800); len(at) == 0 || at[0].Z > 10000 {
		t.Errorf("no place, by the cemetery: %v", at)
	}
}

// A step's marks go by world, never by a zone's name (Heirloom petition 3357:
// "it glitches my quests on the map", from the Homelands' East Toxxulia): a
// player in world 10, standing where Odus's (world 2) sirens camp, has the
// mark in world 2 at their camp, never a world 10 spot at those coordinates;
// the control: the same player in world 2 has it there too, and the nearest
// of two camps.
func TestStepMarksGoByWorldNotPlace(t *testing.T) {
	q := &QuestEngine{}
	spots := map[string][]entity.NPCSpot{"enchanting siren": {
		spotAt(1, "enchanting siren", 2, 6000, 4400), spotAt(2, "enchanting siren", 2, 6050, 4420), spotAt(3, "enchanting siren", 2, 6010, 4460),
		spotAt(4, "enchanting siren", 2, 9000, 4400), spotAt(5, "enchanting siren", 2, 9050, 4420), spotAt(6, "enchanting siren", 2, 9010, 4460),
	}}
	st := &database.QuestStep{Kind: database.StepLoot, Target: "enchanting siren"}
	_, at := q.stepSpotsLocked(spots, st, 0, 10, 6075, 4440)
	if len(at) != 1 || at[0].World != 2 {
		t.Fatalf("from world 10's East Toxxulia: %v, want one mark at a camp of world 2", at)
	}
	_, here := q.stepSpotsLocked(spots, st, 0, 2, 9000, 4400)
	if len(here) != 2 || here[0].World != 2 || here[0].X < 8000 {
		t.Errorf("the control, in world 2 by the eastern camp: %v, want both camps, the eastern first", here)
	}
}

// Two spawns of one name, a level 30 and a level 40 Deputy Sools: a giver
// whose own steps pin its name to one is marked there alone (petition 7152).
func TestGiverMarkFollowsItsPinnedSpawn(t *testing.T) {
	give := func(npcid int) database.QuestStep {
		return database.QuestStep{Kind: database.StepGive, Target: "Deputy Sools", NPCID: npcid}
	}
	sools := func(steps ...database.QuestStep) map[string][]*database.Quest {
		return map[string][]*database.Quest{"deputy sools": {{ID: 1, Giver: "Deputy Sools", Steps: steps}}}
	}
	both := []entity.NPCSpot{spotAt(101775, "Deputy Sools", 0, 9320, 6644), spotAt(102975, "Deputy Sools", 0, 7233, 10440)}
	if got := pinnedSpot(both, giverPinsOf(sools(give(101775), give(101775)))["deputy sools"]); len(got) != 1 || got[0].ID != 101775 {
		t.Errorf("pinned to the castle spawn: %v", got)
	}
	for name, givers := range map[string]map[string][]*database.Quest{
		"no pin": sools(give(0)), "two pins": sools(give(101775), give(102975)), "a pin not standing": sools(give(9)),
	} {
		if got := pinnedSpot(both, giverPinsOf(givers)["deputy sools"]); len(got) != 2 {
			t.Errorf("%s: %v, want both spawns", name, got)
		}
	}
}

// A hunt's place whose creature is down for long is passed over while another's
// stands, and a step that wants one of each place marks them all (petition
// 7501: quest 100905's agents, an hour apart each: with two notes in hand the
// map showed the two dead ones' places, and the third's never from Freeport).
func TestHuntMarksGoToWhatStands(t *testing.T) {
	now := time.Date(2026, 12, 27, 11, 33, 0, 0, time.UTC)
	const hour, minute = time.Hour, time.Minute
	agents := func(backs ...time.Duration) map[string][]entity.NPCSpot {
		at := []entity.NPCSpot{
			spotAt(122603, "Tarlin's agent", 0, 21107, 19030), // the Deathfist Citadel
			spotAt(122604, "Tarlin's agent", 0, 22924, 24048), // the Great Waste
			spotAt(122605, "Tarlin's agent", 0, 19179, 17080), // Ferran's Hope
		}
		for i := range at {
			at[i].Respawn = hour
		}
		for i, b := range backs {
			if b > 0 {
				at[i].Back = now.Add(b)
			}
		}
		return map[string][]entity.NPCSpot{"tarlin's agent": at}
	}
	note := func(n int) *database.QuestStep {
		return &database.QuestStep{Kind: database.StepLoot, Target: "Tarlin's agent", Count: n,
			Items: []database.ItemCount{{PatternID: 700892, Count: n}}}
	}
	quick := agents()
	for i := range quick["tarlin's agent"] {
		quick["tarlin's agent"][i].Respawn = minute
	}
	for _, c := range []struct {
		what  string
		spots map[string][]entity.NPCSpot
		st    *database.QuestStep
		want  []entity.EntityID // nearest first, from Freeport's docks
	}{
		{"three notes, all three standing: all marked", agents(), note(3), []entity.EntityID{122603, 122605, 122604}},
		{"two of them down for most of an hour: the third alone", agents(50*minute, 0, 58*minute), note(3), []entity.EntityID{122604}},
		{"one down: the two that stand", agents(0, 0, 58*minute), note(3), []entity.EntityID{122603, 122604}},
		{"all down: every place, to wait at", agents(hour, hour, hour), note(3), []entity.EntityID{122603, 122605, 122604}},
		{"back within minutes: as if they stood", agents(minute, 0, 4*minute), note(3), []entity.EntityID{122603, 122605, 122604}},
		{"three notes of agents back in a minute: the nearest two", quick, note(3), []entity.EntityID{122603, 122605}},
		{"one note is any agent's: the nearest two", agents(), note(1), []entity.EntityID{122603, 122605}},
		{"one note, the nearest down for long: the two others", agents(hour), note(1), []entity.EntityID{122605, 122604}},
	} {
		q := &QuestEngine{spotsAt: now}
		_, at := q.stepSpotsLocked(c.spots, c.st, 0, 0, 25278, 15723)
		var got []entity.EntityID
		for _, s := range at {
			got = append(got, s.ID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: marked %v, want %v", c.what, got, c.want)
		}
	}
	// a camp stays marked while one of it stands, and gives way when all are long down
	camp := func(backs ...time.Duration) map[string][]entity.NPCSpot {
		var at []entity.NPCSpot
		for i, b := range backs {
			s := spotAt(i+1, "sprite", 0, 100+float32(i)*20, 0)
			if b > 0 {
				s.Back = now.Add(b)
			}
			at = append(at, s)
		}
		for i := 10; i < 13; i++ {
			at = append(at, spotAt(i, "sprite", 0, 9000+float32(i)*20, 0))
		}
		return map[string][]entity.NPCSpot{"sprite": at}
	}
	kill := &database.QuestStep{Kind: database.StepKill, Target: "sprite", Count: 5}
	q := &QuestEngine{spotsAt: now}
	if _, at := q.stepSpotsLocked(camp(hour, 0, hour), kill, 0, 0, 0, 0); len(at) != 2 || at[0].X > 200 {
		t.Errorf("a camp with one standing: %v", at)
	}
	q = &QuestEngine{spotsAt: now}
	if _, at := q.stepSpotsLocked(camp(hour, hour, hour), kill, 0, 0, 0, 0); len(at) != 1 || at[0].X < 9000 {
		t.Errorf("a camp all down for an hour, another standing: %v", at)
	}
}

// A hunt's mark for a rare that placeholders come back as is at the
// placeholders, not at the rare's spawn-only originals (petition 100014); a
// name with originals alone is marked at them (a step's spawns come by them).
func TestHuntMarkAtPlaceholders(t *testing.T) {
	q := &QuestEngine{}
	original := func(id int, x, z float32) entity.NPCSpot {
		s := spotAt(id, "Emeraldine drake", 0, x, z)
		s.SpawnOnly = true
		return s
	}
	holder := func(id int, x, z float32) entity.NPCSpot {
		s := original(id, x, z)
		s.Placeholder = true
		return s
	}
	spots := map[string][]entity.NPCSpot{"emeraldine drake": {
		original(1, 9000, 8800), original(2, 8976, 8716), original(3, 9002, 8769),
		holder(4, 9031, 8403), holder(5, 9150, 9219), holder(6, 8993, 9028),
	}}
	st := &database.QuestStep{Kind: database.StepKill, Target: "Emeraldine drake", Count: 5}
	_, at := q.stepSpotsLocked(spots, st, 0, 0, 9009, 9009)
	if len(at) == 0 {
		t.Fatal("no mark")
	}
	for _, s := range at {
		if !s.Placeholder {
			t.Errorf("a hidden original marked: %+v", s)
		}
	}
	q = &QuestEngine{}
	only := map[string][]entity.NPCSpot{"emeraldine drake": {original(1, 9000, 8800), original(2, 8976, 8716)}}
	if _, at := q.stepSpotsLocked(only, st, 0, 0, 9009, 9009); len(at) == 0 {
		t.Error("originals alone: no mark at them")
	}
}
