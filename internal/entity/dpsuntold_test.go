package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// dpsuntold_test.go — the meter counts what was done, not what was shown
// (dpsmeter.go's dpsUntoldLocked; the owner, 2026-12-18: the meter "is not
// catching everything accurately"). Each place that tells its maker a damage
// figure only when its client holds the target counted nothing when it did
// not: a creature past the view's channel slots (a big pull, an area spell's
// others), a pet or a merc fighting out of its owner's sight, a damage over
// time ticking on with its caster's session gone.

// unsee takes id out of sess's view's channel slots, as a creature past its
// slots or out of its reach is.
func unsee(sess *session.Session, id EntityID) {
	vs := GetOrCreateVisibility(sess)
	for i := range vs.ChannelEntity {
		if vs.ChannelEntity[i] == id {
			vs.ChannelEntity[i], vs.ChannelObjectID[i] = 0, 0
		}
	}
}

// damageTold is the sum of the negative figures told sess on target (its
// client's id for it).
func damageTold(fs []figTag, target uint32) (n int64) {
	for _, f := range fs {
		if f.amount < 0 && f.dst == target {
			n -= int64(f.amount)
		}
	}
	return n
}

// Every damage path of the player's and its pet's that tells its figure only
// when the owner's client holds the creature, run twice, each in a fresh rig:
// with the creature in view (told, counted at the figure) and out of it (no
// figure, counted all the same). Both meters (the maker's and its grouped
// friend's) hold the same damage and pet share each time, equal to what the
// creature lost; out of view nothing is told on the creature. The controls,
// out of view: a hit on its own pet counts nothing; a heal on itself starts
// no fight.
func TestDPSMeterCountsTheUnseen(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	hit := func(n int) SpellEffect { return SpellEffect{Kind: EffectHP, Amount: -n, AmountMax: -n} }
	tick := func(n int) SpellEffect { return SpellEffect{Kind: EffectHPTick, Amount: n, AmountMax: n} }
	type outcome struct{ damage, pet, lost int64 }
	cases := []struct {
		name string
		run  func(r *tagRig)
		pet  bool // the pet's share is the whole of it
	}{
		{"a nuke", func(r *tagRig) { r.w.landOnNPCLocked(r.cast(hit(50)), r.p, r.sess, r.npc, r.t0) }, false},
		{"a damage over time's first tick", func(r *tagRig) {
			r.w.landOnNPCLocked(r.cast(tick(-20)), r.p, r.sess, r.npc, r.t0)
		}, false},
		{"a damage over time's later tick", func(r *tagRig) {
			ae := &ActiveEffect{SpellID: 9215, Name: "Test Poison", Caster: r.p.ServerID, Until: r.later, NextTick: r.t0, HPTick: -15}
			r.npc.Effects = []*ActiveEffect{ae}
			r.w.tickNPCEffectLocked(r.npc, ae, r.t0)
		}, false},
		{"a life tap's hit", func(r *tagRig) {
			e := hit(40)
			e.Drain = DrainCaster
			r.w.landOnNPCLocked(r.cast(e), r.p, r.sess, r.npc, r.t0)
		}, false},
		{"a damage shield's answer", func(r *tagRig) {
			r.p.Effects = []*ActiveEffect{{SpellID: 9200, Name: "Test Shield", Until: r.later, Shield: &Shield{Min: 12, Max: 12}}}
			r.w.playerShieldsLocked(r.sess, r.p, r.npc, r.t0)
		}, false},
		{"a defensive proc", func(r *tagRig) {
			procIntn = dice(0, 99)
			r.p.Effects = []*ActiveEffect{{SpellID: 9201, Name: "Test Ward", Until: r.later, Shield: &Shield{ProcMin: 30, ProcMax: 30}}}
			r.w.playerShieldsLocked(r.sess, r.p, r.npc, r.t0)
		}, false},
		{"an effect's proc", func(r *tagRig) {
			procIntn = dice(0, 99)
			r.p.Effects = []*ActiveEffect{{SpellID: 9202, Name: "Test Flux", Until: r.later, Proc: 40, ProcMax: 40}}
			r.w.playerProcsLocked(r.sess, r.p, r.npc, r.t0)
		}, false},
		{"a weapon's proc", func(r *tagRig) {
			procIntn = dice(0, 99)
			r.p.Gear.MainProc = &WeaponProc{Item: "Test Blade", Kind: ProcHit, Damage: 33, Chance: 100}
			r.w.weaponProcLocked(r.sess, r.p, r.npc, r.t0)
		}, false},
		{"its pet's hit", func(r *tagRig) { r.w.petDamageLocked(r.ps, r.npc, 77, r.t0, numberMelee) }, true},
		{"its pet's damage over time's tick", func(r *tagRig) {
			ae := &ActiveEffect{SpellID: 9208, Name: "Test Swarm", Caster: r.p.ServerID, pet: r.pet.ServerID, Until: r.later, NextTick: r.t0, HPTick: -15}
			r.npc.Effects = []*ActiveEffect{ae}
			r.w.tickNPCEffectLocked(r.npc, ae, r.t0)
		}, true},
		{"its pet's damage shield", func(r *tagRig) {
			r.pet.Effects = []*ActiveEffect{{SpellID: 9209, Name: "Test Shield", Until: r.later, Shield: &Shield{Min: 10, Max: 10}}}
			r.w.petShieldsLocked(r.pet, r.npc, r.t0)
		}, true},
		{"a necromancer's untold zombie's hit", func(r *tagRig) {
			r.ps.kind = petKindZombie
			r.w.petDamageLocked(r.ps, r.npc, 77, r.t0, numberMelee)
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got [2]outcome
			for i, seen := range []bool{true, false} {
				r := newTagRig(t)
				meterClock(t, r.t0)
				group(r.w, 77, r.p, r.friend)
				r.p.dps, r.friend.dps = &dpsMeter{}, &dpsMeter{}
				if !seen {
					unsee(r.sess, r.npc.ServerID)
				}
				hp := r.npc.HP
				r.w.mu.Lock()
				c.run(r)
				r.w.mu.Unlock()
				told := damageTold(figTags(t, r.sess), r.npcO)
				lost := int64(hp - r.npc.HP)
				if lost <= 0 {
					t.Fatalf("seen %v: the creature lost nothing", seen)
				}
				if !seen && told != 0 {
					t.Fatalf("out of view, %d told on the creature", told)
				}
				d, p, _ := line(r.w, r.p, r.p)
				fd, fp, _ := line(r.w, r.friend, r.p)
				if fd != d || fp != p {
					t.Errorf("seen %v: the friend's meter %d (pet %d), the maker's %d (pet %d)", seen, fd, fp, d, p)
				}
				if d != lost {
					t.Errorf("seen %v: the meter has %d, the creature lost %d (told %d)", seen, d, lost, told)
				}
				if c.pet != (p == d) || !c.pet && p != 0 {
					t.Errorf("seen %v: the pet's share %d of %d", seen, p, d)
				}
				got[i] = outcome{d, p, lost}
			}
			if got[0] != got[1] {
				t.Errorf("in view %+v, out of view %+v", got[0], got[1])
			}
		})
	}
	t.Run("the controls", func(t *testing.T) {
		r := newTagRig(t)
		meterClock(t, r.t0)
		r.p.dps = &dpsMeter{}
		unsee(r.sess, r.pet.ServerID)
		r.w.mu.Lock()
		r.w.landOnPetLocked(r.cast(hit(300)), r.p, r.sess, r.pet, r.t0) // Destroy Contraption, unseen
		r.w.landOnPlayerLocked(r.cast(hit(-100)), r.p, nil, r.p, r.t0)  // a heal on itself, no session
		r.w.mu.Unlock()
		if f := fightOf(r.w, r.p); f != nil {
			t.Errorf("a control started a fight: %+v", f.lines[r.p.ServerID])
		}
	})
}

