package entity

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// critswing.go — a creature's crit hits as its animation ends (a GM's report of 2026-11-28: "damage
// from crits appears to be firing at the beginning of the animation ... The damage should pop up at
// the very end of the quad animation instead, for all mobs").
//
// The special's visual (templateSpecialFX) is a quad: CLIENT plays four swings, each begun as the one
// before it ends, so how long it runs is its body's own: 2.7 s on a man, 6 s on a slow one. Which
// four is the hands' attack types' (attackAction). cmd/modelbake -swings reads each body's actions
// off the disc into <worlds>/swings.txt; a body it has none for (no file, or a body of no attack
// animation) takes critSwingDefault, a man's.
//
// So a template's special (templateSpecialHitLocked: the crit of a crit round, a special by chance,
// one on its own clock at another NPC) plays its visual when it always did, and what is decided then
// stays decided then: its reach, its target, its clock. Its hit lands critSwing later
// (critLandSystem), on that target, wherever it has stepped. It lands nothing when by then the
// creature is dead, gone, another spawn, a pet or of another template, its fight is over, or a hold
// keeps it from swinging. The creature's next round waits for the hit (critSwinging), so no swing
// cuts the animation short: a slow body's crit round is longer than its others.
//
// As they were, at once: a kick on its own clock (kick_every), an enrage's rampage, a were's infection (a cloud, no swings) and a
// player's pet's special.

// critSwingDefault is a man's four bare-handed swings: a body's the server does not know.
const critSwingDefault = 2700 * time.Millisecond

const critFXLead = 200 * time.Millisecond

// critFXSwings are the swings (animation actions) of the specials' other visuals that play their own,
// begun critFXLead in, and critFXEnd the end of those that play one action, whatever the body.
var (
	critFXSwings = map[uint32][]int{0x768BAF20: {26, 29, 42}} // three swings of a two-hander
	critFXEnd    = map[uint32]time.Duration{
		0x45EAC4A3: 700 * time.Millisecond,  // a shot
		0x4FC10801: 1400 * time.Millisecond, // a breath
	}
)

// BodySwings is a body's attack animations: each action's length, and whether the body holds items
// (one that does not swings bare-handed whatever it is given).
type BodySwings struct {
	Holds   bool
	Actions map[int]time.Duration
}

// bodySwings is each body's by its DictID, from <worlds>/swings.txt; empty without one.
var bodySwings atomic.Pointer[map[uint32]BodySwings]

// SetBodySwings gives the server its bodies' swings (LoadBodySwings').
func SetBodySwings(m map[uint32]BodySwings) {
	bodySwings.Store(&m)
}

// LoadBodySwings reads cmd/modelbake -swings' file: a line a body, its DictID in hex, 1 when it holds
// items or 0, and each action as number:milliseconds; # starts a comment.
func LoadBodySwings(path string) (map[uint32]BodySwings, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[uint32]BodySwings{}
	s := bufio.NewScanner(f)
	for n := 1; s.Scan(); n++ {
		line, _, _ := strings.Cut(s.Text(), "#")
		w := strings.Fields(line)
		if len(w) == 0 {
			continue
		}
		id, err := strconv.ParseUint(w[0], 16, 32)
		if err != nil || len(w) < 3 || w[1] != "0" && w[1] != "1" {
			return nil, fmt.Errorf("%s:%d: %q", path, n, line)
		}
		b := BodySwings{Holds: w[1] == "1", Actions: map[int]time.Duration{}}
		for _, a := range w[2:] {
			k, v, _ := strings.Cut(a, ":")
			action, err1 := strconv.Atoi(k)
			ms, err2 := strconv.Atoi(v)
			if err1 != nil || err2 != nil || ms <= 0 {
				return nil, fmt.Errorf("%s:%d: %q", path, n, a)
			}
			b.Actions[action] = time.Duration(ms) * time.Millisecond
		}
		out[uint32(id)] = b
	}
	return out, s.Err()
}

