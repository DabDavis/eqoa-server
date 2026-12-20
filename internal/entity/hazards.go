package entity

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
)

// hazards.go — places that hurt a player standing in them (table hazards, database/hazards.go; the
// GM a player's petition 1937, 2026-11-13: "spikey vines in toxxulia cave should damage player for
// 1000 dmg when walking through them. player must navigate around vines").
//
// An area is a capsule a row gives (database.HazardHolds: its feet within radius across of a
// segment, and from below under its height to above over it). hazardSystem looks at every living
// player twice a second: one standing in an area is hit for its damage at once, and again every
// every_ms while it stays in one (a player's clock, Player.hazardNext, so walking from one vine into
// the next does not hit twice in the time), told its words in red with the figure on it (0x00DB, as
// a drowning's), dying of it as of a drowning. Not hit: the dead, a GM flying (#fly), a session
// loading a world. The Toxxulia cave's vines are tools/seed_hazards.py's rows, read off the disc's
// zone actors (cmd/hazardscan).
//
// An on_move area (a GM's petition 1960, the thorns: "500 damage on a 6 second cool down
// per individual player. If 5 people walk into the thorn, all of them should take 500 damage and if
// they remain in it for 6 seconds THEN MOVE they take 500 again. However if they stay still it
// should not continuously damage them") hits a player at once on stepping in, and after every_ms
// again only once it has moved hazardStillReach from where the last hit took it. A GM places one
// with /hazard (handlers/gmhazard.go).

// hazardEvery is how often, in ticks, hazardSystem looks (0.5 s); hazardStillReach how far a
// player in an on_move area must be from its last hit's spot to be hit again.
const (
	hazardEvery      = 5
	hazardStillReach = 0.5
)

// hazardState is the hazards by the world they lie in.
type hazardState struct {
	byWorld map[uint8][]database.Hazard
	n       int
}

// SetHazards sets the hazards (table hazards).
func (w *World) SetHazards(hs []database.Hazard) {
	by := make(map[uint8][]database.Hazard)
	for _, h := range hs {
		by[h.World] = append(by[h.World], h)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hazards = hazardState{byWorld: by, n: len(hs)}
}

// LoadHazards reads table hazards into the world: at the start and after a GM's edit. Call it
// without the database held. A row the game cannot use is logged and left out. It reports how many
// it read.
func (w *World) LoadHazards(db *database.SQLiteDB) (int, error) {
	hs, bad, err := db.Hazards()
	if err != nil {
		return 0, fmt.Errorf("hazards: %w", err)
	}
	for _, b := range bad {
		log.Printf("WARNING: hazards %s: left out", b)
	}
	w.SetHazards(hs)
	return len(hs), nil
}

// HazardsSummary says what the hazards are, for the log at the start.
func (w *World) HazardsSummary() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var nums []int
	for wn := range w.hazards.byWorld {
		nums = append(nums, int(wn))
	}
	if len(nums) == 0 {
		return "hazards: none in table hazards"
	}
	sort.Ints(nums)
	worlds := make([]string, len(nums))
	for i, wn := range nums {
		worlds[i] = fmt.Sprintf("world %d: %d", wn, len(w.hazards.byWorld[uint8(wn)]))
	}
	return fmt.Sprintf("hazards: %d in table hazards (%s)", w.hazards.n, strings.Join(worlds, ", "))
}

// hazardAtLocked is the area holding feet at (x, y, z) in world, the one of most damage when
// several do; nil for none. Must be called with the lock held.
func (w *World) hazardAtLocked(world uint8, x, y, z float32) *database.Hazard {
	var best *database.Hazard
	for i := range w.hazards.byWorld[world] {
		h := &w.hazards.byWorld[world][i]
		if (best == nil || h.Damage > best.Damage) && database.HazardHolds(*h, x, y, z) {
			best = h
		}
	}
	return best
}

// hazardClear is how far past a hazard's edge outOfHazardsLocked sets a place down.
const hazardClear float32 = 3

// outOfHazardsLocked is (x, z) moved out of every hazard holding feet at (x, y, z) in world,
// straight away from the nearest point of its line to hazardClear past its edge; (x, z) when
// none does. A rez's or a town board's way back leads to where its player died (resurrect.go),
// and one that died in a hazard was set down in it again and struck before it could move: Live
// petition 6274, 2026-12-20, two deaths on the Snow isle's pond ice, and another player's six.
// Must be called with the lock held.
func (w *World) outOfHazardsLocked(world uint8, x, y, z float32) (float32, float32) {
	for range 8 { // overlapping areas: each step can land in the next
		h := w.hazardAtLocked(world, x, y, z)
		if h == nil {
			break
		}
		sx, sz := h.X2-h.X1, h.Z2-h.Z1
		t := float32(0)
		if l := sx*sx + sz*sz; l > 0 {
			t = min(max(((x-h.X1)*sx+(z-h.Z1)*sz)/l, 0), 1)
		}
		px, pz := h.X1+t*sx, h.Z1+t*sz
		dx, dz := x-px, z-pz
		d := float32(math.Sqrt(float64(dx*dx + dz*dz)))
		if d < 0.01 { // on the line itself: off to one side of it
			dx, dz, d = -sz, sx, float32(math.Sqrt(float64(sx*sx+sz*sz)))
			if d < 0.01 {
				dx, dz, d = 1, 0, 1
			}
		}
		r := h.RadiusOr() + hazardClear
		x, z = px+dx/d*r, pz+dz/d*r
	}
	return x, z
}

