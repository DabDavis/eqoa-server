package entity

// batcamp.go — the vampires' bat camps (table batcamps, database/batcamps.go;
// jibrish, 2026-12-29: "Build carrier version"; the same day, "it should be a several
// hour grind to get vampire (similar to the other were forms)"). What the live game's
// players and its developers wrote of them in 2008 to 2010:
//
//   - the camps change places: the developers, 2008-11-06, "rotating their spawn
//     locations"; players, 2009-02 and a guide reposted 2010-07, a camp up 40
//     minutes, by day and by night, the next of its order 5 minutes after it goes,
//     in an order that comes round again;
//   - a bat killed is replaced, and one bat alone carries the infection: it "hits
//     slightly harder" (47 where the others hit 37), is not always among the first,
//     and may be any that comes;
//   - its death takes the whole camp away with it, its own corpse too, and infects
//     those of the killer's group whom the quest's giver sent to hunt.
//
// Here: the camps are in chains, each an order of its own with one camp up at a time,
// the chains' turns spread over each other. Whose turn it is is the clock's alone (the
// turns laid end to end from the epoch), so a restart does not start the order again as
// the live game's did; ours restarts often, and the first camps would come up over and
// over. A camp whose carrier died stays gone until its chain's next turn. A bat in a
// fight as its camp's time ends stays until the fight is over, and a carrier among them
// still infects.
//
// How long the carrier takes is by the time hunted, not by the bats killed (ours: no
// source gives it), so a strong group is not done in minutes nor a weak player in days.
// Each bat that comes in place of one killed may be the carrier: its chance is that of
// the time since the camp's last such bat (batRollMost at most: a camp left alone is
// not hunted), and grows with the time hunted since the last carrier, in every camp
// together, so few find it in the first minutes and few hunt all night. On average it
// takes the camp's hunt_minutes. A camp's first bats are never it. A carrier no one
// killed gives its time back.
//
// The bats are copies of a row that need not stand in the world itself
// (spawnonly.go). A keep restart carries the time hunted and which camps are over
// (KeepBats), and none of the bats: a camp still up comes up afresh. The kill says who
// the carrier was (KillCredit.BatCarrier) and the quests do the rest
// (handlers/batcarrier.go).

import (
	"fmt"
	"log"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
)

const (
	// batCampTicks is how often the camps are looked at, in ticks: twice a second
	batCampTicks = 5
	// batCarrierPct is the carrier's melee, in percent of its kind's: 47 to 37
	batCarrierPct = 127
	// batRetry is how long after a camp could not come up it is tried again
	batRetry = time.Minute
	// batRollMost is the most time one bat's coming counts as hunted
	batRollMost = time.Minute
	// batApart is how near another bat one comes up at the least, batDrop how far over or
	// under its camp's place, and batTries how many places are tried
	batApart float32 = 6
	batDrop  float32 = 8
	batTries         = 24
)

// batRoll draws a number in [0, 1) (a test's own).
var batRoll = rand.Float64

// batCamps is the World's bat camps.
type batCamps struct {
	chains []*batChain
	// leaving are the bats of camps gone by, still fighting
	leaving []EntityID
	// hunted is the time hunted since the last carrier came, in minutes
	hunted float64
}

// batChain is one order of camps, one up at a time.
type batChain struct {
	num   int
	camps []database.BatCamp
	// round is all its turns together, and shift how far they are ahead of the clock
	round, shift time.Duration
	// at is the camp up (an index of camps; -1 none), until when, and whether it is over
	// before that: its carrier dead, or a GM's end
	at    int
	until time.Time
	over  bool
	bats  []EntityID
	// carrier is the carrier among them, 0 none: its corpse may be emptied and gone
	// before the camp is next looked at
	carrier EntityID
	// due are when the bats in place of the killed come, and rolled when the last came
	due    []time.Time
	rolled time.Time
	// held is the time hunted that brought the carrier up now, given back if it leaves
	held float64
	// retry is when a camp that could not come up is tried again
	retry time.Time
}

// BatCampStatus is a chain of the camps as it stands, for a GM.
type BatCampStatus struct {
	Chain   int
	Camp    database.BatCamp // the camp up
	Up      bool
	Until   time.Time
	Over    bool // it is over before its time
	Bats    int
	Carrier EntityID         // the carrier among them, 0 none
	Next    database.BatCamp // the camp whose turn is next, and when
	NextAt  time.Time
}

