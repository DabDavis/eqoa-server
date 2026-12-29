package entity

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
)

// batWorld is a world with bats' rows out of the world, of levels 25, 36 and 37, the 36
// in a plain bat's body, and one chain of two camps: 40 minutes up and 5 between, three
// bats each, a dead one replaced in 30 seconds, the draws of batRoll roll's.
func batWorld(t *testing.T, roll func() float64) (*World, []database.BatCamp) {
	t.Helper()
	old := batRoll
	batRoll = roll
	t.Cleanup(func() { batRoll = old })
	w := NewWorld()
	for i, lv := range []int{36, 25, 37} {
		n := &NPC{ServerID: EntityID(100 + i), Name: "Desmodus bat", Level: lv, HP: 100, MaxHP: 100, X: 9000, SpawnX: 9000, Z: 9000, SpawnZ: 9000, ModelID: 7}
		if i == 0 {
			n.ModelID = 3
		}
		w.NPCs[n.ServerID] = n
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	w.SetSpawnOnly(map[string]bool{"desmodus bat": true})
	camp := database.BatCamp{Chain: 1, NPC: "Desmodus bat", Y: 50, Radius: 20, Bats: 3, RespawnSeconds: 30, HuntMinutes: 150, UpMinutes: 40, GapMinutes: 5}
	one, two := camp, camp
	one.Ord, one.Name, one.X, one.Z, one.Level = 1, "one", 1000, 1000, 24
	two.Ord, two.Name, two.X, two.Z, two.Level = 2, "two", 5000, 5000, 36
	camps := []database.BatCamp{one, two}
	w.SetBatCamps(camps)
	return w, camps
}

func tickBats(w *World, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.TickCount = batCampTicks
	w.batCampSystem(now)
}

// campBats is the living bats of the camps and the carrier among them.
func campBats(w *World) (bats []*NPC, carrier *NPC) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, n := range w.NPCs {
		if n.campBat && !n.Dead {
			bats = append(bats, n)
			if n.batCarrier {
				carrier = n
			}
		}
	}
	return bats, carrier
}

func killBat(w *World, n *NPC) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.killNPC(n)
}

// batRound is the start of a round of the turns: the first camp's.
func batRound() time.Time {
	const round = int64(90 * time.Minute)
	return time.Unix(0, (time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC).UnixNano()/round+1)*round)
}

// The camps of a chain take turns by the clock, one at a time, with nothing between them;
// the rows themselves never stand in the world, each camp is of the level nearest its own
// in the body most of the rows wear, and no two bats come up on one another.
func TestTheBatCampsTakeTurns(t *testing.T) {
	w, _ := batWorld(t, rand.New(rand.NewSource(1)).Float64)
	at := batRound()
	for _, c := range []struct {
		in    time.Duration
		x     float32
		level int
	}{{time.Minute, 1000, 25}, {39 * time.Minute, 1000, 25}, {41 * time.Minute, 0, 0}, {46 * time.Minute, 5000, 37},
		{84 * time.Minute, 5000, 37}, {86 * time.Minute, 0, 0}, {91 * time.Minute, 1000, 25}} {
		tickBats(w, at.Add(c.in))
		bats, carrier := campBats(w)
		if c.x == 0 {
			if len(bats) != 0 {
				t.Errorf("%v in: %d bats between the camps", c.in, len(bats))
			}
			continue
		}
		if len(bats) != 3 || carrier != nil {
			t.Fatalf("%v in: %d bats, want 3; a carrier among the first %v", c.in, len(bats), carrier != nil)
		}
		for i, n := range bats {
			if distXZ(n.X, n.Z, c.x, c.x) > 20.1 || n.Level != c.level || n.ModelID != 7 || n.hiddenAt(at.Add(c.in)) || !n.Temporary {
				t.Errorf("%v in: a bat of level %d, body %d, at (%.0f, %.0f), hidden %v", c.in, n.Level, n.ModelID, n.X, n.Z, n.hiddenAt(at.Add(c.in)))
			}
			for _, o := range bats[:i] {
				if distXZ(n.X, n.Z, o.X, o.Z) < batApart {
					t.Errorf("%v in: two bats %.1f apart", c.in, distXZ(n.X, n.Z, o.X, o.Z))
				}
			}
		}
	}
	// a server started in the middle of a turn has the same camp up
	w2, _ := batWorld(t, rand.New(rand.NewSource(2)).Float64)
	tickBats(w2, at.Add(60*time.Minute))
	if bats, _ := campBats(w2); len(bats) != 3 || bats[0].Level != 37 {
		t.Errorf("started in the second's turn: %d bats", len(bats))
	}
}

