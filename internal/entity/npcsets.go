package entity

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The NPCs each per-tick NPC system has work for, kept as sets, so that a
// tick visits those alone and not every NPC in the world. At 60,793 NPCs
// three full scans a tick were the whole of an idle tick: ~12 ms of every
// 100 ms on a desktop core and ~25 ms on the live box's, under the world
// lock (claude-notes/server-tick-profile-20261103.md). The sets:
//
//   - ai: an NPC aiSystem has a fight, or a fight's end, to see to: an
//     enemy, a dummy's player, a round, a chase, a template's fight or a
//     guard's mark (aiQuiet is the opposite);
//   - corpse: the dead (corpseSystem);
//   - regen: an NPC npcRegenSystem has something to do for: a pet, one in
//     a fight, one short of its hit points (regenQuiet) whose clock out of
//     a fight is yet to begin; one whose clock runs waits on the regen
//     wheel instead (npcregen.go);
//   - guard: every NPC whose name has a social rule that comes to help, the
//     only NPCs townGuardLocked can find a town's guard (guardWatchSystem);
//   - hate: every NPC with an enemy or anyone on its threat list (hateQuiet is
//     the opposite), pets among them. No system works through it: whoever is
//     taken off every list (a player's death, a pet gone, a hate dropped) is
//     looked for in it, and whether creatures fight a player (eachHaterLocked,
//     readHatersLocked).
//
// An NPC joins a set where its state changes (wakeNPCLocked beside each such
// change; putNPCLocked for one put in the world) and leaves it when a visit
// finds nothing more to do, the same nothing the full scan's next visits
// would have found until the next such change. A set is keyed by the NPC's
// id, so one replaced under its id, or written over in place (the GM panel
// remaking it), stays one member, and the map's own NPC is the one visited.
//
// The NPC map stays the truth. When its size changes other than through
// putNPCLocked and dropNPCLocked (a test filling it), every set is filled
// again from it. With npcSetsCheck on, each system's turn first scans the
// whole map for an NPC with work that is in no set: a change of state made
// without its hook. This package's tests panic on one (main_test.go), so the
// tests that make such a change fail; EQOA_CHECK_NPC_SETS=log has a server
// log each one and put it in its set (the scan costs what the full scans
// did), and any other value panics.
type npcSets struct {
	listedBosses                   map[string]bool // raidbosslist, keyed like npcclass
	ai, corpse, regen, guard, hate npcSet
	// regenWheel: the creatures out of a fight whose healing clock runs,
	// out of the regen set until each is due (npcregen.go)
	regenWheel npcRegenWheel

	n             int     // len(w.NPCs) when the sets last knew it
	guardReach    float32 // widest potential guard aggro radius in the set
	guardAggroGen uint32
	guardGen      uint32 // the social rules' generation the guard set was made for
}

// npcSetsCheck turns the full scan's check of the sets on, npcSetsCheckLog
// to log and mend rather than panic (the type's doc).
var (
	npcSetsCheck    = os.Getenv("EQOA_CHECK_NPC_SETS") != ""
	npcSetsCheckLog = os.Getenv("EQOA_CHECK_NPC_SETS") == "log"
)

// npcSet is one set: its NPCs by id, and the most it has held since its map
// was made.
type npcSet struct {
	m    map[EntityID]*NPC
	peak int
}

func (s *npcSet) add(npc *NPC) {
	if s.m == nil {
		s.m = make(map[EntityID]*NPC)
	}
	s.m[npc.ServerID] = npc
	s.peak = max(s.peak, len(s.m))
}

// tidy makes the set's map again once it holds an eighth of the most it held:
// a Go map keeps its room as its entries go, and a range walks all of it (the
// start's 60,793 NPCs are each looked at once). Call it after a system's loop.
func (s *npcSet) tidy() {
	if s.peak < 512 || len(s.m) > s.peak/8 {
		return
	}
	var m map[EntityID]*NPC
	if len(s.m) > 0 {
		m = make(map[EntityID]*NPC, len(s.m))
		for id, npc := range s.m {
			m[id] = npc
		}
	}
	s.m, s.peak = m, len(m)
}

// wakeNPCLocked puts npc in the sets a change of its state may give work:
// the fights', the regeneration's and the hate's (a visit with nothing to do
// lets it go again), and the corpses' when it is dead. Call it where an NPC's
// enemy, threat list, fight, death, owner or hit points change. Must be called
// with the lock held.
func (w *World) wakeNPCLocked(npc *NPC) {
	w.sets.ai.add(npc)
	w.sets.regen.add(npc)
	if w.petFoes.on {
		w.petFoes.add(npc) // drawn in while the pets' turn runs (petfoes.go)
	}
	w.sets.hate.add(npc)
	if npc.Dead {
		w.sets.corpse.add(npc)
	}
}