// LoadBatCamps reads table batcamps into the world: at the start and after a GM's
// edit, the camps up then taken away first. It reports how many there are.
func (w *World) LoadBatCamps(db *database.SQLiteDB) (int, error) {
	rows, err := db.BatCamps()
	if err != nil {
		return 0, fmt.Errorf("batcamps: %w", err)
	}
	w.SetBatCamps(rows)
	return len(rows), nil
}

// SetBatCamps is LoadBatCamps from rows already read. A camp over stays over.
func (w *World) SetBatCamps(camps []database.BatCamp) {
	w.mu.Lock()
	defer w.mu.Unlock()
	b := &w.batCamps
	over := b.overs()
	for _, ch := range b.chains {
		w.endBatCampLocked(ch)
	}
	b.chains = nil
	byNum := map[int]*batChain{}
	for _, c := range camps {
		ch := byNum[c.Chain]
		if ch == nil {
			ch = &batChain{num: c.Chain, at: -1}
			byNum[c.Chain] = ch
			b.chains = append(b.chains, ch)
		}
		ch.camps = append(ch.camps, c)
		ch.round += batTurn(c)
	}
	sort.Slice(b.chains, func(i, j int) bool { return b.chains[i].num < b.chains[j].num })
	for i, ch := range b.chains {
		ch.shift = batTurn(ch.camps[0]) * time.Duration(i) / time.Duration(len(b.chains))
	}
	w.batsOverLocked(over)
}

// batTurn is how long a camp's turn is, the wait after it with it.
func batTurn(c database.BatCamp) time.Duration { return minutes(c.UpMinutes) + minutes(c.GapMinutes) }

// turnAt is the camp whose turn it is at now, when it began and ends; up false in the
// wait after it.
func (ch *batChain) turnAt(now time.Time) (i int, from, until time.Time, up bool) {
	in := time.Duration((now.UnixNano() + int64(ch.shift)) % int64(ch.round))
	from = now.Add(-in)
	for i = range ch.camps {
		t := batTurn(ch.camps[i])
		if in < t {
			break
		}
		in -= t
		from = from.Add(t)
	}
	until = from.Add(minutes(ch.camps[i].UpMinutes))
	return i, from, until, now.Before(until)
}

// batCampSystem is the camps' turn (the file's doc). Must be called with the lock held.
func (w *World) batCampSystem(now time.Time) {
	b := &w.batCamps
	if len(b.chains) == 0 && len(b.leaving) == 0 || w.TickCount%batCampTicks != 0 {
		return
	}
	b.leaving = w.batsLeavingLocked(b.leaving)
	locked := content.FeatureLocked(0, content.Vampire)
	for _, ch := range b.chains {
		if ch.at >= 0 && (locked || !now.Before(ch.until)) {
			w.endBatCampLocked(ch)
		}
		if locked {
			continue
		}
		if ch.at < 0 {
			i, _, until, up := ch.turnAt(now)
			if !up || now.Before(ch.retry) {
				continue
			}
			w.startBatCampLocked(ch, i, until, now)
		}
		w.tendBatCampLocked(ch, now)
	}
}

// startBatCampLocked brings the chain's camp i up until its time, in place of any other.
func (w *World) startBatCampLocked(ch *batChain, i int, until, now time.Time) {
	w.endBatCampLocked(ch)
	c := ch.camps[i]
	ch.at, ch.until = i, until
	for n := 0; n < c.Bats; n++ {
		bat := w.spawnBatLocked(ch, c)
		if bat == nil {
			log.Printf("WARNING: Bat camps: no NPC %q to make the camp %q of", c.NPC, c.Name)
			w.endBatCampLocked(ch)
			ch.retry = now.Add(batRetry)
			return
		}
		ch.bats = append(ch.bats, bat.ServerID)
	}
	ch.rolled = now
	log.Printf("Bat camps: %q (%d) comes up at (%.0f, %.0f, %.0f) in world %d", c.Name, c.Ord, c.X, c.Y, c.Z, c.World)
}