// A caster whose session is gone (zoning, link-dead) still has its damage over
// time ticking and its pet fighting: the meter counts both, at what the
// creature lost.
func TestDPSMeterCountsWithTheSessionGone(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(r *tagRig)
		pet  bool
	}{
		{"a damage over time's tick", func(r *tagRig) {
			ae := &ActiveEffect{SpellID: 9215, Name: "Test Poison", Caster: r.p.ServerID, Until: r.later, NextTick: r.t0, HPTick: -15}
			r.npc.Effects = []*ActiveEffect{ae}
			r.w.tickNPCEffectLocked(r.npc, ae, r.t0)
		}, false},
		{"its pet's hit", func(r *tagRig) { r.w.petDamageLocked(r.ps, r.npc, 77, r.t0, numberMelee) }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newTagRig(t)
			meterClock(t, r.t0)
			group(r.w, 77, r.p, r.friend)
			r.p.dps, r.friend.dps = &dpsMeter{}, &dpsMeter{}
			r.sess.SetCharacterInWorld(false) // findSessionByEntityIDLocked finds none
			hp := r.npc.HP
			r.w.mu.Lock()
			c.run(r)
			r.w.mu.Unlock()
			lost := int64(hp - r.npc.HP)
			d, p, _ := line(r.w, r.friend, r.p)
			if lost <= 0 || d != lost || (p == d) != c.pet {
				t.Errorf("the friend's meter has %d (pet %d) of the caster's, the creature lost %d", d, p, lost)
			}
		})
	}
}

