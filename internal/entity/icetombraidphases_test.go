package entity

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func TestIcetombQueenHealingWindowAndThreat(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, raid := r.w, in.icetomb.raid
	q := w.NPCs[raid.queen]
	p := r.ps[0]
	w.addThreatLocked(b, p.ServerID, 321)
	b.HP = icetombHP(b, 30)
	b.X, b.Y, b.Z = q.X-2, q.Y, q.Z
	b.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{
		Class: 0, HPPct: 100, TakenPct: 100, MeleePct: 100, MeleeFixed: 1463, MeleeMin: 780,
	}}
	raid.stage, raid.at = icetombHealGrace, r.now.Add(3*time.Second)
	q.HP = q.MaxHP - 4000
	heal := &castState{spell: CastSpell{SpellID: 13, Def: SpellDef{Duration: 30 * time.Second, Effects: []SpellEffect{
		{Kind: EffectHP, Amount: 1000}, {Kind: EffectHPTick, Amount: 500}, {Kind: EffectStat, Stat: StatAC, Amount: 500},
	}}}}
	w.icetombHealQueenLocked(heal, p, r.ss[0], q, r.now, raid)
	if q.HP != q.MaxHP-2500 || len(q.Effects) != 1 || q.Effects[0].Mods != (StatMods{}) {
		t.Fatalf("queen healing or stat filter failed: hp %d, effects %v", q.HP, q.Effects)
	}
	health := q.HP
	outside := r.ps[1]
	outside.Instance++
	w.icetombHealQueenLocked(heal, outside, r.ss[1], q, r.now, raid)
	if q.HP != health {
		t.Fatal("a heal crossed copies")
	}
	w.stepIcetombQueenLocked(in, b, r.now.Add(2999*time.Millisecond))
	if q.HP != health || w.npcTakesLocked(q, 5000, r.now.Add(2999*time.Millisecond)) != 0 {
		t.Fatal("damage landed before the three-second head start")
	}
	w.stepIcetombQueenLocked(in, b, r.now.Add(3*time.Second))
	if raid.stage != icetombQueenFight || !raid.at.Equal(r.now.Add(63*time.Second)) ||
		b.CurrentEnemy != q.ServerID || q.HP != health-q.meleeTaken(1463) || b.Threats[p.ServerID] != 321 {
		t.Fatalf("first hit or pull state is wrong: stage %d, deadline %v, enemy %d, hp %d", raid.stage, raid.at, b.CurrentEnemy, q.HP)
	}
	w.tauntHateLocked(b, p.ServerID, 1, 100, p.Level)
	if w.pickEnemyLocked(b) != q.ServerID || w.npcTakesLocked(b, b.MaxHP, r.now.Add(4*time.Second)) != 0 {
		t.Fatal("the Queen phase lost its forced target or immunity")
	}
	w.stepIcetombQueenLocked(in, b, r.now.Add(62999*time.Millisecond))
	if raid.stage != icetombQueenFight {
		t.Fatal("queen phase ended before the whole survival period")
	}
	if w.npcTakesLocked(q, 5000, raid.at) != 0 {
		t.Fatal("queen took damage at the deadline")
	}
	w.stepIcetombQueenLocked(in, b, r.now.Add(63*time.Second))
	if raid.stage != icetombFinal || b.CurrentEnemy != p.ServerID || b.HP != icetombHP(b, 30) ||
		w.npcTakesLocked(b, 20, r.now.Add(63*time.Second)) != 20 {
		t.Fatal("the final phase did not restore threat at exactly 30%")
	}
}

