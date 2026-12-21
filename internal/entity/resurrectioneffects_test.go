package entity

import (
	"encoding/binary"
	"testing"
	"time"
)

func TestResurrectionEffectsStartAtAcceptance(t *testing.T) {
	r := newRezRig(t)
	p := r.b
	p.Str, p.Sta, p.Agi, p.Dex, p.Wis, p.Int, p.Cha = 80, 81, 82, 83, 84, 85, 86
	r.die(p, r.sb, 0)
	if !r.cast(r.sa, revive(), rezB, 2*time.Second) {
		t.Fatal("could not offer Revive")
	}
	r.respawn(PlayerRespawnDelay)
	if len(p.Effects) != 0 || p.StatNow(StatStr) != 80 || p.HP != p.MaxHPNow() || p.Power != p.MaxPowerNow() {
		t.Fatal("the Spiritmaster respawn with a pending offer must be full and free of Resurrection Effects")
	}

	// A buff at bind and a later change to it must still count on unaffected stats.
	now := r.at(30 * time.Second)
	r.w.addEffectLocked(p, &ActiveEffect{SpellID: 73, Until: now.Add(time.Hour),
		Mods: StatMods{Str: 8, Sta: 9, Cha: 10}}, now)
	if _, _, _, _, ok := r.w.TakeRezReturn(r.sb, true, now); !ok {
		t.Fatal("could not accept Revive")
	}
	if p.HP != p.MaxHPNow()/5 || p.Power != 0 || len(r.a.Effects) != 0 {
		t.Fatal("wrong vitals or effect on the caster")
	}
	check := func(want [7]int) {
		t.Helper()
		wire := SerializeStatUpdate(p)
		for i, n := range want {
			st := StatStr + Stat(i)
			if got := p.StatNow(st); got != n {
				t.Errorf("stat %d = %d, want %d", st, got, n)
			}
			if got := int(binary.LittleEndian.Uint32(wire[4*i:])); got != n {
				t.Errorf("stat channel %d = %d, want %d", st, got, n)
			}
		}
	}
	check([7]int{5, 90, 5, 5, 5, 5, 96})
	lines := r.w.buffWindowSetLocked(p, now)
	if len(lines) != 1 || lines[0].Name != "Resurrection Effects" || lines[0].Icon == 0 || lines[0].Removable || lines[0].LeftMS != 120000 {
		t.Fatalf("unexpected effects window at acceptance: %+v", lines)
	}
	r.w.addEffectLocked(p, &ActiveEffect{SpellID: 73, Until: now.Add(time.Hour),
		Mods: StatMods{Str: 20, Sta: 4, Int: 10, Cha: 8}}, now.Add(time.Second))
	r.w.curePlayerLocked(p, 1)
	r.w.effectSystem(now.Add(2*time.Minute - time.Millisecond))
	check([7]int{5, 85, 5, 5, 5, 5, 94})
	p.StatsDirty = false
	r.w.effectSystem(now.Add(2 * time.Minute))
	check([7]int{100, 85, 82, 83, 84, 95, 94})
	if !p.StatsDirty || len(p.Buffs) != 0 {
		t.Fatal("expiry should remove the icon and update stats")
	}
}

func TestResurrectionEffectsReturnAndRefresh(t *testing.T) {
	r := newRezRig(t)
	p := r.b
	p.Str = 60
	r.die(p, r.sb, 0)
	r.respawn(PlayerRespawnDelay)
	now := r.at(20 * time.Second)
	if _, _, _, _, ok := r.w.TakeDeathPlace(r.sb, now); !ok || p.StatNow(StatStr) != 5 || p.HP != 240 || p.Power != 0 {
		t.Fatal("town board or signpost return did not apply Resurrection Effects")
	}
	if _, _, _, _, ok := r.w.TakeDeathPlace(r.sb, now.Add(time.Second)); ok {
		t.Fatal("spent return accepted twice")
	}
	if len(p.Effects) != 1 || !p.Effects[0].Until.Equal(now.Add(2*time.Minute)) {
		t.Fatal("an invalid trip changed the timer")
	}

	// An accepted spell after the trip restarts the timer once, even in place.
	r.wall()
	if !r.cast(r.sa, revive(), rezB, time.Minute) {
		t.Fatal("could not offer the remaining debt recovery")
	}
	accepted := r.at(75 * time.Second)
	r.w.TakeRezReturn(r.sb, true, accepted)
	if len(p.Effects) != 1 || len(p.Buffs) != 1 || !p.Effects[0].Until.Equal(accepted.Add(2*time.Minute)) {
		t.Fatal("a later resurrection should refresh a single effect")
	}
	r.die(p, r.sb, 80*time.Second)
	r.respawn(80*time.Second + PlayerRespawnDelay)
	if len(p.Effects) != 0 || p.StatNow(StatStr) != 60 || p.HP != p.MaxHPNow() || p.Power != p.MaxPowerNow() {
		t.Fatal("a new death followed by an automatic respawn retained the penalty")
	}
}

