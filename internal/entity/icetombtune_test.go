package entity

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// jibrish, 2026-12-11: the Named King fight's tuning after a board pull.

// A one-hit round (here a caster's two-handed swing) lands the relic on the
// Ice Block twice, for the round's whole damage as before.
func TestIcetombTuneRelicDualHitsOneHitRounds(t *testing.T) {
	r, in, b := icetombRaidRig(t, 1)
	w, f := r.w, in.icetomb
	w.OnIcetombRelicReturn(func(*session.Session, uint32, int) bool { return true })
	f.raid.stage = icetombReturnWest
	w.icetombArriveAtThroneLocked(in, b, r.now)
	block := w.NPCs[f.iceBlock]
	chest := w.NPCs[f.chests[icetombWest]]
	p, s := r.ps[0], r.ss[0]
	p.X, p.Y, p.Z = chest.X, chest.Y, chest.Z
	got, line, handled := w.ClaimIcetombChest(s, chest.ServerID)
	if !handled || !got.Raid || !w.FinishIcetombClaim(got, 101) {
		t.Fatalf("claiming the west relic: %s", line)
	}
	p.X, p.Y, p.Z = b.X, b.Y, b.Z+1
	p.Gear.WeaponItem, p.Gear.WeaponTwoHanded = 101, true
	single := Swing{Kind: 1, Delay: SwingDelay(1), Reach: meleeReach}
	if len(swingHits(single.Kind)) != 1 {
		t.Fatal("swing 1 should be a one-hit round")
	}
	view := GetOrCreateVisibility(s)
	view.ChannelEntity[0], view.ChannelObjectID[0] = block.ServerID, 0x01313011
	if p.AutoAttack = w.EngageAttack(s, view.ChannelObjectID[0], single, r.now); !p.AutoAttack {
		t.Fatal("could not engage the ice")
	}
	drain(s)
	w.mu.Lock()
	w.attackSystem(r.now.Add(2400 * time.Millisecond))
	w.mu.Unlock()
	strikes, text := 0, []byte("Your relic deals")
	wide := make([]byte, 0, 2*len(text))
	for _, c := range text {
		wide = append(wide, c, 0)
	}
	for _, m := range drain(s) {
		strikes += bytes.Count(m, text) + bytes.Count(m, wide)
	}
	if want := 1925 - icetombRelicMindDamage(1, 1); strikes != 2 || block.HP != want {
		t.Fatalf("one round: %d relic strikes, %d HP left; want 2 strikes, %d HP", strikes, block.HP, want)
	}
}

// A rime mark's pool reaches 10% less far than Nagafen's, and its outline
// is drawn the same size.
func TestIcetombTuneMarkPoolsAreSmaller(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	k := &f.kit
	f.raid.stage = icetombBetween
	x, y, z := b.X, b.Y, b.Z+20
	f.raid.marks = []icetombMark{{x: x, y: y, z: z}}
	k.brandImpact = r.now
	w.icetombRaidMarkStepLocked(in, b, false, r.now)
	if len(k.pools) != 1 || k.pools[0].reach() != 9 || mythicPoolRadius != 10 {
		t.Fatalf("pools %v; want one of reach 9", k.pools)
	}
	inside, outside := r.ps[0], r.ps[1]
	inside.X, inside.Y, inside.Z = x+8.9, y, z
	outside.X, outside.Y, outside.Z = x+9.5, y, z
	inHP, outHP := inside.HP, outside.HP
	w.icetombPoolsStepLocked(in, f.config.Kit, b, r.now.Add(mythicPoolDelay))
	if inside.HP >= inHP || outside.HP != outHP {
		t.Fatalf("pool hurt inside %d->%d, outside %d->%d; want only the one 8.9 away", inHP, inside.HP, outHP, outside.HP)
	}
	s := r.ss[0]
	s.AcceptCutscenes()
	s.AcceptDungeonAnnouncements()
	pl := k.pools[0]
	drain(s)
	pl.sendBoundary(s, b.World, in.id, 1000)
	for _, m := range drain(s) {
		if opOfMsg(m) == protocol.OpcodeCinderPool {
			// marker, world, inst, shape, id, left, x, y, z, radius
			at := bytes.IndexByte(m, icetombRimeMarker)
			if at < 0 || len(m) < at+1+1+4+1+4+4+16 {
				t.Fatalf("short outline %x", m)
			}
			radius := binary.LittleEndian.Uint32(m[at+1+1+4+1+4+4+12:])
			if radius != 0x41100000 { // 9.0
				t.Fatalf("outline radius bits %#x; want 9", radius)
			}
			return
		}
	}
	t.Fatal("no outline sent")
}

