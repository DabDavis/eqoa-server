package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/worlds"
)

// The server's own worlds: each made of the disc's own zones where they stand
// on the disc (internal/worlds' Compose, cmd/worldbuild), built by the
// operator from their own disc into worlds/ (worldN.ESF, and worldN.json, the
// recipe as built). The server reads the built recipes at its start
// (LoadServerWorlds) and offers them, after a session's first character list,
// to a client that can build the same world off its player's disc
// (protocol.OpcodeServerWorlds; eqoa-rust-client-vanilla): it answers 1, is
// sent the recipes (protocol.OpcodeServerWorldsData), builds each, checks it
// against the built file's CRC, and says which it holds. Those are the worlds
// LoadableWorlds takes for that session: the travel, the GMs' moves and a
// login go there for it alone. A PS2 ignores the offer and is never sent into
// one (its table has no such world; a PS2 with our hard-disk loader could be
// served the file over /worlds/, which no live server does). Nothing of the
// disc goes over the wire: a world is named by its zones (a world file of the
// disc and an index) and checked by CRCs.
//
// A login is placed by what the client holds when its character is picked,
// and building takes a client seconds, so a pick made meanwhile must wait or
// the character starts in its mainland city for good. Almost no character
// needs the wait: a client that took the offer is told which of its
// characters do (protocol.OpcodeServerWorldsChars, loginServerWorld), before
// the recipes and after every later character list, and holds only those
// picks (petition 1468: a page held every one, 10 to 36 s a login). A client
// whose pick went before the recipes were all in (the promotion empties the
// lobby connection's queue) asks for them again in the world, with the same 1.

// OpcodeServerWorldsData's first byte: version 1, a world named by its
// zones; version 2, each zone followed by its extras (the disc's art placed
// in it, internal/worlds/extras.go), sent only when a world has any, so a
// client that reads version 1 alone still builds a world with none (a world
// with extras it could not build the same anyway: it is told nothing it can
// read, and holds nothing).
const (
	serverWorldsVersion       = 1
	serverWorldsExtrasVersion = 2
)

var (
	serverWorldsMu sync.RWMutex
	serverWorlds   = map[uint8]worlds.Built{}
)

// SetServerWorlds makes built the server's own worlds (a test's, or
// LoadServerWorlds').
func SetServerWorlds(built []worlds.Built) {
	m := make(map[uint8]worlds.Built, len(built))
	for _, b := range built {
		m[uint8(b.World)] = b
	}
	serverWorldsMu.Lock()
	serverWorlds = m
	serverWorldsMu.Unlock()
	// a kept session's held worlds are checked against these at a keep restart (session.stillHeld), and its client
	// is sent them again when they are not those it was kept with (session.servedChanged, ReofferServerWorlds)
	session.ServerWorldCRC = func(slot uint8) (uint32, bool) {
		b, ok := ServerWorld(slot)
		return b.CRC, ok
	}
	session.ServerWorldSlots = func() []uint8 {
		list := ServerWorldList()
		slots := make([]uint8, len(list))
		for i, b := range list {
			slots[i] = uint8(b.World)
		}
		return slots
	}
	entity.SetCoachHomes(coachHomesOf(built))
}

// coachHomesOf is the races' homes of the server's own worlds, for their
// stables (entity/coachhomes.go): each zone a recipe gives a race, and each it
// gives a stable of its own (the homes' shared ground), by its name and its
// ground as built, and whether that name is a place's of another world
// (placeElsewhere: Heirloom petition 3357).
func coachHomesOf(built []worlds.Built) []entity.CoachHome {
	places := placeWorlds(built)
	var out []entity.CoachHome
	for _, b := range built {
		for i, z := range b.Zones {
			if z.Race == 0 && !z.Stable || i >= len(b.Parts) {
				continue
			}
			box := b.Parts[i].Box
			out = append(out, entity.CoachHome{World: uint8(b.World), WorldName: b.Name, Zone: z.Name,
				MinX: box[0], MinZ: box[2], MaxX: box[3], MaxZ: box[5],
				Elsewhere: placeElsewhere(places, z.Name, uint8(b.World))})
		}
	}
	return out
}

// discWorldFiles are the disc's worlds' files, by world index (CLIENT's
// gWorldInfo), for the world a server world's zone was copied from.
var discWorldFiles = []string{"TUNARIA.ESF", "RATHE.ESF", "ODUS.ESF", "LAVASTM.ESF", "PLANESKY.ESF", "SECRETS.ESF"}

