package entity

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/worlds"
)

func TestAssassinShadowRing(t *testing.T) {
	r, in, _, b := ambushRig(t, "heirloom")
	w, p, s := r.w, r.ps[0], r.ss[0]
	w.putAtLocked(p, 14, b.X, b.Y, b.Z)
	other := enterGukWard(t, r, 1)
	b.ModelID, b.PrimaryWeapon, b.tmpl = gukFroglokKnight, 175, &ClassTemplate{}
	w.visibilitySystem()
	if b.HP != 100_000 || b.MaxHP != 100_000 || w.NPCs[gukAssassinRow].MaxHP != 100 {
		t.Fatalf("assassin starts at %d/%d HP, source max %d", b.HP, b.MaxHP, w.NPCs[gukAssassinRow].MaxHP)
	}
	for i, want := range []int{83_000, 66_000, 49_000, 32_000, 15_000} {
		vis := GetOrCreateVisibility(s)
		slot := slices.Index(vis.ChannelEntity, b.ServerID)
		if slot < 0 {
			t.Fatal("boss not visible before split", i)
		}
		old := vis.ChannelObjectID[slot]
		p.TargetObjectID, p.AttackTarget = old, b.ServerID
		c := &castState{caster: p.ServerID, targets: []EntityID{b.ServerID}}
		w.casts = []*castState{c}
		w.spellHitLocked(p, s, b, b.MaxHP, numberProc)
		f := in.assassin
		if f == nil || f.waves != i+1 || b.HP != want || len(f.smoke) == 0 || w.npcTakesLocked(b, 1000, time.Now()) != 0 {
			t.Fatalf("lost vanish at %d HP", want)
		}
		if w.entitySeenByLocked(s, old) != nil || p.TargetObjectID != 0 || p.AttackTarget != 0 || c.targets[0] != 0 {
			t.Fatal("old target or cast followed the boss")
		}
		w.visibilitySystem()
		drain(s)
		for n, puff := range f.smoke {
			if n.ModelID != worlds.ShutakiMistAnchor || !n.NoSelect {
				t.Fatal("incorrect puff")
			}
			if !puff.cast.IsZero() {
				w.stepAssassinLocked(in, puff.cast)
				break
			}
		}
		casts := castsIn(drain(s))
		if !slices.ContainsFunc(casts, func(c b1) bool { return c.caster == c.target && c.fx == worlds.GukShadowCloud }) {
			t.Fatal("missing native smoke cast")
		}
		reveal := f.reveal
		w.stepAssassinLocked(in, reveal)
		w.visibilitySystem()
		if w.entitySeenByLocked(s, old) != nil || len(f.shadows) != 3 || !b.HiddenUntil.IsZero() {
			t.Fatal("reveal failed")
		}
		drain(s)
		opening := reveal.Add(50 * time.Millisecond)
		w.aiSystem(opening)
		swings := castsIn(drain(s))
		real := putNPCUpdate(make([]byte, EntityStateSize), 1, b)
		all := append(slices.Clone(f.shadows), b)
		for j, n := range all {
			d := distXZ(n.X, n.Z, p.X, p.Z)
			if d < 3.4 || d > 3.6 || n.CurrentEnemy != p.ServerID {
				t.Fatal("not surrounding player", d)
			}
			for _, m := range all[:j] {
				if distXZ(m.X, m.Z, n.X, n.Z) < 4 {
					t.Fatal("overlapping images")
				}
			}
			if n.RoundTarget != p.ServerID || !n.RoundStart.Equal(opening) || n.RoundHits == 0 {
				t.Fatalf("%s did not open its melee round on reveal", n.Name)
			}
			obj := w.objectIDSeenByLocked(s, n.ServerID)
			if obj == 0 || !slices.ContainsFunc(swings, func(c b1) bool { return c.caster == obj && c.target == s.PlayerObjectID() }) {
				t.Fatalf("%s did not swing from its new visible object", n.Name)
			}
			if n == b {
				continue
			}
			if n.HP != 10_000 || n.MaxHP != 10_000 {
				t.Fatalf("decoy has %d/%d HP", n.HP, n.MaxHP)
			}
			look := putNPCUpdate(make([]byte, EntityStateSize), 1, n)
			if !bytes.Equal(look[26:40], real[26:40]) || !bytes.Equal(look[67:79], real[67:79]) || n.tmpl != b.tmpl || n.Name != b.Name || n.Level != b.Level {
				t.Fatal("image differs from boss")
			}
		}
		n := f.shadows[0]
		before := len(f.smoke)
		w.spellHitLocked(p, s, n, 9999, numberProc)
		w.rebalanceLocked(n)
		w.applyTemplateLocked(n)
		if n.HP != 1 || n.MaxHP != 10_000 || w.NPCs[n.ServerID] != n || len(f.smoke) != before || b.HP != want {
			t.Fatalf("nonlethal hit or reload changed the shadow incorrectly: %d/%d", n.HP, n.MaxHP)
		}
		w.spellHitLocked(p, s, n, 1, numberProc)
		if w.NPCs[n.ServerID] != nil || !n.NoLoot || len(f.smoke) != before+1 || len(f.shadows) != 2 || b.HP != want || other.assassin != nil {
			t.Fatal("wrong decoy death or crossed instances")
		}
	}
	f := in.assassin
	w.spellHitLocked(p, s, b, b.MaxHP, numberProc)
	if !b.Dead || in.assassin != nil || len(f.shadows) > 0 {
		t.Fatal("not cleaned up at real death")
	}
	for n := range f.smoke {
		if w.NPCs[n.ServerID] != nil {
			t.Fatal("smoke left in scene")
		}
	}
}

