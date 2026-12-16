package entity

import (
	"fmt"
	"log"
	"maps"
	"time"
)

// raidclose.go — a Heroic Raid's instance once its boss is dead (a GM's request, 2026-11-29: "when all players hit
// leave the instance, after nagafen is dead, the instance should reset"; "after all rolls are finished it should just
// automatically close the instance in 5 minutes"; "the instance should be locked as well, only those there for the
// fight should be eligible to loot"). Until then it stayed open until no one had stood in it for CloseAfter, so its
// party went back into the cleared copy.
//
//   - It closes RaidCloseAfter after the last roll on the boss's loot ends (from the kill, with none), whoever is still
//     in it: dungeonsSystem sends them out as it does from any closed instance. Its fighters are told as that time
//     starts, at raidCloseWarn left and at the close.
//   - It closes sooner once everyone has left: no one is in it or on the way in, someone used the way out, and no
//     fighter logged out without using it. It still waits for the rolls, and for a won item its winner has yet to take.
//     A visiting GM (dungeonvisit.go) counts for none of this: it neither holds the instance open nor closes it.
//   - Its fighters are the pull's roster (dungeonInst.raidPull), kept after the kill. They alone may go back in
//     (raidEntryRefusalLocked), in its party or not, and the roster takes no changes. They alone may roll on its loot,
//     open its corpses or be given an item by a master looter (KillCredit.Fought; handlers/lootrights.go and
//     raidloot.go). A master looter who was not there could not reach the corpse: need before greed instead.
//
// A restart that keeps the sessions keeps the fighters and the time (keepdungeon.go), but not who used the way out: the
// time closes it then.

// RaidCloseAfter is how long a won raid's instance stays open after its last roll.
const RaidCloseAfter = 5 * time.Minute

// raidCloseWarn is the time left at which its fighters are warned again.
const raidCloseWarn = time.Minute

// The raid's lines (ours).
const (
	raidLineCloses    = "%s resets in %d minutes, or sooner once everyone has left. Take your loot before you go."
	raidLineCloseSoon = "%s resets in 1 minute."
	raidLineClosed    = "%s has reset."
	raidLineLocked    = "%s is over. Only the players who were in the fight can enter until it resets."
)

// RaidLoot is how far a boss's loot has got, the least done the highest.
type RaidLoot int

const (
	RaidLootDone    RaidLoot = iota
	RaidLootWaits            // a won item waits on the corpse for its winner
	RaidLootRolling          // a roll is on, or its kill is not rolled yet
)

// RaidLootFunc tells how far a boss's loot has got, ok false when it cannot tell now. It is called with the World's
// lock held, so it must not call back into the World, nor wait.
type RaidLootFunc func(boss EntityID) (state RaidLoot, ok bool)

// SetRaidLoot sets who tells how far a boss's loot has got.
func (w *World) SetRaidLoot(fn RaidLootFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.raidLoot = fn
}

// raidWonLocked reports the instance's fight won: the Sky Twins' by both deaths. Must be called with the lock held.
func (w *World) raidWonLocked(in *dungeonInst) bool {
	if in == nil {
		return false
	}
	if in.skyTwins != nil {
		return in.skyTwins.completed
	}
	// Icetomb, as heroic Nagafen (the owner, 2026-12-10: "look at heroic nagafen"): won once its King is dead
	// (stepIcetombLocked sets done; a keep restart restores a won copy done)
	if in.icetomb != nil {
		return in.icetomb.done
	}
	if in.enc == nil {
		return false
	}
	boss := w.NPCs[in.enc.boss]
	return in.enc.completed || boss != nil && boss.Dead
}

// raidBosses is the bosses of the instance's fight, all of whose loot its close waits for.
func (in *dungeonInst) raidBosses() []EntityID {
	if in.skyTwins != nil {
		return in.skyTwins.bosses[:]
	}
	if in.icetomb != nil {
		return []EntityID{in.icetomb.boss} // 0 in a won copy a keep restart made again: no loot to wait for
	}
	return []EntityID{in.enc.boss}
}

