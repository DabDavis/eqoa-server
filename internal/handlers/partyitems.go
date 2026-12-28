package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The New Year's vendors' goods (jibrish, 2026-12-27: "vendors that sell no
// rent useable firework items"; "champagne that when used turns your screen
// woozy and a drunk effect for 10 seconds per champagne drunk. Minimum cool
// down for server that is safe so people cant crash the server with it"; "3
// kinds of fireworks, use the breath visuals fire/ice and something else").
//
// Each is an item record of its name, worn nowhere, of CLIENT's usable type;
// a Use spends one. A firework plays its spell visual on its user for everyone
// near, and a client that draws the show (OpcodeParty) also sends a rocket up
// from there. Champagne plays the drinking and tells the drinker's own client
// how long its screen sways; a glass adds partyDrunkEach to what is left.
//
// What keeps the server safe is not the cooldown alone. A cooldown bounds one
// character, never a crowd: every use is a write to the database and a message
// to everyone in sight. So the whole server also sets off at most
// partyShown.rate of them a second, whoever they are, and pours at most
// partyPoured.rate glasses; a use past either is refused and spends nothing.

type partyKind int

const (
	partyNone partyKind = iota
	partyFire
	partyFrost
	partyVenom
	partyChampagne
)

// ChampagneName is the champagne's record's name.
const ChampagneName = "New Year's Champagne"

// partyFireworks is the fireworks: the record's name and the visual a Use
// plays (SPELLFX.CSF's): the dragons' fire breath, the frost of Ice Storm's
// line and Pestilent Breath's venom. A client that draws the show also draws
// the dragon's own flame over them, large, in each one's colours (jibrish,
// 2026-12-27: "things like nagafens breath ... an ice breath, or a poison
// breath. They need to be cool and big").
var partyFireworks = []struct {
	Kind partyKind
	Name string
	FX   uint32
}{
	{partyFire, "Dragonfire Rocket", 0x4FC10801},
	{partyFrost, "Frostbreath Rocket", 0x6C151A60},
	{partyVenom, "Venombreath Rocket", 0x62E21D1B},
}

const (
	partyRocketCooldown = 5 * time.Second
	partyGlassCooldown  = 5 * time.Second
	partyDrunkEach      = 10 * time.Second
	partyDrunkMost      = time.Minute
	partyDazeAfter      = 1500 * time.Millisecond // past the drinking (entity.ConsumeCastTime)
	partySees           = 300                     // how far off a rocket is told, under a client's fog
)

// partyDazeFX is the visual of Paralytic Daze (SPELLFX.CSF's): a glass's for a
// client that cannot sway its screen.
const partyDazeFX uint32 = 0xF588B741

const (
	partyWaitLine   = "Give it a moment. (%d s)"
	partyCrowdLine  = "The sky is full of fireworks. Try again in a moment."
	partyBarLine    = "Everyone is raising a glass at once. Try again in a moment."
	partyInsideLine = "You can't set off fireworks in here."
	partyDeadLine   = "You are dead."
	partyDrinkLine  = "Bubbles! The room starts to spin."
	partyMoreLine   = "Another glass. The room spins faster."
	partyFullLine   = "You could not get any dizzier."
)

// partyBucket is a rate for the whole server: rate a second, burst at once.
type partyBucket struct {
	rate, burst float64
	left        float64
	at          time.Time
}

func (b *partyBucket) take(now time.Time) bool {
	if b.at.IsZero() {
		b.left = b.burst
	} else if d := now.Sub(b.at).Seconds(); d > 0 {
		b.left = min(b.burst, b.left+d*b.rate)
	}
	b.at = now
	if b.left < 1 {
		return false
	}
	b.left--
	return true
}

// partyUser is a character's cooldowns and champagne.
type partyUser struct {
	rocket, glass, sober time.Time
	pop, popped          time.Time // a popper used, and one gone off over it (partypopper.go)
}

// partyState is every character's, and the server's two rates.
type partyState struct {
	mu     sync.Mutex
	users  map[uint32]*partyUser
	shown  partyBucket // the visuals sent to everyone in sight, rockets and glasses alike
	poured partyBucket // the glasses drunk
}

func newPartyState() *partyState {
	return &partyState{users: map[uint32]*partyUser{}, shown: partyBucket{rate: 8, burst: 16}, poured: partyBucket{rate: 20, burst: 40}}
}

var party = newPartyState()

// partyItemOf is which of the goods an item record is.
func partyItemOf(p *database.ItemPatternRecord) partyKind {
	if p == nil || p.EquipSlot != -1 {
		return partyNone
	}
	name := strings.TrimSpace(p.ItemName)
	if strings.EqualFold(name, ChampagneName) {
		return partyChampagne
	}
	for _, f := range partyFireworks {
		if strings.EqualFold(name, f.Name) {
			return f.Kind
		}
	}
	return partyNone
}

// userLocked is a character's, made if it has none. Called with mu held.
func (s *partyState) userLocked(id uint32, now time.Time) *partyUser {
	u := s.users[id]
	if u == nil {
		if len(s.users) > 512 { // those with nothing left to keep
			for k, v := range s.users {
				if now.After(v.rocket) && now.After(v.glass) && now.After(v.sober) && now.After(v.pop) && now.After(v.popped) {
					delete(s.users, k)
				}
			}
		}
		u = &partyUser{}
		s.users[id] = u
	}
	return u
}

// use is a character's use of one at now: the refusal, or for champagne how
// long it is drunk for from now and whether the drinking is shown to those
// near. Refused, nothing is counted.
func (s *partyState) use(id uint32, k partyKind, now time.Time) (refusal string, drunk time.Duration, shown bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.userLocked(id, now)
	ready := &u.rocket
	if k == partyChampagne {
		ready = &u.glass
	}
	if left := ready.Sub(now); left > 0 {
		return fmt.Sprintf(partyWaitLine, int((left+time.Second-1)/time.Second)), 0, false
	}
	if k != partyChampagne {
		if !s.shown.take(now) {
			return partyCrowdLine, 0, false
		}
		*ready = now.Add(partyRocketCooldown)
		return "", 0, true
	}
	if !s.poured.take(now) {
		return partyBarLine, 0, false
	}
	*ready = now.Add(partyGlassCooldown)
	if u.sober.Before(now) {
		u.sober = now
	}
	u.sober = u.sober.Add(partyDrunkEach)
	if most := now.Add(partyDrunkMost); u.sober.After(most) {
		u.sober = most
	}
	return "", u.sober.Sub(now), s.shown.take(now)
}

// usePartyItem is one of the goods' Use (equip.go): one spent.
func (h *EquipHandler) usePartyItem(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry, k partyKind) {
	if h.gameWorld == nil {
		return
	}
	refuse := func(text string) {
		SendColoredChat(sess, text, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
	}
	if player.IsDead() {
		refuse(partyDeadLine)
		return
	}
	if k != partyChampagne && h.gameWorld.InDungeonWorld(player.World) {
		refuse(partyInsideLine) // a raid's own visuals are what its players must see
		return
	}
	refusal, drunk, shown := party.use(player.CharServerID, k, time.Now())
	if refusal != "" {
		refuse(refusal)
		return
	}
	if err := h.takeOne(sess, player, idx, row); err != nil {
		log.Printf("Party: %s, %q: taking one: %v", player.Name, row.Pattern.ItemName, err)
		return
	}
	queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
	if k == partyChampagne {
		if shown {
			h.gameWorld.Consumed(sess)
		}
		if sess.PartyLayout() == 0 {
			// no swaying screen there (a PS2): the disc's daze on the drinker,
			// told to it alone, once the drinking has played
			id, gw := player.ServerID, h.gameWorld
			time.AfterFunc(partyDazeAfter, func() {
				gw.VisualFor(id, partyDazeFX, func(s *session.Session) bool { return s == sess })
			})
		}
		glasses := uint8((drunk + partyDrunkEach - 1) / partyDrunkEach)
		switch {
		case drunk >= partyDrunkMost:
			SendClientMessage(sess, partyFullLine)
		case glasses > 1:
			SendClientMessage(sess, partyMoreLine)
		default:
			SendClientMessage(sess, partyDrinkLine)
		}
		if sess.PartyLayout() != 0 {
			queueReliable(sess, protocol.OpcodePartyData, partyDrunkBody(drunk, glasses))
		}
		return
	}
	i := int(k - partyFire)
	h.gameWorld.PlayVisualOn(sess, partyFireworks[i].FX, 0)
	h.sendRocket(player, byte(i))
}

// partyDrunkBody is OpcodePartyData's kind 3.
func partyDrunkBody(left time.Duration, glasses uint8) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodePartyData))
	b = append(b, 3)
	b = binary.LittleEndian.AppendUint32(b, uint32(left/time.Millisecond))
	return append(b, glasses)
}

// sendRocket tells the clients near that draw the show of a rocket the player
// set off (OpcodePartyData's kind 2).
func (h *EquipHandler) sendRocket(from *entity.Player, kind byte) {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodePartyData))
	b = append(b, 2, kind, from.World)
	for _, v := range []float32{from.X, from.Y, from.Z} {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	b = binary.LittleEndian.AppendUint32(b, rand.Uint32())
	var near []*session.Session
	h.gameWorld.EachSessionPlayer(func(s *session.Session, p *entity.Player) {
		if s.PartyLayout() != 0 && p.World == from.World && p.Instance == from.Instance &&
			math.Hypot(float64(p.X-from.X), float64(p.Z-from.Z)) <= partySees {
			near = append(near, s)
		}
	})
	for _, s := range near {
		queueReliable(s, protocol.OpcodePartyData, b)
	}
}