// putNPCLocked puts npc in the world under its id, in place of any NPC there:
// the map and the sets (the spatial index is the caller's). The map stays
// known to the sets only if it was (one changed by hand before is still
// filled again from at the next turn). Must be called with the lock held.
func (w *World) putNPCLocked(npc *NPC) {
	// A copy may be made from an active instance body. Only encounterOpen
	// binds the original Guk creatures, after their insertion.
	if npc.Temporary && npc.CopyOf != 0 && w.NPCs[npc.ServerID] != npc {
		npc.gukMini, npc.gukProp, npc.gukRally, npc.gukBraced = nil, nil, nil, false
	}
	known, filed, own := len(w.NPCs) == w.sets.n, len(w.NPCs) == w.find.n, len(w.NPCs) == w.npcLen
	if was := w.NPCs[npc.ServerID]; was != npc {
		if was != nil {
			was.inWorld = false
		}
		// a copy has its original's, and another in the place of one paired is paired as it was
		// (companion.go's maps go by id)
		npc.petPaired, npc.ownsPets = w.companionOf[npc.ServerID] != 0, len(w.companions[npc.ServerID]) > 0
		if npc.petPaired || npc.ownsPets {
			w.paired = append(w.paired, npc)
		}
	}
	w.NPCs[npc.ServerID] = npc
	npc.inWorld = true
	if own {
		w.npcLen = len(w.NPCs)
	}
	w.npcChangedLocked(npc)
	if known {
		w.sets.n = len(w.NPCs)
	}
	if filed {
		w.find.n = len(w.NPCs)
	}
	w.creaturePetPutLocked(npc) // its pets, if it summons any (creaturepets.go)
}

// inWorldLocked reports npc the world's own under its id. It goes by the NPC's own
// word: the map's look, two or three waits for memory, was asked of every creature near
// a player every tick (a profile of Heirloom, 2026-11-29: a fifth of the wander's turn),
// and putNPCLocked and dropNPCLocked, the only ways in and out, keep the word true. A map
// changed by hand (this package's tests) is of another size than the two left it and is
// asked from then on, as is one of an NPC put in by hand. Must be called with the lock held.
func (w *World) inWorldLocked(npc *NPC) bool {
	if !npc.inWorld || len(w.NPCs) != w.npcLen || npcAskMap {
		return w.NPCs[npc.ServerID] == npc
	}
	if npcWorldCheck && w.NPCs[npc.ServerID] != npc {
		panic(fmt.Sprintf("the world: %d (%s) says it is in the world, but the map's is %p, not %p", npc.ServerID, npc.Name, w.NPCs[npc.ServerID], npc))
	}
	return true
}

// npcAskMap has inWorldLocked ask the map every time, as the wander did before 2026-11-29
// (its test holds the two ways the same); npcWorldCheck has it check each NPC's word
// against the map, and panic on one that is wrong (this package's tests: main_test.go; a
// test that swaps an NPC in the map by hand, keeping its size, puts it through
// putNPCLocked instead).
var npcAskMap, npcWorldCheck = false, false

// npcChangedLocked is npc new in the world, or made again in place (the GM
// panel's remake): every set looks at it, and it is filed by what it is now
// (npcfind.go). Must be called with the lock held.
func (w *World) npcChangedLocked(npc *NPC) {
	w.fileNPCLocked(npc)
	npc.contentHeld = contentWants(npc) // a locked pack's (contenthold.go)
	w.applyRaidBossCombatLocked(npc)
	w.applyNPCSwingLocked(npc) // its npcswing rule (npcswing.go)
	w.wakeNPCLocked(npc)
	if w.guardRuleLocked(npc) {
		w.registerGuardLocked(npc)
	}
}

// dropNPCLocked takes npc out of the world's map and every set, as
// putNPCLocked keeps the map known. Must be called with the lock held.
func (w *World) dropNPCLocked(npc *NPC) {
	id := npc.ServerID
	known, filed, own := len(w.NPCs) == w.sets.n, len(w.NPCs) == w.find.n, len(w.NPCs) == w.npcLen
	if in := w.NPCs[id]; in != nil {
		in.inWorld = false
	}
	delete(w.NPCs, id)
	npc.inWorld = false
	if own {
		w.npcLen = len(w.NPCs)
	}
	w.unfileNPCLocked(id)
	delete(w.sets.ai.m, id)
	delete(w.sets.corpse.m, id)
	delete(w.sets.regen.m, id)
	delete(w.sets.guard.m, id)
	delete(w.sets.hate.m, id)
	if npc.Temporary {
		// a trigger's walk (gmtriggers.go): the id may be another copy's next
		delete(w.paths.byNPC, id)
		delete(w.paths.home, id)
	}
	if known {
		w.sets.n = len(w.NPCs)
	}
	if filed {
		w.find.n = len(w.NPCs)
	}
	w.creaturePetsGoneLocked(npc) // its pets leave with it (creaturepets.go)
}

