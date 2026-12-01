package entity

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// npcaggroplace's see_invis and aggressive -1 (no word): a place row may say
// whether the creatures of a name that spawned there see invisible players,
// apart from whether they attack on sight. Made-up names and places.

func invisible(p *Player) {
	p.Effects = []*ActiveEffect{{SpellID: 99, Name: "Invisibility", Invis: true}}
}

// 1. A name with no npcaggro row: a place row with aggressive -1 and
// see_invis 1 makes the ones that spawned inside attack an invisible player on
// sight and take it in their area abilities; one of the name that spawned
// outside does neither. A place in another world works the same way.
func TestAPlaceRowLetsItsCreaturesSeeInvisible(t *testing.T) {
	f := newAggroFix(t, 30)
	in := f.npc(3201, "test lurker", 30, bearBody, 995, 1000)
	out := f.npc(3202, "test lurker", 30, bearBody, 1005, 1000)
	f.w.SetAggroPlaces([]database.NPCAggroPlace{
		{Name: "test lurker", World: 0, X: 980, Z: 1000, Radius: 20, AggroNoWord: true, SeeInvisWord: true, SeeInvis: true},
		{Name: "test lurker", World: 3, X: 4000, Z: 4000, Radius: 50, AggroNoWord: true, SeeInvisWord: true, SeeInvis: true},
	})
	invisible(f.p)
	f.w.mu.Lock()
	if !f.w.areaTakesPlayerLocked(in, f.p) {
		t.Error("the area abilities of the one inside missed the invisible player")
	}
	if f.w.areaTakesPlayerLocked(out, f.p) {
		t.Error("the area abilities of the one outside took the invisible player")
	}
	if _, ok := f.w.aggroRuleLocked(in); ok {
		t.Error("an aggressive -1 place row counts as an aggro rule")
	}
	f.w.mu.Unlock()
	f.look()
	if !f.attacks(in) {
		t.Error("the one that spawned inside did not attack the invisible player")
	}
	if f.attacks(out) {
		t.Error("the one that spawned outside attacked the invisible player")
	}
	if !f.p.Invisible() {
		t.Error("being seen ended the invisibility")
	}

	// the place in another world
	g := newAggroFix(t, 30)
	g.p.World, g.p.X, g.p.Z = 3, 4000, 4000
	far := g.npc(3211, "test lurker", 30, bearBody, 4010, 4000)
	far.World = 3
	other := g.npc(3212, "test lurker", 30, bearBody, 4010, 4000) // world 0, the same x and z
	g.w.SetAggroPlaces([]database.NPCAggroPlace{
		{Name: "test lurker", World: 3, X: 4000, Z: 4000, Radius: 50, AggroNoWord: true, SeeInvisWord: true, SeeInvis: true},
	})
	invisible(g.p)
	if !g.w.SeesInvisible(far) || g.w.SeesInvisible(other) {
		t.Errorf("another world's place: in it %v, the same spot in world 0 %v", g.w.SeesInvisible(far), g.w.SeesInvisible(other))
	}
	g.look()
	if !g.attacks(far) {
		t.Error("the creature of the other world's place did not attack the invisible player")
	}
	g.w.mu.Lock()
	if !g.w.areaTakesPlayerLocked(far, g.p) {
		t.Error("the other world's creature's area abilities missed the invisible player")
	}
	g.w.mu.Unlock()
}

// aggroSig is everything the aggro rules decide about a creature for a visible
// player, at several levels and two standings.
func aggroSig(f *aggroFix, n *NPC, faction string) string {
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	r, ok := f.w.aggroRuleLocked(n)
	fa, fok := f.w.factionAggroLocked(n)
	s := fmt.Sprintf("rule %+v %v; faction %q %v; nature %v; radius %v; greens %v; leash %v; holds %v; invis %v",
		r, ok, fa, fok, f.w.hostileLocked(n), f.w.aggroRadiusLocked(n), f.w.attacksGreensLocked(n),
		f.w.aggro.leashFor(n.Name), f.w.aggro.holdsFor(n.Name), f.w.seesInvisLocked(n, f.p))
	keep := f.p.Effects
	f.p.Effects = nil
	defer func() { f.p.Effects = keep }()
	for _, standing := range []int{1000, -1000} {
		if faction != "" {
			f.p.Factions = map[string]int{faction: standing}
		}
		for _, lvl := range []int{3, 20, 40, 60} {
			f.p.Level = lvl
			s += fmt.Sprintf("; L%d/%d threat %v face %d", lvl, standing, f.w.threatensLocked(n, f.p), f.w.targetFaceLocked(f.p, n))
		}
	}
	f.p.Factions, f.p.Level = nil, 30
	return s
}

