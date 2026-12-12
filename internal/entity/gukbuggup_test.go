package entity

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/worlds"
)

func startBuggupTest(t *testing.T) (*dungeonsRig, *dungeonInst, *NPC) {
	t.Helper()
	r := gukWardRig(t, "heirloom")
	in := enterGukWard(t, r, 0)
	return r, in, engageBuggupTest(t, r, in)
}

func engageBuggupTest(t *testing.T, r *dungeonsRig, in *dungeonInst) *NPC {
	t.Helper()
	w, p, f := r.w, r.ps[0], in.buggup
	b := w.NPCs[f.boss]
	w.templates.sheets = map[int]*petSheet{}
	for i, e := range buggupElements {
		w.templates.sheets[e.spell] = &petSheet{PetStats: database.PetStats{Name: e.name, Level: 60, Model: uint32(100 + i), Size: 1.5}}
	}
	w.SpatialIndex.Update(b.ServerID, b.X, b.Z, 24783.2, 29006.6)
	b.X, b.Y, b.Z = 24783.2, 4, 29006.6
	b.SpawnX, b.SpawnY, b.SpawnZ = b.X, b.Y, b.Z
	p.X, p.Y, p.Z = b.X, b.Y, b.Z
	w.addThreatLocked(b, p.ServerID, 400)
	if b.CurrentEnemy != 0 || w.npcTakesLocked(b, 99, r.now) != 0 || b.buggupShell {
		t.Fatal("premature fight or shell")
	}
	if !w.TalkBuggup(p, b.ServerID) || !w.TalkBuggup(p, b.ServerID) || f.phase != buggupWalking || f.pet != 0 {
		t.Fatal("talk failed to start one walking event")
	}
	for i := 0; i < 140 && f.phase == buggupWalking; i++ {
		r.now = r.now.Add(100 * time.Millisecond)
		w.pathSystem(r.now)
		w.stepBuggupLocked(in, r.now)
	}
	if !b.buggupShell || f.phase != buggupWave || distXZ(b.X, b.Z, buggupPool.X, buggupPool.Z) > .15 {
		t.Fatalf("did not walk to the mark: %v %v, phase %v", b.X, b.Z, f.phase)
	}
	return b
}

