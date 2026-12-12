package entity

import (
	"bytes"
	"github.com/eqoa/server/internal/database"
	"math"
	"testing"
	"time"
)

func ambushRig(t *testing.T, shard string) (*dungeonsRig, *dungeonInst, *NPC, *NPC) {
	t.Helper()
	r := newAmbushRig(t, shard)
	in := enterGukWard(t, r, 0)
	var h, a *NPC
	for _, id := range in.npcs {
		switch n := r.w.NPCs[id]; n.CopyOf {
		case hoptorRow:
			h = n
		case gukAssassinRow:
			a = n
		}
	}
	return r, in, h, a
}

func newAmbushRig(t *testing.T, shard string) *dungeonsRig {
	t.Helper()
	r := newDungeons(t, 2)
	r.w.ConfigureGukWard(shard)
	for id, name := range map[EntityID]string{hoptorRow: "Lord Hoptor", gukAssassinRow: "froglok assassin"} {
		n := &NPC{ServerID: id, Name: name, World: 14, Level: 60, HP: 100, MaxHP: 100, X: 1000, Y: 50, Z: 1000, SpawnX: 1000, SpawnY: 50, SpawnZ: 1000}
		r.w.putNPCLocked(n)
		r.w.SpatialIndex.Insert(id, n.X, n.Z)
	}
	r.w.SetDungeons(true, 14, dungeonsTestDefs(), DungeonSettings{})
	return r
}

func defeatHoptorGuards(t *testing.T, r *dungeonsRig, h *NPC) {
	t.Helper()
	w, p := r.w, r.ps[0]
	w.spellHitLocked(p, r.ss[0], h, h.MaxHP*5, numberProc)
	if h.tfight == nil || h.tfight.hoptor == nil || !h.hoptorShielded() || h.HP != h.MaxHP || h.NPCType&0x80 == 0 {
		t.Fatal("opening hit bypassed the guard phase")
	}
	f := h.tfight.hoptor
	a, b := w.NPCs[f.guards[0]], w.NPCs[f.guards[1]]
	if a == nil || b == nil || a == b || a.X >= h.X || b.X <= h.X {
		t.Fatal("missing guards on opposite sides")
	}
	for _, g := range []*NPC{a, b} {
		if g.Name != "Froglok Shadow Knight" || g.Class != 3 || g.figures().Class != 3 || g.Instance != h.Instance || g.CurrentEnemy != p.ServerID || g.ModelID != gukFroglokKnight || !g.CorpseOfNothing() || g.PrimaryWeapon != virtueSword || w.NPCPieceAurasOf(g)[AuraMainHand].Kind != database.AuraEpic {
			t.Fatal("wrong guard class, instance, target, appearance or loot")
		}
	}
	buf := putNPCUpdate(make([]byte, EntityStateSize), 1, h)
	palette, _ := w.npcTints.messageLocked(3)
	if !bytes.Contains(buf, []byte(hoptorShieldName)) || !bytes.Contains(palette, []byte(hoptorShell.Name)) || hoptorShell.AuraKind != database.AuraShell || hoptorShell.Glow != 0x3060FFFF {
		t.Fatal("missing whole-body blue shell")
	}
	w.spellHitLocked(p, r.ss[0], a, a.MaxHP*2, numberProc)
	w.spellHitLocked(p, r.ss[0], h, 90, numberProc)
	if !a.Dead || !h.hoptorShielded() || h.HP != h.MaxHP {
		t.Fatal("one guard did not hold the shield")
	}
	w.spellHitLocked(p, r.ss[0], b, b.MaxHP*2, numberProc)
	buf = putNPCUpdate(make([]byte, EntityStateSize), 1, h)
	if !b.Dead || h.hoptorShielded() || h.NPCType&0x80 != 0 || bytes.Contains(buf, []byte("(Shielded)")) || f.phase != hoptorDuel {
		t.Fatal("second guard did not lower shield")
	}
}

func TestHoptorSwordAnimation(t *testing.T) {
	r, _, h, _ := ambushRig(t, "heirloom")
	h.PrimaryWeapon, h.PrimaryType = 1219963440, 1 // Heirloom row 166014
	regular := *h
	regular.gukTest = false
	if buf := SerializeNPCUpdate(1, h); buf[91] != 2 || buf[92] != 0 {
		t.Fatalf("test lord's hand types %d/%d, want two-handed slash", buf[91], buf[92])
	}
	if SerializeNPCUpdate(1, &regular)[91] != 1 || npcSwingKind(h) != npcSwingKind(&regular) {
		t.Fatal("changed regular Guk or Hoptor's attack cadence")
	}
	r.w.SetNPCSwing(database.NPCSwingRules{ByRow: map[int64]database.NPCSwingRule{int64(hoptorRow): {Primary: 1, Secondary: -1}}})
	if SerializeNPCUpdate(1, h)[91] != 1 {
		t.Fatal("Hoptor ignored an explicit swing rule")
	}
}

