package entity

import (
	"strings"
	"testing"
	"time"
)

// weapondebuff_test.go: the Bonesaw's proc takes 30 STR off the creature for a while
// (t203's board admin, "bone saw is a 30 STR debuff"; jibrish, 2026-12-03), where it
// was a 25 tap. The Hammer of the Paragon's restores 50 hit points within 15 and no
// power (t203: "procs for a 50 hp aoe heal range is around 15").

// The Bonesaw by its name, in any case, over its record's "Procs a Lifetap"; its words.
// The control: Heroic Bonesaw's own words, a 135 lifetap, are not the Bonesaw's name.
func TestTheBonesawProcsAStrDebuff(t *testing.T) {
	desc := "A wicked knife made from the bones of giants. It saps strength from its victims.\nProcs a Lifetap."
	for _, name := range []string{"Bonesaw", "BONESAW", " bonesaw "} {
		wp, ok := WeaponProcOf(5940, name, desc)
		if !ok || wp.Kind != ProcDebuff || wp.DebuffStat != StatStr || wp.DebuffBy != 30 || wp.debuffFor() != procDebuffFor ||
			wp.Damage != 0 || wp.Resist != StatAR {
			t.Errorf("%q: %+v %v", name, wp, ok)
		}
		if s := wp.String(); s != "-30 STR for 30 s" {
			t.Errorf("%q says %q", name, s)
		}
		if e := wp.Explain(); !strings.Contains(e, "takes 30 STR off the creature for 30 s") || !strings.Contains(e, "resists it all or nothing") {
			t.Errorf("%q explains %q", name, e)
		}
	}
	heroic, ok := WeaponProcOf(996022, "Heroic Bonesaw", "Heroic Guk's version of Bonesaw, as strong as level 60 raid gear. Procs a 135 point lifetap.")
	if !ok || heroic.Kind != ProcTap || heroic.Damage != 135 {
		t.Errorf("Heroic Bonesaw: %+v %v", heroic, ok)
	}
}

// The Bonesaw's proc lands 30 STR off the creature for its time, once however often it
// procs (a proc on it begins it again); the controls: over the chance, and resisted by the
// proc's roll, take nothing.
func TestTheBonesawsDebuffLands(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	var before int
	land := func(rolls []int, times int) (*procRig, time.Time) {
		r := weaponRig(t, "Bonesaw", "Procs a Lifetap.")
		before = r.npc.HP
		now := time.Now()
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		for i := 0; i < times; i++ {
			procIntn = dice(rolls...)
			r.w.weaponProcLocked(r.fsess, r.friend, r.npc, now)
		}
		return r, now
	}
	r, now := land([]int{0, 99}, 2)
	r.w.mu.Lock()
	m, hp, n := r.npc.creatureMods(), r.npc.HP, len(r.npc.Effects)
	r.w.mu.Unlock()
	if m.Str != -30 || n != 1 || hp != before {
		t.Errorf("procced twice: STR %d, %d effects, HP %d (was %d)", m.Str, n, hp, before)
	}
	r.w.mu.Lock()
	var until time.Time
	if n == 1 {
		until = r.npc.Effects[0].Until
	}
	r.w.mu.Unlock()
	if want := now.Add(procDebuffFor); !until.Equal(want) {
		t.Errorf("it lasts until %v, want %v", until, want)
	}
	for _, rolls := range [][]int{{99}, {0, 0}} {
		r, _ = land(rolls, 1)
		r.w.mu.Lock()
		m, n = r.npc.creatureMods(), len(r.npc.Effects)
		r.w.mu.Unlock()
		if m.Str != 0 || n != 0 {
			t.Errorf("rolls %v: STR %d, %d effects", rolls, m.Str, n)
		}
	}
}
