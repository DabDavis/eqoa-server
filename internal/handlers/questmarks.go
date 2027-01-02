package handlers

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Quest marks for a client's map (protocol.OpcodeQuestMarkers, the user: "add
// quest markers for givers to the map too", "only if eligible for the
// class/level"). Once the player is in the world the server offers them (a
// u32, 1), as it offers others' power; a client that draws them answers 1 to
// have them and 0 to stop, and from then on is sent the whole set
// (OpcodeQuestMarkersData) whenever it changes:
//
//   - a giver with a quest the player may take now (mayTakeLocked: enabled,
//     its levels, its classes and races, the quests it requires finished,
//     neither under way nor finished): kind 1, "!", each such quest with its
//     levels, the start of the giver's offer and its rewards. A quest's name
//     is marked once, at its nearest giver (one quest is given in each city:
//     Armorcrafting by twelve smiths), and not at all while a quest of that
//     name is under way or finished (one finished that may be done again
//     aside); and only while its lowest level is near the player's
//     (SetQuestMarksBelow: a level 60 may take some 150 quests, three in
//     five of them for below level 50), a class's own quests aside
//     (markNear);
//   - the NPC of a step the player can do there now (talk; show or give with
//     all it asks held): kind 2, "?", with the step's journal line and what it
//     needs; a giver it is at shows no "!" besides. Until it can be done the
//     NPC is kind 4, a grey "?" (Jibrish, 2027-01-02: 'Industry standard is
//     "grey ?" for a quest completion step that you haven't done the
//     pre-requisits on', a yellow "?" "for a completion or talking to an npc
//     to move to the next step", "!" "for a new quest to accept", blue either
//     for a repeatable quest's);
//   - the vampires' bats, whose camps change places (batcarrier.go): kind 3 at
//     every place they may be at, its line that they go round and may not be there;
//   - a reach step's place (petition 1404: Totem of the Plains' cave in
//     Snowfist had no mark): kind 2, "?", at the step's spot, its journal line
//     for its name (it has no NPC; the line says where), as vanilla's own
//     guide marks one;
//   - a kill or loot step's creatures: kind 3, no "?", at the nearest of
//     their spawns (of every name the step counts), with the kills or drops
//     done of those needed;
//   - a give or show step's item the player lacks that merchants sell: kind
//     6, at the merchants the step's journal line names, else the
//     nearest of every one that sells it, the item's name for the detail
//     (questmarkssellers.go); once held, the hand-in NPC alone is marked;
//   - the travel NPC on the way to any of them: kind 5.
//
// A client from before kinds 4 to 6 draws them as it does kind 2.
//
// A client may answer with a filter (the map's quest filters,
// questmarksfilter.go): its set is then the steps under way and the filter's
// quests to take alone, at any level below the player's, and the next of each chain the player's level
// keeps from it, flagged for later.
//
// A PS2 ignores the offer and is sent nothing. Each NPC's mark is at its spawn
// (its nearest few when the name stands in more than one place); the marks
// are worked out from the engine's own state every second for the clients
// that asked, the spawns read from the World at most every half minute, and a
// set goes out only when it differs from the last one sent.

// The kinds of mark.
const (
	markTake byte = 1 // a quest to take from this NPC
	markStep byte = 2 // a step to do at this NPC
	markHunt byte = 3 // a kill or loot step's creatures
	markWait byte = 4 // a step's NPC while it cannot be done yet: a hand-in not all held
	markWay  byte = 5 // a travel NPC on the way to a step
	markSell byte = 6 // a merchant that sells what a step asks
)

// The bounds of a set, so one stays a few datagrams: marks, quests a mark,
// spawns of one name, a text's bytes and the whole body's.
const (
	maxMarks       = 40
	maxMarkQuests  = 4
	maxMarkSpots   = 2
	maxMarkText    = 140
	maxMarksBytes  = 6000
	markSpotsEvery = 30 * time.Second
)

// markBelowDefault is how far below the player's level a quest's lowest level
// may be for its "!" while world.quest_marks_below is unset.
const markBelowDefault = 10

// questMarksBelow is world.quest_marks_below (SetQuestMarksBelow).
var questMarksBelow atomic.Int64

// SetQuestMarksBelow is world.quest_marks_below: how many levels below the
// player's a quest's lowest level may be for its giver's "!" (a quest with
// none is a level 1 quest). Unset or 0, markBelowDefault; below 0, any: every
// quest the player may take is marked, however far below its level.
func SetQuestMarksBelow(n int) { questMarksBelow.Store(int64(n)) }

// QuestMarksBelow is the levels SetQuestMarksBelow set (markBelowDefault for
// unset), or -1 for any.
func QuestMarksBelow() int {
	switch n := int(questMarksBelow.Load()); {
	case n < 0:
		return -1
	case n == 0:
		return markBelowDefault
	default:
		return n
	}
}

// markLevelNear is whether a quest of lowest level min is near enough a
// player of level level for its "!" (SetQuestMarksBelow).
func markLevelNear(level, min int) bool {
	n := QuestMarksBelow()
	return n < 0 || max(min, 1) >= level-n
}

