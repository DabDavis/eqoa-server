package entity

import (
	"encoding/binary"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// line is p's effect spellID, nil when it has none.
func skyTwinsLine(p *Player, spellID int) *ActiveEffect {
	for _, e := range p.Effects {
		if e.SpellID == spellID {
			return e
		}
	}
	return nil
}

// From the split each raider's effects name its own colour; from the twins'
// return each twin's colour and stacks, a count on the line too; the lines move
// with their bearers and the checks, keep their slots, and go at a reset.
func TestSkyTwinsShowSidesAndStacks(t *testing.T) {
	h := newSkyTwinsHalves(t)
	w, p, talon, bulwark := h.w, h.ps[0], h.tw[0], h.tw[1]
	ph := &h.f.phase
	h.home(0)
	if skyTwinsLine(p, skyTwinsShowSideID) != nil {
		t.Fatal("a line before the split")
	}
	h.home(1)
	h.run(100 * time.Millisecond)
	own := skyTwinsLine(p, skyTwinsShowSideID)
	side := ph.sideOf(p.X, p.Z)
	if own == nil || own.Name != "You stand on "+skyTwinsShowColour[side] || own.Icon != skyTwinsSideIcon[side] || !own.Rules.Harm || !own.Rules.NoCure {
		t.Fatalf("the raider's own line at the split: %+v", own)
	}
	if !own.Until.Equal(ph.wake.Add(skyTwinsShowOver)) {
		t.Errorf("its line runs out at %v, want the twins' return", own.Until.Sub(h.now))
	}
	if skyTwinsLine(p, skyTwinsShowTalonID) != nil {
		t.Error("a twin's line before the twins are back")
	}
	if !h.told("RED is Talon's half, the landing's side", "BLUE is Bulwark's half") {
		t.Error("the split did not say where red and blue are")
	}

	h.run(skyTwinsWake + 100*time.Millisecond)
	for i, want := range []string{"Talon on RED: 0 stacks", "Bulwark on BLUE: 0 stacks"} {
		l := skyTwinsLine(p, skyTwinsShowTalonID-i)
		if l == nil || l.Name != want || l.Icon != skyTwinsSideIcon[i] || l.Stacks != 0 || l.Caster != h.f.bosses[i] {
			t.Fatalf("twin %d's line: %+v, want %q", i, l, want)
		}
		if !l.Until.Equal(ph.nextStack.Add(skyTwinsShowOver)) {
			t.Errorf("twin %d's line runs out %v before the next check", i, ph.nextStack.Sub(l.Until))
		}
	}
	slot := len(p.Buffs)

	// a check: one stack each, the lines in their places
	for i := range 2 {
		h.tw[i].CurrentEnemy = p.ServerID
	}
	h.now = ph.nextStack
	w.skyTwinsStackTickLocked(h.in, h.f, h.now)
	w.skyTwinsShowLocked(h.in, h.f, h.now)
	l := skyTwinsLine(p, skyTwinsShowTalonID)
	if l.Name != "Talon on RED: 1 stack" || l.Stacks != 1 || len(p.Buffs) != slot {
		t.Fatalf("after a check: %q, %d stacks, %d slots (was %d)", l.Name, l.Stacks, len(p.Buffs), slot)
	}
	if !containsBuff(p.Buffs, BuffSlot{Icon: skyTwinsSideIcon[0], Name: "Talon on RED: 1 stack"}) {
		t.Errorf("the effects channel's slots: %+v", p.Buffs)
	}

	// Talon dragged onto blue: its colour at once, its stacks clearing
	h.move(0, bulwark.SpawnX, bulwark.SpawnZ)
	w.skyTwinsShowLocked(h.in, h.f, h.now)
	if l := skyTwinsLine(p, skyTwinsShowTalonID); l.Name != "Talon on BLUE: 1, clearing" || l.Icon != skyTwinsSideIcon[sideBlue] {
		t.Errorf("Talon moved to blue: %q", l.Name)
	}
	h.move(0, talon.SpawnX, talon.SpawnZ)

	// the raider on the line: its colour changes once it is past the slack
	along := func(d float32) {
		w.putAtLocked(p, p.World, ph.midX+ph.dirX*d, p.Y, ph.midZ+ph.dirZ*d)
		w.skyTwinsShowLocked(h.in, h.f, h.now)
	}
	along(-3)
	along(skyTwinsShowSlack / 2)
	if l := skyTwinsLine(p, skyTwinsShowSideID); l.Name != "You stand on RED" {
		t.Errorf("half the slack over the line: %q", l.Name)
	}
	along(skyTwinsShowSlack + 0.1)
	if l := skyTwinsLine(p, skyTwinsShowSideID); l.Name != "You stand on BLUE" || l.Icon != skyTwinsSideIcon[sideBlue] {
		t.Errorf("past the slack: %q", l.Name)
	}

	// the first death takes that twin's line
	talon.Dead, h.f.defeated[0] = true, true
	w.skyTwinsShowLocked(h.in, h.f, h.now)
	if skyTwinsLine(p, skyTwinsShowTalonID) != nil || skyTwinsLine(p, skyTwinsShowTalonID-1) == nil {
		t.Error("the dead twin's line stays, or the living one's went")
	}
	talon.Dead, h.f.defeated[0] = false, false

	// a reset takes them all
	p.HP = 0
	h.run(100 * time.Millisecond)
	p.HP = p.MaxHP
	for id := skyTwinsShowSideID; id >= skyTwinsShowHealthID; id-- {
		if skyTwinsLine(p, id) != nil {
			t.Errorf("line %d left after the reset", id)
		}
	}
}

func containsBuff(slots []BuffSlot, b BuffSlot) bool {
	for _, s := range slots {
		if s == b {
			return true
		}
	}
	return false
}

// A raider who leaves the instance loses the lines; one of another instance's
// keeps its own; none is kept over a logout.
func TestSkyTwinsShowLeavesWithTheRaider(t *testing.T) {
	h := newSkyTwinsHalves(t)
	w, p := h.w, h.ps[0]
	h.home(0)
	h.home(1)
	h.run(skyTwinsWake + 100*time.Millisecond)
	if len(effectRows(p.Effects, h.now, nil)) != 0 {
		t.Error("a line would be kept over a logout")
	}
	other := &ActiveEffect{SpellID: skyTwinsShowSideID, Name: "You stand on RED", Icon: skyTwinsSideIcon[0], Caster: 777777, Until: h.now.Add(time.Minute)}
	p.Instance++ // gone from this instance
	w.skyTwinsShowLocked(h.in, h.f, h.now)
	for id := skyTwinsShowSideID; id >= skyTwinsShowHealthID; id-- {
		if skyTwinsLine(p, id) != nil {
			t.Errorf("line %d left on a raider gone", id)
		}
	}
	w.addEffectLocked(p, other, h.now)
	w.skyTwinsShowLocked(h.in, h.f, h.now)
	if skyTwinsLine(p, skyTwinsShowSideID) != other {
		t.Error("another fight's line was taken off")
	}
}

// The window carries a line's stacks in its flags' bits 1-7, bit 0 still
// removable; a client of before reads bit 0 alone. The effects channel keeps
// the raid's lines in sight with every slot full.
func TestSkyTwinsShowStacksOnTheWire(t *testing.T) {
	body := EncodeBuffWindow([]BuffWindowLine{
		{Whose: BuffOnPlayer, ID: 0xFFFFFC08, Icon: skyTwinsSideIcon[0], LeftMS: 12_000, Name: "Talon on RED: 3 stacks", Stacks: 3},
		{Whose: BuffOnPlayer, Removable: true, ID: 9304, Icon: 7, LeftMS: 1, Name: "Dark Ward"},
	})
	if body[0] != 2 || body[2] != 3<<1 {
		t.Fatalf("the first line's flags %08b, want %08b", body[2], 3<<1)
	}
	next := 2 + 1 + 12 + 1 + len("Talon on RED: 3 stacks")
	if body[next+1] != 1 {
		t.Errorf("the second line's flags %08b, want removable alone", body[next+1])
	}
	if got := EncodeBuffWindow([]BuffWindowLine{{Stacks: 200}})[2]; got != BuffWindowStacksMost<<1 {
		t.Errorf("200 stacks sent as %d", got>>1)
	}

	p := &Player{}
	for i := range MaxEffects {
		p.Buffs = append(p.Buffs, BuffSlot{Icon: uint32(i + 1), Name: "Buff"})
	}
	for _, id := range []int{skyTwinsShowSideID, skyTwinsShowTalonID} {
		p.Effects = append(p.Effects, &ActiveEffect{SpellID: id, Name: "line", Icon: uint32(-id)})
	}
	buf := SerializeBuffUpdate(p)
	if n := binary.LittleEndian.Uint32(buf); n != MaxEffects {
		t.Fatalf("%d records", n)
	}
	for k, want := range []uint32{1015, 1016} {
		r := buf[4+(MaxEffects-2+k)*EffectRecordSize:]
		if got := binary.LittleEndian.Uint32(r); got != want {
			t.Errorf("slot %d holds icon %d, want the raid's %d", MaxEffects-2+k, got, want)
		}
	}
}

// A tank pulling a twin out to the isle's far rim keeps the fight (the owner,
// 2026-12-06: "reset too quickly when pulling them apart"); the leash of 55 it
// had did not.
func TestSkyTwinsLeashHoldsTheWholeIsle(t *testing.T) {
	for _, leash := range []float32{skyTwinsLeash, 55} {
		for tank := range 2 {
			was := skyTwinsLeashNow
			skyTwinsLeashNow = leash
			r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
			r.pull()
			twin := r.twin(tank)
			// the rim farthest from its perch, 3 inside it
			dx, dz := float64(isleX-twin.SpawnX), float64(isleZ-twin.SpawnZ)
			l := math.Hypot(dx, dz)
			x := isleX + float32(dx/l)*(isleR-3)
			z := isleZ + float32(dz/l)*(isleR-3)
			r.stand(tank, x, z)
			r.stand(1-tank, twin.SpawnX, twin.SpawnZ)
			r.run(20*time.Second, nil)
			held := r.f.active && !r.f.evaded && distXZ(twin.X, twin.Z, x, z) <= npcReach(twin)+1
			if want := leash == skyTwinsLeash; held != want {
				t.Errorf("leash %.0f, %s's tank %.1f from its perch: the fight held %v, want %v (it is %.1f from its tank)",
					leash, twin.Name, distXZ(x, z, twin.SpawnX, twin.SpawnZ), held, want, distXZ(twin.X, twin.Z, x, z))
			}
			skyTwinsLeashNow = was
		}
	}
}

// The leash is the real isle's width and a little more: nowhere on its top is
// past it from either perch, and it is not far over the isle's widest.
func TestSkyTwinsLeashIsTheIsle(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names the baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil || !g.Knows(19) {
		t.Skipf("no baked world 19: %v", err)
	}
	defer g.Close()
	_, room := readSkyTwinsRoom(t)
	perches := [][3]float32{room.Layout["talon"], room.Layout["bulwark"]}
	// the isle's top: its floor stepped to from Talon's perch, a unit at a time,
	// no more than 2.5 up or down a step, down to the ramp's neck
	type cell struct{ x, z int }
	start := cell{int(perches[0][0]), int(perches[0][2])}
	height := map[cell]float32{start: perches[0][1]}
	queue := []cell{start}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		for _, d := range []cell{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			n := cell{c.x + d.x, c.z + d.z}
			if _, seen := height[n]; seen || n.z < 5668 {
				continue
			}
			if y, ok := g.Support(19, float32(n.x), height[c]+2.5, float32(n.z), 0, 5); ok {
				height[n] = y
				queue = append(queue, n)
			}
		}
	}
	if len(height) < 10000 {
		t.Fatalf("the isle's top is %d square units: not the isle", len(height))
	}
	var widest, farthest float32
	cells := make([]cell, 0, len(height))
	for c := range height {
		cells = append(cells, c)
		for _, p := range perches {
			farthest = max(farthest, distXZ(float32(c.x), float32(c.z), p[0], p[2]))
		}
	}
	for i, a := range cells {
		if i%37 != 0 { // a sample is enough for the widest
			continue
		}
		for _, b := range cells {
			widest = max(widest, distXZ(float32(a.x), float32(a.z), float32(b.x), float32(b.z)))
		}
	}
	t.Logf("isle top %d square units, %.1f at its widest, %.1f from a perch at the most", len(height), widest, farthest)
	if farthest >= skyTwinsLeash || skyTwinsLeash < widest || skyTwinsLeash > widest+20 {
		t.Errorf("leash %.0f: the isle is %.1f at its widest and %.1f from a perch at the most", skyTwinsLeash, widest, farthest)
	}
}

