package handlers

import (
	"math"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// openTrips opens a waysender's trips to anyone for the test: its fees and
// menus without a quest.
func openTrips(t *testing.T, npc string) {
	t.Helper()
	saved := wayRoutes[npc]
	t.Cleanup(func() { wayRoutes[npc] = saved })
	open := slices.Clone(saved)
	for i := range open {
		open[i].Errands = nil
	}
	wayRoutes[npc] = open
}

// errandFixture is the quest fixture with the eight waysenders and the
// coachmen their trips land by, by name, the player able to pay.
func errandFixture(t *testing.T) (*questFixture, map[string]uint32) {
	f := newQuestFixture(t)
	f.exec(`UPDATE quests SET enabled = 0 WHERE questid = 10010`)
	f.tw.p.Tunar = 1000
	f.tw.h.spend = func(_ *session.Session, p *entity.Player, n int) bool {
		if n > p.Tunar {
			return false
		}
		p.Tunar -= n
		return true
	}
	ids := map[string]uint32{}
	for i, n := range []string{"Waysender Ti`Thox", "Waysender Abodai", "Waysender Zapgit", "Waysender Glowbap",
		"Waysender Ilganis", "Waysender Windfoot", "Waysender Carowyn", "Waysender Naelarie",
		"Coachman Norial", "Coachman Doba", "Coachman Frender"} {
		ids[n] = f.tw.add(i+1, &entity.NPC{ServerID: entity.EntityID(7000 + i), Name: n,
			SpawnX: 25403 + float32(i), SpawnY: 54.1, SpawnZ: 15727})
	}
	return f, ids
}

// quest adds an enabled quest whose steps are talks to the targets.
func (f *questFixture) errandQuest(id int, targets ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (?, 'Errand', 1, 'Nobody Here')`, id)
	for i, n := range targets {
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (?, ?, 'talk', ?, 'Go.')`, id, i+1, n)
	}
	if err := f.qe.Reload(); err != nil {
		f.t.Fatal(err)
	}
}

func (f *questFixture) onStep(id, step int) {
	f.t.Helper()
	if _, err := f.qe.SetCharacterQuest(f.sid, id, QuestSetStep, step); err != nil {
		f.t.Fatal(err)
	}
	f.msgs()
}

// open is the places the waysender would send the player now.
func (f *questFixture) open(npc string) []string {
	dests, _, _ := wayDests(f.tw.w, f.tw.s, npc, f.tw.p)
	var out []string
	for _, d := range dests {
		out = append(out, d.Name)
	}
	return out
}

var starterWaysenders = []string{"Waysender Ti`Thox", "Waysender Abodai", "Waysender Zapgit", "Waysender Glowbap",
	"Waysender Ilganis", "Waysender Windfoot", "Waysender Carowyn", "Waysender Naelarie"}

// A starter town's waysender sends no one without a quest, and says so. The
// controls: Brindel, the Odus waysenders and the dockmasters have no errands.
func TestAStarterWaysenderSendsNoOneWithoutAQuest(t *testing.T) {
	f, ids := errandFixture(t)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	for _, n := range starterWaysenders {
		for _, r := range wayRoutes[n] {
			if len(r.Errands) == 0 {
				t.Errorf("%s's trip to %s is open to anyone", n, r.To)
			}
		}
		if got := f.open(n); len(got) != 0 {
			t.Errorf("%s sends a player with no quest to %q", n, got)
		}
		f.msgs()
		f.tw.talk(ids[n])
		if got := dialogueBoxes(f.tw.s); !slices.Equal(got, []string{noErrand}) {
			t.Errorf("%s said %q", n, got)
		}
		f.tw.pick(ids[n], 0)
		if _, _, _, moved := teleported(f.tw.s); moved {
			t.Errorf("%s sent a player with no quest", n)
		}
	}
	for n, rs := range wayRoutes {
		if slices.Contains(starterWaysenders, n) {
			continue
		}
		for _, r := range rs {
			if len(r.Errands) > 0 {
				t.Errorf("the control: %s's trip to %s has errands", n, r.To)
			}
		}
	}
}