func TestHoptorShadowKnightScalingAndSpells(t *testing.T) {
	r, _, h, _ := ambushRig(t, "heirloom")
	w, p := r.w, r.ps[0]
	h.Level, h.MaxHP, h.HP = 66, 501, 330
	tap := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityLifetap, Classes: []int{3, 11}}}
	tap.byClass[3] = []*CastSpell{{Name: "Knight tap", Level: 64}, {Name: "Higher tap", Level: 65}}
	heal := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityHeal, Classes: []int{2, 9}}, pinned: &CastSpell{Name: "Paladin heal"}}
	h.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleeFixed: 200}, abilities: []templateAbility{tap, heal}}
	w.spellHitLocked(p, r.ss[0], h, 1, numberProc)
	for _, id := range h.tfight.hoptor.guards {
		g := w.NPCs[id]
		if g.Level != 64 || g.figures().Level != 64 || g.HP != 100 || g.MaxHP != 100 {
			t.Fatalf("guard level %d, combat level %d, HP %d/%d", g.Level, g.figures().Level, g.HP, g.MaxHP)
		}
		if g.meleeFixed() != 300 || h.meleeFixed() != 200 {
			t.Fatalf("guard melee %d, lord melee %d, want 300 and 200", g.meleeFixed(), h.meleeFixed())
		}
		if w.templateCastLocked(g, 1, p.ServerID, r.now) || !w.templateCastLocked(g, 0, p.ServerID, r.now) || w.npcCasts[len(w.npcCasts)-1].spell != tap.byClass[3][0] {
			t.Fatal("guard failed to select its level's Shadow Knight lifetap")
		}
		if pct := w.npcCasts[len(w.npcCasts)-1].pct; pct != 150 {
			t.Fatalf("guard lifetap at %d%%, want 150%%", pct)
		}
	}
}

func TestHoptorAmbushUsesCrossingHitsHate(t *testing.T) {
	r, in, h, a := ambushRig(t, "heirloom")
	w, p, q := r.w, r.ps[0], r.ps[1]
	defeatHoptorGuards(t, r, h)
	q.Instance, q.World = in.id, 14
	q.X, q.Y, q.Z, q.Facing = 1010, 50, 1015, math.Pi/2
	h.Threats = map[EntityID]int64{p.ServerID: 40, q.ServerID: 70}
	w.spellHitLocked(p, r.ss[0], h, 49, numberProc)
	if h.HP != 51 || a.X != a.SpawnX {
		t.Fatal("assassin called early")
	}
	// The final point of Hoptor's half-health budget gives q the lead.
	h.Threats[p.ServerID], h.Threats[q.ServerID] = 50, 50
	if a.HP != 100_000 || a.MaxHP != 100_000 {
		t.Fatalf("assassin started at %d/%d", a.HP, a.MaxHP)
	}
	w.spellHitLocked(p, r.ss[0], a, 5000, numberProc)
	initialHP := a.HP
	if initialHP != 95_000 {
		t.Fatalf("assassin before Hoptor summon: %d HP", initialHP)
	}
	w.rebalanceLocked(a)
	if a.MaxHP != 100_000 || a.HP != initialHP {
		t.Fatalf("rebalancing an injured assassin gave %d/%d HP", a.HP, a.MaxHP)
	}
	ownTemplate := &ClassTemplate{}
	a.tmpl = ownTemplate
	w.spellHitLocked(q, r.ss[1], h, h.MaxHP*10, numberProc)
	if h.HP != 50 || !h.hoptorShielded() || a.X != q.X-2.5 || a.Z != q.Z || a.CurrentEnemy != q.ServerID || a.HP != initialHP || a.tmpl != ownTemplate {
		t.Fatalf("half-health ambush failed, Hoptor HP %d, assassin target %d", h.HP, a.CurrentEnemy)
	}
	w.spellHitLocked(q, r.ss[1], h, 1000, numberProc)
	if h.Dead || h.HP != 50 {
		t.Fatal("assassin phase bypassed")
	}
	for wave := 1; wave <= 5; wave++ {
		w.spellHitLocked(q, r.ss[1], a, a.MaxHP*4, numberProc)
		f := in.assassin
		if f == nil || f.waves != wave || !h.hoptorShielded() {
			t.Fatal("missing summoned assassin wave", wave)
		}
		w.stepAssassinLocked(in, f.reveal)
		clone := f.shadows[0]
		w.spellHitLocked(q, r.ss[1], clone, 4000, numberProc)
		if clone.HP != 6000 || !h.hoptorShielded() {
			t.Fatal("summoned shadow did not absorb the hit during Hoptor's shield")
		}
		w.spellHitLocked(q, r.ss[1], clone, 6000, numberProc)
		if !h.hoptorShielded() || w.NPCs[clone.ServerID] != nil {
			t.Fatal("decoy death freed Hoptor or left a corpse")
		}
	}
	w.spellHitLocked(q, r.ss[1], a, a.MaxHP*4, numberProc)
	if !a.Dead || h.hoptorShielded() || h.CurrentEnemy != q.ServerID || h.tfight.hoptor.phase != hoptorFinal {
		t.Fatal("Hoptor failed to resume on assassin death")
	}
	w.spellHitLocked(q, r.ss[1], h, h.MaxHP, numberProc)
	if !h.Dead {
		t.Fatal("Hoptor did not finish normally")
	}
}