// classQuest is whether a quest is a class's own: for some classes and fewer
// than eight (a quest for eight or more is one for nearly everybody).
func classQuest(qu *database.Quest) bool {
	return len(qu.Classes) > 0 && len(qu.Classes) < 8
}

// markNear is whether a quest has its "!" for a player of level level: its
// lowest level near enough (markLevelNear), or a class's own quest however far
// below. Each of those opens the next of its chain, so a player who fell
// behind saw no mark for the one quest that held up all the others: an elf
// wizard of level 18 with the level 7 quest still to do (Live petition 7868).
// A player may take one or two of them at a time: no crowd of marks.
func markNear(level int, qu *database.Quest) bool {
	return classQuest(qu) || markLevelNear(level, qu.MinLevel)
}

// questMark is one mark.
type questMark struct {
	kind   byte
	world  uint8
	x, z   float32
	npc    string
	quests []markQuest
	// dist is its distance from the player in the player's world (-1 in
	// another), for the order
	dist float32
	// turns: a place of the vampires' bats, which change places
	// (batcarrier.go): every one is marked, past the set's bounds
	turns bool
}

// markQuest is one quest's lines on a mark: its name and levels, the line
// (the offer's start, or the step's journal line) and the detail (its
// rewards, or what the step needs).
type markQuest struct {
	name     string
	min, max int
	line     string
	detail   string
	// ability: the quest gives the player's class an ability (abilityFor),
	// flagged after the set for a client to mark it apart (petition 2285)
	ability bool
	// later: a filter's quest the player's level alone keeps from it, to be
	// taken at its lowest level (questmarksfilter.go), flagged after the set
	later bool
	// side: whose people give it (questSide), flagged after the set for the
	// client to say
	side entity.Side
	// repeat: a quest that may be done again, flagged after the set for a
	// client to draw its "!" and "?" apart
	repeat bool
}

// reSideSource finds the side in a quest's source ("30,40,49/group-5-evil/").
var reSideSource = regexp.MustCompile(`[/-](good|evil)[/-]`)

// questSide is whether a quest is the good's, the evil's or anyone's: its
// giver's people's (entity.World.SideOf), else what its source says; unknown
// where neither tells.
func (q *QuestEngine) questSide(qu *database.Quest) entity.Side {
	if q.gw != nil {
		if s := q.gw.SideOf(strings.TrimSpace(qu.Giver)); s != entity.SideUnknown {
			return s
		}
	}
	if m := reSideSource.FindStringSubmatch(qu.Source); m != nil {
		if m[1] == "evil" {
			return entity.SideEvil
		}
		return entity.SideGood
	}
	return entity.SideUnknown
}

// questText is a quest's words for the marks, made when the quests are read
// (Reload): the start of its offer, its rewards in all (and for each class
// its steps reward besides, its own and the class's), and each step's needs
// (items and tunar), with the items' and spells' names.
type questText struct {
	offer   string
	rewards string
	byClass map[int]string
	needs   map[int]string
	// ability is whether it gives every class an ability (a spell, by a
	// step's rewards or one of a choice's options), abilityBy a class's
	// where its steps reward that class besides (abilityFor)
	ability   bool
	abilityBy map[int]bool
}

// abilityFor is whether the quest gives a player of a class an ability: a
// spell among its steps' rewards for the class or among a step's choice's
// options (petition 2285: "highlights the ability quest
// differently compared to other quest ... most people only do the ability
// quest anyway").
func (t *questText) abilityFor(class int) bool {
	if t == nil {
		return false
	}
	if a, ok := t.abilityBy[class]; ok {
		return a
	}
	return t.ability
}

// rewardsFor is the quest's rewards for a player of a class.
func (t *questText) rewardsFor(class int) string {
	if t == nil {
		return ""
	}
	if s, ok := t.byClass[class]; ok {
		return s
	}
	return t.rewards
}

// buildQuestMarkersOffer is OpcodeQuestMarkers from the server: a u32, 1 the
// marks, questMarksOfferFilters (2) a filter taken in the answer and
// questMarksOfferMore (4) the masteries' and the gear's among them
// (questmarksfilter.go). A client before the filters reads the u32 and
// leaves it.
func buildQuestMarkersOffer() []byte {
	return build(protocol.OpcodeQuestMarkers, 6, func(w *buffer.Writer) {
		w.WriteUint32(1 | questMarksOfferFilters | questMarksOfferMore)
	})
}

// SendQuestMarkersOffer offers the session's client the quest marks.
func SendQuestMarkersOffer(sess *session.Session) {
	if !QoLOnFor(sess) { // world.vanilla_ui, an [OG] character (vanillaui.go, ogaccount.go)
		return
	}
	queueReliable(sess, protocol.OpcodeQuestMarkers, buildQuestMarkersOffer())
}

// QuestMarkersHandler takes a client's OpcodeQuestMarkers: whether it wants
// the marks.
type QuestMarkersHandler struct {
	world *entity.World
}

// NewQuestMarkersHandler creates the quest marks handler.
func NewQuestMarkersHandler(w *entity.World) *QuestMarkersHandler {
	return &QuestMarkersHandler{world: w}
}