// A merc whose owner's session is gone: its hit counts on its line all the
// same (mercHitTookAsLocked; a target out of view was counted since 3397).
func TestDPSMeterCountsAMercsHitWithTheSessionGone(t *testing.T) {
	r := newMercRig(t)
	k := r.kit(0, 0, 0)
	k.Name = "Orardar"
	ms := r.hireSlot(1, k)
	scout := r.creature("erych scout", 30, 3)
	scout.MaxHP, scout.HP = 1_000_000, 1_000_000
	now := r.at(time.Second)
	meterClock(t, now)
	r.p.dps = &dpsMeter{layout: dpsMeterLayoutTaken}
	r.sess.SetCharacterInWorld(false)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	hp := scout.HP
	r.w.mercDamageLocked(ms, scout, 40, numberMelee, now)
	lost := int64(hp - scout.HP)
	if l := mercLineOf(r.w, r.p, ms); lost <= 0 || l == nil || l.damage != lost {
		t.Errorf("the merc's line %+v, the creature lost %d", l, lost)
	}
}

// A heal on a group member out of the healer's view (a raid's far side) counts
// what it restored, as one in view does.
func TestDPSMeterCountsAnUnseenHeal(t *testing.T) {
	for _, seen := range []bool{true, false} {
		r := newTagRig(t)
		meterClock(t, r.t0)
		group(r.w, 77, r.p, r.friend)
		r.p.dps = &dpsMeter{}
		if !seen {
			unsee(r.sess, r.friend.ServerID)
		}
		r.friend.HP = r.friend.MaxHP - 60
		r.w.mu.Lock()
		r.w.dpsCountLocked(r.p, 10, false, r.t0) // a fight under way: healing counts only into one
		r.w.healLocked(r.p, r.sess, r.friend, 100, numberHeal)
		r.w.mu.Unlock()
		f := fightOf(r.w, r.p)
		if l := f.lines[r.p.ServerID]; l == nil || l.heal != 60 {
			t.Errorf("seen %v: healing %+v, want the 60 restored", seen, l)
		}
	}
}