func TestBuggupFullTrial(t *testing.T) {
	r, in, b := startBuggupTest(t)
	w, p, f := r.w, r.ps[0], in.buggup
	// Exercise the trial with Buggup chosen as the caster for the King.
	w.removeGukWardLocked(in)
	w.restoreGukCourtLocked(in, buggupRow)
	other := enterGukWard(t, r, 1)
	spectator := r.ps[1]
	spectator.X, spectator.Y, spectator.Z = p.X, p.Y, p.Z
	otherHP := spectator.HP
	merc := &NPC{ServerID: w.allocFreeIDLocked(), Owner: p.ServerID, World: 14, Instance: in.id, HP: 10000, MaxHP: 10000}
	merc.merc = &mercState{owner: p, npc: merc, body: &Player{HP: merc.HP, MaxHP: merc.MaxHP}}
	w.putNPCLocked(merc)
	w.mercs = map[EntityID][]*mercState{p.ServerID: {merc.merc}}
	seen := map[int]bool{}
	for i := 0; i < 4; i++ {
		idx := f.order[i]
		e := buggupElements[idx]
		pet := w.NPCs[f.pet]
		if f.waves != i+1 || seen[idx] || pet.Name != e.name || pet.sheet != w.templates.sheets[e.spell] || pet.Level != 60 || pet.HP != (b.HP*15+50)/100 || pet.X != buggupFront.X || pet.Instance != in.id {
			t.Fatal("incorrect pet", i, pet.Name)
		}
		seen[idx] = true
		if f.reach == 0 || len(f.marks) < 2 || !b.buggupShell || b.NPCType&0x80 == 0 {
			t.Fatal("missing boss shield or marked lane")
		}
		end := float32(0)
		for j, id := range f.marks {
			m := w.NPCs[id]
			length, model := float32(3), e.art.Body
			if j < 4 {
				length, model = 1, e.art.Lead
			}
			mid := end + length/2
			if m == nil || !m.NoSelect || m.Instance != in.id || m.ModelID != model || distXZ(m.X, m.Z, b.X+mid*f.beam.dx, b.Z+mid*f.beam.dz) > .01 ||
				absf(float32(math.Sin(float64(m.Facing)))-f.beam.dx) > .001 || absf(float32(math.Cos(float64(m.Facing)))-f.beam.dz) > .001 {
				t.Fatal("floor does not follow the locked aim")
			}
			end += length
		}
		if end != f.reach {
			t.Fatal("floor extends beyond or falls short of the damage zone")
		}
		p.X, p.Y, p.Z = b.X+4*f.beam.dx, b.Y, b.Z+4*f.beam.dz
		merc.X, merc.Y, merc.Z, merc.HP = p.X, p.Y, p.Z, merc.MaxHP
		p.HP = p.MaxHPNow()
		old := p.HP
		w.visibilitySystem()
		drain(r.ss[0])
		w.stepBuggupLocked(in, f.impact.Add(-time.Millisecond))
		checkAnimation := func(active bool) {
			t.Helper()
			casts := castsIn(drain(r.ss[0]))
			visible := 0
			for _, id := range f.marks {
				obj := w.objectIDSeenByLocked(r.ss[0], id)
				if obj == 0 {
					continue
				}
				visible++
				found := slices.ContainsFunc(casts, func(c b1) bool { return c.caster == obj && c.target == obj && c.fx == e.art.Effect })
				if found != active {
					t.Fatalf("%s lane segment %d: animated=%v, want %v", e.name, id, found, active)
				}
			}
			if visible == 0 {
				t.Fatal("no lane segments visible")
			}
		}
		checkAnimation(false)
		if p.HP != old {
			t.Fatal("damage before the warning ended")
		}
		w.stepBuggupLocked(in, f.impact)
		checkAnimation(true)
		if merc.HP != 7000 || old-p.HP != p.MaxHPNow()*30/100 || spectator.HP != otherHP {
			t.Fatal("lane failed to hit in-instance player only", p.HP, old)
		}
		p.X += 10 * f.beam.dz
		p.Z -= 10 * f.beam.dx
		old = p.HP
		w.stepBuggupLocked(in, f.impact.Add(mythicBeamEvery))
		checkAnimation(true)
		if p.HP != old {
			t.Fatal("stepping sideways failed to avoid damage")
		}
		// Return from the lateral lane-dodge probe to the pool platform.
		w.putAtLocked(p, 14, buggupFront.X, buggupFront.Y, buggupFront.Z)
		r.now = f.impact.Add(time.Second)
		marks := append([]EntityID(nil), f.marks...)
		w.killNPC(pet)
		w.stepBuggupLocked(in, r.now)
		for _, id := range marks {
			if w.NPCs[id] != nil {
				t.Fatal("totem survived its wave")
			}
		}
		if in.gukWard == nil {
			t.Fatal("a pet death lowered the King's ward")
		}
		if i == 3 {
			break
		}
		if !b.buggupShell || len(w.gates.due) != 1 || w.gates.due[0].P != p || w.gates.due[0].To != buggupWater {
			t.Fatal("missing single DROWN teleport", w.gates.due)
		}
		w.gates.due = nil
		p.X, p.Y, p.Z = buggupWater.X, buggupWater.Y, buggupWater.Z
		w.stepBuggupLocked(in, r.now.Add(buggupGap-time.Millisecond))
		if f.pet != 0 {
			t.Fatal("early summon")
		}
		r.now = r.now.Add(buggupGap)
		w.stepBuggupLocked(in, r.now)
	}
	if f.seals[0][0] == 0 || f.seals[1][0] == 0 || b.buggupShell || b.gukProtected || f.phase != buggupFighting || b.CurrentEnemy != p.ServerID || len(w.gates.due) != 0 || other.buggup.phase != buggupIdle {
		t.Fatal("wrong final phase, target, teleport or instance")
	}
	w.killNPC(b)
	w.stepBuggupLocked(in, r.now)
	if in.buggup != nil || in.gukWard != nil || other.gukWard == nil {
		t.Fatal("trial survived Buggup's death")
	}
}

