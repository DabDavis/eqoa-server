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
// index standing.
type filed struct{ m sync.Map }

func (f *filed) Load(key any) (any, bool)       { return f.m.Load(key) }
func (f *filed) Range(fn func(key, v any) bool) { f.m.Range(fn) }

func (f *filed) Store(key, v any) {
	f.m.Store(key, v)
	indexChanges.Add(1)
}

func (f *filed) LoadOrStore(key, v any) (any, bool) {
	actual, loaded := f.m.LoadOrStore(key, v)
	if !loaded {
		indexChanges.Add(1)
	}
	return actual, loaded
}

func (f *filed) LoadAndDelete(key any) (any, bool) {
	v, loaded := f.m.LoadAndDelete(key)
	if loaded {
		indexChanges.Add(1)
	}
	return v, loaded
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
