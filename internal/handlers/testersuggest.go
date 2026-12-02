package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// testersuggest.go — the testers' (sub GMs', devcmds.go) commands #tplace,
// #tclone, #tmove, #tdelete and #troamer. A tester types them as a GM types its
// own, /place, /clone (/copy), /move, /delete and /roamer (testerAliases: the
// word is the tester's command for a tester, the GM's for a GM, gmnpcrow.go).
// jibrish, 2026-12-01: "build new commands to do it the way we like and alias it
// for the testers", then "we want them to hit the commands, but nothing spawns
// until the GM approves".
//
// Each only files a suggestion (database/testersuggest.go): nothing of the world
// or of an NPC's rows changes. It shows as a ghost (entity/ghost.go) to its
// tester, and to every GM and tester whose /review switch is on (jibrish, later
// that day; testerreview.go), never a player: the
// creature where it should stand, or, to be taken out or to wander otherwise,
// its name alone over its spot. The real creature goes on as it is. On its own
// ghost, a tester's /move and /roamer change the suggestion, /delete withdraws
// it, and /clone suggests another like it. A tester has one suggestion a real
// creature, its last /move and /roamer or its /delete. <command> undo withdraws
// its last of that kind.

// testerAliases are the GM commands that are a tester's own when a tester types
// them.
var testerAliases = map[string]string{"#place": "#tplace", "#clone": "#tclone", "#move": "#tmove",
	"#delete": "#tdelete", "#roamer": "#troamer"}

// testerAlias is the command cmd (spelled "#copy", lower case) is for a tester.
func testerAlias(cmd string) string {
	cmd = gmAlias(cmd)
	if a, ok := testerAliases[cmd]; ok {
		return a
	}
	return cmd
}

// testerRowTell is npcRowTell for a tester's "/t <word> ...", whose every word
// may be undone.
func testerRowTell(name, body string) (string, string, bool) {
	if w := strings.ToLower(name); npcRowWords[w] && strings.EqualFold(strings.TrimSpace(body), "undo") {
		return w, "undo", true
	}
	return npcRowTell(name, body)
}

// testerKinds is the kind of suggestion each command files.
var testerKinds = map[string]string{"place": database.SuggestAdd, "clone": database.SuggestAdd,
	"move": database.SuggestChange, "roamer": database.SuggestChange, "delete": database.SuggestRemove}

// testerUndo is the command whose undo withdraws a suggestion of a kind, whatever
// was typed to make or change it.
var testerUndo = map[string]string{database.SuggestAdd: "/place", database.SuggestChange: "/move",
	database.SuggestRemove: "/delete"}

// testerTellEvery is how often the GMs are told that one tester is suggesting.
const testerTellEvery = 10 * time.Minute

// testerReviews are the GMs' open reviews, an account's one, and when the GMs
// were last told of each tester. mu is held through every tester's command and
// #review, and taken before the world's lock, never under it.
type testerReviews struct {
	mu   sync.Mutex
	open map[int]*testerReview
	told map[int]time.Time
	port map[int]int64 // the camp each GM's last #reviewport took it to, by its first suggestion
}

// ghostsEach is how many ghosts a suggestion may have: its own and its
// companions'. A ghost's ID is its suggestion's times this, and which it is.
const ghostsEach = 16