// placeWorlds is the worlds each place name the server knows is in, by its
// folded name: every zone of the server's worlds in its own world and, by the
// name its recipe gives it, in the disc's world it was copied from (a copy is
// named as the zone it copies: the Homelands' East Toxxulia is Odus's); the
// map's camps' zones and towns (mapcamps.go, camps.go); the Teleporter's
// places. The coach towns are entity's own (SetCoachHomes).
func placeWorlds(built []worlds.Built) map[string]map[uint8]bool {
	places := map[string]map[uint8]bool{}
	add := func(name string, world uint8) {
		k := strings.ToLower(strings.TrimSpace(name))
		if k == "" {
			return
		}
		if places[k] == nil {
			places[k] = map[uint8]bool{}
		}
		places[k][world] = true
	}
	for _, b := range built {
		for _, z := range b.Zones {
			add(z.Name, uint8(b.World))
			for w, f := range discWorldFiles {
				if strings.EqualFold(z.From, f) {
					add(z.Name, uint8(w))
				}
			}
		}
	}
	for _, c := range mapCamps {
		add(c.Zone, c.World)
	}
	for _, t := range mapTowns {
		add(t.Name, t.World)
	}
	for _, p := range telePlaces {
		add(p.label, p.at.World)
	}
	for _, a := range teleAreas {
		if len(a.stops) > 0 {
			add(a.label, a.stops[0].at.World)
		}
	}
	return places
}

// placeElsewhere is whether name is a place's of a world other than world.
func placeElsewhere(places map[string]map[uint8]bool, name string, world uint8) bool {
	for w := range places[strings.ToLower(strings.TrimSpace(name))] {
		if w != world {
			return true
		}
	}
	return false
}

// ServerWorld is the server's own world in slot world, when it has one.
func ServerWorld(world uint8) (worlds.Built, bool) {
	serverWorldsMu.RLock()
	defer serverWorldsMu.RUnlock()
	b, ok := serverWorlds[world]
	return b, ok
}

// ServerWorldList is the server's own worlds, by slot.
func ServerWorldList() []worlds.Built {
	serverWorldsMu.RLock()
	defer serverWorldsMu.RUnlock()
	out := make([]worlds.Built, 0, len(serverWorlds))
	for _, b := range serverWorlds {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].World < out[j].World })
	return out
}

// LoadServerWorlds reads the built recipes in the worlds folder (worldN.json)
// of the slots given (world.server_worlds; past the disc's, below WorldCount)
// whose world file is there with the size the recipe says, makes them the
// server's own worlds and names their slots (worldNames), and says what it
// found. A recipe whose file is missing or of another size is passed over,
// loudly: a client told to build it would build a world the server does not
// have. So is one whose file was built before -0 was written as 0
// (worlds.StaleNegativeZeros): every client's build of it fails the CRC.
func LoadServerWorlds(configured string, slots []int) []worlds.Built {
	dir := worlds.Dir(configured)
	var out []worlds.Built
	for _, slot := range slots {
		if slot < discWorlds || slot >= WorldCount {
			log.Printf("Server worlds: slot %d is not one past the disc's (6 to %d); not offered", slot, WorldCount-1)
			continue
		}
		meta := filepath.Join(dir, worlds.BuiltName(slot))
		if _, err := os.Stat(meta); err != nil {
			continue
		}
		b, err := worlds.ReadBuilt(meta)
		if err != nil {
			log.Printf("Server worlds: %v; not offered", err)
			continue
		}
		if b.World != slot {
			log.Printf("Server worlds: %s names world %d; not offered", meta, b.World)
			continue
		}
		st, err := os.Stat(filepath.Join(dir, worlds.Name(slot)))
		if err != nil || st.Size() != b.Size {
			log.Printf("Server worlds: %s is not the %d bytes %s was built as (%v); not offered", worlds.Name(slot), b.Size, meta, err)
			continue
		}
		// a file built before -0 was written as 0 (worlds.ActorBits): every
		// client builds it with 0s, another CRC, and holds none of it
		if stale, err := worlds.StaleNegativeZeros(filepath.Join(dir, worlds.Name(slot)), b); err != nil || stale > 0 {
			log.Printf("Server worlds: %s was built before -0 was written as 0 (%d of its extras' records are not as the list sends them, %v): no client builds its CRC; rebuild it (cmd/worldbuild -recipe %s) and its ground; not offered", worlds.Name(slot), stale, err, meta)
			continue
		}
		out = append(out, b)
	}
	SetServerWorlds(out)
	for _, b := range out {
		nameServerWorld(b)
		log.Printf("Server worlds: world %d %q, %d zones, %d bytes (CRC %08x), offered to clients that build it", b.World, b.Name, len(b.Parts), b.Size, b.CRC)
	}
	return out
}