func TestBuggupWipeAndClose(t *testing.T) {
	r, in, b := startBuggupTest(t)
	p, f := r.ps[0], in.buggup
	ids := append([]EntityID{f.pet}, f.marks...)
	p.HP = 0
	r.w.stepBuggupLocked(in, r.now)
	if f.phase != buggupIdle || b.buggupShell || !b.gukProtected || b.X != b.SpawnX {
		t.Fatal("wipe failed to reset boss")
	}
	for _, id := range ids {
		if r.w.NPCs[id] != nil {
			t.Fatal("wipe left a summon")
		}
	}
	p.HP = p.MaxHP
	p.X, p.Y, p.Z = b.X, b.Y, b.Z
	if !r.w.TalkBuggup(p, b.ServerID) {
		t.Fatal("could not restart after wipe")
	}
	r.w.spawnBuggupPetLocked(f, b, p, r.now)
	ids = append([]EntityID{f.pet}, f.marks...)
	for _, row := range f.seals {
		ids = append(ids, row[:]...)
	}
	r.w.dungeonCloseLocked(in, "test", r.now)
	for _, id := range ids {
		if r.w.NPCs[id] != nil {
			t.Fatal("instance close left a summon")
		}
	}
}

func TestBuggupRepeatsLaneOnlyDuringWave(t *testing.T) {
	r, in, b := startBuggupTest(t)
	w, p, f := r.w, r.ps[0], in.buggup
	first := f.impact
	if first != r.now.Add(2*time.Second) {
		t.Fatalf("initial warning lasted %v, want 2s", first.Sub(r.now))
	}
	next := first.Add(10 * time.Second)
	old := f.beam
	marks := append([]EntityID(nil), f.marks...)
	p.X, p.Z = b.X, b.Z+5
	for i := 0; i < 20; i++ {
		w.stepBuggupLocked(in, first.Add(time.Duration(i)*500*time.Millisecond))
		if f.hits != i+1 || f.beam != old {
			t.Fatalf("pulse %d lost or redirected", i+1)
		}
	}
	w.stepBuggupLocked(in, next.Add(-time.Millisecond))
	if f.hits != 20 || len(f.marks) == 0 {
		t.Fatal("last pulse lost its emitter or repeated")
	}
	w.stepBuggupLocked(in, next)
	for _, id := range marks {
		if w.NPCs[id] != nil {
			t.Fatal("old lane survived rotation")
		}
	}
	if f.beam.dz < .99 || len(f.marks) == 0 || f.impact != next.Add(2*time.Second) {
		t.Fatal("second cast did not aim at the player's new position")
	}
	// With no player movement and a missed tick, still warn in a new direction.
	old = f.beam
	next = f.impact.Add(10 * time.Second)
	w.stepBuggupLocked(in, next)
	if f.hits != 0 || f.impact != next.Add(2*time.Second) || len(f.marks) == 0 || old.dx*f.beam.dx+old.dz*f.beam.dz > .87 {
		t.Fatal("stationary target repeated the previous lane or skipped the warning")
	}
	w.killNPC(w.NPCs[f.pet])
	w.stepBuggupLocked(in, next.Add(time.Millisecond))
	if !f.impact.IsZero() || len(f.marks) != 0 || len(w.gates.due) != 1 {
		t.Fatal("cast survived the death of its pet")
	}
	travel := w.gates.due[0]
	placed, changed, ok := w.PlaceRespawn(p.ServerID, travel.To.X, travel.To.Y, travel.To.Z, travel.To.World)
	if !ok || changed || placed.Instance != in.id || placed.X != buggupWater.X || placed.Y != buggupWater.Y || placed.Z != buggupWater.Z {
		t.Fatal("undertow left the instance or missed the water mark")
	}
}