// RegisterHandlers registers the quest marks handler.
func (h *QuestMarkersHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeQuestMarkers, h.HandleQuestMarkers)
}

// HandleQuestMarkers makes the client's answer its character's: a u32,
// nonzero to be sent the marks, 0 to stop; its second byte the map's quest
// filter (questmarksfilter.go: markFilter*, 0 every quest). Nothing is
// answered.
func (h *QuestMarkersHandler) HandleQuestMarkers(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 4 || h.world == nil {
		log.Printf("QuestMarkers: short (%d bytes) from %s", len(data), sess.RemoteAddr())
		return nil
	}
	v := binary.LittleEndian.Uint32(data[:4])
	on := qolAnswerFor(sess, v != 0)
	filter := uint8(v>>8) & markFiltersAll
	p := h.world.SessionPlayer(sess)
	q := Quests()
	if p == nil || q == nil {
		log.Printf("QuestMarkers: %s has no player in the world, or no quests run", sess.RemoteAddr())
		return nil
	}
	q.SetMarkersFiltered(sess, p, on, filter)
	switch {
	case on && filter != 0:
		log.Printf("QuestMarkers: %s draws them, filter %#x", p.Name, filter)
	default:
		log.Printf("QuestMarkers: %s %s", p.Name, map[bool]string{true: "draws them", false: "stopped"}[on])
	}
	return nil
}

// SetMarkers makes the character's client have the marks (on) or stop (off),
// every quest's; on, its set goes out at once whatever was sent before.
func (q *QuestEngine) SetMarkers(sess *session.Session, p *entity.Player, on bool) {
	q.SetMarkersFiltered(sess, p, on, 0)
}

// SetMarkersFiltered is SetMarkers with the map's quest filter
// (questmarksfilter.go; 0 every quest).
func (q *QuestEngine) SetMarkersFiltered(sess *session.Session, p *entity.Player, on bool, filter uint8) {
	if q == nil || p == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	c.marksOn, c.marksSent, c.marksFilter = on, "", filter&markFiltersAll
	if !on {
		c.marksFilter = 0
	}
	if on {
		q.sendMarksLocked(sess, p, c)
	}
}

// syncMarks sends each client that asked its set when it changed: of the
// characters named, nobody named everybody's. Every second, and at each nudge,
// off the engine's own goroutine.
func (q *QuestEngine) syncMarks(now time.Time, whose ...uint32) {
	if q.sessionOf == nil || q.playerOf == nil {
		return
	}
	q.eachChar(whose, func(id uint32, c *questChar) {
		if !c.marksOn {
			return
		}
		sess := q.sessionOf(id)
		if sess == nil {
			return
		}
		p := q.playerOf(sess)
		k, keep := q.passNowLocked(p, c, now)
		if len(q.spawns[id]) > 0 {
			k, keep = keptPass{}, false // its own spawns are marked where they walk
		}
		if keep && c.marksSent != "" && c.marksKept.stands(k, keptPassAge, keptPassMove) {
			return
		}
		q.sendMarksLocked(sess, p, c)
		c.marksKept = k
	})
}

// sendMarksLocked sends the character's set when it differs from the last
// one sent. Must be called with q.mu held.
func (q *QuestEngine) sendMarksLocked(sess *session.Session, p *entity.Player, c *questChar) {
	if sess == nil || p == nil {
		return
	}
	end := q.beginPassLocked(p)
	marks, ok := q.marksLocked(q.lookAllAt(sess), p, c, time.Now())
	end()
	if !ok {
		return
	}
	q.marksBody = appendQuestMarks(q.marksBody[:0], marks)
	body := q.marksBody
	if string(body) == c.marksSent {
		return
	}
	c.marksSent = string(body)
	queueReliable(sess, protocol.OpcodeQuestMarkersData, append(binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeQuestMarkersData)), body...))
}

// markSpotsLocked is where the quests' NPCs and creatures stand, by folded
// name, read from the World at most every markSpotsEvery (and after a Reload).
// Must be called with q.mu held.
func (q *QuestEngine) markSpotsLocked(now time.Time) map[string][]entity.NPCSpot {
	if q.gw == nil {
		return nil
	}
	if q.spots != nil && now.Sub(q.spotsAt) < markSpotsEvery {
		return q.spots
	}
	names := map[string]bool{}
	for _, qu := range q.cat.all {
		if !qu.Enabled {
			continue
		}
		names[foldName(qu.Giver)] = true
		for i := range qu.Steps {
			st := &qu.Steps[i]
			if database.AtNPC(st.Kind) || database.Hunts(st.Kind) {
				for _, t := range st.Targets() {
					names[foldName(t)] = true
				}
			}
			for _, h := range q.dropSteps(st, nil) {
				for _, t := range h.Targets() {
					names[foldName(t)] = true
				}
			}
			for _, t := range q.sellerNames(st) {
				names[foldName(t)] = true
			}
		}
	}
	// the travel NPCs and where their trips land, for a step in another world
	for n, rs := range wayRoutes {
		names[foldName(n)] = true
		for _, r := range rs {
			if r.Arrive != "" {
				names[foldName(r.Arrive)] = true
			}
		}
	}
	q.spots, q.spotsAt = q.gw.NPCSpotsNamed(names), now
	q.camps, q.hops = nil, nil
	return q.spots
}