// hazardWords is what a hit by h tells its player.
func hazardWords(h *database.Hazard, n int) string {
	if strings.Contains(h.Words, "%d") {
		return fmt.Sprintf(h.Words, n)
	}
	if h.Words != "" {
		return h.Words
	}
	name := h.Name
	if name == "" {
		name = "Something here"
	}
	return fmt.Sprintf("%s hurts you for %d.", name, n)
}

// orName is a hazard's name, or what its lines call one with none.
func orName(n string) string {
	if n == "" {
		return "Something here"
	}
	return n
}

// hazardStrike is a player's warnings of a hazard of strikes: how many, the last when.
type hazardStrike struct {
	n    int
	last time.Time
}

// hazardStrikeLocked counts a warning of h for p (one forgotten HazardStrikesForget after the
// last), and reports whether it is the strike that hits: its count then begins again. Must be
// called with the lock held.
func (p *Player) hazardStrikeLocked(h *database.Hazard, now time.Time) bool {
	if p.hazardStrikes == nil {
		p.hazardStrikes = map[int64]hazardStrike{}
	}
	st := p.hazardStrikes[h.ID]
	if !st.last.IsZero() && now.Sub(st.last) > database.HazardStrikesForget*time.Second {
		st = hazardStrike{}
	}
	st.n++
	st.last = now
	if st.n >= h.Strikes {
		delete(p.hazardStrikes, h.ID)
		return true
	}
	p.hazardStrikes[h.ID] = st
	return false
}

// hazardSystem hits each living player standing in an area (the file's doc). Must be called with
// the lock held.
func (w *World) hazardSystem(now time.Time) {
	if w.TickCount%hazardEvery != 0 || w.hazards.n == 0 {
		return
	}
	for _, p := range w.Players {
		if len(w.hazards.byWorld[p.World]) == 0 || p.HP <= 0 || p.respawnPending() || p.justRose(now) || p.flyingNow(now) || now.Before(p.hazardNext) {
			continue
		}
		h := w.hazardAtLocked(p.World, p.X, p.Y, p.Z)
		if h == nil {
			p.hazardHit = false // out of every area: the next step in is a hit
			continue
		}
		if h.OnMove && p.hazardHit && distXZ(p.X, p.Z, p.hazardX, p.hazardZ) < hazardStillReach {
			continue // standing still where the last hit took it (petition 1960)
		}
		sess := w.findSessionByEntityIDLocked(p.ServerID)
		if sess != nil && sess.StateChannelsHeld() {
			continue // loading a world
		}
		p.hazardNext = now.Add(time.Duration(h.EveryOr()) * time.Millisecond)
		p.hazardX, p.hazardZ, p.hazardHit = p.X, p.Z, true
		if h.Strikes > 0 && !p.hazardStrikeLocked(h, now) {
			if sess != nil {
				w.sendColoredLocked(sess, hazardWords(h, p.hazardStrikes[h.ID].n), castRefusalRGB)
			}
			log.Printf("Hazard: %s warned by %d %q (%d of %d)", p.Name, h.ID, h.Name, p.hazardStrikes[h.ID].n, h.Strikes)
			continue
		}
		n := min(h.Damage, p.HP)
		p.HP -= n
		p.StatsDirty = true
		log.Printf("Hazard: %s in %d %q at (%.1f, %.1f, %.1f) world=%d takes %d (HP %d/%d)",
			p.Name, h.ID, h.Name, p.X, p.Y, p.Z, p.World, n, p.HP, p.MaxHPNow())
		if sess != nil {
			me := sess.PlayerObjectID()
			w.sendDamageIndication(sess, me, -n, me, 0)
			line := hazardWords(h, n)
			if h.Strikes > 0 { // its words were the warnings'
				line = fmt.Sprintf("%s gives way under you!", orName(h.Name))
			}
			w.sendColoredLocked(sess, line, castRefusalRGB)
		}
		if p.HP <= 0 {
			p.setDeathCause(CauseHazard, orName(h.Name)) // hardcore.go
			w.playerDiedLocked(sess, p, now)
		}
	}
}