func TestBuggupRoomPassages(t *testing.T) {
	r, in, _ := startBuggupTest(t)
	w, p, f := r.w, r.ps[0], in.buggup
	other := enterGukWard(t, r, 1)
	visitor := r.ps[1]
	mode := MoveCheck()
	SetMoveCheck(MoveCheckOff)
	t.Cleanup(func() { SetMoveCheck(mode) })
	seals := f.seals
	step := func(p *Player, a, b [3]float32, blocked bool) {
		t.Helper()
		p.door = doorWatch{}
		w.putAtLocked(p, 14, a[0], a[1], a[2])
		w.ApplyClientUpdate(p.ServerID, ClientUpdate{X: b[0], Y: b[1], Z: b[2], At: r.now})
		if p.door.back != blocked || (blocked && [3]float32{p.X, p.Y, p.Z} != a) || (!blocked && [3]float32{p.X, p.Y, p.Z} != b) {
			t.Fatalf("passage %v to %v, wanted blocked=%v, got %v", a, b, blocked, p.door)
		}
	}
	for i, pair := range [][2][3]float32{
		{{24810, -2, 28995.9}, {24818, -2, 28995.9}},
		{{24787.4, 4, 29019}, {24787.4, 4, 29026}},
	} {
		for _, id := range seals[i] {
			if n := w.NPCs[id]; n == nil || n.ModelID != worlds.GukDoorBarrier || n.Instance != in.id || n.NPCType&0x80 == 0 {
				t.Fatal("missing door graphic")
			}
		}
		a, b := pair[0], pair[1]
		step(p, a, b, true)
		step(p, b, a, true)
		step(visitor, a, b, false)
		a[1] += 8
		b[1] += 8
		step(p, a, b, false)
	}
	if other.buggup.seals[0][0] != 0 {
		t.Fatal("other instance was sealed")
	}
	step(p, [3]float32{24785, 4, 29026}, [3]float32{24785, 4, 29020}, true)
	w.stepBuggupLocked(in, r.now) // the only player is outside the exit
	if f.phase != buggupIdle || p.door.back {
		t.Fatal("exterior player kept the fight running or stayed blocked")
	}
	step(p, [3]float32{24785, 4, 29026}, [3]float32{24785, 4, 29020}, false)
	for _, row := range seals {
		for _, id := range row {
			if w.NPCs[id] != nil {
				t.Fatal("ward left on wipe")
			}
		}
	}
}

func TestBuggupPoolMud(t *testing.T) {
	r, in, b := startBuggupTest(t)
	w, p := r.w, r.ps[0]
	w.SetEnv(seaWater{})
	p.Speed = RunSpeed
	p.MoveRateBonus = 40
	normal := p.SpeedNow()
	move := func(x, y, z float32) {
		t.Helper()
		if _, _, ok := w.PlaceRespawn(p.ServerID, x, y, z, 14); !ok {
			t.Fatal("placement failed")
		}
	}
	move(buggupWater.X, buggupWater.Y, buggupWater.Z)
	if p.buggupMud != in.id || math.Abs(float64(p.SpeedNow()-normal*3/RunSpeed)) > .0001 {
		t.Fatal("undertow failed to slow buffed player", p.SpeedNow(), normal)
	}
	move(buggupFront.X, buggupFront.Y, buggupFront.Z)
	if p.buggupMud != 0 || p.SpeedNow() != normal {
		t.Fatal("dry ledge failed to restore speed")
	}
	move(buggupWater.X, buggupWater.Y, buggupWater.Z)
	saved := in.buggup.seals
	w.killNPC(b)
	w.stepBuggupLocked(in, r.now)
	if p.buggupMud != 0 || p.SpeedNow() != normal {
		t.Fatal("boss death left a slow")
	}
	for _, row := range saved {
		for _, id := range row {
			if w.NPCs[id] != nil {
				t.Fatal("boss death left a ward")
			}
		}
	}
	move(buggupWater.X, buggupWater.Y, buggupWater.Z)
	if p.buggupMud != 0 {
		t.Fatal("idle pool slowed the player")
	}
}