// marksLocked is the player's marks, the steps' first then the quests to take
// (its standings asked of look), each in the player's world first and nearest
// first; false when the player is not in the world (dead, loading). Must be
// called with q.mu held.
func (q *QuestEngine) marksLocked(look *factionLook, p *entity.Player, c *questChar, now time.Time) ([]questMark, bool) {
	var world uint8
	var x, y, z float32
	if q.gw != nil {
		w, px, py, pz, ok := q.gw.PlayerPlace(p)
		if !ok {
			return nil, false
		}
		world, x, y, z = w, px, py, pz
	} else {
		world, x, y, z = p.World, p.X, p.Y, p.Z
	}
	eye := markEye{level: p.Level, world: world, x: x, y: y, z: z, high: true}
	spots := q.markSpotsLocked(now)
	dist := func(s entity.NPCSpot) float32 {
		if s.World != world {
			return -1
		}
		return float32(math.Hypot(float64(s.X-x), float64(s.Z-z)))
	}
	room := &q.marking
	byKey := emptied(&room.byKey)
	var marks []*questMark
	// the spots a step's mark is at: a giver there shows its "?" alone
	stepAt := emptied(&room.stepAt)
	addAt := func(kind byte, s entity.NPCSpot, mq markQuest) {
		spot := markSpotOf(s)
		if kind == markTake && stepAt[spot] {
			return
		}
		if kind == markStep {
			stepAt[spot] = true
		}
		k := markKey{kind, spot}
		m := byKey[k]
		if m == nil {
			m = &questMark{kind: kind, world: s.World, x: s.X, z: s.Z, npc: strings.TrimSpace(s.Name), dist: dist(s)}
			byKey[k] = m
			marks = append(marks, m)
		}
		if len(m.quests) < maxMarkQuests {
			m.quests = append(m.quests, mq)
		}
	}
	// a giver's: the nearest maxMarkSpots of its spawns that stand in the
	// world (its spawn-only originals only where none does); each giver's
	// worked out once a pass (the same spots, the same place: the same answer)
	giverAt := emptied(&room.giverAt)
	addGiver := func(name string, mq markQuest) { // name folded (foldName)
		if out, ok := giverAt[name]; ok {
			for _, s := range out {
				addAt(markTake, s, mq)
			}
			return
		}
		var out, orig []entity.NPCSpot
		for _, s := range spots[name] {
			if s.SpawnOnly {
				orig = append(orig, s)
			} else {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			out = orig
		}
		out = pinnedSpot(out, q.cat.giverPins[name])
		nearestFirst(out, world, x, z)
		if len(out) > maxMarkSpots {
			out = out[:maxMarkSpots]
		}
		giverAt[name] = out
		for _, s := range out {
			addAt(markTake, s, mq)
		}
	}
	var allow func(wayHop) bool // the way marks' trips the player may take, made at the first
	// the map's quest filter (questmarksfilter.go): its quests to take alone; the
	// steps under way are marked whatever it is
	filter := c.marksFilter
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil {
			continue
		}
		// its step, or each of its group's not yet done (questanyorder.go)
		for _, st := range openSteps(qu, cq) {
			mq := markQuest{name: qu.Name, side: q.questSide(qu), min: qu.MinLevel, max: qu.MaxLevel, line: st.Journal, ability: q.texts[qu.ID].abilityFor(p.Class), repeat: qu.Repeatable}
			switch {
			case database.AtNPC(st.Kind):
				mq.detail = q.texts[qu.ID].needs[st.Step]
			case st.Kind == database.StepKill:
				mq.detail = fmt.Sprintf("%s: %d of %d killed", st.TargetWords(), cq.Count, max(st.Count, 1))
			case st.Kind == database.StepLoot:
				_, need, _ := st.LootItem()
				mq.detail = fmt.Sprintf("%s: %d of %d", q.texts[qu.ID].needs[st.Step], cq.Count, need)
			case st.Kind == database.StepReach:
				// the place's name is the journal line, so the quest's own line
				// would only say it again
				mq.line = ""
			}
			// the way to a mark in another world than the player's, or in another
			// of its homes (the Homelands: coaches between them), once a travel NPC
			// (questmarkspots.go, questcoachway.go); true where there is such a one
			ways := []entity.EntityID(nil)
			wayTo := func(at []entity.NPCSpot, mq markQuest, what string) bool {
				here := wayNodeAt(world, x, z)
				if len(at) == 0 || wayNodeOf(at[0]) == here {
					return false
				}
				if allow == nil {
					allow = q.wayAllowLocked(c.serverID)
				}
				if h, ok := q.wayToLocked(spots, here, at[0], x, z, allow); ok && !slices.Contains(ways, h.from.ID) {
					ways = append(ways, h.from.ID)
					mq.line, mq.detail = st.Journal, wayLine(h, what)
					addAt(markWay, h.from, mq)
				}
				return true
			}
			if q.carrierHunt(st) { // every place the bats may be at (batcarrier.go)
				camps := q.batCampSpots(st, world, x, z)
				mq.line, mq.detail = batCampLine, batCampNote(len(camps))
				for _, s := range camps {
					addAt(markHunt, s, mq)
					byKey[markKey{markHunt, markSpotOf(s)}].turns = true
				}
				wayTo(camps, mq, "")
				continue
			}
			kind, at := q.stepSpotsFor(spots, st, c.serverID, eye)
			if kind == markStep && !q.stepReadyLocked(look, p, qu, st) {
				kind = markWait
			}
			for _, s := range at {
				addAt(kind, s, mq)
			}
			if !wayTo(at, mq, "") && len(at) > 0 {
				// the step's errand opens a far shorter way than the road: its
				// waysender too (questmarkerrand.go)
				if h, ok := q.errandWayLocked(spots, p, qu.ID, st, world, x, z, at[0]); ok {
					wq := mq
					wq.line, wq.detail = st.Journal, wayLine(h, "")
					addAt(markWay, h.from, wq)
				}
			}
			// a give step's items that creatures drop, while the player lacks
			// each: their camps too, as hunts (questmarksdrops.go; petition 3221)
			for _, h := range q.lackedDropsLocked(p, st) {
				hq := mq
				hq.detail = fmt.Sprintf("%s drops %s", h.TargetWords(), cmp.Or(q.names[h.Items[0].PatternID], "it"))
				many := len(h.Targets()) > maxDropNames
				hk, hat := q.dropSpotsFor(spots, h, c.serverID, eye)
				wayTo(hat, mq, q.names[h.Items[0].PatternID])
				for _, s := range hat {
					if many { // too many to name: the creature marked
						hq.detail = fmt.Sprintf("%s drops %s", strings.TrimSpace(s.Name), cmp.Or(q.names[h.Items[0].PatternID], "it"))
					}
					addAt(hk, s, hq)
				}
			}
			// a give or show step's item that merchants sell, while the player
			// lacks it: the merchants too (questmarkssellers.go; petitions 3825,
			// 3827)
			for _, sm := range q.sellerStepsLocked(p, st) {
				sq := mq
				sq.detail = sm.detail
				_, sat := q.stepSpotsLocked(spots, sm.step, c.serverID, world, x, z)
				if sm.nearest && len(sat) > 1 {
					sat = sat[:1] // a line naming no seller: the nearest alone (Live petition 5771)
				}
				wayTo(sat, mq, strings.TrimPrefix(sm.detail, "Sells "))
				for _, s := range sat {
					addAt(markSell, s, sq)
				}
			}
		}
	}
	// the quests to take, a name once: the names under way or finished (one
	// that may be done again aside) marked by none, and each other name by the
	// nearest of its givers (one in the player's world before one in another,
	// before one standing nowhere)
	taken := emptied(&room.taken)
	for _, cq := range c.quests {
		if qu := q.cat.byID[cq.QuestID]; qu != nil && (cq.Active() || cq.Done > 0 && !qu.Repeatable) {
			taken[q.cat.foldedName(qu)] = true
		}
	}
	giverDist := func(giver string) float32 {
		best := float32(math.MaxFloat32)
		for _, s := range spots[giver] {
			if d := dist(s); d >= 0 && d < best {
				best = d
			} else if d < 0 && best == math.MaxFloat32 {
				best = math.MaxFloat32 / 2
			}
		}
		return best
	}
	// the quests still to be asked, the rest refused by what rarely changes,
	// kept from the pass before, by giver (questtakecache.go)
	takes := q.takesInOrderLocked(p, c, now)
	byName := emptied(&room.byName)
	for _, of := range takes {
		g, d := of.giver, float32(-1)
		for _, qu := range of.quests {
			k := q.cat.foldedName(qu)
			// a quest offered at a place is marked there (questplaceoffer.go);
			// a filter's at any level below the player's
			if qu.OfferAt != nil || taken[k] || filter == 0 && !markNear(p.Level, qu) || !q.inFilterLocked(p, qu, filter) {
				continue
			}
			if d < 0 {
				d = giverDist(g) // qu.Giver folded is g (Reload)
			}
			if b, seen := byName[k]; seen && b.dist <= d {
				continue
			}
			if q.mayTakeLocked(look, p, c, qu) == "" {
				byName[k] = takeAt{qu, d}
			}
		}
	}
	chosen := emptied(&room.chosen)
	for _, b := range byName {
		chosen[b.qu.ID] = true
	}
	offers := room.offers
	for _, of := range takes {
		// in the order the giver offers them (nextOfferLocked): the ones never
		// finished first, a finished repeatable one after
		offers = offers[:0]
		for _, qu := range of.quests { // the chosen are among them
			if chosen[qu.ID] {
				offers = append(offers, qu)
			}
		}
		if len(offers) > 1 {
			slices.SortStableFunc(offers, func(a, b *database.Quest) int { return cmp.Compare(c.timesDone(a.ID), c.timesDone(b.ID)) })
		}
		for _, qu := range offers {
			t := q.texts[qu.ID]
			addGiver(of.giver, markQuest{name: qu.Name, side: q.questSide(qu), min: qu.MinLevel, max: qu.MaxLevel, line: t.offer,
				detail: filterDetail(q.filterWordsLocked(p, qu, filter), t.rewardsFor(p.Class)), ability: t.abilityFor(p.Class), repeat: qu.Repeatable})
		}
	}
	room.offers = offers
	// the quests offered at a place, at their places (questplaceoffer.go)
	q.placeMarksLocked(look, p, c, filter, taken, func(k string) bool { _, ok := byName[k]; return ok }, addAt)
	// a filter's quests for later (questmarksfilter.go): those the player's
	// level alone keeps from, a name once (none taken, finished or to take
	// now), at its nearest giver or its place, after the quests to take now
	if filter != 0 {
		later := map[string]takeAt{}
		for _, qu := range q.laterTakesLocked(p, c, now) {
			k := q.cat.foldedName(qu)
			if _, ok := byName[k]; ok || taken[k] {
				continue
			}
			d := float32(-1)
			if qu.OfferAt == nil {
				d = giverDist(foldName(qu.Giver))
			}
			if b, seen := later[k]; seen && b.dist <= d {
				continue
			}
			if q.mayTakeAtLocked(look, p, c, qu, qu.MinLevel) == "" {
				later[k] = takeAt{qu, d}
			}
		}
		var lates []*database.Quest
		for _, b := range later {
			lates = append(lates, b.qu)
		}
		sort.Slice(lates, func(i, j int) bool {
			if lates[i].MinLevel != lates[j].MinLevel {
				return lates[i].MinLevel < lates[j].MinLevel
			}
			return lates[i].ID < lates[j].ID
		})
		for _, qu := range lates {
			t := q.texts[qu.ID]
			if t == nil {
				t = &questText{}
			}
			mq := markQuest{name: qu.Name, side: q.questSide(qu), min: qu.MinLevel, max: qu.MaxLevel, line: t.offer,
				detail: filterDetail(q.filterWordsLocked(p, qu, filter), t.rewardsFor(p.Class)), ability: t.abilityFor(p.Class), later: true, repeat: qu.Repeatable}
			if pl := qu.OfferAt; pl != nil {
				if pl.World < 0 || pl.World > 255 {
					continue
				}
				name := strings.TrimSpace(qu.Giver)
				if name == "" {
					name = qu.Name
				}
				addAt(markTake, entity.NPCSpot{World: uint8(pl.World), X: pl.X, Z: pl.Z, Name: name}, mq)
				continue
			}
			addGiver(foldName(qu.Giver), mq)
		}
	}
	sort.SliceStable(marks, func(i, j int) bool {
		a, b := marks[i], marks[j]
		if (a.kind == markTake) != (b.kind == markTake) {
			return a.kind != markTake
		}
		// a filter's: the marks of quests to take now before those for later
		if a.laterOnly() != b.laterOnly() {
			return !a.laterOnly()
		}
		if (a.dist < 0) != (b.dist < 0) {
			return a.dist >= 0
		}
		return a.dist < b.dist
	})
	most := maxMarks
	for _, m := range marks {
		if m.turns {
			most++
		}
	}
	if len(marks) > most {
		marks = marks[:most]
	}
	out := make([]questMark, len(marks))
	for i, m := range marks {
		out[i] = *m
	}
	return out, true
}