func icetombGuards(w *World, in *dungeonInst) []*NPC {
	var out []*NPC
	for _, id := range in.icetomb.raid.adds {
		if n := w.NPCs[id]; n != nil && n.Name == icetombCornerName && !n.Dead {
			out = append(out, n)
		}
	}
	return out
}

// Each corner guard hates the whole raid, the nearest first, keeps fighting
// when its foe dies, and takes up the raised again; and it hits 40% softer.
func TestIcetombTuneGuardsFightTheWholeRaid(t *testing.T) {
	r, in, b := icetombRaidRig(t, 3)
	w := r.w
	corner := in.icetomb.config.Raid.Corners[0]
	for i, p := range r.ps {
		p.X, p.Y, p.Z = corner[0], corner[1], corner[2]+float32(5+20*i)
	}
	w.icetombCornerWaveLocked(in, b, 60, r.now)
	guards := icetombGuards(w, in)
	if len(guards) != 4 {
		t.Fatalf("%d guards", len(guards))
	}
	g := guards[0]
	if g.tmpl.MeleePct != in.icetomb.config.Raid.CornerMeleePct*60/100 || g.tmpl.SpecialFixed != 660 {
		t.Fatalf("guard melee %d%%, crit %d; want 60%% of the recipe's and 660", g.tmpl.MeleePct, g.tmpl.SpecialFixed)
	}
	for _, p := range r.ps {
		if g.Threats[p.ServerID] == 0 {
			t.Fatalf("guard has no hate for %s: %v", p.Name, g.Threats)
		}
	}
	first := r.ps[0]
	if g.CurrentEnemy != first.ServerID || g.Threats[first.ServerID] != 2 {
		t.Fatalf("guard charges %d (hate %v); want the nearest, %d", g.CurrentEnemy, g.Threats, first.ServerID)
	}
	delete(g.Threats, first.ServerID) // its foe died
	w.retargetLocked(g)
	if g.CurrentEnemy == 0 || g.CurrentEnemy == first.ServerID {
		t.Fatalf("guard went home after its foe died: enemy %d", g.CurrentEnemy)
	}
	w.icetombGuardsHateAllLocked(in) // raised again
	if g.Threats[first.ServerID] != 1 {
		t.Fatalf("the raised player was not taken up again: %v", g.Threats)
	}
}

// After the Queen the guards come at 20%, 10% and 3%; never those above 30%
// then, nor on the killing blow.
func TestIcetombTuneFinalGuardWaves(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, raid := r.w, in.icetomb.raid
	hit := func(to int) {
		t.Helper()
		if got := w.npcTakesLocked(b, b.HP-icetombHP(b, to), r.now); got <= 0 {
			t.Fatalf("hit to %d%% took %d", to, got)
		}
		b.HP = icetombHP(b, to)
	}
	raid.stage, raid.waves, b.HP = icetombFinal, 0, icetombHP(b, 30) // a keep from before the final waves
	hit(25)
	if n := len(icetombGuards(w, in)); n != 0 || raid.waves != 3 {
		t.Fatalf("at 25%%: %d guards, waves %d; want none, the three pre-Queen passed", n, raid.waves)
	}
	hit(19)
	if n := len(icetombGuards(w, in)); n != 4 || raid.waves != 4 {
		t.Fatalf("at 19%%: %d guards, waves %d", n, raid.waves)
	}
	hit(2)
	if n := len(icetombGuards(w, in)); n != 12 || raid.waves != 6 {
		t.Fatalf("at 2%%: %d guards, waves %d; want 12 (10%% and 3%%)", n, raid.waves)
	}

	raid.waves, b.HP = 5, icetombHP(b, 4)
	w.npcTakesLocked(b, b.HP, r.now) // the killing blow
	if n := len(icetombGuards(w, in)); n != 12 || raid.waves != 6 {
		t.Fatalf("the killing blow called guards: %d, waves %d", n, raid.waves)
	}
}

