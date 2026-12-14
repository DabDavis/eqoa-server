package handlers

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

type lavaFixture struct {
	*questFixture
	site  *lavaSite
	quest int
	paid  []int
	drops []int
}

func newLavaFixture(t *testing.T, id int) *lavaFixture {
	t.Helper()
	f := &lavaFixture{questFixture: newQuestFixture(t), site: lavaRoute(id), quest: id}
	q, w, p, a := f.qe, f.tw.w, f.tw.p, f.site
	q.Stop()
	p.HP, p.MaxHP, p.World, p.X, p.Z = 100, 100, 3, a.x, a.z
	cost := "701135"
	f.paid = []int{701135}
	if a.boss == lavaMega {
		cost = "701131, 701132, 701133"
		f.paid = []int{701131, 701132, 701133}
	}
	for _, pid := range append(f.paid, a.drop) {
		generated := f.pattern(fmt.Sprintf("Lavastorm piece %d", pid), 20)
		f.exec("UPDATE itempattern SET patternid=? where patternid=?", pid, generated)
	}
	f.exec("INSERT INTO quests (questid,name,enabled,giver) VALUES (?, 'Lava',1,'Istra')", id)
	f.exec("INSERT INTO queststeps (questid,step,kind,items,world,x,z,radius,journal) VALUES (?,?,'reach',?,3,?,?,40,'Set down the offering')", id, a.reach, cost, p.X, p.Z)
	f.exec("INSERT INTO queststeps (questid,step,kind,target,items,count,chance,journal) VALUES (?,?,'loot',?,?,1,1,'Find its drop')", id, a.reach+1, a.name, fmt.Sprint(a.drop))
	f.exec("INSERT INTO queststeps (questid,step,kind,target,items,journal) VALUES (?,?,'give','Istra',?,'Return the drop')", id, a.reach+2, fmt.Sprint(a.drop))
	f.exec("INSERT INTO charquests (serverid,questid,step,count,done,slot) VALUES (?,?,?,0,0,1)", f.sid, id, a.reach)
	if err := q.Reload(); err != nil {
		t.Fatal(err)
	}
	q.ReloadCharacter(f.sid)
	q.drop = func(n entity.EntityID, _ time.Time, rec database.CharInventoryEntry, ahead bool) {
		if ahead {
			t.Error("unearned drop")
		}
		f.drops = append(f.drops, rec.Pattern.PatternID)
	}
	q.roll = func() float64 { return 0 }
	roots := map[string]bool{}
	root := func(id entity.EntityID, name string) {
		n := &entity.NPC{ServerID: id, Name: name, World: 3, SpawnX: a.x, SpawnY: 34, SpawnZ: a.z, X: a.x, Y: 34, Z: a.z, MaxHP: 600, HP: 600, Level: 60, Size: 1}
		w.NPCs[id] = n
		w.SpatialIndex.Insert(id, n.X, n.Z)
		roots[strings.ToLower(name)] = true
	}
	root(a.boss, a.name)
	if a.boss == lavaImp {
		for n := entity.EntityID(121428); n <= 121432; n++ {
			root(n, "gargoyle patroller")
		}
	}
	w.SetSpawnOnly(roots)
	for _, pid := range f.paid {
		f.own(pid, 1)
	}
	return f
}

func (f *lavaFixture) run() *lavaRun {
	f.t.Helper()
	r := f.qe.lava[f.site.boss]
	if r == nil {
		f.t.Fatal("no paid run")
	}
	return r
}

func (f *lavaFixture) credit(id entity.EntityID) entity.KillCredit {
	f.t.Helper()
	n := f.tw.w.NPCs[id]
	n.Dead, n.HP, n.DeathTime = true, 0, time.Now()
	// This helper sends the notice directly. Mirror factionKillLocked opening
	// the eligible boss corpse, leaving all temporary helpers unlootable.
	if strings.EqualFold(n.Name, f.site.name) {
		n.NoLoot = false
	}
	k := entity.KillCredit{World: 3, NPCID: id, NPCName: n.Name, OriginalRow: n.CopyOf, Died: n.DeathTime, Players: []entity.KillPlayer{{ServerID: f.sid, Session: f.tw.s, Name: f.tw.p.Name}}}
	f.qe.killed(k)
	return k
}

