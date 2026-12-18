package entity

import (
	"fmt"
	"time"

	"github.com/eqoa/server/internal/session"
)

const icetombRelicDamagePerSecond = 50

func (r *icetombRaidFight) shieldHP() int {
	// One bearer on the west, two on the east. The discrete swing times
	// put the shatters near 37s and 75s respectively.
	if r.stage == icetombShieldWest {
		return 1925
	}
	return 7625
}

func icetombRelicMindDamage(kind, hitsPerRound int) int {
	return int(SwingDelay(kind)*icetombRelicDamagePerSecond/time.Second) / hitsPerRound
}

type icetombSword struct {
	char      uint32
	item      int
	serial    uint64
	owner     *session.Session
	returning bool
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
	// Older keeps can have several past bearers for one room. Use a
	// consistent bearer when resuming one of those tests.
	var bearer uint32
	for char, claimedRoom := range r.claimed {
		if claimedRoom == room && (bearer == 0 || char < bearer) {
			bearer = char
		}
	}
	if bearer != 0 && bearer != p.CharServerID {
		return IcetombClaim{}, "Another player has already claimed this test's relic.", true
	}
	f.serial++
	s.serial, s.char, s.owner = f.serial, p.CharServerID, sess
	return IcetombClaim{Item: f.config.Raid.RelicItem, Raid: true, inst: in, char: p.CharServerID, serial: s.serial, room: room}, "", true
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

func (w *World) icetombLeaveRaidLocked(in *dungeonInst, p *Player) {
	if in == nil || in.icetomb == nil || in.icetomb.raid == nil {
		return
	}
	for i := range in.icetomb.raid.swords {
		s := &in.icetomb.raid.swords[i]
		if s.char == p.CharServerID {
			w.icetombReleaseSwordLocked(s)
		}
	}
}

func (w *World) icetombRaidStrikeLocked(in *dungeonInst, p *Player, block *NPC, hit int, now time.Time) {
	f, r := in.icetomb, in.icetomb.raid
	if p.Instance != in.id || p.World != block.World || p.visitsRaid(in.id) ||
		p.IsDead() || !p.Gear.WeaponTwoHanded || rangedSwing(p) || p.Swing.Potion != 0 {
		return
	}
	item := p.Gear.WeaponItem
	bearer := w.findSessionByEntityIDLocked(p.ServerID)
	for i := range r.swords {
		s := &r.swords[i]
		if !r.offersSword(icetombRoom(i)) || item <= 0 || item != s.item || s.returning ||
			s.char != p.CharServerID || bearer == nil || s.owner != bearer {
			continue
		}
		// The claimed weapon's proc is specific to this block and always lands.
		// Faster attack rounds do less damage per hit so classes shatter it
		// at nearly the same time without changing their attack animations.
		damage := min(block.HP, hit)
		block.HP -= damage
		if id := w.objectIDForEntityLocked(bearer, block.ServerID); id != 0 {
			w.sendDamageIndication(bearer, bearer.PlayerObjectID(), -damage, id, numberProc)
		} else {
			w.dpsUntoldLocked(p, block.ServerID, -damage, numberProc) // the meter's all the same (dpsmeter.go)
		}
		w.sendColoredLocked(bearer, fmt.Sprintf("Your relic deals %d mind damage to the Ice Block (%d/%d HP left).",
			damage, block.HP, block.MaxHP), dungeonColour)
		if block.HP <= 0 {
			w.icetombShieldBreakLocked(in, w.NPCs[f.boss], now)
		}
		return
	}
}

func (w *World) icetombUpdateSwordsLocked(f *icetombFight, living []*Player) {
	for i := range f.raid.swords {
		s := &f.raid.swords[i]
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
		}
	}
}