// attackAction is CLIENT's animation action of a hand's swing (VICSprite::SetAttackAction, alt its
// SetAttackAltAction), hand 0 the primary, by the two hands' attack types: a two-hander (2, 4, 6) in
// the primary decides for both. 0 for none.
func attackAction(types [2]int, hand int, alt bool) int {
	if alt {
		switch types[0] {
		case 2:
			return 42
		case 4:
			return 29
		case 6:
			return 26
		case 9:
			return 33
		}
	} else {
		switch types[0] {
		case 2:
			return 26
		case 4:
			return 42
		case 6:
			return 29
		}
	}
	pick := func(primary, secondary int) int {
		if hand == 0 {
			return primary
		}
		return secondary
	}
	switch t := types[hand]; {
	case t == 7:
		return 31
	case t == 8:
		return pick(35, 32)
	case t == 10:
		return 36
	case t == 9 && !alt:
		return 33
	case t == 11 && !alt:
		return pick(23, 22)
	case t == 1 && !alt, (t == 5 || t == 11) && alt:
		return pick(25, 24)
	case t == 3 && !alt, t == 1 && alt:
		return pick(41, 40)
	case t == 5 && !alt, t == 3 && alt:
		return pick(28, 27)
	}
	return 0
}

// critSwing is how long after its special's visual fx begins the creature's hit lands: the
// animation's end on its body, with what it holds (the file's doc). 0 for a visual of no swings
// known, whose hit comes with it.
func critSwing(npc *NPC, fx uint32) time.Duration {
	if d, ok := critFXEnd[fx]; ok {
		return d
	}
	actions, own := critFXSwings[fx]
	if !own && fx != templateSpecialFX {
		return 0
	}
	m := bodySwings.Load()
	if m == nil {
		return critSwingDefault
	}
	b, ok := (*m)[uint32(npc.ModelID)]
	if !ok {
		return critSwingDefault
	}
	if !own {
		types := [2]int{AttackTypeEmptyHand, AttackTypeEmptyHand}
		if b.Holds && npc.PrimaryWeapon != 0 {
			types[0] = int(npc.PrimaryType)
		}
		if b.Holds && npc.SecondaryWeapon != 0 {
			types[1] = int(npc.SecondaryType)
		}
		// the visual's four, in its order
		actions = []int{attackAction(types, 1, false), attackAction(types, 0, false),
			attackAction(types, 1, true), attackAction(types, 0, true)}
	}
	var d time.Duration
	for _, a := range actions {
		d += b.Actions[a]
	}
	if d <= 0 {
		return critSwingDefault
	}
	if own {
		d += critFXLead
	}
	return d
}

// critStrike is a creature's special under way: its visual begun, its hit to land.
type critStrike struct {
	npc    *NPC
	gen    uint32
	tmpl   *ClassTemplate
	fight  *templateFight
	target EntityID
	lands  time.Time
}

// critLandSystem lands the specials whose animation is over, in the order they began. Every tick;
// must be called with the lock held.
func (w *World) critLandSystem(now time.Time) {
	if len(w.critStrikes) == 0 {
		return
	}
	// taken off the list first: what a hit sets off may begin another
	all := w.critStrikes
	w.critStrikes = nil
	var due []critStrike
	for _, c := range all {
		if now.Before(c.lands) {
			w.critStrikes = append(w.critStrikes, c)
		} else {
			due = append(due, c)
		}
	}
	for _, c := range due {
		npc := c.npc
		if npc.Dead || npc.Owner != 0 || w.NPCs[npc.ServerID] != npc || npc.spawnGen != c.gen || npc.tmpl != c.tmpl ||
			npc.tfight != c.fight || npc.heldNow(now) || w.mythicHoldsLocked(npc, now) {
			continue
		}
		// an add's is its creature's of its level, at its share (summon.go)
		damage := npc.shared(specialFigure(c.tmpl, npc.figureLevel()))
		w.templateStrikeLandLocked(npc, c.target, now, damage, specialName(c.tmpl), nil)
	}
}

// critSwinging reports the creature's special under way this fight: no round of its begins.
func (n *NPC) critSwinging(now time.Time) bool {
	return n.tfight != nil && !n.tfight.critLands.IsZero() && !now.After(n.tfight.critLands)
}

// nextRoundStart is when the creature's round that begins now started: a round's length on from the
// last one's start, a steady cadence as the reference server's; from now for the first, one after a
// pause, and one its special's animation held back.
func (n *NPC) nextRoundStart(length time.Duration, now time.Time) time.Time {
	next := n.RoundStart.Add(length)
	if n.RoundStart.IsZero() || now.Sub(next) >= length || n.tfight != nil && next.Before(n.tfight.critLands) {
		return now
	}
	return next
}