func (f *lavaFixture) expect(step, charges int) {
	f.t.Helper()
	if got, _ := f.progress(f.quest); got != step {
		f.t.Fatalf("quest %d step %d want %d", f.quest, got, step)
	}
	for _, pid := range f.paid {
		if f.held(pid) != charges {
			f.t.Fatalf("cost %d remaining %d want %d", pid, f.held(pid), charges)
		}
	}
}

func TestLavaOresToThreeWaves(t *testing.T) {
	for _, id := range []int{101068, 101077} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			f := newLavaFixture(t, id)
			q := f.qe
			q.checkReach()
			f.expect(5, 0)
			r := f.run()
			q.checkReach()
			if len(r.live) != 2 {
				t.Fatal("duplicate or incomplete wave")
			}
			q.killed(entity.KillCredit{World: 3, NPCID: 9678, OriginalRow: lavaMega, NPCName: f.site.name, Players: []entity.KillPlayer{{ServerID: f.sid}}})
			if len(f.drops) != 0 {
				t.Fatal("another boss advanced the quest")
			}
			for wave := 1; wave <= 3; wave++ {
				if len(r.live) != 2 || r.boss != 0 || r.tier != wave {
					t.Fatalf("bad wave %d: %+v", wave, r)
				}
				var first entity.EntityID
				for x := range r.live {
					first = x
					break
				}
				k := f.credit(first)
				q.killed(k)
				if len(r.live) != 1 || !r.next.IsZero() {
					t.Fatal("duplicate counted")
				}
				for x := range r.live {
					f.credit(x)
					break
				}
				if r.next.IsZero() {
					t.Fatalf("no next wave after %d", wave)
				}
				q.lavaTickLocked(r.next.Add(-time.Millisecond))
				if len(r.live) > 0 {
					t.Fatal("wave started early")
				}
				q.lavaTickLocked(r.next)
			}
			if r.boss == 0 || len(r.live) != 1 {
				t.Fatal("missing final")
			}
			k := f.credit(r.boss)
			q.killed(k)
			q.checkReach()
			if len(f.drops) != 1 || f.drops[0] != 701134 || len(q.lava) > 0 {
				t.Fatalf("drops %v, active %d", f.drops, len(q.lava))
			}
			f.expect(5, 0)
			q.checkWaiting()
			if f.held(701134) != 0 {
				t.Fatal("auto-paid while corpse available")
			}
			f.own(701134, 1)
			q.Looted(f.tw.s, f.tw.p, 701134, 1)
			q.checkWaiting()
			f.expect(6, 0)
			if len(q.lavaClaims) != 0 || f.held(701134) != 1 {
				t.Fatal("claim remained after pickup")
			}
		})
	}
}

func TestLavaPatrolAndLostCorpse(t *testing.T) {
	for _, id := range []int{101058, 101087} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			f := newLavaFixture(t, id)
			q := f.qe
			q.checkReach()
			f.expect(3, 0)
			r := f.run()
			if len(r.live) != 5 {
				t.Fatal("missing patrol")
			}
			draws := 0
			q.roll = func() float64 {
				draws++
				if draws <= 3 {
					return .10
				}
				return .099
			}
			for i := 0; i < 4; i++ {
				var n entity.EntityID
				for x := range r.live {
					n = x
					break
				}
				k := f.credit(n)
				q.killed(k)
				if i < 3 {
					if r.boss != 0 || len(r.live) != 4 {
						t.Fatal("forced miss did not leave four")
					}
					q.lavaTickLocked(time.Now().Add(61 * time.Second))
					if len(r.live) != 5 {
						t.Fatal("no replacement")
					}
				}
			}
			if len(r.live) != 1 || r.boss == 0 || draws != 4 {
				t.Fatalf("after 4 patrol kills: %+v, rolls %d", r, draws)
			}
			f.credit(r.boss)
			if len(f.drops) != 1 || f.drops[0] != 701136 {
				t.Fatalf("wrong quest loot %v", f.drops)
			}
			// A rolling restart can keep the actual corpse but forget the run.
			w := f.tw.w
			kept := w.KeepCopies()
			if len(kept) != 1 || kept[0].ID != uint32(r.boss) {
				t.Fatal("expected only the eligible boss corpse to survive")
			}
			w.DespawnNPC(r.boss)
			restored, lost := w.RestoreCopies(kept)
			if lost != 0 || restored[r.boss] == 0 {
				t.Fatal("restart lost the protector")
			}
			q.lavaClaims = nil
			q.ReloadCharacter(f.sid)
			q.checkWaiting()
			if f.held(701136) != 0 {
				t.Fatal("replaced a still-lootable brain")
			}
			w.DespawnNPC(restored[r.boss])
			q.checkReach()
			if len(q.lava) != 0 {
				t.Fatal("same paid step summoned again")
			}
			q.checkWaiting()
			q.checkWaiting()
			f.expect(4, 0)
			if f.held(701136) != 1 {
				t.Fatalf("recovered %d brains", f.held(701136))
			}
		})
	}
}