func TestIcetombRaidAoEsStartAtNinetyFivePercent(t *testing.T) {
	r, in, b := icetombRaidRig(t, 5)
	w, f := r.w, in.icetomb
	tank := r.ps[0]
	for _, p := range r.ps {
		p.X, p.Y, p.Z = b.X, b.Y, b.Z+50
	}
	w.addThreatLocked(b, tank.ServerID, 50)
	w.stepIcetombRaidKitLocked(in, b, r.now)
	first := r.now.Add(mythicBreathFirst)
	b.HP = icetombHP(b, 95) + 1
	w.stepIcetombRaidKitLocked(in, b, first)
	if f.kit.beamSet || f.kit.brandArmed || !f.kit.brandImpact.IsZero() {
		t.Fatal("a raid AoE started above 95%")
	}

	b.HP--
	w.stepIcetombRaidKitLocked(in, b, first)
	if !f.kit.beamSet || f.raid.breathTarget == 0 ||
		!f.kit.breathImpact.Equal(first.Add(icetombFinalBreathWarn)) || !f.kit.brandArmed {
		t.Fatal("the pointed breath and opening marks did not activate at 95%")
	}
	w.stepIcetombRaidKitLocked(in, b, first.Add(mythicBrandFirst))
	if len(f.raid.marks) != 1 || f.raid.marks[0].id == tank.ServerID {
		t.Fatalf("expected one opening mark outside the tank, got %v", f.raid.marks)
	}
	mark := f.raid.marks[0]
	marked := w.Players[mark.id]
	marked.X += 14
	w.stepIcetombRaidKitLocked(in, b, f.kit.brandImpact)
	if pools := f.kit.pools; len(pools) != 1 || pools[0].x != marked.X || pools[0].z != marked.Z {
		t.Fatal("the opening ring did not drop at the marked player's new position")
	}

	next := f.kit.nextBreath
	w.stepIcetombRaidKitLocked(in, b, next)
	anchor := f.raid.breathTarget
	if anchor == 0 {
		t.Fatal("the opening breath did not repeat")
	}
	b.HP -= w.icetombRaidTakesLocked(in, b, b.MaxHP, next)
	if f.raid.stage != icetombReturnWest || f.kit.beamSet || f.raid.breathTarget != 0 || w.NPCs[anchor] != nil {
		t.Fatal("the 70% shield gate did not cancel the opening breath")
	}
}

func TestIcetombRaidMarkCountsByPhase(t *testing.T) {
	cases := []struct {
		name  string
		stage icetombRaidPhase
		count int
	}{
		{"west shield", icetombShieldWest, 0},
		{"between shields", icetombBetween, 2},
		{"east shield", icetombShieldEast, 0},
		{"Queen", icetombQueenFight, 2},
		{"final", icetombFinal, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, in, b := icetombRaidRig(t, 5)
			w, f := r.w, in.icetomb
			tank := r.ps[0].ServerID
			w.addThreatLocked(b, tank, 50)
			f.raid.stage, f.raid.tank = tc.stage, tank
			b.HP = icetombHP(b, 70)
			w.stepIcetombRaidKitLocked(in, b, r.now)
			w.stepIcetombRaidKitLocked(in, b, r.now.Add(mythicBrandFirst))
			if len(f.raid.marks) != tc.count {
				t.Fatalf("marked %d players, want %d", len(f.raid.marks), tc.count)
			}
			seen := map[EntityID]bool{tank: true}
			for _, mark := range f.raid.marks {
				if seen[mark.id] {
					t.Fatalf("duplicate or tank marked: %d", mark.id)
				}
				seen[mark.id] = true
			}
		})
	}
}

func TestIcetombMarkTargetsAndFinalDirection(t *testing.T) {
	r, in, b := icetombRaidRig(t, 5)
	w, f := r.w, in.icetomb
	for _, count := range []int{2, 4} {
		targets := icetombMarkTargets(r.ps, r.ps[0].ServerID, count, func(n int) int { return n - 1 })
		seen := make(map[EntityID]bool)
		for _, p := range targets {
			if p == r.ps[0] || seen[p.ServerID] {
				t.Fatal("duplicate or tank in marks")
			}
			seen[p.ServerID] = true
		}
		if len(seen) != count || len(icetombMarkTargets(r.ps[:2], r.ps[0].ServerID, count, func(int) int { return 0 })) != 1 {
			t.Fatal("wrong number of unique eligible marks")
		}
	}
	f.raid.stage = icetombFinal
	f.kit.nextBreath = r.now
	tank, raid := r.ps[0], r.ps[1]
	tank.X, tank.Y, tank.Z = b.X, b.Y, b.Z+10
	raid.X, raid.Y, raid.Z = b.X, b.Y, b.Z+18
	raid.HP, raid.MaxHP = 100000, 100000
	w.addThreatLocked(b, tank.ServerID, 50)
	w.icetombFinalBreathLocked(in, b, r.now)
	if !w.icetombHoldsLocked(b, r.now) || !f.kit.beamSet || !f.kit.nextBreath.Equal(r.now.Add(20*time.Second)) {
		t.Fatal("point did not lock the King for the breath")
	}
	tank.X, tank.Z = b.X+12, b.Z
	w.icetombFinalBreathLocked(in, b, r.now.Add(1999*time.Millisecond))
	if raid.HP != 100000 {
		t.Fatal("breath damaged the raid before the warning elapsed")
	}
	w.icetombFinalBreathLocked(in, b, r.now.Add(2*time.Second))
	if raid.HP >= 100000 || tank.HP != 9000 || !f.kit.beam.contains(raid.X, raid.Z, icetombFinalBreathReach, icetombFinalBreathHalf) {
		t.Fatal("the breath did not stay on the pointed heading")
	}
	for i := 1; i <= 4; i++ {
		w.icetombFinalBreathLocked(in, b, r.now.Add(2*time.Second+time.Duration(i)*500*time.Millisecond))
	}
	n := 100000 - raid.HP
	if n != 2*f.config.Raid.FinalBreathBase || w.icetombHoldsLocked(b, r.now.Add(4*time.Second)) {
		t.Fatalf("expected exactly two damage seconds, took %d", n)
	}
	samples := 1000
	sum := 0
	for range samples {
		sum += icetombKitTaken(f.config.Raid.FinalBreathBase/2, 315, true)
	}
	t.Logf("public resistance model final breath at 315 CR, zero stacks: %.0f damage per second", float64(2*sum)/float64(samples))
}