// nameServerWorld names a server world's slot for GM output and the panel.
func nameServerWorld(b worlds.Built) {
	if b.World >= 0 && b.World < WorldCount && b.Name != "" {
		worldNames[b.World] = b.Name
	}
}

// buildServerWorldsOffer is OpcodeServerWorlds from the server: a u32, 1.
func buildServerWorldsOffer() []byte {
	return build(protocol.OpcodeServerWorlds, 6, func(w *buffer.Writer) {
		w.WriteUint32(1)
	})
}

// SendServerWorldsOffer offers the session's client the server's own worlds,
// once a session, while the server has any.
func SendServerWorldsOffer(sess *session.Session) {
	if len(ServerWorldList()) == 0 {
		return
	}
	if sess.OfferServerWorldsOnce() {
		queueReliable(sess, protocol.OpcodeServerWorlds, buildServerWorldsOffer())
	}
}

// ReofferServerWorlds offers a session carried through a restart the server's
// own worlds again when the restart added or rebuilt one
// (session.TakeServerWorldsResend): the offer is made once a session, so
// without it the client kept what it built before and was refused every door
// into the new world until its next login (Icetomb's arena, 2026-12-10). Its
// client answers 1 in the world, as one whose pick went before the recipes
// were in, and is sent them (HandleOffer); it builds only those not in its
// cache and says again which it holds (HandleHeld). A PS2 never took the
// offer and is never offered again.
func ReofferServerWorlds(sess *session.Session) {
	if sess == nil || len(ServerWorldList()) == 0 || !sess.TakeServerWorldsResend() {
		return
	}
	queueReliable(sess, protocol.OpcodeServerWorlds, buildServerWorldsOffer())
	log.Printf("ServerWorlds: %s kept through the restart, held %v: the server's worlds changed, offered again", sess.RemoteAddr(), sess.ServerWorlds())
}

// encodeServerWorlds is OpcodeServerWorldsData's body (protocol.OpcodeServerWorldsData).
// Version 2 adds after each zone its extras: a u16 count, the u8 count of the
// places their art comes from and each (its file's name, a u16 zone), then
// each extra (a u8 place, 0xFF the zone's own; the sprite's u32 DictID; where
// it stands, its heading, pitch and roll and its scale, f32s; its static
// light, RGBA), as the zone's ZoneActor takes them.
func encodeServerWorlds(list []worlds.Built) []byte {
	if len(list) > 255 {
		list = list[:255]
	}
	version := byte(serverWorldsVersion)
	for _, w := range list {
		for _, z := range w.Zones {
			if len(z.Extras) > 0 {
				version = serverWorldsExtrasVersion
			}
		}
	}
	b := []byte{version, byte(len(list))}
	str := func(s string) {
		if len(s) > 255 {
			s = s[:255]
		}
		b = append(b, byte(len(s)))
		b = append(b, s...)
	}
	for _, w := range list {
		b = append(b, byte(w.World))
		str(w.Name)
		b = binary.LittleEndian.AppendUint32(b, uint32(w.Size))
		b = binary.LittleEndian.AppendUint32(b, w.CRC)
		parts := w.Parts
		if len(parts) > 255 {
			parts = parts[:255]
		}
		b = append(b, byte(len(parts)))
		for i, p := range parts {
			str(p.From)
			b = binary.LittleEndian.AppendUint16(b, uint16(p.Zone))
			b = binary.LittleEndian.AppendUint32(b, uint32(p.Size))
			b = binary.LittleEndian.AppendUint32(b, p.CRC)
			b = append(b, byte(p.Col), byte(p.Row))
			name, race := "", 0
			if i < len(w.Zones) {
				name, race = w.Zones[i].Name, w.Zones[i].Race
			}
			str(name)
			b = append(b, byte(race))
			if version >= serverWorldsExtrasVersion {
				var extras []worlds.Extra
				if i < len(w.Zones) {
					extras = w.Zones[i].Extras
				}
				b = appendExtras(b, extras)
			}
		}
	}
	return b
}

