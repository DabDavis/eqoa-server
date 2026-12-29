package handlers

import (
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A group's kill is rolled at its death. Its body still lies until somebody opens it: its
// creature's respawn runs from the body's going, so one gone by itself brings the creature
// back on top of its group, and its coins go with it.

func auditCoins(r *raidLootRig, n int) {
	r.f.npc.Level = 20
	r.f.h.coinRoll = func(int) int { return n - 1 }
}

func (r *raidLootRig) plain() { r.corpse().raid.plain = true }

func TestAnUnopenedEmptyBodyLies(t *testing.T) {
	r := newRaidLootRig(t, 2)
	auditCoins(r, 4)
	r.f.h.QuestDropsPending(r.f.npc.ServerID, r.f.npc.DeathTime)
	r.kill(entity.LootNeedGreed)
	r.f.h.QuestDropsPlaced(r.f.npc.ServerID, r.f.npc.DeathTime)
	if len(r.f.cleared) != 0 {
		t.Fatal("nobody opened the empty body and it went")
	}
	if c := r.corpse(); c == nil || c.tunar != 4 {
		t.Fatalf("its coins: %+v", c)
	}
	before := r.p[1].Tunar
	r.f.h.OpenCorpse(r.sess[1], r.f.npc)
	if r.p[1].Tunar != before+4 {
		t.Fatalf("the opener got %d", r.p[1].Tunar-before)
	}
	r.f.h.closeLoot(r.sess[1])
	if len(r.f.cleared) != 1 {
		t.Fatal("opened and closed empty, it did not go")
	}
}

// The rolls that hand out everything on a body clear it, opened or not.
func TestABodyWhoseItemsAreAllWonGoes(t *testing.T) {
	r := newRaidLootRig(t, 2)
	r.item("Fine Steel Sword", 1, 12, 0, 5, 0, 1)
	r.item("Ring of Vox", 1, 7, 1, 0, 0, 1)
	r.kill(entity.LootNeedGreed)
	r.plain()
	for i, n := range []string{"Fine Steel Sword", "Ring of Vox"} {
		if len(r.f.cleared) != 0 {
			t.Fatal("it went with an item still rolled on")
		}
		id := r.rollOf(n).id
		r.dice = []int{77}
		r.f.h.RaidRollChoice(r.sess[i], id, rollNeed)
		r.f.h.RaidRollChoice(r.sess[1-i], id, rollPass)
	}
	if len(r.f.cleared) != 1 || r.owns(0, "Fine Steel Sword") != 1 || r.owns(1, "Ring of Vox") != 1 {
		t.Fatalf("cleared %d", len(r.f.cleared))
	}
}

// second is another body of the same creature row beside the rig's.
func (r *raidLootRig) second() (*entity.NPC, map[entity.EntityID]bool) {
	two := *r.f.npc
	two.ServerID = r.f.npc.ServerID + 1
	npcs := map[entity.EntityID]*entity.NPC{r.f.npc.ServerID: r.f.npc, two.ServerID: &two}
	lies := map[entity.EntityID]bool{r.f.npc.ServerID: true, two.ServerID: true}
	var mu sync.Mutex
	r.f.h.raid.npc = func(id entity.EntityID) *entity.NPC { return npcs[id] }
	r.f.h.corpseLies = func(id entity.EntityID) (time.Time, bool) {
		mu.Lock()
		defer mu.Unlock()
		return r.f.npc.DeathTime, lies[id]
	}
	r.f.h.clearCorpse = func(id entity.EntityID, _ time.Time) bool {
		mu.Lock()
		defer mu.Unlock()
		was := lies[id]
		lies[id] = false
		return was
	}
	return &two, lies
}

func (r *raidLootRig) killOf(n *entity.NPC) {
	one := r.f.npc
	r.f.npc = n
	r.kill(entity.LootNeedGreed)
	r.f.npc = one
	for i := 0; i < 500; i++ { // the worker may have taken the kill, and be rolling it yet
		ls := r.f.h.loots()
		ls.mu.Lock()
		done := ls.corpses[n.ServerID] != nil
		ls.mu.Unlock()
		if done {
			return
		}
		time.Sleep(time.Millisecond)
	}
	r.t.Fatal("the kill was never rolled")
}

// Four players roll, open, take all, take one, close and claim on two bodies at once, in every
// order, with the worker ticking: each item comes out once a body, no more and no fewer.
func TestTwoBodiesLootedAtOnceGiveEachItemOnce(t *testing.T) {
	for round := range 12 {
		r := newRaidLootRig(t, 4)
		var dice sync.Mutex
		rnd := rand.New(rand.NewSource(time.Now().UnixNano()))
		r.f.h.raid.intn = func(n int) int { dice.Lock(); defer dice.Unlock(); return rnd.Intn(n) }
		names := []string{"Fine Steel Sword", "Ring of Vox", "Rat Whisker"}
		r.item(names[0], 1, 12, 0, 5, 0, 1)
		r.item(names[1], 1, 7, 1, 0, 0, 1)
		r.item(names[2], 1, 0, 0, 0, 0, 1)
		two, _ := r.second()
		r.killOf(r.f.npc)
		r.killOf(two)
		ls := r.f.h.loots()
		if len(ls.rolls) != 4 {
			t.Fatalf("%d rolls open over two bodies, want 4", len(ls.rolls))
		}
		ls.mu.Lock()
		for _, c := range ls.corpses {
			c.raid.plain = true
		}
		var ids []int
		for id := range ls.rolls {
			ids = append(ids, id)
		}
		ls.mu.Unlock()
		var wg sync.WaitGroup
		for i, s := range r.sess {
			wg.Add(1)
			go func(i int, s *session.Session) {
				defer wg.Done()
				g := rand.New(rand.NewSource(time.Now().UnixNano() + int64(i)))
				for k := 0; k < 40; k++ {
					switch g.Intn(5) {
					case 0, 1:
						r.f.h.RaidRollChoice(s, ids[g.Intn(len(ids))], rollChoice(1+g.Intn(3)))
					case 2:
						r.f.h.OpenCorpse(s, []*entity.NPC{r.f.npc, two}[g.Intn(2)])
					case 3:
						r.f.h.HandleLootAll(s, nil)
					case 4:
						r.f.h.closeLoot(s)
					}
				}
			}(i, s)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 40; k++ {
				r.f.h.RaidTick(r.now)
			}
		}()
		wg.Wait()
		// the time runs out on what is left, then Ann takes everything
		r.f.h.RaidTick(r.now.Add(20 * time.Minute))
		r.f.h.RaidTick(r.now.Add(40 * time.Minute))
		for _, s := range r.sess {
			r.f.h.closeLoot(s)
		}
		for _, n := range []*entity.NPC{r.f.npc, two} {
			r.f.h.OpenCorpse(r.sess[0], n)
			r.f.h.HandleLootAll(r.sess[0], nil)
			r.f.h.closeLoot(r.sess[0])
		}
		for _, n := range names {
			total := 0
			for i := range r.p {
				total += r.owns(i, n)
			}
			if total != 2 {
				t.Fatalf("round %d: %d of %s from two bodies", round, total, n)
			}
		}
	}
}

// A second body opens while a roll is on, and while the first one's window is up.
func TestASecondBodyOpensWhileTheFirstRolls(t *testing.T) {
	r := newRaidLootRig(t, 2)
	r.item("Fine Steel Sword", 1, 12, 0, 5, 0, 1)
	r.item("Rat Whisker", 1, 0, 0, 0, 0, 1)
	two, _ := r.second()
	r.killOf(r.f.npc)
	r.killOf(two)
	for _, n := range []*entity.NPC{r.f.npc, two} {
		r.f.h.OpenCorpse(r.sess[0], n)
		r.f.h.HandleLootAll(r.sess[0], nil)
	}
	if n := r.owns(0, "Rat Whisker"); n != 2 {
		t.Fatalf("%d of the two bodies' trash", n)
	}
	if n := len(r.f.h.loots().rolls); n != 2 {
		t.Fatalf("%d rolls go on, want 2", n)
	}
}

// A roll nobody wants ends while a window is up on its body: the item comes onto the body, and
// the window must be sent again, or a take-all gives an item its client never shows.
func TestARollEndedShowsInAnOpenWindow(t *testing.T) {
	r := newRaidLootRig(t, 2)
	r.item("Fine Steel Sword", 1, 12, 0, 5, 0, 1)
	r.item("Rat Whisker", 1, 0, 0, 0, 0, 1)
	r.kill(entity.LootNeedGreed)
	id := r.rollOf("Fine Steel Sword").id
	r.f.h.OpenCorpse(r.sess[0], r.f.npc)
	r.drain()
	r.f.h.RaidRollChoice(r.sess[0], id, rollPass)
	r.f.h.RaidRollChoice(r.sess[1], id, rollPass)
	shown := int64(1)
	for _, m := range r.msgs(0) {
		if opOf(m) == protocol.OpcodeLoot {
			shown = lootCount(t, m)
		}
	}
	r.f.h.HandleLootAll(r.sess[0], nil)
	got := r.owns(0, "Fine Steel Sword") + r.owns(0, "Rat Whisker")
	if int64(got) != shown {
		t.Fatalf("the window showed %d, the server gave %d", shown, got)
	}
}

// A restart keeps an unopened body's coins, and that nobody has opened it.
func TestAnUnopenedBodyKeepsItsCoinsOverARestart(t *testing.T) {
	r := newRaidLootRig(t, 2)
	auditCoins(r, 4)
	r.kill(entity.LootNeedGreed)
	was := keepWindows.Load()
	keepWindows.Store(r.f.h)
	defer keepWindows.Store(was)
	r.f.h.heardKillRight(entity.KillCredit{NPCID: r.f.npc.ServerID, Died: r.f.npc.DeathTime,
		Players: []entity.KillPlayer{{ServerID: r.p[0].CharServerID}, {ServerID: r.p[1].CharServerID}}})
	kept := KeepCorpses()
	r.f.h.loots().corpses = map[entity.EntityID]*corpse{}
	if RestoreCorpses(kept) != 1 {
		t.Fatal("not restored")
	}
	if c := r.corpse(); c == nil || c.tunar != 4 || c.opened {
		t.Fatalf("restored %+v", c)
	}
}
