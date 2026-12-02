package entity

import (
	"testing"
	"time"
)

// ownerShortOfPower leaves the rig's owner at a quarter of its power (the rig
// runs no player regen, so it stays there).
func ownerShortOfPower(t *testing.T, r *mercRig) {
	t.Helper()
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if r.p.MaxPowerNow() <= 0 {
		t.Fatal("the rig's owner has no power to lack")
	}
	r.p.Power = r.p.MaxPowerNow() / 4
}

// ownerScratched leaves the rig's owner at a quarter of its health, more than
// a song's heals give back in the rig (which runs no regen tick).
func ownerScratched(t *testing.T, r *mercRig) {
	t.Helper()
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.p.HP = r.p.MaxHPNow() / 4
}

// Heirloom petition 3880 (the owner's yes of 2026-12-02): "a bard mercenary
// will sit and keep casting spells while you are idle until he goes oom". A
// bard merc sings a power song only while one of its team the song reaches
// lacks power, not counting the bard itself, and a heal song only while one of
// them lacks health, the bard too; a buff song is still kept up, sung again
// only as it wears off. Its team at full health and power, it sings its buff
// song and nothing else for two minutes.
func TestABardMercSingsPowerAndHealSongsOnlyToANeed(t *testing.T) {
	jig := bookSpell(192, "Power Jig", 2, 2*time.Second, 48*time.Second, 440,
		"Group, Increase Power per tic by 101 ; Increase 20% based on CHA, Radius 30, 24sec")
	hymn := bookSpell(700034, "Hymn of Vigor", 2, 2*time.Second, time.Second, 30,
		"Group, Increase HP per tic by 6 ; Increase 43% based on CHA, Radius 20, 2min")
	// a buff song that moves no one's most health or power (an STA song does:
	// its team short of health until their regen fills them, which counts)
	anthem := bookSpell(800, "Anthem of Guard", 2, 2*time.Second, 5*time.Second, 50,
		"Group, Increase AC by 45, Radius 30, 30sec")
	for _, c := range []struct {
		s           CastSpell
		power, heal bool
	}{{jig, true, false}, {hymn, false, true}, {anthem, false, false}, {marrsBlessing(), false, false}} {
		if p, h := mercSongNeeds(&c.s); p != c.power || h != c.heal {
			t.Fatalf("%s answers power %v, health %v; want %v, %v (Marr's Blessing's AC makes it a buff song)", c.s.Name, p, h, c.power, c.heal)
		}
	}
	r := newMercRig(t)
	r.p.Level = 45
	ms := r.hire(r.kit(classBard, 0, 0, jig, hymn, anthem), MercAssist)
	songs := map[string]bool{}
	for _, sp := range ms.mercBook() {
		if sp.use == useBuff {
			songs[sp.s.Name] = true
		}
	}
	if !songs[jig.Name] || !songs[hymn.Name] || !songs[anthem.Name] {
		t.Fatalf("the bard's songs %v, want all three", songs)
	}
	begun := map[int]int{}
	seen := map[*mercCast]bool{}
	run := func(from, to time.Duration) {
		t.Helper()
		for d := from; d <= to; d += 100 * time.Millisecond {
			r.tick(d)
			for _, c := range r.w.mercCasts {
				if c.ms == ms && !seen[c] {
					seen[c] = true
					begun[c.spell.SpellID]++
				}
			}
		}
	}

	// all at full: the anthem kept up (30 s: sung four or five times in two
	// minutes, not again before it wears off), no power or heal song
	r.w.mu.Lock()
	r.p.HP, r.p.Power = r.p.MaxHPNow(), r.p.MaxPowerNow()
	ms.npc.HP, ms.npc.Power = ms.npc.MaxHP, ms.npc.MaxPower
	r.w.mu.Unlock()
	run(0, 2*time.Minute)
	if begun[jig.SpellID] != 0 || begun[hymn.SpellID] != 0 {
		t.Errorf("its team at full: Power Jig begun %d times, Hymn of Vigor %d, want none", begun[jig.SpellID], begun[hymn.SpellID])
	}
	if n := begun[anthem.SpellID]; n < 4 || n > 5 {
		t.Errorf("the 30 s anthem begun %d times in two minutes, want 4 or 5 (once each time it wears off)", n)
	}
	if !buffOn(r.p.Effects, &anthem) {
		t.Error("the anthem is not on its owner")
	}

	// the bard itself short of power: no power song for itself
	r.w.mu.Lock()
	ms.npc.Power = ms.npc.MaxPower * 60 / 100
	r.w.mu.Unlock()
	clear(begun)
	run(2*time.Minute+100*time.Millisecond, 3*time.Minute)
	if begun[jig.SpellID] != 0 {
		t.Errorf("the bard alone short of power: Power Jig begun %d times, want none", begun[jig.SpellID])
	}

	// its owner short of power: Power Jig, on its owner
	ownerShortOfPower(t, r)
	clear(begun)
	run(3*time.Minute+100*time.Millisecond, 3*time.Minute+10*time.Second)
	if begun[jig.SpellID] != 1 || !buffOn(r.p.Effects, &jig) {
		t.Errorf("its owner short of power: Power Jig begun %d times, on its owner %v; want once, on", begun[jig.SpellID], buffOn(r.p.Effects, &jig))
	}
	if begun[hymn.SpellID] != 0 {
		t.Errorf("no one hurt, yet Hymn of Vigor begun %d times", begun[hymn.SpellID])
	}

	// its owner hurt: Hymn of Vigor
	ownerScratched(t, r)
	clear(begun)
	run(3*time.Minute+10*time.Second+100*time.Millisecond, 3*time.Minute+20*time.Second)
	if begun[hymn.SpellID] != 1 || !buffOn(r.p.Effects, &hymn) {
		t.Errorf("its owner hurt: Hymn of Vigor begun %d times, on its owner %v; want once, on", begun[hymn.SpellID], buffOn(r.p.Effects, &hymn))
	}
}

// A group mate out of a power song's reach does not call for it: the song
// would not reach it. The control: the same mate in reach does.
func TestABardMercSingsNoPowerSongForAMateOutOfReach(t *testing.T) {
	jig := bookSpell(192, "Power Jig", 2, 2*time.Second, 48*time.Second, 440,
		"Group, Increase Power per tic by 101 ; Increase 20% based on CHA, Radius 30, 24sec")
	for _, far := range []bool{true, false} {
		r := newMercRig(t)
		r.p.Level = 45
		ms := r.hire(r.kit(classBard, 0, 0, jig), MercAssist)
		_, bea := r.player("Bea", 0, 0)
		r.group(bea)
		r.w.mu.Lock()
		if bea.MaxPowerNow() <= 0 {
			r.w.mu.Unlock()
			t.Fatal("Bea has no power to lack")
		}
		bea.Power = bea.MaxPowerNow() / 4
		if far {
			bea.X += 400
		}
		r.w.mu.Unlock()
		r.run(0, 10*time.Second)
		if _, sung := ms.ready[jig.SpellID]; sung == far {
			t.Errorf("Bea short of power, 400 off %v: Power Jig sung %v", far, sung)
		}
	}
}
