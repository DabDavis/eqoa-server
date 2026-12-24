package handlers

import (
	"slices"
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/worlds"
)

// homesBuilt is a server's world 10 as built with three races' homes (and a
// zone that is no one's): Aviak Village, West Plateau, and Gerntar Mines,
// whose name a coach town of the game bears.
func homesBuilt() worlds.Built {
	zone := func(name string, race int, x, z float32) (worlds.RecipeZone, worlds.BuiltZone) {
		return worlds.RecipeZone{Name: name, Race: race}, worlds.BuiltZone{Box: [6]float32{x, 0, z, x + 2000, 300, z + 2000}}
	}
	b := worlds.Built{Recipe: worlds.Recipe{World: 10, Name: "the Homelands"}}
	for _, z := range []struct {
		name string
		race int
		x, z float32
	}{{"Aviak Village", 14, 8000, 20000}, {"West Plateau", 11, 6000, 2000}, {"Gerntar Mines", 23, 12000, 26000}, {"No One's Vale", 0, 2000, 2000}} {
		rz, bz := zone(z.name, z.race, z.x, z.z)
		b.Zones, b.Parts = append(b.Zones, rz), append(b.Parts, bz)
	}
	return b
}

// homesCoachWorld is coachWorld with the Homelands: the homes' coachmen (and
// one standing in the zone that is no race's), the session's client holding
// world 10.
func homesCoachWorld(t *testing.T) (tw *talkWorld, ronks uint32, book ledgerBook) {
	tw, ronks, book = coachWorld(t)
	entity.SetComposedWorld(10, true)
	SetServerWorlds([]worlds.Built{homesBuilt()})
	t.Cleanup(func() { SetServerWorlds(nil); entity.SetComposedWorld(10, false) })
	for _, n := range []*entity.NPC{
		{ServerID: 9001, Name: "Coachman Harrek", World: 10, SpawnX: 9211.7, SpawnY: 84.1, SpawnZ: 21547.1}, // Aviak Village
		{ServerID: 9002, Name: "Coachman Grumm", World: 10, SpawnX: 6947, SpawnY: 57.7, SpawnZ: 3300},       // West Plateau
		{ServerID: 9003, Name: "Coachman Brakk", World: 10, SpawnX: 13000, SpawnY: 60, SpawnZ: 27000},       // Gerntar Mines
		{ServerID: 9004, Name: "Coachman Lost", World: 10, SpawnX: 3000, SpawnY: 60, SpawnZ: 3000},          // no race's zone
	} {
		n.X, n.Y, n.Z = n.SpawnX, n.SpawnY, n.SpawnZ
		tw.w.NPCs[n.ServerID] = n
	}
	tw.s.SetServerWorlds([]uint8{10})
	return tw, ronks, book
}

// at stands the player by the NPC of that id, in its world, and puts it on
// the session's slot.
func (tw *talkWorld) at(slot int, id entity.EntityID) uint32 {
	n := tw.w.NPCs[id]
	tw.p.World = n.World
	tw.w.UpdatePosition(tw.p.ServerID, n.SpawnX, n.SpawnY, n.SpawnZ+2, 0)
	return tw.add(slot, n)
}

// The homes' stables as named: every one a copy of a zone of the disc's or
// the map's under that zone's name, so named with its world's too (Heirloom
// petition 3357; Gerntar Mines a coach town of the game besides).
const (
	homesMenuAviak   = "Aviak Village (Homelands)"
	homesMenuWest    = "West Plateau (Homelands)"
	homesMenuGerntar = "Gerntar Mines (Homelands)"
	homesMenuEyrie   = "Goldfeather Eyrie (Homelands)"
)

