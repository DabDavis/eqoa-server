package handlers

// inspect.go — a look at another player's worn gear (Heirloom petition 4854,
// the owner's yes of 2026-12-18): a client that takes item links (itemlinks.go)
// is offered it (protocol.OpcodeInspectOffer), asks for a player it sees
// (OpcodeInspectAsk), and is sent each worn item as an item link, its name and
// its slot (OpcodeInspectGear); a click on one asks for the link as a link in
// chat is asked for (OpcodeItemLinkAsk), so the window it opens is the item
// window links already open. Nothing new about an item goes on the wire, and
// nothing is told the player looked at.

import (
	"encoding/binary"
	"log"
	"sort"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// inspectAnonLine answers an inspect of an anonymous player (anon.go), as a chat
// line in OpcodeInspectGear's place: the client says nothing of its own until
// that comes, and its status 0 says the player is not near.
const inspectAnonLine = "This player is anonymous."

// inspectReach is how far off a player may be inspected: within sight of the
// default entity view (the client draws players to 100, its slider to 1000).
const inspectReach float32 = 200

// inspectRows lists a character's item rows as its client is sent them
// (database.InventoryStore, linkRows's store).
type inspectRows interface {
	GetCharacterItems(serverID uint32) ([]database.CharInventoryEntry, error)
}

// inspectItem is one worn item of the answer.
type inspectItem struct {
	slot byte
	link uint32
	name string
}

// SendInspectOffer offers a look at others' gear to a client that is offered
// item links (SendItemLinksOffer's rule: never an [OG] character's).
func SendInspectOffer(sess *session.Session) {
	if sess.OG() {
		return
	}
	queueReliable(sess, protocol.OpcodeInspectOffer, build(protocol.OpcodeInspectOffer, 3, func(w *buffer.Writer) {
		w.WriteByte(1)
	}))
}

// buildInspectGear is OpcodeInspectGear: none (status 0) when items is nil and
// name empty, else the player's name and items.
func buildInspectGear(id uint32, ok bool, name string, items []inspectItem) []byte {
	clip := func(s string) string {
		if len(s) > 255 {
			s = s[:255]
		}
		return s
	}
	size := 2 + 4 + 1 + 1 + len(name) + 1
	for _, it := range items {
		size += 1 + 4 + 1 + len(it.name)
	}
	return build(protocol.OpcodeInspectGear, size, func(w *buffer.Writer) {
		w.WriteUint32(id)
		if !ok {
			w.WriteByte(0)
			return
		}
		w.WriteByte(1)
		n := clip(name)
		w.WriteByte(byte(len(n)))
		w.WriteBytes([]byte(n))
		if len(items) > 255 {
			items = items[:255]
		}
		w.WriteByte(byte(len(items)))
		for _, it := range items {
			w.WriteByte(it.slot)
			w.WriteUint32(it.link)
			s := clip(it.name)
			w.WriteByte(byte(len(s)))
			w.WriteBytes([]byte(s))
		}
	})
}

// wornLinks is each item p wears as an item link (made, or the live one
// refreshed), in its slot's order; nil when its rows cannot be read.
func (h *ChatHandler) wornLinks(p *entity.Player) []inspectItem {
	rows, ok := h.linkRows.(inspectRows)
	if !ok || h.links == nil {
		return nil
	}
	all, err := rows.GetCharacterItems(p.CharServerID)
	if err != nil {
		log.Printf("Inspect: %s's items unread: %v", p.Name, err)
		return nil
	}
	var worn []database.CharInventoryEntry
	for _, r := range all {
		if r.Location == database.LocPack && r.EquipLoc >= 0 && r.EquipLoc < 256 {
			worn = append(worn, r)
		}
	}
	sort.SliceStable(worn, func(i, j int) bool { return worn[i].EquipLoc < worn[j].EquipLoc })
	items := make([]inspectItem, 0, len(worn))
	for _, r := range worn {
		name := consoleLine(itemNameShown(&r.Pattern), itemNameMost)
		if name == "" {
			continue
		}
		id, _ := h.links.make(p.CharServerID, p.Name, r.ItemID, cloneEntry(wireRecord(r)), name)
		items = append(items, inspectItem{slot: byte(r.EquipLoc), link: id, name: name})
	}
	return items
}

// HandleInspectAsk is OpcodeInspectAsk: a u32, the id of a player the asker's
// client sees, answered with OpcodeInspectGear to a session in the world that
// takes links: that player's worn gear when it is in the asker's world within
// inspectReach and no hidden GM, else status 0; an anonymous one's is
// inspectAnonLine. Counted with the link asks
// (ItemLinks.asked): past them, dropped.
func (h *ChatHandler) HandleInspectAsk(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 4 {
		log.Printf("Inspect: short ask (%d bytes) from %s", len(data), sess.RemoteAddr())
		return nil
	}
	if h.gameWorld == nil || h.links == nil || !sess.CharacterInWorld() || !sess.ItemLinks() {
		return nil
	}
	me := h.gameWorld.SessionPlayer(sess)
	if me == nil {
		return nil
	}
	if ok, _ := h.links.asked(sess); !ok {
		return nil
	}
	id := binary.LittleEndian.Uint32(data)
	them := h.gameWorld.PlayerSeenBy(sess, id)
	view, anon, seen := h.gameWorld.InspectView(me, them, inspectReach)
	if !seen {
		queueReliable(sess, protocol.OpcodeInspectGear, buildInspectGear(id, false, "", nil))
		log.Printf("Inspect: %s asked for %d: no player in sight", me.Name, id)
		return nil
	}
	if anon {
		SendClientMessage(sess, inspectAnonLine)
		log.Printf("Inspect: %s asked for %s, who is anonymous", me.Name, view)
		return nil
	}
	items := h.wornLinks(them)
	queueReliable(sess, protocol.OpcodeInspectGear, buildInspectGear(id, true, view, items))
	log.Printf("Inspect: %s looked at %s's gear (%d worn)", me.Name, view, len(items))
	return nil
}