// endBatCampLocked takes the chain's camp away: its quiet bats at once, one in a fight,
// or someone's charmed pet, when that is over.
func (w *World) endBatCampLocked(ch *batChain) {
	b := &w.batCamps
	b.leaving = w.batsLeavingLocked(append(b.leaving, ch.bats...))
	b.hunted += ch.held // its carrier, if it had one, was not killed in its time
	ch.at, ch.bats, ch.carrier, ch.due, ch.over, ch.held = -1, nil, 0, nil, false, 0
}

// batsLeavingLocked takes the quiet of ids out of the world and returns the rest. The
// carrier's corpse goes at once; another's lies as any creature's does.
func (w *World) batsLeavingLocked(ids []EntityID) []EntityID {
	var stay []EntityID
	for _, id := range ids {
		n := w.batLocked(id)
		switch {
		case n == nil || n.Dead && !n.batCarrier:
		case n.Dead || n.Owner == 0 && n.Charm == nil && aiQuiet(n):
			w.removeNPCLocked(n)
		default:
			stay = append(stay, id)
		}
	}
	return stay
}

// batLocked is a camp's bat by its id, nil when that is gone (an id may be another
// copy's by now).
func (w *World) batLocked(id EntityID) *NPC {
	if n := w.NPCs[id]; n != nil && n.campBat {
		return n
	}
	return nil
}

// tendBatCampLocked brings the bats in place of the killed, and ends the camp at its
// carrier's death.
func (w *World) tendBatCampLocked(ch *batChain, now time.Time) {
	if ch.at < 0 || ch.over {
		return
	}
	c := ch.camps[ch.at]
	if n := w.batLocked(ch.carrier); ch.carrier != 0 && (n == nil || n.Dead) {
		w.batCarrierDiedLocked(ch, n)
		return
	}
	live := ch.bats[:0:0]
	for _, id := range ch.bats {
		n := w.batLocked(id)
		if n == nil || n.Dead { // its corpse is the corpses' (corpseSystem)
			ch.due = append(ch.due, now.Add(time.Duration(c.RespawnSeconds*float64(time.Second))))
			continue
		}
		live = append(live, id)
	}
	ch.bats = live
	for len(ch.due) > 0 && !now.Before(ch.due[0]) {
		ch.due = ch.due[1:]
		n := w.spawnBatLocked(ch, c)
		if n == nil {
			return // its row is gone: LoadBatCamps's to say
		}
		ch.bats = append(ch.bats, n.ServerID)
		if ch.carrier == 0 && w.rollCarrierLocked(ch, c, now) {
			n.batCarrier, ch.carrier = true, n.ServerID
			log.Printf("Bat camps: the carrier of %q comes, after %.0f minutes hunted", c.Name, ch.held)
		}
	}
}

// rollCarrierLocked is whether the bat that comes now is the carrier (the file's doc).
func (w *World) rollCarrierLocked(ch *batChain, c database.BatCamp, now time.Time) bool {
	b := &w.batCamps
	dt := min(now.Sub(ch.rolled), batRollMost).Minutes()
	ch.rolled = now
	if dt <= 0 {
		return false
	}
	p := batCarrierChance(b.hunted, dt, c.HuntMinutes)
	b.hunted += dt
	if batRoll() >= p {
		return false
	}
	ch.held, b.hunted = b.hunted, 0
	return true
}

// batCarrierChance is the chance the carrier comes in dt minutes more after hunted
// minutes without it, when it takes mean on average: one that grows evenly with the time
// hunted (a Rayleigh wait: a tenth of them under 0.37 of the mean, a tenth over 1.71).
func batCarrierChance(hunted, dt, mean float64) float64 {
	return -math.Expm1(-math.Pi / (4 * mean * mean) * dt * (2*hunted + dt))
}

// batCarrierDiedLocked is the carrier's death: every other bat of its camp gone at
// once, fighting or not, and its corpse (nil: gone already); the camp is over until its chain's next turn.
func (w *World) batCarrierDiedLocked(ch *batChain, carrier *NPC) {
	b := &w.batCamps
	for _, id := range ch.bats {
		n := w.batLocked(id)
		switch {
		case n == nil || n.Dead && n != carrier:
		case n.Owner != 0 || n.Charm != nil:
			b.leaving = append(b.leaving, id)
		default:
			w.removeNPCLocked(n)
		}
	}
	ch.bats, ch.carrier, ch.due, ch.over, ch.held = nil, 0, nil, true, 0
	log.Printf("Bat camps: the carrier of %q is dead: the camp is gone", ch.camps[ch.at].Name)
}