func TestResurrectionEffectsSelfChoice(t *testing.T) {
	for _, pick := range []byte{0, 1} {
		r := selfRezRig(t, rezA, 20*time.Second)
		now := r.at(45 * time.Second)
		r.w.TakeRezChoice(r.sb, r.b.RezReturn.Box, pick, now)
		if len(r.b.Effects) != 1 || !r.b.Effects[0].Until.Equal(now.Add(2*time.Minute)) || r.b.StatNow(StatDex) != 5 {
			t.Errorf("self resurrection choice %d did not start two minutes at acceptance", pick)
		}
	}
}

func TestResurrectionEffectsGroupAndDecline(t *testing.T) {
	r := newRezRig(t)
	r.w.groups = map[uint32]*Group{9: {ID: 9, Members: []EntityID{r.a.ServerID, r.b.ServerID, r.c.ServerID}}}
	r.a.GroupID, r.b.GroupID, r.c.GroupID = 9, 9, 9
	r.die(r.b, r.sb, 0)
	r.die(r.c, r.sc, 0)
	if !r.cast(r.sa, wbRenew(), rezA, 2*time.Second) || r.b.RezReturn.CasterID == 0 || r.c.RezReturn.CasterID == 0 {
		t.Fatal("group offers missing")
	}
	r.answer(r.sc, false, 10*time.Second)
	r.answer(r.sb, true, 12*time.Second)
	if r.b.StatNow(StatWis) != 5 || len(r.b.Effects) != 1 || len(r.c.Effects) != 0 || len(r.a.Effects) != 0 {
		t.Fatal("only the member accepting the spell should be affected")
	}
}

func TestResurrectionEffectsWithoutDebt(t *testing.T) {
	r := newRezRig(t)
	r.b.Level = 5
	r.die(r.b, r.sb, 0)
	if r.b.Debt != 0 || !r.cast(r.sa, revive(), rezB, 2*time.Second) {
		t.Fatal("expected a resurrection offer with no debt")
	}
	if _, _, _, _, ok := r.answer(r.sb, true, 10*time.Second); !ok ||
		r.b.StatNow(StatAgi) != 5 || r.b.HP != 240 || r.b.Power != 0 {
		t.Fatal("the spell should apply the debuff even when there is no debt to repay")
	}
}

func TestResurrectionEffectsExpireWhileOffline(t *testing.T) {
	r := newRezRig(t)
	r.die(r.b, r.sb, 0)
	r.respawn(PlayerRespawnDelay)
	now := r.at(25 * time.Second)
	if _, _, _, _, ok := r.w.TakeDeathPlace(r.sb, now); !ok {
		t.Fatal("return failed")
	}
	rows, ok := r.w.SavedEffects(r.b.ServerID, now.Add(10*time.Second))
	if !ok || len(rows) != 1 {
		t.Fatal("missing saved effect")
	}
	back := newRezRig(t)
	back.b.Int, back.b.Sta, back.b.Cha = 77, 88, 99
	if back.w.RestoreEffects(back.sb, rows, now.Add(time.Minute)) != 1 ||
		back.b.StatNow(StatInt) != 5 || back.b.StatNow(StatSta) != 88 || back.b.StatNow(StatCha) != 99 ||
		!back.b.Effects[0].Until.Equal(now.Add(2*time.Minute)) {
		t.Fatal("reconnecting changed the stats or restarted the timer")
	}
	late := newRezRig(t)
	if late.w.RestoreEffects(late.sb, rows, now.Add(2*time.Minute)) != 0 {
		t.Fatal("an expired effect returned on login")
	}
}
