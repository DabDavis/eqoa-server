package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The bodies of the sea's tests' creatures, with the edges of the disc's own (reach.go).
const (
	squidBody     int64 = 0xC03536EA
	krakenBody    int64 = 0x8DF8EB5E
	sharkBody     int64 = 0xBEFB4465
	sirenBody     int64 = 0xBF21FEF5
	megaladonBody int64 = 0x69842C02
)

func seaRadii(t *testing.T) {
	t.Helper()
	old := modelRadii.Load()
	SetModelRadii(map[uint32]float32{uint32(squidBody): 5.82, uint32(krakenBody): 7.283, uint32(sharkBody): 1.9,
		uint32(sirenBody): 2.02, uint32(megaladonBody): 8.332})
	t.Cleanup(func() { modelRadii.Store(old) })
}

// seaFight is a creature of the sea's chase of an enemy that stays at (ex, ey) on the beach's sea (its surface at
// 50, its bed at 40), begun at (x, y): how many of its ticks it was in reach, whether it gave up, and it where it ended.
func seaFight(t *testing.T, body int64, size, x, y, ex, ey float32, ticks int) (npc *NPC, reached int, gaveUp bool) {
	t.Helper()
	return seaFightOn(t, beach{}, body, size, x, y, ex, ey, ticks)
}

// seaFightOn is seaFight over another bed.
func seaFightOn(t *testing.T, bed Ground, body int64, size, x, y, ex, ey float32, ticks int) (npc *NPC, reached int, gaveUp bool) {
	t.Helper()
	w := beachWorld(t, true)
	w.SetGround(bed)
	npc = addNPC(w, 100, "a creature of the sea", x, 1000, body, 0)
	npc.Y, npc.SpawnY, npc.Size, npc.groundKnown = y, y, size, false
	w.mu.Lock()
	defer w.mu.Unlock()
	swims := w.waterAtLocked(0, ex, ey+bodyAbove, 1000)
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < ticks && !gaveUp; i++ {
		now = now.Add(100 * time.Millisecond)
		w.TickCount++
		var in bool
		in, gaveUp = w.chaseLocked(npc, ex, ey, 1000, 0, 0, now)
		if in {
			reached++
			if d := dist3(npc.X, npc.Y, npc.Z, ex, ey, 1000); swims && d > npcReach(npc)+0.001 {
				t.Errorf("body %X: in reach at %.2f of its %.2f", body, d, npcReach(npc))
			}
		}
	}
	return npc, reached, gaveUp
}

// Slagbreath ticket 8134: a squid came up to its enemy's very depth, and its body, which hangs over its place, fought
// from the air. Now a tall body stays in the water and near enough under a swimmer to reach him, and he it; one too
// big for that comes up as far as it needs to reach him; one that is under the water at his depth goes to it, as every
// body did (the control, and one whose enemy dives).
func TestABodyOfTheSeaFightsFromUnderTheWater(t *testing.T) {
	seaRadii(t)
	const swimmer = 50 - swimDepth // his feet, at the surface
	for _, c := range []struct {
		name  string
		body  int64
		size  float32
		ey    float32
		y     float32 // where it fights from
		shows float32 // the most of its body over the water
	}{
		{"a squid", squidBody, 1, swimmer, 50 - 5.13*0.85, 5.13 * 0.15},
		{"a bigger squid", squidBody, 1.375, swimmer, 50 - 5.13*1.375*0.85, 5.13 * 1.375 * 0.15},
		{"a kraken", krakenBody, 1, swimmer, 50 - 7.92*0.85, 7.92 * 0.15},
		{"a siren", sirenBody, 1, swimmer, 50 - 3.51*0.85, 3.51 * 0.15},
		{"Megaladon", megaladonBody, 4, swimmer, swimmer - 0.6*9.5, 100},
		{"a shark", sharkBody, 1, swimmer, swimmer, 0},
		{"a squid, its enemy deep", squidBody, 1, 42, 42, 0},
	} {
		npc, reached, gaveUp := seaFight(t, c.body, c.size, 2060, 41, 2030, c.ey, 300)
		if absf(npc.Y-c.y) > 0.06 || gaveUp || reached < 200 {
			t.Errorf("%s: at y %.2f, want %.2f; in reach %d of 300 ticks, gave up %v", c.name, npc.Y, c.y, reached, gaveUp)
		}
		if top, _ := npc.seaBody(); npc.Y+top-50 > c.shows+0.06 {
			t.Errorf("%s: %.2f of its %.2f over the water, want %.2f at most", c.name, npc.Y+top-50, top, c.shows)
		}
		if d := dist3(npc.X, npc.Y, npc.Z, 2030, c.ey, 1000); d > npcReach(npc)-0.3 {
			t.Errorf("%s stands %.2f off its enemy, its reach %.2f: want it well inside, for his own swings", c.name, d, npcReach(npc))
		}
	}

	seaBodies = false
	defer func() { seaBodies = true }()
	if npc, _, _ := seaFight(t, squidBody, 1, 2060, 41, 2030, swimmer, 100); absf(npc.Y-swimmer) > 0.06 {
		t.Errorf("the rule off: a squid at y %.2f, want its enemy's own depth, %.2f", npc.Y, float32(swimmer))
	}
}