// Every chain has its own camp up, and their turns do not all change at once.
func TestTheChainsRunBesideEachOther(t *testing.T) {
	w, camps := batWorld(t, rand.New(rand.NewSource(3)).Float64)
	for i := range camps {
		camps[i].Chain = i + 1
	}
	w.SetBatCamps(camps)
	at, both, one := batRound(), 0, 0
	for m := 0; m < 90; m++ {
		tickBats(w, at.Add(time.Duration(m)*time.Minute+time.Second))
		switch bats, _ := campBats(w); len(bats) {
		case 6:
			both++
		case 3:
			one++
		default:
			t.Fatalf("minute %d: %d bats", m, len(bats))
		}
	}
	if both < 65 || one < 15 {
		t.Errorf("both up %d minutes of 90, one %d", both, one)
	}
}

// A bat killed is replaced after its wait, and one that comes so may be the carrier, never
// two; the carrier's death takes every bat away, one in a fight too, and its own corpse,
// and none comes until the next camp's turn.
func TestTheCarriersDeathEndsTheCamp(t *testing.T) {
	src, sure := rand.New(rand.NewSource(4)), false
	w, _ := batWorld(t, func() float64 {
		if sure {
			return src.Float64() * 1e-9
		}
		return src.Float64()*.5 + .5
	})
	at := batRound().Add(time.Minute)
	tickBats(w, at)
	bats, _ := campBats(w)
	killBat(w, bats[0])
	tickBats(w, at.Add(time.Second))
	if bats, _ = campBats(w); len(bats) != 2 {
		t.Fatalf("replaced at once: %d bats", len(bats))
	}
	w.mu.Lock()
	sureRoll := batRoll
	batRoll = func() float64 { return src.Float64() }
	carried := w.rollCarrierLocked(w.batCamps.chains[0], w.batCamps.chains[0].camps[0], at) // no time hunted, no chance
	batRoll = sureRoll
	w.mu.Unlock()
	if carried {
		t.Fatal("a carrier for no time hunted")
	}
	sure = true
	tickBats(w, at.Add(32*time.Second))
	bats, carrier := campBats(w)
	if len(bats) != 3 || carrier == nil {
		t.Fatalf("after the wait: %d bats, carrier %v", len(bats), carrier)
	}
	for _, n := range bats {
		if n != carrier {
			killBat(w, n)
			break
		}
	}
	tickBats(w, at.Add(33*time.Second))
	tickBats(w, at.Add(64*time.Second))
	bats, _ = campBats(w)
	n := 0
	for _, b := range bats {
		if b.batCarrier {
			n++
		}
	}
	if len(bats) != 3 || n != 1 {
		t.Fatalf("%d bats and %d carriers, want 3 and 1", len(bats), n)
	}
	w.mu.Lock()
	for _, b := range bats {
		if b != carrier {
			b.CurrentEnemy = 77 // in a fight
			w.wakeNPCLocked(b)
		}
	}
	w.mu.Unlock()
	killBat(w, carrier)
	tickBats(w, at.Add(65*time.Second))
	if bats, _ = campBats(w); len(bats) != 0 {
		t.Errorf("the carrier dead, %d bats are left", len(bats))
	}
	w.mu.Lock()
	_, lies := w.NPCs[carrier.ServerID]
	w.mu.Unlock()
	if lies {
		t.Error("the carrier's corpse lies")
	}
	kept := w.KeepBats()
	tickBats(w, at.Add(20*time.Minute))
	if bats, _ = campBats(w); len(bats) != 0 {
		t.Error("the camp came back within its turn")
	}
	// a restart in that turn leaves it over, the camp come up before the state is back too
	w2, camps := batWorld(t, src.Float64)
	tickBats(w2, at.Add(20*time.Minute))
	w2.RestoreBats(kept)
	tickBats(w2, at.Add(21*time.Minute))
	if bats, _ = campBats(w2); len(bats) != 0 {
		t.Errorf("after a restart the camp over has %d bats", len(bats))
	}
	w2.SetBatCamps(camps) // nor does a GM's edit bring it back
	tickBats(w2, at.Add(22*time.Minute))
	if bats, _ = campBats(w2); len(bats) != 0 {
		t.Errorf("after an edit the camp over has %d bats", len(bats))
	}
	tickBats(w2, at.Add(46*time.Minute))
	if bats, _ = campBats(w2); len(bats) != 3 {
		t.Errorf("the next camp has %d bats", len(bats))
	}
}

