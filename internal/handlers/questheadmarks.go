package handlers

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Quest marks over the NPCs' heads (a GM's petition 1813,
// 2026-11-12: "Add the ability for us to add yellow ! and ? over NPCs in
// game, visible to the player, if they toggle it on or we turn it on by
// default. The exclamation point over their head should only happen if
// there's a quest they can log right then, and the question mark if there's a
// quest they can progress right then such as via a turn in or completion").
// Beside the map's marks (questmarks.go), which a client draws on its map,
// these are drawn over the NPC itself by a client that asks
// (protocol.OpcodeQuestHeadMarksOffer; vanilla's Extended > UI > HUD > Quest
// Markers). For one player:
//
//   - "!" over a giver of a quest the player may take now (mayTakeLocked:
//     enabled, its levels, classes and races, the quests it requires
//     finished, its standings, neither under way nor finished unless
//     repeatable, a hand-in's items held), told apart where every one of the
//     giver's may be done again (entity.QuestMarkRepeat: the owner, 2027-01-01,
//     "use a blue ! for repeatable quests");
//   - "?" over the NPC of a step of a quest under way that the player can do
//     there now: a talk step, or a show or give step with its items and tunar
//     held (lackingLocked), its giver willing (giverWontDeal); a step pinned
//     to one spawn marks that spawn alone. And over a giver of a quest the
//     player may take whose first step hands that giver items the player
//     holds now (readyHandInLocked's: a turn-in), in place of its "!".
//
// "?" goes before "!" at one NPC. Which quests are marked is the server's:
// quests.markers "flagged" (the default) the quests of table questmarks, "all"
// every quest (a "!" only near the player's level or for a class's own quest,
// as the map's markNear), "off" none, and no offer is made. The marks are worked out
// by name in the engine, never per tick: when the quests change (a quest
// taken, a step done, a kill counted, a GM's edit: nudge), when the player's
// level, class, race, tunar or pack changes, and every headEvery besides (a
// standing changed by a kill), then given the World (entity/questheadmarks.go),
// which sends each client the marks of the NPCs it has in view whenever that
// set changes: an NPC coming into view gets its mark there. A PS2 never asks
// and is sent nothing.

// headEvery is how long a set of marks stands without anything it hangs on
// changing before it is worked out again (a standing moves on a kill).
const headEvery = 30 * time.Second

// The modes of quests.markers.
const (
	headFlagged int32 = iota // the quests of table questmarks
	headAll                  // every quest
	headOff                  // none, no offer
)

// questHeadMode is quests.markers (SetQuestHeadMarks).
var questHeadMode atomic.Int32

// SetQuestHeadMarks is quests.markers: "flagged" or "" the quests of table
// questmarks, "all" every quest, "off" none. Another word is an error.
func SetQuestHeadMarks(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "flagged":
		questHeadMode.Store(headFlagged)
	case "all":
		questHeadMode.Store(headAll)
	case "off":
		questHeadMode.Store(headOff)
	default:
		return fmt.Errorf("%q is not flagged, all or off", mode)
	}
	return nil
}

// QuestHeadMarksMode is quests.markers as set, in a word.
func QuestHeadMarksMode() string {
	switch questHeadMode.Load() {
	case headAll:
		return "all"
	case headOff:
		return "off"
	default:
		return "flagged"
	}
}

// questHeadLayout is the layout of OpcodeQuestHeadMarks the offer names.
const questHeadLayout = 1

// buildQuestHeadMarksOffer is OpcodeQuestHeadMarksOffer: the layout.
func buildQuestHeadMarksOffer() []byte {
	return build(protocol.OpcodeQuestHeadMarksOffer, 3, func(w *buffer.Writer) {
		w.WriteByte(questHeadLayout)
	})
}

// SendQuestHeadMarksOffer offers the session's client the marks over the
// NPCs' heads, unless quests.markers is off. A PS2 ignores it.
func SendQuestHeadMarksOffer(sess *session.Session) {
	if questHeadMode.Load() == headOff || !QoLOnFor(sess) { // and world.vanilla_ui, an [OG] character (vanillaui.go, ogaccount.go)
		return
	}
	queueReliable(sess, protocol.OpcodeQuestHeadMarksOffer, buildQuestHeadMarksOffer())
}

// QuestHeadMarksHandler takes a client's OpcodeQuestHeadMarksAnswer.
type QuestHeadMarksHandler struct {
	world *entity.World
}

// NewQuestHeadMarksHandler creates it.
func NewQuestHeadMarksHandler(w *entity.World) *QuestHeadMarksHandler {
	return &QuestHeadMarksHandler{world: w}
}

// RegisterHandlers registers it.
func (h *QuestHeadMarksHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeQuestHeadMarksAnswer, h.HandleAnswer)
}