// A shelf holds a body of the sea up as it always did: it reaches every enemy in the shallows it reached before it
// kept its body in the water, and gives up on the same ones.
func TestABodyOfTheSeaComesUpOverAShelf(t *testing.T) {
	seaRadii(t)
	defer func() { seaBodies = true }()
	shallow := 0
	for _, body := range []int64{squidBody, krakenBody, megaladonBody} {
		for _, from := range []float32{41, 45} { // one off the bed, one swimming over it
			for ex := float32(1994); ex <= 2012; ex++ {
				ey := max(beachFloor(ex), 50-swimDepth) // on the beach, wading, or swimming
				seaBodies = false
				old, was, gaveUp := seaFight(t, body, 1, 2060, from, ex, ey, 250)
				seaBodies = true
				npc, is, givesUp := seaFight(t, body, 1, 2060, from, ex, ey, 250)
				if (is > 0) != (was > 0) || givesUp != gaveUp {
					t.Errorf("body %X from %.0f, its enemy at x %.0f, y %.1f: in reach %d ticks, gave up %v, at (%.1f, %.1f); before %d, %v, (%.1f, %.1f)",
						body, from, ex, ey, is, givesUp, npc.X, npc.Y, was, gaveUp, old.X, old.Y)
				}
				if npc.Y < beachFloor(npc.X)-0.01 {
					t.Errorf("body %X from %.0f, its enemy at x %.0f: in the bed, at (%.1f, %.2f), the bed %.2f", body, from, ex, npc.X, npc.Y, beachFloor(npc.X))
				}
				if was > 0 && beachFloor(ex) > 45 {
					shallow++
				}
			}
		}
	}
	if shallow < 24 {
		t.Errorf("%d fights in the shallows, want two dozen", shallow)
	}
}

// wideShelf is a sea's bed at 40, from x 2012 down a shelf 2 under the water, all the way to the shore.
type wideShelf struct{}

func (wideShelf) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	f := max(40, min(48, 48-4*(x-2010)))
	return f, f <= y+2
}

// A swimmer far in over a wide shelf, where the water is too shallow for its body, is reached there too: it comes up
// with the bed before it comes to it.
func TestABodyOfTheSeaFollowsOverAWideShelf(t *testing.T) {
	seaRadii(t)
	for _, body := range []int64{squidBody, krakenBody, sirenBody, sharkBody, megaladonBody} {
		npc, reached, gaveUp := seaFightOn(t, wideShelf{}, body, 1, 2060, 45, 1980, 50-swimDepth, 250)
		if reached < 100 || gaveUp || npc.X > 1990 {
			t.Errorf("body %X: in reach %d ticks, gave up %v, at (%.1f, %.1f); want it in over the shelf at him", body, reached, gaveUp, npc.X, npc.Y)
		}
	}
}

// A body of the sea is on its enemy's level at the depth it fights him from: what asks whether one stands beside the
// other (an enraged boss's pull, a creature held at its water's edge) goes by it. The land's bodies keep routeLevel.
func TestABodyOfTheSeaIsLevelWithTheEnemyOverIt(t *testing.T) {
	seaRadii(t)
	mega := &NPC{ModelID: megaladonBody, Size: 4, X: 100, Y: 44.1, Z: 100}
	land := &NPC{ModelID: 0x1234, Size: 4, X: 100, Y: 44.1, Z: 100}
	mega.chase.edgeHeld, mega.CurrentEnemy = true, 1
	if !inMeleeReach(mega, 107, 49.8, 100) || edgeHeldFrom(mega, 107, 49.8, 100) {
		t.Errorf("an enemy 5.7 over Megaladon and 7 across: beside it %v, kept from it %v, want true, false",
			inMeleeReach(mega, 107, 49.8, 100), edgeHeldFrom(mega, 107, 49.8, 100))
	}
	if inMeleeReach(mega, 107, 50.2, 100) || !edgeHeldFrom(mega, 107, 50.2, 100) {
		t.Error("an enemy 6.1 over Megaladon is beside it")
	}
	if npcLevel(land) != routeLevel || inMeleeReach(land, 102, 49.8, 100) {
		t.Errorf("a body of the land's level: %.1f, want %.1f", npcLevel(land), routeLevel)
	}
}