// 2. An aggressive -1 place row changes nothing else: with and without it, a
// faction creature (a good and a bad standing), a naturally hostile one, a
// peaceful one, wildlife of level 5 and under, names whose npcaggro row says
// 1, 0 and -1, and a player's pet's name from the seed rows all attack, show
// faces, take levels, radius, leash, holding, holds and greens the same.
func TestAnAggressiveNoWordPlaceRowChangesNothingElse(t *testing.T) {
	dungeonWorlds[14].Store(true)
	t.Cleanup(func() { dungeonWorlds[14].Store(false) })
	f := newAggroFix(t, 30)
	f.w.SetFactionDefaults([]database.FactionDefault{{Name: "Test Wardens", Standing: 0}})
	f.w.SetNPCFactions([]database.NPCFactionRow{{Name: "test warden", World: -1, Faction: "Test Wardens"}})
	f.w.SetAggroRules(map[string]AggroRule{
		"test raider":   {Aggressive: true, Radius: 45, Leash: 200, Greens: true},
		"test grazer":   {Aggressive: false, Radius: 25},
		"test drifter":  {NoWord: true, Leash: 500, Holds: true},
		"test keeper":   {Aggressive: true, Holding: 4242},
		"test familiar": {Aggressive: false, PetName: true},
	})
	type c struct {
		n       *NPC
		faction string
	}
	cases := []c{
		{f.npc(3301, "test warden", 30, bearBody, 1010, 1000), "Test Wardens"},
		{f.npc(3302, "test beast", 30, bearBody, 1012, 1000), ""},
		{f.npc(3303, "test villager", 30, humanBody, 1014, 1000), ""},
		{f.npc(3304, "test rat", 4, bearBody, 1016, 1000), ""},
		{f.npc(3305, "test raider", 30, humanBody, 1018, 1000), ""},
		{f.npc(3306, "test grazer", 30, bearBody, 1020, 1000), ""},
		{f.npc(3307, "test drifter", 30, bearBody, 1022, 1000), ""},
		{f.npc(3308, "test keeper", 30, bearBody, 1024, 1000), ""},
		{f.npc(3309, "test familiar", 30, bearBody, 1026, 1000), ""},
	}
	dn := f.npc(3310, "test familiar", 30, bearBody, 1028, 1000)
	dn.World = 14
	cases = append(cases, c{dn, ""})
	before := make([]string, len(cases))
	for i, k := range cases {
		before[i] = aggroSig(f, k.n, k.faction)
	}
	var rows []database.NPCAggroPlace
	for _, k := range cases {
		rows = append(rows, database.NPCAggroPlace{Name: k.n.Name, World: int(k.n.World), X: 1000, Z: 1000, Radius: 500,
			AggroNoWord: true})
	}
	f.w.SetAggroPlaces(rows)
	for i, k := range cases {
		if got := aggroSig(f, k.n, k.faction); got != before[i] {
			t.Errorf("%s (world %d) changed:\n before %s\n after  %s", k.n.Name, k.n.World, before[i], got)
		}
	}
	// the row with see_invis 1 too: only seeing invisible players changes
	for i := range rows {
		rows[i].SeeInvisWord, rows[i].SeeInvis = true, true
	}
	f.w.SetAggroPlaces(rows)
	for i, k := range cases {
		got := aggroSig(f, k.n, k.faction)
		f.w.mu.Lock()
		sees := f.w.seesInvisLocked(k.n, f.p)
		f.w.mu.Unlock()
		if !sees {
			t.Errorf("%s: see_invis 1 not seen", k.n.Name)
		}
		if want := replaceInvis(before[i]); got != want {
			t.Errorf("%s (world %d) with see_invis 1 changed more than seeing:\n want %s\n got  %s", k.n.Name, k.n.World, want, got)
		}
	}
}

