package handlers

import (
	"math"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The starter towns' waysenders send a player only as part of a quest (the
// owner, 2026-12-22: "they should only be porting as part of a quest, not
// repeatable at will"). A trip of theirs is offered while a step the player is
// on is done where the trip ends (stepIsThere), whatever the quest, and closes
// as the quest moves on: no one goes to and fro. A player who dies or leaves
// partway is sent again, the step still being to do.
//
// Each trip also names its errands, for what the places do not say: a step on
// from the trip's end by another road (Hazinak, by the Freeport boat), farther
// from it than townReach, or a hunt for a creature that lives elsewhere too.
// They are a quest and its steps' targets, not the steps' numbers, which a GM's
// edit moves and which differ between servers.

// townReach is how far from a trip's end a step may be done for the trip to be
// its way, and from the waysender for the player to be there already.
const townReach = 2500

// wayErrand is quests that use a trip, and the NPCs and creatures they seek
// where it ends.
type wayErrand struct {
	Quests []int
	At     []string
}

// seeks reports whether a step of the quest with those targets is the errand's.
func (e wayErrand) seeks(quest int, targets []string) bool {
	if !containsInt(e.Quests, quest) {
		return false
	}
	for _, t := range targets {
		for _, at := range e.At {
			if foldName(t) == foldName(at) {
				return true
			}
		}
	}
	return false
}

// The quests that share an errand, by what they are.
var (
	// Assassination: the Neriak lady's bracelet and box
	questsAssassination = []int{100354, 100454, 100464, 100484, 100504}
	// the Neriak guilds' errands to Hazinak Outpost and back
	questsHazinak = []int{100432, 100442, 100492}
	// the Neriak guilds' froglok legs, from Grobb's chef
	questsFroglokLegs = []int{100452, 100462, 100482, 100502}
	// The Trials: Grobb's trolls tried in Neriak
	questsTrials = []int{100168, 100178, 100188}
	// Specialization: Grobb's trolls at Honjour, the first trip paid in a gem
	questsHonjour = []int{100170, 100180, 100190}
	// the Earblowers' windmills, and Psova's plans
	questsWindmills = []int{100312, 100322, 100362, 100372}
	questsPsova     = []int{100315, 100325, 100365, 100375}
	// Specialization: the Klick'Anon alchemist's starfire ore
	questsStarfire = []int{100306}
	// The Cadaver Gloves
	questsCadaverGloves = []int{100342}
	// the Fayspires spires' hammer, from Diren
	questsSpires = []int{100059, 100335, 100725, 100735, 100745}
	// Farmer Hops's seed, and the old woman's string
	questsHops   = []int{100555, 100615, 100695, 100705}
	questsString = []int{100564, 100574, 100584, 100604, 100634}
)

// Each trip's errands (waysender.go's wayRoutes), beside the steps done at its
// end.
var (
	errandsNeriakToFreeport = []wayErrand{
		{questsAssassination, []string{"Merchant Gilgash", "Nalzik P`Thek"}},
		// on to Hazinak by the Freeport boat
		{questsHazinak, []string{"Denouncer R`Noxt", "Counselor Du`Klot", "Scornblade J`Narus"}},
		// Pocketed Bracers: its own step sends the player the first time
		{[]int{100472}, []string{"a loose rock", "Maeyni Do`Traelix", "Fisherman Biljoe", "Necorik the Ghost"}},
	}
	errandsNeriakToGrobb = []wayErrand{
		{questsFroglokLegs, []string{"Chef Blignart", "Grobb Crab"}},
		{questsTrials, []string{"Underlord Bugrish"}},
	}
	errandsFreeportToNeriak = []wayErrand{
		{questsAssassination, []string{"Lady Furess U`Dedne", "Dragoon V`Ghen", "Valraen V`Ghen",
			"Elementalist R`Virr", "Necromancer D`Unarr", "Sythonis U`Dedne", "Sorceress X`Lottl"}},
		// back from Hazinak by the Freeport boat
		{questsHazinak, []string{"Theologist S`Tai", "Dominary K`Jartan", "Scornmaster U`Dedne"}},
	}
	errandsFreeportToKlickAnon = []wayErrand{
		{questsCadaverGloves, []string{"Grear Hosrottle"}},
	}
	errandsGrobbToNeriak = []wayErrand{
		// Ti`Thox, whom a step pays for the way home, stands in Neriak
		{questsTrials, []string{"Scornblade D`Eleth", "Dragoon X`Talin", "shadow cub", "Elf Paladin",
			"Imprisoned Wizard", "Ogre gladiator", "Waysender Ti`Thox"}},
		{questsFroglokLegs, []string{"Elementalist R`Virr", "Grand Defiler J`Narus", "Zethril Do`Vexis", "Sorceress X`Lottl"}},
	}
	errandsGrobbToHonjour = []wayErrand{
		// not the first step's trip, which costs the farway gem
		{questsHonjour, []string{"Seer Crelga", "farmer", "froglok baz", "Froglok Tuk", "froglok ton"}},
	}
	errandsKlickAnonToRivervale = []wayErrand{
		{questsWindmills, []string{"Zale Earblower", "Zarene Earblower", "goblin burglar"}},
		{questsPsova, []string{"Zale Earblower", "Zarene Earblower", "Kithicor myconid"}},
	}
	errandsKlickAnonToHighbourne = []wayErrand{
		{questsStarfire, []string{"Truborne Jaegir", "giant stink beetle"}},
	}
	errandsKlickAnonToFreeport = []wayErrand{
		{questsCadaverGloves, []string{"Captain Ogof"}}, // on to Hazinak by boat
	}
	errandsHighbourneToKlickAnon = []wayErrand{
		{questsStarfire, []string{"Lanlin Ogledmaggen"}},
	}
	errandsRivervaleToKlickAnon = []wayErrand{
		{questsWindmills, []string{"Teka Harnswoof", "Prof. Temwiddle", "Captain Buntattle", "Prof. Pansoof"}},
		{questsPsova, []string{"Psova Brinkbar", "Teka Harnswoof", "Prof. Temwiddle", "Captain Buntattle", "Prof. Pansoof"}},
	}
	errandsFayspiresToMoradhim = []wayErrand{
		{questsSpires, []string{"Dorrun Hammerfist", "Trapmaw"}},
	}
	errandsQeynosToSurefall = []wayErrand{
		{questsString, []string{"Innkeep Martha", "Smithy Panderson", "Merchant Jasmine", "Ranger Kjartan",
			"Old Woman", "black widow", "tree viper", "black wolf cub", "giant beetle", "young wolf"}},
		{[]int{100553, 100613}, []string{"Quartermaster Derosh", "Gorbrash Strongarm", "Vithara Swiftpaw"}},
		{[]int{100612}, []string{"Shiol` Amara"}},
	}
	errandsQeynosToRivervale = []wayErrand{
		{questsHops, []string{"Bebbin Mossfoot"}},
	}
)

// stepIsThere reports whether a step is done where a trip ends and not where it
// starts: its NPC stands within townReach of the end and none of its names by
// the waysender; its place is; or its creatures live there and nowhere else (a
// rat to kill is no reason to travel).
func stepIsThere(spots map[string][]entity.NPCSpot, st *database.QuestStep, from, end entity.NPCSpot) bool {
	near := func(a entity.NPCSpot, world int, x, z float32) bool {
		return int(a.World) == world && math.Hypot(float64(a.X-x), float64(a.Z-z)) <= townReach
	}
	if st.Kind == database.StepReach {
		there := false
		for _, pl := range st.ReachPlaces() {
			if near(from, pl.World, pl.X, pl.Z) {
				return false
			}
			there = there || near(end, pl.World, pl.X, pl.Z)
		}
		return there
	}
	hunt := database.Hunts(st.Kind)
	if !hunt && !database.AtNPC(st.Kind) {
		return false
	}
	there := false
	for i, n := range st.Targets() {
		for _, s := range spots[foldName(n)] {
			if i == 0 && st.NPCID != 0 && int(s.ID) != st.NPCID {
				continue // the step's own NPC, not a namesake
			}
			at := near(end, int(s.World), s.X, s.Z)
			if near(from, int(s.World), s.X, s.Z) || hunt && !at {
				return false
			}
			there = there || at
		}
	}
	return there
}

// onErrandLocked reports whether a step the character is on is one the NPC's
// trip r is for: done where it ends, or one of its errands. Must be called with
// q.mu held.
func (q *QuestEngine) onErrandLocked(c *questChar, npc string, r wayRoute) bool {
	spots := q.markSpotsLocked(time.Now())
	from, end := spots[foldName(npc)], spots[foldName(r.Arrive)]
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil || !qu.Enabled {
			continue
		}
		for _, st := range openSteps(qu, cq) {
			if len(from) > 0 && len(end) > 0 && stepIsThere(spots, st, from[0], end[0]) {
				return true
			}
			targets := st.Targets()
			for _, e := range r.Errands {
				if e.seeks(qu.ID, targets) {
					return true
				}
			}
		}
	}
	return false
}

// wayHopOpenLocked reports whether a travel NPC's trip on the quest marks' way
// is one its waysender would offer the character: true of every trip with no
// errands. Must be called with q.mu held.
func (q *QuestEngine) wayHopOpenLocked(c *questChar, h wayHop) bool {
	for _, r := range wayRoutes[h.from.Name] {
		if r.To == h.name && len(r.Errands) > 0 {
			_, barred := q.tripBarredLocked(c, nil, h.from.Name, r)
			return !barred
		}
	}
	return true
}
