package handlers

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Kill after kill by a group of four, played at random: rolls, openings, takes, closes, full
// packs, logouts, restarts, quest drops and time, in any order. At the moment a body goes it
// holds nothing and owes nothing, and somebody has opened it or its last item was won; every
// item and coin the kill held is in somebody's hands at the end, once.
func TestRandomKillsNeverLoseAnItemOrABody(t *testing.T) {
	seed, _ := strconv.ParseInt(os.Getenv("LOOT_MODEL_SEED"), 10, 64)
	span := 3 * time.Second
	if s, err := time.ParseDuration(os.Getenv("LOOT_MODEL_FOR")); err == nil {
		span = s
	}
	g := rand.New(rand.NewSource(seed + 1))
	r := newRaidLootRig(t, 4)
	h := r.f.h
	var mu sync.Mutex
	clock := time.Now()
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	h.raid.now, h.lootNow = now, now
	h.raid.intn = func(n int) int { mu.Lock(); defer mu.Unlock(); return g.Intn(n) }
	die := func(n int) int { mu.Lock(); defer mu.Unlock(); return g.Intn(n) }
	cw := newChatWorld(t)
	for i, p := range r.p {
		s, in := cw.join(int(p.CharServerID), p.Name, 100, 100, 0)
		in.Level = 50
		r.sess[i], r.p[i] = s, in
	}
	for i := 1; i < 4; i++ {
		cw.gw.GroupInvite(r.sess[0], cw.gw.IDSeenBy(r.sess[0], r.p[i]))
		cw.gw.GroupAccept(r.sess[i], cw.gw.IDSeenBy(r.sess[i], r.p[0]))
	}
	if n := len(cw.gw.GroupMembers(r.p[0])); n != 4 {
		t.Fatalf("group of %d", n)
	}
	h.gameWorld = cw.gw
	r.f.npc.X, r.f.npc.Y, r.f.npc.Z, r.f.npc.Level = 100, 50, 100, 50
	out := [4]bool{} // logged out
	seat, playerOf := h.raid.seat, h.playerOf
	idx := func(p *entity.Player) int {
		for i := range r.p {
			if r.p[i] == p {
				return i
			}
		}
		return 0
	}
	h.raid.seat = func(c uint32) (*session.Session, *entity.Player) {
		s, p := seat(c)
		if p != nil && out[idx(p)] {
			return nil, nil
		}
		return s, p
	}
	h.playerOf = func(s *session.Session) *entity.Player {
		p := playerOf(s)
		if p != nil && out[idx(p)] {
			return nil
		}
		return p
	}
	r.item("Sword", 1, 12, 0, 5, 0, 1)
	r.item("Ring", 1, 7, 1, 0, 0, 1)
	r.item("Amulet", 1, 7, 0, 5, 0, 1) // Lore
	r.item("Whisker", 1, 0, 0, 0, 0, 1)
	r.item("Chips", 20, 0, 0, 0, 0, 1)
	r.item("Mark", 20, 0, 1, 0, 0, 1) // a No Trade stack, one to a character
	if _, err := r.f.db.Exec(`UPDATE itempattern SET lore = 1 WHERE patternid = ?`, r.pat["Amulet"]); err != nil {
		t.Fatal(err)
	}
	names := []string{"Sword", "Ring", "Amulet", "Whisker", "Chips", "Mark"}
	rec := map[string]database.CharInventoryEntry{}
	for _, n := range names {
		rec[n] = r.f.dropOf(r.pat[n])
	}
	quest := r.f.dropOf(r.f.sword)
	var loot entity.SpawnLoot
	h.spawnLoot = func(*entity.NPC) (entity.SpawnLoot, bool) { return loot, true }

	lies, cleared, unopened := true, 0, 0
	var trail []string
	fail := func(f string, a ...any) { t.Errorf("%s\n%v", fmt.Sprintf(f, a...), trail) }
	h.corpseLies = func(entity.EntityID) (time.Time, bool) { return r.f.npc.DeathTime, lies }
	h.clearCorpse = func(id entity.EntityID, died time.Time) bool { // ls.mu held
		ls, c := h.loots(), h.loots().corpses[id]
		if !lies || c == nil || !died.Equal(r.f.npc.DeathTime) {
			fail("a clear of no body")
			return false
		}
		if len(c.items) > 0 || c.raid != nil && len(c.raid.held) > 0 || c.owedLocked() || len(ls.dropsLocked(id, c)) > 0 {
			fail("it went with loot on it: %d items, raid %+v, shares %v", len(c.items), c.raid, c.shares)
		}
		if c.tunar != 0 {
			fail("it went with %d coins on it", c.tunar)
		}
		if !c.opened {
			unopened++
			if c.raid == nil || !c.raid.plain {
				fail("nobody opened it, nothing was won off it, and it went")
			}
		}
		lies = false
		cleared++
		return true
	}
	hold := func() map[string]int {
		n := map[string]int{}
		for i := range r.p {
			rows, err := r.f.inv.GetCharacterItems(r.p[i].CharServerID)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				n[row.Pattern.ItemName] += row.StackLeft
			}
		}
		return n
	}
	purse := func() int { return r.p[0].Tunar + r.p[1].Tunar + r.p[2].Tunar + r.p[3].Tunar }
	was := keepWindows.Swap(h)
	defer keepWindows.Store(was)

	kills, empties, restarts := 0, 0, 0
	had := hold()
	for end := time.Now().Add(span); time.Now().Before(end) && !t.Failed(); kills++ {
		ls := h.loots()
		id := r.f.npc.ServerID
		mu.Lock()
		clock = clock.Add(time.Hour)
		r.f.npc.DeathTime = clock
		mu.Unlock()
		died := r.f.npc.DeathTime
		lies, cleared, trail, out = true, 0, nil, [4]bool{}
		for i := range r.sess {
			r.sess[i].SetInventoryList(newInvList(nil))
			r.sess[i].SetBankList(newInvList(nil))
		}
		r.drain()
		loot = entity.SpawnLoot{Tunar: die(3) * 7}
		want := map[string]int{}
		for k := die(5); k > 0; k-- {
			n := names[die(len(names))]
			e := rec[n]
			if n == "Chips" || n == "Mark" {
				e.StackLeft = 1 + die(9)
			}
			if n == "Amulet" && want[n] > 1 {
				continue
			}
			want[n] += e.StackLeft
			loot.Items = append(loot.Items, e)
		}
		single, shared := 0, 0 // a No Trade stack is shared, one to a character at least; a lone one is not
		for _, e := range loot.Items {
			if e.Pattern.ItemName == "Mark" {
				if e.StackLeft > 1 {
					shared += e.StackLeft
				} else {
					single++
				}
			}
		}
		if len(loot.Items) == 0 {
			empties++
		}
		coins, before := loot.Tunar, purse()
		rule := die(6) // 0 free for all, 1 a raid's, else a plain group's
		trail = append(trail, fmt.Sprintf("seed %d kill %d rule %d coins %d items %v:", seed, kills, rule, coins, want))
		k := entity.KillCredit{NPCName: r.f.npc.Name, NPCID: id, Died: died}
		var seats []entity.RaidSeat
		for _, p := range r.p {
			k.Players = append(k.Players, entity.KillPlayer{ServerID: p.CharServerID, Name: p.Name})
			seats = append(seats, entity.RaidSeat{ServerID: p.CharServerID, Name: p.Name, Class: p.Class, Race: p.Race, Level: p.Level})
		}
		h.heardKillRight(k)
		waits, questDrop := die(3) > 0, die(4) == 0
		if waits {
			h.QuestDropsPending(id, died)
		}
		place := func() {
			if waits {
				waits = false
				trail = append(trail, fmt.Sprintf("placed(%v)", questDrop))
				if questDrop {
					want[quest.Pattern.ItemName]++
					h.AddCorpseQuestDrop(id, died, quest, false)
				}
				h.QuestDropsPlaced(id, died)
			}
		}
		if rule > 0 {
			k.Raid = &entity.RaidKill{Group: 1, Rule: entity.LootNeedGreed, Plain: rule > 1, Leader: seats[0], Seats: seats, Members: seats}
			h.heardRaidKill(k)
			h.takeRaidKills()
			for i := 0; i < 1000; i++ { // the worker's own turn may have it
				ls.mu.Lock()
				ok := ls.corpses[id] != nil
				ls.mu.Unlock()
				if ok {
					break
				}
				time.Sleep(time.Millisecond)
			}
		}
		absent := false
		act := func(i, what int) {
			s := r.sess[i]
			switch what {
			case 0, 1, 2:
				c := rollChoice(1 + die(3))
				trail = append(trail, fmt.Sprintf("%d:%s", i, c))
				if h.HasRoll(s, 0) {
					h.RaidRollChoice(s, 0, c)
				}
			case 3, 4:
				trail = append(trail, fmt.Sprintf("%d:open", i))
				h.OpenCorpse(s, r.f.npc)
			case 5:
				trail = append(trail, fmt.Sprintf("%d:all", i))
				h.HandleLootAll(s, nil)
			case 6:
				b := make([]byte, 8)
				binary.LittleEndian.PutUint32(b, uint32(die(3)))
				binary.LittleEndian.PutUint32(b[4:], uint32(1+die(5)))
				trail = append(trail, fmt.Sprintf("%d:one", i))
				h.HandleLootItem(s, incoming(protocol.OpcodeClientLoot, b))
			case 7:
				trail = append(trail, fmt.Sprintf("%d:close", i))
				h.closeLoot(s)
			}
		}
		for step := 10 + die(40); step > 0 && !t.Failed(); step-- {
			i := die(4)
			switch w := die(14); {
			case w < 8:
				if !out[i] {
					act(i, w)
				}
			case w == 8:
				out[i] = !out[i]
				absent = absent || out[i]
				trail = append(trail, fmt.Sprintf("%d:out=%v", i, out[i]))
			case w == 9: // its pack is full a while
				trail = append(trail, fmt.Sprintf("%d:full", i))
				real := r.sess[i].InventoryList()
				r.sess[i].SetInventoryList(newInvListCap([]database.CharInventoryEntry{{ItemID: -1, StackLeft: 1}}, 1))
				if !out[i] {
					act(i, 0)
					act(i, 3)
					act(i, 5)
				}
				r.sess[i].SetInventoryList(real)
			case w == 10:
				place()
			case w == 11 || w == 12:
				place()
				d := time.Duration(1+die(200)) * time.Second
				trail = append(trail, fmt.Sprintf("+%s", d))
				mu.Lock()
				clock = clock.Add(d)
				mu.Unlock()
				h.RaidTick(now())
			case w == 13 && lies: // a restart
				restarts++
				trail = append(trail, "restart")
				b, err := json.Marshal(KeepCorpses())
				if err != nil {
					t.Fatal(err)
				}
				var kept []KeptCorpse
				if err := json.Unmarshal(b, &kept); err != nil {
					t.Fatal(err)
				}
				ls.mu.Lock()
				ls.corpses, ls.drops, ls.rolls = map[entity.EntityID]*corpse{}, map[entity.EntityID]*questDrops{}, map[int]*lootRoll{}
				ls.open, ls.since, ls.keys = map[*session.Session]entity.EntityID{}, map[*session.Session]time.Time{}, map[*session.Session][]uint32{}
				ls.mu.Unlock()
				RestoreCorpses(kept)
			}
		}
		// everybody is back, with room, and the rolls and claims run out
		out = [4]bool{}
		place()
		for range 2 {
			mu.Lock()
			clock = clock.Add(20 * time.Minute)
			mu.Unlock()
			h.RaidTick(now())
		}
		if len(loot.Items) == 0 && cleared == 0 && ls.corpses[id] != nil && !ls.corpses[id].opened && !lies {
			fail("an unopened empty body is gone")
		}
		trail = append(trail, "end")
		for range 2 {
			for i := range r.sess {
				h.closeLoot(r.sess[i])
			}
			for i := range r.sess {
				act(i, 3)
				act(i, 5)
				act(i, 7)
			}
		}
		if cleared != 1 || lies {
			fail("looted by all, it went %d times", cleared)
		}
		if got := purse() - before; got != coins {
			fail("%d coins on it, %d paid", coins, got)
		}
		has := hold()
		for n := range has {
			got := has[n] - had[n]
			if n == "Mark" && shared > 0 {
				if top := single + max(shared, 4); got > top || got < top && !absent {
					fail("%d Marks taken for %d alone and a stack of %d", got, single, shared)
				}
				continue
			}
			if got != want[n] {
				fail("%d %s on it, %d taken", want[n], n, got)
			}
		}
		had = has
		if n := len(ls.rolls); n != 0 {
			fail("%d rolls left over", n)
		}
	}
	t.Logf("%d kills (%d with no items), %d restarts, %d bodies cleared by their rolls unopened", kills, empties, restarts, unopened)
}
