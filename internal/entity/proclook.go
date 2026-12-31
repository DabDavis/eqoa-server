package entity

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// proclook.go — a proc's own look and whom it plays on: the effects JSON's
// proc_fx (a SPELLFX.CSF DictID) and proc_fx_target ("self" or "target"), on a
// proc's own entry or on the proc effect that holds it (for each of its procs
// that names none itself).
//
// The rules (ours where it says so):
//   - "self" is the proc's bearer: who hits, for an offensive proc; who is
//     hit, for a defensive one; the cursed creature itself, for a reverse
//     damage shield (creaturecurse.go). "target" is the other side: who is
//     hit, who hit, and whom the cursed creature hit;
//   - it is the look alone: who is hurt or healed is the proc's "scope" and
//     kind, as before;
//   - with a proc_fx and no proc_fx_target, it plays on whom the proc works
//     (ours): a hit's on what it hits, a heal's on its bearer, a curse's on
//     the cursed creature;
//   - with no proc_fx nothing changes: a hit or a shield plays the stand-in of
//     its kind on what it hits, a heal and a spell proc nothing;
//   - it is one 0x00B1 of no cast time for each proc that works, so nobody
//     casts or stops fighting for it. A look may still move a body, as the disc
//     has it: most make whom they show on flinch, as the stand-in does, and a
//     few (0xA1792C31, 0x2FD51B3B, 0xF12DC35B, the arrow 0x45EAC4A3) play an
//     action on who plays them. A group's heal plays once, on the bearer.

// procFXAt is whom a proc's look plays on.
type procFXAt uint8

const (
	procFXDefault procFXAt = iota // whom the proc works on
	procFXSelf                    // the proc's bearer
	procFXTarget                  // the other side of the hit
)

// onSelf reports whether the look plays on the proc's bearer; def is the
// answer for a proc that names neither.
func (at procFXAt) onSelf(def bool) bool {
	if at == procFXDefault {
		return def
	}
	return at == procFXSelf
}

// procFXOf reads a proc_fx: a DictID, a number (2198702743) or a hex string
// ("0x830D8A97"); absent, null or empty, 0.
func procFXOf(b json.RawMessage) (uint32, error) {
	var s string
	if len(b) == 0 || json.Unmarshal(b, &s) == nil {
		if s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "0x"); s == "" {
			return 0, nil
		}
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return 0, fmt.Errorf("proc_fx %s: a DictID, a number or \"0x...\"", b)
		}
		return uint32(v), nil
	}
	var n uint32
	if err := json.Unmarshal(b, &n); err != nil {
		return 0, fmt.Errorf("proc_fx %s: a DictID, a number or \"0x...\"", b)
	}
	return n, nil
}

// procFXAtOf reads a proc_fx_target: "self" or "target" (any case); absent,
// null or empty, neither.
func procFXAtOf(b json.RawMessage) (procFXAt, error) {
	var s string
	if len(b) != 0 && json.Unmarshal(b, &s) != nil {
		s = string(b)
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return procFXDefault, nil
	case "self":
		return procFXSelf, nil
	case "target":
		return procFXTarget, nil
	}
	return procFXDefault, fmt.Errorf("proc_fx_target %s: \"self\" or \"target\"", b)
}

// procLookOf is the look of proc p of the proc effect parent: each of the two
// its own, else its parent's. One written wrong is left out and logged
// (unsupported), the spell's effects read all the same: a look never costs a
// spell what it does.
func (d *SpellDef) procLookOf(p, parent effectJSON) (fx uint32, at procFXAt) {
	for _, e := range []effectJSON{p, parent} {
		v, err := procFXOf(e.ProcFX)
		if err != nil {
			d.unsupported("%v", err)
		} else if fx == 0 {
			fx = v
		}
		a, err := procFXAtOf(e.ProcFXTarget)
		if err != nil {
			d.unsupported("%v", err)
		} else if at == procFXDefault {
			at = a
		}
	}
	return fx, at
}

// procFXAtSource are the disc's looks that show on who plays them alone, their
// target's part empty: sent from the bearer at its foe they would show on the
// bearer, so they are played by whom they are to show on.
var procFXAtSource = map[uint32]bool{
	0x2FD51B3B: true, // yellow and purple, arcane
	0xF12DC35B: true, // orange, blue and green, elemental
}

// lookOnItselfLocked plays fx from id at itself, a player or a creature.
func (w *World) lookOnItselfLocked(id EntityID, fx uint32) {
	if p := w.Players[id]; p != nil {
		w.broadcastCastLocked(p, id, 0, fx)
	} else if n := w.NPCs[id]; n != nil {
		w.broadcastNPCCastLocked(n, id, 0, fx)
	}
}

// playerProcLookLocked plays a proc's look, a player's: on the player itself
// (self), else on foe. None for fx 0. Must be called with the lock held.
func (w *World) playerProcLookLocked(p *Player, foe EntityID, fx uint32, self bool) {
	if fx == 0 {
		return
	}
	if self || foe == 0 {
		foe = p.ServerID
	}
	if procFXAtSource[fx] {
		w.lookOnItselfLocked(foe, fx)
		return
	}
	w.broadcastCastLocked(p, foe, 0, fx)
}

// npcProcLookLocked is playerProcLookLocked for a creature's, a pet's or a
// merc's proc; one on itself leaves it facing as it stands.
func (w *World) npcProcLookLocked(n *NPC, foe EntityID, fx uint32, self bool) {
	switch {
	case fx == 0:
	case self || foe == 0:
		w.broadcastNPCCastLocked(n, n.ServerID, 0, fx)
	case procFXAtSource[fx]:
		w.lookOnItselfLocked(foe, fx)
	default:
		w.broadcastNPCSwingLocked(n, foe, 0, fx)
	}
}
