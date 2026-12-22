package handlers

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The content packs (package content, whose doc lists every gate; tables
// contentpacks and contentlocks) at the handlers' gates, and putting a change of
// them in force with the server running: ReloadContent, which the GM panel's
// operations, a revert of one, the #content command and the start all go
// through.

// lockedLine is what a player is told of a thing a locked pack holds.
const lockedLine = "%s is not open on this server yet (%s)."

// charOfSession is the session's character for a lock's bypass; 0 for none.
func charOfSession(sess *session.Session) uint32 {
	if sess == nil {
		return 0
	}
	return sess.CharacterServerID()
}

// WorldLocked is whether a locked pack closes the world to the session's
// character, and the pack's title.
func WorldLocked(sess *session.Session, world uint8) (string, bool) {
	return content.LockedFor(charOfSession(sess), content.World, int64(world))
}

// closedLine is a refusal of a way into a world: that the world is locked, when
// a pack is why, else line, the refusal's own.
func closedLine(sess *session.Session, world uint8, line string) string {
	if _, locked := WorldLocked(sess, world); locked {
		return TeleportClosed(world)
	}
	return line
}

// waysLocked is what an NPC of the way out answers when a locked pack closes
// every world it goes to: the first one's line, "" when none is locked.
func waysLocked(sess *session.Session, ways []entity.CoachDest) string {
	for _, d := range ways {
		if _, locked := WorldLocked(sess, d.World); locked {
			return TeleportClosed(d.World)
		}
	}
	return ""
}

// itemLocked is whether a locked pack holds the item: a corpse's, whose loot is
// everyone's, so no character's bypass counts.
func itemLocked(p *database.ItemPatternRecord) bool {
	_, locked := content.Locked(content.Item, int64(p.PatternID))
	return locked
}

// itemsLocked is whether any item is locked at all: what lists are filtered on.
func itemsLocked() bool { return len(content.Now().Refs(content.Item)) > 0 }

// openItems is items without the locked ones; the very slice when none is locked.
func openItems(items []database.CharInventoryEntry) []database.CharInventoryEntry {
	if !itemsLocked() {
		return items
	}
	return waresBut(items, itemLocked)
}

// openChoices is a loot roll's choices without the locked ones: the rest keep
// their weights, so a locked item's share of a landed roll goes to them.
func openChoices(cs []database.LootChoice) []database.LootChoice {
	if !itemsLocked() {
		return cs
	}
	out := make([]database.LootChoice, 0, len(cs))
	for _, c := range cs {
		if !itemLocked(&c.Item.Pattern) {
			out = append(out, c)
		}
	}
	return out
}

// itemLockedFor is itemLocked for a character's own dealings (a shop, a gift, a
// craft), its GM's bypass counted.
func itemLockedFor(char uint32, patternID int) (string, bool) {
	return content.LockedFor(char, content.Item, int64(patternID))
}

// ErrItemLocked is an item not given because its content pack is locked.
var ErrItemLocked = errors.New("the item's content pack is locked")

// spellLockedFor is whether a locked pack holds the spell from the character.
func spellLockedFor(char uint32, spellID int) (string, bool) {
	return content.LockedFor(char, content.Spell, int64(spellID))
}

// recipeLocked is why the character may not learn, see or make a recipe for a
// locked pack: the recipe's own, or its product's; "" when it may.
func recipeLocked(char uint32, rec *database.CraftRecipe) string {
	title, on := content.LockedFor(char, content.Recipe, int64(rec.ID))
	if !on {
		title, on = itemLockedFor(char, rec.Product)
	}
	if !on {
		return ""
	}
	return fmt.Sprintf(lockedLine, rec.Name, title)
}

// contentRefused refuses the world to a character of a locked race or class. It
// stays on its account and in its list, its name its own. CLIENT's one line at
// character select for it is word 676: "That character is in an area of the
// world that is currently unavailable.  Please try again later."
func (h *CharacterHandler) contentRefused(sess *session.Session, record *database.CharacterRecord) bool {
	why := ""
	if title, on := content.LockedFor(uint32(record.ServerID), content.Race, int64(record.Race)); on {
		why = fmt.Sprintf("its race %d is locked (%s)", record.Race, title)
	} else if title, on := content.LockedFor(uint32(record.ServerID), content.Class, int64(record.TClass)); on {
		why = fmt.Sprintf("its class %d is locked (%s)", record.TClass, title)
	}
	if why == "" {
		return false
	}
	log.Printf("SelectedChar: REFUSED '%s' (serverID=%d) from %s: %s", record.CharName, record.ServerID, sess.RemoteAddr(), why)
	SendCharSelectNotice(sess, protocol.OpcodeCharSelectAreaUnavailable)
	sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)
	return true
}