func TestLavaFailureWipeAndMissingSpawn(t *testing.T) {
	f := newLavaFixture(t, 101068)
	q := f.qe
	n := f.tw.w.NPCs[lavaMega]
	delete(f.tw.w.NPCs, lavaMega)
	q.checkReach()
	f.expect(4, 1)
	f.tw.w.NPCs[lavaMega] = n
	q.handInFault = func(int) error { return errors.New("forced transaction failure") }
	q.checkReach()
	f.expect(4, 1)
	if len(q.lava) != 0 || len(f.questCopies()) != 0 {
		t.Fatal("partial payment left a fight")
	}
	q.handInFault = nil
	q.checkReach()
	r := f.run()
	if _, ok := q.lavaJoinLocked(f.site, &entity.Player{CharServerID: f.sid + 1}, time.Now()); ok {
		t.Fatal("unrelated party admitted")
	}
	for id := range r.live {
		f.tw.w.DespawnNPC(id)
		break
	}
	now := time.Now()
	q.lavaTickLocked(now)
	q.lavaTickLocked(now.Add(11 * time.Second))
	if len(q.lava) > 0 || r.tier != 1 || len(f.drops) > 0 {
		t.Fatal("disappearance counted")
	}
	q.checkReach()
	f.expect(5, 0)
	r = f.run()
	f.tw.p.HP = 0
	q.lavaTickLocked(now)
	q.lavaTickLocked(now.Add(61 * time.Second))
	if len(q.lava) != 0 || len(r.live) != 0 {
		t.Fatal("wipe not cleaned up")
	}
	f.tw.p.HP = 100
	q.checkReach()
	f.expect(5, 0)
	if f.run().tier != 1 {
		t.Fatal("wipe skipped wave")
	}
}