func TestBuggupFourPlayerDoorSeals(t *testing.T) {
	r := gukWardRigWithPlayers(t, "heirloom", 5)
	w := r.w
	party, visitor := r.ps[:4], r.ps[4]
	r.group(party...)
	in := enterGukWard(t, r, 0)
	for i := 1; i < len(party); i++ {
		if enterGukWard(t, r, i) != in {
			t.Fatal("party split between instances")
		}
	}
	enterGukWard(t, r, 4)
	boss := engageBuggupTest(t, r, in)
	trial := in.buggup
	for _, p := range r.ps {
		w.putAtLocked(p, 14, buggupFront.X, buggupFront.Y, buggupFront.Z)
	}
	// More nearby actors than the retail client can display, even before
	// the pet's totems and lane markers enter view.
	for i := 0; i < 30; i++ {
		n := &NPC{ServerID: w.allocFreeIDLocked(), World: 14, Instance: in.id, X: buggupFront.X, Y: buggupFront.Y, Z: buggupFront.Z, HP: 1, MaxHP: 1}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	w.visibilitySystem()
	var seals []EntityID
	for i, row := range trial.seals {
		seals = append(seals, row[:]...)
		seals = append(seals, trial.blockers[i])
	}
	for i, p := range r.ps {
		visible := GetOrCreateVisibility(r.ss[i]).ChannelEntity
		for _, id := range seals {
			if slices.Contains(visible, id) != (p != visitor) {
				t.Fatalf("incorrect visibility of seal %d for %s", id, p.Name)
			}
		}
		for _, d := range buggupDoors {
			for _, along := range []float32{d.low + .05, d.low + 3, d.low + 5.95} {
				ax, az := d.axes(d.plane-5, along)
				bx, bz := d.axes(d.plane+5, along)
				for _, h := range []float32{d.floor + .1, d.floor + 5.9} {
					_, out := w.blockerBetweenLocked(p, 14, ax, h, az, bx, h, bz, r.now)
					_, back := w.blockerBetweenLocked(p, 14, bx, h, bz, ax, h, az, r.now)
					if out != (p != visitor) || back != out {
						t.Fatalf("incorrect collision at %v for %s", d, p.Name)
					}
				}
			}
		}
	}
	for wave := 0; wave < 4; wave++ {
		// A party member outside the exit during wave two rejoins on wave three.
		inside := party
		if wave == 1 {
			w.putAtLocked(party[3], 14, 24785, 4, 29025)
			inside = party[:3]
		} else {
			w.putAtLocked(party[3], 14, 24785, 4, 29008)
		}
		w.killNPC(w.NPCs[trial.pet])
		w.stepBuggupLocked(in, r.now)
		if wave == 3 && len(w.gates.due) != 0 {
			t.Fatal("Drown fired after the last pet")
		}
		if wave < 3 {
			got := map[*Player]int{}
			for _, trip := range w.gates.due {
				if trip.To != buggupWater {
					t.Fatal("wrong pool", trip.To)
				}
				got[trip.P]++
			}
			if len(w.gates.due) != len(inside) || got[visitor] != 0 {
				t.Fatalf("Drown targets on wave %d: %v", wave, got)
			}
			for _, q := range inside {
				if got[q] != 1 {
					t.Fatalf("Drown missed or repeated %s on wave %d", q.Name, wave)
				}
			}
			w.gates.due = nil
			r.now = r.now.Add(buggupGap)
			w.stepBuggupLocked(in, r.now)
		}
	}
	party[0].HP = 0
	boss.Threats, boss.CurrentEnemy = nil, 0
	w.stepBuggupLocked(in, r.now)
	if trial.phase != buggupFighting || boss.CurrentEnemy != party[1].ServerID {
		t.Fatal("losing the first target interrupted the fight")
	}
	for _, id := range seals {
		if w.NPCs[id] == nil {
			t.Fatal("losing the target opened a door")
		}
	}
	w.killNPC(boss)
	w.stepBuggupLocked(in, r.now)
	for _, id := range seals {
		if w.NPCs[id] != nil {
			t.Fatal("encounter left a door closed")
		}
	}
}

// A party that spreads out or dodges into the pool still needs to see the
// whole lane. A client can only play the impact on actors it received.
func TestBuggupPartySeesWholeLaneInCrowd(t *testing.T) {
	r := gukWardRigWithPlayers(t, "heirloom", 5)
	r.group(r.ps[:4]...)
	in := enterGukWard(t, r, 0)
	for i := 1; i < 4; i++ {
		if enterGukWard(t, r, i) != in {
			t.Fatal("party split between instances")
		}
	}
	b := engageBuggupTest(t, r, in)
	w, f := r.w, in.buggup
	other := enterGukWard(t, r, 4)
	for i, pos := range []PathPoint{buggupFront, {X: 24802, Y: 4, Z: 29018}, {X: 24783, Y: -2, Z: 28993}, {X: 24790, Y: -.4, Z: 29006}, buggupFront} {
		p := r.ps[i]
		w.putAtLocked(p, 14, pos.X, pos.Y, pos.Z)
		for range 24 {
			n := &NPC{ServerID: w.allocFreeIDLocked(), Instance: p.Instance, World: 14, X: p.X, Y: p.Y, Z: p.Z, HP: 1, MaxHP: 1}
			w.putNPCLocked(n)
			w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
		}
	}
	if other.id == in.id {
		t.Fatal("missing control instance")
	}
	for i, e := range buggupElements {
		r.ps[0].HP = r.ps[0].MaxHPNow()
		w.clearBuggupMarksLocked(f)
		f.order[f.waves-1] = i
		w.buggupAimLocked(f, b, r.ps[0], r.now)
		w.visibilitySystem()
		for _, s := range r.ss {
			drain(s)
		}
		w.stepBuggupLocked(in, f.impact)
		for j, s := range r.ss {
			casts := castsIn(drain(s))
			for _, id := range f.marks {
				obj := w.objectIDSeenByLocked(s, id)
				if j == 4 {
					if obj != 0 || slices.ContainsFunc(casts, func(c b1) bool { return c.fx == e.art.Effect }) {
						t.Fatal("lane crossed instances")
					}
					continue
				}
				if obj == 0 || !slices.ContainsFunc(casts, func(c b1) bool { return c.caster == obj && c.target == obj && c.fx == e.art.Effect }) {
					t.Fatalf("%s: party member %d missing lane actor %d or its impact (object %d)", e.name, j, id, obj)
				}
			}
		}
	}
}

func TestBuggupDirectAreaAttacks(t *testing.T) {
	r := gukWardRigWithPlayers(t, "heirloom", 5)
	w := r.w
	r.group(r.ps[:4]...)
	in := enterGukWard(t, r, 0)
	for i := 1; i < 5; i++ {
		enterGukWard(t, r, i)
	}
	b := engageBuggupTest(t, r, in)
	if w.buggupFightingLocked(b) {
		t.Fatal("summon phase gained area melee")
	}
	f := in.buggup
	f.waves = len(f.order)
	w.killNPC(w.NPCs[f.pet])
	w.stepBuggupLocked(in, r.now)
	if !w.buggupFightingLocked(b) {
		t.Fatal("missing direct combat phase")
	}
	for i, offset := range []float32{1, -3, 11, 2, 1} {
		p := r.ps[i]
		p.HP, p.MaxHP = 5000, 5000
		w.putAtLocked(p, 14, b.X+offset, b.Y, b.Z)
	}
	r.ps[3].raidVisit = in.id
	target := r.ps[0].ServerID
	pet := &NPC{ServerID: w.allocFreeIDLocked(), Owner: target, World: b.World, Instance: in.id, X: b.X + 2, Y: b.Y, Z: b.Z, HP: 5000, MaxHP: 5000}
	w.putNPCLocked(pet)
	w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	b.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleeFixed: 100, MeleePct: 100, TakenPct: 100}}
	check := func(want int) {
		t.Helper()
		for i, p := range r.ps {
			hp := 5000
			if i < 2 {
				hp = want
			}
			if p.HP != hp {
				t.Errorf("player %d HP %d, want %d", i, p.HP, hp)
			}
		}
		if pet.HP != want {
			t.Errorf("pet HP %d, want %d", pet.HP, want)
		}
	}
	swing := func(id EntityID) {
		b.CurrentEnemy = id
		b.endRound()
		w.npcRoundAtLocked(b, id, r.now, func() bool { t.Fatal("also landed single-target hit"); return true })
	}
	swing(target)
	check(4700)
	r.now = r.now.Add(7 * time.Second)
	swing(pet.ServerID)
	check(4400)
	b.tmpl.Special = "Critical Hit"
	b.tmpl.SpecialFixed = 200
	lands, ok := w.templateSpecialHitLocked(b, target, r.now)
	if !ok || lands.IsZero() {
		t.Fatal("missing Pactbreaker's Fist windup")
	}
	check(4400)
	w.critLandSystem(lands)
	check(3800)
	w.resetBuggupLocked(f, b)
	if w.buggupFightingLocked(b) {
		t.Fatal("area melee survived reset")
	}
}
