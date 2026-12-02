package handlers

import (
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// testerreview.go — a GM's #review of the testers' suggestions
// (testersuggest.go; jibrish, 2026-12-01: "the GM can go out to where they did
// this, use a /command to review it that spawns the mobs where they suggested,
// then approve or deny"):
//
//   - #review, a GM's or a tester's: its ghost switch (jibrish, later: "/review
//     as a toggle for gm's and testers then, and if on they can see the
//     suggestions"): on, every suggestion's ghosts (entity/ghost.go) shown to
//     the account, off, a tester's own alone. All the rest is a GM's;
//   - #reviewport (jibrish: "to teleport to pending reviews ... it takes you to
//     one, you sign off or decline it, hit it again to go"): the GM taken to
//     the next camp, oldest first, and its review opened, the switch on; a
//     camp another GM reviews skipped;
//   - #review list: the camps with suggestions waiting, each by its first
//     one's number (with a review open, its list as it is now);
//   - #review <number>, or #review here: that camp's review opened (a number
//     takes the GM there) and listed, a line each, the switch on. Nothing real
//     changes;
//   - #review approve [n ...]: every one, or those of the list's numbers, made
//     real at once, for everyone, audited as the GM's;
//   - #review deny [n ...]: the same, dropped;
//   - #review close: nothing decided, the list let go of.
//
// One its tester changed since the GM's list is not decided until the GM lists
// it again, nor is one whose creature changed since it was suggested approved.
// Two GMs may review one camp: the first decision of each stands. An approval
// is not mirrored to another shard (npcmirror.go).

const (
	// testerCampReach is how near one another one camp's suggestions are.
	testerCampReach = 150
	// testerHereReach is how near the GM #review here's camp is.
	testerHereReach = 300
)

// testerReview is one GM's open review: its suggestions as last listed, by the
// list's numbers.
type testerReview struct {
	list []reviewItem
}

type reviewItem struct {
	database.TesterSuggestion
	done bool // decided or withdrawn
}

// suggestionSpots is where s is: where its creature should stand, and stands.
func suggestionSpots(s database.TesterSuggestion) []database.NPCClone {
	var out []database.NPCClone
	if s.At != nil {
		out = append(out, *s.At)
	}
	if s.Kind != database.SuggestAdd {
		out = append(out, s.Was.At)
	}
	return out
}

// testerCamps groups suggestions, those within testerCampReach of one another
// (through others too) together, in order.
func testerCamps(all []database.TesterSuggestion) [][]database.TesterSuggestion {
	near := func(a, b database.TesterSuggestion) bool {
		for _, p := range suggestionSpots(a) {
			for _, q := range suggestionSpots(b) {
				if p.World == q.World && math.Hypot(p.X-q.X, p.Z-q.Z) <= testerCampReach {
					return true
				}
			}
		}
		return false
	}
	var camps [][]database.TesterSuggestion
	taken := make([]bool, len(all))
	for i := range all {
		if taken[i] {
			continue
		}
		taken[i] = true
		camp := []database.TesterSuggestion{all[i]}
		for k := 0; k < len(camp); k++ {
			for j := range all {
				if !taken[j] && near(camp[k], all[j]) {
					taken[j] = true
					camp = append(camp, all[j])
				}
			}
		}
		slices.SortFunc(camp, func(a, b database.TesterSuggestion) int { return int(a.ID - b.ID) })
		camps = append(camps, camp)
	}
	return camps
}

const reviewUsage = "Usage: /review (ghosts on or off), /reviewport (the next camp), /review list (what waits), " +
	"/review <number> or /review here (open one), then /review approve [n ...], /review deny [n ...], /review close"

// reviewCommand is #review (the file's doc).
func (h *ChatHandler) reviewCommand(sess *session.Session, player *entity.Player, args []string) {
	if h.camps.db == nil {
		h.gmReply(sess, "/review: no database here")
		return
	}
	h.reviews.mu.Lock()
	defer h.reviews.mu.Unlock()
	waiting, err := h.camps.db.WaitingTesterSuggestions()
	if err != nil {
		h.gmReply(sess, "/review: "+err.Error())
		return
	}
	if len(args) == 0 {
		h.reviewSwitch(sess, waiting)
		return
	}
	if !h.isGM(sess) {
		h.gmReply(sess, "/review alone turns the suggestions' ghosts on or off; a GM approves or denies them.")
		return
	}
	r := h.reviews.open[sess.AccountID()]
	word := strings.ToLower(args[0])
	n, err := strconv.ParseInt(strings.TrimPrefix(word, "#"), 10, 64)
	decide := word == "approve" || word == "deny"
	switch {
	case err == nil && len(args) == 1:
		h.reviewOpen(sess, player, waiting, n)
	case word == "here" && len(args) == 1:
		h.reviewOpen(sess, player, waiting, 0)
	case !decide && (word != "list" && word != "close" || len(args) > 1):
		h.gmReply(sess, reviewUsage)
	case word == "list" && r == nil:
		h.reviewWaiting(sess, waiting)
	case r == nil:
		h.gmReply(sess, "You have no review open. /reviewport takes you to the next camp; /review list lists them, /review <number> or /review here opens one.")
	case decide:
		h.reviewDecide(sess, player, r, word == "approve", args[1:])
	case word == "list":
		h.reviewList(sess, r, waiting)
	default:
		delete(h.reviews.open, sess.AccountID())
		h.refreshGhosts()
		h.gmReply(sess, "Review closed. What you did not decide still waits.")
	}
}

// reviewSwitch turns sess's account's ghost switch over and says so, and how
// many suggestions wait.
func (h *ChatHandler) reviewSwitch(sess *session.Session, waiting []database.TesterSuggestion) {
	if h.gameWorld == nil {
		return
	}
	on := !h.gameWorld.GhostView(sess.AccountID())
	h.gameWorld.SetGhostView(sess.AccountID(), on)
	line := fmt.Sprintf("Suggestions' ghosts off: %d suggestion(s) waiting.", len(waiting))
	if on {
		line = fmt.Sprintf("Suggestions' ghosts on: %d suggestion(s) waiting in %d camp(s).", len(waiting), len(testerCamps(waiting)))
	}
	switch {
	case h.isGM(sess) && on && len(waiting) > 0:
		line += " /reviewport takes you to the oldest; /review list lists them."
	case !h.isGM(sess) && !on:
		line += " Your own still show."
	}
	h.gmReply(sess, line+" /review again turns them "+map[bool]string{true: "off.", false: "on."}[on])
	log.Printf("Review: account %d turned the ghosts %s", sess.AccountID(), map[bool]string{true: "on", false: "off"}[on])
}

// reviewPortCommand is #reviewport: the GM taken to the next camp with
// suggestions waiting, oldest first (by its first suggestion), after the one
// its last #reviewport took it to, round again past the last; a camp another
// GM has a review of open is skipped. Its review opened, the switch on.
func (h *ChatHandler) reviewPortCommand(sess *session.Session, player *entity.Player) {
	if h.camps.db == nil {
		h.gmReply(sess, "/reviewport: no database here")
		return
	}
	h.reviews.mu.Lock()
	defer h.reviews.mu.Unlock()
	waiting, err := h.camps.db.WaitingTesterSuggestions()
	if err != nil {
		h.gmReply(sess, "/reviewport: "+err.Error())
		return
	}
	others := map[int64]bool{} // in another GM's open review
	for account, r := range h.reviews.open {
		if account == sess.AccountID() {
			continue
		}
		for _, it := range r.list {
			if !it.done {
				others[it.ID] = true
			}
		}
	}
	var camps [][]database.TesterSuggestion
	for _, camp := range testerCamps(waiting) {
		if !slices.ContainsFunc(camp, func(s database.TesterSuggestion) bool { return others[s.ID] }) {
			camps = append(camps, camp)
		}
	}
	slices.SortFunc(camps, func(a, b []database.TesterSuggestion) int { return int(a[0].ID - b[0].ID) })
	if len(camps) == 0 {
		line := "No tester suggestions are waiting."
		if len(waiting) > 0 {
			line = fmt.Sprintf("Every waiting suggestion (%d) is in another GM's review now.", len(waiting))
		}
		h.gmReply(sess, line)
		return
	}
	last := h.reviews.port[sess.AccountID()]
	next := camps[0]
	if i := slices.IndexFunc(camps, func(c []database.TesterSuggestion) bool { return c[0].ID > last }); i >= 0 {
		next = camps[i]
	}
	if h.reviews.port == nil {
		h.reviews.port = map[int]int64{}
	}
	h.reviews.port[sess.AccountID()] = next[0].ID
	if len(camps) == 1 && next[0].ID == last {
		h.gmReply(sess, "No other camp is waiting: this one again.")
	}
	h.reviewOpen(sess, player, waiting, next[0].ID)
}

// reviewWaiting lists the camps with suggestions waiting.
func (h *ChatHandler) reviewWaiting(sess *session.Session, waiting []database.TesterSuggestion) {
	if len(waiting) == 0 {
		h.gmReply(sess, "No tester suggestions are waiting for review.")
		return
	}
	camps := testerCamps(waiting)
	h.gmReply(sess, fmt.Sprintf("Tester suggestions waiting in %d camp(s). /review <number> takes you to one:", len(camps)))
	const most = 20
	for i, camp := range camps {
		if i == most {
			h.gmReply(sess, fmt.Sprintf("  ...and %d more", len(camps)-most))
			break
		}
		kinds := map[string]int{}
		var who, did []string
		for _, s := range camp {
			kinds[s.Kind]++
			if !slices.Contains(who, s.CharName) {
				who = append(who, s.CharName)
			}
		}
		for _, k := range []string{database.SuggestAdd, database.SuggestChange, database.SuggestRemove} {
			if kinds[k] > 0 {
				did = append(did, fmt.Sprintf("%d %s", kinds[k], k))
			}
		}
		at := suggestionSpots(camp[0])[0]
		h.gmReply(sess, fmt.Sprintf("  %d: %s (%.0f, %.0f): %s, by %s", camp[0].ID,
			placeName(byte(at.World), float32(at.X), float32(at.Y), float32(at.Z)), at.X, at.Z, strings.Join(did, ", "),
			strings.Join(who, " and ")))
	}
}

// reviewOpen opens the review of the camp with suggestion n, the GM taken to it,
// or (n 0) of the camp nearest the GM, within testerHereReach.
func (h *ChatHandler) reviewOpen(sess *session.Session, player *entity.Player, waiting []database.TesterSuggestion, n int64) {
	if n == 0 && player.Instance != 0 {
		h.gmReply(sess, "/review here: testers suggest nothing in an instance.")
		return
	}
	var found []database.TesterSuggestion
	var goTo database.NPCClone
	nearest := float64(testerHereReach)
	for _, camp := range testerCamps(waiting) {
		for _, s := range camp {
			if n != 0 && s.ID == n {
				found, goTo = camp, suggestionSpots(s)[0]
			}
			if n != 0 {
				continue
			}
			for _, p := range suggestionSpots(s) {
				if d := math.Hypot(p.X-float64(player.X), p.Z-float64(player.Z)); p.World == int(player.World) && d <= nearest {
					found, nearest = camp, d
				}
			}
		}
	}
	switch {
	case found == nil && n == 0:
		h.gmReply(sess, fmt.Sprintf("No tester suggestions are waiting within %d of you. /review lists them all.", testerHereReach))
		return
	case found == nil:
		h.gmReply(sess, fmt.Sprintf("No suggestion %d is waiting. /review lists them.", n))
		return
	case n != 0 && !h.teleportTo(sess, sess, player, float32(goTo.X), float32(goTo.Y), float32(goTo.Z), player.Facing, byte(goTo.World)):
		return
	}
	r := &testerReview{}
	for _, s := range found {
		r.list = append(r.list, reviewItem{TesterSuggestion: s})
	}
	if h.reviews.open == nil {
		h.reviews.open = map[int]*testerReview{}
	}
	h.reviews.open[sess.AccountID()] = r
	if h.gameWorld != nil {
		h.gameWorld.SetGhostView(sess.AccountID(), true)
	}
	h.reviewList(sess, r, waiting)
	h.gmReply(sess, "You see the ghosts; nothing is real yet. /review approve or /review deny decides them all; add list "+
		"numbers for some (/review approve 1 3). /review close leaves them waiting; /reviewport goes to the next camp.")
	log.Printf("Review: %s opened %d tester suggestion(s) from %d", player.Name, len(found), found[0].ID)
}

// reviewList lists r, each as it is in waiting now.
func (h *ChatHandler) reviewList(sess *session.Session, r *testerReview, waiting []database.TesterSuggestion) {
	left := 0
	for i := range r.list {
		it := &r.list[i]
		if it.done {
			continue
		}
		now := slices.IndexFunc(waiting, func(s database.TesterSuggestion) bool { return s.ID == it.ID })
		if now < 0 {
			it.done = true
			h.gmReply(sess, fmt.Sprintf("  %d. withdrawn or decided since", i+1))
			continue
		}
		it.TesterSuggestion = waiting[now]
		left++
		at := suggestionSpots(it.TesterSuggestion)[0]
		line := fmt.Sprintf("  %d. %s at (%.0f, %.0f, %.0f), by %s", i+1, suggestionWords(it.TesterSuggestion), at.X, at.Y, at.Z, it.CharName)
		if n := len(h.companionSpots(it.TesterSuggestion)); n > 0 {
			line += fmt.Sprintf(", with %d companion(s)", n)
		}
		if spot, name, err := h.camps.db.NPCSpotOf(it.Row); err != nil || name != it.Name ||
			it.Kind != database.SuggestAdd && spot != it.Was {
			line += " (cannot be approved: " + database.ErrSuggestionNPCChanged.Error() + ")"
		}
		h.gmReply(sess, line)
	}
	if left == 0 {
		h.gmReply(sess, "Nothing is left in this review.")
	}
	h.refreshGhosts()
}

// reviewDecide approves or denies r's suggestions of numbers (none: all left).
func (h *ChatHandler) reviewDecide(sess *session.Session, player *entity.Player, r *testerReview, approve bool, numbers []string) {
	picked := map[int]bool{}
	for _, s := range numbers {
		n, err := strconv.Atoi(strings.Trim(s, ",#."))
		if err != nil || n < 1 || n > len(r.list) || r.list[n-1].done {
			h.gmReply(sess, fmt.Sprintf("%q is not a number on this review's list: nothing done. /review list shows it.", s))
			return
		}
		picked[n-1] = true
	}
	done, left := 0, 0
	for i := range r.list {
		it := &r.list[i]
		if it.done {
			continue
		}
		if len(picked) > 0 && !picked[i] {
			left++
			continue
		}
		said, err := "", error(nil)
		if approve {
			said, err = h.approveSuggestion(sess, player, it.TesterSuggestion)
		} else {
			err = h.camps.db.EndTesterSuggestion(it.TesterSuggestion, database.SuggestDenied, player.Name)
		}
		if err != nil {
			left++
			h.gmReply(sess, fmt.Sprintf("  %d. %s: not decided: %v.", i+1, it.Name, err))
			continue
		}
		it.done = true
		done++
		if said != "" {
			h.gmReply(sess, fmt.Sprintf("  %d. %s", i+1, said))
		}
		log.Printf("Review: %s decided (approve %v) suggestion %d, %s's: %s", player.Name, approve, it.ID, it.CharName,
			suggestionWords(it.TesterSuggestion))
	}
	line := fmt.Sprintf("Denied %d suggestion(s).", done)
	if approve {
		line = fmt.Sprintf("Approved %d suggestion(s).", done)
	}
	if left == 0 {
		delete(h.reviews.open, sess.AccountID())
		line += " Nothing is left here: the review is closed."
	} else {
		line += fmt.Sprintf(" %d left: /review list shows them as they are now.", left)
	}
	h.refreshGhosts()
	h.gmReply(sess, line)
}

// approveSuggestion makes s real, in the database and the world, an add's
// companions too. It returns what to add to the reply ("" for nothing).
func (h *ChatHandler) approveSuggestion(sess *session.Session, player *entity.Player, s database.TesterSuggestion) (string, error) {
	stands := func(name string) string {
		if !h.gameWorld.SpawnOnlyNamed(name) {
			return ""
		}
		return fmt.Sprintf("tester suggestion %d of %s, a quest's or trigger's spawn (npcspawnonly): this row stands", s.ID, name)
	}
	companions := h.companionSpots(s) // found before its copy stands
	id, tables, err := h.camps.db.ApproveTesterSuggestion(s, stands(s.Name), gmEditOf(sess), player.Name)
	if err != nil {
		return "", err
	}
	var said []string
	note := func(name string, row int64, err error) {
		if err != nil {
			said = append(said, fmt.Sprintf("%s (row %d) is saved but does not show yet (at the next start): %v", name, row, err))
		}
	}
	note(s.Name, id, h.showNPCRow(id, tables))
	if s.Kind == database.SuggestChange && s.At != nil && h.gameWorld.HasNPCPath(entity.EntityID(id)) {
		said = append(said, fmt.Sprintf("%s (row %d) walks a path, which is where it was: change it in the GM panel", s.Name, id))
	}
	for _, c := range companions {
		cid, copied, err := h.camps.db.PlaceNPCRowAudited(c.row, c.at, gmEditOf(sess),
			fmt.Sprintf("%s (row %d), companion of row %d, tester suggestion %d", c.name, c.row, id, s.ID), stands(c.name))
		if err != nil {
			said = append(said, fmt.Sprintf("its companion %s is not made: %v", c.name, err))
			continue
		}
		note(c.name, cid, h.showNPCRow(cid, copied))
	}
	return strings.Join(said, "; "), nil
}
