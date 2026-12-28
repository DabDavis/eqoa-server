package session

// Finding a session by its player or its address without walking every
// session. The walks were made once a player by the quest sweeps and once a
// packet on the way in, so their cost grew with the square of the players: a
// tenth of the server's CPU at 350 online (2026-12-22).
//
// The index is made from the filed sessions and their entities, and made again
// at the first lookup after either changes. Everything else a caller asks of a
// session (in the world, replaced, ending) it asks the session as it stands.

import (
	"sync"
	"sync/atomic"
)

// Keyed is an entity its session can be found by: a player, by its entity id
// and its character's id. Neither changes while the entity is on a session.
// ok is false for a nil one.
type Keyed interface {
	SessionKeys() (entityID, charID uint32, ok bool)
}

// indexChanges counts the changes to what an index is made from. It is bumped
// after the change is made, so an index that is current has seen it.
var indexChanges atomic.Uint64

// filed is the manager's sessions by key. It has no write that leaves the
// index or the list of everyone standing.
type filed struct {
	m sync.Map
	// changes counts the keys written and taken out, each after it was
	changes atomic.Uint64
}

func (f *filed) changed() {
	f.changes.Add(1)
	indexChanges.Add(1)
}

func (f *filed) Load(key any) (any, bool)       { return f.m.Load(key) }
func (f *filed) Range(fn func(key, v any) bool) { f.m.Range(fn) }

func (f *filed) Store(key, v any) {
	f.m.Store(key, v)
	f.changed()
}

func (f *filed) LoadOrStore(key, v any) (any, bool) {
	actual, loaded := f.m.LoadOrStore(key, v)
	if !loaded {
		f.changed()
	}
	return actual, loaded
}

func (f *filed) LoadAndDelete(key any) (any, bool) {
	v, loaded := f.m.LoadAndDelete(key)
	if loaded {
		f.changed()
	}
	return v, loaded
}

// everyone is the filed sessions, each once, as they stood at a count of the
// changes. Its list is never changed once made, so a walk over it takes no
// lock, and sessions may come and go meanwhile.
type everyone struct {
	at   uint64
	list []*Session
}

// all is every session, each once, though it be filed under two keys. Not to be
// changed. The list is made again at the first call after a session came or
// went: the walks over it are made many times a turn (a cast, a swing, each
// told to those who see it), and over the map itself they were an eighth of
// the world's turn at 530 players (2026-12-27).
func (m *Manager) all() []*Session {
	changes := m.sessions.changes.Load() // before the walk: a change during it is seen by the next call
	if e := m.every.Load(); e != nil && e.at == changes {
		return e.list
	}
	var list []*Session
	seen := map[*Session]bool{}
	m.sessions.Range(func(_, value any) bool {
		if s := value.(*Session); !seen[s] {
			seen[s] = true
			list = append(list, s)
		}
		return true
	})
	m.every.Store(&everyone{at: changes, list: list})
	return list
}

// index is the sessions by what a lookup asks for. Its maps and lists are
// never changed once made: a change makes new ones, so a caller may keep
// reading the ones it was given.
type index struct {
	mu       sync.Mutex
	made     bool
	at       uint64 // indexChanges when it was made
	byEntity map[uint32][]*Session
	byChar   map[uint32][]*Session
	byAddr   map[string][]*Session
}

// current returns the index of the sessions as they stand.
func (m *Manager) current() (byEntity, byChar map[uint32][]*Session, byAddr map[string][]*Session) {
	x := &m.idx
	x.mu.Lock()
	defer x.mu.Unlock()
	// read before the walk: a change during it is seen by the next lookup
	if changes := indexChanges.Load(); !x.made || x.at != changes {
		x.byEntity = map[uint32][]*Session{}
		x.byChar = map[uint32][]*Session{}
		x.byAddr = map[string][]*Session{}
		seen := map[*Session]bool{}
		m.sessions.Range(func(key, value any) bool {
			s := value.(*Session)
			addr := key.(SessionKey).Addr
			x.byAddr[addr] = append(x.byAddr[addr], s)
			if seen[s] {
				return true // filed under two keys (a master session's routing)
			}
			seen[s] = true
			if e, keyed := s.ECSEntity().(Keyed); keyed {
				if entityID, charID, ok := e.SessionKeys(); ok {
					x.byEntity[entityID] = append(x.byEntity[entityID], s)
					x.byChar[charID] = append(x.byChar[charID], s)
				}
			}
			return true
		})
		x.made, x.at = true, changes
	}
	return x.byEntity, x.byChar, x.byAddr
}

// OfEntity is the sessions whose player has the entity id. Not to be changed.
func (m *Manager) OfEntity(entityID uint32) []*Session {
	if m == nil {
		return nil
	}
	byEntity, _, _ := m.current()
	return byEntity[entityID]
}

// OfCharacter is the sessions whose player is the character. Not to be changed.
func (m *Manager) OfCharacter(charID uint32) []*Session {
	if m == nil {
		return nil
	}
	_, byChar, _ := m.current()
	return byChar[charID]
}

// atAddr is the sessions filed under the address. Not to be changed.
func (m *Manager) atAddr(addr string) []*Session {
	_, _, byAddr := m.current()
	return byAddr[addr]
}

// held is a value of a session that every walk over the sessions reads: kept
// apart from the session's lock.
type held struct{ v atomic.Pointer[any] }

func (h *held) store(v any) { h.v.Store(&v) }

func (h *held) load() any {
	if v := h.v.Load(); v != nil {
		return *v
	}
	return nil
}