// Every errand's trip opens on a step that seeks each of its names, and on
// no other: not another quest's step at the same name, not once finished.
func TestAnErrandOpensItsTrip(t *testing.T) {
	f, _ := errandFixture(t)
	type want struct {
		npc, to string
		quest   int
		at      string
	}
	var all []want
	names := map[int][]string{}
	for _, n := range starterWaysenders {
		for _, r := range wayRoutes[n] {
			for _, e := range r.Errands {
				for _, id := range e.Quests {
					for _, at := range e.At {
						all = append(all, want{n, r.To, id, at})
						if !slices.Contains(names[id], at) {
							names[id] = append(names[id], at)
						}
					}
				}
			}
		}
	}
	for id, at := range names {
		f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (?, 'Errand', 1, 'Nobody Here')`, id)
		for i, n := range append(at, "Someone Else") {
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (?, ?, 'talk', ?, 'Go.')`, id, i+1, n)
		}
	}
	f.errandQuest(9001, "Zale Earblower") // a quest that is no errand's
	for _, w := range all {
		f.onStep(w.quest, slices.Index(names[w.quest], w.at)+1)
		if got := f.open(w.npc); !slices.Contains(got, w.to) {
			t.Errorf("quest %d at %s: %s sends to %q, want %s", w.quest, w.at, w.npc, got, w.to)
		}
		f.onStep(w.quest, len(names[w.quest])+1)
		if got := f.open(w.npc); len(got) != 0 {
			t.Errorf("the control: quest %d elsewhere, %s sends to %q", w.quest, w.npc, got)
		}
		if _, err := f.qe.SetCharacterQuest(f.sid, w.quest, QuestComplete, 0); err != nil {
			t.Fatal(err)
		}
		if got := f.open(w.npc); len(got) != 0 {
			t.Errorf("quest %d finished: %s sends to %q", w.quest, w.npc, got)
		}
	}
	f.onStep(9001, 1)
	if got := f.open("Waysender Glowbap"); len(got) != 0 {
		t.Errorf("the control: another quest's step at Zale opens %q", got)
	}
}

// The Cadaver Gloves goes out by Glowbap and home by Abodai, 100 tunar each,
// each way open only on its own step: no going to and fro.
func TestTheCadaverGlovesRoundTrip(t *testing.T) {
	f, ids := errandFixture(t)
	f.errandQuest(100342, "Captain Ogof", "Grear Hosrottle")
	f.onStep(100342, 1)
	if got := f.open("Waysender Abodai"); len(got) != 0 {
		t.Fatalf("on the way out Abodai sends to %q", got)
	}
	go1 := func(npc, lands string, tunar int) {
		t.Helper()
		f.msgs()
		f.tw.talk(ids[npc])
		if got := optionBox(t, f.tw.s); !slices.Equal(got, []string{"Yes", "No"}) {
			t.Fatalf("%s offered %q", npc, got)
		}
		f.tw.s.Queue().GetPending()
		f.tw.pick(ids[npc], 0)
		lx, _, lz, _, _, _ := f.tw.w.SpawnOfNPC(lands)
		x, z, _, moved := teleported(f.tw.s)
		if !moved || math.Abs(math.Hypot(float64(x-lx), float64(z-lz))-bindReach) > 0.01 || f.tw.p.Tunar != tunar {
			t.Fatalf("%s: sent to (%.1f, %.1f) %v with %d tunar, want by %s with %d", npc, x, z, moved, f.tw.p.Tunar, lands, tunar)
		}
	}
	go1("Waysender Glowbap", "Waysender Abodai", 900)
	f.onStep(100342, 2)
	if got := f.open("Waysender Glowbap"); len(got) != 0 {
		t.Fatalf("on the way home Glowbap sends to %q", got)
	}
	go1("Waysender Abodai", "Waysender Glowbap", 800)
}

// Zapgit's Honjour trip waits for the farway gem's step to be done.
func TestHonjourCostsItsGem(t *testing.T) {
	f, _ := errandFixture(t)
	f.errandQuest(100170, "Waysender Zapgit", "Seer Crelga")
	f.onStep(100170, 1)
	if got := f.open("Waysender Zapgit"); len(got) != 0 {
		t.Fatalf("before the gem is given Zapgit sends to %q", got)
	}
	f.onStep(100170, 2)
	if got := f.open("Waysender Zapgit"); !slices.Equal(got, []string{"Honjour"}) {
		t.Fatalf("the control: with the gem given Zapgit sends to %q", got)
	}
}

