package handlers

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Every place's midnight is its own on its own clock, read off the time zone
// database, east to west with none out of turn.
func TestTheDropsAreEachPlacesMidnight(t *testing.T) {
	where := map[string]string{"New York": "America/New_York", "Chicago": "America/Chicago", "Denver": "America/Denver",
		"Los Angeles": "America/Los_Angeles", "Anchorage": "America/Anchorage", "Honolulu": "Pacific/Honolulu"}
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	for i, z := range newYearZones {
		_, d := newYearDrops(now)
		if d.Name != z.Name || d.Year != 2027 {
			t.Fatalf("drop %d is %s %d, want %s 2027", i, d.Name, d.Year, z.Name)
		}
		loc, err := time.LoadLocation(where[d.Name])
		if err != nil {
			t.Skipf("no time zone database here: %v", err)
		}
		if l := d.At.In(loc); l.Format("2006-01-02 15:04:05") != "2027-01-01 00:00:00" {
			t.Errorf("%s: %s there", d.Name, l)
		}
		now = d.At
		if last, _ := newYearDrops(now); last != d {
			t.Errorf("%s: at its midnight the last drop is %v", d.Name, last)
		}
	}
	if last, next := newYearDrops(now.Add(25 * time.Hour)); !last.At.IsZero() || next.Name != "New York" || next.Year != 2028 {
		t.Errorf("a day after the last: %v, %v", last, next)
	}
}

// inWorld puts the fixture's session in the World's own, in the game.
func inWorld(f *scribeFixture, w *entity.World) {
	w.SessionManager = session.NewManager()
	f.sess = w.SessionManager.CreateSession(testAddr(1), 1, 1, 1, 1, true)
	f.sess.SetECSEntity(f.player)
	f.sess.SetCharacterInWorld(true)
}

// Patched in and not yet turned on, nothing of it is said or sent, through a
// whole New Year's day: not a line, not the show, to a client that draws it.
func TestNothingIsSaidUntilTheSeasonIsOn(t *testing.T) {
	f, n := newYearRig(t)
	f.sess.SetParty(1)
	drain(f.sess)
	start := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	for now := start; now.Before(start.Add(26 * time.Hour)); now = now.Add(1900 * time.Millisecond) {
		n.Tick(now)
	}
	for _, m := range drain(f.sess) {
		if len(m) != 4 || m[2] != 1 || m[3] != 0 { // "there is no show"
			t.Fatalf("sent % x", m)
		}
	}
	if _, err := f.db.SetSeason("New Year", true, "test"); err != nil {
		t.Fatal(err)
	}
	n.Tick(start.Add(27 * time.Hour))
	if got := drain(f.sess); len(got) != 1 || len(got[0]) < 60 {
		t.Errorf("turned on: %d messages", len(got))
	}
	if _, err := f.db.SetSeason("New Year", false, "test"); err != nil {
		t.Fatal(err)
	}
	n.Tick(start.Add(27*time.Hour + 6*time.Second))
	if got := drain(f.sess); len(got) != 1 || len(got[0]) != 4 {
		t.Errorf("turned off: %d messages", len(got))
	}
}

func newYearRig(t *testing.T) (*scribeFixture, *NewYear) {
	f := newScribeFixture(t)
	w := f.potionWorld()
	inWorld(f, w)
	f.player.X, f.player.Z = 100, 200
	n := NewNewYear(f.db, w, w.SessionManager)
	if _, err := f.db.Exec(`INSERT INTO newyearshow (x, y, z, low, high, spots, signs) VALUES (100, 56, 200, 37, 78, '[[1,2,3]]', '[[4,5,6,180,30,8]]')`); err != nil {
		t.Fatal(err)
	}
	return f, n
}

