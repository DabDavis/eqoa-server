package entity

import "time"

// questface.go — whether a character's quest sets can have changed, as far as
// the World knows: where it stands and what its standings hang on, in one look
// under one lock. The quests ask it of everybody every second in place of the
// standings themselves (Standings: some 37 a character, each its start or its
// own, shifted by an illusion and a disguise), which they read when it moved.

// QuestFace is where a player stands and a number that changes whenever one of
// the standings asked of may have.
type QuestFace struct {
	World     uint8
	X, Z      float32
	Standings uint64
}

// QuestFace is the player's, for the factions named: false for one not alive
// in the world (PlayerPlace's false). Standings covers all that standingLocked
// reads: the player's own with each faction, the table of the starts and what
// picks its row, a race illusion's race, a disguise.
func (w *World) QuestFace(p *Player, factions []string) (QuestFace, bool) {
	if p == nil {
		return QuestFace{}, false
	}
	defer w.lockForStandings()()
	if cur, found := w.Players[p.ServerID]; !found || cur != p || p.IsDead() {
		return QuestFace{}, false
	}
	h := uint64(14695981039346656037)
	mix := func(v uint64) {
		h = (h ^ v) * 1099511628211
		h ^= h >> 29
	}
	mix(w.factions.gen)
	mix(uint64(p.Race)<<32 | uint64(p.Class)<<16 | uint64(uint16(p.HumType)))
	if race, ok := w.factionRaceLocked(p); ok {
		mix(1<<40 | uint64(uint32(race)))
	}
	if w.disguisedLocked(p, time.Now()) {
		mix(1 << 41)
	}
	for i, f := range factions {
		if v, ok := p.Factions[f]; ok {
			mix(uint64(i+1)<<32 | uint64(uint32(v)))
		}
	}
	return QuestFace{World: p.World, X: p.X, Z: p.Z, Standings: h}, true
}