// raidFoughtLocked is (a copy of) the characters in the raid fight npc belongs to, nil for a creature of none. Must be
// called with the lock held.
func (w *World) raidFoughtLocked(npc *NPC) map[uint32]bool {
	if npc.Instance == 0 {
		return nil
	}
	in := w.dungeons.insts[npc.Instance]
	if in == nil || !w.dungeons.defs[in.def].heroicRaid() {
		return nil
	}
	return maps.Clone(in.raidPull)
}

// raidTellLocked tells a raid's fighters a line, wherever they are, and anyone else in its instance.
func (w *World) raidTellLocked(in *dungeonInst, line string) {
	for _, p := range w.Players {
		if !in.raidPull[p.CharServerID] && (p.Instance != in.id || !w.inDungeonsLocked(p)) {
			continue
		}
		if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
			w.sendColoredLocked(s, line, dungeonColour)
		}
	}
}

// raidAllLeftLocked reports everyone out of a won raid (the file's doc). Must be called with the lock held.
func (w *World) raidAllLeftLocked(in *dungeonInst) bool {
	if len(in.left) == 0 || len(w.raidOccupantsLocked(in)) > 0 {
		return false
	}
	for char := range in.raidPull {
		if !in.left[char] && w.playerByCharLocked(char) == nil {
			return false // logged out, perhaps cut off in it
		}
	}
	return true
}

// raidCloseStepLocked is dungeonsSystem's look at an instance whose raid may be won (the file's doc). It reports whether
// it closed it. Must be called with the lock held.
func (w *World) raidCloseStepLocked(in *dungeonInst, now time.Time) bool {
	if !w.raidWonLocked(in) {
		return false
	}
	loot := RaidLootDone
	if w.raidLoot != nil {
		for _, boss := range in.raidBosses() {
			got, ok := w.raidLoot(boss)
			if !ok {
				return false // asked again at the next look
			}
			loot = max(loot, got)
		}
	}
	name := w.dungeons.defs[in.def].Name
	// Keep the entire pickup window for Icetomb, even if a winner has
	// left the instance. The normal five minutes start once holds clear.
	if loot == RaidLootRolling || (in.icetomb != nil && (now.Before(in.icetomb.finaleUntil) || loot == RaidLootWaits)) {
		in.closeAt, in.closeWarned = time.Time{}, false
		return false
	}
	if in.closeAt.IsZero() {
		in.closeAt = now.Add(RaidCloseAfter)
		w.raidTellLocked(in, fmt.Sprintf(raidLineCloses, name, int(RaidCloseAfter/time.Minute)))
		log.Printf("Dungeons: instance %d of %s is won and its rolls are over: it closes in %v", in.id, name, RaidCloseAfter)
	}
	why := ""
	switch {
	case !now.Before(in.closeAt):
		why = fmt.Sprintf("won, %v after its rolls", RaidCloseAfter)
	case loot == RaidLootDone && w.raidAllLeftLocked(in):
		why = "won, and everyone has left"
	case !in.closeWarned && in.closeAt.Sub(now) <= raidCloseWarn:
		in.closeWarned = true
		w.raidTellLocked(in, fmt.Sprintf(raidLineCloseSoon, name))
	}
	if why == "" {
		return false
	}
	w.raidTellLocked(in, fmt.Sprintf(raidLineClosed, name))
	w.dungeonCloseLocked(in, why, now)
	return true
}

// takeRaidCorpsesLocked is the corpses of the raids closed since the last call, for the hook told which corpses went
// (CorpseGoneFunc): their loot is forgotten and their windows closed. Must be called with the lock held.
func (w *World) takeRaidCorpsesLocked() []EntityID {
	gone := w.dungeons.raidCorpses
	w.dungeons.raidCorpses = nil
	return gone
}