// appendExtras is a zone's extras as version 2 has them.
func appendExtras(b []byte, extras []worlds.Extra) []byte {
	type place struct {
		from string
		zone int
	}
	var places []place
	index := map[place]int{}
	for _, e := range extras {
		if p := (place{strings.ToUpper(e.From), e.Zone}); e.From != "" {
			if _, ok := index[p]; !ok {
				index[p] = len(places)
				places = append(places, p)
			}
		}
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(len(extras)))
	b = append(b, byte(len(places)))
	for _, p := range places {
		b = appendStr8(b, p.from)
		b = binary.LittleEndian.AppendUint16(b, uint16(p.zone))
	}
	for _, e := range extras {
		at := byte(0xFF)
		if e.From != "" {
			at = byte(index[place{strings.ToUpper(e.From), e.Zone}])
		}
		b = append(b, at)
		b = append(b, worlds.ActorTail(e)...)
	}
	return b
}

// appendStr8 is a string as the list has them: a u8 length, its bytes.
func appendStr8(b []byte, s string) []byte {
	if len(s) > 255 {
		s = s[:255]
	}
	b = append(b, byte(len(s)))
	return append(b, s...)
}

// serverWorldsMessage is OpcodeServerWorldsData with body, a message of its
// own size (a long list comes fragmented).
func serverWorldsMessage(body []byte) *protocol.Message {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeServerWorldsData)
	msg.SetData(append(binary.LittleEndian.AppendUint16(make([]byte, 0, 2+len(body)), uint16(protocol.OpcodeServerWorldsData)), body...))
	return msg
}

// serverWorldsCharsVersion is OpcodeServerWorldsChars' first byte.
const serverWorldsCharsVersion = 1

// encodeServerWorldsChars is OpcodeServerWorldsChars' body: the version, a u8
// count, then each character's ServerID (u32), at most 255.
func encodeServerWorldsChars(ids []uint32) []byte {
	if len(ids) > 255 {
		ids = ids[:255]
	}
	b := make([]byte, 0, 2+4*len(ids))
	b = append(b, serverWorldsCharsVersion, byte(len(ids)))
	for _, id := range ids {
		b = binary.LittleEndian.AppendUint32(b, id)
	}
	return b
}

// loginServerWorld is the server's own world a login of record starts in for
// a client that holds it, and only for one: the character was saved there
// (or stands there now, at) and the place is one a login resumes (resumable),
// so loginSpawn keeps it there for a client that holds the world and puts it
// on its race's mainland spot for one that does not. False for every other
// character, whose login is placed the same whatever its client holds: one in
// a world of the disc, one whose place there no login resumes, and one saved
// in the arena's world, which starts beside the herald (arenaStart; gw nil:
// no arena). The characters a client is told to hold its pick for
// (OpcodeServerWorldsChars) are exactly these.
func loginServerWorld(gw *entity.World, record *database.CharacterRecord) (uint8, bool) {
	if record == nil || record.World < discWorlds || record.World >= WorldCount {
		return 0, false
	}
	world := uint8(record.World)
	if _, server := ServerWorld(world); !server {
		return 0, false
	}
	if gw != nil {
		if _, _, arena := arenaStart(gw, record); arena {
			return 0, false
		}
	}
	if _, resume := resumable(record, func(uint8) bool { return true }); !resume {
		return 0, false
	}
	return world, true
}

// serverWorldChars are the characters among records a login needs one of the
// server's worlds for (loginServerWorld), by ServerID: each by its row, or by
// where it stands when it is still in the world (a dropped client's, another
// window's: the login takes it over where it is, placeTakenOver).
func (h *CharacterHandler) serverWorldChars(records []*database.CharacterRecord) []uint32 {
	var ids []uint32
	for _, c := range records {
		if c == nil {
			continue
		}
		at := *c
		gw := h.gameWorld
		if gw != nil {
			if x, y, z, facing, world, live := gw.CharacterPlace(uint32(c.ServerID)); live {
				// taken over as it stands: no start beside the herald for it
				at.X, at.Y, at.Z, at.Facing, at.World = x, y, z, facing, int(world)
				gw = nil
			}
		}
		if _, needs := loginServerWorld(gw, &at); needs {
			ids = append(ids, uint32(c.ServerID))
		}
	}
	return ids
}

// sendServerWorldsChars tells a session that took the offer which of records
// (its account's characters, as its list has them) a login needs the server's
// worlds for (OpcodeServerWorldsChars); nothing to any other session.
func (h *CharacterHandler) sendServerWorldsChars(sess *session.Session, records []*database.CharacterRecord) {
	if !sess.ServerWorldsTaken() {
		return
	}
	ids := h.serverWorldChars(records)
	body := encodeServerWorldsChars(ids)
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeServerWorldsChars)
	msg.SetData(append(binary.LittleEndian.AppendUint16(make([]byte, 0, 2+len(body)), uint16(protocol.OpcodeServerWorldsChars)), body...))
	sess.Queue().AddWithSequence(msg)
	log.Printf("ServerWorlds: %s told which of its %d characters need the server's own worlds: %v", sess.RemoteAddr(), len(records), ids)
}