// setMember is the NPC a set's entry under id stands for now: the map's own
// (which a remake may have replaced), or nil when the id left the world and
// the entry with it. Must be called with the lock held.
func (w *World) setMember(set map[EntityID]*NPC, id EntityID, npc *NPC) *NPC {
	cur := w.NPCs[id]
	switch {
	case cur == nil:
		delete(set, id)
	case cur != npc:
		set[id] = cur
	}
	return cur
}

// guardRuleLocked reports an NPC whose name has a social rule that comes to
// help: townGuardLocked finds a town's guard among those alone. Must be
// called with the lock held.
func (w *World) guardRuleLocked(npc *NPC) bool {
	if w.npcSocial.gen == 0 {
		return false
	}
	r, ok := w.npcSocial.ruleFor(npc.Name)
	return ok && r.Social
}

// aiQuiet reports an NPC aiSystem has nothing to do for: a pet (petSystem
// fights for it), a dummy with no player, or one with no enemy (or dead)
// whose last fight is put away: no round, no template fight, and, alive, no
// guard's mark and no chase.
func aiQuiet(npc *NPC) bool {
	switch {
	case npc.Owner != 0:
		return true
	case npc.Dummy != NotDummy:
		return npc.DummyTarget == 0
	case npc.CurrentEnemy != 0 && !npc.Dead:
		return false
	}
	return npc.RoundStart.IsZero() && npc.tfight == nil && (npc.Dead || !npc.guardHit && !npc.chase.on)
}

// regenQuiet reports an NPC npcRegenSystem has nothing to do for: a corpse,
// a dummy, or a creature with no enemy and whole.
func regenQuiet(npc *NPC) bool {
	if npc.Dead || npc.Dummy != NotDummy || npc.siege != nil { // a siege's heals from its defenders alone (siege.go)
		return true
	}
	return npc.Owner == 0 && npc.CurrentEnemy == 0 && npc.HP >= npc.MaxHP
}

// corpseQuiet reports an NPC corpseSystem has nothing to do for: a living one.
func corpseQuiet(npc *NPC) bool { return !npc.Dead }

// hateQuiet reports an NPC with no enemy and no one on its threat list.
func hateQuiet(npc *NPC) bool { return npc.CurrentEnemy == 0 && len(npc.Threats) == 0 }

// hateSweepEvery is how often the hate set lets go the NPCs that hate no one
// any more, in ticks (hateSweepSystem): a reader cannot (readHatersLocked).
const hateSweepEvery = 10

// hateSweepSystem keeps the hate set to the NPCs that belong in it, once a
// second. Must be called with the lock held.
func (w *World) hateSweepSystem() {
	if w.TickCount%hateSweepEvery == 0 {
		w.eachHaterLocked(func(*NPC) {})
	}
}

// eachHaterLocked calls look with every NPC that has an enemy or anyone on its
// threat list, dead or alive, and lets the rest go from the hate set. look may
// change what they hate. Must be called with the lock held to write.
func (w *World) eachHaterLocked(look func(*NPC)) {
	w.syncNPCSetsLocked()
	if npcSetsCheck {
		w.checkNPCSetLocked("hate", &w.sets.hate, hateQuiet)
	}
	for id, npc := range w.sets.hate.m {
		if npc = w.setMember(w.sets.hate.m, id, npc); npc == nil {
			continue
		}
		if hateQuiet(npc) {
			delete(w.sets.hate.m, id) // no one's until its next fight
			continue
		}
		look(npc)
	}
	w.sets.hate.tidy()
}

// readHatersLocked is eachHaterLocked for a reader's lock: the set is left as
// it is, and the whole map asked where it was changed by hand (a test's). Must
// be called with the lock held.
func (w *World) readHatersLocked(look func(*NPC)) {
	w.readHatersUntilLocked(func(npc *NPC) bool { look(npc); return false })
}

// readHatersUntilLocked is readHatersLocked up to the first look that is true.
func (w *World) readHatersUntilLocked(look func(*NPC) bool) {
	if len(w.NPCs) != w.sets.n {
		for _, npc := range w.NPCs {
			if !hateQuiet(npc) && look(npc) {
				return
			}
		}
		return
	}
	if npcSetsCheck && !npcSetsCheckLog { // to mend the set takes a writer's lock
		w.checkNPCSetLocked("hate", &w.sets.hate, hateQuiet)
	}
	for id := range w.sets.hate.m {
		if npc := w.NPCs[id]; npc != nil && !hateQuiet(npc) && look(npc) {
			return
		}
	}
}

