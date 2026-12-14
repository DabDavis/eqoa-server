package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// Heirloom petition 4578: an enchanter's charmed creature fought the duel,
// but its opponent could not auto-attack it: a charmed creature keeps its
// npc flags' 0x80 (byte 146), which the disc's ToggleAutoAttack and
// vanilla's attack_press refuse. To the opponent, live window or not, the
// duel's pet comes without it; its owner and a bystander still see it, and
// the duel over, so does the opponent.
func TestDuelCharmedPetIsAttackableByTheOpponent(t *testing.T) {
	for _, live := range []bool{false, true} {
		d := newDuelists(t)
		d.b.DuelWindow = live
		d.start(t)
		pet := &NPC{ServerID: 4004, Name: "Graumord citizen", Level: 53, HP: 400, MaxHP: 400, Owner: d.a.ServerID, X: 101, Y: 10, Z: 101, Charm: &charmHold{}}
		d.w.NPCs[pet.ServerID] = pet
		if d.w.pets == nil {
			d.w.pets = make(map[EntityID]*petState)
		}
		d.w.pets[d.a.ServerID] = &petState{owner: d.a, npc: pet, stance: petPassive, last: d.at(time.Second)}
		view := func() (opp, owner, other byte) {
			d.w.mu.Lock()
			defer d.w.mu.Unlock()
			for _, s := range []struct {
				sess *session.Session
				out  *byte
			}{{d.sb, &opp}, {d.sa, &owner}, {d.sc, &other}} {
				buf := make([]byte, EntityStateSize)
				buf[146] = 0x81
				d.w.duelViewPetLocked(s.sess, pet, buf)
				*s.out = buf[146]
			}
			return
		}
		opp, owner, other := view()
		if opp&0x80 != 0 {
			t.Errorf("live window %v: the opponent sees the charmed pet with the NPC bit (%#x): no auto-attack", live, opp)
		}
		if owner&0x80 == 0 || other&0x80 == 0 {
			t.Errorf("live window %v: the owner (%#x) or a bystander (%#x) lost the NPC bit", live, owner, other)
		}
		// the control: the duel over, the opponent sees it as before
		d.w.mu.Lock()
		d.w.endDuelLocked(d.w.duels.of[d.a.ServerID], 0, duelDraw, d.at(10*time.Second))
		d.w.mu.Unlock()
		if opp, _, _ = view(); opp&0x80 == 0 {
			t.Errorf("live window %v: after the duel the opponent still sees no NPC bit (%#x)", live, opp)
		}
	}
}