// headAnswerRepeats is the answer of a client that draws the "!" of repeatable
// quests apart (entity.QuestMarkRepeat); one before it answers 1.
const headAnswerRepeats = 2

// HandleAnswer is OpcodeQuestHeadMarksAnswer: a u8, nonzero to be sent the
// marks (headAnswerRepeats: a repeatable quest's "!" told apart), 0 to stop (a wider answer is read by its first byte). Nothing is
// answered; on a server whose quests.markers is off it is ignored.
func (h *QuestHeadMarksHandler) HandleAnswer(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 || h.world == nil {
		log.Printf("QuestHeadMarks: short (%d bytes) from %s", len(data), sess.RemoteAddr())
		return nil
	}
	if questHeadMode.Load() == headOff {
		return nil
	}
	on := qolAnswerFor(sess, data[0] != 0)
	p := h.world.SetQuestHeadMarksWanted(sess, on, data[0] >= headAnswerRepeats)
	if p == nil {
		log.Printf("QuestHeadMarks: %s has no player in the world", sess.RemoteAddr())
		return nil
	}
	Quests().SetHeadMarks(p, on)
	log.Printf("QuestHeadMarks: %s %s", p.Name, map[bool]string{true: "draws them", false: "stopped"}[on])
	return nil
}

// SetHeadMarks has the engine work the character's marks out again at once
// (on: its client just asked) or forget them (off).
func (q *QuestEngine) SetHeadMarks(p *entity.Player, on bool) {
	if q == nil || p == nil {
		return
	}
	q.mu.Lock()
	c := q.namedLocked(p.CharServerID, p.Name)
	c.headKept, c.headSent = keptPass{}, ""
	q.mu.Unlock()
	if !on && q.gw != nil {
		q.gw.SetQuestHeadMarks(p.CharServerID, nil)
	}
	q.nudgeChar(p.CharServerID)
}

// resumeHeadMarks is a keep restart's: the client asked before it, so it is
// sent the marks again as if it had just asked (repeats: entity.QuestMarkRepeat
// told apart).
func (q *QuestEngine) resumeHeadMarks(p *entity.Player, repeats bool) {
	if q == nil || q.gw == nil || p == nil {
		return
	}
	q.gw.WantQuestHeadMarks(p, true, repeats)
	q.SetHeadMarks(p, true)
}

// headMarksOn is whether p's client asked for the marks (a keep restart keeps
// it).
func (q *QuestEngine) headMarksOn(p *entity.Player) bool {
	return q != nil && q.gw != nil && q.gw.QuestHeadMarksWanted(p)
}

// syncHeadMarks works out the marks of each character in the world whose
// client asked, when what they hang on changed (questkeptpass.go) or headEvery
// went by, and gives the World a set that differs from the last: of the
// characters named, nobody named everybody's. Off the engine's own goroutine,
// every second and at each nudge.
func (q *QuestEngine) syncHeadMarks(now time.Time, whose ...uint32) {
	if q.gw == nil || q.sessionOf == nil || q.playerOf == nil {
		return
	}
	q.eachChar(whose, func(id uint32, c *questChar) {
		sess := q.sessionOf(id)
		var p *entity.Player
		if sess != nil {
			p = q.playerOf(sess)
		}
		if p == nil || questHeadMode.Load() == headOff || !q.gw.QuestHeadMarksWanted(p) {
			if c.headSent != "" {
				q.gw.SetQuestHeadMarks(id, nil)
			}
			c.headKept, c.headSent = keptPass{}, ""
			return
		}
		k, keep := q.passNowLocked(p, c, now)
		if keep && c.headKept.stands(k, headEvery, -1) {
			return
		}
		c.headKept = k
		look := q.lookAllAt(sess)
		end := q.beginPassLocked(p)
		m := q.headMarksLocked(look, p, c)
		end()
		if s := headMarksText(m); s != c.headSent {
			c.headSent = s
			q.gw.SetQuestHeadMarks(id, m)
			log.Printf("QuestHeadMarks: %s: %s", p.Name, clip(s, 300))
		}
	})
}

// markedWithFollowUps is table questmarks' quests and every quest that follows
// one, however far down its chain (successors: the enabled quests with a giver
// that require each). a GM's petition 1875 (2026-11-13): "After
// turning in a quest, if the quest NPC has a follow up it is not showing a new
// yellow ! for the newbie quests, make sure this works for all the new player
// 1-10 quests": the table flags each race's and class's first quest
// (tools/questmarks_20261112.py), and their follow-ups, flagged by nobody, were
// shown nothing. A follow-up shows its "!" as soon as the player may take it:
// at the turn-in that finishes the quest before it (saveLocked's nudge works
// the marks out again at once), or at the level it asks.
func markedWithFollowUps(marked map[int]bool, successors map[int][]*database.Quest) map[int]bool {
	out := make(map[int]bool, len(marked))
	var walk func(id int)
	walk = func(id int) {
		for _, s := range successors[id] {
			if !out[s.ID] {
				out[s.ID] = true
				walk(s.ID)
			}
		}
	}
	for id, on := range marked {
		if on {
			out[id] = true
			walk(id)
		}
	}
	return out
}

