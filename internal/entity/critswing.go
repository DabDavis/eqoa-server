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

// critswing.go — a creature's crit hits partway through its animation, after its first two swings.
//
// The special's visual (templateSpecialFX) is a quad: CLIENT plays four swings, each begun as the one
// before it ends, so how long it runs is its body's own: 2.7 s on a man, 6 s on a slow one. Which
// four is the hands' attack types' (attackAction). cmd/modelbake -swings reads each body's actions
// off the disc into <worlds>/swings.txt; a body it has none for (no file, or a body of no attack
// animation) takes critSwingDefault, a man's.
//
// Its hit lands as the second of the four swings ends (critHitSwings), and the other two play on
// after it. So the live game's creatures crit (2026-12-01, the camera player's own damage numbers
// and hit points): a minotaur 1.4 s into its fight (two of its swings: 1.33-1.43 s), an ancient
// gharial about 1.5 s in (1.65 s), an orc siegemaster 2.0 s after his swing began (2.02 s).
//
// So a template's special (templateSpecialHitLocked: a creature's crit on its own clock, critround.go;
// a special by chance; one on its own clock at another NPC) plays its visual when it begins, and what
// is decided then stays decided then: its reach, its target, its clock. Its hit lands critSwing later
// (critLandSystem), on that target, wherever it has stepped. It lands nothing when by then the
// creature is dead, gone, another spawn, a pet or of another template, its fight is over, or a hold
// keeps it from swinging. From its start to its hit it is winding up (critSwinging): no other special
// of the creature's begins, nor a round of its at a player or a pet (critround.go).
//
// A two-hit creature's special with the default visual (twoHitSpecial) lands twoHitSpecialLands
// after it begins, whatever its body, and shows as two single red swings (swingqueue.go).
//
// As they were, at once: a kick on its own clock (kick_every), an enrage's rampage, a were's infection (a cloud, no swings) and a
// player's pet's special.

// critSwingDefault is a man's four bare-handed swings: a body's the server does not know.
const critSwingDefault = 2700 * time.Millisecond

// critHitSwings is how many of the default visual's four swings play before its hit lands, and
// critHitDefault when that is on a body the server does not know (two of a man's four).
const (
	critHitSwings  = 2
	critHitDefault = critSwingDefault * critHitSwings / 4
)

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

// attackTypes is the hands' attack types npc swings with on this body: what it holds, bare-handed
// on a body that holds nothing.
func (b BodySwings) attackTypes(npc *NPC) [2]int {
	types := [2]int{AttackTypeEmptyHand, AttackTypeEmptyHand}
	if b.Holds && npc.PrimaryWeapon != 0 {
		types[0] = int(npc.PrimaryType)
	}
	if b.Holds && npc.SecondaryWeapon != 0 {
		types[1] = int(npc.SecondaryType)
	}
	return types
}

// critSwing is how long after its special's visual fx begins the creature's hit lands, on its body,
// with what it holds (the file's doc): the default visual's after its first critHitSwings swings,
// another's of its own swings as they end. 0 for a visual of no swings known, whose hit comes with
// it.
func critSwing(npc *NPC, fx uint32) time.Duration {
	return critSwings(npc, fx, critHitSwings)
}

// critAnimation is how long the special's visual fx plays on npc's body: the default visual's four
// swings, another's as critSwing. 0 for a visual of no swings known.
func critAnimation(npc *NPC, fx uint32) time.Duration {
	return critSwings(npc, fx, 4)
}

// critSwings is critSwing with the default visual's first n swings.
func critSwings(npc *NPC, fx uint32, n int) time.Duration {
	if d, ok := critFXEnd[fx]; ok {
		return d
	}
	actions, own := critFXSwings[fx]
	if !own && fx != templateSpecialFX {
		return 0
	}
	fallback := critSwingDefault
	if !own {
		fallback = critSwingDefault * time.Duration(n) / 4
	}
	m := bodySwings.Load()
	if m == nil {
		return fallback
	}
	b, ok := (*m)[uint32(npc.ModelID)]
	if !ok {
		return fallback
	}
	if !own {
		types := b.attackTypes(npc)
		// the visual's four, in its order: the first n
		actions = []int{attackAction(types, 1, false), attackAction(types, 0, false),
			attackAction(types, 1, true), attackAction(types, 0, true)}[:n]
	}
	var d time.Duration
	for _, a := range actions {
		d += b.Actions[a]
	}
	if d <= 0 {
		return fallback
	}
	if own {
		d += critFXLead
	}
	return d
}

// twoHitSpecialLands is how long after a two-hit creature's special begins its hit lands
// (twoHitSpecial), on any body.
const twoHitSpecialLands = 2 * time.Second

// twoHitSpecial reports a creature's special of visual fx that lands at twoHitSpecialLands: the
// default visual, on a creature of no owner whose round has two hits and who does not shoot.
func twoHitSpecial(npc *NPC, fx uint32) bool {
	if fx != templateSpecialFX || npc.Owner != 0 || npc.tmpl == nil || npcShoots(npc) {
		return false
	}
	_, _, _, hits := npcRound(npc)
	return len(hits) == 2
}

// critStrike is a creature's special under way: its visual begun, its hit to land; id its own,
// red that it shows as two red swings (swingqueue.go).
type critStrike struct {
	npc    *NPC
	gen    uint32
	tmpl   *ClassTemplate
	fight  *templateFight
	target EntityID
	lands  time.Time
	id     uint64
	red    bool
}

// critLandSystem shows the swings whose time has come (swingQueueSystem), then lands the specials
// whose animation is over, in the order they began. Every tick, once, before the creatures' turns
// (aiSystem), so a round's first hit waiting on a special lands after it in the same tick; must be
// called with the lock held.
func (w *World) critLandSystem(now time.Time) {
	w.swingQueueSystem(now)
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
			npc.tfight != c.fight || npc.gukPaused(now) || npc.heldNow(now) || w.mythicHoldsLocked(npc, now) || npc.skyTwinsHolds() || w.icetombHoldsLocked(npc, now) || !w.templateStrikesLocked(npc, c.target) {
			c.fight.dropCritSwings(c.id) // its red swings with it (swingqueue.go)
			continue
		}
		if c.red {
			w.queueSwingLocked(npc, c.target, 0, redSwingFX, c.lands, now, c.id) // its second red swing, as it lands
		}
		// an add's is its creature's of its level, at its share (summon.go)
		damage := npc.shared(creatureSpecialFigure(c.tmpl, npc.figureLevel()))
		if w.buggupFightingLocked(npc) {
			w.buggupAreaHitLocked(npc, c.target, now, damage)
			continue
		}
		w.templateStrikeLandLocked(npc, c.target, now, damage, specialName(c.tmpl), nil)
	}
}

// critSwinging reports a special of the creature's winding up this fight, from its start to its hit
// (critLands): no other special of its begins, nor a round at a player or a pet (critround.go).
func (n *NPC) critSwinging(now time.Time) bool {
	return n.tfight != nil && now.Before(n.tfight.critLands)
}