// spawnBatLocked puts one more bat in the camp; nil when the world has no NPC of the
// name.
func (w *World) spawnBatLocked(ch *batChain, c database.BatCamp) *NPC {
	t := w.batRowLocked(c)
	if t == nil {
		return nil
	}
	x, y, z := w.batSpotLocked(ch, c)
	n := w.spawnCopyLocked(t, x, y, z, float32(batRoll()*2*math.Pi), c.World)
	n.campBat = true
	return n
}

// batSpotLocked is where a bat of the camp comes up: a place in its radius that a body
// walks to from the camp's middle (no wall, no fall, no low roof), in nothing placed, on
// dry ground near the middle's height, clear of the other bats. The middle itself where
// none is found.
func (w *World) batSpotLocked(ch *batChain, c database.BatCamp) (x, y, z float32) {
	eg, _ := w.ground.(embedGround)
	man := &NPC{World: c.World, Owner: 1, Size: 1, X: c.X, Y: c.Y, Z: c.Z} // a pet's way over the ground (openspot.go)
	for try := 0; try < batTries; try++ {
		sin, cos := math.Sincos(batRoll() * 2 * math.Pi)
		r := float64(c.Radius) * math.Sqrt(batRoll())
		px, pz := c.X+float32(r*cos), c.Z+float32(r*sin)
		if w.batCrowdedLocked(ch, px, pz) {
			continue
		}
		if w.ground == nil {
			return px, c.Y, pz
		}
		h, _, roofed, ok := w.standLocked(c.World, px, c.Y+batDrop, pz)
		if !ok || roofed || absf(h-c.Y) > batDrop ||
			eg != nil && eg.Embedded(c.World, px, h, pz, mcMiddle, mcClear) ||
			w.waterAtLocked(c.World, px, h+bodyAbove, pz) ||
			!w.legFromLocked(man, c.X, c.Y, c.Z, px, pz, nil, legRoute) {
			continue
		}
		return px, h, pz
	}
	return c.X, c.Y, c.Z
}

// batCrowdedLocked reports another living bat of the camp within batApart of (x, z).
func (w *World) batCrowdedLocked(ch *batChain, x, z float32) bool {
	for _, id := range ch.bats {
		if n := w.batLocked(id); n != nil && !n.Dead && distXZ(n.X, n.Z, x, z) < batApart {
			return true
		}
	}
	return false
}

// batRowLocked is the row a camp's bats are copies of: of those of its NPC's name in the
// body most of them wear, the one nearest its level (0: any), the first by its id.
func (w *World) batRowLocked(c database.BatCamp) *NPC {
	var rows []*NPC
	wear := map[int64]int{}
	w.eachNamedLocked(c.NPC, false, func(n *NPC) {
		if n.Temporary || n.Owner != 0 || n.Charm != nil || !strings.EqualFold(strings.TrimSpace(n.Name), c.NPC) {
			return
		}
		rows = append(rows, n)
		wear[n.ModelID]++
	})
	off := func(n *NPC) int {
		if c.Level <= 0 {
			return 0
		}
		return max(n.Level-c.Level, c.Level-n.Level)
	}
	var best *NPC
	for _, n := range rows {
		if best == nil || wear[n.ModelID] > wear[best.ModelID] ||
			wear[n.ModelID] == wear[best.ModelID] && (off(n) < off(best) || off(n) == off(best) && n.ServerID < best.ServerID) {
			best = n
		}
	}
	return best
}

// BatCampsRun is whether the world has bat camps: a bat's death then infects only as
// the carrier's.
func (w *World) BatCampsRun() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.batCamps.chains) > 0
}

// BatCampPlaces is every camp of every chain, up or not.
func (w *World) BatCampPlaces() []database.BatCamp {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []database.BatCamp
	for _, ch := range w.batCamps.chains {
		out = append(out, ch.camps...)
	}
	return out
}