// replaceInvis is a signature with "invis true".
func replaceInvis(s string) string {
	return strings.Replace(s, "; invis false;", "; invis true;", 1)
}

// 3. A place's see_invis 0 beats the name's 1 inside it, not outside; a
// place's -1 leaves the name's setting alone, 0 or 1.
func TestAPlacesSeeInvisOverTheNames(t *testing.T) {
	f := newAggroFix(t, 30)
	in := f.npc(3401, "test watcher", 30, bearBody, 995, 1000)
	out := f.npc(3402, "test watcher", 30, bearBody, 1200, 1000)
	f.w.SetAggroRules(map[string]AggroRule{"test watcher": {NoWord: true, SeeInvis: true}})
	f.w.SetAggroPlaces([]database.NPCAggroPlace{
		{Name: "test watcher", X: 1000, Z: 1000, Radius: 50, AggroNoWord: true, SeeInvisWord: true, SeeInvis: false},
	})
	if f.w.SeesInvisible(in) || !f.w.SeesInvisible(out) {
		t.Errorf("place 0 over name 1: inside %v (want false), outside %v (want true)", f.w.SeesInvisible(in), f.w.SeesInvisible(out))
	}
	invisible(f.p)
	f.look()
	if f.attacks(in) {
		t.Error("the place's blind creature attacked the invisible player")
	}
	for _, nameSees := range []bool{false, true} {
		f.w.SetAggroRules(map[string]AggroRule{"test watcher": {NoWord: true, SeeInvis: nameSees}})
		f.w.SetAggroPlaces([]database.NPCAggroPlace{{Name: "test watcher", X: 1000, Z: 1000, Radius: 50, AggroNoWord: true}})
		if got := f.w.SeesInvisible(in); got != nameSees {
			t.Errorf("a place's -1 over the name's %v: %v", nameSees, got)
		}
		f.w.SetAggroPlaces([]database.NPCAggroPlace{{Name: "test watcher", X: 1000, Z: 1000, Radius: 50, Aggressive: true}})
		if got := f.w.SeesInvisible(in); got != nameSees {
			t.Errorf("a place with a word on aggressive alone over the name's %v: %v", nameSees, got)
		}
	}
}

// 4. The two settings are decided apart: a small place with a word only on
// aggressive inside a big one with a word only on see_invis gives both in the
// small one; then swapped.
func TestPlaceSettingsAreDecidedApart(t *testing.T) {
	f := newAggroFix(t, 30)
	small := f.npc(3501, "test prowler", 30, bearBody, 995, 1000)
	big := f.npc(3502, "test prowler", 30, bearBody, 1080, 1000)
	f.w.SetAggroRules(map[string]AggroRule{"test prowler": {Aggressive: false}})
	check := func(label string, smallHostile, smallSees, bigHostile, bigSees bool) {
		t.Helper()
		f.w.mu.Lock()
		hs, hb := f.w.hostileLocked(small), f.w.hostileLocked(big)
		f.w.mu.Unlock()
		if hs != smallHostile || f.w.SeesInvisible(small) != smallSees || hb != bigHostile || f.w.SeesInvisible(big) != bigSees {
			t.Errorf("%s: small hostile %v sees %v, big hostile %v sees %v; want %v %v %v %v", label,
				hs, f.w.SeesInvisible(small), hb, f.w.SeesInvisible(big), smallHostile, smallSees, bigHostile, bigSees)
		}
	}
	f.w.SetAggroPlaces([]database.NPCAggroPlace{
		{Name: "test prowler", X: 1000, Z: 1000, Radius: 20, Aggressive: true},
		{Name: "test prowler", X: 1000, Z: 1000, Radius: 200, AggroNoWord: true, SeeInvisWord: true, SeeInvis: true},
	})
	check("small aggressive, big see_invis", true, true, false, true)
	f.w.SetAggroPlaces([]database.NPCAggroPlace{
		{Name: "test prowler", X: 1000, Z: 1000, Radius: 20, AggroNoWord: true, SeeInvisWord: true, SeeInvis: true},
		{Name: "test prowler", X: 1000, Z: 1000, Radius: 200, Aggressive: true},
	})
	check("small see_invis, big aggressive", true, true, true, false)
	invisible(f.p)
	f.look()
	if !f.attacks(small) {
		t.Error("the small place's creature did not attack the invisible player")
	}
}

