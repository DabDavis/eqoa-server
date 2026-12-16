package handlers

import (
	"encoding/binary"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The victory movie can run with entrance cameras disabled.
func cutscenesAvailable(w *entity.World) bool {
	return w != nil && (w.HasDungeonIntros() || w.InDungeonWorld(20))
}

func sendCutsceneOffer(w *entity.World, s *session.Session) {
	if !cutscenesAvailable(w) {
		return
	}
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeCutscene))
	queueReliable(s, protocol.OpcodeCutscene, append(b, 0, 1))
}

func registerCutscenes(r *Registry, w *entity.World) {
	r.Register(protocol.OpcodeCutscene, func(s *session.Session, m *protocol.Message) error {
		b := m.Data()
		if !cutscenesAvailable(w) {
			return nil
		}
		if len(b) == 2 && b[0] == 0 && b[1] == 1 {
			first := s.AcceptCutscenes()
			if w.InDungeonWorld(20) {
				offer := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeCutscene))
				queueReliable(s, protocol.OpcodeCutscene, append(offer, protocol.IcetombFinaleCap, 1))
			}
			w.DungeonIntroLogin(s, first, time.Now())
		} else if len(b) == 2 && b[0] == protocol.DungeonAnnounceCap && b[1] == 1 {
			s.AcceptDungeonAnnouncements()
		} else if len(b) == 2 && b[0] == protocol.DungeonSacrificeCap && b[1] == 1 {
			s.AcceptDungeonSacrifice()
		} else if len(b) == 2 && b[0] == protocol.IcetombFinaleCap && b[1] == 1 && w.InDungeonWorld(20) {
			s.AcceptIcetombFinale()
		} else if len(b) == 9 && (b[0] == 2 || b[0] == 4) {
			w.DungeonIntroReply(s, b[0], binary.LittleEndian.Uint32(b[1:]), binary.LittleEndian.Uint32(b[5:]), time.Now())
		}
		return nil
	})
}