// headShows is whether a quest is marked under quests.markers.
func (q *QuestEngine) headShows(qu *database.Quest) bool {
	if qu == nil || !qu.Enabled {
		return false
	}
	switch questHeadMode.Load() {
	case headAll:
		return true
	case headFlagged:
		return q.marked[qu.ID]
	}
	return false
}

// stepReadyLocked is whether the player can do a step of a quest under way at its
// NPC or place now: the giver willing, and a show or give step's items and tunar
// held. It is when a step's mark is a "?", over the head and on the map. Must be
// called with q.mu held.
func (q *QuestEngine) stepReadyLocked(look *factionLook, p *entity.Player, qu *database.Quest, st *database.QuestStep) bool {
	if giverWontDeal(look, qu, st) != "" {
		return false
	}
	return st.Kind != database.StepGive && st.Kind != database.StepShow || q.lackingLocked(p, st) == ""
}

// headRank is which mark an NPC of several shows: a "?" before a "!", and a
// "!" for a quest done once before a repeatable one's.
var headRank = map[byte]int{entity.QuestMarkRepeat: 1, entity.QuestMarkTake: 2, entity.QuestMarkStepRepeat: 3, entity.QuestMarkStep: 4}

// headStep is whether a mark is a "?".
func headStep(mark byte) bool {
	return mark == entity.QuestMarkStep || mark == entity.QuestMarkStepRepeat
}

// headMarksLocked is the character's marks now (its standings asked of
// look). Must be called with q.mu held.
func (q *QuestEngine) headMarksLocked(look *factionLook, p *entity.Player, c *questChar) *entity.QuestHeadMarks {
	m := &entity.QuestHeadMarks{Names: map[string]byte{}, Spawns: map[entity.EntityID]byte{}}
	put := func(name string, mark byte) {
		if k := foldName(name); k != "" && headRank[m.Names[k]] < headRank[mark] {
			m.Names[k] = mark
		}
	}
	// "?": a step of a quest under way the player can do at its NPC now
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if !q.headShows(qu) {
			continue
		}
		// its step, or each of its group's not yet done (questanyorder.go)
		for _, st := range openSteps(qu, cq) {
			if !database.AtNPC(st.Kind) || strings.TrimSpace(st.Target) == "" {
				continue
			}
			if !q.stepReadyLocked(look, p, qu, st) {
				continue
			}
			mark := entity.QuestMarkStep
			if qu.Repeatable {
				mark = entity.QuestMarkStepRepeat
			}
			if id := entity.EntityID(st.NPCID); id == 0 {
				put(st.Target, mark)
			} else if headRank[m.Spawns[id]] < headRank[mark] {
				m.Spawns[id] = mark
			}
		}
	}
	// "!": a quest to take; "?" in its place for a hand-in held now
	all := questHeadMode.Load() == headAll
	// the quests still to be asked, as the map's marks keep them (questtakecache.go)
	for _, of := range q.takesInOrderLocked(p, c, time.Now()) {
		giver := of.giver
		if headStep(m.Names[giver]) {
			continue
		}
		for _, qu := range of.quests {
			if !q.headShows(qu) || all && !markNear(p.Level, qu) {
				continue
			}
			if q.mayTakeLocked(look, p, c, qu) != "" {
				continue
			}
			mark := entity.QuestMarkTake
			if qu.Repeatable {
				mark = entity.QuestMarkRepeat
			}
			if st := qu.First(); st != nil && st.Kind == database.StepGive && len(st.Items) > 0 && foldName(st.Target) == giver &&
				q.lackingLocked(p, st) == "" {
				mark = entity.QuestMarkStep
				if qu.Repeatable {
					mark = entity.QuestMarkStepRepeat
				}
			}
			put(giver, mark)
			if headStep(mark) {
				break
			}
		}
	}
	return m
}

// headMarksText is a set of marks as one line, the same for the same set:
// "!name, ?name, ?#spawn" in order.
func headMarksText(m *entity.QuestHeadMarks) string {
	if m == nil {
		return ""
	}
	sign := map[byte]string{entity.QuestMarkTake: "!", entity.QuestMarkStep: "?", entity.QuestMarkRepeat: "!again ", entity.QuestMarkStepRepeat: "?again "}
	var out []string
	for k, v := range m.Names {
		out = append(out, sign[v]+k)
	}
	for k, v := range m.Spawns {
		out = append(out, fmt.Sprintf("%s#%d", sign[v], k))
	}
	sort.Strings(out)
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, ", ")
}
