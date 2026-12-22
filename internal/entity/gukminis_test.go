package entity

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

type miniRig struct {
	*dungeonsRig
	in *dungeonInst
	b  *NPC
	f  *gukMini
}

func newMiniDungeon(t *testing.T, shard string, count int) *dungeonsRig {
	t.Helper()
	r := gukWardRigWithPlayers(t, shard, count)
	w := r.w
	add := func(id EntityID, name string, dx, dz float32) {
		if n := w.NPCs[id]; n != nil {
			n.MaxHP, n.HP = 10000, 10000
			return
		}
		n := &NPC{ServerID: id, World: 14, X: 1000 + dx, Y: 50, Z: 1000 + dz, Level: 60, HP: 10000, MaxHP: 10000, Name: name}
		n.SpawnX, n.SpawnY, n.SpawnZ = n.X, n.Y, n.Z
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(id, n.X, n.Z)
	}
	for id := range gukTimers {
		add(id, fmt.Sprintf("test %d", id), 0, 0)
	}
	add(165973, "froglok vis knight", -1.7, -2.7)
	add(165976, "froglok vis knight", 1.9, -2.7)
	add(mummyRow, "mummified minion", 1, 2)
	add(chareekRow, "Chareek", 0, 0)
	w.SetCreaturePets([]database.NPCPetRow{{Owner: "#166029", TemplateRow: uint32(mummyRow), Count: 1}})
	for _, p := range r.ps {
		p.Speed, p.HP, p.MaxHP = RunSpeed, 10000, 10000
	}
	return r
}

func miniByRow(t *testing.T, w *World, in *dungeonInst, row EntityID) *NPC {
	t.Helper()
	for _, id := range in.npcs {
		if n := w.NPCs[id]; n != nil && n.CopyOf == row {
			return n
		}
	}
	t.Fatalf("no copy of %d", row)
	return nil
}
func openMini(t *testing.T, row EntityID, count int) *miniRig {
	t.Helper()
	r := newMiniDungeon(t, "heirloom", count)
	if count > 1 {
		r.group(r.ps...)
	}
	in := enterGukWard(t, r, 0)
	b := miniByRow(t, r.w, in, row)
	if b.gukMini == nil {
		t.Fatalf("missing mini %d", row)
	}
	m := &miniRig{r, in, b, b.gukMini}
	for i, p := range r.ps {
		if i > 0 {
			enterGukWard(t, r, i)
		}
		if p.Instance != in.id {
			t.Fatal("party did not enter together")
		}
		m.put(i, float32(i)*2, 2)
	}
	return m
}
func (r *miniRig) pull() {
	r.w.addThreatLocked(r.b, r.ps[0].ServerID, 100)
	r.now = r.f.Next.Add(-time.Duration(gukTimers[r.b.CopyOf].first) * time.Second)
}
func fightMini(t *testing.T, row EntityID, count int) *miniRig {
	t.Helper()
	r := openMini(t, row, count)
	r.pull()
	return r
}
func (r *miniRig) step(d time.Duration) {
	r.now = r.now.Add(d)
	r.w.encounterSystem(r.now)
}
func (r *miniRig) due()                    { r.step(r.f.At.Sub(r.now)) }
func (r *miniRig) next()                   { r.step(r.f.Next.Sub(r.now)) }
func (r *miniRig) at(i int, s gukSpot)     { r.w.putAtLocked(r.ps[i], 14, s.X, s.Y, s.Z) }
func (r *miniRig) put(i int, x, z float32) { r.at(i, gukSpot{r.b.X + x, r.b.Y, r.b.Z + z}) }
func (r *miniRig) move(n *NPC, s gukSpot) {
	r.w.SpatialIndex.Update(n.ServerID, n.X, n.Z, s.X, s.Z)
	n.X, n.Y, n.Z = s.X, s.Y, s.Z
}
func (r *miniRig) noMarks(t *testing.T) {
	t.Helper()
	for _, n := range r.w.NPCs {
		if n.gukProp == r.f {
			t.Errorf("stale %s", n.Name)
		}
	}
	for _, p := range r.ps {
		if _, ok := p.gukEffects[r.f]; ok {
			t.Errorf("stale effect on %s", p.Name)
		}
	}
}

func TestGukMiniScope(t *testing.T) {
	r := newMiniDungeon(t, "heirloom", 2)
	in := enterGukWard(t, r, 0)
	if len(in.gukMinis) != 16 {
		t.Fatalf("got %d bindings", len(in.gukMinis))
	}
	if why, ok := r.w.DungeonEnter(r.ss[1], "guk", r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	other := r.w.dungeons.insts[r.ps[1].Instance]
	if len(other.gukMinis) != 0 || miniByRow(t, r.w, other, ambassadorRow).gukMini != nil || r.w.NPCs[ambassadorRow].gukMini != nil {
		t.Fatal("standard Guk or the template changed")
	}
	live := newMiniDungeon(t, "live", 1)
	if len(enterGukWard(t, live, 0).gukMinis) != 0 {
		t.Fatal("Live was changed")
	}
}

func TestGukMiniWarningsAndReset(t *testing.T) {
	rows := map[EntityID]struct {
		first, repeat int
		phase         gukPhase
	}{
		mugwerpRow: {8, 18, thunderOne}, vahkRow: {10, 16, maskPet}, trubRow: {8, 16, formation}, gukAgraRow: {7, 14, backMark},
		gnawtoothRow: {10, 18, biteWindup}, maerikRow: {8, 18, vial}, templarRow: {14, 14, shieldTurn},
		wardenRow: {18, 18, shackles}, captainRow: {18, 18, threeBeats}, invokerRow: {14, 14, jadeFirst},
		cabalisRow: {16, 16, staffRaised}, channelerRow: {15, 15, stolenBreath}, gathererRow: {18, 18, quickHarvest}, devoutRow: {15, 15, spores},
	}
	for row, tt := range rows {
		t.Run(string(tt.phase), func(t *testing.T) {
			r := fightMini(t, row, 2)
			f := r.f
			r.step(time.Duration(tt.first)*time.Second - time.Nanosecond)
			if f.Phase != idleGuk {
				t.Fatal("early warning")
			}
			r.step(3 * time.Second) // stalled server
			if f.Phase != tt.phase || f.Next.Sub(r.now) != time.Duration(tt.repeat)*time.Second || !f.At.After(r.now) || len(f.Marks) == 0 {
				t.Fatalf("wrong warning at late tick: %+v", f.gukPull)
			}
			r.w.giveUpLocked(r.b)
			if f.gukPull != nil {
				t.Fatal("old pull still active")
			}
			r.noMarks(t)
			r.pull()
			if f.Phase != idleGuk || f.Next.Sub(r.now) != time.Duration(tt.first)*time.Second {
				t.Fatal("bad repull")
			}
		})
	}
}
