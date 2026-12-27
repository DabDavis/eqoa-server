package entity

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// A creature walks at its own body's pace (Live petition 7696, 2026-12-27: "the ones in Halas, like
// rats, bats, etc are moving faster than normal for their pathing animation").
//
// CLIENT plays byte 58's walk at the body's own rate whatever the velocity (walkSpeedLocked), so at
// one speed for all, NPCWalkSpeed, a rat's short legs slide over the ground while a man's keep up.
// Petition 5189 gave the crocodiles a pace by name (npcmove.speed); this is every body's, measured
// off the disc: how far its walk carries it a second with its feet planted, as a man's is to his
// NPCWalkSpeed (cmd/modelbake -walks into <worlds>/walks.txt, walks.go there), times the creature's
// size. A rat goes 2.4 a second at size 1, a boar 2.6, a badger 2.8, a tree snake 1.7.
//
//   - Never faster than NPCWalkSpeed: a wolf's own walk is 6, a giant's would be past a man's run.
//   - Never slower than bodyWalkLeast: the tiniest would hardly seem to move.
//   - A name's own npcmove speed goes before it.
//   - A body with no feet on the ground to measure keeps NPCWalkSpeed: a flyer, a ghost, a fish.
//   - Its rest is longer by as much as its walk is slower (roamRestLocked), so its rounds are the same
//     ones, on its feet the same share of the time, only at its own pace; and a tick has no more
//     creatures walking than before.
//
// It is the wander's walk alone, and the walk home off a path taken away. A path keeps the pace its
// GM gave it (path.go) and a chase its run (chase.go).

// bodyWalkLeast is the slowest a creature wanders, units a second.
const bodyWalkLeast float32 = 1

// SetBodyWalks gives the world its bodies' walking paces (LoadBodyWalks').
func (w *World) SetBodyWalks(m map[uint32]float32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.bodyWalks = m
	w.moveGen++ // every creature's kept pace (moveKindLocked) is read again
}

// LoadBodyWalks reads cmd/modelbake -walks' file: a line a body, its DictID in hex and its pace at
// size 1 in units a second; # starts a comment.
func LoadBodyWalks(path string) (map[uint32]float32, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[uint32]float32{}
	s := bufio.NewScanner(f)
	for n := 1; s.Scan(); n++ {
		line, _, _ := strings.Cut(s.Text(), "#")
		w := strings.Fields(line)
		if len(w) == 0 {
			continue
		}
		if len(w) != 2 {
			return nil, fmt.Errorf("%s:%d: %q", path, n, line)
		}
		id, err1 := strconv.ParseUint(w[0], 16, 32)
		v, err2 := strconv.ParseFloat(w[1], 32)
		if err1 != nil || err2 != nil || !(v > 0) || v > 1000 {
			return nil, fmt.Errorf("%s:%d: %q", path, n, line)
		}
		out[uint32(id)] = float32(v)
	}
	return out, s.Err()
}

// bodyWalkLocked is the pace npc's body walks at (the file's comment). Must be called with the lock
// held.
func (w *World) bodyWalkLocked(npc *NPC) float32 {
	v, ok := w.bodyWalks[uint32(npc.ModelID)]
	if !ok {
		return NPCWalkSpeed
	}
	if npc.Size > 0 {
		v *= npc.Size
	}
	return min(max(v, bodyWalkLeast), NPCWalkSpeed)
}
