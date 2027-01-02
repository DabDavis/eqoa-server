package entity

// Buddy and ignore lists, as CLIENT drives them. CLIENT itself only lists
// the ignored and walks through them; the server keeps their chat from the
// one who ignores them (Ignorers, Ignores; handlers/chat.go). Kept per character id in the
// database (database/social.go), read when needed and written at each change;
// until 2026-12-23 they lived in memory alone and every restart emptied them
// (petition 6551). A world given no store keeps them in memory. Both are sent
// again at each world entry: the ignore list as 0x1005, the buddies 0x03D5
// apiece. A buddy's id on the wire is its character id (the in-world id is not
// the same from one session to the next): CLIENT uses it to replace or erase
// that entry, and sends it back to remove one.
//
// Ignore list (VIClientPart38300): the client sends 0x1000 with a name and
// 0x1002 with an entry's id; the server answers 0x1003 {string name, u32 id}
// and 0x1004 {u32 id}. The same list makes those players non-collideable.
//
// Buddy list (VIClient's m_buddies): 0x0366 asks for a name; the player
// named gets 0x076F {u32 request id, string name} and answers 0x0367
// {u32 id} (accept) or 0x0368 {u32 id, u8 reason}. An accept puts each on
// the other's list: 0x03D5 {zigzag id, string name, zigzag class, race,
// level, u8 online, wide guild} to both, and 0x0770 {string name} to the
// asker. A refusal goes back to the asker as 0x0771 {u8 reason, string
// name}, the reason as the refuser sent it (CLIENT's Msg0771 words: 1 busy,
// 2 declined, 8 a full list); a name nobody online has is 0x0771 type 5.
// 0x0369 {zigzag id} removes one; the answer is 0x03D6 {zigzag id}.