func TestIcetombSacrificeSpawnHP(t *testing.T) {
	const want = 22_680
	for _, phase := range []icetombRaidPhase{icetombReturnWest, icetombReturnEast} {
		r, in, king := icetombRaidRig(t, 2)
		raid := in.icetomb.raid
		raid.stage = phase
		r.w.icetombArriveAtThroneLocked(in, king, r.now)
		if len(raid.marches) != 1 {
			t.Fatalf("phase %d: expected one sacrifice at shield start, got %d", phase, len(raid.marches))
		}
		add := r.w.NPCs[raid.marches[0].id]
		if add.HP != want || add.MaxHP != want {
			t.Errorf("phase %d: sacrifice spawned with %d/%d HP, want %d/%d", phase, add.HP, add.MaxHP, want, want)
		}
	}
}

func TestIcetombRaidKeepRestoresShieldHPAndStage(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	b.HP = icetombHP(b, 30)
	f.started, f.raid.stage, f.raid.stacks, f.raid.waves = true, icetombReturnEast, 14, 3
	w.icetombArriveAtThroneLocked(in, b, r.now)
	w.NPCs[f.iceBlock].HP = 1700
	f.raid.claimed = map[uint32]icetombRoom{r.ps[0].CharServerID: icetombWest}
	w.icetombMarchLocked(in, b, r.now.Add(5*time.Second))
	f.raid.marches[1].next = 2
	w.killNPC(w.NPCs[f.raid.marches[0].id])
	captured := r.now.Add(6 * time.Second)
	kept := w.KeepDungeons(captured)
	resume := newDungeons(t, 0).w
	d := fullNamedKingRecipe(t)
	resume.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	resume.RestoreDungeons(kept)
	resume.DungeonsResumed(captured.Add(5 * time.Second))
	copy := resume.dungeons.insts[in.id].icetomb
	if copy.raid.stage != icetombShieldEast || copy.raid.stacks != 14 || copy.raid.waves != 3 ||
		len(copy.raid.marches) != 1 || !copy.raid.marches[0].endsAt.Equal(r.now.Add(36*time.Second)) ||
		!copy.raid.nextMarchAt.Equal(r.now.Add(15*time.Second)) || copy.raid.nextMarchRoute != 2 ||
		!resume.NPCs[copy.boss].NoSelect ||
		resume.NPCs[copy.iceBlock] == nil || resume.NPCs[copy.iceBlock].NoSelect ||
		resume.NPCs[copy.iceBlock].HP != 1700 ||
		copy.raid.swords[0].char != 0 || copy.raid.marches[0].route != 1 || copy.raid.marches[0].next != 2 ||
		copy.iceBlock == 0 || copy.blockers[0] != 0 || copy.blockers[1] != 0 {
		t.Fatal("keep restored the wrong gate, sword or march state")
	}

	// A keep from the old stagger used a slot for each route.
	legacy := kept.Insts[0].Icetomb.Raid
	legacy.Walkers[1] = &legacy.Marches[0]
	legacy.MarchSpawn[2] = captured.Add(time.Second)
	legacy.MarchSpawn[3] = captured.Add(4 * time.Second)
	legacy.Marches, legacy.NextMarchAt, legacy.NextMarchRoute = nil, time.Time{}, 0
	resume = newDungeons(t, 0).w
	resume.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	resume.RestoreDungeons(kept)
	resume.DungeonsResumed(captured.Add(5 * time.Second))
	restored := resume.dungeons.insts[in.id]
	raid := restored.icetomb.raid
	nextAt := captured.Add(6 * time.Second)
	if len(raid.marches) != 1 || raid.marches[0].route != 1 || raid.marches[0].next != 2 ||
		!raid.nextMarchAt.Equal(nextAt) || raid.nextMarchRoute != 2 {
		t.Fatal("legacy keep lost its active walker or next route")
	}
	resume.icetombMarchLocked(restored, resume.NPCs[restored.icetomb.boss], nextAt)
	if len(raid.marches) != 2 || raid.marches[1].route != 2 || raid.nextMarchRoute != 3 ||
		!raid.nextMarchAt.Equal(nextAt.Add(5*time.Second)) {
		t.Fatal("legacy keep did not continue at the new cadence")
	}
}