// refreshGhosts makes every waiting suggestion's ghosts, shown to the GMs and
// testers whose /review switch is on, and each to its own tester
// (entity/ghost.go; reviews.mu held).
func (h *ChatHandler) refreshGhosts() {
	if h.camps.db == nil || h.gameWorld == nil {
		return
	}
	waiting, err := h.camps.db.WaitingTesterSuggestions()
	if err != nil {
		log.Printf("Tester suggestions: ghosts not shown: %v", err)
		return
	}
	npcs := database.NewNPCStore(h.camps.db)
	var ghosts []entity.Ghost
	for _, s := range waiting {
		n := uint32(0)
		show := func(row int64, label string, at database.NPCClone, mark bool) {
			rec, err := npcs.GetNPCHiddenToo(row)
			if err != nil || n == ghostsEach {
				return // its row is gone: the review says so
			}
			line := "Suggested by " + s.CharName
			if label != "" {
				line = label + ", by " + s.CharName
			}
			class, _ := npcs.NPCClassOf(rec.NPCName)
			rec.World, rec.Facing = at.World, at.Facing
			rec.XCoord, rec.YCoord, rec.ZCoord = float32(at.X), float32(at.Y), float32(at.Z)
			if mark {
				rec.NPCName = "[" + label + "] " + rec.NPCName
			} else {
				rec.NPCName = ghostName(rec.NPCName)
			}
			ghosts = append(ghosts, entity.Ghost{ID: uint32(s.ID)*ghostsEach + n, Rec: *rec, Class: class, Mark: mark,
				Line: line, Owner: s.AccountID})
			n++
		}
		switch {
		case s.Kind == database.SuggestRemove:
			show(s.Row, "Remove", s.Was.At, true)
		case s.At == nil:
			show(s.Row, "Wander", s.Was.At, true)
		case s.Kind == database.SuggestChange:
			show(s.Row, "Move", *s.At, false)
		default:
			show(s.Row, "", *s.At, false)
			for _, c := range h.companionSpots(s) {
				show(c.row, "", c.at, false)
			}
		}
	}
	h.gameWorld.SetGhosts(ghosts)
}

type companionSpot struct {
	row  int64
	name string
	at   database.NPCClone
}

// companionSpots is where the companions of an add come beside it, as a GM's
// /place has them (entity/gmcompanions.go).
func (h *ChatHandler) companionSpots(s database.TesterSuggestion) []companionSpot {
	if s.Kind != database.SuggestAdd || s.At == nil {
		return nil
	}
	facing := float32(s.At.Facing) / 256 * 2 * math.Pi
	var out []companionSpot
	for _, c := range h.gameWorld.CompanionSpots(entity.EntityID(s.Row), float32(s.At.X), float32(s.At.Y), float32(s.At.Z),
		facing, uint8(s.At.World)) {
		out = append(out, companionSpot{int64(c.Row), c.Name, database.NPCClone{World: s.At.World, X: float64(c.X),
			Y: float64(c.Y), Z: float64(c.Z), Facing: facingByte(float64(c.Facing))}})
	}
	return out
}

