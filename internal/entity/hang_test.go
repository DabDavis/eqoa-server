package entity

import (
	"math"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// standsAt puts a living character of a size in the made world.
func (r *mcRig) standsAt(id EntityID, x, y, z, size float32) *NPC {
	n := &NPC{ServerID: id, Name: "Spiritmaster", Level: 60, HP: 100, MaxHP: 100, X: x, Y: y, Z: z, Size: size}
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.putNPCLocked(n)
	r.w.SpatialIndex.Insert(id, x, z)
	return n
}

// hangs reports the player at (x, y, z) every 100 ms for ms milliseconds, its walker's flags flags, bouncing up a
// little as a body on a head does; whether the server set it down in that time.
func (r *mcRig) hangs(x, y, z float32, flags uint32, ms int) bool {
	for t, i := 0, 0; t < ms; t, i = t+100, i+1 {
		up := float32(0)
		if i%3 == 1 {
			up = 0.4
		}
		r.now = r.now.Add(100 * time.Millisecond)
		r.w.ApplyClientUpdate(r.p.ServerID, ClientUpdate{X: x, Y: y + up, Z: z, World: r.p.World, HasWorld: true,
			WalkFlags: flags, HasWalkFlags: true, At: r.now})
		if r.p.mv.pending {
			return true
		}
	}
	return false
}

// shutsAt is an invisible box, blockerHalf to each side of (x, y, z).
func (r *mcRig) shutsAt(id EntityID, x, y, z float32) {
	r.t.Helper()
	n := r.standsAt(id, x, y, z, 1)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	n.ModelID = int64(BlockerBody)
	r.w.npcChangedLocked(n)
}

// onHead puts the player on the head of the character standing at (50, 0, 50), as a landing there does.
func onHead(t *testing.T) *mcRig {
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.standsAt(900001, 50, 0, 50, 1)
	r.w.UpdatePosition(r.p.ServerID, 50, 1.9, 50, 0)
	return r
}

// A player on another's head is set down beside it after two seconds, clear of it and on the floor.
func TestAPlayerOnAHeadIsSetDown(t *testing.T) {
	r := onHead(t)
	if r.hangs(50, 1.9, 50, 0x102, 1900) {
		t.Fatal("set down before two seconds were up")
	}
	if !r.hangs(50, 1.9, 50, 0x102, 500) {
		t.Fatal("never set down")
	}
	d := distXZ(r.p.X, r.p.Z, 50, 50)
	if d < 1.2 || d > 1.4 || r.p.Y != tripLandLift {
		t.Errorf("set down at (%.2f, %.2f, %.2f), %.2f off the body, want beside it on the floor", r.p.X, r.p.Y, r.p.Z, d)
	}
	if r.p.mv.pendX != r.p.X || r.p.mv.pendZ != r.p.Z || r.p.mv.why != "hung in the air" {
		t.Errorf("its client was sent to (%.2f, %.2f), why %q", r.p.mv.pendX, r.p.mv.pendZ, r.p.mv.why)
	}
}

// What is no hang is left alone: a body with a floor, one swimming, one that slides down what it touches, one in
// the air that touches nothing, and a few reports over a long time.
func TestWhatIsNoHangIsLeftAlone(t *testing.T) {
	for _, c := range []struct {
		name  string
		flags uint32
	}{{"a floor and a wall", 0x103}, {"a floor", 0x101}, {"in the water", 0x116}, {"in the air", 0x100}} {
		if r := onHead(t); r.hangs(50, 1.9, 50, c.flags, 4000) {
			t.Errorf("%s (flags %#x): set down", c.name, c.flags)
		}
	}
	r := onHead(t)
	r.w.UpdatePosition(r.p.ServerID, 50, 30, 50, 0)
	for i := 0; i < 40; i++ {
		if r.hangs(50, 30-float32(i)*0.7, 50, 0x102, 100) {
			t.Fatal("a slide down a wall was taken for a hang")
		}
	}
	r = onHead(t)
	for i := 0; i < 4; i++ {
		r.now = r.now.Add(time.Second)
		if r.hangs(50, 1.9, 50, 0x102, 100) {
			t.Fatal("four reports in four seconds were taken for a hang")
		}
	}
	r = onHead(t)
	r.p.HP = 0
	if r.hangs(50, 1.9, 50, 0x102, 4000) {
		t.Error("a dead body was set down")
	}
	r = onHead(t)
	r.p.Flying = true
	if r.hangs(50, 1.9, 50, 0x102, 4000) {
		t.Error("a GM in the air was set down")
	}
	r = onHead(t)
	r.w.tours.decks = map[EntityID]database.NPCWalkOn{900001: {Radius: 3, Height: 2}}
	if r.hangs(50, 1.9, 50, 0x102, 4000) {
		t.Error("one on a deck that is walked on was set down")
	}
	SetMoveCheck(MoveCheckOff)
	if r = onHead(t); r.p.mv.init {
		SetMoveCheck(MoveCheckOff)
		if r.hangs(50, 1.9, 50, 0x102, 4000) {
			t.Error("set down with the move check off")
		}
	}
}

// One set down is not set down again before its client has heard of it.
func TestAHungPlayerIsSetDownOnce(t *testing.T) {
	r := onHead(t)
	r.p.StoodX, r.p.StoodY, r.p.StoodZ, r.p.StoodWorld, r.p.HasStood = 20, 0, 20, 0, true
	r.p.mv.hang.tries, r.p.mv.hang.triedAt = 2, r.now
	if !r.hangs(50, 1.9, 50, 0x102, 2500) {
		t.Fatal("never set down")
	}
	for i := 0; i < 40; i++ {
		r.hangs(50, 1.9, 50, 0x102, 100) // still from the head
	}
	if h := r.p.mv.hang; h.tries != 3 || !h.toldAt.IsZero() {
		t.Errorf("set down %d times, told of /stuck at %v; want nothing more until it reports from there", h.tries, h.toldAt)
	}
}

// One wedged against something placed is put clear of it; one hung beside it, not in it, only off what it hangs on.
func TestAWedgedPlayerIsPutClear(t *testing.T) {
	r := newRockRig(t, MoveCheckSpeed, 290, 0, 3)
	r.w.UpdatePosition(r.p.ServerID, 299.4, 1.5, 3, 0)
	if !r.hangs(299.4, 1.5, 3, 0x2, 2500) {
		t.Fatal("never set down")
	}
	if r.p.X != 299 || r.p.Y != tripLandLift || r.p.Z != 3 {
		t.Errorf("put at (%.2f, %.2f, %.2f), want clear of the rock at (299, %.2f, 3)", r.p.X, r.p.Y, r.p.Z, tripLandLift)
	}
	r = newRockRig(t, MoveCheckSpeed, 280, 0, 3)
	r.standsAt(900001, 290, 0, 3, 1)
	r.w.UpdatePosition(r.p.ServerID, 290, 1.9, 3, 0)
	if !r.hangs(290, 1.9, 3, 0x102, 2500) || distXZ(r.p.X, r.p.Z, 290, 3) > openFirst+0.01 {
		t.Errorf("on a head ten from the rock: put at (%.2f, %.2f, %.2f), want beside the head", r.p.X, r.p.Y, r.p.Z)
	}
	// the clear place in a box that shuts a way: not into it
	r = newRockRig(t, MoveCheckSpeed, 290, 0, 3)
	r.shutsAt(900001, 299.3-blockerHalf, 0, 3)
	r.w.UpdatePosition(r.p.ServerID, 299.4, 1.5, 3, 0)
	if r.hangs(299.4, 1.5, 3, 0x2, 2500) && r.p.X == 299 && r.p.Z == 3 {
		t.Error("wedged beside a box that shuts a way: put into the box")
	}
	// the clear place taken: not onto who stands there
	r = newRockRig(t, MoveCheckSpeed, 290, 0, 3)
	r.standsAt(900001, 299, 0, 3, 1)
	r.w.UpdatePosition(r.p.ServerID, 299.4, 1.5, 3, 0)
	if !r.hangs(299.4, 1.5, 3, 0x2, 2500) || distXZ(r.p.X, r.p.Z, 299, 3) < 1 {
		t.Errorf("wedged with someone on the clear place: put at (%.2f, %.2f, %.2f), want beside them", r.p.X, r.p.Y, r.p.Z)
	}
}

// One that hangs on is set down further out, then where it last stood, then told of /stuck; a hang after it has
// been well for a while starts again from the first.
func TestAHangThatGoesOn(t *testing.T) {
	r := onHead(t)
	var at [4][3]float32
	for i := range at {
		r.p.StoodX, r.p.StoodY, r.p.StoodZ, r.p.StoodWorld, r.p.HasStood = 20, 0, 20, 0, true
		if set := r.hangs(50, 1.9, 50, 0x102, 2500); set != (i < 3) {
			t.Fatalf("go %d: set down %v", i+1, set)
		}
		at[i] = [3]float32{r.p.X, r.p.Y, r.p.Z}
		r.p.mv.pending = false
		r.w.UpdatePosition(r.p.ServerID, 50, 1.9, 50, 0)
	}
	first, second := distXZ(at[0][0], at[0][2], 50, 50), distXZ(at[1][0], at[1][2], 50, 50)
	if second < first+1 {
		t.Errorf("the second time %.2f off the body, the first %.2f: want further out", second, first)
	}
	if at[2] != [3]float32{20, tripLandLift, 20} {
		t.Errorf("the third time at %v, want where it last stood (20, 20)", at[2])
	}
	told := r.p.mv.hang.toldAt
	if told.IsZero() {
		t.Error("the fourth time it was not told of /stuck")
	}
	if r.hangs(50, 1.9, 50, 0x102, 5000); r.p.mv.hang.toldAt != told {
		t.Error("told of /stuck again within a minute")
	}
	r.now = r.now.Add(hangAgain + time.Second)
	if !r.hangs(50, 1.9, 50, 0x102, 2500) || math.Abs(float64(distXZ(r.p.X, r.p.Z, 50, 50)-first)) > 0.01 {
		t.Errorf("a new hang later: at (%.2f, %.2f), want beside the body again", r.p.X, r.p.Z)
	}
}

// Where it last stood is no way out when that was in another world, or is taken.
func TestWhereItStoodMustBeFree(t *testing.T) {
	for _, c := range []struct {
		name  string
		world uint8
		taken bool
	}{{"in another world", 1, false}, {"taken", 0, true}} {
		r := onHead(t)
		r.p.StoodX, r.p.StoodY, r.p.StoodZ, r.p.StoodWorld, r.p.HasStood = 20, 0, 20, c.world, true
		if c.taken {
			r.standsAt(900002, 20, 0, 20, 1)
		}
		r.p.mv.hang.tries, r.p.mv.hang.triedAt = 2, r.now
		if r.hangs(50, 1.9, 50, 0x102, 2500) {
			t.Errorf("%s: put at (%.2f, %.2f, %.2f)", c.name, r.p.X, r.p.Y, r.p.Z)
		}
	}
}

// A hung player's place is not where it stood: a logout goes back to its last floor.
func TestAHungPlaceIsNotWhereItStood(t *testing.T) {
	r := newMCRig(t, MoveCheckSpeed, 20, 0, 20)
	r.w.ApplyClientUpdate(r.p.ServerID, ClientUpdate{X: 20, Y: 0, Z: 20, World: 0, HasWorld: true, WalkFlags: 0x101, HasWalkFlags: true, At: r.now})
	r.hangs(20.2, 1.9, 20, 0x102, 500)
	if x, y, z, back := r.p.SavePlace(); !back || x != 20 || y != 0 || z != 20 {
		t.Errorf("saved at (%.1f, %.1f, %.1f), back %v; want the floor it stood on", x, y, z, back)
	}
	// pressed against a wall with a floor under it, it stands
	r.w.ApplyClientUpdate(r.p.ServerID, ClientUpdate{X: 21, Y: 0, Z: 20, World: 0, HasWorld: true, WalkFlags: 0x103, HasWalkFlags: true, At: r.now.Add(200 * time.Millisecond)})
	if x, _, _, back := r.p.SavePlace(); back || x != 21 {
		t.Errorf("against a wall: saved at x %.1f, back %v", x, back)
	}
}

// A landing is moved only when someone solid stands on it.
func TestALandingNobodyStandsOnIsKept(t *testing.T) {
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	kept := func(what string, x, y, z float32) {
		t.Helper()
		if gx, gy, gz := r.w.OpenLanding(r.p.ServerID, 0, x, y, z); gx != x || gy != y || gz != z {
			t.Errorf("%s: moved to (%.2f, %.2f, %.2f)", what, gx, gy, gz)
		}
	}
	kept("an empty place", 50, 0.25, 50)
	r.standsAt(900001, 50, 0, 53, 1)
	kept("the master three away", 50, 0, 50)
	r.standsAt(900002, 60, 0, 60, 1).Dead = true
	kept("a body", 60, 0, 60)
	hidden := r.standsAt(900003, 70, 0, 70, 1)
	hidden.SpawnOnly = true
	kept("one kept out of the world", 70, 0, 70)
	r.standsAt(900004, 205, 0, 5, 1)
	kept("one on the floor below", 205, 10, 5)
	r.standsAt(900005, 90, 0, 90, 1).World = 1
	kept("one of another world", 90, 0, 90)
	for i, c := range []struct {
		what string
		set  func(*Player)
	}{
		{"a player of another world", func(o *Player) { o.World = 1 }},
		{"a dead player", func(o *Player) { o.HP = 0 }},
		{"a GM nobody sees", func(o *Player) { o.GMVanished = true }},
	} {
		x := float32(20 * (i + 1))
		o := r.w.CreatePlayer(nil, &database.CharacterRecord{ServerID: uint32(200 + i), CharName: "Stander", Level: 10, X: x, Z: 40})
		r.w.UpdatePosition(o.ServerID, x, 0, 40, 0)
		if gx, _, _ := r.w.OpenLanding(r.p.ServerID, 0, x, 0, 40); gx == x {
			if _, _, gz := r.w.OpenLanding(r.p.ServerID, 0, x, 0, 40); gz == 40 {
				t.Errorf("%s, before: on the player", c.what)
			}
		}
		c.set(o)
		kept(c.what, x, 0, 40)
	}
	r.w.UpdatePosition(r.p.ServerID, 30, 0, 30, 0)
	kept("itself", 30, 0, 30)
	r.standsAt(900006, 50, -20, 600, 1)
	kept("in the sea", 50, -20, 600)
}

// Many who land on one place, one after another, all stand on a floor, none on another.
func TestACrowdLandsSideBySide(t *testing.T) {
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.standsAt(900001, 205, 10, 5, 1) // on the platform's middle, ten over the ground
	var at [][3]float32
	for i := 0; i < 11; i++ {
		p := r.w.CreatePlayer(nil, &database.CharacterRecord{ServerID: uint32(100 + i), CharName: "Lander", Level: 10, X: 5, Z: 5})
		x, y, z := r.w.OpenLanding(p.ServerID, 0, 205, 10, 5)
		r.w.UpdatePosition(p.ServerID, x, y, z, 0)
		if y != 10+tripLandLift || x < 200 || x > 210 || z < 0 || z > 10 {
			t.Errorf("lander %d at (%.2f, %.2f, %.2f), off the platform", i, x, y, z)
		}
		for j, o := range at {
			if d := distXZ(x, z, o[0], o[2]); d < openBody+openBall-0.001 {
				t.Errorf("lander %d is %.2f from lander %d", i, d, j)
			}
		}
		at = append(at, [3]float32{x, y, z})
	}
}

// The place beside is this side of an invisible box that shuts a way, clear of what is placed, and as far off a big
// body as it is big.
func TestThePlaceBesideIsOneToWalkTo(t *testing.T) {
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.standsAt(900001, 50, 0, 50, 1)
	r.shutsAt(900002, 50+blockerHalf+0.4, 0, 50)
	r.standsAt(900003, 50-1.3, 0, 50, 1)
	x, _, z := r.w.OpenLanding(r.p.ServerID, 0, 50, 0, 50)
	if x > 50.4 {
		t.Errorf("set down at (%.2f, %.2f), in or past the box from x 50.4", x, z)
	}
	r.standsAt(900004, 20, 0, 20, 3)
	x, _, z = r.w.OpenLanding(r.p.ServerID, 0, 20, 0, 20)
	if d := distXZ(x, z, 20, 20); d < 3*openBody+openBall {
		t.Errorf("set down %.2f off a body of size 3, on it", d)
	}
	rock := newRockRig(t, MoveCheckSpeed, 290, 0, 3)
	rock.standsAt(900001, 298.6, 0, 3, 1)
	x, y, z := rock.w.OpenLanding(rock.p.ServerID, 0, 298.6, 0, 3)
	if (mcRockGround{}).Embedded(0, x, y, z, mcMiddle, mcClear-0.01) {
		t.Errorf("set down in the rock, at (%.2f, %.2f, %.2f)", x, y, z)
	}
}

// In a world of instances only its own instance's are in the way, and what stands in all of them.
func TestALandingIsAmongItsOwnInstance(t *testing.T) {
	SetInstancedWorld(0, true)
	defer SetInstancedWorld(0, false)
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.p.Instance = 7
	npc := r.standsAt(900001, 50, 0, 50, 1)
	o := r.w.CreatePlayer(nil, &database.CharacterRecord{ServerID: 200, CharName: "Stander", Level: 10, X: 80, Z: 80})
	r.w.UpdatePosition(o.ServerID, 80, 0, 80, 0)
	for _, c := range []struct {
		npc, player uint32
		npcIn, pIn  bool // in the way
	}{{0, 7, true, true}, {7, 7, true, true}, {8, 8, false, false}} {
		npc.Instance, o.Instance = c.npc, c.player
		if _, _, z := r.w.OpenLanding(r.p.ServerID, 0, 50, 0, 50); (z != 50) != c.npcIn {
			t.Errorf("a creature of instance %d: landed at z %.2f of 50", c.npc, z)
		}
		if _, _, z := r.w.OpenLanding(r.p.ServerID, 0, 80, 0, 80); (z != 80) != c.pIn {
			t.Errorf("a player of instance %d: landed at z %.2f of 80", c.player, z)
		}
	}
}

// northWater is water over everything north of z 50.5, as deep as a body.
type northWater struct{}

func (northWater) Flags(world uint8, x, y, z float32) (uint32, bool) {
	if z > 50.5 && y < 5 {
		return 1, true
	}
	return 0, true
}

func (northWater) Knows(uint8) bool { return true }

// northRock is a rock from z 51.5 on: no wall of the terrain's, and a body within its radius of it is in it.
type northRock struct{ mcGround }

func (northRock) Embedded(world uint8, x, y, z, mid, r float32) bool { return z+r > 51.5 }

func (northRock) Free(world uint8, x, y, z, mid, r, least float32) (fx, fy, fz float32, top, ok bool) {
	return x, y, 51.5 - r, false, true
}

// The first place looked at is the one toward +z: it is passed over in the water, in an orb, against a rock, and
// behind a box that shuts the way.
func TestThePlaceBesideIsNoTrap(t *testing.T) {
	orb := database.Orb{ID: 1, X: 50, Z: 52.5, ToX: 9, ToZ: 9}
	for _, c := range []struct {
		name string
		set  func(r *mcRig)
		in   func(x, z float32) bool
	}{
		{"free", func(*mcRig) {}, func(x, z float32) bool { return x != 50 || z != 50+openFirst }},
		{"in the water", func(r *mcRig) { r.w.SetEnv(northWater{}) }, func(x, z float32) bool { return z > 50.5 }},
		{"in an orb", func(r *mcRig) { r.w.SetOrbs([]database.Orb{orb}) }, func(x, z float32) bool { return database.OrbHolds(orb, x, 0, z) }},
		{"against a rock", func(r *mcRig) { r.w.SetGround(northRock{}) }, func(x, z float32) bool { return z+mcClear > 51.5 }},
		{"behind a box", func(r *mcRig) { r.shutsAt(900002, 50, 0, 50+blockerHalf+0.6) },
			func(x, z float32) bool { return z > 50.6 }},
	} {
		r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
		r.standsAt(900001, 50, 0, 50, 1)
		c.set(r)
		if x, _, z := r.w.OpenLanding(r.p.ServerID, 0, 50, 0, 50); c.in(x, z) || distXZ(x, z, 50, 50) < openFirst-0.01 {
			t.Errorf("%s: set down at (%.2f, %.2f)", c.name, x, z)
		}
	}
}

// At a platform's edge the place beside is on the platform, never over its edge.
func TestThePlaceBesideIsNoFall(t *testing.T) {
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.standsAt(900001, 209.5, 10, 9.5, 1)
	for i := 0; i < 8; i++ { // all but the way over the edge taken, one after another
		p := r.w.CreatePlayer(nil, &database.CharacterRecord{ServerID: uint32(100 + i), CharName: "Lander", Level: 10, X: 5, Z: 5})
		x, y, z := r.w.OpenLanding(p.ServerID, 0, 209.5, 10, 9.5)
		r.w.UpdatePosition(p.ServerID, x, y, z, 0)
		if y != 10+tripLandLift || x > 210 || z > 10 {
			t.Errorf("lander %d at (%.2f, %.2f, %.2f), over the edge", i, x, y, z)
		}
	}
}