// A body of the sea spawned with its body out of the water is set down in it, however it comes into the world: a row
// loaded before the sea is known, the panel's new row, a copy a GM puts at a swimmer's feet. One that is in the water
// where it is, one on the bed, and a body that is not the sea's stay; one over a shelf is set on it.
func TestABodyOfTheSeaSpawnsInTheWater(t *testing.T) {
	seaRadii(t)
	const kept = 50 - 5.13*(1-seaShows) // a squid's
	w := beachWorld(t, true)
	put := func(id EntityID, body int64, x, y float32) *NPC {
		npc := addNPC(w, id, "a creature of the sea", x, 1000, body, 0)
		npc.Y, npc.SpawnY = y, y
		return npc
	}
	high := put(100, squidBody, 2060, 48.8)
	deep := put(101, squidBody, 2062, 43)
	bed := put(102, squidBody, 2064, 40)
	shelf := put(103, squidBody, 2004, 48.8)
	shark := put(104, sharkBody, 2066, 48.8)
	other := put(105, creatureModel, 2068, 48.8)
	away := put(106, squidBody, 2070, 48.8) // met on its wander
	away.X = 2075
	for _, npc := range []*NPC{high, deep, bed, shelf, shark, other, away} {
		npc.groundKnown = false // asked as addNPC made it, at no height
	}
	w.SetEnv(seaWater{})
	for _, c := range []struct {
		name          string
		npc           *NPC
		y, spawn      float32
		stillOnGround bool
	}{
		{"one over the water", high, kept, kept, false},
		{"one in it", deep, 43, 43, false},
		{"one on the bed", bed, 40, 40, true},
		{"one over a shelf", shelf, 46, 46, false},
		{"a shark at the surface", shark, 48.8, 48.8, false},
		{"another body", other, 48.8, 48.8, false},
		{"one off its spawn", away, 48.8, kept, false},
	} {
		w.mu.Lock()
		on := w.spawnOnGroundLocked(c.npc)
		w.mu.Unlock()
		if absf(c.npc.Y-c.y) > 0.06 || absf(c.npc.SpawnY-c.spawn) > 0.06 || on != c.stillOnGround {
			t.Errorf("%s: at y %.2f, its spawn %.2f, on the ground %v; want %.2f, %.2f, %v", c.name, c.npc.Y, c.npc.SpawnY, on, c.y, c.spawn, c.stillOnGround)
		}
	}

	// the panel's row; and made again of the same row it is the same creature, which a reload leaves alone
	rec := &database.NPCRecord{ID: 9001, NPCName: "strangling squid", NPCLevel: 33, XCoord: 2050, YCoord: 48.8, ZCoord: 1000, ModelID: int(squidBody), Size: 1}
	if _, err := w.UpsertNPC(rec, 0); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	row := w.NPCs[9001]
	fresh := NPCFromRecord(rec, 0, w.rangedModels)
	w.applyNPCSettingsLocked(fresh)
	if absf(row.Y-kept) > 0.06 || absf(row.SpawnY-kept) > 0.06 || !npcSameRecord(row, fresh) {
		t.Errorf("the panel's row: at y %.2f, its spawn %.2f, want %.2f; the same as its row made again: %v", row.Y, row.SpawnY, float32(kept), npcSameRecord(row, fresh))
	}
	w.killNPC(row)
	w.respawnNPCLocked(row)
	if absf(row.Y-kept) > 0.06 {
		t.Errorf("back from its death at y %.2f, want %.2f", row.Y, float32(kept))
	}
	w.mu.Unlock()
	id, _, ok := w.SpawnNPCCopy("strangling squid", 2040, 48.5, 1000, 0, 0)
	if c := w.NPCs[id]; !ok || c == nil || absf(c.Y-kept) > 0.06 || absf(c.SpawnY-kept) > 0.06 {
		t.Errorf("a GM's copy at a swimmer's feet: %+v, want it at y %.2f", c, float32(kept))
	}
}