// A home's coachman is a stable as any: the talk signs his home's ledger, said
// once; with no ledger of a town his coach runs to he says so, the homes
// together by their world's name, and offers nothing (no ledger signed at
// once: world.coach_sign_all is off, petition 5114). With
// Freeport's and another home's signed he offers those, and the rides land on
// the coachmen's own spots, Freeport's in Tunaria. No town but Freeport is
// his coach's: Highpass Hold, signed, is not offered.
func TestAHomesCoachRunsToFreeportAndTheOtherHomes(t *testing.T) {
	tw, _, book := homesCoachWorld(t)
	harrek := tw.at(2, 9001)
	tw.talk(harrek)
	if !book[44][homesMenuAviak] || len(book[44]) != 1 {
		t.Fatalf("after the talk the book holds %v, want Aviak Village", book[44])
	}
	if got := said(tw); !slices.Contains(got, "Coachman Harrek: "+ledgerSigned) {
		t.Errorf("Harrek said %q in chat, want his ledger signed", got)
	}
	want := "Coachman Harrek: My horses run to Freeport and the Homelands, but you are in none of their stables' ledgers. " +
		"Without that record, I cannot offer you passage."
	if got := dialogueBoxes(tw.s); !slices.Equal(got, []string{want}) {
		t.Errorf("Harrek's answer %q, want %q", got, want)
	}
	if len(offered(tw.p)) != 0 || offersEvery(tw.p) {
		t.Errorf("with no ledger the menu holds %v (every ledger: %v), want nothing", offered(tw.p), offersEvery(tw.p))
	}
	tw.s.Queue().GetPending()

	book[44]["Freeport"], book[44][homesMenuWest], book[44]["Highpass Hold"] = true, true, true
	tw.talk(harrek)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Freeport", homesMenuWest, signMyLedger}) {
		t.Fatalf("Harrek offered %q, want Freeport and West Plateau (Highpass Hold is signed, and no coach of a home's "+
			"runs there; Gerntar Mines' ledger is not signed)", got)
	}
	tw.pick(harrek, 0)
	if x, z, world, moved := teleported(tw.s); !moved || !nearCoach(x, z, 25273.7, 15719.1) || world != 0 {
		t.Errorf("the ride to Freeport went to (%.1f, %.1f) world %d (%v), want Ronks's spot in Tunaria", x, z, world, moved)
	}
	tw.s.Queue().GetPending()

	harrek = tw.at(2, 9001)
	tw.talk(harrek)
	tw.s.Queue().GetPending()
	tw.pick(harrek, 1)
	if x, z, world, moved := teleported(tw.s); !moved || !nearCoach(x, z, 6947, 3300) || world != 10 {
		t.Errorf("the ride to West Plateau went to (%.0f, %.0f) world %d (%v), want its coachman's spot in the Homelands", x, z, world, moved)
	}
}