// takeAt is a quest to take and how far its giver is.
type takeAt struct {
	qu   *database.Quest
	dist float32
}

// marksRoom is what marksLocked works in, emptied at each pass: some six
// hundred passes a second at six hundred players, each once with maps of its own.
type marksRoom struct {
	byKey   map[markKey]*questMark
	stepAt  map[markSpot]bool
	giverAt map[string][]entity.NPCSpot
	taken   map[string]bool
	byName  map[string]takeAt
	chosen  map[int]bool
	offers  []*database.Quest
}

// emptied is *m with nothing in it, made at the first.
func emptied[K comparable, V any](m *map[K]V) map[K]V {
	if *m == nil {
		*m = map[K]V{}
	}
	clear(*m)
	return *m
}

// laterOnly is whether every quest on the mark is for later (a filter's,
// questmarksfilter.go).
func (m *questMark) laterOnly() bool {
	for _, mq := range m.quests {
		if !mq.later {
			return false
		}
	}
	return len(m.quests) > 0
}

// markSpot is a mark's place as the marks tell two apart: its world and its
// x and z each rounded to a whole number, as fmt's "%.0f" rounds them (half to
// even; -0 apart from 0). Until 2026-11-26 the key was that text, made with
// fmt.Sprintf twice for every mark of every pass (the owner 2026-11-26, the
// marks' CPU: questtakecache.go); the same places are the same key.
type markSpot struct {
	world uint8
	x, z  uint64
}