func TestHoptorAmbushPrekillAndShardScope(t *testing.T) {
	for _, shard := range []string{"heirloom", "live"} {
		r, _, h, a := ambushRig(t, shard)
		other := enterGukWard(t, r, 1)
		line, _ := r.w.undeadStartLocked([]EntityID{h.ServerID})
		if (line == "") != (shard == "heirloom") || r.w.undeadLocked(a) || r.w.undeadLocked(&NPC{Name: "Lord Hoptor", ServerID: 107812}) {
			t.Fatalf("wrong undead eligibility on %s", shard)
		}
		if shard == "heirloom" {
			r.w.killNPC(a)
			defeatHoptorGuards(t, r, h)
		}
		r.w.spellHitLocked(r.ps[0], r.ss[0], h, h.MaxHP*3, numberProc)
		if !h.Dead || a.X != a.SpawnX || a.Dead != (shard == "heirloom") {
			t.Fatalf("wrong encounter on %s", shard)
		}
		for _, id := range other.npcs {
			n := r.w.NPCs[id]
			if n.hoptorShielded() || n.CopyOf == gukAssassinRow && (n.X != n.SpawnX || n.CurrentEnemy != 0) {
				t.Fatal("affected another instance")
			}
		}
	}
}

func TestHoptorAmbushMercenaryAndWipe(t *testing.T) {
	r, in, h, a := ambushRig(t, "heirloom")
	p, w := r.ps[0], r.w
	defeatHoptorGuards(t, r, h)
	m := &NPC{ServerID: w.allocFreeIDLocked(), Owner: p.ServerID, Level: 60, World: 14, Instance: in.id, HP: 100, MaxHP: 100}
	w.putNPCLocked(m)
	h.Threats = nil
	ps := &petState{owner: p, npc: m, merc: &mercState{owner: p, npc: m}}
	w.petLandHitLocked(ps, h, 100000, r.now, false, numberMelee)
	if h.Dead || h.HP != 50 || a.CurrentEnemy != p.ServerID {
		t.Fatal("merc-only ambush failed")
	}
	p.HP = 0
	w.aiSystem(time.Now())
	if h.hoptorShielded() || h.tfight != nil || h.HP != h.MaxHP || a.CurrentEnemy != 0 || a.chase.fromX != a.SpawnX {
		t.Fatal("did not reset on wipe")
	}
	p.HP = p.MaxHP
	w.spellHitLocked(p, r.ss[0], h, 1000, numberProc)
	if !h.hoptorShielded() || h.tfight.hoptor.phase != hoptorGuards {
		t.Fatal("second pull did not call guards")
	}
	ids := h.tfight.hoptor.guards
	w.giveUpLocked(h)
	w.addsSystem(time.Now())
	if w.NPCs[ids[0]] != nil || w.NPCs[ids[1]] != nil {
		t.Fatal("wipe left guards in the instance")
	}
}

func TestHoptorAmbushPrefersPlayerThreat(t *testing.T) {
	r, in, h, _ := ambushRig(t, "heirloom")
	p, q := r.ps[0], r.ps[1]
	q.World, q.Instance = h.World, in.id
	merc := &NPC{ServerID: r.w.allocFreeIDLocked(), Owner: p.ServerID, World: h.World, Instance: in.id, HP: 100}
	r.w.putNPCLocked(merc)
	h.Threats = map[EntityID]int64{merc.ServerID: 100, q.ServerID: 5}
	if got := r.w.hoptorTargetLocked(h); got != q {
		t.Fatal("expected the player with direct threat even when a mercenary is tanking")
	}
	q.Instance = 0
	if got := r.w.hoptorTargetLocked(h); got != p {
		t.Fatal("expected the mercenary's owner after the other player left")
	}
}

func TestHoptorAmbushLandingNearWall(t *testing.T) {
	r, _, _, _ := ambushRig(t, "heirloom")
	p := r.ps[0]
	p.X, p.Y, p.Z, p.Facing = 0, 0, 0, math.Pi/2
	r.w.SetGround(slotWallGround{wall: -2})
	x, _, z := r.w.assassinLandingLocked(p)
	if x < -2 || x >= 0 || z == 0 {
		t.Fatalf("expected a rear quarter on the player's side of the wall, got (%v, %v)", x, z)
	}
	r.w.SetGround(slotWallGround{wall: -0.1})
	x, _, z = r.w.assassinLandingLocked(p)
	if x != 0 || z != 0 {
		t.Fatalf("expected the player's feet with all rear positions blocked, got (%v, %v)", x, z)
	}
}
