package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// werescale_test.go — the owner, 2026-12-10 (board 1627, #1600/#1601): every were
// form gives two thirds of its stats and hit points at level 30, rising in a
// straight line to all of them at 60.

func TestWereFormFiguresByLevel(t *testing.T) {
	base := StatMods{Str: 45, Sta: 45, MaxHP: 250, Int: -16, AC: 130}
	for _, c := range []struct {
		level         int
		str, hp, intl int
	}{
		{1, 30, 167, -11}, {30, 30, 167, -11}, {34, 32, 178, -11}, {45, 38, 208, -13}, {60, 45, 250, -16}, {65, 45, 250, -16},
	} {
		got := wereScaled(base, c.level)
		if got.Str != c.str || got.Sta != c.str || got.MaxHP != c.hp || got.Int != c.intl {
			t.Errorf("level %d: STR %d STA %d HP %d INT %d, want %d %d %d %d", c.level, got.Str, got.Sta, got.MaxHP, got.Int,
				c.str, c.str, c.hp, c.intl)
		}
	}
	if got := wereScaled(base, 30); got.AC != 87 {
		t.Errorf("AC at 30: %d, want two thirds of 130 (87)", got.AC)
	}
}

func TestAWereFormGrowsWithItsBearer(t *testing.T) {
	c := illusionRig(t)
	c.p.Level = 30
	c.p.RecalcStats(false)
	str := c.p.StatNow(StatStr)
	wolf := wereSpell(901824, "Wolfwere", "Assume the form of a wolf.", wolfwereJSON)
	c.land(t, wolf, 0xFFFFFFFF, 0)
	if got := c.p.StatNow(StatStr) - str; got != 30 {
		t.Fatalf("Wolfwere's STR at level 30: +%d, want +30", got)
	}
	// the level rises with the form on: its stats follow
	c.p.Level = 60
	c.p.RecalcStats(false)
	if got := c.p.Mods.Str; got != 45 {
		t.Errorf("Wolfwere's STR at level 60: +%d, want +45", got)
	}
	// kept over a logout as its full figures, back at the login's level
	rows, ok := c.w.SavedEffects(c.p.ServerID, c.at(time.Second))
	if !ok || len(rows) == 0 {
		t.Fatal("no effects saved")
	}
	p2 := &Player{ServerID: c.p.ServerID, Level: 45}
	c.w.Players[p2.ServerID] = p2
	c.sess.SetECSEntity(p2)
	c.w.RestoreEffects(c.sess, rows, c.at(2*time.Second))
	if got := p2.Mods.Str; got != 38 {
		t.Errorf("Wolfwere's STR after a login at 45: +%d, want +38", got)
	}
}

// A form kept from before the scaling (its row's Mods its full figures, no base)
// is taken as its full figures and scaled at the login.
func TestAWereFormKeptBeforeIsScaledAtTheLogin(t *testing.T) {
	c := illusionRig(t)
	p := &Player{ServerID: c.p.ServerID, Level: 30}
	c.w.Players[p.ServerID] = p
	c.sess.SetECSEntity(p)
	row := database.BuffRow{SpellID: 901824, Name: "Wolfwere", LeftMS: 3_600_000, TickMS: -1, Mods: `{"Str":45,"Sta":45,"MaxHP":250,"Int":-16}`}
	c.w.RestoreEffects(c.sess, []database.BuffRow{row}, c.at(0))
	if p.Mods.Str != 30 || p.Mods.MaxHP != 167 {
		t.Errorf("an old Wolfwere row at level 30: STR +%d HP +%d, want +30 +167", p.Mods.Str, p.Mods.MaxHP)
	}
}