// markKey is a mark's kind at a place.
type markKey struct {
	kind byte
	spot markSpot
}

// markSpotOf is a spot's markSpot.
func markSpotOf(s entity.NPCSpot) markSpot {
	return markSpot{s.World, markCoord(s.X), markCoord(s.Z)}
}

// markCoord is a coordinate rounded as "%.0f" rounds it, as bits: every NaN
// one ("NaN"), each infinity its own.
func markCoord(f float32) uint64 {
	v := math.RoundToEven(float64(f))
	if math.IsNaN(v) {
		return math.Float64bits(math.NaN())
	}
	return math.Float64bits(v)
}

// clip is s within n bytes, cut at a rune and marked.
func clip(s string, n int) string {
	head, end := clipped(s, n)
	return head + end
}

// clipped is clip in two parts: as much of s as is kept, and the mark ("" for a
// text kept whole).
func clipped(s string, n int) (head, end string) {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s, ""
	}
	cut := n - 3
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut]), "..."
}

// putText writes a u8 byte count and the text, clipped to maxMarkText.
func putText(b []byte, s string) []byte {
	head, end := clipped(s, maxMarkText)
	return append(append(append(b, byte(len(head)+len(end))), head...), end...)
}

// Quest flags, one u8 a quest after a set of marks or a tracker (petition
// 2285): a client that reads them marks an ability quest apart; one that
// does not stops reading at the set's end, as vanilla before them did. A
// filter's quest for later (questmarksfilter.go) has questFlagLater: its
// lowest level is when it may be taken. A quest that may be done again
// has questFlagRepeat (the owner, 2027-01-01: "use a blue ! for repeatable
// quests"; its "?" too, 2027-01-02).
const (
	questFlagAbility byte = 1
	questFlagLater   byte = 2
	questFlagRepeat  byte = 4
	questFlagGood    byte = 8 // the quest's side (questSide), none of the three unknown
	questFlagEvil    byte = 16
	questFlagNeutral byte = 32
)