// syncNPCSetsLocked fills every set again from the map when the map's size
// changed other than through putNPCLocked and dropNPCLocked (the type's
// doc). Must be called with the lock held.
func (w *World) syncNPCSetsLocked() {
	if len(w.NPCs) == w.sets.n {
		return
	}
	was, found := w.sets.n, 0
	for _, npc := range w.NPCs {
		if !aiQuiet(npc) {
			if w.sets.ai.m[npc.ServerID] == nil {
				found++
			}
			w.sets.ai.add(npc)
		}
		if !regenQuiet(npc) {
			w.sets.regen.add(npc)
		}
		if npc.Dead {
			w.sets.corpse.add(npc)
		}
		if !hateQuiet(npc) {
			w.sets.hate.add(npc)
		}
	}
	w.refillGuardsLocked()
	w.sets.n = len(w.NPCs)
	if was != 0 && found > 0 {
		// in a server, every NPC comes and goes through putNPCLocked and
		// dropNPCLocked; this is one that did not
		log.Printf("NPC sets: the NPC map went from %d to %d outside putNPCLocked/dropNPCLocked; %d NPCs with a fight found and added", was, len(w.NPCs), found)
	}
}

// Keep the spatial search wide enough for per-spawn guard radii and
// refreshed GM rules without scanning all guards on every attack.
func (w *World) registerGuardLocked(npc *NPC) {
	w.sets.guard.add(npc)
	w.sets.guardReach = max(w.sets.guardReach, w.aggroRadiusLocked(npc))
}

func (w *World) syncGuardsLocked() {
	w.syncNPCSetsLocked()
	if w.sets.guardGen != w.npcSocial.gen {
		w.refillGuardsLocked()
	} else if w.sets.guardAggroGen != w.aggro.gen {
		w.sets.guardReach = 0
		for _, g := range w.sets.guard.m {
			w.sets.guardReach = max(w.sets.guardReach, w.aggroRadiusLocked(g))
		}
		w.sets.guardAggroGen = w.aggro.gen
	}
}

// refillGuardsLocked makes the guard set again: every NPC with a helping
// social rule, for the rules' generation now. Must be called with the lock
// held.
func (w *World) refillGuardsLocked() {
	w.sets.guard = npcSet{}
	w.sets.guardReach = 0
	w.sets.guardAggroGen = w.aggro.gen
	for _, npc := range w.NPCs {
		if w.guardRuleLocked(npc) {
			w.registerGuardLocked(npc)
		}
	}
	w.sets.guardGen = w.npcSocial.gen
}

// checkNPCSetLocked is npcSetsCheck's scan (the type's doc): an NPC of the
// map in no entry of members that quiet says has work panics, or with
// npcSetsCheckLog is logged and put in members. Must be called with the lock
// held.
func (w *World) checkNPCSetLocked(set string, members *npcSet, quiet func(*NPC) bool) {
	for id, npc := range w.NPCs {
		if _, in := members.m[id]; in || quiet(npc) {
			continue
		}
		msg := fmt.Sprintf("NPC sets: %q (id %d) has work for the %s set and is not in it: "+
			"enemy %d dead %v owner %d dummy %d/%d round %v tfight %v guardHit %v chase %v regen at %v HP %d/%d "+
			"(an NPC's state changed without wakeNPCLocked; a test that sets it by hand calls it too)%s",
			npc.Name, id, set, npc.CurrentEnemy, npc.Dead, npc.Owner, npc.Dummy, npc.DummyTarget,
			!npc.RoundStart.IsZero(), npc.tfight != nil, npc.guardHit, npc.chase.on, npc.regenAt, npc.HP, npc.MaxHP,
			testCaller())
		if !npcSetsCheckLog {
			panic(msg)
		}
		log.Print(msg)
		members.add(npc)
	}
}

// testCaller is " in <file:line>" of the first _test.go frame calling it, or
// "" (a server).
func testCaller() string {
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.File, "_test.go") {
			return fmt.Sprintf(" in %s:%d", filepath.Base(f.File), f.Line)
		}
		if !more {
			return ""
		}
	}
}

// checkGuardSetLocked is npcSetsCheck's scan of the guard set. Must be
// called with the lock held.
func (w *World) checkGuardSetLocked() {
	w.checkNPCSetLocked("guard", &w.sets.guard, func(npc *NPC) bool { return !w.guardRuleLocked(npc) })
}