func TestIcetombQueenProvisionalStackCalibration(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, raid := r.w, in.icetomb.raid
	q := w.NPCs[raid.queen]
	b.X, b.Y, b.Z = q.X-2, q.Y, q.Z
	b.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{
		Class: 0, HPPct: 100, TakenPct: 100, MeleePct: 100, MeleeFixed: 1245, MeleeMin: 663,
		ProcChance: 35, ProcDamage: 3600, ProcResist: "CR", ProcName: "Rimefire",
		Special: "Critical Hit", SpecialFixed: 3400, SpecialEvery: 30, SpecialFirst: 30, SpecialJitter: 5,
	}}
	length, _, _, _ := npcRound(b)
	before := templateIntn
	random := rand.New(rand.NewSource(20261210))
	templateIntn = random.Intn
	t.Cleanup(func() { templateIntn = before })
	for _, stacks := range []int{0, 8, icetombMaxStacks} {
		rounds := make([]float64, 0, 32)
		for range cap(rounds) {
			raid.stage, raid.at, raid.stacks = icetombQueenFight, r.now.Add(60*time.Second), stacks
			b.castsAt, b.CurrentEnemy, b.chase = q.ServerID, q.ServerID, chaseState{}
			b.endRound()
			b.endTemplateFight()
			q.Dead, q.HP = false, q.MaxHP
			for elapsed := time.Duration(0); elapsed < 60*time.Second; elapsed += 100 * time.Millisecond {
				w.npcFightNPCLocked(b, q, r.now.Add(elapsed))
				if q.Dead {
					rounds = append(rounds, float64(elapsed)/float64(time.Second))
					break
				}
			}
		}
		if len(rounds) != 32 {
			t.Fatalf("some unhealed Queens survived, stacks %d", stacks)
		}
		slices.Sort(rounds)
		median := (rounds[15] + rounds[16]) / 2
		t.Logf("Queen with %d stacks: median %.1f seconds (%d rounds started in 32 local unhealed pulls); breath at 315 CR is %d DPS",
			stacks, median, 1+int(time.Duration(median*float64(time.Second))/length), w.icetombStackedLocked(b, 3000))
		// After the King's melee reduction the unbuffed Queen fight reaches
		// the third round. At both the old and new cap it reaches the second.
		want := 2
		if stacks == 0 {
			want = 3
		}
		if got := 1 + int(time.Duration(median*float64(time.Second))/length); got != want {
			t.Errorf("%d stacks: Queen's median %.1f seconds, got %d rounds, want %d", stacks, median, got, want)
		}
	}
}

func TestIcetombPlayerOnlyRosterBudget(t *testing.T) {
	// Reserve three seconds for the bank crossing and target pickup.
	const damageWindow = 57
	for _, size := range []int{10, 8, 6} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			r, in, b := icetombRaidRig(t, size)
			w := r.w
			if got := len(w.raidPlayersLocked(b.World, in.id)); got != size || len(w.raidMercsLocked(b.World, in.id)) != 0 {
				t.Fatalf("entry had %d players, expected %d without mercs", got, size)
			}
			total := float64(4 * in.icetomb.config.Raid.SacrificeHP * icetombSacrificeHPPct / 100)
			for _, carrying := range []int{1, 2} {
				t.Logf("%d players, %d occupied by relics: %.0f raid DPS and %.0f DPS per remaining player after target pickup",
					size, carrying, total/damageWindow, total/(damageWindow*float64(size-carrying)))
			}
		})
	}
}