// sendServerWorldsCharsOfAccount is sendServerWorldsChars for the characters
// of sess's account, read as its character list reads them.
func (h *CharacterHandler) sendServerWorldsCharsOfAccount(sess *session.Session) {
	if h == nil || h.store == nil || sess.AccountID() <= 0 || !sess.ServerWorldsTaken() {
		return
	}
	records, err := h.store.GetByAccountID(sess.AccountID())
	if err != nil {
		// said nothing: the client holds as it did before the server said
		log.Printf("ServerWorlds: account %d's characters: %v", sess.AccountID(), err)
		return
	}
	h.sendServerWorldsChars(sess, records)
}

// ServerWorldsHandler takes a client's answer to the offer, and what it holds.
type ServerWorldsHandler struct {
	// chars reads the account's characters for OpcodeServerWorldsChars (nil:
	// a test's, which says nothing of them)
	chars *CharacterHandler
}

// NewServerWorldsHandler creates the server worlds' handler.
func NewServerWorldsHandler(chars *CharacterHandler) *ServerWorldsHandler {
	return &ServerWorldsHandler{chars: chars}
}

// RegisterHandlers registers it.
func (h *ServerWorldsHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeServerWorlds, h.HandleOffer)
	r.Register(protocol.OpcodeServerWorldsData, h.HandleHeld)
}

// HandleOffer takes the client's answer: a u32, nonzero to be sent the
// worlds (as they stand now), 0 nothing. A client still choosing is first
// told which of its characters need them (OpcodeServerWorldsChars): the
// recipes are seconds on the way, and a pick made meanwhile goes by that. One
// already in the world (its pick went before the recipes were all in, and the
// promotion emptied the queue they waited in) asks again and is sent the
// recipes alone. An ask that comes while the recipes last sent are not yet
// all acknowledged queues nothing (MessageQueue.Waits): the queue holds one
// copy of them at most, whatever a client sends.
func (h *ServerWorldsHandler) HandleOffer(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 4 {
		log.Printf("ServerWorlds: short (%d bytes) from %s", len(data), sess.RemoteAddr())
		return nil
	}
	if binary.LittleEndian.Uint32(data[:4]) == 0 {
		return nil
	}
	sess.TakeServerWorlds()
	if sess.Queue().Waits(protocol.OpcodeServerWorldsData) {
		// asked again while the recipes it was sent still wait in its queue
		// (not all acknowledged): they are on their way, and a client that
		// asks over and over is not queued 70 KB for each ask
		log.Printf("ServerWorlds: %s asked again while its worlds are still on the way: nothing more queued", sess.RemoteAddr())
		return nil
	}
	again := sess.InGame()
	if !again {
		h.chars.sendServerWorldsCharsOfAccount(sess)
	}
	list := ServerWorldList()
	body := encodeServerWorlds(list)
	sess.Queue().AddWithSequence(serverWorldsMessage(body))
	log.Printf("ServerWorlds: %s told %d worlds of the server's own, %d bytes%s", sess.RemoteAddr(), len(list), len(body),
		map[bool]string{true: " (asked again in the world: its character went in before they were all in, or a restart changed them)"}[again])
	return nil
}

// HandleHeld takes the worlds the client holds: a u8 count, then each slot.
// A slot the server has no world in is left out.
func (h *ServerWorldsHandler) HandleHeld(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 || len(data) < 1+int(data[0]) {
		log.Printf("ServerWorlds: a held list of %d bytes from %s", len(data), sess.RemoteAddr())
		return nil
	}
	var ids []uint8
	for _, id := range data[1 : 1+int(data[0])] {
		if _, ok := ServerWorld(id); ok {
			ids = append(ids, id)
		}
	}
	sess.SetServerWorlds(ids)
	log.Printf("ServerWorlds: %s holds %v of the server's own worlds", sess.RemoteAddr(), ids)
	return nil
}

// serverWorldLabel is a server world's name and slot, for a refusal.
func serverWorldLabel(world uint8) string {
	if b, ok := ServerWorld(world); ok && b.Name != "" {
		return fmt.Sprintf("%s (world %d)", b.Name, world)
	}
	return fmt.Sprintf("world %d", world)
}
