package entity

import (
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode"
)

// npcfind_test.go — the NPCs filed by name and by spawn (npcfind.go) give the
// answers the scans of the whole map gave.

// spawnOfNPCNearBefore is SpawnOfNPCNear as it was before the filing.
func spawnOfNPCNearBefore(w *World, name string, world uint8, x, z, reach float32) (sx, sy, sz, facing float32, wld uint8, ok bool) {
	best, bestID := reach*reach, EntityID(0)
	for _, npc := range w.NPCs {
		if !sameNPCName(npc.Name, name) || npc.World != world || npc.Temporary {
			continue
		}
		dx, dz := npc.SpawnX-x, npc.SpawnZ-z
		if d := dx*dx + dz*dz; d < best || (d == best && (!ok || npc.ServerID < bestID)) {
			best, bestID = d, npc.ServerID
			sx, sy, sz, facing, wld, ok = npc.SpawnX, npc.SpawnY, npc.SpawnZ, npc.SpawnFacing, npc.World, true
		}
	}
	return
}

// companionsOfOriginalBefore is companionsOfOriginalLocked as it was before the
// filing.
func companionsOfOriginalBefore(w *World, t *NPC) []*NPC {
	if !companionOriginal(t) {
		return nil
	}
	if pet, _, _ := w.companionPetRuleLocked(t.Name); pet {
		return nil
	}
	var near, pets []*NPC
	for _, n := range w.NPCs {
		if n == t || !companionOriginal(n) || w.cpets.templates[n.ServerID] || n.World != t.World || n.Instance != t.Instance ||
			distXZ(n.SpawnX, n.SpawnZ, t.SpawnX, t.SpawnZ) > 2*companionNamedReach {
			continue
		}
		if pet, _, _ := w.companionPetRuleLocked(n.Name); pet {
			if distXZ(n.SpawnX, n.SpawnZ, t.SpawnX, t.SpawnZ) <= companionNamedReach {
				pets = append(pets, n)
			}
			continue
		}
		near = append(near, n)
	}
	var out []*NPC
	for _, pet := range pets {
		_, named, ownerOnly := w.companionPetRuleLocked(pet.Name)
		mine, ok := companionScore(pet, t, named, ownerOnly)
		if !ok {
			continue
		}
		theirs := false
		for _, o := range near {
			if s, ok := companionScore(pet, o, named, ownerOnly); ok && (s < mine || s == mine && o.ServerID < t.ServerID) {
				theirs = true
				break
			}
		}
		if !theirs {
			out = append(out, pet)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ServerID < out[j].ServerID })
	return out
}

// fileByHand files npc again (npcfind.go) after a test gave its row another name
// or spawn by hand: in a server only a remake does, and files it.
func fileByHand(w *World, npc *NPC) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fileNPCLocked(npc)
}

// Every letter's key is one with every letter EqualFold holds the same, and
// with its lower case's.
func TestANameKeyIsOneForTheSameName(t *testing.T) {
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue // no letter of its own (a surrogate)
		}
		k := nameKeyRune(r)
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if nameKeyRune(f) != k {
				t.Fatalf("%q (%U) has the key %q, %q (%U), the same letter, %q", r, r, k, f, f, nameKeyRune(f))
			}
		}
		if l := unicode.ToLower(r); nameKeyRune(l) != k {
			t.Fatalf("%q (%U) has the key %q, its lower case %q", r, r, k, nameKeyRune(l))
		}
		if nameKeyRune(k) != k {
			t.Fatalf("%q's key %q has the key %q", r, k, nameKeyRune(k))
		}
	}
	// whole names: letters with odd rings, spaces of every kind at the ends,
	// bytes that are no letter
	parts := []string{"a", "A", "k", "K", "\u212a", "s", "S", "\u017f", "\u00df", "\u1e9e", "\u0130", "i", "I", "\u0131", "\u03a3", "\u03c3",
		"\u03c2", "\u01c4", "\u01c5", "\u01c6", " ", "\t", "\u00a0", "\u2003", "'", "`", "\xff", "\xc3", "\ufffd", "9", "\u13a0", "\uab70"}
	rnd := rand.New(rand.NewSource(3))
	word := func() string {
		var b strings.Builder
		for i := rnd.Intn(5); i >= 0; i-- {
			b.WriteString(parts[rnd.Intn(len(parts))])
		}
		return b.String()
	}
	same := 0
	for i := 0; i < 3_000_000; i++ {
		a, b := word(), word()
		if i%2 == 0 { // the same name another way, as often as not
			b = strings.Map(func(r rune) rune {
				for n := rnd.Intn(4); n > 0; n-- {
					r = unicode.SimpleFold(r)
				}
				return r
			}, a)
			if rnd.Intn(2) == 0 {
				b = " " + b + "\u2003"
			}
		}
		if sameNPCName(a, b) || strings.ToLower(strings.TrimSpace(a)) == strings.ToLower(strings.TrimSpace(b)) {
			same++
			if npcNameKey(a) != npcNameKey(b) {
				t.Fatalf("%q and %q are the same name, their keys %q and %q", a, b, npcNameKey(a), npcNameKey(b))
			}
		}
	}
	if same < 1_000_000 {
		t.Fatalf("only %d pairs were the same name", same)
	}
}