func TestIcetombQueenPlayerHealingRotation(t *testing.T) {
	r, in, b := icetombRaidRig(t, 6)
	w, raid := r.w, in.icetomb.raid
	q := w.NPCs[raid.queen]
	b.X, b.Y, b.Z = q.X-2, q.Y, q.Z
	b.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{
		Class: 0, HPPct: 100, TakenPct: 100, MeleePct: 100, MeleeFixed: 1245, MeleeMin: 663,
		ProcChance: 35, ProcDamage: 3600, ProcResist: "CR", ProcName: "Rimefire",
		Special: "Critical Hit", SpecialFixed: 3400, SpecialEvery: 30, SpecialFirst: 30,
	}}
	if n := creatureResists(StatCR, q, -3600, r.now); n != 0 {
		t.Fatalf("the Queen took %d Rimefire damage", -n)
	}
	healer := r.ps[0]
	healer.Cha = 400
	healer.Wis = 400
	backup := r.ps[1]
	backup.Cha = 400
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	// Rehearse two player spell schedules. Landings leave cast and
	// recast time, including the cast landing delay, and time to move.
	// The fixture supplies power and casts within range.
	type landing struct {
		at     time.Duration
		caster *Player
		spell  CastSpell
	}
	heal := func(id int, line string) CastSpell {
		return CastSpell{SpellID: id, Def: ParseSpellText(line)}
	}
	hope := heal(906765, "Target, Increase Hitpoints by 366 ; Increase 28% based on CHA, Increase HP per tic by 366 ; Increase 28% based on CHA, 12sec")
	faith := heal(906787, "Target, Increase Hitpoints by 1538 ; Increase 28% based on CHA")
	touch := heal(701244, "Target, Increase Hitpoints by 1000 ; Increase 20% based on WIS")
	aid := heal(701156, "Target, Increase Hitpoints by 640 ; Increase 25% based on CHA, Increase HP per tic by 640 ; Increase 25% based on CHA, 18sec")
	light := heal(906748, "Target, Increase Hitpoints by 704 ; Increase 39% based on CHA")
	main := []landing{
		{ms(4500), healer, hope}, {ms(6500), healer, touch}, {ms(10200), healer, faith},
		{ms(12700), healer, aid}, {ms(17200), healer, hope}, {ms(20500), healer, light},
		{ms(21500), healer, touch}, {ms(27700), healer, hope}, {ms(32700), healer, faith},
		{ms(38300), healer, hope}, {ms(38800), healer, touch}, {ms(45200), healer, aid},
		{ms(49700), healer, hope}, {ms(55200), healer, faith}, {ms(55800), healer, touch},
		{ms(60300), healer, hope},
	}
	assist := []landing{
		{ms(5500), backup, hope}, {ms(11500), backup, faith}, {ms(17500), backup, hope},
		{ms(31500), backup, hope}, {ms(35500), backup, faith}, {ms(43500), backup, hope},
		{ms(55500), backup, hope}, {ms(59500), backup, faith},
	}
	// Keep both original healing schedules. Also exercise a second late
	// Light from the backup at maximum stacks.
	const (
		solo = iota
		assisted
		lateLight
	)
	for _, stacks := range []int{0, 8, icetombMaxStacks} {
		for support := solo; support <= lateLight; support++ {
			if support == lateLight && stacks != icetombMaxStacks {
				continue
			}
			raid.stage, raid.at, raid.stacks = icetombHealGrace, r.now.Add(3*time.Second), stacks
			b.castsAt, b.CurrentEnemy, b.chase = 0, 0, chaseState{}
			b.endRound()
			b.endTemplateFight()
			q.Dead, q.HP, q.Effects = false, q.MaxHP, nil
			options := main
			if support != solo {
				options = append(append([]landing{}, options...), assist...)
			}
			if support == lateLight {
				options = append(options, landing{ms(51000), backup, light})
			}
			low := q.HP
			aliveSeconds := 0.0
			for elapsed := time.Duration(0); elapsed <= 63*time.Second; elapsed += 100 * time.Millisecond {
				now := r.now.Add(elapsed)
				for _, effect := range q.Effects {
					if now.Before(effect.Until) {
						w.tickNPCEffectLocked(q, effect, now)
					}
				}
				for _, cast := range options {
					if elapsed == cast.at {
						w.icetombHealQueenLocked(&castState{spell: cast.spell}, cast.caster, nil, q, now, raid)
					}
				}
				switch {
				case raid.stage == icetombHealGrace:
					w.stepIcetombQueenLocked(in, b, now)
				case raid.stage == icetombQueenFight:
					w.npcFightNPCLocked(b, q, now)
				}
				low = min(low, q.HP)
				if q.Dead {
					break
				}
				aliveSeconds = elapsed.Seconds()
			}
			t.Logf("Queen with %d stacks, support schedule %d: lived %.1f seconds of 63, lowest HP %d",
				stacks, support, aliveSeconds, low)
			if (stacks == 0 && support == solo || stacks == 8 && support == assisted || support == lateLight) && q.Dead {
				t.Fatalf("tested player rotation fell short at %d stacks with support schedule %d", stacks, support)
			}
		}
	}
}