// A carrier whose corpse was emptied and gone before the camp was looked at again ends it
// all the same.
func TestACarrierLootedAtOnceEndsTheCamp(t *testing.T) {
	w, _ := batWorld(t, rand.New(rand.NewSource(10)).Float64)
	at := batRound().Add(time.Minute)
	tickBats(w, at)
	id := w.MakeBatCarrier(1)
	w.mu.Lock()
	n := w.NPCs[id]
	w.killNPC(n)
	w.removeNPCLocked(n)
	w.mu.Unlock()
	tickBats(w, at.Add(time.Second))
	if bats, _ := campBats(w); len(bats) != 0 {
		t.Errorf("%d bats are left", len(bats))
	}
}

// A carrier that leaves with its camp unkilled gives back the time hunted for it, and a
// keep restart carries that time.
func TestAnUnkilledCarrierGivesItsTimeBack(t *testing.T) {
	src := rand.New(rand.NewSource(5))
	w, _ := batWorld(t, func() float64 { return src.Float64() * 1e-9 })
	at := batRound()
	tickBats(w, at.Add(38*time.Minute))
	w.mu.Lock()
	w.batCamps.hunted = 100
	w.mu.Unlock()
	bats, _ := campBats(w)
	killBat(w, bats[0])
	tickBats(w, at.Add(38*time.Minute+time.Second))
	tickBats(w, at.Add(38*time.Minute+40*time.Second))
	if _, carrier := campBats(w); carrier == nil {
		t.Fatal("no carrier")
	}
	if k := w.KeepBats(); math.Abs(k.Hunted-100-40./60) > .01 || w.batCamps.hunted != 0 {
		t.Errorf("a restart carries %.2f minutes, the clock says %.2f", k.Hunted, w.batCamps.hunted)
	}
	tickBats(w, at.Add(41*time.Minute))
	if bats, _ := campBats(w); len(bats) != 0 || math.Abs(w.batCamps.hunted-100-40./60) > .01 {
		t.Errorf("the camp gone: %d bats, %.2f minutes hunted", len(bats), w.batCamps.hunted)
	}
}

// The hunt is several hours however strong the hunters: 150 minutes of hunting on average
// for one bat a minute and for ten, seldom under one hour or over five.
func TestTheHuntIsSeveralHours(t *testing.T) {
	src := rand.New(rand.NewSource(6))
	for _, every := range []float64{1, .5, .1} { // minutes between the bats that come
		const hunts = 20000
		var sum float64
		short, long := 0, 0
		for i := 0; i < hunts; i++ {
			hunted := 0.
			for src.Float64() >= batCarrierChance(hunted, every, 150) {
				hunted += every
			}
			sum += hunted + every
			if hunted < 60 {
				short++
			}
			if hunted > 300 {
				long++
			}
		}
		if mean := sum / hunts; mean < 146 || mean > 154 {
			t.Errorf("a bat every %v minutes: %.0f minutes on average, want 150", every, mean)
		}
		if s, l := float64(short)/hunts, float64(long)/hunts; s > .14 || l > .055 {
			t.Errorf("a bat every %v minutes: %.3f under an hour, %.3f over five", every, s, l)
		}
	}
}

// A bat in a fight as its camp's time ends stays until the fight is over.
func TestAFightingBatOutstaysItsCamp(t *testing.T) {
	w, _ := batWorld(t, rand.New(rand.NewSource(7)).Float64)
	at := batRound()
	tickBats(w, at.Add(39*time.Minute))
	bats, _ := campBats(w)
	bat := bats[0]
	set := func(enemy EntityID) {
		w.mu.Lock()
		defer w.mu.Unlock()
		bat.CurrentEnemy = enemy
		w.wakeNPCLocked(bat)
	}
	set(77)
	tickBats(w, at.Add(41*time.Minute))
	if bats, _ := campBats(w); len(bats) != 1 || bats[0] != bat {
		t.Fatalf("after the camp's time: %d bats, want the one in the fight", len(bats))
	}
	tickBats(w, at.Add(46*time.Minute)) // the next camp comes up beside it
	if bats, _ := campBats(w); len(bats) != 4 {
		t.Errorf("%d bats, want the next camp's three and the one in the fight", len(bats))
	}
	set(0)
	tickBats(w, at.Add(47*time.Minute))
	if bats, _ := campBats(w); len(bats) != 3 {
		t.Errorf("the fight over: %d bats, want 3", len(bats))
	}
}