// A raid line that already has a slot in the effects channel keeps it when
// another comes with the channel full: the room is made from ordinary slots
// (six buffs, the raider's own colour and Talon's in slots, Bulwark's none).
func TestSkyTwinsShowKeepsLinesWithSlots(t *testing.T) {
	p := &Player{}
	for i := range 6 {
		p.Buffs = append(p.Buffs, BuffSlot{Icon: uint32(i + 1), Name: "Buff"})
	}
	side := BuffSlot{Icon: 1015, Name: "You stand on RED"}
	talon := BuffSlot{Icon: 1016, Name: "Talon on RED: 1 stack"}
	p.Buffs = append(p.Buffs, side, talon)
	for _, e := range []struct {
		id int
		b  BuffSlot
	}{{skyTwinsShowSideID, side}, {skyTwinsShowTalonID, talon}, {skyTwinsShowTalonID - 1, BuffSlot{Icon: 1017, Name: "Bulwark on BLUE: 1 stack"}}} {
		p.Effects = append(p.Effects, &ActiveEffect{SpellID: e.id, Name: e.b.Name, Icon: e.b.Icon})
	}
	buf := SerializeBuffUpdate(p)
	var icons []uint32
	for k := range binary.LittleEndian.Uint32(buf) {
		icons = append(icons, binary.LittleEndian.Uint32(buf[4+int(k)*EffectRecordSize:]))
	}
	if want := []uint32{1, 2, 3, 4, 5, 1015, 1016, 1017}; !slices.Equal(icons, want) {
		t.Errorf("the channel's icons %v, want %v", icons, want)
	}
}