// questFlags is a quest's flags byte.
func questFlags(ability bool) byte {
	if ability {
		return questFlagAbility
	}
	return 0
}

// markFlags is a mark's quest's flags byte.
func markFlags(mq markQuest) byte {
	f := questFlags(mq.ability)
	if mq.later {
		f |= questFlagLater
	}
	switch mq.side {
	case entity.SideGood:
		f |= questFlagGood
	case entity.SideEvil:
		f |= questFlagEvil
	case entity.SideNeutral:
		f |= questFlagNeutral
	}
	if mq.repeat {
		f |= questFlagRepeat
	}
	return f
}

// encodeQuestMarks is OpcodeQuestMarkersData's body: a u8 count, then each
// mark's u8 kind, u8 world, f32 x and z, the NPC's name and a u8 count of
// quests, each its name, u8 lowest and highest levels, its line and its
// detail (a text: a u8 byte count, then UTF-8); then, after the whole set,
// each of its marks' quests' u8 flags in the same order (questFlagAbility,
// questFlagLater, questFlagRepeat, its side).
// Marks past maxMarksBytes (the flags in it) are left out; the bats' places
// (questMark.turns) are not counted in it.
func encodeQuestMarks(marks []questMark) []byte { return appendQuestMarks(nil, marks) }

// appendQuestMarks is encodeQuestMarks added to out, an empty buffer.
func appendQuestMarks(out []byte, marks []questMark) []byte {
	out = append(out, 0)
	n, flags, turns := 0, 0, 0
	for _, m := range marks {
		b := out // written after the marks before it, and left off when it does not fit
		b = append(b, m.kind, m.world)
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(m.x))
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(m.z))
		b = putText(b, m.npc)
		b = append(b, byte(len(m.quests)))
		for _, mq := range m.quests {
			b = putText(b, mq.name)
			b = append(b, byte(max(0, min(255, mq.min))), byte(max(0, min(255, mq.max))))
			b = putText(b, mq.line)
			b = putText(b, mq.detail)
		}
		if m.turns {
			turns += len(b) - len(out) + len(m.quests)
		}
		if len(b)+flags+len(m.quests)-turns > maxMarksBytes || n == 255 {
			break
		}
		out = b
		n++
		flags += len(m.quests)
	}
	out[0] = byte(n)
	for _, m := range marks[:n] {
		for _, mq := range m.quests {
			out = append(out, markFlags(mq))
		}
	}
	return out
}

// itemLabels is every item record's name and wear slot, for the quests' words
// and filters: in one read, since a few thousand of them are named. One at a
// time they were 0.6 s of a start of the server and of every change to the
// quests (2026-12-29).
func (q *QuestEngine) itemLabels() map[int]database.ItemLabel {
	if q.items == nil {
		return nil
	}
	labels, err := q.items.ItemLabels()
	if err != nil {
		log.Printf("Quests: the item records' names: %v (the quests' words give their numbers)", err)
		return nil
	}
	return labels
}