// BatCamps is every chain of the camps as it stands at now, and the minutes hunted since
// the last carrier.
func (w *World) BatCamps(now time.Time) (out []BatCampStatus, hunted float64) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, ch := range w.batCamps.chains {
		st := BatCampStatus{Chain: ch.num, Up: ch.at >= 0, Until: ch.until, Over: ch.over, Bats: len(ch.bats), Carrier: ch.carrier}
		if st.Up {
			st.Camp = ch.camps[ch.at]
		}
		i, from, _, _ := ch.turnAt(now)
		st.Next, st.NextAt = ch.camps[(i+1)%len(ch.camps)], from.Add(batTurn(ch.camps[i]))
		out = append(out, st)
	}
	return out, w.batCamps.hunted
}

// batCampOf is the chain of the camp of that ord and its index there, nil for none.
func (b *batCamps) batCampOf(ord int) (*batChain, int) {
	for _, ch := range b.chains {
		for i, c := range ch.camps {
			if c.Ord == ord {
				return ch, i
			}
		}
	}
	return nil, 0
}

// StartBatCamp brings up the camp of that ord now, for its whole time, in place of its
// chain's (a GM's); false for none.
func (w *World) StartBatCamp(ord int, now time.Time) (database.BatCamp, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ch, i := w.batCamps.batCampOf(ord)
	if ch == nil {
		return database.BatCamp{}, false
	}
	w.startBatCampLocked(ch, i, now.Add(minutes(ch.camps[i].UpMinutes)), now)
	return ch.camps[i], true
}

// EndBatCamp takes the camp of that ord away until its chain's next turn (a GM's); false
// when it is not up.
func (w *World) EndBatCamp(ord int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	ch, i := w.batCamps.batCampOf(ord)
	if ch == nil || ch.at != i || ch.over {
		return false
	}
	until := ch.until
	w.endBatCampLocked(ch)
	ch.at, ch.until, ch.over = i, until, true
	return true
}

// MakeBatCarrier makes a bat of the camp of that ord its carrier, unless it has one (a
// GM's); 0 when it is not up.
func (w *World) MakeBatCarrier(ord int) EntityID {
	w.mu.Lock()
	defer w.mu.Unlock()
	ch, i := w.batCamps.batCampOf(ord)
	if ch == nil || ch.at != i {
		return 0
	}
	if ch.carrier != 0 {
		return ch.carrier
	}
	for _, id := range ch.bats {
		if n := w.batLocked(id); n != nil && !n.Dead {
			n.batCarrier, ch.carrier = true, id
			return id
		}
	}
	return 0
}

// KeptBats is what a keep restart carries of the camps: the minutes hunted since the last
// carrier, and each camp over before its time (its ord) with when that ends.
type KeptBats struct {
	Hunted float64           `json:"hunted,omitempty"`
	Over   map[int]time.Time `json:"over,omitempty"`
}

// overs is the camps over before their time, by ord.
func (b *batCamps) overs() map[int]time.Time {
	out := map[int]time.Time{}
	for _, ch := range b.chains {
		if ch.at >= 0 && ch.over {
			out[ch.camps[ch.at].Ord] = ch.until
		}
	}
	return out
}

// batsOverLocked has the camps of over be over, any up in their chains gone.
func (w *World) batsOverLocked(over map[int]time.Time) {
	for ord, until := range over {
		if ch, i := w.batCamps.batCampOf(ord); ch != nil {
			w.endBatCampLocked(ch)
			ch.at, ch.until, ch.over = i, until, true
		}
	}
}

// KeepBats is the camps as a keep restart carries them; nil for none.
func (w *World) KeepBats() *KeptBats {
	w.mu.RLock()
	defer w.mu.RUnlock()
	b := &w.batCamps
	if len(b.chains) == 0 {
		return nil
	}
	k := &KeptBats{Hunted: b.hunted, Over: b.overs()}
	for _, ch := range b.chains {
		k.Hunted += ch.held // a carrier up goes with its bats
	}
	return k
}

// RestoreBats gives the camps what a keep restart carried.
func (w *World) RestoreBats(k *KeptBats) {
	if k == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.batCamps.hunted = k.Hunted
	w.batsOverLocked(k.Over)
}
