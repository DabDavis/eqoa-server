package entity

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// npcfind.go — an NPC found by its name, or by where it spawns, without asking
// every NPC in the world.
//
// Two questions were put to the whole map, 65,000 NPCs, under the world's lock
// (profiles of both shards, 2026-12-22): who goes by this name near here
// (SpawnOfNPCNear: once a second for each quest of each character with a step's
// spawns to bring back, a tenth of all the work of one shard and each of its
// scans holding the tick up), and which creatures spawn round this one
// (companionsOfOriginalLocked, once a waiting suggestion each time a GM comes
// in; linkCompanionsLocked, the first time the creatures' pairs are wanted
// after any NPC came or went, 17 ms of that turn).
//
// So the NPCs are filed as they come (npcFind): a row's by its name's key, by
// the cell of its spawn and by the body it wears (a summoned pet is made after
// one that wears its own, petstats.go), a copy (Temporary: a quest's or a GM's spawn, an
// instance's creature, a pet, a mercenary) in a list of its own. What is filed
// says only where to look: the asker still puts its own question, unchanged, to
// each NPC it finds there.
//
// What has to hold is that no NPC is missing from where it is looked for. A
// row's name, spawn and body change in place in one way alone, a remake from its row
// (the GM panel's, a camp's other kind), which goes through npcChangedLocked. A
// copy's change freely after it is made (a pet is given a name, a mark its
// place), so copies are filed under neither: a question that takes copies is
// put to them all, a few hundred to a few thousand. With npcFindCheck on, as in
// this package's tests, each question first checks the whole filing against the
// map and panics where they differ.

// npcFind is the world's NPCs as they are filed (the file's comment). It is
// written under the world's lock to write alone, so a reader's lock is enough
// to look in it.
type npcFind struct {
	// n is len(w.NPCs) as the filing last knew it. Another number says the map
	// was changed by hand (a test's), and the filing is made again
	// (syncNPCFindLocked) or, under a reader's lock, left alone for the map
	n int
	// rowsGen is raised at every row's NPC filed, filed anew or taken out
	rowsGen uint64
	rows    map[EntityID]npcFiled // each row's NPC, and what it is filed under
	names   map[string][]*NPC     // the rows' by npcNameKey
	cells   map[spawnCell][]*NPC  // the rows' by where they spawn
	bodies  map[uint32][]*NPC     // the rows' by ModelID
	copies  map[EntityID]*NPC     // every Temporary NPC
	// pets are the rows' NPCs called by a pet's name (companionPetRuleLocked),
	// kept from the first time they are asked for (petRowsLocked) until the
	// names' rules change
	pets      map[EntityID]*NPC
	petsKnown bool
}

// npcFiled is what a row's NPC is filed under.
type npcFiled struct {
	npc  *NPC
	name string
	cell spawnCell
	body uint32
}

// filedAs is what a row's NPC is filed under as it is now.
func filedAs(npc *NPC) npcFiled {
	return npcFiled{npc, npcNameKey(npc.Name), spawnCellAt(npc.SpawnX, npc.SpawnZ), uint32(npc.ModelID)}
}

// npcFindCheck has the filing checked against the map at each question (this
// package's tests: main_test.go).
var npcFindCheck bool

// spawnCell is a square of the ground, companionNamedReach on a side, that an
// NPC spawns in: the same square of every world, so that a world's change in
// place (a charm's) moves nothing.
type spawnCell struct{ x, z int32 }

func spawnCellAt(x, z float32) spawnCell { return spawnCell{spawnCellOf(x), spawnCellOf(z)} }

// spawnCellOf is the cell along one side; past any ground's edge, the last.
func spawnCellOf(v float32) int32 {
	const last = 1 << 20
	switch c := math.Floor(float64(v / companionNamedReach)); {
	case c <= -last:
		return -last
	case c >= last:
		return last
	case c == c:
		return int32(c)
	}
	return 0 // no number
}

// npcNameKey is what the NPCs of a name are filed under: one key for all the
// names sameNPCName holds the same, and for all those of one lower case. Two
// names of one key need not be the same name to an asker, who still compares.
func npcNameKey(name string) string {
	name = strings.TrimSpace(name)
	for i := 0; i < len(name); i++ {
		if c := name[i]; c >= utf8.RuneSelf || 'A' <= c && c <= 'Z' {
			return strings.Map(nameKeyRune, name)
		}
	}
	return name
}

// nameKeyRune is the one letter that stands for all those strings.EqualFold
// holds the same as r (unicode.SimpleFold's ring: k, K and the Kelvin sign).
func nameKeyRune(r rune) rune {
	r = unicode.ToLower(r)
	if r < utf8.RuneSelf {
		return r
	}
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		least = min(least, f)
	}
	return unicode.ToLower(least)
}