// questTexts makes the quests' words for the marks: the start of each offer
// (its first line, the giver's name left off), its rewards in all, and each
// step's needs, naming items and spells from the database (when the quests
// are read: never per tick); and the names of every item a step wants, by
// patternid, for the trackers. labels is the item records' (itemLabels).
func (q *QuestEngine) questTexts(all []*database.Quest, labels map[int]database.ItemLabel) (map[int]*questText, map[int]string) {
	itemName := map[int]string{}
	nameOf := func(id int) string {
		if n, ok := itemName[id]; ok {
			return n
		}
		n := strings.TrimSpace(labels[id].Name)
		if n == "" {
			n = fmt.Sprintf("item %d", id)
		}
		itemName[id] = n
		return n
	}
	spellOf := func(id int) string {
		if q.spells != nil {
			if sp, err := q.spells.SpellPattern(id); err == nil && sp != nil && strings.TrimSpace(sp.SpellName) != "" {
				return strings.TrimSpace(sp.SpellName)
			}
		}
		return fmt.Sprintf("spell %d", id)
	}
	items := func(list []database.ItemCount) []string {
		var out []string
		for _, it := range list {
			out = append(out, countOf(max(it.Count, 1), nameOf(it.PatternID)))
		}
		return out
	}
	out := map[int]*questText{}
	for _, qu := range all {
		t := &questText{needs: map[int]string{}}
		if lines := sayLines(qu.Offer); len(lines) > 0 {
			line := lines[0]
			if i := strings.Index(line, ": "); i > 0 && i < 40 {
				line = line[i+2:] // "Captain Norgam: ..." the giver's own words
			}
			t.offer = line
		}
		// the rewards of every step for a class (-1: none, the steps' own)
		// one choice's option's rewards in a few words ("Ash Staff, 50 XP")
		optionOf := func(rw database.ClassReward) string {
			got := items(rw.Items)
			for _, id := range rw.Spells {
				got = append(got, spellOf(id))
			}
			if xp := questXPShare(qu, rw.XP); xp > 0 {
				got = append(got, fmt.Sprintf("%d XP", xp))
			}
			if rw.Tunar > 0 {
				got = append(got, fmt.Sprintf("%d tunar", rw.Tunar))
			}
			return strings.Join(got, ", ")
		}
		rewardsOf := func(class int) string {
			xp, tunar := 0, 0
			var got []string
			for i := range qu.Steps {
				rw := qu.Steps[i].RewardFor(class)
				xp += questXPShare(qu, rw.XP)
				tunar += rw.Tunar
				got = append(got, items(rw.Items)...)
				for _, id := range rw.Spells {
					got = append(got, spellOf(id))
				}
				// a step's choice: one of its options' rewards
				var picks []string
				for _, o := range qu.Steps[i].Choices.Options {
					if w := optionOf(o.Reward); w != "" && !o.Stay {
						picks = append(picks, w)
					}
				}
				if len(picks) > 0 {
					got = append(got, "a choice of "+strings.Join(picks, " or "))
				}
			}
			var reward []string
			if xp > 0 {
				reward = append(reward, fmt.Sprintf("%d XP", xp))
			}
			if tunar > 0 {
				reward = append(reward, fmt.Sprintf("%d tunar", tunar))
			}
			return strings.Join(append(reward, got...), ", ")
		}
		// an ability for a class (-1: the steps' own): a spell a step gives
		// it, or one a step's choice offers
		abilityOf := func(class int) bool {
			for i := range qu.Steps {
				if len(qu.Steps[i].RewardFor(class).Spells) > 0 {
					return true
				}
				for _, o := range qu.Steps[i].Choices.Options {
					if len(o.Reward.Spells) > 0 && !o.Stay {
						return true
					}
				}
			}
			return false
		}
		t.rewards = rewardsOf(-1)
		t.ability = abilityOf(-1)
		for _, st := range qu.Steps {
			for class := range st.ByClass {
				if _, done := t.byClass[class]; !done {
					if t.byClass == nil {
						t.byClass = map[int]string{}
						t.abilityBy = map[int]bool{}
					}
					t.byClass[class] = rewardsOf(class)
					t.abilityBy[class] = abilityOf(class)
				}
			}
		}
		for _, st := range qu.Steps {
			var need []string
			if st.Kind == database.StepLoot {
				if id, _, ok := st.LootItem(); ok {
					need = append(need, nameOf(id))
				}
			} else {
				need = append(need, items(st.Items)...)
			}
			if st.Tunar > 0 {
				need = append(need, fmt.Sprintf("%d tunar", st.Tunar))
			}
			if len(need) > 0 {
				t.needs[st.Step] = strings.Join(need, ", ")
			}
		}
		out[qu.ID] = t
	}
	return out, itemName
}

// giverPinsOf is each giver name's one pinned spawn: the spawn every step of
// its quests that is at the giver by name, and pinned, is pinned to. A name
// whose quests pin it to two spawns, or to none, has none.
func giverPinsOf(givers map[string][]*database.Quest) map[string]entity.EntityID {
	pins := map[string]entity.EntityID{}
	for name, quests := range givers {
		var pin entity.EntityID
		differ := false
		for _, qu := range quests {
			for _, st := range qu.Steps {
				if st.NPCID == 0 || !database.AtNPC(st.Kind) || foldName(st.Target) != name {
					continue
				}
				differ = differ || pin != 0 && pin != entity.EntityID(st.NPCID)
				pin = entity.EntityID(st.NPCID)
			}
		}
		if pin != 0 && !differ {
			pins[name] = pin
		}
	}
	return pins
}

// pinnedSpot is the giver's pinned spawn's spot alone, all of spots when it has
// no pin or the pinned spawn stands in none of them.
func pinnedSpot(spots []entity.NPCSpot, pin entity.EntityID) []entity.NPCSpot {
	for _, s := range spots {
		if pin != 0 && s.ID == pin {
			return []entity.NPCSpot{s}
		}
	}
	return spots
}
