package handlers

import (
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// A kept set is what working it out anew gives, whatever happened in between
// (EQOA_REAL_DB: a copy of a server's database). The 200 characters played
// last stand in the World; each second a dozen of them change, each in one of
// the ways play and a GM change them, the passes run as the worker's, and the
// marks, pointers and head marks of those changed and of some that were not
// are held to ones worked out from nothing.
// EQOA_KEPT_ROUNDS: how many seconds (300).
func TestRealKeptPassesAreNeverStale(t *testing.T) {
	src := os.Getenv("EQOA_REAL_DB")
	if src == "" {
		t.Skip("EQOA_REAL_DB names a server database")
	}
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	defer database.SetInventorySettle(database.SetInventorySettle(0)) // one goroutine: a row written is a row read
	rounds := 300
	fmt.Sscan(os.Getenv("EQOA_KEPT_ROUNDS"), &rounds)
	rig := newRealMarksRig(t, src, 0)
	defer rig.w.db.Close()
	gw, q, mgr, inv := rig.w.gw, rig.w.qe, rig.w.mgr, rig.w.inv
	setHeadMode(t, "all")
	gw.Players = map[entity.EntityID]*entity.Player{}
	var ss []*session.Session
	var ps []*entity.Player
	seen := map[uint32]bool{}
	for i := len(rig.chars) - 1; i >= 0 && len(ps) < 200; i-- {
		p := rig.chars[i].p
		if seen[p.CharServerID] {
			continue
		}
		seen[p.CharServerID] = true
		k := len(ss)
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, byte(k>>8), byte(k)), Port: 7000}, uint32(100+k), 1, 1, 2, true)
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		rows, err := inv.GetCharacterItems(p.CharServerID)
		if err != nil {
			t.Fatal(err)
		}
		s.SetInventoryList(newInvList(rows))
		if p.Factions == nil {
			p.Factions = map[string]int{}
		}
		gw.Players[p.ServerID] = p
		gw.WantQuestHeadMarks(p, true, false)
		q.mu.Lock()
		q.namedLocked(p.CharServerID, p.Name).marksOn = true
		q.mu.Unlock()
		ss, ps = append(ss, s), append(ps, p)
	}
	rng := rand.New(rand.NewSource(20261229))
	q.mu.Lock()
	quests := append([]*database.Quest(nil), q.cat.all...)
	asked := append([]string(nil), q.cat.asked...)
	q.mu.Unlock()
	sort.Slice(quests, func(i, j int) bool { return quests[i].ID < quests[j].ID })
	var items []int // what a first step's giver asks to be shown or handed
	for _, qu := range quests {
		if st := qu.First(); st != nil && qu.Enabled {
			for _, it := range st.Items {
				items = append(items, it.PatternID)
			}
		}
	}
	quest := func() *database.Quest { return quests[rng.Intn(len(quests))] }
	// a quest of the character's, else any
	own := func(i int) int {
		q.mu.Lock()
		defer q.mu.Unlock()
		var ids []int
		for id := range q.charLocked(ps[i].CharServerID).quests {
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			return quest().ID
		}
		sort.Ints(ids)
		return ids[rng.Intn(len(ids))]
	}
	far := func() float32 { return float32(40+rng.Intn(600)) * float32(1-2*rng.Intn(2)) }
	ways := []struct {
		name string
		do   func(i int)
	}{
		{"went some way", func(i int) { ps[i].X += far(); ps[i].Z += far() }},
		{"went to a world", func(i int) { ps[i].World = uint8(rng.Intn(5)) }},
		{"a level", func(i int) { ps[i].Level = 1 + rng.Intn(60) }},
		{"tunar", func(i int) { ps[i].Tunar = rng.Intn(20000) }},
		{"a standing", func(i int) { ps[i].Factions[asked[rng.Intn(len(asked))]] = rng.Intn(3000) - 1500 }},
		{"an illusion", func(i int) {
			ps[i].Effects = []*entity.ActiveEffect{{Form: 1, Rules: entity.EffectRules{FactionRace: 1 + rng.Intn(9)}, Until: time.Now().Add(time.Hour)}}
		}},
		{"no illusion", func(i int) { ps[i].Effects = nil }},
		{"an item more", func(i int) {
			if _, err := inv.AddCharItem(ps[i].CharServerID, items[rng.Intn(len(items))], 1+rng.Intn(4), 0, 0, 0); err != nil {
				t.Fatal(err)
			}
			rows, err := inv.GetCharacterItems(ps[i].CharServerID)
			if err != nil {
				t.Fatal(err)
			}
			ss[i].SetInventoryList(newInvList(rows))
		}},
		{"an item less", func(i int) {
			rows, err := inv.HandInRows(ps[i].CharServerID)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) > 0 {
				if err := inv.DeleteCharItem(ps[i].CharServerID, rows[rng.Intn(len(rows))].ItemID); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"a quest given", func(i int) { q.SetCharacterQuest(ps[i].CharServerID, quest().ID, QuestGive, 0) }},
		{"a quest finished", func(i int) { q.SetCharacterQuest(ps[i].CharServerID, quest().ID, QuestComplete, 0) }},
		{"its own finished", func(i int) { q.SetCharacterQuest(ps[i].CharServerID, own(i), QuestComplete, 0) }},
		{"its own a step on", func(i int) { q.SetCharacterQuest(ps[i].CharServerID, own(i), QuestSetStep, 1+rng.Intn(4)) }},
		{"its own given up", func(i int) { q.SetCharacterQuest(ps[i].CharServerID, own(i), QuestGiveUp, 0) }},
		{"its own forgotten", func(i int) { q.SetCharacterQuest(ps[i].CharServerID, own(i), QuestReset, 0) }},
		{"a pointer deleted", func(i int) {
			q.mu.Lock()
			defer q.mu.Unlock()
			c := q.charLocked(ps[i].CharServerID)
			if n := len(c.pointerIDs); n > 0 {
				q.dropPointerLocked(ss[i], c, len(c.shown)-1-rng.Intn(n))
			}
		}},
		{"read again", func(i int) { q.ReloadCharacter(ps[i].CharServerID) }},
		{"another filter", func(i int) { q.SetMarkersFiltered(ss[i], ps[i], true, uint8(rng.Intn(4))) }},
	}
	stale, held, looked := map[string]int{}, 0, 0
	check := func(i int, what string, now time.Time) {
		q.mu.Lock()
		defer q.mu.Unlock()
		looked++
		s, p, c := ss[i], ps[i], q.charLocked(ps[i].CharServerID)
		if !c.marksKept.at.Equal(now) {
			held++
		}
		sent := c.marksSent
		c.marksSent = ""
		q.sendMarksLocked(s, p, c)
		if fresh := c.marksSent; fresh != "" && fresh != sent {
			stale["marks: "+what]++
		}
		c.marksSent = sent
		if lines, ids := q.wantLinesLocked(q.lookAllAt(s), p, c); !sameLines(lines, c.shown) || fmt.Sprint(ids) != fmt.Sprint(c.pointerIDs) {
			stale["pointers: "+what]++
		}
		if m := headMarksText(q.headMarksLocked(q.lookAllAt(s), p, c)); m != c.headSent {
			stale["head marks: "+what]++
		}
		s.Queue().Clear()
	}
	now := time.Now()
	for range rounds {
		now = now.Add(time.Second)
		changed := map[int]string{}
		for range 12 {
			i, w := rng.Intn(len(ps)), ways[rng.Intn(len(ways))]
			w.do(i)
			changed[i] += w.name + ", "
		}
		q.syncMarks(now)
		q.syncPointers()
		q.syncHeadMarks(now)
		for i, what := range changed {
			check(i, what, now)
		}
		for range 8 {
			if i := rng.Intn(len(ps)); changed[i] == "" {
				check(i, "nothing", now)
			}
		}
	}
	t.Logf("%d characters, %d seconds: %d looked at, %d of them kept", len(ps), rounds, looked, held)
	for what, n := range stale {
		t.Errorf("%d stale: %s", n, what)
	}
	if held == 0 {
		t.Error("nothing was kept: the test saw no kept set")
	}
}
