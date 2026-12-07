package entity

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/eqoa/server/internal/session"
)

// cmrun.go — several ranks of one mastery bought at once (jibrish, 2026-12-07,
// a level 60 paladin's ticket: setting masteries is very slow, 1,250 points
// spent a rank at a time, each with its own confirm; his ruling: build a bulk
// spend, a way to buy several ranks at once, "fill these lines to rank N").
// The World finds the mastery a player names and plans the run (PlanCMRun):
// the ranks of it the player lacks up to the one asked (else its last), in
// order, as far as its unspent points reach. The buying is the window's, a
// rank at a time (BuyCM, and the handler's book and rows: handlers/cmrun.go),
// so each rank meets the same rules, costs the same and does the same, and the
// first one refused ends the run.
//
// A mastery here is a line of ranks: a rank and every rank whose parent leads
// back to it (cmcatalog.parent: the rank before it, or for a Master Class's
// abilities the class itself), named by its first rank's mastery (else that
// rank's name). Only the ranks the player is listed count (CMList's: offered
// and unlocked, or owned).

// CMRun is a run of one mastery's ranks planned for a player (PlanCMRun).
type CMRun struct {
	// Line is the mastery's name
	Line string
	// Ranks are the ranks to buy, in order: those of the line up to the rank
	// asked that the player does not hold, as far as its unspent points reach
	Ranks []*CMRank
	// Cost is what Ranks cost together; Points the player's unspent points now
	Cost, Points int
	// Short is the first rank up to the one asked that the points do not reach
	// after Ranks, nil when they reach it
	Short *CMRank
}

// IDs are the run's ranks' ids, in order.
func (r CMRun) IDs() []int {
	out := make([]int, len(r.Ranks))
	for i, rk := range r.Ranks {
		out[i] = rk.ID
	}
	return out
}

// cmLine is a mastery as a run finds it: its first rank, its name, and the
// ranks of it the player is listed, by rank.
type cmLine struct {
	root  *CMRank
	name  string
	ranks []*CMRank
}

// cmRunCategories are the categories' words where two masteries share a name.
var cmRunCategories = [5]string{"general", "racial", "archetype", "class", "master class"}

// label is the line as a list of candidates names it: its name, and where
// another has the same name, its category and an id of it the player may type.
func (l *cmLine) label(twin bool) string {
	if !twin {
		return l.name
	}
	cat := "?"
	if c := l.root.Category; c >= 0 && c < len(cmRunCategories) {
		cat = cmRunCategories[c]
	}
	return fmt.Sprintf("%s (%s, id %d)", l.name, cat, l.ranks[0].ID)
}

// cmRootLocked is the first rank of r's line: its parents followed back while
// the catalog has them. Must be called with the lock held.
func (w *World) cmRootLocked(r *CMRank) *CMRank {
	for range 64 { // a loop a GM's edit made ends here
		pr := w.cms.byID[r.Parent]
		if r.Parent == 0 || pr == nil || pr == r {
			break
		}
		r = pr
	}
	return r
}

// cmLinesLocked is every mastery line the player is listed a rank of (CMList's
// rule), in the catalog's order. Must be called with the lock held.
func (w *World) cmLinesLocked(p *Player, k CMKnows) []*cmLine {
	byRoot := map[int]*cmLine{}
	var out []*cmLine
	for _, r := range w.cms.order {
		if _, owned := p.CMs[r.ID]; (!r.offered(p) || !r.unlockedBy(k)) && !owned {
			continue
		}
		root := w.cmRootLocked(r)
		l := byRoot[root.ID]
		if l == nil {
			name := strings.TrimSpace(root.Mastery)
			if name == "" {
				name = root.Name
			}
			l = &cmLine{root: root, name: name}
			byRoot[root.ID] = l
			out = append(out, l)
		}
		l.ranks = append(l.ranks, r)
	}
	for _, l := range out {
		sort.SliceStable(l.ranks, func(i, j int) bool {
			if l.ranks[i].Rank != l.ranks[j].Rank {
				return l.ranks[i].Rank < l.ranks[j].Rank
			}
			return l.ranks[i].ID < l.ranks[j].ID
		})
	}
	return out
}

// cmRunMostNamed is how many candidates a refusal names.
const cmRunMostNamed = 8