// Freeport's coach runs to every home besides its own towns, for a traveller
// in their ledgers whose client holds the Homelands: told apart from the
// game's own Gerntar Mines by the world's name. One whose client does not
// hold the world is offered no home, signed or not, and a GM's neither: a
// client sent there would stay where it was. No other town's coach runs to a
// home: Highpass Hold's offers Freeport alone.
func TestFreeportsCoachRunsToTheHomesAClientHolds(t *testing.T) {
	tw, ronks, book := homesCoachWorld(t)
	book[44] = map[string]bool{"Freeport": true, "Highpass Hold": true, homesMenuAviak: true, homesMenuWest: true,
		homesMenuGerntar: true, "Gerntar Mines": true}
	tw.talk(ronks)
	want := []string{"Highpass Hold", homesMenuAviak, homesMenuGerntar, homesMenuWest}
	if got := offered(tw.p); !slices.Equal(got, want) {
		t.Fatalf("Ronks offered %q, want %q (Tunaria's Gerntar Mines is no neighbour of Freeport's)", got, want)
	}
	// the homes behind one Homelands entry (Heirloom petition 4299, coachgroups.go)
	if got := optionBox(t, tw.s); !slices.Equal(got, append(ronksLabels("Highpass Hold"), "Homelands", signMyLedger)) {
		t.Errorf("Ronks's page %q, want Highpass Hold (in his words) and the Homelands", got)
	}
	tw.pick(ronks, 1)
	if got := optionBox(t, tw.s); !slices.Equal(got, append(ronksLabels(homesMenuAviak, homesMenuGerntar, homesMenuWest), coachGroupBack)) {
		t.Errorf("the Homelands' page %q, want the three homes and the way back", got)
	}
	tw.pick(ronks, 0)
	if x, z, world, moved := teleported(tw.s); !moved || !nearCoach(x, z, 9211.7, 21547.1) || world != 10 {
		t.Errorf("the ride to Aviak Village went to (%.1f, %.1f) world %d (%v), want Harrek's spot in the Homelands", x, z, world, moved)
	}
	tw.s.Queue().GetPending()

	// a client that does not hold the Homelands: a retail disc's, a page's with no storage (back at Ronks's: the
	// ride took the entities it saw off its channels)
	ronks = tw.at(1, 416)
	tw.s.SetServerWorlds(nil)
	tw.talk(ronks)
	if got := offered(tw.p); !slices.Equal(got, []string{"Highpass Hold"}) {
		t.Errorf("a client that does not hold the Homelands was offered %q, want Highpass Hold alone", got)
	}
	tw.s.Queue().GetPending()
	tw.h.isGM = func(*session.Session) bool { return true }
	tw.talk(ronks)
	for _, town := range offered(tw.p) {
		if entity.IsCoachHome(town) {
			t.Errorf("a GM whose client does not hold the Homelands was offered %q", town)
		}
	}
	tw.s.Queue().GetPending()
	// a July S2's table has every slot and nothing in the server's own: no home either
	tw.h.isGM = func(*session.Session) bool { return false }
	tw.s.SetDiscVersion(protocol.GameVersionSandstormS2)
	tw.talk(ronks)
	if got := offered(tw.p); !slices.Equal(got, []string{"Highpass Hold"}) {
		t.Errorf("a July S2 client that built nothing was offered %q, want Highpass Hold alone", got)
	}
	tw.s.Queue().GetPending()
	tw.s.SetDiscVersion(protocol.GameVersionEQOAVanilla)
	tw.s.SetServerWorlds([]uint8{10})

	// the GM whose client holds it: every coach town of Tunaria, and the homes
	tw.h.isGM = func(*session.Session) bool { return true }
	tw.talk(ronks)
	got := offered(tw.p)
	for _, home := range []string{homesMenuAviak, homesMenuGerntar, homesMenuWest} {
		if !slices.Contains(got, home) {
			t.Errorf("the GM was offered %q, without %s", got, home)
		}
	}
	tw.s.Queue().GetPending()
	tw.h.isGM = func(*session.Session) bool { return false }

	quick := tw.add(3, tw.w.NPCs[415])
	tw.w.UpdatePosition(tw.p.ServerID, 16781, 188, 15353, 0)
	tw.talk(quick)
	if got := offered(tw.p); !slices.Equal(got, []string{"Freeport"}) {
		t.Errorf("Highpass Hold's coach offered %q, want Freeport alone: no town but Freeport runs to a home", got)
	}
}

// The offer to sign every ledger at once (world.coach_sign_all on) takes the
// homes' in: Yes signs them with the towns', and the menu then lists them. A
// coachman standing in a zone of the server's world that is no race's home
// runs no coach, signs nothing and says nothing.
func TestEveryLedgerTakesTheHomesIn(t *testing.T) {
	coachSignAllOn(t)
	tw, ronks, book := homesCoachWorld(t)
	tw.talk(ronks)
	tw.s.Queue().GetPending()
	if !offersEvery(tw.p) {
		t.Fatal("Ronks made no offer to sign every ledger")
	}
	tw.pick(ronks, 1) // after the entry that signs his own
	id := boxID(questMsgs(tw.s))
	tw.pick(id, 0)
	for _, town := range []string{homesMenuAviak, homesMenuWest, homesMenuGerntar, "Gerntar Mines", "Halas"} {
		if !book[44][town] {
			t.Errorf("every ledger signed, and %s's is not: %v", town, len(book[44]))
		}
	}
	if len(book[44]) != len(entity.CoachTownNames()) {
		t.Errorf("%d ledgers signed of %d coach towns", len(book[44]), len(entity.CoachTownNames()))
	}
	if got := offered(tw.p); !slices.Contains(got, homesMenuAviak) || !slices.Contains(got, homesMenuWest) {
		t.Errorf("his menu again offers %q, want the homes among them", got)
	}
	if offersEvery(tw.p) {
		t.Error("every ledger signed, and he offers to sign them again")
	}
	tw.s.Queue().GetPending()

	lost := tw.at(4, 9004)
	before := len(book[44])
	tw.p.PendingCoachDests = nil
	tw.talk(lost)
	if got := opcodes(tw.s); len(got) != 0 || len(tw.p.PendingCoachDests) != 0 || len(book[44]) != before {
		t.Errorf("a coachman of no home answered %v (menu %v, %d ledgers, were %d)", got, offered(tw.p), len(book[44]), before)
	}
}