// At the Queen phase's end she says why she stops, over the HUD, and stands
// behind a blue ward the clients are sent; a reset gives her back her cloth.
func TestIcetombTuneQueenStepsOutBehindAWard(t *testing.T) {
	r, in, b := icetombRaidRig(t, 1)
	w, raid := r.w, in.icetomb.raid
	s := r.ss[0]
	s.AcceptCutscenes()
	s.AcceptDungeonAnnouncements()
	q := w.NPCs[raid.queen]
	red := w.NPCPieceAurasOf(q)[AuraChest]
	if red.Kind != database.AuraShell || red.Color != 0xFF3010FF {
		t.Fatalf("recipe cloth %v", red)
	}
	var e chanEntry
	w.fillChanEntryLocked(&e, q.ServerID, nil)
	if e.auras == nil || e.auras[AuraChest] != red {
		t.Fatal("the Queen's recipe auras are not on her channel")
	}
	w.addThreatLocked(b, r.ps[0].ServerID, 10)
	raid.stage, raid.at = icetombQueenFight, r.now
	drain(s)
	w.stepIcetombQueenLocked(in, b, r.now)
	if raid.stage != icetombFinal {
		t.Fatalf("stage %d", raid.stage)
	}
	said := false
	for _, m := range drain(s) {
		if opOfMsg(m) == protocol.OpcodeCutscene && len(m) > 10 && m[2] == protocol.DungeonAnnounceLine &&
			string(m[10:]) == icetombQueenName+": "+icetombQueenStepsOut {
			said = true
		}
	}
	if !said {
		t.Fatal("the Queen's pop-up line was not sent")
	}
	ward := database.ItemAura{Kind: database.AuraShell, Color: 0x3060FFFF}
	auras := w.NPCPieceAurasOf(q)
	for _, slot := range []int{AuraChest, AuraBracer, AuraGloves, AuraLegs, AuraBoots, AuraHelm, AuraRobe, AuraBody} {
		if auras[slot] != ward {
			t.Fatalf("slot %d is %v; want the blue ward", slot, auras[slot])
		}
	}
	e = chanEntry{}
	w.fillChanEntryLocked(&e, q.ServerID, nil)
	if e.auras == nil || e.auras[AuraBody] != ward {
		t.Fatal("the ward is not on her channel")
	}
	w.icetombResetRaidLocked(in, b)
	w.icetombQueenLookLocked(in)
	if a := w.NPCPieceAurasOf(q); a[AuraChest] != red || a[AuraBody].Shows() {
		t.Fatalf("after a reset: chest %v body %v", a[AuraChest], a[AuraBody])
	}
}

// The sacrifices' stacks scale the King's melee once: +5% each, +40% at eight.
func TestIcetombTuneStacksScaleKingMeleeOnce(t *testing.T) {
	r, in, b := icetombRaidRig(t, 1)
	w, raid := r.w, in.icetomb.raid
	tank := r.ps[0]
	// Heirloom's template: Mythic Nagafen's fixed 1463 with no least hit
	// lands that figure whole, so the stacks show exactly.
	tmpl := ClassTemplate{}
	if b.tmpl != nil {
		tmpl = *b.tmpl
	}
	tmpl.MeleeFixed, tmpl.MeleeMin = 1463, 0
	b.tmpl = &tmpl
	hit := func(stacks int) int {
		raid.stacks = stacks
		tank.HP = 1_000_000
		w.npcMeleeOnPlayerLocked(b, tank, 100, false, r.now)
		return 1_000_000 - tank.HP
	}
	base, eight := hit(0), hit(icetombMaxStacks)
	t.Logf("a King hit: %d at 0 stacks, %d at 8", base, eight)
	if base <= 0 || eight != base*140/100 {
		t.Fatalf("8 stacks gave %d; want %d (+40%%, once)", eight, base*140/100)
	}
	if w.icetombStackedLocked(b, 1000) != 1400 || w.icetombStackedLocked(w.NPCs[raid.queen], 1000) != 1000 {
		t.Fatal("stacks must scale the King's damage alone")
	}
	raid.stacks = 0
	if got := w.icetombRaidTakesLocked(in, b, 1000, r.now); got != 1000 {
		t.Fatalf("0 stacks: took %d", got)
	}
	raid.stacks = icetombMaxStacks
	if got := w.icetombRaidTakesLocked(in, b, 1000, r.now); got != 600 {
		t.Fatalf("8 stacks: took %d; want 600 (-40%%)", got)
	}
}