import (
	"log"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// ignoreMost is the most names an ignore list holds.
const ignoreMost = 200

const ignoreFullLine = "Your ignore list is full."

// SocialStore keeps the buddy and ignore lists, by character id:
// database.SQLiteDB. It is read and written off the world's lock.
type SocialStore interface {
	AllIgnores() (map[uint32][]database.IgnoreName, error)
	Ignores(char uint32) ([]database.IgnoreName, error)
	AddIgnore(char uint32, e database.IgnoreName) error
	RemoveIgnore(char, id uint32) (bool, error)
	Buddies(char uint32) ([]database.BuddyRecord, error)
	BuddyOf(char uint32) ([]uint32, error)
	AddBuddies(a, b database.BuddyRecord) error
	RemoveBuddy(char, buddy uint32) error
	Anons() ([]uint32, error)
	SetAnon(char uint32, on bool) error
}

type socialLists struct {
	store SocialStore
	// deaf: character id -> the names it ignores, lower-cased and without
	// tags; every list, so a chat line never waits on the database
	deaf map[uint32]map[string]bool
	// anon: the anonymous characters, by character id (anon.go)
	anon map[uint32]bool
	// requests: asker -> the players asked and yet to answer. Several at once:
	// one kept per asker lost every accept but the last asked's
	requests map[EntityID]map[EntityID]bool
}

func (w *World) socialInit() {
	if w.social.requests == nil {
		w.social.requests = map[EntityID]map[EntityID]bool{}
	}
	if w.social.store == nil {
		w.social.store = &socialMemory{}
	}
}

// SetSocialStore sets where the buddy and ignore lists are kept (at the
// start), and reads every ignore list and who is anonymous from it.
func (w *World) SetSocialStore(s SocialStore) {
	all, err := s.AllIgnores()
	if err != nil {
		log.Printf("Social: the ignore lists: %v", err)
	}
	anons, err := s.Anons()
	if err != nil {
		log.Printf("Social: who is anonymous: %v", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.social.store = s
	w.social.deaf = nil
	w.loadAnonLocked(anons)
	for char, list := range all {
		w.deafenLocked(char, list)
	}
}

// ignoreKey is a name as the ignore lists are matched: any case, no tags.
func ignoreKey(name string) string { return strings.ToLower(PlainName(name)) }

// deafenLocked holds char's ignore list as it now is, for chat.
func (w *World) deafenLocked(char uint32, list []database.IgnoreName) {
	if len(list) == 0 {
		delete(w.social.deaf, char)
		return
	}
	names := make(map[string]bool, len(list))
	for _, e := range list {
		names[ignoreKey(e.Name)] = true
	}
	if w.social.deaf == nil {
		w.social.deaf = map[uint32]map[string]bool{}
	}
	w.social.deaf[char] = names
}

// Ignorers is the characters (by character id) who ignore the player named:
// none of its says or shouts go to them. Nil when nobody does.
func (w *World) Ignorers(name string) map[uint32]bool {
	key := ignoreKey(name)
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out map[uint32]bool
	for char, names := range w.social.deaf {
		if names[key] {
			if out == nil {
				out = map[uint32]bool{}
			}
			out[char] = true
		}
	}
	return out
}

// Ignores reports whether the character (by character id) ignores the player
// named.
func (w *World) Ignores(char uint32, name string) bool {
	key := ignoreKey(name)
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.social.deaf[char][key]
}

// socialSelf is the session's player's character id and name, and the store.
func (w *World) socialSelf(sess *session.Session) (char uint32, name string, store SocialStore, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.socialInit()
	me := w.sessionPlayerLocked(sess)
	if me == nil {
		return 0, "", nil, false
	}
	return me.CharServerID, me.Name, w.social.store, true
}

// playerNamedLocked finds an online player by name, any case.
func (w *World) playerNamedLocked(name string) *Player {
	name = PlainName(name) // a drawn name's tags (ogtag.go)
	for _, p := range w.Players {
		if strings.EqualFold(p.Name, name) {
			return p
		}
	}
	return nil
}

// IgnoreAdd puts a player on the sender's ignore list (by name, online or
// not: an unknown name gets an id of its own) and answers 0x1003.
func (w *World) IgnoreAdd(sess *session.Session, name string) {
	char, own, store, ok := w.socialSelf(sess)
	if len(name) > 23 {
		name = name[:23] // as 0x1003 sends it (writeName8)
	}
	if !ok || name == "" || strings.EqualFold(name, own) {
		return
	}
	list, err := store.Ignores(char)
	if err != nil {
		log.Printf("Social: %s's ignore list: %v", own, err)
		return
	}
	if len(list) >= ignoreMost {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.sendColoredLocked(sess, ignoreFullLine, castRefusalRGB)
		return
	}
	id := uint32(len(list) + 1)
	for _, e := range list {
		if strings.EqualFold(e.Name, name) {
			return
		}
		if e.ID >= id {
			id = e.ID + 1
		}
	}
	w.mu.Lock()
	if p := w.playerNamedLocked(name); p != nil {
		name = p.Name
	}
	w.mu.Unlock()
	entry := database.IgnoreName{ID: id, Name: name}
	if err := store.AddIgnore(char, entry); err != nil {
		log.Printf("Social: keeping %s's ignore of %q: %v", own, name, err)
		return
	}
	w.mu.Lock()
	w.deafenLocked(char, append(list, entry))
	w.mu.Unlock()
	sendGroupMsg(sess, protocol.OpcodeNoCollideAdd, func(b *buffer.Writer) {
		writeName8(b, name)
		b.WriteUint32(id)
	})
}

// IgnoreList is a player's ignore list, for 0x1005 at the world entry.
func (w *World) IgnoreList(sess *session.Session) (names []string, ids []uint32) {
	char, own, store, ok := w.socialSelf(sess)
	if !ok {
		return nil, nil
	}
	list, err := store.Ignores(char)
	if err != nil {
		log.Printf("Social: %s's ignore list: %v", own, err)
		return nil, nil
	}
	for _, e := range list {
		names = append(names, e.Name)
		ids = append(ids, e.ID)
	}
	return names, ids
}

// IgnoreRemove takes an entry off by id and answers 0x1004.
func (w *World) IgnoreRemove(sess *session.Session, id uint32) {
	char, own, store, ok := w.socialSelf(sess)
	if !ok {
		return
	}
	on, err := store.RemoveIgnore(char, id)
	if err != nil {
		log.Printf("Social: taking an ignore off %s's list: %v", own, err)
		return
	}
	if on {
		left, err := store.Ignores(char)
		if err != nil {
			log.Printf("Social: %s's ignore list: %v", own, err)
		} else {
			w.mu.Lock()
			w.deafenLocked(char, left)
			w.mu.Unlock()
		}
		sendGroupMsg(sess, protocol.OpcodeNoCollideRemove, func(b *buffer.Writer) {
			b.WriteUint32(id)
		})
	}
}

// buddyOf is a player as a buddy list keeps it.
func buddyOf(p *Player) database.BuddyRecord {
	return database.BuddyRecord{ID: p.CharServerID, Name: p.Name, Class: p.Class, Race: p.Race, Level: p.Level}
}

// writeBuddy is 0x03D5's body: r, whether it is online, and the last column
// (buddyPlaceLocked).
func writeBuddy(b *buffer.Writer, r database.BuddyRecord, online bool, place string) {
	b.Write7BitEncodedInt64(int64(r.ID))
	writeName8(b, r.Name)
	b.Write7BitEncodedInt64(int64(WireClass(r.Class)))
	b.Write7BitEncodedInt64(int64(WireRace(r.Race)))
	b.Write7BitEncodedInt64(int64(r.Level))
	if online {
		b.WriteByte(1)
	} else {
		b.WriteByte(0)
	}
	protocol.WriteWideString(b, place) // headed Guild
}

// tellBuddies sends p's record (0x03D5: CLIENT replaces the one it has) to
// each online player who lists it, as p comes into the world or leaves it.
// Must be called without the lock held.
func (w *World) tellBuddies(p *Player, online bool) {
	w.mu.Lock()
	w.socialInit()
	if !online {
		delete(w.social.requests, p.ServerID)
	}
	r, store := buddyOf(p), w.social.store
	w.mu.Unlock()
	owners, err := store.BuddyOf(r.ID)
	if err != nil {
		log.Printf("Social: who lists %s: %v", r.Name, err)
		return
	}
	if len(owners) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if (w.playerByCharLocked(r.ID) != nil) != online {
		return // in the world again already, or out of it already
	}
	place := w.buddyPlaceLocked(r, online)
	for _, char := range owners {
		if to := w.sessionOfLocked(w.playerByCharLocked(char)); to != nil {
			sendGroupMsg(to, protocol.OpcodeBuddyListEntry, func(b *buffer.Writer) { writeBuddy(b, r, online, place) })
		}
	}
}

// levelToBuddies sends p's record again at each change of its level (petition
// 7015: a friend's level showed as at their last login). A level hearer,
// called with the lock held, so the lists are read after it.
func (w *World) levelToBuddies(_ *session.Session, p *Player) {
	go w.tellBuddies(p, true)
}

// SendBuddyList sends a player's list at the world entry, one 0x03D5 a
// buddy, online or as its character was last saved, and tells those who list
// the player that it is online.
func (w *World) SendBuddyList(sess *session.Session) int {
	char, own, store, ok := w.socialSelf(sess)
	if !ok {
		return 0
	}
	list, err := store.Buddies(char)
	if err != nil {
		log.Printf("Social: %s's buddy list: %v", own, err)
		return 0
	}
	if p := w.SessionPlayer(sess); p != nil {
		w.tellBuddies(p, true)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range list {
		online := false
		if p := w.playerByCharLocked(r.ID); p != nil && w.sessionOfLocked(p) != nil {
			r, online = buddyOf(p), true
		}
		place := w.buddyPlaceLocked(r, online)
		sendGroupMsg(sess, protocol.OpcodeBuddyListEntry, func(b *buffer.Writer) { writeBuddy(b, r, online, place) })
	}
	return len(list)
}

// BuddyAdd asks the named player (0x076F); one nobody online has is
// answered 0x0771 type 5.
func (w *World) BuddyAdd(sess *session.Session, name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.socialInit()
	me := w.sessionPlayerLocked(sess)
	if me == nil {
		return
	}
	p := w.playerNamedLocked(name)
	var to *session.Session
	if p != nil && p != me {
		to = w.sessionOfLocked(p)
	}
	if to == nil {
		sendGroupMsg(sess, protocol.OpcodeBuddyListStuff, func(b *buffer.Writer) {
			b.WriteByte(5)
			writeName8(b, name)
		})
		return
	}
	if w.social.requests[me.ServerID] == nil {
		w.social.requests[me.ServerID] = map[EntityID]bool{}
	}
	w.social.requests[me.ServerID][p.ServerID] = true
	sendGroupMsg(to, protocol.OpcodeBuddyInvite, func(b *buffer.Writer) {
		b.WriteUint32(uint32(me.ServerID))
		writeName8(b, me.Name)
	})
}

// BuddyAnswer is 0x0367 (accept) or 0x0368 (refuse, with the reason) to the
// request id 0x076F carried.
func (w *World) BuddyAnswer(sess *session.Session, id uint32, accept bool, reason byte) {
	w.mu.Lock()
	w.socialInit()
	me := w.sessionPlayerLocked(sess)
	asker := w.Players[EntityID(id)]
	if me == nil || asker == nil || !w.social.requests[asker.ServerID][me.ServerID] {
		w.mu.Unlock()
		if me != nil {
			log.Printf("Social: %s answers a buddy request (id %d, accept %v) that is not waiting", me.Name, id, accept)
		}
		return
	}
	delete(w.social.requests[asker.ServerID], me.ServerID)
	to := w.sessionOfLocked(asker)
	mine, theirs, store := buddyOf(me), buddyOf(asker), w.social.store
	myPlace, theirPlace := w.buddyPlaceLocked(mine, true), w.buddyPlaceLocked(theirs, true)
	w.mu.Unlock()
	if !accept {
		sendGroupMsg(to, protocol.OpcodeBuddyListStuff, func(b *buffer.Writer) {
			b.WriteByte(reason)
			writeName8(b, mine.Name)
		})
		return
	}
	if err := store.AddBuddies(theirs, mine); err != nil {
		log.Printf("Social: keeping %s and %s as buddies: %v", theirs.Name, mine.Name, err)
		return
	}
	log.Printf("Social: %s and %s are buddies", theirs.Name, mine.Name)
	sendGroupMsg(to, protocol.OpcodeBuddyListEntry, func(b *buffer.Writer) { writeBuddy(b, mine, true, myPlace) })
	sendGroupMsg(sess, protocol.OpcodeBuddyListEntry, func(b *buffer.Writer) { writeBuddy(b, theirs, true, theirPlace) })
	sendGroupMsg(to, protocol.OpcodeGroupInviteAcceptedMessage, func(b *buffer.Writer) {
		writeName8(b, mine.Name)
	})
}

// BuddyRemove takes a buddy off the sender's list and answers 0x03D6.
func (w *World) BuddyRemove(sess *session.Session, id int64) {
	char, own, store, ok := w.socialSelf(sess)
	if !ok {
		return
	}
	if err := store.RemoveBuddy(char, uint32(id)); err != nil {
		log.Printf("Social: taking a buddy off %s's list: %v", own, err)
		return
	}
	sendGroupMsg(sess, protocol.OpcodeBuddyRemoved, func(b *buffer.Writer) {
		b.Write7BitEncodedInt64(id)
	})
}

// socialMemory is the lists of a world given no store, for its life.
type socialMemory struct {
	mu      sync.Mutex
	ignores map[uint32][]database.IgnoreName
	buddies map[uint32]map[uint32]database.BuddyRecord
}

// Anons and SetAnon: the world's own map (anon.go) is the whole memory of it.
func (m *socialMemory) Anons() ([]uint32, error) { return nil, nil }

func (m *socialMemory) SetAnon(uint32, bool) error { return nil }

func (m *socialMemory) AllIgnores() (map[uint32][]database.IgnoreName, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.ignores), nil
}

func (m *socialMemory) Ignores(char uint32) ([]database.IgnoreName, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.ignores[char]), nil
}

func (m *socialMemory) AddIgnore(char uint32, e database.IgnoreName) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ignores == nil {
		m.ignores = map[uint32][]database.IgnoreName{}
	}
	m.ignores[char] = append(m.ignores[char], e)
	return nil
}

func (m *socialMemory) RemoveIgnore(char, id uint32) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	was := len(m.ignores[char])
	m.ignores[char] = slices.DeleteFunc(m.ignores[char], func(e database.IgnoreName) bool { return e.ID == id })
	return len(m.ignores[char]) < was, nil
}

func (m *socialMemory) Buddies(char uint32) ([]database.BuddyRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []database.BuddyRecord
	for _, id := range slices.Sorted(maps.Keys(m.buddies[char])) {
		out = append(out, m.buddies[char][id])
	}
	return out, nil
}

func (m *socialMemory) BuddyOf(char uint32) ([]uint32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []uint32
	for owner, list := range m.buddies {
		if _, on := list[char]; on {
			out = append(out, owner)
		}
	}
	return out, nil
}

func (m *socialMemory) AddBuddies(a, b database.BuddyRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.buddies == nil {
		m.buddies = map[uint32]map[uint32]database.BuddyRecord{}
	}
	for _, pair := range [][2]database.BuddyRecord{{a, b}, {b, a}} {
		if m.buddies[pair[0].ID] == nil {
			m.buddies[pair[0].ID] = map[uint32]database.BuddyRecord{}
		}
		m.buddies[pair[0].ID][pair[1].ID] = pair[1]
	}
	return nil
}

func (m *socialMemory) RemoveBuddy(char, buddy uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.buddies[char], buddy)
	return nil
}