// findWorld is a world of n rows and some copies, named for few names (and
// pets' names) in several spellings and spawned close together, through the
// ways a server's NPCs come.
func findWorld(rnd *rand.Rand, n int) (w *World, row func(id EntityID) *NPC) {
	names := []string{"goblin Excavator", "Goblin excavator", " goblin excavator ", "orc pawn", "Orc Pawn", "Goran", "goran", "Goran's pet",
		"decaying minion", "Decaying Minion", "froglok necromancer", "mummified guardian", "gnoll shaman", "elder spirit", "Feral Spirit",
		"feral \u017fpirit", "Wrath of the Mother", "Tunare", "Kelvin", "\u212aelvin", ""}
	w = NewWorld()
	row = func(id EntityID) *NPC {
		// spawns on a small lattice, so that many are as near as others
		x, z := float32(rnd.Intn(40)*4), float32(rnd.Intn(40)*4)
		npc := &NPC{ServerID: id, Name: names[rnd.Intn(len(names))], World: uint8(rnd.Intn(2)), X: x + 5, Z: z, SpawnX: x, SpawnY: float32(id),
			SpawnZ: z, SpawnFacing: 1, ModelID: creatureModel, Level: 10, HP: 50, MaxHP: 50, SpawnOnly: rnd.Intn(9) == 0}
		if rnd.Intn(8) == 0 {
			npc.NPCType = 0x80
		}
		return npc
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := 0; i < n; i++ {
		npc := row(EntityID(1000 + i))
		w.putNPCLocked(npc)
		w.SpatialIndex.Insert(npc.ServerID, npc.X, npc.Z)
	}
	return w, row
}

// The NPCs come, go, are made again in place and are copied, the copies renamed
// and moved, and every question has the whole map's answer all along.
func TestTheFilingAnswersAsTheWholeMap(t *testing.T) {
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	rnd := rand.New(rand.NewSource(11))
	w, row := findWorld(rnd, 500)
	next := EntityID(50000)
	var ids []EntityID
	count := func() { // the NPCs as they are now, in one order from run to run
		ids = ids[:0]
		for id := range w.NPCs {
			ids = append(ids, id)
		}
		slices.Sort(ids)
	}
	count()
	some := func() *NPC { return w.NPCs[ids[rnd.Intn(len(ids))]] }
	found, none, ties, companions, pairs := 0, 0, 0, 0, 0
	for step := 0; step < 1000; step++ {
		w.mu.Lock()
		npc := some()
		switch what := rnd.Intn(9); {
		case what == 0: // a new row
			next++
			n := row(next)
			w.putNPCLocked(n)
			w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
		case what == 1: // another NPC under an id there
			if !npc.Temporary {
				w.SpatialIndex.Remove(npc.ServerID, npc.X, npc.Z)
				n := row(npc.ServerID)
				w.putNPCLocked(n)
				w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
			}
		case what == 2: // gone
			w.removeNPCLocked(npc)
		case what == 3: // a row made again in place
			if !npc.Temporary {
				x, z := npc.X, npc.Z
				*npc = *row(npc.ServerID)
				w.npcChangedLocked(npc)
				w.SpatialIndex.Update(npc.ServerID, x, z, npc.X, npc.Z)
			}
		case what == 4 || what == 5: // a copy, then another name and place of its own
			c := w.spawnCopyLocked(npc, npc.SpawnX+float32(rnd.Intn(3)), 0, npc.SpawnZ, 0, npc.World)
			if rnd.Intn(2) == 0 {
				c.Name, c.SpawnX = "Goran", c.SpawnX+4
			}
			switch rnd.Intn(4) {
			case 0: // an instance's
				c.Instance = uint32(1 + rnd.Intn(2))
			case 1: // a GM's, and a companion of its
				c.GMSpawn = true
				p := w.spawnCopyLocked(npc, c.X+1, 0, c.Z, 0, c.World)
				p.GMSpawn, p.gmCompanionOf = true, c.ServerID
				w.companionOf = nil
			}
		case what == 6: // charmed, into another world, or let go
			if npc.Charm = nil; npc.Owner == 0 {
				npc.Owner, npc.World = 7, 1-npc.World
			} else {
				npc.Owner = 0
			}
		}
		count()
		// the pairs, whenever the number changed: as each question reads them
		w.linkCompanionsLocked()
		if w.companionsAt != len(w.NPCs) {
			t.Fatal("not linked")
		}
		w.companionOf = nil
		w.linkCompanionsLocked()
		samePairs(t, w, linkCompanionsBefore(w))
		pairs += len(w.companionOf)
		for i := 0; i < 5; i++ {
			o := some()
			got, want := w.companionsOfOriginalLocked(o), companionsOfOriginalBefore(w, o)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("step %d: %s's companions %v, before %v", step, o.Name, got, want)
			}
			companions += len(want)
		}
		w.mu.Unlock()
		for i := 0; i < 6; i++ {
			name := some().Name
			if i == 0 {
				name = strings.ToUpper(" " + name)
			}
			if i == 1 {
				name = "nobody"
			}
			world, x, z, reach := uint8(rnd.Intn(2)), float32(rnd.Intn(40)*4+2), float32(rnd.Intn(40)*4), float32(rnd.Intn(30)*2)
			if i > 3 { // halfway between two of a name
				a, b := some(), some()
				for try := 0; try < 200 && (a == b || !sameNPCName(a.Name, b.Name) || a.World != b.World); try++ {
					b = some()
				}
				name, world, x, z = a.Name, a.World, (a.SpawnX+b.SpawnX)/2, (a.SpawnZ+b.SpawnZ)/2
				if reach = 100; rnd.Intn(2) == 0 {
					reach = distXZ(x, z, a.SpawnX, a.SpawnZ) // the farthest it may be
				}
			}
			ax, ay, az, af, aw, aok := w.SpawnOfNPCNear(name, world, x, z, reach)
			bx, by, bz, bf, bw, bok := spawnOfNPCNearBefore(w, name, world, x, z, reach)
			if ax != bx || ay != by || az != bz || af != bf || aw != bw || aok != bok {
				t.Fatalf("step %d: %q near %v %v within %v: %v %v %v %v, before %v %v %v %v", step, name, x, z, reach, ax, ay, az, aok, bx, by, bz, bok)
			}
			near := 0
			for _, n := range w.NPCs {
				if bok && sameNPCName(n.Name, name) && n.World == world && !n.Temporary && distXZ(n.SpawnX, n.SpawnZ, x, z) == distXZ(bx, bz, x, z) {
					near++
				}
			}
			if near > 1 {
				ties++
			}
			if bok {
				found++
			} else {
				none++
			}
			// SpawnOfNPC: one of the name's, and a row's if there is one
			x, y, z, _, world, ok := w.SpawnOfNPC(name)
			one, rows, is := false, false, false
			for _, n := range w.NPCs {
				if sameNPCName(n.Name, name) {
					one, rows = true, rows || !n.Temporary
				}
			}
			for _, n := range w.NPCs {
				if ok && sameNPCName(n.Name, name) && n.Temporary != rows && n.SpawnX == x && n.SpawnY == y && n.SpawnZ == z && n.World == world {
					is = true
				}
			}
			if ok != one || ok && !is {
				t.Fatalf("step %d: SpawnOfNPC(%q) = %v %v %v world %d %v, of a name's %v (rows %v)", step, name, x, y, z, world, ok, one, rows)
			}
		}
	}
	t.Logf("%d found, %d not, %d with others as near; %d companions of originals, %d pairs", found, none, ties, companions, pairs)
	if found < 1000 || none < 1000 || ties < 300 || companions < 300 || pairs < 10000 {
		t.Fatal("too few of one kind to say")
	}
}