// The homes are read from the server's worlds as built: a zone a recipe gives
// a race, by its name and its ground; a world with no built zones (a test's)
// has none, and taking the worlds away takes the stables.
func TestTheHomesAreTheServersWorldsZones(t *testing.T) {
	SetServerWorlds([]worlds.Built{homesBuilt(), {Recipe: worlds.Recipe{World: 11, Name: "the Canyon of Banners",
		Zones: []worlds.RecipeZone{{Name: "Box Canyons"}}}}})
	t.Cleanup(func() { SetServerWorlds(nil) })
	want := []string{homesMenuAviak, homesMenuGerntar, homesMenuWest}
	if got := entity.CoachHomeNames(); !slices.Equal(got, want) {
		t.Errorf("the homes' stables %q, want %q", got, want)
	}
	SetServerWorlds(nil)
	if got := entity.CoachHomeNames(); len(got) != 0 {
		t.Errorf("with no server worlds the homes' stables are %q", got)
	}
}

// The homes' shared ground (the owner, 2026-11-11: a zone "shared by all the
// homeland races, so players can group together") is no race's home and has a
// stable all the same: a recipe's zone marked stable is on the homes' network,
// its coach running to the homes and Freeport, theirs and Freeport's to it. The
// control: the zone that is no one's and not marked has none.
func TestTheHomesSharedGroundHasAStable(t *testing.T) {
	b := homesBuilt()
	b.Zones = append(b.Zones, worlds.RecipeZone{Name: homesMenuEyrie, Stable: true})
	b.Parts = append(b.Parts, worlds.BuiltZone{Box: [6]float32{14000, 0, 6000, 16000, 300, 8000}})
	SetServerWorlds([]worlds.Built{b})
	t.Cleanup(func() { SetServerWorlds(nil) })
	want := []string{homesMenuAviak, homesMenuGerntar, homesMenuEyrie, homesMenuWest}
	if got := entity.CoachHomeNames(); !slices.Equal(got, want) {
		t.Errorf("the homes' stables %q, want %q (the shared ground's among them, No One's Vale not)", got, want)
	}
	if !entity.IsCoachHome(homesMenuEyrie) || entity.IsCoachHome("No One's Vale") {
		t.Error("the shared ground is a stable of the homes' network, the unmarked zone is not")
	}
}

// A home's stable is named with its world's where its name is a place's of
// another world (Heirloom petition 3357: Freeport's coach to "East Toxxulia"
// set a player down in the Homelands' copy, not on Odus by his quest's
// sirens): a zone copied from a disc world under its name, or a zone of the
// map's camps elsewhere. The control: a zone of a name no other world has,
// from no disc file, keeps its name; and a name is a place elsewhere only of
// another world, never of the home's own.
func TestAHomeNamedAsAPlaceElsewhereIsNamedWithItsWorld(t *testing.T) {
	box := worlds.BuiltZone{Box: [6]float32{0, 0, 0, 2000, 300, 2000}}
	b := worlds.Built{Recipe: worlds.Recipe{World: 10, Name: "the Homelands", Zones: []worlds.RecipeZone{
		{Name: "East Toxxulia", From: "ODUS.ESF", Zone: 14, Race: 25},       // a disc copy, and the map's (Odus)
		{Name: "Envar", From: "RATHE.ESF", Zone: 15, Race: 30},              // a disc copy alone
		{Name: "Kerra Isle", Race: 12},                                      // the map's camps' alone (Odus)
		{Name: "Quiet Hollow of Nowhere", Race: 13},                         // the control: nobody's elsewhere
		{Name: "Quiet Hollow of Nowhere II", From: "WORLD10.ESF", Race: 14}, // no disc world's file
	}}}
	for range b.Zones {
		b.Parts = append(b.Parts, box)
	}
	got := map[string]bool{}
	for _, h := range coachHomesOf([]worlds.Built{b}) {
		got[h.Zone] = h.Elsewhere
	}
	for zone, want := range map[string]bool{"East Toxxulia": true, "Envar": true, "Kerra Isle": true,
		"Quiet Hollow of Nowhere": false, "Quiet Hollow of Nowhere II": false} {
		if got[zone] != want {
			t.Errorf("%s: elsewhere %v, want %v", zone, got[zone], want)
		}
	}
	// only another world's place counts: Odus's camps' zones are no place elsewhere for world 2
	places := placeWorlds(nil)
	if !placeElsewhere(places, "east toxxulia", 10) || placeElsewhere(places, "East Toxxulia", 2) {
		t.Error("East Toxxulia is a place of world 2's, elsewhere for world 10 alone")
	}
}

