package entity

import (
	"bytes"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// A GM's #testmode (a GM's petition 1272): a creature hitting it to
// death leaves it at 1 HP every time, no death, no debt, the creature still on
// it; the control: with it off the same blows kill.
func TestAGMInTestModeTakesTheHitsAndLives(t *testing.T) {
	f := newDeathFixture(t)
	f.p.HP = f.p.MaxHP
	if on, ok := f.w.ToggleGMTestMode(f.p.ServerID); !on || !ok {
		t.Fatalf("test mode on: %v %v", on, ok)
	}
	f.w.mu.Lock()
	for i := 0; i < 20; i++ { // twenty blows, each a death without it
		f.w.npcAttackPlayer(f.killer, f.p.ServerID, f.t0)
	}
	f.w.mu.Unlock()
	if f.p.HP != 1 || f.p.respawnPending() || f.p.Debt != 0 || f.died() != 0 {
		t.Fatalf("in test mode: HP %d, dead %v, debt %d, 0x005E %d", f.p.HP, f.p.respawnPending(), f.p.Debt, f.died())
	}
	if f.killer.CurrentEnemy != f.p.ServerID {
		t.Error("the creature let go of a GM in test mode")
	}
	if on, _ := f.w.ToggleGMTestMode(f.p.ServerID); on {
		t.Fatal("test mode did not toggle off")
	}
	f.kill(t)
	if !f.p.IsDead() || !f.p.respawnPending() {
		t.Fatalf("test mode off: HP %d, dead %v", f.p.HP, f.p.respawnPending())
	}
}

// Tank profiles override the stats read by combat and the stat channel.
// Switching or toggling off restores any stats the new profile leaves alone.
func TestATankProfileOverridesStats(t *testing.T) {
	w := NewWorld()
	p := &Player{ServerID: 7, Name: "Gm", Level: 60, Agi: 120, AC: 300, Wis: 150,
		FireR: 10, ColdR: 20, PoisonR: 30, DiseaseR: 40, LightningR: 50, ArcaneR: 60}
	p.Mods.Agi = -10
	p.Mods.AC = 50
	p.Mods.FR = 40
	p.Mods.AR = -20
	p.sporePR = 12
	w.Players[p.ServerID] = p
	agi, ac := p.StatNow(StatAgi), p.StatNow(StatAC)
	resistStats := [...]Stat{StatFR, StatCR, StatPR, StatDR, StatLR, StatAR}
	var baseResists [len(resistStats)]int
	for i, st := range resistStats {
		baseResists[i] = p.StatNow(st)
	}
	for _, c := range []struct{ n, want, agi, ac, resist int }{
		{1, 1, 400, 1000, 0},
		{2, 2, 400, 2000, 0},
		{3, 3, 400, 3000, 0},
		{3, 0, agi, ac, 0},
		{4, 4, 400, 4000, 0},
		{4, 0, agi, ac, 0},
		{5, 5, 600, 7000, 315},
		{4, 4, 400, 4000, 0},
		{5, 5, 600, 7000, 315},
		{5, 0, agi, ac, 0},
		{1, 1, 400, 1000, 0},
		{0, 0, agi, ac, 0},
	} {
		p.StatsDirty = false
		now, ok := w.SetTankProfile(p.ServerID, c.n)
		if !ok || now != c.want {
			t.Fatalf("#tankprofile%d: profile %d, want %d", c.n, now, c.want)
		}
		if gotAgi, gotAC := p.StatNow(StatAgi), p.StatNow(StatAC); gotAgi != c.agi || gotAC != c.ac {
			t.Errorf("profile %d: AGI %d AC %d, want %d and %d", now, gotAgi, gotAC, c.agi, c.ac)
		}
		if !p.StatsDirty {
			t.Errorf("profile %d: expected a stat update", now)
		}
		for i, st := range resistStats {
			want := c.resist
			if want == 0 {
				want = baseResists[i]
			}
			if got := p.StatNow(st); got != want {
				t.Errorf("profile %d: stat %d = %d, want %d", now, st, got, want)
			}
		}
	}
}

// A GM held at 1 HP by #testmode still takes the creature's melee proc on
// every hit (petition 1274: Lord Nagafen's Dragonfire stopped once the GM sat
// at 1 HP, the hit's would-be death ending the hit before its proc rolled);
// the control: out of test mode the first killing blow ends it, no proc after.
func TestATestModeGMStillTakesTheProcs(t *testing.T) {
	procs := func(testmode bool) int {
		f := newDeathFixture(t)
		f.killer.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{ProcChance: 100, ProcDamage: 50, ProcName: "Testfire"}}
		f.p.GMTestMode = testmode
		f.p.HP = 1
		f.sess.Queue().GetPending()
		f.w.mu.Lock()
		for i := 0; i < 5; i++ {
			f.w.npcAttackPlayer(f.killer, f.p.ServerID, f.t0)
		}
		f.w.mu.Unlock()
		n := 0
		want := []byte{'T', 0, 'e', 0, 's', 0, 't', 0, 'f', 0}
		for _, m := range f.sess.Queue().PeekPending() {
			if bytes.Contains(m.Data(), want) {
				n++
			}
		}
		return n
	}
	if n := procs(true); n < 5 {
		t.Errorf("in test mode at 1 HP: %d procs in 5 hits, want 5", n)
	}
	if n := procs(false); n != 0 {
		t.Errorf("out of test mode: %d procs after the killing blow", n)
	}
}
