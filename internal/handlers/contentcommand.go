package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// #content, the GMs' packs in the game (the GM panel's list_content_packs and
// set_content_pack do the same): the list, and one pack opened or closed after a
// confirmation. #contentlock off sets every lock aside for one character of the
// GM's own, to look at what is closed; on puts it back.

// The lines #content and #contentlock answer (ours).
const (
	contentUsage = "#content - the content packs; #content <pack> - what one holds; #content unlock|lock <pack> [announce], " +
		"then #content confirm; #content reload - the tables read again"
	contentNone     = "This server has no content packs: nothing is locked."
	contentNoPack   = "There is no content pack %q. #content lists them."
	contentAsk      = "%s %s (%s)?%s Say #content confirm within a minute."
	contentAsked    = "Nothing waits for a confirmation. " + contentUsage
	contentSame     = "%s is %s already."
	contentNoWorld  = "#content: this server keeps no content packs."
	contentLockUse  = "#contentlock off|on [name of a character on your account] - the content locks set aside for it, or back on"
	contentLockOff  = "Content locks are OFF for %s until #contentlock on or the server's next start. NPCs and corpses are everyone's: a locked pack's stay away."
	contentLockOn   = "Content locks are ON for %s."
	contentLockNot  = "No character %q is on your account."
	contentUnlocked = "New content is open: %s!"
)

// contentAskFor is how long #content waits for its confirmation.
const contentAskFor = time.Minute

// contentAsking is a change of a pack a GM is asked to confirm.
type contentAsking struct {
	pack     string
	locked   bool
	announce bool
	until    time.Time
}

// ContentCounts is what a pack holds, in a line: "2 worlds, 410 npcs, level cap 50".
func ContentCounts(p database.ContentPack) string {
	var out []string
	for _, k := range content.Kinds {
		n := p.Counts[k]
		switch {
		case n == 0:
		case k == content.Level:
			out = append(out, fmt.Sprintf("level cap %d", p.LevelCap))
		case k == content.Class && n > 1:
			out = append(out, fmt.Sprintf("%d classes", n))
		case n == 1:
			out = append(out, "1 "+string(k))
		default:
			out = append(out, fmt.Sprintf("%d %ss", n, k))
		}
	}
	if len(out) == 0 {
		return "nothing yet"
	}
	return strings.Join(out, ", ")
}

func lockedWord(locked bool) string {
	if locked {
		return "locked"
	}
	return "open"
}

func packTitle(p database.ContentPack) string {
	if p.Title != "" {
		return p.Title
	}
	return p.Pack
}

// SetContentPack locks or unlocks a pack as who, audited, in force at once.
// announce tells everyone in the world of one unlocked. changed is false when it
// stood so already, and nothing is done then.
func SetContentPack(db *database.SQLiteDB, gw *entity.World, sm *session.Manager, who database.GMEdit, pack string, locked, announce bool) (p database.ContentPack, changed bool, audit int64, c ContentChange, err error) {
	p, changed, audit, err = db.SetContentPack(who, pack, locked)
	if err != nil || !changed {
		return p, changed, audit, c, err
	}
	if c, err = ReloadContent(db, gw, sm); err != nil {
		return p, true, audit, c, fmt.Errorf("the pack is %s in the database, not in force: %w", lockedWord(locked), err)
	}
	log.Printf("Content: %s is %s by account %d (%s): %s", p.Pack, lockedWord(locked), who.AccountID, who.Via, c)
	if announce && !locked && sm != nil {
		Broadcast(sm, fmt.Sprintf(contentUnlocked, packTitle(p)), gmBroadcastRGB)
	}
	return p, true, audit, c, nil
}

