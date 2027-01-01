package handlers

import (
	"log"
	"strings"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/weather"
)

// The Zone channel (jibrish, 2026-12-30: "/zone puts your message to anyone
// within the same zone you are in with some fuzzing for people who are on or
// near zone lines ... take the radius of a zone and put that in a circle around
// the character"): "/zone <text>" ("#zone", and a PS2's "/t zone <text>") is
// heard in the speaker's zone and zoneChatRadius around it over the zone's
// lines. This server's players alone: the linked shards hear none of it. The
// Rust client may keep it as the chat mode its plain text goes to (ChatModeZone).
// "/zone off" ignores it for the character, kept over a logout and a restart, and
// "/zone on" hears it again.

// zoneKind is the channel's name to the mutes, Snoop and the chat filter.
const zoneKind = "zone"

// zoneSays follows the speaker's name: the client tells the channel by it
// (eqoa-rust-client-vanilla's chat.rs, kind_of).
const zoneSays = " tells the zone: "

// zoneRGB is its lines' colour, a yellow green no other channel has.
var zoneRGB = [3]byte{200, 240, 110}

// The lines /zone answers with.
const (
	zoneUsageLine  = "Type /zone and your message to talk to everyone in your zone and close to its edges. /zone off ignores it, /zone on hears it again."
	zoneClosedLine = "You now ignore Zone. Type /zone on to hear it again."
	zoneOpenLine   = "You hear Zone. Type /zone and your message to talk in it."
	zoneShutLine   = "You are ignoring Zone. Type /zone on to hear it and talk in it."
)

// zoneClosedStore is where /zone off is kept (database.SQLiteDB).
type zoneClosedStore interface {
	ZoneClosed() ([]uint32, error)
	SetZoneClosed(serverID uint32, on bool) error
}

// zoneStore is a zoneClosedStore as an lfgChannel reads one.
type zoneStore struct{ zoneClosedStore }

func (s zoneStore) LFGClosed() ([]uint32, error)          { return s.ZoneClosed() }
func (s zoneStore) SetLFGClosed(id uint32, on bool) error { return s.SetZoneClosed(id, on) }

// SetZoneClosedStore sets where /zone off is kept, and reads who ignores Zone.
func (h *ChatHandler) SetZoneClosedStore(s zoneClosedStore) { h.zone.keepIn(zoneStore{s}, "Zone") }

// zoneChatRadius is a zone's radius: half the side of its square.
const zoneChatRadius = weather.ZoneSize / 2

// inZoneChat reports whether b hears a: in one world and instance, and in one
// zone or within zoneChatRadius on the ground. It reads the same both ways, so
// whoever hears a line can answer it.
func inZoneChat(a, b *entity.Player) bool {
	if !entity.SamePlace(a, b) {
		return false
	}
	if weather.ZoneAt(int(a.World), a.X, a.Z) == weather.ZoneAt(int(b.World), b.X, b.Z) {
		return true
	}
	dx, dz := float64(a.X-b.X), float64(a.Z-b.Z)
	return dx*dx+dz*dz <= zoneChatRadius*zoneChatRadius
}

// zoneLine is what follows /zone: off, on, or a line for the channel.
func (h *ChatHandler) zoneLine(sess *session.Session, player *entity.Player, line chatText) {
	switch word := strings.ToLower(strings.TrimSpace(line.text)); word {
	case "":
		SendClientMessage(sess, zoneUsageLine)
		return
	case "off", "on":
		if err := h.zone.set(player.CharServerID, word == "off"); err != nil {
			log.Printf("Zone: '%s' %s not kept: %v", player.Name, word, err)
			SendErrorMessage(sess, "Zone could not be changed just now: try again.")
			return
		}
		if word == "off" {
			SendClientMessage(sess, zoneClosedLine)
		} else {
			SendClientMessage(sess, zoneOpenLine)
		}
		return
	}
	if !h.gmChatGate(sess, player, zoneKind, line.text) {
		return
	}
	h.zoneSay(sess, player, line)
}

// zoneSay is a line for the channel, from /zone or typed in its mode
// (ChatModeZone), once the mutes have let it by.
func (h *ChatHandler) zoneSay(sess *session.Session, player *entity.Player, line chatText) {
	deaf := h.zone.shut()
	if deaf[player.CharServerID] {
		SendErrorMessage(sess, zoneShutLine)
		return
	}
	if line = line.clean(chatLineMost); strings.TrimSpace(line.text) == "" {
		return
	}
	if !h.withinLimit(sess, &h.zone.limits, "talk to the zone") { // Slagbreath's, counted apart (shoutlimit.go)
		return
	}
	line = hateFiltered(sess, player, zoneKind, line).wrap(player.Name+zoneSays, "").made()
	if deaf == nil {
		deaf = map[uint32]bool{} // no one ever ignored it
	}
	h.gameWorld.ForEachPlayer(func(p *entity.Player) {
		if !inZoneChat(player, p) {
			deaf[p.CharServerID] = true
		}
	})
	n := h.broadcast(player.Name, line, zoneRGB, deaf, sess, player)
	log.Printf("ZoneChat: %q to %d players", line.text, n)
}