// samePairs is sameCompanions, but for a pet as near two owners: either is its
// owner (the relink before took whichever the map's order gave first).
func samePairs(t *testing.T, w *World, want map[EntityID]EntityID) {
	t.Helper()
	if len(w.companionOf) != len(want) {
		t.Fatalf("%d pairs, before %d", len(w.companionOf), len(want))
	}
	score := func(pet, owner *NPC) float32 {
		_, named, ownerOnly := w.companionPetRuleLocked(pet.Name)
		s, ok := companionScore(pet, owner, named, ownerOnly)
		if !ok {
			return float32(math.Inf(1))
		}
		return s
	}
	n := 0
	for pet, o := range want {
		p, got := w.NPCs[pet], w.NPCs[w.companionOf[pet]]
		if got == nil {
			t.Fatalf("pet %d (%s) has no owner, before %d", pet, p.Name, o)
		}
		if b := w.NPCs[o]; got != b && (p.GMSpawn || score(p, got) != score(p, b) || got.World != b.World || got.Instance != b.Instance || !companionFighter(got)) {
			t.Fatalf("pet %d (%s): owner %d (%s), before %d (%s)", pet, p.Name, got.ServerID, got.Name, o, b.Name)
		}
	}
	for o, ps := range w.companions {
		for _, p := range ps {
			if n++; w.companionOf[p] != o {
				t.Fatalf("%d is among %d's pets, its owner %d", p, o, w.companionOf[p])
			}
		}
	}
	if n != len(want) {
		t.Fatalf("%d pets in the owners' lists of %d", n, len(want))
	}
}