// testerCommand runs a tester's command cmd.
func (h *ChatHandler) testerCommand(sess *session.Session, player *entity.Player, cmd string, args []string) {
	word := strings.TrimPrefix(cmd, "#t")
	say := "/" + word
	if h.camps.db == nil {
		h.gmReply(sess, say+": no database here")
		return
	}
	if player.Instance != 0 {
		h.gmReply(sess, say+": not in an instance: nothing suggested.")
		return
	}
	h.reviews.mu.Lock()
	defer h.reviews.mu.Unlock()
	waiting, err := h.camps.db.WaitingTesterSuggestions()
	if err != nil {
		h.gmReply(sess, say+": "+err.Error())
		return
	}
	if len(args) == 1 && strings.EqualFold(args[0], "undo") {
		for _, s := range slices.Backward(waiting) {
			if s.AccountID == sess.AccountID() && s.Kind == testerKinds[word] {
				h.testerWithdraw(sess, player, say, s)
				return
			}
		}
		h.gmReply(sess, fmt.Sprintf("%s undo: you have no such suggestion waiting.", say))
		return
	}

	at := database.NPCClone{World: int(player.World), X: float64(player.X), Y: float64(player.Y), Z: float64(player.Z),
		Facing: facingByte(float64(player.Facing))}
	if word == "place" {
		name, src, wander, ok := h.placeSource(sess, player, args)
		if ok {
			h.testerSave(sess, player, say, database.TesterSuggestion{Kind: database.SuggestAdd, Row: src, Name: name,
				At: &at, Wander: wander})
		}
		return
	}

	var wander *database.NPCWanderSet
	bad := ""
	switch word {
	case "delete":
		if len(args) > 0 {
			bad = "Usage: /delete - suggest your target creature be taken out; on your own ghost, withdraw it; /delete undo withdraws your last /delete"
		}
	case "roamer":
		if wander, bad = roamerOption(args); bad != "" {
			bad = "roamer: " + bad
		}
	default:
		var rest []string
		if wander, rest, bad = wanderOption(args); bad != "" || len(rest) > 0 {
			bad = fmt.Sprintf("Usage: %s - suggest your target creature (or your ghost) %s where you stand, facing as you face; %s; %s undo withdraws your last",
				say, map[string]string{"move": "stands", "clone": "has a copy"}[word], wanderUsage, say)
		}
	}
	if bad != "" {
		h.gmReply(sess, bad)
		return
	}

	var s database.TesterSuggestion // what the command is on: a ghost's, or a new one of a real creature
	if gid, _, _, ok := h.gameWorld.GhostTarget(sess, player.TargetObjectID); ok {
		i := slices.IndexFunc(waiting, func(w database.TesterSuggestion) bool { return w.ID == int64(gid/ghostsEach) })
		if i < 0 {
			h.gmReply(sess, say+": that suggestion is decided already.")
			return
		}
		s = waiting[i]
		switch {
		case word == "clone":
			if wander == nil && s.Kind == database.SuggestAdd {
				wander = s.Wander
			}
			s = database.TesterSuggestion{Row: s.Row, Name: s.Name}
		case s.AccountID != sess.AccountID():
			h.gmReply(sess, fmt.Sprintf("%s: that ghost is %s's suggestion, not yours.", say, s.CharName))
			return
		case word == "delete":
			h.testerWithdraw(sess, player, say, s)
			return
		case s.Kind == database.SuggestRemove:
			h.gmReply(sess, say+": that marks a creature you want taken out. /delete on it withdraws that.")
			return
		}
	} else {
		id, rec, ok := h.npcRowTarget(sess, player, say)
		if !ok {
			return
		}
		s = database.TesterSuggestion{Row: int64(id), Name: rec.NPCName}
		if word != "clone" {
			now, name, err := h.camps.db.NPCSpotOf(s.Row)
			if err != nil {
				h.gmReply(sess, fmt.Sprintf("%s: %s's row: %v", say, rec.NPCName, err))
				return
			}
			i := slices.IndexFunc(waiting, func(w database.TesterSuggestion) bool {
				return w.AccountID == sess.AccountID() && w.Row == s.Row && w.Kind != database.SuggestAdd
			})
			if i >= 0 {
				s = waiting[i]
			}
			s.Name, s.Was = name, now
		}
	}

	switch word {
	case "clone":
		s.Kind, s.At, s.Wander = database.SuggestAdd, &at, wander
	case "delete":
		s.Kind, s.At, s.Wander = database.SuggestRemove, nil, nil
	case "move":
		s.At = &at
		if wander != nil {
			s.Wander = wander
		}
	case "roamer":
		s.Wander = wander
	}
	if word != "clone" && s.Kind != database.SuggestAdd {
		s.Kind = testerKinds[word]
	}
	h.testerSave(sess, player, say, s)
}

// testerSave files s, or the change of it, shows its ghost, and tells its
// tester, and the GMs at most once in testerTellEvery a tester.
func (h *ChatHandler) testerSave(sess *session.Session, player *entity.Player, say string, s database.TesterSuggestion) {
	changed := s.ID != 0
	s.AccountID, s.CharName = sess.AccountID(), player.Name
	if err := h.camps.db.SaveTesterSuggestion(&s); err != nil {
		h.gmReply(sess, fmt.Sprintf("%s: nothing suggested: %v.", say, err))
		return
	}
	h.refreshGhosts()
	line := fmt.Sprintf("Suggestion %d", s.ID)
	if changed {
		line += " changed"
	}
	line += ": " + suggestionWords(s) + "."
	if n := len(h.companionSpots(s)); n > 0 {
		line += fmt.Sprintf(" Its %d companion(s) come with it.", n)
	}
	if player.Flying && s.At != nil && say != "/roamer" {
		line += " (you fly: it is in the air)"
	}
	h.gmReply(sess, fmt.Sprintf("%s Its ghost shows to you, and to the GMs and testers whose /review is on: nothing changes until a GM approves it. %s undo withdraws your last like it.", line, testerUndo[s.Kind]))
	log.Printf("Tester: %s (account %d) suggestion %d rev %d: %s", player.Name, s.AccountID, s.ID, s.Rev, suggestionWords(s))
	now := time.Now()
	if now.Sub(h.reviews.told[s.AccountID]) < testerTellEvery {
		return
	}
	if h.reviews.told == nil {
		h.reviews.told = map[int]time.Time{}
	}
	h.reviews.told[s.AccountID] = now
	TellGMs(h.sessionManager, h.access, sess, fmt.Sprintf("[Review] %s is suggesting creature changes near %s: /review %d to look.",
		player.Name, placeName(player.World, player.X, player.Y, player.Z), s.ID))
}