// loginPlace is loginSpawn, a character saved in a locked world put at its bind
// point first when that is open to it: loginSpawn resumes none in a locked world
// (resumable), so one with no such bind starts where every login without a place
// does. Asked twice, since a dungeon or a home gives back where it was entered
// from, which may be locked too.
func (h *CharacterHandler) loginPlace(sess *session.Session, record *database.CharacterRecord) {
	for range 2 {
		h.openBind(sess, record)
		loginSpawn(h.gameWorld, record, sess.HoldsServerWorld, h.mainland)
		if !recordWorldLocked(record) {
			return
		}
	}
}

// recordWorldLocked is whether the character's saved world is locked to it.
func recordWorldLocked(record *database.CharacterRecord) bool {
	_, locked := content.LockedFor(uint32(record.ServerID), content.World, int64(record.World))
	return locked
}

// openBind moves a record saved in a locked world to its bind point, where that
// is a place its client can stand and is not locked itself.
func (h *CharacterHandler) openBind(sess *session.Session, record *database.CharacterRecord) {
	if !recordWorldLocked(record) || h.store == nil {
		return
	}
	b, ok, err := h.store.LoadBind(uint32(record.ServerID))
	if err != nil || !ok {
		return
	}
	at := *record
	at.X, at.Y, at.Z, at.Facing, at.World = b.X, b.Y, b.Z, b.Facing, int(b.World)
	if _, ok := resumable(&at, sess.HoldsServerWorld); !ok {
		return
	}
	log.Printf("loginSpawn: '%s' was in world %d, which is locked: its bind point by %s", record.CharName, record.World, b.Spiritmaster)
	*record = at
}

// SendHomeFromLocked sends each character standing in a world locked to it home
// (homeOf), told why: a pack locked while they were inside, or a way in none of
// the gates knew. The dead wait for their respawn, which is at home already. It
// returns how many went.
func SendHomeFromLocked(gw *entity.World, sm *session.Manager) int {
	if gw == nil || sm == nil {
		return 0
	}
	n := 0
	for _, id := range gw.PlayersInLockedWorlds() {
		sess := gw.FindSessionByEntityID(id)
		snap, ok := gw.PlayerSnapshot(id)
		if sess == nil || !ok || !sess.CharacterInWorld() || snap.IsDead() {
			continue
		}
		title, locked := content.LockedFor(snap.CharServerID, content.World, int64(snap.World))
		x, y, z, world, via, found := homeOf(gw, sess, id)
		if !locked || !found {
			continue
		}
		if _, still := WorldLocked(sess, world); still {
			continue
		}
		if TeleportOnlineCharacter(gw, sm, id, x, y, z, world) {
			SendClientMessage(sess, fmt.Sprintf(lockedLine, worldName(snap.World), title))
			log.Printf("Content: %s sent home (%s) from world %d, locked (%s)", snap.Name, via, snap.World, title)
			n++
		}
	}
	return n
}

// ContentChange is what a change of the packs came to in the running world.
type ContentChange struct {
	Held     int      `json:"npcs_held"`          // NPCs out of the world for a locked pack now
	Changed  int      `json:"npcs_changed"`       // that came in or went out at this change
	Pending  int      `json:"npcs_pending"`       // fighting or dead: they go after it
	SentHome int      `json:"sent_home"`          // characters in a world just locked
	Warnings []string `json:"warnings,omitempty"` // rows that lock nothing
}

func (c ContentChange) String() string {
	return fmt.Sprintf("%d NPCs came in or went out (%d held now, %d more once their fight or corpse is done), %d players sent home",
		c.Changed, c.Held, c.Pending, c.SentHome)
}

// contentMu keeps one change of the packs at a time.
var contentMu sync.Mutex

// ReloadContent reads the packs and puts them in force at once: what is locked,
// the NPCs in or out, the quests' offers, and whoever stands in a world now
// locked sent home.
func ReloadContent(db *database.SQLiteDB, gw *entity.World, sm *session.Manager) (ContentChange, error) {
	contentMu.Lock()
	defer contentMu.Unlock()
	var out ContentChange
	set, warn, err := db.ContentSet()
	if err != nil {
		return out, err
	}
	out.Warnings = warn
	content.Use(set)
	if gw != nil {
		out.Held, out.Changed, out.Pending = gw.ApplyContent()
	}
	Quests().ContentChanged()
	out.SentHome = SendHomeFromLocked(gw, sm)
	return out, nil
}

// contentSweepEvery is how often RunContentSweep looks.
const contentSweepEvery = 5 * time.Second

// RunContentSweep holds the NPCs of a locked pack once their fights are over and
// sends home whoever stands in a locked world, until stop closes. With nothing
// locked a round is two atomic loads.
func RunContentSweep(gw *entity.World, sm *session.Manager, stop <-chan struct{}) {
	t := time.NewTicker(contentSweepEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			if content.Now() == nil {
				continue
			}
			gw.SettleContent(now)
			SendHomeFromLocked(gw, sm)
		}
	}
}