// 5. Places go by where a creature spawned: one that spawned inside and was
// pulled outside still sees invisible players; one that spawned outside and
// was pulled inside doesn't.
func TestAPulledCreatureKeepsItsPlacesSeeInvis(t *testing.T) {
	f := newAggroFix(t, 30)
	in := f.npc(3601, "test sentry", 30, bearBody, 1000, 1000)
	out := f.npc(3602, "test sentry", 30, bearBody, 1500, 1000)
	f.w.SetAggroPlaces([]database.NPCAggroPlace{
		{Name: "test sentry", X: 1000, Z: 1000, Radius: 30, AggroNoWord: true, SeeInvisWord: true, SeeInvis: true},
	})
	in.X, in.Z = 1300, 1000
	out.X, out.Z = 1000, 1000
	if !f.w.SeesInvisible(in) {
		t.Error("the one pulled out of its place stopped seeing invisible players")
	}
	if f.w.SeesInvisible(out) {
		t.Error("the one pulled into the place sees invisible players")
	}
}

// 8. A GM's Toggle Invis is never seen through a place's see_invis; being
// seen leaves the invisibility on and a hit ends it, as before; /testinvis and
// a GM's Safe Mode keep the creature off on sight, as before.
func TestAPlacesSeeInvisKeepsTheInvisibilityRules(t *testing.T) {
	f := newAggroFix(t, 30)
	n := f.npc(3701, "test seer", 30, bearBody, 1010, 1000)
	f.w.SetAggroPlaces([]database.NPCAggroPlace{
		{Name: "test seer", X: 1000, Z: 1000, Radius: 50, AggroNoWord: true, SeeInvisWord: true, SeeInvis: true},
	})
	f.p.GMHidden = true
	f.look()
	if f.attacks(n) {
		t.Fatal("a GM hidden by Toggle Invis was seen")
	}
	f.w.mu.Lock()
	if f.w.areaTakesPlayerLocked(n, f.p) || f.w.seesInvisLocked(n, f.p) {
		t.Error("a GM hidden by Toggle Invis is taken by area abilities")
	}
	f.w.mu.Unlock()
	f.p.GMHidden = false

	f.w.mu.Lock()
	f.w.aggro.safe = map[uint32]bool{f.p.CharServerID: true}
	f.w.mu.Unlock()
	invisible(f.p)
	f.look()
	if f.attacks(n) {
		t.Error("/testinvis: the creature set on the player on sight")
	}
	f.w.mu.Lock()
	f.w.aggro.safe = nil
	f.w.aggro.ignored = map[uint32]bool{f.p.CharServerID: true}
	f.w.mu.Unlock()
	f.look()
	if f.attacks(n) {
		t.Error("a GM's Safe Mode: the creature set on the player on sight")
	}
	f.w.mu.Lock()
	f.w.aggro.ignored = nil
	f.w.mu.Unlock()

	f.look()
	if !f.attacks(n) || !f.p.Invisible() {
		t.Fatalf("seen: attacks %v, still invisible %v", f.attacks(n), f.p.Invisible())
	}
	f.w.mu.Lock()
	f.w.breakInvisLocked(f.p, "a hit")
	f.w.mu.Unlock()
	if f.p.Invisible() {
		t.Error("a hit left the invisibility on")
	}
}