// The carrier hits 47 where the others hit 37, and a copy of it is no carrier.
func TestTheCarrierHitsHarder(t *testing.T) {
	n := &NPC{batCarrier: true, campBat: true}
	if got := n.meleeOut(37); got != 47 {
		t.Errorf("the carrier's hit for 37 is %d, want 47", got)
	}
	if got := (&NPC{campBat: true}).meleeOut(37); got != 37 {
		t.Errorf("another bat's is %d", got)
	}
	w := NewWorld()
	n.Name, n.HP, n.MaxHP = "Desmodus bat", 10, 10
	w.mu.Lock()
	defer w.mu.Unlock()
	if c := w.spawnCopyLocked(n, 1, 1, 1, 0, 0); c.batCarrier || c.campBat {
		t.Error("a GM's copy of the carrier is a carrier")
	}
}

// With the vampires locked no camp comes up; with no rows, none, and the GM's
// commands do nothing.
func TestNoBatCampsWithoutVampires(t *testing.T) {
	w, camps := batWorld(t, rand.New(rand.NewSource(8)).Float64)
	at := batRound().Add(time.Minute)
	lockFeatures(t, nil, content.Vampire)
	tickBats(w, at)
	if bats, _ := campBats(w); len(bats) != 0 {
		t.Errorf("vampires locked, %d bats", len(bats))
	}
	content.Use(nil)
	w.SetBatCamps(nil)
	tickBats(w, at)
	if bats, _ := campBats(w); len(bats) != 0 || w.BatCampsRun() || w.EndBatCamp(1) || w.MakeBatCarrier(1) != 0 || w.KeepBats() != nil {
		t.Error("no rows, and there are camps")
	}
	// a GM's: one brought up, its carrier made, and ended
	w.SetBatCamps(camps)
	if _, ok := w.StartBatCamp(9, at); ok {
		t.Error("a camp that is not there came up")
	}
	if c, ok := w.StartBatCamp(2, at); !ok || c.Name != "two" {
		t.Fatal("the second did not come up")
	}
	id := w.MakeBatCarrier(2)
	if st, _ := w.BatCamps(at); id == 0 || len(st) != 1 || st[0].Carrier != id || st[0].Bats != 3 || st[0].Camp.Ord != 2 || st[0].Next.Ord != 2 {
		t.Errorf("the camps: %+v, carrier made %d", st, id)
	}
	if w.EndBatCamp(1) || !w.EndBatCamp(2) {
		t.Error("the camp up was not ended, or another was")
	}
	tickBats(w, at.Add(time.Second))
	if bats, _ := campBats(w); len(bats) != 0 {
		t.Error("an ended camp has bats")
	}
}

// The carrier's kill says so to everyone it counts for, the group near with it, and any
// other bat's says there are camps.
func TestTheCarriersKillIsTold(t *testing.T) {
	r := newRaidRig(t, 3, 30)
	r.form(3)
	var heard []KillCredit
	r.w.OnKill(func(k KillCredit) { heard = append(heard, k) })
	r.p[2].X = 1000 + KillShareRange + 50 // far off
	kill := func(id EntityID, carrier bool) KillCredit {
		n := r.fight(id, 0)
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		n.campBat, n.batCarrier = true, carrier
		r.w.killNPC(n)
		r.w.creditKillLocked(r.sess[0], r.p[0], n)
		return heard[len(heard)-1]
	}
	if k := kill(9800, true); !k.BatCarrier || k.BatCamps || len(k.Players) != 2 {
		t.Errorf("the carrier, no camps: %v %v, %d players", k.BatCarrier, k.BatCamps, len(k.Players))
	}
	r.w.SetBatCamps([]database.BatCamp{{Ord: 1, NPC: "none", Bats: 1, HuntMinutes: 150, UpMinutes: 40, GapMinutes: 5}})
	if k := kill(9801, false); k.BatCarrier || !k.BatCamps {
		t.Errorf("another bat: %v %v", k.BatCarrier, k.BatCamps)
	}
}