// The countdown says each of its lines once, at its second, through ticks that
// come late or bunched; off with its season; none after a stop past midnight.
func TestTheCountdownIsSaidOnceEach(t *testing.T) {
	f, n := newYearRig(t)
	midnight := time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC) // New York's
	said := func(from, to time.Time, step time.Duration) (out []string) {
		drain(f.sess)
		for now := from; !now.After(to); now = now.Add(step) {
			n.Tick(now)
			for _, m := range drain(f.sess) {
				for _, l := range newYearLines {
					d := newYearDrop{Name: "New York", Year: 2027}
					text := l.text
					for _, r := range [][2]string{{"{place}", d.Name}, {"{year}", "2027"}} {
						text = string(bytes.ReplaceAll([]byte(text), []byte(r[0]), []byte(r[1])))
					}
					if bytes.HasSuffix(bytes.TrimRight(m, "\x00"), bytes.TrimRight(append([]byte{byte(len(text)), 0, 0, 0}, wideBytes(text)...), "\x00")) ||
						bytes.Contains(m, append([]byte{byte(len(text)), 0, 0, 0}, wideBytes(text)...)) {
						out = append(out, text)
					}
				}
			}
		}
		return out
	}
	if got := said(midnight.Add(-20*time.Second), midnight.Add(time.Second), 200*time.Millisecond); len(got) != 0 {
		t.Fatalf("the season off: %q", got)
	}
	if _, err := f.db.SetSeason("New Year", true, "test"); err != nil {
		t.Fatal(err)
	}
	n.was, n.read = time.Time{}, time.Time{}
	got := said(midnight.Add(-11*time.Minute), midnight.Add(16*time.Second), 370*time.Millisecond)
	if len(got) != len(newYearLines) || got[len(got)-4] != "Happy New Year, New York! Welcome to 2027!" ||
		got[len(got)-1] != "Bard Egrain: \"Now sing, all of you! Happy New Year, New York!\"" || got[4] != "10!" || got[13] != "1!" {
		t.Errorf("said %d of %d: %q", len(got), len(newYearLines), got)
	}
	n.was = midnight.Add(-15 * time.Second)
	if got := said(midnight.Add(30*time.Second), midnight.Add(31*time.Second), time.Second); len(got) != 0 {
		t.Errorf("late by half a minute: %q", got)
	}
	// away from the show, the lines for everyone alone
	f.player.X = 5000
	n.was = time.Time{}
	if got := said(midnight.Add(-11*time.Minute), midnight.Add(time.Second), 500*time.Millisecond); len(got) != 2 {
		t.Errorf("far off: %q", got)
	}
}

// A client that draws no show (a PS2) sees a launcher and an apprentice go off each
// second of the last ten and all eight as the year turns; one that draws it sees none of those
// but the volley it always did.
func TestAPS2SeesTheLastTenSeconds(t *testing.T) {
	midnight := time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC)
	for _, layout := range []uint8{0, 1} {
		f, n := newYearRig(t)
		w := n.gw
		f.sess.SetParty(layout)
		if _, err := f.db.SetSeason("New Year", true, "test"); err != nil {
			t.Fatal(err)
		}
		vs := entity.GetOrCreateVisibility(f.sess)
		for i := range 8 {
			name := PartyLauncher
			if i > 3 {
				name = PartyApprentice
			}
			npc := &entity.NPC{ServerID: entity.EntityID(9000 + i), Name: name, HP: 100, MaxHP: 100, World: f.player.World, X: float32(100 + i), Y: 56, Z: 200}
			w.NPCs[npc.ServerID] = npc
			vs.ChannelEntity[i], vs.ChannelObjectID[i] = npc.ServerID, uint32(0x900+i)
		}
		casts := func(from, to time.Duration) (c int) {
			n.was = midnight.Add(from)
			drain(f.sess)
			for now := midnight.Add(from); !now.After(midnight.Add(to)); now = now.Add(newYearTick) {
				n.Tick(now)
				for _, m := range drain(f.sess) {
					if len(m) > 2 && binary.LittleEndian.Uint16(m) == uint16(protocol.OpcodeCastingCombat) {
						c++
					}
				}
			}
			return c
		}
		ten, turn, later := casts(-12*time.Second, -200*time.Millisecond), casts(-100*time.Millisecond, time.Second), casts(30*time.Second, 31*time.Second)
		want := [3]int{20, 8, 2}
		if layout != 0 {
			want = [3]int{0, 1, 1}
		}
		if got := [3]int{ten, turn, later}; got != want {
			t.Errorf("layout %d: %v visuals in the last ten seconds, at midnight and later, want %v", layout, got, want)
		}
	}
}