// findCMLine is the line text names among lines: an id of any of its ranks
// (the window's skill id), else its name in any case, else the one name that
// begins so. The refusal names the candidates when several do, and those whose
// name holds text when none does.
func findCMLine(lines []*cmLine, text string) (*cmLine, string) {
	text = strings.Join(strings.Fields(text), " ")
	if id, err := strconv.Atoi(text); err == nil {
		for _, l := range lines {
			for _, r := range l.ranks {
				if r.ID == id {
					return l, ""
				}
			}
		}
		return nil, "That mastery is not offered to you." // BuyCM's words
	}
	want := strings.ToLower(text)
	var exact, begins, holds []*cmLine
	for _, l := range lines {
		name := strings.ToLower(l.name)
		switch {
		case name == want:
			exact = append(exact, l)
		case strings.HasPrefix(name, want):
			begins = append(begins, l)
		case strings.Contains(name, want):
			holds = append(holds, l)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], ""
	case len(exact) > 1:
		return nil, fmt.Sprintf("%q is %d masteries: %s. Name one by its id.", text, len(exact), cmLineLabels(exact))
	case len(begins) == 1:
		return begins[0], ""
	case len(begins) > 1:
		return nil, fmt.Sprintf("%q begins %d masteries: %s. Say more of its name.", text, len(begins), cmLineLabels(begins))
	case len(holds) > 0:
		return nil, fmt.Sprintf("You have no mastery named %q. Did you mean %s?", text, cmLineLabels(holds))
	}
	return nil, fmt.Sprintf("You have no mastery named %q.", text)
}

// cmLineLabels names lines for a refusal, at most cmRunMostNamed of them, each
// sharing its name with another given its category and id.
func cmLineLabels(lines []*cmLine) string {
	count := map[string]int{}
	for _, l := range lines {
		count[strings.ToLower(l.name)]++
	}
	var out []string
	for i, l := range lines {
		if i == cmRunMostNamed {
			out = append(out, fmt.Sprintf("and %d more", len(lines)-i))
			break
		}
		out = append(out, l.label(count[strings.ToLower(l.name)] > 1))
	}
	return strings.Join(out, ", ")
}

// PlanCMRun plans the run of the mastery text names (findCMLine) for the
// session's player, up to its rank target (0: its last): the refusal when
// there is nothing to buy. The first rank is held to what BuyCM holds it to
// (cmBlockLocked, the points), so a run that cannot begin is refused in BuyCM's
// words; the later ranks are the points' to stop, and BuyCM's when the run is
// bought (a level, a stat or an ability a rank needs).
func (w *World) PlanCMRun(sess *session.Session, text string, target int, k CMKnows) (CMRun, string) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return CMRun{}, "You are not in the world."
	}
	if w.cms == nil {
		return CMRun{}, "No mastery can be bought here."
	}
	l, why := findCMLine(w.cmLinesLocked(p, k), text)
	if why != "" {
		return CMRun{}, why
	}
	run := CMRun{Line: l.name, Points: p.Mastery.Points}
	var asked *CMRank
	if target > 0 {
		for _, r := range l.ranks {
			if r.Rank == target {
				asked = r
				break
			}
		}
		if asked == nil {
			return run, fmt.Sprintf("%s has no rank %d offered to you: its ranks go to %d.", l.name, target, l.ranks[len(l.ranks)-1].Rank)
		}
	}
	var lack []*CMRank
	for _, r := range l.ranks {
		if target > 0 && r.Rank > target {
			break
		}
		if _, owned := p.CMs[r.ID]; !owned {
			lack = append(lack, r)
		}
	}
	if len(lack) == 0 {
		if asked != nil {
			return run, fmt.Sprintf("You already have %s.", asked.Name)
		}
		return run, fmt.Sprintf("You already have every rank of %s.", l.name)
	}
	if why := w.cmBlockLocked(p, lack[0], k); why != "" {
		return run, why
	}
	left := p.Mastery.Points
	for _, r := range lack {
		if r.Cost > left {
			run.Short = r
			break
		}
		left -= r.Cost
		run.Cost += r.Cost
		run.Ranks = append(run.Ranks, r)
	}
	if len(run.Ranks) == 0 {
		r := lack[0]
		return run, fmt.Sprintf("You need %d mastery points to buy %s: you have %d.", r.Cost, r.Name, p.Mastery.Points) // BuyCM's words
	}
	return run, ""
}