func TestLavaMixedRoutesAndFullPack(t *testing.T) {
	f := newLavaFixture(t, 101058)
	q := f.qe
	f.exec("INSERT INTO quests (questid,name,enabled,giver) VALUES (101087,'Other path',1,'Other')")
	f.exec("INSERT INTO queststeps (questid,step,kind,target,items,count,chance,journal) SELECT 101087,step,kind,target,items,count,chance,journal FROM queststeps WHERE questid=101058 AND step>=3")
	other := &entity.Player{CharServerID: f.sid + 500, Name: "Paid"}
	f.exec("INSERT INTO charquests (serverid,questid,step,count,done,slot) VALUES (?,101087,3,0,0,1)", other.CharServerID)
	if err := q.Reload(); err != nil {
		t.Fatal(err)
	}
	q.checkReach()
	r := f.run()
	q.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{other, f.tw.p} }
	joined, ok := q.lavaJoinLocked(f.site, other, time.Now())
	if !ok || joined != r {
		t.Fatal("two routes did not share the patrol")
	}
	r.members[other.CharServerID] = true
	for id := range r.live {
		f.credit(id)
		break
	}
	if r.boss == 0 {
		t.Fatal("missing protector")
	}
	late := &entity.Player{CharServerID: f.sid + 501}
	if _, ok := q.lavaJoinLocked(f.site, late, time.Now()); ok {
		t.Fatal("allowed joining after boss appeared")
	}
	n := f.tw.w.NPCs[r.boss]
	n.HP, n.Dead, n.DeathTime = 0, true, time.Now()
	got := map[uint32]int{}
	q.dropFor = func(_ entity.EntityID, _ time.Time, who uint32, rec database.CharInventoryEntry) { got[who]++ }
	k := entity.KillCredit{World: 3, NPCID: r.boss, NPCName: n.Name, OriginalRow: n.CopyOf, Died: n.DeathTime, Players: []entity.KillPlayer{{ServerID: other.CharServerID}, {ServerID: f.sid, Session: f.tw.s}, {ServerID: late.CharServerID}}}
	q.killed(k)
	q.killed(k)
	if len(got) != 2 || got[f.sid] != 1 || got[other.CharServerID] != 1 {
		t.Fatalf("wrong drops %v", got)
	}
	var count int
	if err := f.db.QueryRow("SELECT count FROM charquests WHERE serverid=? AND questid=101087", other.CharServerID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("mate not protected: %d %v", count, err)
	}
	q.lavaClaims = nil
	f.tw.w.DespawnNPC(r.boss)
	item := f.fill(40)
	q.checkWaiting()
	f.expect(3, 0)
	if f.held(701136) > 0 {
		t.Fatal("paid a full pack")
	}
	f.drop(item)
	q.checkWaiting()
	f.expect(4, 0)
	if f.held(701136) != 1 {
		t.Fatal("no recovery")
	}
}

func TestLavaActivationIsOptIn(t *testing.T) {
	f := newLavaFixture(t, 101077)
	f.tw.w.SetSpawnOnly(nil)
	f.qe.checkReach()
	f.expect(5, 0)
	if len(f.qe.lava) != 0 || f.qe.raisedBehind(f.qe.cat.byID[f.quest], 5) {
		t.Fatal("activated on unconfigured shard")
	}
}
func TestLavaBrainReturnsToStatue(t *testing.T) {
	for _, id := range []int{101058, 101087} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			f := newLavaFixture(t, id)
			q, w, p := f.qe, f.tw.w, f.tw.p
			f.exec("UPDATE queststeps SET kind='reach', target='', world=3, x=7677.92, z=4788.25, radius=40 WHERE questid=? AND step=4", id)
			f.exec(`INSERT INTO queststeps (questid,step,kind,target,items,count,chance,journal,events)
				VALUES (?,5,'loot','Aktana the Flamekissed','701137',1,1,'Defeat Aktana.',
				'[{"on":"start","do":"spawn","npc":"Aktana the Flamekissed","hostile":true,"group":true,"minutes":30,"world":3,"x":7682,"y":54.125,"z":4782}]')`, id)
			if err := q.Reload(); err != nil {
				t.Fatal(err)
			}
			n := &entity.NPC{ServerID: 170000, Name: "Aktana the Flamekissed", World: 3, Level: 65, HP: 100, MaxHP: 100, Size: 1,
				SpawnX: 7682, SpawnY: 54.125, SpawnZ: 4782, X: 7682, Y: 54.125, Z: 4782}
			w.NPCs[n.ServerID] = n
			w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
			w.SetSpawnOnly(map[string]bool{"fire imp protector": true, "gargoyle patroller": true, "aktana the flamekissed": true})
			q.checkReach()
			r := f.run()
			for guard := range r.live {
				f.credit(guard)
				break
			}
			f.credit(r.boss)
			f.own(701136, 1)
			q.Looted(f.tw.s, p, 701136, 1)
			q.checkWaiting()
			q.checkReach()
			f.expect(4, 0)
			if f.held(701136) != 1 {
				t.Fatal("brain consumed before returning")
			}
			p.X, p.Y, p.Z = 7678, 54, 4788
			q.checkReach()
			q.checkReach()
			f.expect(5, 0)
			copies := 0
			for _, npc := range w.NPCs {
				if npc.Temporary && npc.CopyOf == n.ServerID && !npc.Dead {
					copies++
				}
			}
			if f.held(701136) != 0 || copies != 1 {
				t.Fatalf("brains remaining %d, Aktana spawns %d", f.held(701136), copies)
			}
		})
	}
}
