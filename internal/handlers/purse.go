package handlers

import (
	"errors"
	"log"
	"sync"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// purse.go: a character's purse, changed and kept.
//
//   - A change goes through changePurse, never p.Tunar += n.
//   - What writes the purse with something else (a hand-in, a letter, a repair)
//     takes lockPurse, then the price, then writes heldPurse in its
//     transaction, and gives the price back when that fails.
//
// The purse lock is taken last: after bankMu, the quest engine's, the mail's and
// the trades' locks and lockBook. Under it only the World's lock, the item
// lists' own and the database are taken, never another of these.

var purseLocks sync.Map // CharServerID -> *sync.Mutex

// lockPurse locks a character's purse and returns its unlock.
func lockPurse(charID uint32) func() {
	m, _ := purseLocks.LoadOrStore(charID, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// lockPurses locks two characters' purses, in one order for everyone.
func lockPurses(a, b uint32) func() {
	if a == b {
		return lockPurse(a)
	}
	first := lockPurse(min(a, b))
	second := lockPurse(max(a, b))
	return func() { second(); first() }
}

// heldPurse is the purse the game holds for p.
func heldPurse(gw *entity.World, p *entity.Player) int {
	if gw == nil {
		return p.Tunar
	}
	return gw.PurseHeld(p)
}

// changePurse adds n (negative: takes) to the purse held; the purse after it,
// and false with nothing changed when it is short or p is no longer the
// character's player. It is not kept: savePurse, or the caller's transaction.
func changePurse(gw *entity.World, p *entity.Player, n int) (int, bool) {
	if gw != nil {
		return gw.ChangePurse(p, n)
	}
	if p.Tunar+n < 0 {
		return p.Tunar, false
	}
	p.Tunar += n
	return p.Tunar, true
}

// errPurse is a price the purse no longer covers.
var errPurse = errors.New("the purse is short")

// savePurseLocked keeps the purse held. Must be called with the character's
// purse lock held. A player whose character has come back as another is left
// out: the purse is that one's now.
func savePurseLocked(inv *database.InventoryStore, gw *entity.World, p *entity.Player) {
	if inv == nil || gw != nil && gw.PlayerReplaced(p) {
		return
	}
	purse := heldPurse(gw, p)
	if err := inv.SetPurse(p.CharServerID, purse); err != nil {
		log.Printf("tunar: saving %s's purse %d: %v", p.Name, purse, err)
	}
}

// savePurse keeps the purse held.
func savePurse(inv *database.InventoryStore, gw *entity.World, p *entity.Player) {
	defer lockPurse(p.CharServerID)()
	savePurseLocked(inv, gw, p)
}

// movePurse adds n (negative: takes) to the purse and keeps it: changePurse's
// answer.
func movePurse(inv *database.InventoryStore, gw *entity.World, p *entity.Player, n int) (int, bool) {
	defer lockPurse(p.CharServerID)()
	purse, ok := changePurse(gw, p, n)
	if ok {
		savePurseLocked(inv, gw, p)
	}
	return purse, ok
}

// sendPurse tells the client the purse held (0x0052).
func sendPurse(sess *session.Session, gw *entity.World, p *entity.Player) {
	if sess == nil {
		return
	}
	defer lockPurse(p.CharServerID)()
	queueReliable(sess, protocol.OpcodePlayerTunar, tunarPayload(heldPurse(gw, p)))
}

// readPurse reads a login's purse again once the character's new Player is in
// the world. After it the last session's Player changes and keeps nothing.
func (h *CharacterHandler) readPurse(p *entity.Player, record *database.CharacterRecord) {
	if p == nil || h.inventoryStore == nil {
		return
	}
	defer lockPurse(p.CharServerID)()
	purse, err := h.inventoryStore.PurseOf(p.CharServerID)
	if err != nil {
		log.Printf("tunar: reading %s's purse again: %v", p.Name, err)
		purse = record.Tunar
	}
	h.gameWorld.ReadPurse(p, purse)
}