// The sides' marks stand at the perches' height where the ground has no files
// for the raid's world, and only on the isle where it has.
func TestSkyTwinsSideMarksWithoutTheWorldsGround(t *testing.T) {
	for _, c := range []struct {
		name string
		g    Ground
		want int
	}{{"a ground without world 19", skyTwinsNoWorld{}, skyTwinsSideMarks}, {"a small isle", skyTwinsSmallIsle{}, 2}} {
		h := newSkyTwinsHalves(t)
		h.w.SetGround(c.g)
		h.home(0)
		h.home(1)
		if red, blue := h.sideMarks(); red != c.want || blue != c.want {
			t.Errorf("%s: %d red and %d blue marks, want %d each", c.name, red, blue, c.want)
		}
	}
}

// skyTwinsNoWorld is a ground with no files for any world.
type skyTwinsNoWorld struct{ skyTwinsIsle }

func (skyTwinsNoWorld) Floor(uint8, float32, float32, float32) (float32, bool) { return 0, false }
func (skyTwinsNoWorld) Support(uint8, float32, float32, float32, float32, float32) (float32, bool) {
	return 0, false
}
func (skyTwinsNoWorld) Knows(uint8) bool { return false }

// skyTwinsSmallIsle is world 19 flat at the perches' height within 16 of the
// line's middle: the two innermost marks a side alone stand on it.
type skyTwinsSmallIsle struct{ skyTwinsIsle }

