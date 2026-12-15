package entity

import (
	"encoding/binary"
	"testing"
	"time"
)

// Two distinct casters, one recipient. A second target heal can change the
// winning amount but cannot buy an immediate tick or a second regular one.
func TestTargetHoTPairs(t *testing.T) {
	type heal struct{ id, slot, hp int }
	greater := heal{700307, 1, 250}
	celestial := heal{700771, 1, 650}
	faithful := heal{701138, 1, 866}
	bard := heal{197, 3, 81}
	wardID := procSpellID(701246, 0)
	ward := heal{wardID, procHoTSlot(wardID), 550}
	for _, tc := range []struct {
		name          string
		first, second heal
		want          int
	}{
		{"Greater then Celestial", greater, celestial, 650},
		{"Celestial then Greater", celestial, greater, 650},
		{"Celestial then Faithful", celestial, faithful, 866},
		{"Faithful then Celestial", faithful, celestial, 866},
		{"Influence then Faithful", heal{900488, 1, 730}, faithful, 866},
		{"Faithful recast", faithful, faithful, 866},
		{"stronger target wins by amount", faithful, heal{700771, 1, 900}, 900},
		{"same strength", faithful, heal{700771, 1, 866}, 866},
		{"Bard with Faithful", faithful, bard, 947},
		{"Elder with Faithful", ward, faithful, 1416},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCaster(t)
			c.p.HP, c.p.MaxHP = 100, 10000
			c.w.regenAt = c.at(-time.Second)
			for i, h := range []heal{tc.first, tc.second} {
				now := c.at(time.Duration(i) * time.Second)
				sp := CastSpell{SpellID: h.id, Def: SpellDef{Workbook: true, Stack: h.slot}}
				e := &ActiveEffect{SpellID: h.id, HPTick: h.hp, Caster: EntityID(90 + i), Until: now.Add(24 * time.Second)}
				if c.w.placeHoTOfLocked(c.p, e, &sp, now) {
					c.w.addEffectLocked(c.p, e, now)
				}
			}
			if got := c.p.HP - 100; got != tc.first.hp {
				t.Fatalf("landing healed %d, want %d", got, tc.first.hp)
			}
			shown := int(binary.LittleEndian.Uint32(SerializeStatUpdate(c.p)[48:])) - c.p.HoTNow()
			if shown != tc.want {
				t.Errorf("stat shows %d from spells, want %d", shown, tc.want)
			}
			last := c.p.HP
			for _, sec := range []int{5, 11, 17} {
				if got := c.healed(time.Duration(sec)*time.Second, &last); got != tc.want {
					t.Errorf("at %ds healed %d, want %d", sec, got, tc.want)
				}
			}
		})
	}
}

func TestRestoreFaithfulTargetHoT(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 10000
	// Old saves could contain both ticks, even in this order.
	first := c.at(time.Second)
	old := []*ActiveEffect{
		{SpellID: 701138, HoTSlot: 701138, HPTick: 866, Ticks: 2, NextTick: first, Until: c.at(12 * time.Second)},
		{SpellID: 700771, HoTSlot: 1, HPTick: 650, Ticks: 4, NextTick: first, Until: c.at(24 * time.Second)},
	}
	rows := effectRows(old, c.t0, nil)
	if n := c.w.RestoreEffects(c.sess, rows, c.t0); n != 2 {
		t.Fatalf("restored %d effects", n)
	}
	if got := effectFromRow(rows[0], c.t0); got.HoTSlot != 1 || got.Ticks != 2 || !got.NextTick.Equal(first) {
		t.Errorf("restored Faithful slot %d, ticks %d, next %v", got.HoTSlot, got.Ticks, got.NextTick)
	}
	last := c.p.HP
	for i, want := range []int{866, 866, 650, 650} {
		if got := c.p.effectHealsATick(); got != want {
			t.Errorf("pulse %d shows %d, want %d", i+1, got, want)
		}
		if got := c.healed(time.Second+time.Duration(i)*effectTick, &last); got != want {
			t.Errorf("pulse %d healed %d, want %d", i+1, got, want)
		}
	}
	if got := c.p.effectHealsATick(); got != 0 {
		t.Errorf("spent heals still show %d", got)
	}
}

func TestFaithfulLastTickOnLatePulse(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 10000
	last := c.p.HP
	due := c.at(time.Second)
	c.p.Effects = []*ActiveEffect{
		{SpellID: 700771, HoTSlot: 1, HPTick: 650, Ticks: 2, NextTick: due, Until: c.at(10 * time.Second)},
		{SpellID: 701138, HoTSlot: 1, HPTick: 866, Ticks: 1, NextTick: due, Until: due.Add(time.Millisecond)},
	}
	// effectSystem pays a counted final tick even on a late frame.
	if got := c.healed(time.Second+50*time.Millisecond, &last); got != 866 {
		t.Errorf("last Faithful pulse healed %d, want 866", got)
	}
	if got := c.healed(7*time.Second, &last); got != 650 {
		t.Errorf("next pulse healed %d, want 650", got)
	}
}

func TestFaithfulPetRestore(t *testing.T) {
	r := newTagRig(t)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.pet.MaxHP, r.pet.HP = 10000, 100
	old := []*ActiveEffect{
		{SpellID: 701138, HoTSlot: 701138, HPTick: 866, NextTick: r.t0, Until: r.later},
		{SpellID: 700771, HoTSlot: 1, HPTick: 866, NextTick: r.t0, Until: r.later},
	}
	restorePetEffectsLocked(r.p, r.pet, KeptPet{Effects: effectRows(old, r.t0, nil)}, r.t0)
	r.w.petEffectsLocked(r.ps, r.t0)
	if got := r.pet.HP - 100; got != 866 {
		t.Errorf("restored tied target ticks healed %d, want 866", got)
	}
}

// A spent icon can remain after its last scheduled pulse. It must no
// longer increase the stat or hide an ordinary heal with time left.
func TestFaithfulSpentTickDisplay(t *testing.T) {
	c := newCaster(t)
	c.p.Effects = []*ActiveEffect{
		{SpellID: 701138, HoTSlot: 1, HPTick: 866, Until: c.at(3 * time.Second)},
		{SpellID: 700771, HoTSlot: 1, HPTick: 650, NextTick: c.at(5 * time.Second), Until: c.at(10 * time.Second)},
	}
	if got := c.p.HoTShown() - c.p.HoTNow(); got != 650 {
		t.Errorf("stat shows %d from spells, want 650", got)
	}
}
