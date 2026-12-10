package entity

import (
	"fmt"
	"time"

	"github.com/eqoa/server/internal/session"
)

const icetombSwordUptime = time.Minute

type icetombSword struct {
	char       uint32
	item       int
	serial     uint64
	owner      *session.Session
	returning  bool
	earned     time.Duration
	lastStrike time.Time
	lastSample time.Time
	lastRound  time.Time
}

func (s *icetombSword) stop() {
	s.lastStrike, s.lastSample, s.lastRound = time.Time{}, time.Time{}, time.Time{}
}

func (r *icetombRaidFight) offersSword(room icetombRoom) bool {
	switch r.stage {
	case icetombShieldWest, icetombBetween, icetombReturnEast:
		return room == icetombWest
	case icetombShieldEast:
		return true
	}
	return false
}

func (f *icetombFight) claimRaidSword(in uint32, room icetombRoom, p *Player, sess *session.Session) (IcetombClaim, string, bool) {
	r := f.raid
	s := &r.swords[room]
	if !r.offersSword(room) || s.returning || s.char != 0 {
		return IcetombClaim{}, "The chest holds no sword you can claim now.", true
	}
	if other, used := r.claimed[p.CharServerID]; used && other != room || r.swords[1-room].char == p.CharServerID {
		return IcetombClaim{}, "Each relic sword needs a different bearer.", true
	}
	f.serial++
	s.serial, s.char, s.owner = f.serial, p.CharServerID, sess
	return IcetombClaim{Item: f.config.Raid.RelicItem, Manual: true, inst: in, char: p.CharServerID, serial: s.serial, room: room}, "", true
}

func (w *World) finishRaidSwordLocked(f *icetombFight, c IcetombClaim, item int) bool {
	r := f.raid
	s := &r.swords[c.room]
	if s.char != c.char || s.serial != c.serial || s.item != 0 {
		return false
	}
	if item <= 0 || !r.offersSword(c.room) {
		w.icetombReleaseSwordLocked(s)
		return false
	}
	s.item = item
	if r.claimed == nil {
		r.claimed = make(map[uint32]icetombRoom)
	}
	r.claimed[c.char] = c.room
	return true
}

func (w *World) icetombReleaseSwordLocked(s *icetombSword) {
	if s.returning {
		return
	}
	s.stop()
	if s.item <= 0 || w.icetombRelicReturn == nil {
		s.char, s.item, s.owner = 0, 0, nil
		return
	}
	s.returning = true
	fn, sess, char, item := w.icetombRelicReturn, s.owner, s.char, s.item
	go func() {
		for range 3 {
			if fn(sess, char, item) {
				w.mu.Lock()
				s.char, s.item, s.owner, s.returning = 0, 0, nil, false
				w.mu.Unlock()
				return
			}
			time.Sleep(time.Second)
		}
		// Keep the reservation on a failed DB return. The next tick can
		// retry, and the normal login/orphan cleanup is also idempotent.
		w.mu.Lock()
		s.returning = false
		w.mu.Unlock()
	}()
}

func (w *World) icetombReleaseSwordsLocked(f *icetombFight) {
	for i := range f.raid.swords {
		w.icetombReleaseSwordLocked(&f.raid.swords[i])
	}
}

func icetombSwordInHand(p *Player, item int) bool {
	return item > 0 && (p.Gear.WeaponItem == item || p.Gear.OffArmed && p.Gear.OffItem == item)
}

func (w *World) icetombRaidStrikeLocked(in *dungeonInst, p *Player, n *NPC, now time.Time) {
	r := in.icetomb.raid
	if !r.shielded() || p.Instance != in.id || p.World != n.World || p.visitsRaid(in.id) ||
		p.IsDead() || rangedSwing(p) || p.Swing.Potion != 0 || !p.AutoAttack {
		return
	}
	item := p.Gear.WeaponItem
	if p.Gear.OffArmed && p.RoundHits%2 == 0 {
		item = p.Gear.OffItem
	}
	for i := range r.swords {
		s := &r.swords[i]
		if item == 0 || item != s.item || s.returning || s.char != p.CharServerID ||
			s.owner != w.findSessionByEntityIDLocked(p.ServerID) || s.lastRound == p.RoundStart {
			continue
		}
		s.lastRound, s.lastStrike = p.RoundStart, now
	}
}

func (w *World) icetombUpdateSwordsLocked(in *dungeonInst, b *NPC, living []*Player, now time.Time) {
	r := in.icetomb.raid
	required := int(icetombRooms)
	if r.stage == icetombShieldWest {
		required = 1
	}
	ready := 0
	for i := range r.swords {
		s := &r.swords[i]
		var p *Player
		if s.char != 0 && !s.returning {
			for _, member := range living {
				if member.CharServerID == s.char && w.findSessionByEntityIDLocked(member.ServerID) == s.owner {
					p = member
					break
				}
			}
		}
		if p == nil {
			w.icetombReleaseSwordLocked(s)
			continue
		}
		if !r.shielded() || !icetombSwordInHand(p, s.item) || p.AttackTarget != b.ServerID || !p.AutoAttack ||
			rangedSwing(p) || p.Swing.Potion != 0 || s.lastStrike.IsZero() ||
			now.Sub(s.lastStrike) > p.Swing.Delay+250*time.Millisecond || !inReach(p, b) ||
			w.apartLocked(p, b) || !w.seesCreatureLocked(p, b) {
			s.stop()
			continue
		}
		before := s.earned
		if dt := now.Sub(s.lastSample); !s.lastSample.IsZero() && dt > 0 && dt <= 300*time.Millisecond {
			s.earned = min(icetombSwordUptime, s.earned+dt)
		}
		s.lastSample = now
		if s.earned/(10*time.Second) > before/(10*time.Second) && s.owner != nil {
			w.sendColoredLocked(s.owner, fmt.Sprintf("Your relic has cracked the ice for %d of %d seconds.",
				int(s.earned.Seconds()), int(icetombSwordUptime.Seconds())), dungeonColour)
		}
		if i < required && s.earned >= icetombSwordUptime {
			ready++
		}
	}
	if r.shielded() && ready == required {
		if r.stage == icetombShieldWest {
			r.swords[icetombWest].earned = 0
		}
		w.icetombShieldBreakLocked(in, b, now)
	}
}