// fileNPCLocked files npc by what it is now, and out of where it was. Call it
// where an NPC comes into the world or is made again in place (npcChangedLocked
// does), or becomes a copy after it came. Must be called with the lock held.
func (w *World) fileNPCLocked(npc *NPC) {
	f, id := &w.find, npc.ServerID
	if npc.Temporary {
		w.unfileNPCLocked(id)
		if f.copies == nil {
			f.copies = make(map[EntityID]*NPC)
		}
		f.copies[id] = npc
		return
	}
	at := filedAs(npc)
	if f.rows[id] != at {
		w.unfileNPCLocked(id)
		f.rowsGen++
		if f.rows == nil {
			f.rows = make(map[EntityID]npcFiled)
			f.names = make(map[string][]*NPC)
			f.cells = make(map[spawnCell][]*NPC)
			f.bodies = make(map[uint32][]*NPC)
		}
		f.rows[id] = at
		f.names[at.name] = append(f.names[at.name], npc)
		f.cells[at.cell] = append(f.cells[at.cell], npc)
		f.bodies[at.body] = append(f.bodies[at.body], npc)
	}
	if f.petsKnown {
		w.filePetLocked(npc)
	}
}

// filePetLocked keeps npc, a row's, among the rows called by a pet's name, or
// out of them. Must be called with the lock held.
func (w *World) filePetLocked(npc *NPC) {
	if pet, _, _ := w.companionPetRuleLocked(npc.Name); pet {
		w.find.pets[npc.ServerID] = npc
	} else {
		delete(w.find.pets, npc.ServerID)
	}
}

// unfileNPCLocked takes the NPC filed under id out of the filing. Must be
// called with the lock held.
func (w *World) unfileNPCLocked(id EntityID) {
	f := &w.find
	delete(f.copies, id)
	at, ok := f.rows[id]
	if !ok {
		return
	}
	f.rowsGen++
	delete(f.rows, id)
	delete(f.pets, id)
	unfileFrom(f.names, at.name, at.npc)
	unfileFrom(f.cells, at.cell, at.npc)
	unfileFrom(f.bodies, at.body, at.npc)
}

// unfileFrom takes npc out of the list under key, and the list with its last.
func unfileFrom[K comparable](lists map[K][]*NPC, key K, npc *NPC) {
	l := lists[key]
	for i, n := range l {
		if n != npc {
			continue
		}
		last := len(l) - 1
		l[i], l[last] = l[last], nil
		if last == 0 {
			delete(lists, key)
		} else {
			lists[key] = l[:last]
		}
		return
	}
}

// syncNPCFindLocked files every NPC again when the map was changed by hand (a
// test's: in a server every NPC comes and goes through putNPCLocked and
// dropNPCLocked). Must be called with the lock held.
func (w *World) syncNPCFindLocked() {
	if w.find.n != len(w.NPCs) {
		w.find = npcFind{n: len(w.NPCs), rowsGen: w.find.rowsGen + 1}
		for _, npc := range w.NPCs {
			w.fileNPCLocked(npc)
		}
	}
	if npcFindCheck {
		w.checkNPCFindLocked()
	}
}

// eachNamedLocked calls look with every NPC that may go by name, those of its
// key: the rows', and with copies every copy whatever its name. The whole map's
// where the filing does not know it (npcFind.n). Must be called with the lock
// held (a reader's will do).
func (w *World) eachNamedLocked(name string, copies bool, look func(*NPC)) {
	f := &w.find
	if f.n != len(w.NPCs) {
		for _, npc := range w.NPCs {
			look(npc)
		}
		return
	}
	if npcFindCheck {
		w.checkNPCFindLocked()
	}
	for _, npc := range f.names[npcNameKey(name)] {
		look(npc)
	}
	if copies {
		for _, npc := range f.copies {
			look(npc)
		}
	}
}

// eachNamedLikeLocked is eachNamedLocked for every name whose key (npcNameKey)
// like holds for, each asked once, a few thousand: look still compares the
// name itself. Must be called with the lock held (a reader's will do).
func (w *World) eachNamedLikeLocked(like func(key string) bool, copies bool, look func(*NPC)) {
	f := &w.find
	if f.n != len(w.NPCs) {
		for _, npc := range w.NPCs {
			look(npc)
		}
		return
	}
	if npcFindCheck {
		w.checkNPCFindLocked()
	}
	for key, npcs := range f.names {
		if like(key) {
			for _, npc := range npcs {
				look(npc)
			}
		}
	}
	if copies {
		for _, npc := range f.copies {
			look(npc)
		}
	}
}

// eachCopyLocked calls look with every Temporary NPC. The whole map's where the
// filing does not know it (npcFind.n). Must be called with the lock held (a
// reader's will do).
func (w *World) eachCopyLocked(look func(*NPC)) {
	f := &w.find
	if f.n != len(w.NPCs) {
		for _, npc := range w.NPCs {
			if npc.Temporary {
				look(npc)
			}
		}
		return
	}
	if npcFindCheck {
		w.checkNPCFindLocked()
	}
	for _, npc := range f.copies {
		look(npc)
	}
}