func TestAssassinPoisonsDuringHoptor(t *testing.T) {
	r, in, h, b := ambushRig(t, "heirloom")
	w, p, s := r.w, r.ps[0], r.ss[0]
	w.putAtLocked(p, 14, h.X, h.Y, h.Z)
	p.Speed = RunSpeed
	defeatHoptorGuards(t, r, h)
	w.spellHitLocked(p, s, h, 10000, numberProc)
	w.spellHitLocked(p, s, b, b.MaxHP, numberProc)
	f := in.assassin
	w.stepAssassinLocked(in, f.reveal)
	base := p.SpeedNow()
	for i := 0; i < 4; i++ {
		kind, now := f.poisons[f.poisonIndex], f.nextPoison
		hp := p.HP
		w.stepAssassinLocked(in, now)
		if !p.hasEffect(kind) || !h.hoptorShielded() {
			t.Fatal("missing poison in summoned fight", kind)
		}
		switch kind {
		case assassinSnare:
			if p.SpeedNow() != base*.6 {
				t.Fatal("snare speed")
			}
		case assassinBlind:
			_, v, _ := w.viewCandidatesLocked(s, p, s.Connection(), nil, nil, nil)
			for _, m := range v {
				if m.ID == b.ServerID || m.ID == f.shadows[0].ServerID {
					t.Fatal("blinded player sees enemy")
				}
			}
		case assassinNumb:
			e := &ActiveEffect{SpellID: 345, Proc: 2, Until: now.Add(time.Minute), Rules: EffectRules{ProcChance: 100}}
			w.addEffectLocked(p, e, now)
			oldDice := procIntn
			func() {
				defer func() { procIntn = oldDice }()
				procIntn = dice(0)
				before := b.HP
				w.playerProcsLocked(s, p, b, now)
				if b.HP != before {
					t.Fatal("proc not suppressed")
				}
				procIntn = dice(1, 0, 99)
				w.playerProcsLocked(s, p, b, now)
				if b.HP != before-2 {
					t.Fatal("proc never passed")
				}
			}()
		case assassinVenom:
			if p.HP >= hp {
				t.Fatal("venom did not land")
			}
			var dot *ActiveEffect
			for _, e := range p.Effects {
				if e.SpellID == kind {
					dot = e
				}
			}
			hp = p.HP
			w.tickEffectLocked(p, dot, dot.NextTick)
			if p.HP >= hp {
				t.Fatal("venom did not tick again")
			}
		}
		w.removeEffectLocked(p, kind)
	}
	w.giveUpLocked(h)
	if in.assassin != nil || len(f.shadows) != 0 || h.hoptorShielded() {
		t.Fatal("wipe left a shadow fight")
	}
}

func TestAssassinScopeAndLive(t *testing.T) {
	r, in, _, b := ambushRig(t, "live")
	if b.MaxHP != 100 || r.w.npcTakesLocked(b, 10000, r.now) != 10000 || in.assassin != nil {
		t.Fatal("Live gated")
	}
	r.w.ConfigureGukWard("heirloom")
	if f := r.w.assassinFightLocked(r.w.NPCs[gukAssassinRow], r.now); f != nil {
		t.Fatal("template gated")
	}
}
