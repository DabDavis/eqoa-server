package handlers

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// norent.go: a login takes what a character held of the records that vanish at logout
// (database/norent.go), before the login reads its items. A character still in the world (a
// login that takes it over as it stands) has not left, so it keeps them. The player is told once
// in the world.
//
// A login within NoRentAway of the character's last logout keeps them too (a GM's PR #1, bf7400b,
// a GM's ruling of 2026-10-29: No Rent "means it vanishes if the player logs out for more
// than 5 minutes"): the logout is table charlogout's, written as a session ends and at a
// shutdown's save (network/udp/norentsave.go) and taken away at the next login. With no row (a
// crash, the first login after this came) the items go, as before it: only a logout known to be
// that recent spares them.
//
// A record whose norentvanish row has hours lasts them instead (jibrish, 2026-12-07, of Vallon's
// Blade: "so after 72 hours, no matter what, it vanishes"; database/norentlasts.go): no logout takes
// it, and each copy goes when its hours are up, at the login after (before the items are read) or,
// in the world or not, at the sweep (StartNoRentSweep) within noRentSweepEvery of them: from the
// pack (taken off first when worn, as the item menu's Destroy does) or the bank, its client told.

// NoRentAway is how long a character may be out of the world and keep its No Rent items.
const NoRentAway = 5 * time.Minute

// noRentNow is the clock a login's time away is read by (a test's to turn).
var noRentNow = time.Now

// vanished is what a login took, until its player is in the world to be told; lasted is the copies
// whose hours ran out while their holder was not in the world.
var (
	vanishedMu sync.Mutex
	vanished   = map[uint32][]string{}
	lasted     = map[uint32][]string{}
)

// noRentSweepEvery is how often the copies of the records that last their hours are looked at: one
// goes within it of its hours.
const noRentSweepEvery = time.Minute

// noRentSessionOf is the sweep's in-world session of a character (a test's to turn).
var noRentSessionOf = SessionOfCharacter

// vanishNoRent takes the character's vanishing items at its login.
func (h *CharacterHandler) vanishNoRent(serverID uint32) {
	if h.store == nil {
		return
	}
	if h.gameWorld != nil {
		if _, live := h.gameWorld.PlayerByCharacter(serverID); live {
			return
		}
	}
	h.takeLastedAtLogin(serverID)
	if at, ok, err := h.store.DB().TakeLogout(serverID); err != nil {
		log.Printf("NoRent: character %d's logout: %v", serverID, err)
	} else if away := noRentNow().Sub(at); ok && away < NoRentAway {
		log.Printf("NoRent: character %d was away %v, under %v: its No Rent items stay", serverID, away.Round(time.Second), NoRentAway)
		return
	}
	names, err := h.store.DB().VanishNoRent(serverID)
	if err != nil {
		log.Printf("NoRent: character %d: %v", serverID, err)
		return
	}
	if len(names) == 0 {
		return
	}
	log.Printf("NoRent: character %d's %q vanished at the login", serverID, names)
	vanishedMu.Lock()
	vanished[serverID] = names
	vanishedMu.Unlock()
}

// tellVanished tells a player entering the world what its login took.
func tellVanished(sess *session.Session, p *entity.Player) {
	vanishedMu.Lock()
	names := vanished[p.CharServerID]
	delete(vanished, p.CharServerID)
	ran := lasted[p.CharServerID]
	delete(lasted, p.CharServerID)
	vanishedMu.Unlock()
	if len(names) > 0 {
		SendColoredChat(sess, fmt.Sprintf("Your No Rent items vanished when you logged out: %s.", strings.Join(names, ", ")), 255, 255, 0)
	}
	if len(ran) > 0 {
		SendColoredChat(sess, lastedLine(ran), 255, 255, 0)
	}
}

// lastedLine is what a player is told of its No Rent items whose time ran out.
func lastedLine(names []string) string {
	return fmt.Sprintf("Your No Rent items' time ran out and they vanished: %s.", strings.Join(names, ", "))
}

// keepLasted keeps the names of a character's copies whose hours ran out, to tell it in the world.
func keepLasted(serverID uint32, names ...string) {
	if len(names) == 0 {
		return
	}
	vanishedMu.Lock()
	lasted[serverID] = append(lasted[serverID], names...)
	vanishedMu.Unlock()
}

// takeLastedAtLogin takes the character's copies whose hours are up (database/norentlasts.go) before
// its items are read, and keeps their names to tell it. The account's bank rows another character
// put there go at the sweep, which brings every page of the bank in step.
func (h *CharacterHandler) takeLastedAtLogin(serverID uint32) {
	due, err := h.store.DB().NoRentClocks(noRentNow())
	if err != nil {
		log.Printf("NoRent: the lasting records' clocks: %v", err)
		return
	}
	inv := h.inventoryStore
	if inv == nil {
		inv = database.NewInventoryStore(h.store.DB())
	}
	var names []string
	for _, d := range due {
		if d.ServerID != serverID {
			continue
		}
		if dropLasted(inv, d) {
			names = append(names, d.Name)
		}
	}
	keepLasted(serverID, names...)
}

