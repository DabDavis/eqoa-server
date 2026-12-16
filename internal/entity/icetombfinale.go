package entity

import (
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A local skip never changes the common release time. The only clock is
// the server's. No timer goroutine or reply from a disconnected player.
const IcetombFinaleDuration = 44 * time.Second

func sendIcetombFinale(s *session.Session, instance uint32) {
	sendGroupMsg(s, protocol.OpcodeCutscene, func(b *buffer.Writer) {
		b.WriteByte(protocol.IcetombFinale)
		b.WriteUint32(instance)
		b.WriteByte(20)
		b.WriteUint32(uint32(IcetombFinaleDuration / time.Millisecond))
	})
}

func (w *World) beginIcetombFinaleLocked(in *dungeonInst, king *NPC, killer *Player) {
	f := in.icetomb
	if f.raid == nil || f.rally != nil || king.DeathTime.IsZero() {
		return
	}
	w.icetombQueenGoneLocked(in)
	now := king.DeathTime
	r := &icetombRally{
		land:      GateSpot{World: 20, X: king.X, Y: king.Y, Z: king.Z, Place: "the Named King's resting place"},
		travelers: map[uint32]bool{}, viewers: map[uint32]bool{}, atBind: map[uint32]EntityID{},
	}
	f.rally = r
	for char := range in.raidPull {
		p := w.playerByCharLocked(char)
		if !in.icetombFighter(p) || p.GroupID != killer.GroupID || (p.GroupID == 0 && p != killer) || w.hcBarredLocked(king, p) {
			continue
		}
		s := w.sessionOfLocked(p)
		if s == nil {
			continue
		}
		if p.World != 20 && (s.WorldLoadUnderway(now, icetombArrivalLimit) || s.StateChannelsHeld()) {
			r.atBind[char] = p.ServerID
			r.travelers[char] = true
		} else if w.icetombBringBackLocked(in, p, s, r) {
			r.travelers[char] = true
		}
		if s.IcetombFinaleReady() {
			r.viewers[char] = true
		}
	}
	if len(r.travelers) == 0 && len(r.viewers) == 0 {
		r.sent = true
		return
	}
	r.settle, r.limit = now, now
	if len(r.travelers) > 0 {
		r.settle = now.Add(time.Second)
		r.limit = now.Add(icetombArrivalLimit)
	}
	f.finaleUntil = r.limit
	if len(r.viewers) > 0 {
		f.finaleUntil = f.finaleUntil.Add(IcetombFinaleDuration)
		w.raidTellLocked(in, "The Named King has fallen. Loot opens for everyone after the scene, even if you skip.")
	}
	w.stepIcetombRallyLocked(in, now)
}

// Preserve DeathTime as the identity of the kill. Compute the extension
// after the final solo/raid decay rule has been selected, before any hooks.
func (w *World) icetombLootTimeLocked(n *NPC) time.Time {
	if !n.IcetombVictory() {
		return time.Time{}
	}
	in, ok := w.icetombBossLocked(n)
	if !ok || in.icetomb.finaleUntil.IsZero() {
		return time.Time{}
	}
	n.corpseHeld = n.corpseEnds(w.corpseDecay).Add(in.icetomb.finaleUntil.Sub(n.DeathTime))
	return in.icetomb.finaleUntil
}
