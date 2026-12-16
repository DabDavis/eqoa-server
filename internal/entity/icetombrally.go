package entity

import (
	"maps"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/session"
)

// A bounded wait for the normal respawn dump and zone transfer. Never let
// one disconnected or slow client control the other players' loot.
const icetombArrivalLimit = 10 * time.Second

type icetombRally struct {
	land          GateSpot
	travelers     map[uint32]bool
	atBind        map[uint32]EntityID // still finishing a previous transfer at victory
	viewers       map[uint32]bool
	settle, limit time.Time
	sent          bool
	released      atomic.Pointer[time.Time] // read by the loot worker without the World lock
}

// Loot waits for the earlier of the actual release and the hard limit.
// Late packets, skips and repeat clicks cannot move this time.
func (k KillCredit) LootPending(now time.Time) bool {
	if k.LootAfter.IsZero() || !now.Before(k.LootAfter) {
		return false
	}
	if k.rally != nil {
		if release := k.rally.released.Load(); release != nil {
			return now.Before(*release)
		}
	}
	return true
}

func (w *World) icetombQueenGoneLocked(in *dungeonInst) {
	const key = "the red queen"
	id := in.scenery[key]
	if id != 0 {
		w.icetombDropLocked(in, id)
		// A keep snapshot may still own the original map.
		in.scenery = maps.Clone(in.scenery)
		delete(in.scenery, key)
	}
	if r := in.icetomb.raid; r != nil {
		r.queen = 0
	}
}

// The King temporarily has no hate while marching or fighting the Queen.
// Record a real player death in this pull independently of the hate lists.
func (w *World) noteIcetombFallLocked(p *Player) {
	if p.World != 20 || p.Instance == 0 || p.Fallen {
		return
	}
	in := w.dungeons.insts[p.Instance]
	if in == nil || in.icetomb == nil || in.icetomb.raid == nil || in.icetomb.done ||
		!in.raidPull[p.CharServerID] || p.visitsRaid(in.id) {
		return
	}
	if in.icetomb.casualties == nil {
		in.icetomb.casualties = map[uint32]uint32{}
	}
	in.icetomb.casualties[p.CharServerID] = p.GroupID
}

// A member at bind can still hold a normal death mark. Check this before
// the ordinary range/mark rules, even if the group occupies several copies.
func (in *dungeonInst) icetombParticipant(p *Player) bool {
	return in != nil && p != nil && !p.Fallen && !p.visitsRaid(in.id) &&
		in.raidPull[p.CharServerID] && in.removed[p.CharServerID].IsZero() &&
		(p.World != 20 || p.Instance == in.id)
}

// Transport from outside also requires a release in this pull.
func (in *dungeonInst) icetombFighter(p *Player) bool {
	if !in.icetombParticipant(p) {
		return false
	}
	if p.World == 20 {
		return p.Instance == in.id
	}
	group, ok := in.icetomb.casualties[p.CharServerID]
	return ok && group == p.GroupID && p.Instance == 0 && p.raidEntry == 0 && !in.left[p.CharServerID] &&
		!p.IsDead() && !p.respawnPending() && p.Rez.Placed && p.Rez.World == 20 && p.Rez.Instance == in.id
}

// Add distant fighters and released casualties to the normal single
// membership pass. Do not create an additional loot table or award.
func (w *World) icetombSharesLocked(in *dungeonInst, killer *Player, fallen map[EntityID]uint32) map[EntityID]uint32 {
	g := w.groups[killer.GroupID]
	if g == nil {
		return fallen
	}
	if fallen == nil {
		fallen = map[EntityID]uint32{}
	}
	for _, id := range g.Members {
		p := w.Players[id]
		if in.icetombFighter(p) && p.GroupID == g.ID {
			fallen[id] = g.ID
		}
	}
	return fallen
}

// Reuse the same gate and seat reservation as a return from death. Players
// within reach are already in place. Keep living characters' HP and power.
func (w *World) icetombBringBackLocked(in *dungeonInst, p *Player, s *session.Session, r *icetombRally) bool {
	if p.respawnPending() {
		p.icetombRespawn = in.id
		return true
	}
	if p.IsDead() || w.travelDueLocked(p) {
		return false
	}
	if p.World == 20 {
		dx, dy, dz := p.X-r.land.X, p.Y-r.land.Y, p.Z-r.land.Z
		if dx*dx+dy*dy+dz*dz <= 9 {
			return false
		}
	} else if !w.reserveRaidReturnLocked(s, p, 20, in.id) {
		return false
	}
	// Land on the King's verified footing. A ring offset can fall through
	// the basement stairs or put a winner above the corpse.
	w.gates.due = append(w.gates.due, GateTravel{Sess: s, P: p, Spell: "Icetomb victory", To: r.land, RaidEntry: p.raidEntry})
	return true
}

func (w *World) icetombVictoryRespawnLocked(p *Player) *icetombRally {
	if p.icetombRespawn == 0 || p.Instance != p.icetombRespawn || p.World != 20 || p.Fallen {
		return nil
	}
	in := w.dungeons.insts[p.Instance]
	if in == nil || in.icetomb == nil || in.icetomb.rally == nil || !in.icetomb.rally.travelers[p.CharServerID] {
		return nil
	}
	return in.icetomb.rally
}

func (w *World) stepIcetombRallyLocked(in *dungeonInst, now time.Time) {
	f := in.icetomb
	r := f.rally
	if r == nil || r.sent || now.Before(r.settle) {
		return
	}
	if now.Add(250 * time.Millisecond).Before(r.limit) {
		// A fresh release can still be loading the bind world. Wait for
		// that transfer to finish before sending another teleport. Process
		// every arrival independently within the original shared deadline.
		for char, id := range r.atBind {
			p := w.Players[id]
			if in.icetombFighter(p) && p.CharServerID == char && p.World != 20 {
				if s := w.sessionOfLocked(p); s != nil {
					if s.WorldLoadUnderway(now, icetombArrivalLimit) || s.StateChannelsHeld() {
						continue
					}
					w.icetombBringBackLocked(in, p, s, r)
				}
			}
			delete(r.atBind, char)
		}
		for char := range r.travelers {
			p := w.playerByCharLocked(char)
			if p == nil {
				continue
			}
			s := w.sessionOfLocked(p)
			if s != nil && (p.respawnPending() || p.icetombRespawn != 0 || p.raidEntry != 0 || w.travelDueLocked(p) || s.WorldLoadUnderway(now, icetombArrivalLimit) || s.StateChannelsHeld()) {
				return
			}
		}
	}
	r.sent = true
	// Don't begin a new film on a stalled tick past the hard deadline.
	if now.After(r.limit) {
		return
	}
	shown := false
	for char := range r.viewers {
		p := w.playerByCharLocked(char)
		if p == nil || p.World != 20 || p.Instance != in.id || p.Fallen || p.visitsRaid(in.id) {
			continue
		}
		if s := w.sessionOfLocked(p); s != nil && s.IcetombFinaleReady() &&
			!s.StateChannelsHeld() && !s.WorldLoadUnderway(now, icetombArrivalLimit) {
			sendIcetombFinale(s, in.id)
			shown = true
		}
	}
	end := now
	if shown {
		end = now.Add(IcetombFinaleDuration)
	}
	f.finaleUntil = end
	r.released.Store(&end)
}