func (h *ChatHandler) testerWithdraw(sess *session.Session, player *entity.Player, say string, s database.TesterSuggestion) {
	if err := h.camps.db.EndTesterSuggestion(s, database.SuggestWithdrawn, player.Name); err != nil {
		h.gmReply(sess, fmt.Sprintf("%s: not withdrawn: %v.", say, err))
		return
	}
	h.refreshGhosts()
	h.gmReply(sess, fmt.Sprintf("Suggestion %d withdrawn: %s.", s.ID, suggestionWords(s)))
	log.Printf("Tester: %s (account %d) withdrew suggestion %d", player.Name, s.AccountID, s.ID)
}

// ghostSuffix follows a ghost's creature's name (jibrish, 2026-12-01: "display in
// game as with mob name + Ghost"), and ghostNameMost is the bytes the entity
// channel carries a name in (entity/statesync.go: 116-139).
const (
	ghostSuffix   = " Ghost"
	ghostNameMost = 24
)

// ghostName is the name a ghost of the creature name shows: the name, its
// trailing '$' off (as a player sees it: mobinfo.go), cut to leave room for
// ghostSuffix within ghostNameMost, and ghostSuffix.
func ghostName(name string) string {
	name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "$"))
	if room := ghostNameMost - len(ghostSuffix); len(name) > room {
		name = strings.TrimSpace(name[:room])
	}
	return name + ghostSuffix
}

// ghostTargetLine is the chat line a ghost's targeting sends (target.go): its
// target box's line (Ghost.Line) and its suggestion's number. A client draws a
// box's title under a player's name alone, never a creature's (CLIENT's
// DrawTargetInfo, mobinfo.go; the vanilla client's too), so the line goes to
// the chat as well.
func ghostTargetLine(ghostID uint32, line string) string {
	return fmt.Sprintf("[Ghost] %s (suggestion %d): only GMs and testers with /review on see it; nothing is real until a GM approves it.",
		line, ghostID/ghostsEach)
}

// showTesterGhosts is at a tester's world entry: after a restart, the ghosts.
func (h *ChatHandler) showTesterGhosts() {
	h.reviews.mu.Lock()
	defer h.reviews.mu.Unlock()
	h.refreshGhosts()
}

// suggestionWords says what s would do.
func suggestionWords(s database.TesterSuggestion) string {
	did := ""
	switch {
	case s.Kind == database.SuggestAdd:
		did = fmt.Sprintf("add %s (a copy of row %d)", s.Name, s.Row)
	case s.Kind == database.SuggestRemove:
		return fmt.Sprintf("take out %s (row %d)", s.Name, s.Row)
	case s.At == nil:
		did = fmt.Sprintf("%s (row %d)", s.Name, s.Row)
	case s.At.World != s.Was.At.World:
		did = fmt.Sprintf("move %s (row %d) here from %s", s.Name, s.Row, worldName(byte(s.Was.At.World)))
	default:
		a, b := *s.At, s.Was.At
		if d := math.Sqrt((a.X-b.X)*(a.X-b.X) + (a.Y-b.Y)*(a.Y-b.Y) + (a.Z-b.Z)*(a.Z-b.Z)); d < 0.1 {
			did = fmt.Sprintf("turn %s (row %d)", s.Name, s.Row)
		} else {
			did = fmt.Sprintf("move %s (row %d) %.1f", s.Name, s.Row, d)
		}
	}
	if s.Wander != nil {
		did += ", " + wanderWords(s.Wander)
	}
	return did
}

// showNPCRow makes npcs row id in the running world as the database has it, its
// extras in tables read again.
func (h *ChatHandler) showNPCRow(id int64, tables []string) error {
	h.reloadNPCExtras(tables)
	_, err := h.upsertRowNPC(id)
	if errors.Is(err, sql.ErrNoRows) { // hidden
		h.gameWorld.RemoveNPC(entity.EntityID(id))
		h.gameWorld.ClearNPCPath(entity.EntityID(id))
		return nil
	}
	return err
}
