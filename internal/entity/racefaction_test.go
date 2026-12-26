package entity

import (
	"fmt"
	"math/bits"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// raceFactionRig is illusionRig's gnome enchanter with a faction whose elves
// start at 800 and gnomes at -200, and its standing as the world sees it.
func raceFactionRig(t *testing.T) (*caster, string, func() int) {
	t.Helper()
	const court = "Test Elven Court"
	c := illusionRig(t)
	c.w.SetFactionDefaults([]database.FactionDefault{{Name: court, Standing: 0}})
	c.w.SetFactionStarts([]database.FactionStartRow{
		{Race: 1, Class: -1, HumType: -1, Faction: court, Standing: 800},
		{Race: 3, Class: -1, HumType: -1, Faction: court, Standing: -200},
	})
	return c, court, func() int {
		v, _ := c.w.Standing(c.sess, court)
		return v
	}
}

// workbookIllusion is a spell as the workbook writes a race glamour (Heirloom
// petition 2792's Glamour: Halfling, record 517): DEX, a faction change and
// the race's body by its sprite, optionally without the faction change.
func workbookIllusion(id int, name string, body uint32, faction bool) CastSpell {
	fx := ""
	if faction {
		fx = `{"kind":"faction"},`
	}
	js := fmt.Sprintf(`{"v":1,"scope":"target","target_type":"Friendly","duration_s":3600,"effects":[`+
		`{"kind":"stat","stat":"dex","amount":10},%s{"kind":"illusion","sprite":"0x%08X"}]}`, fx, bits.ReverseBytes32(body))
	return CastSpell{SpellID: id, DisplayIndex: 5, Scope: 1, Name: name, Icon: 0x12345678, CastTime: 5 * time.Second,
		Recast: time.Second, PowerCost: 120, Range: 30, Def: SpellDefFrom(name, "", "", js)}
}

// A race glamour carrying the workbook's faction change shows its bearer's
// standings as the race's (petition 2792), as an item's "Race Faction" line
// does (work board 1258): the shown standing shifted, the faction window and a
// kill's hit on the real one. The controls: the same glamour without the
// faction change shifts nothing, and a non-race form (a Clay Golem) keeps the
// disguise alone.
func TestARaceGlamourShowsTheRacesStandings(t *testing.T) {
	c, court, standing := raceFactionRig(t)
	if got := standing(); got != -200 {
		t.Fatalf("before: %d, want the gnome's -200", got)
	}
	c.land(t, workbookIllusion(517, "Glamour: Elf", elfMale, true), 0xFFFFFFFF, 0)
	if m, _ := channelBody(c.p); m != elfMale {
		t.Fatalf("the glamour's body: %d, want the elf man's", m)
	}
	if got := standing(); got != 800 {
		t.Fatalf("as an elf: %d, want 800", got)
	}
	c.w.mu.Lock()
	c.w.takeFactionHitsLocked(nil, c.p, c.npc, []FactionHit{{Faction: court, Delta: -10}})
	c.w.mu.Unlock()
	if c.p.Factions[court] != -210 || standing() != 790 {
		t.Fatalf("a kill's -10: own %d (want -210), shown %d (want 790)", c.p.Factions[court], standing())
	}
	window := func() int {
		for _, f := range c.w.PlayerFactions(c.sess) {
			if f.Name == court {
				return f.Standing
			}
		}
		t.Fatalf("the faction window lists no %q", court)
		return 0
	}
	if got := window(); got != 790 {
		t.Errorf("the faction window in the glamour: %d, want the shown 790 (jibrish, 2026-12-10)", got)
	}
	if l := c.w.FactionsMatching(c.sess, court); len(l) != 1 || l[0].Standing != -210 {
		t.Errorf("#faction in the glamour: %v, want its own -210", l)
	}
	c.w.mu.Lock()
	c.w.endIllusionsLocked(c.p, 0)
	c.w.mu.Unlock()
	if got := standing(); got != -210 {
		t.Errorf("after the glamour: %d, want its own -210", got)
	}
	if got := window(); got != -210 {
		t.Errorf("the faction window after the glamour: %d, want its own -210", got)
	}

	// the control: no faction change
	c2, _, standing2 := raceFactionRig(t)
	c2.land(t, workbookIllusion(518, "Glamour: Elf", elfMale, false), 0xFFFFFFFF, 0)
	if got := standing2(); got != -200 {
		t.Errorf("no faction change: %d, want -200", got)
	}

	// a body named otherwise (a sprite alone): its race's body decides
	c3, _, standing3 := raceFactionRig(t)
	c3.land(t, workbookIllusion(519, "Elven Grace", elfMale, true), 0xFFFFFFFF, 0)
	if got := standing3(); got != 800 {
		t.Errorf("an elf's body by another name: %d, want 800", got)
	}

	// a form that is no race: the disguise, no shift
	c4, _, standing4 := raceFactionRig(t)
	c4.land(t, workbookIllusion(520, "Glamour: Clay Golem", clayGolem, true), 0xFFFFFFFF, 0)
	if !c4.w.disguisedLocked(c4.p, c4.at(10*time.Second)) {
		t.Error("the golem glamour gives no disguise")
	}
	if got := standing4(); got != -200 {
		t.Errorf("a golem's glamour: %d, want -200", got)
	}
}

// A fight never ends a race glamour's regard (jibrish, 2026-12-10: a troll in
// Glamour: Elf "should act as if he's an elf"; on Heirloom wildlife jumped
// one, he fought back and was a troll to the elves again): after an engaged
// attack or a harmful spell at a creature the bearer still has the elf's
// standing, and is told nothing. A race glamour gives no disguise (the owner,
// 2026-12-26).
func TestAFightKeepsARaceGlamoursRegard(t *testing.T) {
	for _, how := range []string{"attack", "spell"} {
		c, _, standing := raceFactionRig(t)
		c.land(t, workbookIllusion(517, "Glamour: Elf", elfMale, true), 0xFFFFFFFF, 0)
		if got := standing(); got != 800 {
			t.Fatalf("%s: as an elf %d, want 800", how, got)
		}
		at := 20 * time.Second
		harmCreature(t, c, how, at)
		for _, m := range c.sent() {
			if chatText(m) == disguiseSeenThrough {
				t.Errorf("%s: %q said of a race glamour", how, disguiseSeenThrough)
			}
		}
		if got := standing(); got != 800 {
			t.Errorf("%s: after: %d, want the elf's 800 kept", how, got)
		}
		if c.w.disguisedLocked(c.p, c.at(at+time.Second)) {
			t.Errorf("%s: a race glamour gives a disguise", how)
		}
		if m, _ := channelBody(c.p); m != elfMale || c.p.Mods.Dex != 10 {
			t.Errorf("%s: body %d, DEX +%d; want the elf's body and +10 kept", how, m, c.p.Mods.Dex)
		}
	}
}

// A disguise of a form that is no race (a golem's, with a faction change) is
// still seen through by its bearer's first harmful act on a creature (ours):
// the disguise ends, the body and stats stay to their time, and the bearer is
// told once.
func TestANonRaceDisguiseIsSeenThroughByAnAttack(t *testing.T) {
	for _, how := range []string{"attack", "spell"} {
		c, _, standing := raceFactionRig(t)
		c.land(t, workbookIllusion(520, "Glamour: Clay Golem", clayGolem, true), 0xFFFFFFFF, 0)
		at := 20 * time.Second
		if !c.w.disguisedLocked(c.p, c.at(at)) {
			t.Fatalf("%s: the golem's glamour gives no disguise", how)
		}
		harmCreature(t, c, how, at)
		said := 0
		for _, m := range c.sent() {
			if chatText(m) == disguiseSeenThrough {
				said++
			}
		}
		if said != 1 {
			t.Errorf("%s: %q said %d times, want once", how, disguiseSeenThrough, said)
		}
		if c.w.disguisedLocked(c.p, c.at(at+time.Second)) {
			t.Errorf("%s: still disguised", how)
		}
		if got := standing(); got != -200 {
			t.Errorf("%s: standing %d, want its own -200", how, got)
		}
		if m, _ := channelBody(c.p); m != clayGolem {
			t.Errorf("%s: body %d, want the golem's kept", how, m)
		}
	}
}

// harmCreature is the bearer's harmful act on the rig's creature: an engaged
// attack, or a harmful spell at it.
func harmCreature(t *testing.T, c *caster, how string, at time.Duration) {
	t.Helper()
	switch how {
	case "attack":
		if !c.w.EngageAttack(c.sess, c.npcO, Swing{Kind: 0, Delay: 3 * time.Second, Reach: 5}, c.at(at)) {
			t.Fatalf("not engaged: %x", c.sent())
		}
	case "spell":
		nuke := illusionSpell(9001, "Test Bolt", "Target, Damage 10, Instant", "")
		nuke.Def.Harmful = true
		if !c.w.StartCast(c.sess, nuke, c.npcO, c.at(at)) {
			t.Fatalf("the bolt did not begin: %x", c.sent())
		}
	}
}

// A coachman of a good faction refuses a gnome it hates and serves it in an
// elf's glamour that carries the faction change (Heirloom petition 2794: an
// evil character in an erudite glamour could use no good coach), the face
// too; once the glamour ends it refuses again.
func TestAGoodCoachServesARaceGlamour(t *testing.T) {
	c, court, _ := raceFactionRig(t)
	coach := &NPC{ServerID: 6001, Name: "Coachman Test", Level: 30, X: 104, Y: 10, Z: 100}
	c.w.NPCs[coach.ServerID] = coach
	c.w.SetNPCFactions([]database.NPCFactionRow{{Name: "coachman test", World: -1, Faction: court}})
	c.p.Factions = map[string]int{court: -900} // the gnome's own: KOS
	if !c.w.Refuses(c.sess, coach) {
		t.Fatal("the good coach served a gnome at -900")
	}
	c.land(t, workbookIllusion(517, "Glamour: Elf", elfMale, true), 0xFFFFFFFF, 0)
	if c.w.Refuses(c.sess, coach) {
		t.Errorf("in the elf's glamour (shown %d): refused", -900+800+200)
	}
	c.w.mu.Lock()
	c.w.endIllusionsLocked(c.p, 0)
	c.w.mu.Unlock()
	if !c.w.Refuses(c.sess, coach) {
		t.Error("after the glamour: served")
	}
}

// The ticket's factions (jibrish, 2026-12-07): a good city a disguise takes in
// (disguiseFloorFaction) and an evil temple.
const (
	guiseGood = "Citizens of Testmoor"
	guiseEvil = "Test Dark Temple"
)

// guiseRig is the ticket's: illusionRig's enchanter made a dark elf Shadow
// Knight woman, whose start with the good city is -1200 and a human Shadow
// Knight's 400, with the evil temple the other way round (900 and -900), among
// a guard of each; and her standing as the world sees it.
func guiseRig(t *testing.T) (c *caster, good, evil *NPC, standing func(string) int) {
	t.Helper()
	c = illusionRig(t)
	c.p.Class, c.p.Race, c.p.Sex, c.p.ModelID = 3, 2, 1, int64(darkElfFemale)
	bodies := raceBodies()
	bodies[[2]int{0, 0}], bodies[[2]int{0, 1}] = humanMale, humanFemale
	bodies[[2]int{2, 0}], bodies[[2]int{2, 1}] = darkElfMale, darkElfFemale
	c.w.SetRaceModels(bodies)
	c.w.SetFactionDefaults([]database.FactionDefault{{Name: guiseGood}, {Name: guiseEvil}})
	c.w.SetFactionStarts([]database.FactionStartRow{
		{Race: 2, Class: 3, HumType: -1, Faction: guiseGood, Standing: -1200},
		{Race: 0, Class: 3, HumType: -1, Faction: guiseGood, Standing: 400},
		{Race: 2, Class: 3, HumType: -1, Faction: guiseEvil, Standing: 900},
		{Race: 0, Class: 3, HumType: -1, Faction: guiseEvil, Standing: -900},
	})
	good = &NPC{ServerID: 6101, Name: "Good Guard Test", Level: 40, X: 104, Y: 10, Z: 100}
	evil = &NPC{ServerID: 6102, Name: "Evil Guard Test", Level: 40, X: 96, Y: 10, Z: 100}
	c.w.NPCs[good.ServerID], c.w.NPCs[evil.ServerID] = good, evil
	c.w.SetNPCFactions([]database.NPCFactionRow{
		{Name: "good guard test", World: -1, Faction: guiseGood},
		{Name: "evil guard test", World: -1, Faction: guiseEvil},
	})
	return c, good, evil, func(f string) int {
		v, _ := c.w.Standing(c.sess, f)
		return v
	}
}

// humanGuise is the enchanter's Illusion: Human as the workbook writes it
// (DEX, the faction change, the human body by its sprite); ring, as the Ring
// of Guises casts it (handlers/keeper.go's ringCast: an item's, no power, 30
// minutes, Factionless).
func humanGuise(ring bool) CastSpell {
	s := workbookIllusion(700005, "Illusion: Human", humanMale, true)
	if ring {
		s.PowerCost, s.ItemCast = 0, true
		s.Def.Duration = 30 * time.Minute
		s = s.Factionless()
	}
	return s
}

// The Ring of Guises' illusions are factionless (jibrish, 2026-12-07: "inform
// them they are factionless on the ring of guises"): a dark elf Shadow Knight
// in the ring's Illusion: Human wears the human woman's body and the guise's
// DEX, and is still a dark elf to every faction: the good city's -1200, its
// guard's refusal and attack on sight, the evil temple's 900 and its guard's
// service, no disguise (no city's floor), the faction window her own, and an
// attack of hers sees nothing through. So after a logout. The spell's own
// record is untouched.
func TestTheRingOfGuisesIsFactionless(t *testing.T) {
	c, good, evil, standing := guiseRig(t)
	if standing(guiseGood) != -1200 || standing(guiseEvil) != 900 {
		t.Fatalf("before: %d, %d", standing(guiseGood), standing(guiseEvil))
	}
	ring := humanGuise(true)
	if ring.Def.RaceFaction || ring.Def.changesFaction() {
		t.Fatal("the ring's cast still carries a faction change")
	}
	if spell := humanGuise(false); !spell.Def.changesFaction() {
		t.Fatal("Factionless took the faction change off the spell itself")
	}
	c.land(t, ring, 0xFFFFFFFF, 0)
	if m, _ := channelBody(c.p); m != humanFemale || c.p.Mods.Dex != 10 {
		t.Fatalf("the guise: body %d DEX +%d; want the human woman's and +10", m, c.p.Mods.Dex)
	}
	check := func(c *caster, standing func(string) int, when string) {
		t.Helper()
		if g, e := standing(guiseGood), standing(guiseEvil); g != -1200 || e != 900 {
			t.Errorf("%s: good %d (want the dark elf's -1200), evil %d (want 900)", when, g, e)
		}
		if c.w.disguisedLocked(c.p, time.Now()) {
			t.Errorf("%s: disguised", when)
		}
		if !c.w.Refuses(c.sess, good) || c.w.Refuses(c.sess, evil) {
			t.Errorf("%s: good guard refuses %v (want true), evil %v (want false)", when, c.w.Refuses(c.sess, good), c.w.Refuses(c.sess, evil))
		}
		c.w.mu.Lock()
		gt, et := c.w.threatensLocked(good, c.p), c.w.threatensLocked(evil, c.p)
		c.w.mu.Unlock()
		if !gt || et {
			t.Errorf("%s: good guard attacks on sight %v (want true), evil %v (want false)", when, gt, et)
		}
	}
	check(c, standing, "in the ring's guise")
	for _, f := range c.w.PlayerFactions(c.sess) {
		if f.Name == guiseGood && f.Standing != -1200 {
			t.Errorf("the faction window: %d, want her own -1200", f.Standing)
		}
	}

	// a logout and a login: the guise comes back as factionless as it was
	rows, ok := c.w.SavedEffects(c.p.ServerID, c.at(time.Minute))
	if !ok || len(rows) != 1 {
		t.Fatalf("kept %d (%v)", len(rows), ok)
	}
	d, _, _, standing2 := guiseRig(t)
	if n := d.w.RestoreEffects(d.sess, rows, d.at(time.Hour)); n != 1 {
		t.Fatalf("restored %d", n)
	}
	if m, _ := channelBody(d.p); m != humanFemale {
		t.Errorf("after the login: body %d, want the human woman's", m)
	}
	d.npc, d.npcO = c.npc, c.npcO
	check(d, standing2, "after the login")

	// her attack: nothing to see through
	if !c.w.EngageAttack(c.sess, c.npcO, Swing{Kind: 0, Delay: 3 * time.Second, Reach: 5}, c.at(20*time.Second)) {
		t.Fatalf("not engaged: %x", c.sent())
	}
	for _, m := range c.sent() {
		if chatText(m) == disguiseSeenThrough {
			t.Errorf("%q said of the ring's guise", disguiseSeenThrough)
		}
	}
	if m, _ := channelBody(c.p); m != humanFemale {
		t.Errorf("after her attack: body %d, want the human woman's", m)
	}
}

// The control: the enchanter's own Illusion: Human, the same spell, keeps its
// faction change (Heirloom petition 2792): the good city sees a human Shadow
// Knight (-1200 + 400 + 1200 = 400), the evil temple too (900 - 900 - 900 =
// -900); no disguise (a race form's: the owner, 2026-12-26), so the evil guard
// attacks on sight and the good does not; the good guard serves and the evil
// refuses; her attack keeps it all (jibrish, 2026-12-10: a fight never ends a
// race's regard).
func TestAnEnchantersIllusionStillChangesFaction(t *testing.T) {
	c, good, evil, standing := guiseRig(t)
	c.land(t, humanGuise(false), 0xFFFFFFFF, 0)
	if m, _ := channelBody(c.p); m != humanFemale {
		t.Fatalf("the illusion's body: %d, want the human woman's", m)
	}
	if g, e := standing(guiseGood), standing(guiseEvil); g != 400 || e != -900 {
		t.Errorf("as a human: good %d (want 400), evil %d (want -900)", g, e)
	}
	c.w.mu.Lock()
	if g := c.w.illusionStandingLocked(c.p, guiseGood); g != 400 {
		t.Errorf("the good city before the floor: %d, want 400", g)
	}
	gt, et := c.w.threatensLocked(good, c.p), c.w.threatensLocked(evil, c.p)
	c.w.mu.Unlock()
	if c.w.disguisedLocked(c.p, time.Now()) || gt || !et {
		t.Errorf("disguised %v, attacked on sight by the good guard %v, the evil %v; want no disguise, the evil's attack", c.w.disguisedLocked(c.p, time.Now()), gt, et)
	}
	if c.w.Refuses(c.sess, good) || !c.w.Refuses(c.sess, evil) {
		t.Errorf("good guard refuses %v (want false), evil %v (want true)", c.w.Refuses(c.sess, good), c.w.Refuses(c.sess, evil))
	}
	if !c.w.EngageAttack(c.sess, c.npcO, Swing{Kind: 0, Delay: 3 * time.Second, Reach: 5}, c.at(20*time.Second)) {
		t.Fatalf("not engaged: %x", c.sent())
	}
	said := 0
	for _, m := range c.sent() {
		if chatText(m) == disguiseSeenThrough {
			said++
		}
	}
	if said != 0 || standing(guiseGood) != 400 || standing(guiseEvil) != -900 {
		t.Errorf("after her attack: said %d (want 0), good %d (want 400), evil %d (want -900)", said, standing(guiseGood), standing(guiseEvil))
	}
}