// A map changed by hand is asked whole until the filing is made again, and a
// row changed in place without npcChangedLocked is caught by the check.
func TestTheFilingIsMadeAgainOfAMapChangedByHand(t *testing.T) {
	w, row := findWorld(rand.New(rand.NewSource(2)), 50)
	n := row(9000)
	n.Name, n.World, n.SpawnX, n.SpawnZ = "Somebody New", 0, 30, 30
	w.NPCs[n.ServerID] = n
	if _, _, _, _, _, ok := w.SpawnOfNPCNear("somebody new", 0, 30, 31, 5); !ok {
		t.Fatal("an NPC put in the map by hand is not found")
	}
	w.mu.Lock()
	w.companionsOfOriginalLocked(n)
	w.mu.Unlock()
	if w.find.n != len(w.NPCs) || len(w.find.names["somebody new"]) != 1 {
		t.Fatal("the filing was not made again")
	}
	if _, _, _, _, _, ok := w.SpawnOfNPC("SOMEBODY NEW"); !ok {
		t.Fatal("not found in the filing made again")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a row renamed in place without npcChangedLocked passed the check")
		}
	}()
	n.Name = "Somebody Else"
	w.SpawnOfNPC("Somebody Else")
}

// crowdWorld is a world as big as a server's: 65,000 rows of 12,000 names, one
// of them "a creature 7", and 500 pets among them.
func crowdWorld(tb testing.TB) *World {
	was := npcFindCheck
	npcFindCheck = false
	tb.Cleanup(func() { npcFindCheck = was })
	rnd := rand.New(rand.NewSource(1))
	w := NewWorld()
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := 0; i < 65000; i++ {
		x, z := rnd.Float32()*30000, rnd.Float32()*30000
		n := &NPC{ServerID: EntityID(1000 + i), Name: fmt.Sprintf("a Creature %d", i%12000), X: x, Z: z, SpawnX: x, SpawnZ: z,
			ModelID: creatureModel, Level: 10, HP: 50, MaxHP: 50}
		if i%130 == 0 {
			n.Name = "goblin pet"
		}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, x, z)
	}
	return w
}

func BenchmarkSpawnOfNPCNear(b *testing.B) {
	w := crowdWorld(b)
	b.Run("filed", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			w.SpawnOfNPCNear("A creature 7", 0, 15000, 15000, 60)
		}
	})
	b.Run("whole", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			spawnOfNPCNearBefore(w, "A creature 7", 0, 15000, 15000, 60)
		}
	})
}

func BenchmarkCompanionsOfOriginal(b *testing.B) {
	w := crowdWorld(b)
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.NPCs[1001]
	b.Run("filed", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			w.companionsOfOriginalLocked(t)
		}
	})
	b.Run("whole", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			companionsOfOriginalBefore(w, t)
		}
	})
}

// BenchmarkPutAndDropNPC is a creature's coming and going: what the filing adds
// to it.
func BenchmarkPutAndDropNPC(b *testing.B) {
	w := crowdWorld(b)
	w.mu.Lock()
	defer w.mu.Unlock()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		w.removeNPCLocked(w.spawnCopyLocked(w.NPCs[1001], 100, 0, 100, 0, 0))
	}
}