func (skyTwinsSmallIsle) Floor(world uint8, x, y, z float32) (float32, bool) {
	if world != 19 || distXZ(x, z, 5105, 5758) > 16 {
		return 0, false
	}
	return 236.3, true
}

// From the pull every raider's effects name the distance bonus and the health
// lead as they are, made again every skyTwinsShowBonusEvery, each locked at the
// first death as the survivor keeps it.
func TestSkyTwinsShowBonuses(t *testing.T) {
	r := newSkyTwins(t, 1)
	in := enterSkyTwins(t, r, 0)
	w, f, p := r.w, in.skyTwins, r.ps[0]
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	name := func(id int) string {
		if e := skyTwinsLine(p, id); e != nil {
			return e.Name
		}
		return ""
	}
	w.encounterSystem(r.now)
	if name(skyTwinsShowDistanceID) != "" {
		t.Fatal("a bonus line before the pull")
	}
	w.updateAggro(talon, p.ServerID, 50)
	w.SpatialIndex.Update(bulwark.ServerID, bulwark.X, bulwark.Z, talon.X+1, talon.Z)
	bulwark.X, bulwark.Z = talon.X+1, talon.Z
	talon.HP, bulwark.HP, bulwark.MaxHP = 8000, 12000, 20000 // 80% and 60%
	w.encounterSystem(r.now)
	if got := name(skyTwinsShowDistanceID); got != "Twins 1 apart: +30% dmg" {
		t.Errorf("close together: %q", got)
	}
	if got := name(skyTwinsShowHealthID); got != "Talon health lead: +20%" {
		t.Errorf("Talon 20 points ahead: %q", got)
	}
	d := skyTwinsLine(p, skyTwinsShowDistanceID)
	if !d.Rules.Harm || !d.Rules.NoCure || d.Until.Sub(r.now) <= noEndShown {
		t.Errorf("the distance line is %+v, its end %v away", d.Rules, d.Until.Sub(r.now))
	}

	// apart and the lead switched: the next line says so, not the tick before it
	skyTwinsApart(talon, bulwark, 50)
	talon.HP = 5000
	w.encounterSystem(r.now.Add(skyTwinsShowBonusEvery - time.Millisecond))
	if got := name(skyTwinsShowDistanceID); got != "Twins 1 apart: +30% dmg" {
		t.Errorf("before the next line: %q", got)
	}
	w.encounterSystem(r.now.Add(skyTwinsShowBonusEvery))
	if got, lead := name(skyTwinsShowDistanceID), name(skyTwinsShowHealthID); got != "Twins 50 apart: -30% dmg" || lead != "Bulwark health lead: +10%" {
		t.Errorf("apart, Bulwark ahead: %q, %q", got, lead)
	}

	// even: no health line
	talon.HP = 6000
	w.encounterSystem(r.now.Add(2 * skyTwinsShowBonusEvery))
	if got := name(skyTwinsShowHealthID); got != "" {
		t.Errorf("even health: %q", got)
	}

	// the first death locks both
	talon.HP = 0
	w.killNPC(talon)
	w.encounterSystem(r.now.Add(3 * skyTwinsShowBonusEvery))
	if got, lead := name(skyTwinsShowDistanceID), name(skyTwinsShowHealthID); got != "Distance locked: -30% dmg" || lead != "Bulwark lead locked: +60%" {
		t.Errorf("after Talon's death: %q, %q", got, lead)
	}
}