// The timekeeper tells the next midnight and how far off it is, while the show
// is on alone.
func TestTheTimekeeper(t *testing.T) {
	f, n := newYearRig(t)
	now := time.Date(2026, 12, 31, 8, 54, 30, 0, time.UTC)
	if got := n.keeperWords(now); got != "" {
		t.Errorf("no show: %q", got)
	}
	n.show, _ = f.db.NewYearShow(false)
	if got := n.keeperWords(now); !bytes.Contains([]byte(got), []byte("in New York, 20 hours and 5 minutes from now")) || len(got) > questBoxChars {
		t.Errorf("%d: %q", len(got), got)
	}
	for d, want := range map[time.Duration]string{time.Second: "1 second", 61 * time.Second: "1 minute and 1 second", 10 * time.Minute: "10 minutes",
		time.Hour: "1 hour", 50 * time.Hour: "2 days and 2 hours", 0: "1 second"} {
		if got := newYearLeft(d); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}

// A talk to the timekeeper opens a box of his words, and only his while the
// show is on.
func TestATalkToTheTimekeeper(t *testing.T) {
	f, n := newYearRig(t)
	was := newYear.Swap(n)
	defer newYear.Store(was)
	h := &InteractHandler{gameWorld: n.gw}
	tock := &entity.NPC{Name: NewYearKeeper, HP: 100, MaxHP: 100}
	drain(f.sess)
	if h.newYearTalk(f.sess, f.player, tock) {
		t.Error("he answers with no show")
	}
	n.show, _ = f.db.NewYearShow(false)
	if h.newYearTalk(f.sess, f.player, &entity.NPC{Name: "Bard Egrain", HP: 100}) || !h.newYearTalk(f.sess, f.player, tock) {
		t.Fatal("not he alone answers")
	}
	if got := drain(f.sess); len(got) != 1 || binary.LittleEndian.Uint16(got[0]) != uint16(protocol.OpcodeDialogueBox) ||
		!bytes.Contains(got[0], wideBytes("The next midnight is in ")) {
		t.Errorf("told % x", got)
	}
}

// A glass plays the daze on a drinker whose client cannot sway its screen, a
// moment after the drinking, and none on one whose client can.
func TestAGlassDazesAPS2(t *testing.T) {
	for _, layout := range []uint8{0, 1} {
		f := newScribeFixture(t)
		inWorld(f, f.potionWorld())
		f.sess.SetPlayerObjectID(0x1424A1D0)
		f.sess.SetParty(layout)
		party = newPartyState()
		partyGoods(f, ChampagneName, 2)
		f.loadList()
		f.useAs(0, 0xFFFFFFFF, 0)
		time.Sleep(partyDazeAfter + 300*time.Millisecond)
		dazed := 0
		for _, m := range drain(f.sess) {
			if binary.LittleEndian.Uint16(m) == uint16(protocol.OpcodeCastingCombat) && bytes.Contains(m, binary.LittleEndian.AppendUint32(nil, partyDazeFX)) {
				dazed++
			}
		}
		if want := 1 - int(layout); dazed != want {
			t.Errorf("layout %d: %d dazes, want %d", layout, dazed, want)
		}
	}
}

// The show's message, as net::party reads it (its own test holds the layout).
func TestTheShowsBytes(t *testing.T) {
	f, n := newYearRig(t)
	n.show, _ = f.db.NewYearShow(false)
	now := time.Date(2027, 1, 1, 5, 59, 55, 0, time.UTC)
	b := n.encode(now)
	le := binary.LittleEndian
	if le.Uint16(b) != uint16(protocol.OpcodePartyData) || b[2] != 1 || b[3] != 1 || int64(le.Uint64(b[partyClockAt:])) != now.UnixMilli() {
		t.Fatalf("% x", b)
	}
	// opcode, kind, on, world, 6 floats, clock, year, last (New York), next (Chicago), a spot, a sign
	if want := 2 + 3 + 24 + 8 + 2 + (9 + 8) + (9 + 7) + (1 + 12) + (1 + 24); len(b) != want {
		t.Errorf("%d bytes, want %d", len(b), want)
	}
	n.show = nil
	if b := n.encode(now); len(b) != 4 || b[3] != 0 {
		t.Errorf("no show: % x", b)
	}
}

// A rehearsal is a drop of its own with the season off, and ends.
func TestARehearsal(t *testing.T) {
	f, n := newYearRig(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	n.show, _ = f.db.NewYearShow(false)
	n.test = newYearDrop{At: now.Add(75 * time.Second), Name: newYearHome, Year: 2027, Test: true}
	n.Tick(now)
	if _, next := n.drops(now); next.Name != newYearHome || n.show == nil || n.Open() {
		t.Fatalf("%v", next)
	}
	n.Tick(now.Add(80 * time.Second))
	if last, next := n.drops(now.Add(80 * time.Second)); last.Name != newYearHome || next.Name != "New York" {
		t.Errorf("after: %v, %v", last, next)
	}
	n.Tick(now.Add(10 * time.Minute))
	n.Tick(now.Add(11 * time.Minute))
	if n.show != nil || !n.test.At.IsZero() {
		t.Error("the rehearsal never ended")
	}
}

func partyGoods(f *scribeFixture, name string, n int) int {
	id := f.potion(name, -1, 50, 0, "", "", "")
	if _, err := f.db.Exec(`DELETE FROM itemeffect WHERE patternid = ?`, id); err != nil {
		f.t.Fatal(err)
	}
	f.own(id, n)
	return id
}

// A glass is ten seconds, a second one ten more, one refused spends nothing;
// a rocket takes one and is told to a client that draws it alone.
func TestThePartyGoods(t *testing.T) {
	f := newScribeFixture(t)
	inWorld(f, f.potionWorld())
	party = newPartyState()
	partyGoods(f, ChampagneName, 5)
	partyGoods(f, "Frostbreath Rocket", 3)
	f.loadList()
	kinds := func(msgs [][]byte) (out []byte) {
		for _, m := range msgs {
			if len(m) > 2 && binary.LittleEndian.Uint16(m) == uint16(protocol.OpcodePartyData) {
				out = append(out, m[2])
			}
		}
		return out
	}
	if k := kinds(f.useAs(0, 0xFFFFFFFF, 0)); len(k) != 0 || f.stackOf(ChampagneName) != 4 {
		t.Fatalf("a PS2's glass: told %v, %d left", k, f.stackOf(ChampagneName))
	}
	f.sess.SetParty(1)
	f.useAs(0, 0xFFFFFFFF, 0)
	if f.stackOf(ChampagneName) != 4 {
		t.Error("a glass within the cooldown was taken")
	}
	party.users[f.player.CharServerID].glass = time.Time{}
	msgs := f.useAs(0, 0xFFFFFFFF, 0)
	if k := kinds(msgs); string(k) != "\x03" {
		t.Fatalf("told %v", k)
	}
	for _, m := range msgs {
		if binary.LittleEndian.Uint16(m) == uint16(protocol.OpcodePartyData) {
			if ms := binary.LittleEndian.Uint32(m[3:]); ms < 19000 || ms > 20000 || m[7] != 2 {
				t.Errorf("two glasses: %d ms, %d glasses", ms, m[7])
			}
		}
	}
	if k := kinds(f.useAs(1, 0xFFFFFFFF, 0)); string(k) != "\x02" || f.stackOf("Frostbreath Rocket") != 2 {
		t.Errorf("a rocket: told %v, %d left", k, f.stackOf("Frostbreath Rocket"))
	}
}

// However many use them at once, the server's own rates hold: three hundred
// characters pressing five times a second for a minute.
func TestACrowdCannotPassTheServersRates(t *testing.T) {
	s, start := newPartyState(), time.Unix(1_800_000_000, 0)
	rockets, glasses, shown := 0, 0, 0
	for tick := range 300 {
		now := start.Add(time.Duration(tick) * 200 * time.Millisecond)
		for id := range uint32(300) {
			if no, _, seen := s.use(id, partyFire, now); no == "" {
				rockets++
				if seen {
					shown++
				}
			}
			if no, drunk, seen := s.use(id, partyChampagne, now); no == "" {
				glasses++
				if seen {
					shown++
				}
				if drunk > partyDrunkMost {
					t.Fatalf("drunk for %s", drunk)
				}
			}
		}
	}
	t.Logf("in a minute: %d rockets, %d glasses, %d shown to those near", rockets, glasses, shown)
	if shown > 16+8*60 || glasses > 40+20*60 {
		t.Errorf("past the rates: %d shown, %d glasses", shown, glasses)
	}
}

func TestPartyItemOf(t *testing.T) {
	if partyItemOf(&database.ItemPatternRecord{ItemName: "dragonfire rocket ", EquipSlot: -1}) != partyFire ||
		partyItemOf(&database.ItemPatternRecord{ItemName: "Dragonfire Rocket", EquipSlot: 3}) != partyNone ||
		partyItemOf(&database.ItemPatternRecord{ItemName: "Ale", EquipSlot: -1}) != partyNone || partyItemOf(nil) != partyNone {
		t.Error("the goods are not known by their names")
	}
	_ = entity.MaxVisualCast
}

// What a use costs with 150 clients in sight, its database write and its
// messages together: the rates' worth of them is a small part of a second.
func TestWhatAUseCosts(t *testing.T) {
	f := newScribeFixture(t)
	w := f.potionWorld()
	inWorld(f, w)
	f.sess.SetParty(1)
	partyGoods(f, "Dragonfire Rocket", 50)
	f.loadList()
	for i := 2; i <= 150; i++ {
		p := &entity.Player{ServerID: entity.EntityID(5000 + i), CharServerID: uint32(5000 + i), Name: "P", HP: 1, MaxHP: 1}
		w.Players[p.ServerID] = p
		s := w.SessionManager.CreateSession(testAddr(byte(i)), uint32(i), uint32(i), uint16(i), uint16(i), true)
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		s.SetParty(1)
	}
	const uses = 40
	var took time.Duration
	for range uses {
		party = newPartyState()
		start := time.Now()
		f.useAs(0, 0xFFFFFFFF, 0)
		took += time.Since(start)
	}
	if n := f.stackOf("Dragonfire Rocket"); n != 50-uses {
		t.Fatalf("%d left", n)
	}
	each := took / uses
	t.Logf("%s a use; 28 a second (8 rockets, 20 glasses) is %.1f%% of a second", each, 28*each.Seconds()*100)
	if each > 20*time.Millisecond {
		t.Errorf("%s a use", each)
	}
}

// Every time zone of the United States has its midnight rung, to the
// tick: each state's own clock off the time zone database, those
// that keep their neighbour's too (jibrish, 2026-12-29: "only USA time zones").
func TestEveryAmericanMidnightRings(t *testing.T) {
	f, n := newYearRig(t)
	if _, err := f.db.SetSeason("New Year", true, "test"); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []string{"America/New_York", "America/Detroit", "America/Indiana/Indianapolis", "America/Chicago",
		"America/Denver", "America/Boise", "America/Phoenix", "America/Los_Angeles", "America/Anchorage",
		"America/Juneau", "America/Adak", "Pacific/Honolulu"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Skipf("no time zone database here: %v", err)
		}
		midnight := time.Date(2027, 1, 1, 0, 0, 0, 0, loc)
		_, d := newYearDrops(midnight.Add(-time.Second))
		if !d.At.Equal(midnight) || d.Year != 2027 {
			t.Errorf("%s: midnight is %v, the next drop %s's at %v", zone, midnight.UTC(), d.Name, d.At)
			continue
		}
		// the server's own ticks, out of step with the second by 130 ms
		n.was, n.read = time.Time{}, time.Time{}
		words := wideBytes("Happy New Year, " + d.Name + "! Welcome to 2027!")
		var late time.Duration = -1
		drain(f.sess)
		for now := midnight.Add(-3*time.Second + 130*time.Millisecond); now.Before(midnight.Add(2 * time.Second)); now = now.Add(newYearTick) {
			n.Tick(now)
			for _, m := range drain(f.sess) {
				if bytes.Contains(m, words) {
					if late >= 0 || now.Before(midnight) {
						t.Errorf("%s: said early or twice, at %v", zone, now)
					}
					late = now.Sub(midnight)
				}
			}
		}
		if late < 0 || late > newYearTick {
			t.Errorf("%s: %s's New Year said %v after its midnight", zone, d.Name, late)
		}
		t.Logf("%-30s %-12s %s UTC, %v after", zone, d.Name, midnight.UTC().Format("Jan 2 15:04"), late)
	}
}

// #newyear on and off are the event's one switch, an admin's: the season with
// its show and its quests; nothing to turn on without its data.
func TestTheEventsSwitch(t *testing.T) {
	f, n := newYearRig(t)
	defer newYear.Store(newYear.Swap(n))
	e := NewTriggerEngine(f.db, n.gw, n.sm, nil)
	defer triggerEngine.Store(triggerEngine.Swap(e))
	level := 1
	h := &ChatHandler{gameWorld: n.gw, access: levelOf(func() int { return level })}
	f.sess.SetAccountID(1)
	at := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	is := func(want bool, when string) {
		t.Helper()
		at = at.Add(2 * newYearRefresh)
		n.Tick(at)
		on, err := f.db.SeasonActive(newYearSeason)
		if err != nil || on != want || n.Open() != want || (n.show != nil) != want {
			t.Errorf("%s: season %v (%v), quests %v, show %v, want %v", when, on, err, n.Open(), n.show != nil, want)
		}
	}
	is(false, "patched in")
	h.newYearCommand(f.sess, []string{"on"})
	is(false, "a GM who is no admin")
	level = newYearAdmin
	h.newYearCommand(f.sess, []string{"on"})
	is(true, "on")
	h.newYearCommand(f.sess, []string{"OFF"})
	is(false, "off")
	if _, err := f.db.Exec(`DELETE FROM newyearshow`); err != nil {
		t.Fatal(err)
	}
	h.newYearCommand(f.sess, []string{"on"})
	is(false, "with none of its data")
}

type levelOf func() int

func (l levelOf) AccessLevel(int) (int, error) { return l(), nil }

// #newyear quest on opens the quests and lets in the NPCs they need, with no
// show, no countdown and the rest of the event's NPCs held out; the whole event
// takes over from it without a close between, and off ends both.
func TestTheQuestsAlone(t *testing.T) {
	f, n := newYearRig(t)
	defer newYear.Store(newYear.Swap(n))
	e := NewTriggerEngine(f.db, n.gw, n.sm, nil)
	defer triggerEngine.Store(triggerEngine.Swap(e))
	level := 1
	h := &ChatHandler{gameWorld: n.gw, access: levelOf(func() int { return level })}
	f.sess.SetAccountID(1)
	needed := []string{"Fizz Sparkwick", "Popp Corkwick", "Dazzle Brightfuse", PartyLauncher}
	shows := []string{NewYearKeeper, PartyApprentice}
	for _, name := range append(append([]string{}, needed...), shows...) {
		if _, err := f.db.Exec(`INSERT INTO npcseason (name, season) VALUES (?, 'New Year')`, name); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2027, 1, 1, 4, 49, 55, 0, time.UTC) // ten minutes and five seconds before New York's
	is := func(quests, show bool, when string) {
		t.Helper()
		at = at.Add(newYearTick)
		n.Tick(at) // the very next: a command is not waited on
		held, err := f.db.NPCSeasonHeld()
		if err != nil {
			t.Fatal(err)
		}
		if n.Open() != quests || (n.show != nil) != show {
			t.Errorf("%s: quests %v, show %v, want %v, %v", when, n.Open(), n.show != nil, quests, show)
		}
		for _, name := range needed {
			if held[database.NPCClassKey(name)] == quests {
				t.Errorf("%s: %s held %v", when, name, quests)
			}
		}
		for _, name := range shows {
			if held[database.NPCClassKey(name)] == show {
				t.Errorf("%s: %s held %v", when, name, show)
			}
		}
	}
	do := func(args ...string) { h.newYearCommand(f.sess, args) }
	is(false, false, "patched in")
	do("quest", "on")
	is(false, false, "a GM who is no admin")
	level = newYearAdmin
	do("quest")
	do("quest", "maybe")
	is(false, false, "neither on nor off")
	do("quest", "on")
	is(true, false, "the quests")
	drain(f.sess)
	for i := 0; i < 60; i++ { // past the ten minutes' line
		at = at.Add(newYearTick)
		n.Tick(at)
	}
	for _, m := range drain(f.sess) {
		if bytes.Contains(m, wideBytes("The ball drops")) {
			t.Error("the countdown is said with the quests alone")
		}
	}
	if n.keeperWords(at) != "" {
		t.Error("the timekeeper has a midnight to tell")
	}
	do("on")
	is(true, true, "the whole event")
	do("quests", "off")
	is(true, true, "the quests off under the whole event")
	do("off")
	is(false, false, "all of it off")
	do("quest", "on")
	do("off")
	is(false, false, "off after the quests alone")
	do("quest", "on")
	do("quest", "off")
	is(false, false, "the quests off")
	do("quest", "on")
	n.show, _ = f.db.NewYearShow(false)
	n.test = newYearDrop{At: at.Add(time.Minute), Name: newYearHome, Year: 2027, Test: true}
	if n.Tick(at.Add(newYearTick)); !n.Open() || n.show == nil {
		t.Error("a rehearsal closes the quests, or they stop it")
	}
}
