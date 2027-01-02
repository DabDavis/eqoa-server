package entity

import (
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// anon.go: /anon (handlers/anon.go), a character that keeps its worn gear and
// its place to itself. An inspect of it is refused (InspectView), and its row
// on the buddy lists that hold it says AnonPlace in the last column while it
// is online. Nobody's row says a place today; a place shown there later must
// go through buddyPlaceLocked. Kept per character id by the SocialStore.

// AnonPlace is what a buddy list says for an anonymous player's place.
const AnonPlace = "ANONYMOUS"

// loadAnonLocked takes the anonymous characters from the store.
func (w *World) loadAnonLocked(ids []uint32) {
	w.social.anon = make(map[uint32]bool, len(ids))
	for _, id := range ids {
		w.social.anon[id] = true
	}
}

// Anon reports whether p is anonymous.
func (w *World) Anon(p *Player) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return p != nil && w.social.anon[p.CharServerID]
}

// SetAnon keeps whether the session's player is anonymous, and sends its row
// again to the online players who list it. The error is the store's: nothing
// has changed then.
func (w *World) SetAnon(sess *session.Session, on bool) error {
	char, name, store, ok := w.socialSelf(sess)
	if !ok {
		return nil
	}
	if err := store.SetAnon(char, on); err != nil {
		return err
	}
	w.mu.Lock()
	if w.social.anon == nil {
		w.social.anon = map[uint32]bool{}
	}
	if on {
		w.social.anon[char] = true
	} else {
		delete(w.social.anon, char)
	}
	w.mu.Unlock()
	log.Printf("Social: %s is anonymous: %v", name, on)
	if p := w.SessionPlayer(sess); p != nil {
		w.tellBuddies(p, true)
	}
	return nil
}

// buddyPlaceLocked is the last column of r's row on a buddy list.
func (w *World) buddyPlaceLocked(r database.BuddyRecord, online bool) string {
	if online && w.social.anon[r.ID] {
		return AnonPlace
	}
	return ""
}
