package entity

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/cutscene"
)

// The client may never have negotiated cutscenes. A raider who was there
// when the King was pulled still owns their way back into that same fight.
func TestIcetombRezDuringPull(t *testing.T) {
	for _, path := range []string{"spell", "self", "signpost"} {
		t.Run(path, func(t *testing.T) {
			r, in, king := icetombRaidRig(t, 2)
			w, p, s := r.w, r.ps[1], r.ss[1]
			w.dungeons.defs[in.def].Intro = &cutscene.Scene{}
			king.CurrentEnemy = r.ps[0].ServerID
			w.stepIcetombRaidLocked(in, r.now)
			if !in.raidPull[p.CharServerID] || in.intro.Seen[p.CharServerID] {
				t.Fatal("expected a pull member without an intro acknowledgement")
			}
			p.noteRezChance(100, r.now)
			p.Debt = 100
			if path == "spell" {
				p.HP, p.DiedAt = 0, r.now
				w.offerRezLocked(r.ps[0], p, "Revive", 50, r.now)
			}
			w.PlaceRespawn(p.ServerID, 5000, 50, 5000, 0)
			var world uint8
			var x, y, z float32
			var ok bool
			wantDebt := 50
			wantHP, wantPower := p.MaxHPNow()/5, 0
			switch path {
			case "spell":
				world, x, y, z, ok = w.TakeRezReturn(s, true, r.now)
			case "self":
				w.offerRezChoiceLocked(s, p, "Renewal", 50, r.now)
				var did RezChoice
				world, x, y, z, did = w.TakeRezChoice(s, p.RezReturn.Box, 0, r.now)
				ok = did == RezChoseBack
			case "signpost":
				wantHP, wantPower = p.HP, p.Power
				world, x, y, z, ok = w.TakeDeathPlace(s, r.now)
				wantDebt = 100
			}
			if !ok || world != 20 || p.Instance != in.id {
				t.Fatalf("return failed: ok=%v world=%d instance=%d", ok, world, p.Instance)
			}
			placed, _, ok := w.PlaceRespawn(p.ServerID, x, y, z, world)
			if !ok || placed.Instance != in.id || placed.HP != wantHP || placed.Power != wantPower ||
				placed.Rez.Placed || placed.Debt != wantDebt || in.intro.Seen[p.CharServerID] || len(in.intro.Viewers) != 0 {
				t.Fatalf("after return: instance=%d hp=%d power=%d debt=%d rez=%+v", placed.Instance, placed.HP, placed.Power, placed.Debt, placed.Rez)
			}
		})
	}
}

func TestIcetombRezRefusalKeepsChance(t *testing.T) {
	r, in, king := icetombRaidRig(t, 2)
	w, p, s := r.w, r.ps[1], r.ss[1]
	// The previous death was in this copy, but this player missed the new pull.
	p.noteRezChance(100, r.now)
	p.Debt, p.Power = 100, 75
	w.PlaceRespawn(p.ServerID, 5000, 50, 5000, 0)
	chance, hp := p.Rez, p.HP
	w.dungeons.defs[in.def].Intro = &cutscene.Scene{}
	in.intro.Seen = map[uint32]bool{p.CharServerID: true}
	king.CurrentEnemy = r.ps[0].ServerID
	w.stepIcetombRaidLocked(in, r.now)
	king.CurrentEnemy = 0 // the King may drop his target during a phase
	if why := w.raidEntryRefusalLocked(in, p.CharServerID); !strings.Contains(why, "in progress") {
		t.Errorf("previous visitor could replace a pull member: %q", why)
	}
	check := func() {
		t.Helper()
		if p.Rez != chance || p.Debt != 100 || p.HP != hp || p.Power != 75 || p.Instance != 0 || p.RezReturn.waiting(r.now) {
			t.Fatalf("refused return spent the chance or changed the player: rez=%+v debt=%d hp=%d power=%d instance=%d", p.Rez, p.Debt, p.HP, p.Power, p.Instance)
		}
	}
	w.offerRezLocked(r.ps[0], p, "Revive", 50, r.now)
	if _, _, _, _, ok := w.TakeRezReturn(s, true, r.now); ok {
		t.Fatal("spell admitted a nonmember")
	}
	check()
	w.offerRezChoiceLocked(s, p, "Renewal", 50, r.now)
	if _, _, _, _, did := w.TakeRezChoice(s, p.RezReturn.Box, 0, r.now); did != RezChoiceNone {
		t.Fatal("refused self rez counted as an answer")
	}
	check()
	if _, _, _, _, ok := w.TakeDeathPlace(s, r.now); ok {
		t.Fatal("signpost admitted a nonmember")
	}
	check()
	w.icetombResetRaidLocked(in, king)
	if _, _, _, _, ok := w.TakeDeathPlace(s, r.now); !ok || p.Instance != in.id {
		t.Fatal("could not retry after reset")
	}
}

func TestIcetombRezStillChecksCap(t *testing.T) {
	r, in, king := icetombRaidRig(t, heroicRaidCap)
	king.CurrentEnemy = r.ps[0].ServerID
	r.w.stepIcetombRaidLocked(in, r.now)
	const extra = 12345
	in.raidPull[extra] = true
	if why := r.w.raidEntryRefusalLocked(in, extra); !strings.Contains(why, "already has") {
		t.Fatalf("pull roster bypassed capacity: %q", why)
	}
}