// The Homelands' recipe as the server builds it (tools/worlds/homelands.json):
// every home a copy of a disc zone under its name is named with its world's,
// East Toxxulia and Kerra Isle (petition 3357) and Cazic-Thule (the owner,
// 2026-11-15) among them, and no stable keeps a zone's bare name.
func TestTheHomelandsHomesAreNamedApart(t *testing.T) {
	r, err := worlds.ReadRecipe("../../tools/worlds/homelands.json")
	if err != nil {
		t.Skip("no recipe:", err)
	}
	b := worlds.Built{Recipe: r}
	for i := range r.Zones {
		x := float32(i * 2000)
		b.Parts = append(b.Parts, worlds.BuiltZone{Box: [6]float32{x, 0, 0, x + 2000, 300, 2000}})
	}
	SetServerWorlds([]worlds.Built{b})
	t.Cleanup(func() { SetServerWorlds(nil) })
	names := entity.CoachHomeNames()
	if len(names) < 20 {
		t.Fatalf("%d homes' stables: %q", len(names), names)
	}
	for _, want := range []string{"East Toxxulia (Homelands)", "Kerra Isle (Homelands)", "Cazic-Thule (Homelands)", homesMenuGerntar} {
		if !slices.Contains(names, want) {
			t.Errorf("no stable %q among %q", want, names)
		}
	}
	for _, z := range r.Zones {
		if entity.IsCoachHome(z.Name) {
			t.Errorf("a stable keeps the zone's bare name %q", z.Name)
		}
	}
	t.Logf("the Homelands' stables: %q", names)
}

// Heirloom petition 4299 (the owner's yes, board 1627): Freeport's menu lists its
// towns and one "Homelands" entry; picking it opens the homes, whose last entry
// goes back to the towns, and a home picked there is ridden to. A home's own
// coachman keeps the homes in his one list.
func TestFreeportsHomesAreBehindOneHomelandsEntry(t *testing.T) {
	tw, ronks, book := homesCoachWorld(t)
	book[44] = map[string]bool{"Freeport": true, "Highpass Hold": true, homesMenuAviak: true, homesMenuWest: true}
	tw.talk(ronks)
	top := append(ronksLabels("Highpass Hold"), "Homelands", signMyLedger)
	if got := optionBox(t, tw.s); !slices.Equal(got, top) {
		t.Fatalf("Ronks's menu %q, want %q", got, top)
	}
	tw.pick(ronks, 1)
	homes := append(ronksLabels(homesMenuAviak, homesMenuWest), coachGroupBack)
	if got := optionBox(t, tw.s); !slices.Equal(got, homes) {
		t.Fatalf("the Homelands' menu %q, want %q", got, homes)
	}
	tw.pick(ronks, 2) // back
	if got := optionBox(t, tw.s); !slices.Equal(got, top) {
		t.Fatalf("back from the Homelands: %q, want %q", got, top)
	}
	tw.pick(ronks, 1)
	tw.s.Queue().GetPending()
	tw.pick(ronks, 1)
	if x, z, world, moved := teleported(tw.s); !moved || !nearCoach(x, z, 6947, 3300) || world != 10 {
		t.Errorf("the ride to West Plateau went to (%.0f, %.0f) world %d (%v)", x, z, world, moved)
	}
	tw.s.Queue().GetPending()

	// a home's coachman: his homes in one list, no group
	book[44]["Freeport"] = true
	harrek := tw.at(2, 9001)
	tw.talk(harrek)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Freeport", homesMenuWest, signMyLedger}) {
		t.Errorf("Harrek offered %q, want Freeport and West Plateau in one list", got)
	}
}