// contentCommand is #content (gmCommands).
func (h *ChatHandler) contentCommand(sess *session.Session, args []string) {
	db := h.contentDB
	if db == nil {
		h.gmReply(sess, contentNoWorld)
		return
	}
	fail := func(err error) { h.gmReply(sess, "#content: "+err.Error()) }
	word := ""
	if len(args) > 0 {
		word = strings.ToLower(args[0])
	}
	switch word {
	case "confirm":
		h.mu.Lock()
		ask, ok := h.contentAsks[sess.AccountID()]
		delete(h.contentAsks, sess.AccountID())
		h.mu.Unlock()
		if !ok || time.Now().After(ask.until) {
			h.gmReply(sess, contentAsked)
			return
		}
		p, changed, _, c, err := SetContentPack(db, h.gameWorld, h.sessionManager, h.announceWho(sess), ask.pack, ask.locked, ask.announce)
		switch {
		case err != nil:
			fail(err)
		case !changed:
			h.gmReply(sess, fmt.Sprintf(contentSame, packTitle(p), lockedWord(p.Locked)))
		default:
			h.gmReply(sess, fmt.Sprintf("%s is %s: %s.", packTitle(p), lockedWord(p.Locked), c))
		}
		return
	case "reload":
		c, err := ReloadContent(db, h.gameWorld, h.sessionManager)
		if err != nil {
			fail(err)
			return
		}
		h.gmReply(sess, "Content packs read again: "+c.String()+".")
		for _, w := range c.Warnings {
			h.gmReply(sess, w)
		}
		return
	}
	packs, err := db.ContentPacks()
	if err != nil {
		fail(err)
		return
	}
	if len(packs) == 0 {
		h.gmReply(sess, contentNone)
		return
	}
	if word == "" {
		for _, p := range packs {
			h.gmReply(sess, fmt.Sprintf("%s [%s] %s: %s", p.Pack, lockedWord(p.Locked), packTitle(p), ContentCounts(p)))
		}
		h.gmReply(sess, contentUsage)
		return
	}
	name := args[0]
	change := word == "lock" || word == "unlock"
	if change {
		if len(args) < 2 {
			h.gmReply(sess, contentUsage)
			return
		}
		name = args[1]
	}
	i := slices.IndexFunc(packs, func(p database.ContentPack) bool { return strings.EqualFold(p.Pack, name) })
	if i < 0 {
		h.gmReply(sess, fmt.Sprintf(contentNoPack, name))
		return
	}
	p := packs[i]
	if !change {
		h.gmReply(sess, fmt.Sprintf("%s [%s] %s: %s", p.Pack, lockedWord(p.Locked), packTitle(p), ContentCounts(p)))
		if p.Note != "" {
			h.gmReply(sess, p.Note)
		}
		return
	}
	lock := word == "lock"
	if p.Locked == lock {
		h.gmReply(sess, fmt.Sprintf(contentSame, packTitle(p), lockedWord(lock)))
		return
	}
	announce := !lock && len(args) > 2 && strings.EqualFold(args[2], "announce")
	h.mu.Lock()
	if h.contentAsks == nil {
		h.contentAsks = map[int]contentAsking{}
	}
	h.contentAsks[sess.AccountID()] = contentAsking{pack: p.Pack, locked: lock, announce: announce, until: time.Now().Add(contentAskFor)}
	h.mu.Unlock()
	also, verb := "", "Open"
	if lock {
		verb = "Close"
	}
	if announce {
		also = " Everyone in the world is told."
	}
	h.gmReply(sess, fmt.Sprintf(contentAsk, verb, packTitle(p), ContentCounts(p), also))
}

// contentLockCommand is #contentlock off|on [name] (gmCommands): for the GM's
// character, or another of the same account, so one of a locked race or class can
// be let in from the one in the world.
func (h *ChatHandler) contentLockCommand(sess *session.Session, gm *entity.Player, args []string) {
	word := ""
	if len(args) > 0 {
		word = strings.ToLower(args[0])
	}
	if word == "" {
		state := fmt.Sprintf(contentLockOn, gm.Name)
		if content.Bypassed(gm.CharServerID) {
			state = fmt.Sprintf(contentLockOff, gm.Name)
		}
		h.gmReply(sess, state)
		h.gmReply(sess, contentLockUse)
		return
	}
	if word != "off" && word != "on" {
		h.gmReply(sess, contentLockUse)
		return
	}
	char, name := gm.CharServerID, gm.Name
	if len(args) > 1 {
		id, found, err := h.ownCharacter(sess, args[1])
		if err != nil {
			h.gmReply(sess, "#contentlock: "+err.Error())
			return
		}
		if id == 0 {
			h.gmReply(sess, fmt.Sprintf(contentLockNot, args[1]))
			return
		}
		char, name = id, found
	}
	off := word == "off"
	content.SetBypass(char, int64(sess.AccountID()), off)
	Quests().ContentChanged()
	featuresChanged(h.contentDB, h.gameWorld, h.sessionManager, content.Now(), char)
	log.Printf("Content: account %d (%s) set the locks %s for character %d", sess.AccountID(), gm.Name, word, char)
	if off {
		h.gmReply(sess, fmt.Sprintf(contentLockOff, name))
	} else {
		h.gmReply(sess, fmt.Sprintf(contentLockOn, name))
	}
}

// ownCharacter is a character of the session's account by name; id 0 for none.
func (h *ChatHandler) ownCharacter(sess *session.Session, name string) (id uint32, found string, err error) {
	if h.contentDB == nil {
		return 0, "", errors.New("this server keeps no characters")
	}
	err = h.contentDB.QueryRow(`SELECT serverid, charname FROM characters WHERE accountid = ? AND charname = ? COLLATE NOCASE`,
		strconv.FormatInt(int64(sess.AccountID()), 10), name).Scan(&id, &found)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	return id, found, err
}