// A duel's or a PvP fight's hit on an opponent the attacker's client does not
// hold counts, halved as told.
func TestDPSMeterCountsAnUnseenDuelHit(t *testing.T) {
	d := newDuelists(t)
	meterClock(t, d.t0)
	duel := d.start(t)
	d.a.dps, d.b.dps = &dpsMeter{}, &dpsMeter{}
	unsee(d.sa, d.b.ServerID)
	d.w.mu.Lock()
	d.w.duelHurtLocked(duel, d.a, d.a.ServerID, d.b, 100, d.at(2*time.Second), numberMelee)
	d.w.mu.Unlock()
	if got, _, _ := line(d.w, d.a, d.a); got != int64(duelHalf(100)) {
		t.Errorf("the attacker's meter: %d, want the %d it would be told", got, duelHalf(100))
	}
	if fightOf(d.w, d.b) != nil {
		t.Error("its opponent's meter counted a hit on it")
	}
}

// Counted once: a figure told is counted at its send and not again as
// untold; the meter equals what was told and what the creature lost, a pet's
// hit the same as its share.
func TestDPSMeterCountsAToldFigureOnce(t *testing.T) {
	r := newTagRig(t)
	meterClock(t, r.t0)
	r.p.dps = &dpsMeter{}
	hp := r.npc.HP
	r.w.mu.Lock()
	r.w.landOnNPCLocked(r.cast(SpellEffect{Kind: EffectHP, Amount: -50, AmountMax: -50}), r.p, r.sess, r.npc, r.t0)
	r.w.petDamageLocked(r.ps, r.npc, 77, r.t0, numberMelee)
	r.w.mu.Unlock()
	fs := figTags(t, r.sess)
	told, lost := damageTold(fs, r.npcO), int64(hp-r.npc.HP)
	d, p, _ := line(r.w, r.p, r.p)
	if len(fs) != 2 || told != lost || d != told {
		t.Errorf("told %v (%d), the creature lost %d, the meter %d", fs, told, lost, d)
	}
	if _, petTold := counted(fs, r.me, r.petO); p != petTold || p <= 0 {
		t.Errorf("the pet's share %d, told %d", p, petTold)
	}
}

// The Icetomb relic's strike on the Ice Block counts on its bearer's meter, in
// view (told, a proc's) and out of it (untold), at what the block lost.
func TestDPSMeterCountsAnUnseenRelicStrike(t *testing.T) {
	for _, seen := range []bool{true, false} {
		r, in, b := icetombRaidRig(t, 2)
		w, f := r.w, in.icetomb
		w.OnIcetombRelicReturn(func(*session.Session, uint32, int) bool { return true })
		f.raid.stage = icetombReturnWest
		w.icetombArriveAtThroneLocked(in, b, r.now)
		chest := w.NPCs[f.chests[icetombWest]]
		p := r.ps[0]
		p.X, p.Y, p.Z = chest.X, chest.Y, chest.Z
		if got, line, handled := w.ClaimIcetombChest(r.ss[0], chest.ServerID); !handled || !got.Raid || !w.FinishIcetombClaim(got, 101) {
			t.Fatalf("claiming the relic: %s", line)
		}
		block := w.NPCs[f.iceBlock]
		p.X, p.Y, p.Z = block.X, block.Y, block.Z+1
		p.Gear.WeaponItem, p.Gear.WeaponTwoHanded = 101, true
		meterClock(t, r.now)
		p.dps = &dpsMeter{}
		view := GetOrCreateVisibility(r.ss[0])
		if seen {
			view.ChannelEntity[0], view.ChannelObjectID[0] = block.ServerID, 0x01313011
		} else {
			unsee(r.ss[0], block.ServerID)
		}
		hp := block.HP
		w.mu.Lock()
		w.icetombRaidStrikeLocked(in, p, block, 100, r.now)
		w.mu.Unlock()
		lost := int64(hp - block.HP)
		if d, _, _ := line(w, p, p); lost <= 0 || d != lost {
			t.Errorf("seen %v: the meter has %d, the block lost %d", seen, d, lost)
		}
	}
}
