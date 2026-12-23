package handlers

// The starter towns' waysenders send a player only as part of a quest (the
// owner, 2026-12-22: "they should only be porting as part of a quest, not
// repeatable at will"). Each of their trips names its errands: the quests that
// use it and whom or what those quests seek at the trip's end. The trip is
// offered while a step the player is on seeks one of them, and closes as the
// quest moves on: a trip back has errands of its own, so no one goes to and
// fro. A player who dies or leaves partway is sent again, the step still being
// to do.
//
// The names are the steps' targets, not the steps' numbers, which a GM's edit
// moves and which differ between servers. A step moved to a new target at a
// trip's end, or a new quest that uses a trip, needs its line here.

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
	questsString = []int{100584, 100604, 100634}
)

// Each trip's errands (waysender.go's wayRoutes).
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
			"Old Woman", "black widow", "tree viper", "black wolf cub"}},
		{[]int{100553, 100613}, []string{"Quartermaster Derosh", "Gorbrash Strongarm", "Vithara Swiftpaw"}},
		{[]int{100612}, []string{"Shiol` Amara"}},
	}
	errandsQeynosToRivervale = []wayErrand{
		{questsHops, []string{"Bebbin Mossfoot"}},
	}
)

// onErrandLocked reports whether a step the character is on is one of the
// errands. Must be called with q.mu held.
func (q *QuestEngine) onErrandLocked(c *questChar, errands []wayErrand) bool {
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil || !qu.Enabled {
			continue
		}
		for _, st := range openSteps(qu, cq) {
			targets := st.Targets()
			for _, e := range errands {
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