// ownedLocked is every NPC someone owns: those of the copies (a pet, a
// mercenary, a familiar) and the charmed creatures, who are rows' own and a
// player's or a mercenary's pet (charm.go, mercharm.go). Must be called with
// the lock held (a reader's will do).
func (w *World) ownedLocked() []*NPC {
	var out []*NPC
	w.eachCopyLocked(func(npc *NPC) {
		if npc.Owner != 0 {
			out = append(out, npc)
		}
	})
	charmed := func(ps *petState) {
		if ps == nil || ps.npc == nil {
			return
		}
		if npc := ps.npc; !npc.Temporary && npc.Owner != 0 && w.NPCs[npc.ServerID] == npc {
			out = append(out, npc)
		}
	}
	for _, ps := range w.pets {
		charmed(ps)
	}
	for _, ps := range w.sidePets {
		charmed(ps)
	}
	for _, team := range w.mercs {
		for _, ms := range team {
			charmed(ms.pet)
		}
	}
	if npcFindCheck {
		n := 0
		for _, npc := range w.NPCs {
			if npc.Owner != 0 {
				n++
			}
		}
		if n != len(out) {
			panic(fmt.Sprintf("npcfind: %d NPCs have an owner and %d are found by it%s", n, len(out), testCaller()))
		}
	}
	return out
}

// eachRowWearingLocked calls look with every row's NPC whose body is model.
// Must be called with the lock held to write.
func (w *World) eachRowWearingLocked(model uint32, look func(*NPC)) {
	w.syncNPCFindLocked()
	for _, npc := range w.find.bodies[model] {
		look(npc)
	}
}

// eachRowSpawnedNearLocked calls look with every row's NPC that may spawn within
// reach of (x, z), in any world: those of the cells that far round it. Must be
// called with the lock held to write.
func (w *World) eachRowSpawnedNearLocked(x, z, reach float32, look func(*NPC)) {
	w.syncNPCFindLocked()
	// a unit more, for a distance that rounds down to reach
	from, to := spawnCellAt(x-reach-1, z-reach-1), spawnCellAt(x+reach+1, z+reach+1)
	for cx := from.x; cx <= to.x; cx++ {
		for cz := from.z; cz <= to.z; cz++ {
			for _, npc := range w.find.cells[spawnCell{cx, cz}] {
				look(npc)
			}
		}
	}
}

// petRowsLocked is the rows' NPCs called by a pet's name. Must be called with
// the lock held, the filing synced.
func (w *World) petRowsLocked() map[EntityID]*NPC {
	f := &w.find
	if !f.petsKnown {
		f.petsKnown, f.pets = true, make(map[EntityID]*NPC)
		for _, at := range f.rows {
			w.filePetLocked(at.npc)
		}
	}
	return f.pets
}

// checkNPCFindLocked panics unless the filing has every NPC of the map where it
// is looked for, and none besides (npcFindCheck). Must be called with the lock
// held (a reader's will do).
func (w *World) checkNPCFindLocked() {
	f := &w.find
	fail := func(npc *NPC, what string) {
		panic(fmt.Sprintf("npcfind: %q (id %d, copy %v, spawn %.1f %.1f) %s (a row's name, spawn or body changed in place without "+
			"npcChangedLocked, or the map without putNPCLocked and dropNPCLocked; a test that changes one by hand calls them too)%s",
			npc.Name, npc.ServerID, npc.Temporary, npc.SpawnX, npc.SpawnZ, what, testCaller()))
	}
	filedIn := func(l []*NPC, npc *NPC) bool {
		n := 0
		for _, o := range l {
			if o == npc {
				n++
			}
		}
		return n == 1
	}
	rows, copies, pets := 0, 0, 0
	for id, npc := range w.NPCs {
		if npc.Temporary {
			if copies++; f.copies[id] != npc {
				fail(npc, "is not filed among the copies")
			}
			continue
		}
		if npc.GMSpawn || npc.petOf != 0 {
			fail(npc, "is a GM's spawn or a creature's pet, and no copy")
		}
		at := filedAs(npc)
		if rows++; f.rows[id] != at || !filedIn(f.names[at.name], npc) || !filedIn(f.cells[at.cell], npc) || !filedIn(f.bodies[at.body], npc) {
			fail(npc, fmt.Sprintf("is filed as %+v", f.rows[id]))
		}
		if f.petsKnown {
			rule, ok := w.companionRules[npc.Name] // the name's kept answer: a reader's lock cannot keep one
			pet := rule.pet
			if !ok {
				pet, _, _ = w.companionPetRuleUncachedLocked(npc.Name)
			}
			if pet != (f.pets[id] == npc) {
				fail(npc, fmt.Sprintf("goes by a pet's name: %v; among the pets: %v", pet, !pet))
			}
			if pet {
				pets++
			}
		}
	}
	named, spawned := 0, 0
	for _, l := range f.names {
		named += len(l)
	}
	for _, l := range f.cells {
		spawned += len(l)
	}
	if len(f.rows) != rows || named != rows || spawned != rows || len(f.copies) != copies || len(f.pets) != pets {
		panic(fmt.Sprintf("npcfind: %d rows, %d copies and %d pets in the map; filed: %d rows, %d by name, %d by spawn, %d copies, %d pets%s",
			rows, copies, pets, len(f.rows), named, spawned, len(f.copies), len(f.pets), testCaller()))
	}
}