// dropLasted takes a copy whose hours are up from the database, a bank row under bankMu with the
// account's pages brought to it (accountbank.go); a client is told nothing here.
func dropLasted(inv *database.InventoryStore, d database.NoRentDue) bool {
	bank := d.Location == database.LocBank || d.Location == database.LocBankKept
	if bank {
		bankMu.Lock()
		defer bankMu.Unlock()
		defer syncAccountBankOf(d.ServerID)
	}
	if err := inv.DeleteCharItem(d.ServerID, d.ItemID); err != nil {
		log.Printf("NoRent: character %d's %q (item %d), its %d hours up: %v", d.ServerID, d.Name, d.ItemID, d.Hours, err)
		return false
	}
	log.Printf("NoRent: character %d's %q (item %d) vanished, its %d hours up (held since %s)",
		d.ServerID, d.Name, d.ItemID, d.Hours, d.Since.UTC().Format(time.RFC3339))
	return true
}

// StartNoRentSweep takes, at once and every noRentSweepEvery, the copies whose hours are up
// (database/norentlasts.go): the copies held when it first runs start their hours then. It ends
// with its database (a shutdown's close).
func (h *EquipHandler) StartNoRentSweep(db *database.SQLiteDB) {
	go func() {
		t := time.NewTicker(noRentSweepEvery)
		defer t.Stop()
		for h.sweepNoRent(db, noRentNow()) {
			<-t.C
		}
	}()
}

// sweepNoRent takes every copy whose hours are up at now; false once the database is closed.
func (h *EquipHandler) sweepNoRent(db *database.SQLiteDB, now time.Time) bool {
	due, err := db.NoRentClocks(now)
	if err != nil {
		if strings.Contains(err.Error(), "database is closed") {
			return false
		}
		log.Printf("NoRent: the lasting records' clocks: %v", err)
		return true
	}
	for _, d := range due {
		h.takeLasted(d)
	}
	return true
}

// takeLasted takes one copy whose hours are up. Its holder in the world: from the pack as the item
// menu's Destroy takes it (worn, off first), from the bank as a withdrawal's 0x1250, and told at
// once; a pack row its list does not show yet is left for the next sweep. Not in the world: from the
// database, and told at its next entry.
func (h *EquipHandler) takeLasted(d database.NoRentDue) {
	if h.inventoryStore == nil {
		return
	}
	sess := noRentSessionOf(h.gameWorld, h.sessionManager, d.ServerID)
	switch {
	case sess != nil && d.Location == database.LocPack:
		l := sessionInvList(sess)
		key, ok := uint32(0), false
		if l != nil {
			key, ok = l.keyOfItem(d.ItemID)
		}
		if !ok || !h.destroy(sess, key, max(d.Stack, 1)) {
			log.Printf("NoRent: character %d's %q (item %d), its %d hours up: not taken from the pack now",
				d.ServerID, d.Name, d.ItemID, d.Hours)
			return
		}
		log.Printf("NoRent: character %d's %q (item %d) vanished in the world, its %d hours up", d.ServerID, d.Name, d.ItemID, d.Hours)
	case sess != nil && d.Location == database.LocBank:
		bankMu.Lock()
		err := h.inventoryStore.DeleteCharItem(d.ServerID, d.ItemID)
		if err == nil {
			if l := sessionBankList(sess); l != nil {
				n := max(d.Stack, 1)
				if i := l.indexOfItem(d.ItemID); i >= 0 && l.took(i, n) {
					queueReliable(sess, protocol.OpcodeRemoveBankItem, bankTookPayload(i, n))
				}
			}
		}
		syncAccountBankOf(d.ServerID) // the account's other characters (accountbank.go)
		bankMu.Unlock()
		if err != nil {
			log.Printf("NoRent: character %d's %q (item %d) in the bank, its %d hours up: %v", d.ServerID, d.Name, d.ItemID, d.Hours, err)
			return
		}
		log.Printf("NoRent: character %d's %q (item %d) vanished from the bank, its %d hours up", d.ServerID, d.Name, d.ItemID, d.Hours)
	default:
		// not in the world, or a kept row its client was never sent
		if !dropLasted(h.inventoryStore, d) {
			return
		}
		if sess == nil {
			keepLasted(d.ServerID, d.Name)
			return
		}
	}
	SendColoredChat(sess, lastedLine([]string{d.Name}), 255, 255, 0)
}
