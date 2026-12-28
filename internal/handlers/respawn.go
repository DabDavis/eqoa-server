package handlers

import (
	"log"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// respawnPlayer is the World's respawn hook (entity/respawn.go): a player who
// died PlayerRespawnDelay ago is put at its home (homeOf: its bind point, else
// where every login starts), its HP and Power restored (PlaceRisen), and sent a
// MemoryDump. It runs beside the tick on the game server (entity/beside.go).
//
// The dump, not a 0x00B2 teleport, because it is the only thing that ends a
// death on the client: CLIENT clears its dead flag (m_pC1B0) in Msg000D and
// nowhere a teleport reaches, so a PS2 that was only warped would stay black
// and deaf to its pad. The reference server respawns the same way (pcaps/breath_capture.pcap:
// the stat channel with HP back at its maximum, then the dump at the bind
// point). The dump goes alone, without the Camera1 and Time a login sends
// before it, and the client answers it with 0x0014 as it answers a login's.
func (h *CharacterHandler) respawnPlayer(sess *session.Session, p *entity.Player) {
	gw := h.gameWorld
	if gw == nil || sess == nil || p == nil {
		return
	}
	snap, ok := gw.PlayerSnapshot(p.ServerID)
	if !ok {
		return
	}
	x, y, z, world := snap.X, snap.Y, snap.Z, snap.World
	where := "where it died"
	if at, facing, arena := gw.CTFRespawnSpot(p.ServerID); arena {
		// the arena's (entity/ctf.go): its team's camp, or beside the herald once its match is over
		at = gw.GateRingSpot(at, ctfRing(p.ServerID))
		placed, worldChanged, ok := gw.PlaceRisen(p.ServerID, at.X, at.Y, at.Z, at.World, &facing)
		if !ok {
			return
		}
		if worldChanged {
			beginWorldLoad(sess, true)
		}
		gw.SyncSelfChannels(sess)
		h.queueMemoryDump(sess, &placed)
		n := gw.SendLockouts(sess, time.Now())
		log.Printf("Respawn: '%s' at %s (%.1f, %.1f, %.1f) world=%d (world changed: %v), %d/%d HP, %d lockouts told",
			placed.Name, at.Place, placed.X, placed.Y, placed.Z, placed.World, worldChanged, placed.HP, placed.MaxHP, n)
		return
	}
	var facing *float32 // nil: its own
	if at, faces, ok := gw.TakeIcetombRespawn(p.ServerID); ok {
		x, y, z, world, where = at.X, at.Y, at.Z, at.World, at.Place
		facing = &faces
	} else if hx, hy, hz, hw, via, found := homeOf(gw, sess, p.ServerID); !found {
		log.Printf("Respawn: no home for '%s'; it respawns where it died", snap.Name)
	} else {
		x, y, z, world, where = hx, hy, hz, hw, via
	}

	placed, worldChanged, ok := gw.PlaceRisen(p.ServerID, x, y, z, world, facing)
	if !ok {
		return
	}
	// Another world is loaded as a warp's is: the old world's entities go and
	// the state channels wait for the load (released by the client's 0x0014
	// here, HandleCharacterInWorld, or its first 0x40 or 0x0049).
	if worldChanged {
		beginWorldLoad(sess, true)
	}
	gw.SyncSelfChannels(sess)
	h.queueMemoryDump(sess, &placed)
	// the dump shows every ability ready: those still locked out told again
	// (petition 1312)
	n := gw.SendLockouts(sess, time.Now())
	Quests().AfterRespawn(sess, p) // a quest's price paid: what it does next (questdeath.go)

	log.Printf("Respawn: '%s' at %s (%.1f, %.1f, %.1f) world=%d (world changed: %v), %d/%d HP, %d lockouts told",
		placed.Name, where, placed.X, placed.Y, placed.Z, placed.World, worldChanged, placed.HP, placed.MaxHP, n)
}

// answerRezChoice is a 0x0035 to a self rez's question box (entity's
// TakeRezChoice; jibrish, 2026-12-07: "Offer way back OR stay, paladins
// choice"): "Go back to where I died" travels its caster there as a town
// board's way back does (boardinvis.go), its share given; "Stay here" gives
// the share alone. A box CLIENT closed as it came (a menu up) is sent again
// after portalAskAgain, as a Call of the Hero's is, while it still waits.
func (h *InteractHandler) answerRezChoice(sess *session.Session, p *entity.Player, box uint32, option byte) {
	gw := h.gameWorld
	world, x, y, z, did := gw.TakeRezChoice(sess, box, option, time.Now())
	switch did {
	case entity.RezChoseBack:
		h.travel(sess, p, entity.CoachDest{Name: "where it died", World: world, X: x, Y: y, Z: z, Facing: p.Facing})
	case entity.RezChoiceMenuUp:
		time.AfterFunc(portalAskAgain, func() { gw.ReshowRezChoice(sess, box, time.Now()) })
	}
}

// handleRezAnswer is 0x00D4, the client's answer to CLIENT's resurrect prompt
// (Msg00D3 with 1; its Yes SendD4On, its No SendD4Off): a Yes to a rez's
// offer in its time gives its share off the debt and brings the player where
// the offer said, back to where it died or beside its caster (entity's
// TakeRezReturn: back to life there first when it lies dead), sent there as
// a respawn is (a MemoryDump: the one thing that ends a death on the client).
// A No keeps the chance for a later rez. Petition 1051; jibrish, 2026-12-07.
func (h *CharacterHandler) handleRezAnswer(sess *session.Session, msg *protocol.Message) error {
	gw := h.gameWorld
	data := msg.Data()
	if gw == nil || len(data) < 1 {
		return nil
	}
	world, x, y, z, ok := gw.TakeRezReturn(sess, data[0] == 1, time.Now())
	if !ok {
		return nil
	}
	p := gw.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	x, y, z = gw.OpenLanding(p.ServerID, world, x, y, z) // beside whoever stands there (entity/openspot.go)
	placed, worldChanged, ok := gw.PlaceRespawn(p.ServerID, x, y, z, world)
	if !ok {
		return nil
	}
	if worldChanged {
		beginWorldLoad(sess, true)
	}
	gw.SyncSelfChannels(sess)
	h.queueMemoryDump(sess, &placed)
	gw.ArmDungeonIntro(sess)
	n := gw.SendLockouts(sess, time.Now()) // as a respawn's (petition 1312)
	Quests().AfterRespawn(sess, p)
	log.Printf("Rez: '%s' back where it died (%.1f, %.1f, %.1f) world=%d, %d/%d HP, %d lockouts told", placed.Name, placed.X, placed.Y, placed.Z,
		placed.World, placed.HP, placed.MaxHP, n)
	return nil
}