// The map's way (questmarkspots.go) goes by a waysender only as it would
// send the player.
func TestTheWayGoesByAnErrand(t *testing.T) {
	f, _ := errandFixture(t)
	f.errandQuest(100312, "Zale Earblower", "Teka Harnswoof")
	hop := wayHop{from: entity.NPCSpot{Name: "Waysender Glowbap"}, name: "Rivervale"}
	allowed := func(h wayHop) bool {
		f.qe.mu.Lock()
		defer f.qe.mu.Unlock()
		return f.qe.wayAllowLocked(f.sid)(h)
	}
	if allowed(hop) {
		t.Error("the way goes by Glowbap for a player with no quest")
	}
	f.onStep(100312, 1)
	if !allowed(hop) {
		t.Error("the way does not go by Glowbap on a step at Zale")
	}
	if !allowed(wayHop{from: entity.NPCSpot{Name: "Waysender Mazaran"}, name: "Stone of Morathals"}) {
		t.Error("the control: a trip with no errands is no way")
	}
}

// A quest that is no errand's opens the trip to where its step is done. The
// controls: the way back, a step at an NPC or place by the waysender, a hunt for
// what lives elsewhere too, and a step far from the trip's end.
func TestAStepOpensTheTripToItsPlace(t *testing.T) {
	f := newQuestFixture(t)
	f.exec(`UPDATE quests SET enabled = 0 WHERE questid = 10010`)
	id := entity.EntityID(7100)
	stand := func(name string, x, z float32) entity.EntityID {
		id++
		f.tw.w.NPCs[id] = &entity.NPC{ServerID: id, Name: name, SpawnX: x, SpawnZ: z}
		return id
	}
	stand("Waysender Carowyn", 19248, 6532)
	stand("Coachman Doba", 15353, 9271)
	stand("Waysender Ti`Thox", 25028, 8913)
	stand("Waysender Abodai", 25405, 15781)
	stand("Waysender Zapgit", 25436, 31347)
	stand("Ullie Darktoe", 15200, 9000)
	stand("Zelthil J`Narus", 25100, 8700)
	stand("Far Hermit", 15353, 12000)
	stand("Two Homes", 15300, 9100)
	pinned := stand("Two Homes", 19200, 6500)
	stand("mine terror", 15400, 9000)
	stand("rat", 15400, 9000)
	stand("rat", 30000, 30000)
	f.errandQuest(9100, "Ullie Darktoe", "Zelthil J`Narus", "Far Hermit", "Two Homes", "mine terror", "rat", "Two Homes", "there", "here")
	f.exec(`UPDATE queststeps SET kind = 'kill' WHERE questid = 9100 AND step IN (5, 6)`)
	f.exec(`UPDATE queststeps SET npcid = ? WHERE questid = 9100 AND step = 7`, pinned-1)
	f.exec(`UPDATE queststeps SET kind = 'reach', x = 15300, z = 9200 WHERE questid = 9100 AND step = 8`)
	f.exec(`UPDATE queststeps SET kind = 'reach', x = 19200, z = 6500 WHERE questid = 9100 AND step = 9`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		step int
		npc  string
		want []string
	}{
		{1, "Waysender Carowyn", []string{"Moradhim"}},
		{1, "Waysender Abodai", nil},
		{2, "Waysender Abodai", []string{"Neriak"}},
		{2, "Waysender Ti`Thox", nil}, // the way back
		{2, "Waysender Zapgit", []string{"Neriak"}},
		{3, "Waysender Carowyn", nil}, // farther than townReach
		{4, "Waysender Carowyn", nil}, // one stands by Carowyn
		{5, "Waysender Carowyn", []string{"Moradhim"}},
		{6, "Waysender Carowyn", nil},                  // rats live elsewhere too
		{7, "Waysender Carowyn", []string{"Moradhim"}}, // the pinned one alone
		{8, "Waysender Carowyn", []string{"Moradhim"}},
		{9, "Waysender Carowyn", nil},
	} {
		f.onStep(9100, tt.step)
		if got := f.open(tt.npc); !slices.Equal(got, tt.want) {
			t.Errorf("step %d: %s sends to %q, want %q", tt.step, tt.npc, got, tt.want)
		}
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 9100, QuestComplete, 0); err != nil {
		t.Fatal(err)
	}
	if got := f.open("Waysender Carowyn"); len(got) != 0 {
		t.Errorf("finished: Carowyn sends to %q", got)
	}
}
