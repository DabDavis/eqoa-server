package handlers

import (
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// cmrun.go — /mastery: several ranks of one mastery bought at once (jibrish,
// 2026-12-07, a level 60 paladin's ticket: setting masteries is very slow, as
// the window buys one rank a purchase, each with its own confirm, so 1,250
// points take over 100 confirms; his ruling: build a bulk spend, a way to buy
// several ranks at once, "fill these lines to rank N").
//
// "/mastery <name or id> [rank]" ("#mastery", and a PS2's "/t mastery ...": its
// CLIENT keeps an unknown /command to itself and sends tells) names a mastery
// by its name (any case; a name's beginning when one name alone begins so) or
// by the id of any of its ranks, and the rank to fill it to; with no rank, as
// many as the points reach. The World plans the run (entity.PlanCMRun): the
// ranks the player lacks, in order, as far as its points reach. CLIENT's own
// question box (0x0034, as every NPC's question here) names them and their
// cost and asks once: "Buy ranks 4-10 of Brawn for 700 of your 1250 mastery
// points?". Its Yes buys them only when the run is still what was asked (else
// it asks again), a rank at a time as the window buys one (buyRank,
// rankBought: the same rules, cost, rows, book and cmtaken), and stops at the
// first rank refused, saying why.
//
// What the client is told is the window's own messages, as a template's ranks
// are told (rehabtemplates.go, templateUsed): each rank's book change as its
// purchase makes it, then a Recv05 a rank (0x1402 sub-op 5, token 0) with the
// known flags in the last alone (flagsLastOf: ten ranks are nine messages of
// under 100 bytes and one of the list's size, about 2 KB, where ten purchases
// in the window carry the whole list ten times), then one line for the whole
// run in place of the window's line a rank. What the World sends at each rank
// (the HUD's bar at 60, a new stat cap or run speed) and each rank's book
// change are a single purchase's, small, and the reliable queue paces them. No Recv08: the window keeps its chains until it
// is opened again, as after a template. A PS2 needs nothing new: a chat line,
// a question box and the window's own replies.

// masteryRunWord is /mastery's word: "/mastery", "#mastery", a PS2's "/t mastery".
const masteryRunWord = "mastery"

// masteryBoxMark marks a run's question's id (boxmarks_test.go).
const masteryBoxMark = 0x79000000

// A run's words (ours). A question holds 127 characters, an answer 63.
const (
	masteryRunUsage   = "Usage: %s <name or id> [rank] - buys the ranks of a mastery you lack, up to that rank (else as many as your points reach), after one Yes."
	masteryRunAsk     = "Buy %s for %d of your %d mastery points?"
	masteryRunAskMany = "Buy %d ranks of a mastery for %d of your %d mastery points?"
	masteryRunYesOne  = "Yes, buy it"
	masteryRunYesMany = "Yes, buy them"
	masteryRunNo      = "No"
	masteryRunShort   = "Your points reach no further: %s costs %d, and you will have %d left."
	masteryRunNone    = "Nothing bought."
	masteryRunMoved   = "Something has changed since you were asked."
	masteryRunBought  = "You have bought %s for %d mastery points: %d left."
	masteryRunStopped = "Stopped at %s: %s"
	masteryRunOff     = "No mastery can be bought here."
)

// masteryRunNameMost is the most of a typed name a run reads (and says back).
const masteryRunNameMost = 63

// cmRunAsked is a run asked and not yet answered: its box, what was typed,
// and the ranks and cost it was planned to buy.
type cmRunAsked struct {
	box    uint32
	text   string
	target int
	ids    []int
	cost   int
}

// masterySpelling is /mastery as the player's client can send it.
func masterySpelling(ours bool) string {
	if ours {
		return "/" + masteryRunWord
	}
	return "/t " + masteryRunWord
}

// masteryRunLine is whether a typed line's first word is /mastery or #mastery.
func masteryRunLine(word string) bool {
	return strings.EqualFold(word, "/"+masteryRunWord) || strings.EqualFold(word, "#"+masteryRunWord)
}

// parseMasteryRun reads "<name or id> [rank]": a last word that is a number
// after a first is the rank (0: none). False when there is no name, or the
// rank is below 1.
func parseMasteryRun(rest string) (text string, target int, ok bool) {
	f := strings.Fields(rest)
	if len(f) == 0 {
		return "", 0, false
	}
	if len(f) > 1 {
		if n, err := strconv.Atoi(f[len(f)-1]); err == nil {
			if n < 1 {
				return "", 0, false
			}
			return strings.Join(f[:len(f)-1], " "), n, true
		}
	}
	return strings.Join(f, " "), 0, true
}

// RunCommand is /mastery's way in: rest names the mastery and the rank; the
// run is asked, or its usage or its refusal said.
func (h *ClassMasteryHandler) RunCommand(sess *session.Session, p *entity.Player, rest string) {
	if h == nil || h.gameWorld == nil || p == nil {
		SendErrorMessage(sess, masteryRunOff)
		return
	}
	text, target, ok := parseMasteryRun(consoleLine(rest, masteryRunNameMost))
	if !ok {
		SendClientMessage(sess, fmt.Sprintf(masteryRunUsage, masterySpelling(sess.AckMasks())))
		return
	}
	h.askRun(sess, p, text, target)
}

// askRun plans the run of the mastery text names up to rank target and asks
// it in one box; or says why there is none. A rank the points do not reach
// is said first.
func (h *ClassMasteryHandler) askRun(sess *session.Session, p *entity.Player, text string, target int) {
	run, why := h.gameWorld.PlanCMRun(sess, text, target, h.cmKnowsOf(p))
	if why == "" {
		why = h.legacyRefusal(sess, run.Ranks[0].ID) // the window's refusal of an older form's rank
	}
	if why != "" {
		SendErrorMessage(sess, why)
		return
	}
	if run.Short != nil {
		SendClientMessage(sess, fmt.Sprintf(masteryRunShort, run.Short.Name, run.Short.Cost, run.Points-run.Cost))
	}
	h.runMu.Lock()
	h.runSeq++
	box := masteryBoxMark | (h.runSeq & 0xFFFFFF)
	if h.runs == nil {
		h.runs = map[uint32]cmRunAsked{}
	}
	h.runs[p.CharServerID] = cmRunAsked{box: box, text: text, target: target, ids: run.IDs(), cost: run.Cost}
	h.runMu.Unlock()
	question, yes := runQuestion(run)
	SendQuestPopupMulti(sess, box, question, []string{yes, masteryRunNo})
}

// runQuestion is the box's question and its Yes: the ranks by name, else (a
// question past a box's 127 characters) by their count.
func runQuestion(run entity.CMRun) (string, string) {
	yes := masteryRunYesMany
	if len(run.Ranks) == 1 {
		yes = masteryRunYesOne
	}
	q := fmt.Sprintf(masteryRunAsk, runWhat(run.Line, run.Ranks), run.Cost, run.Points)
	if utf8.RuneCountInString(q) > questAskChars {
		q = fmt.Sprintf(masteryRunAskMany, len(run.Ranks), run.Cost, run.Points)
	}
	return q, yes
}

// runWhat says ranks of a mastery: one by its own name ("Brawn 3"), several
// by their ranks, "ranks 3-10 of Brawn" ("ranks 3-5, 7-10 of Brawn" past one
// held already).
func runWhat(line string, ranks []*entity.CMRank) string {
	if len(ranks) == 1 {
		return ranks[0].Name
	}
	var spans []string
	for i := 0; i < len(ranks); {
		j := i
		for j+1 < len(ranks) && ranks[j+1].Rank == ranks[j].Rank+1 {
			j++
		}
		if j == i {
			spans = append(spans, strconv.Itoa(ranks[i].Rank))
		} else {
			spans = append(spans, fmt.Sprintf("%d-%d", ranks[i].Rank, ranks[j].Rank))
		}
		i = j + 1
	}
	return fmt.Sprintf("ranks %s of %s", strings.Join(spans, ", "), line)
}

// IsMasteryRunBox reports a run's box id.
func IsMasteryRunBox(id uint32) bool { return id&0xFF000000 == masteryBoxMark }

// AnswerRun is HandleDialogueOption's for a run's box: its Yes buys the run
// when it is still the one asked (the same ranks for the same cost; else it is
// asked again as it now stands), any other answer buys nothing. It reports
// whether the box was a run's; an old one does nothing.
func (h *ClassMasteryHandler) AnswerRun(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if !IsMasteryRunBox(box) {
		return false
	}
	if h == nil || p == nil || h.gameWorld == nil {
		return true
	}
	h.runMu.Lock()
	a, ok := h.runs[p.CharServerID]
	if ok && a.box == box {
		delete(h.runs, p.CharServerID)
	}
	h.runMu.Unlock()
	if !ok || a.box != box {
		return true
	}
	if option != 0 {
		SendClientMessage(sess, masteryRunNone)
		return true
	}
	run, why := h.gameWorld.PlanCMRun(sess, a.text, a.target, h.cmKnowsOf(p))
	if why != "" {
		SendErrorMessage(sess, why)
		return true
	}
	if run.Cost != a.cost || !slices.Equal(run.IDs(), a.ids) {
		SendClientMessage(sess, masteryRunMoved)
		h.askRun(sess, p, a.text, a.target)
		return true
	}
	h.buyRun(sess, p, run)
	return true
}

// buyRun buys the run's ranks in order, each as the window buys one (buyRank,
// rankBought: the same rules and cost, its rows, its book), until one is
// refused; tells the client as the window's purchases do, a Recv05 a rank with
// the known flags in the last alone; and says in one line what was bought, and
// why the run stopped.
func (h *ClassMasteryHandler) buyRun(sess *session.Session, p *entity.Player, run entity.CMRun) {
	var bought []entity.CMResult
	var stopAt *entity.CMRank
	stop := ""
	for _, r := range run.Ranks {
		res := h.buyRank(sess, p, r.ID)
		if res.Refusal != "" {
			stopAt, stop = r, res.Refusal
			break
		}
		h.rankBought(sess, p, res)
		bought = append(bought, res)
	}
	if n := len(bought); n > 0 {
		list := h.gameWorld.CMList(sess, h.cmKnowsOf(p))
		paid := 0
		ranks := make([]*entity.CMRank, n)
		for i, res := range bought {
			queueReliable(sess, protocol.OpcodeClassMasteryServer, cmBoughtReply(0, res, flagsLastOf(i, n, list)))
			paid += res.Paid
			ranks[i] = res.Rank
		}
		after := bought[n-1].Mastery
		what := runWhat(run.Line, ranks)
		SendColoredChat(sess, fmt.Sprintf(masteryRunBought, what, paid, after.Points), 255, 255, 0)
		log.Printf("ClassMastery: %s bought %s at once for %d (%d ranks): %s", p.Name, what, paid, n, entity.MasteryLine(after))
	}
	if stopAt != nil {
		SendErrorMessage(sess, fmt.Sprintf(masteryRunStopped, stopAt.Name, stop))
	}
}
