package handlers

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// lockContent makes one locked pack of these the test's locks.
func lockContent(t *testing.T, locks ...content.Lock) {
	t.Helper()
	for i := range locks {
		locks[i].Pack = "test"
	}
	content.Use(content.Make([]content.Pack{{Name: "test", Title: "The Test Pack", Locked: true}}, locks))
	t.Cleanup(func() { content.Use(nil) })
}

// setAside is a GM's #contentlock off for the character, over at the test's end.
func setAside(t *testing.T, char uint32, account int64) {
	content.SetBypass(char, account, true)
	t.Cleanup(func() { content.SetBypass(char, account, false) })
}

// A locked world is none a client may be sent to: every travel gate asks
// CanLoadWorld. The control: the disc's others; a bypassed character goes.
func TestALockedWorldIsNoWorldToTravelTo(t *testing.T) {
	c := newChatWorld(t)
	s, p := c.join(1, "Tester", 25000, 15000, 0)
	p.CharServerID = 77
	s.SetCharacterServerID(77)
	lockContent(t, content.Lock{Kind: content.World, Ref: 3})
	if CanLoadWorld(s, 3) || CanLoadWorld(nil, 3) || !CanLoadWorld(s, 2) {
		t.Fatalf("world 3 %v (none %v), world 2 %v", CanLoadWorld(s, 3), CanLoadWorld(nil, 3), CanLoadWorld(s, 2))
	}
	if !strings.Contains(TeleportClosed(3), "The Test Pack") || !strings.Contains(CannotLoad("Tester", 3), "The Test Pack") {
		t.Errorf("why: %q, %q", TeleportClosed(3), CannotLoad("Tester", 3))
	}
	h := &InteractHandler{gameWorld: c.gw}
	h.travel(s, p, entity.CoachDest{Name: "Odus", World: 3, X: 1, Y: 2, Z: 3})
	if _, _, _, ok := teleported(s); ok || p.World != 0 {
		t.Fatal("the coach went to a locked world")
	}
	setAside(t, 77, 1)
	if !CanLoadWorld(s, 3) {
		t.Error("bypassed, still refused")
	}
}

// A character standing in a world as it is locked is sent home and told why;
// the control elsewhere is left where it is.
func TestTheSweepSendsHomeFromALockedWorld(t *testing.T) {
	c := newChatWorld(t)
	s, p := c.join(1, "Inside", 5000, 5000, 3)
	o, op := c.join(2, "Outside", 25000, 15000, 0)
	for _, x := range []*session.Session{s, o} {
		x.SetCharacterInWorld(true)
	}
	p.HP, p.MaxHP, op.HP, op.MaxHP = 10, 10, 10, 10
	if n := SendHomeFromLocked(c.gw, c.sm); n != 0 {
		t.Fatalf("nothing locked: %d sent home", n)
	}
	lockContent(t, content.Lock{Kind: content.World, Ref: 3})
	if n := SendHomeFromLocked(c.gw, c.sm); n != 1 {
		t.Fatalf("%d sent home, want 1", n)
	}
	if _, _, w, ok := teleported(s); !ok || w != 0 || p.World != 0 {
		t.Errorf("the one inside: teleported %v to world %d, stands in %d", ok, w, p.World)
	}
	if _, _, _, ok := teleported(o); ok {
		t.Error("the one outside was moved")
	}
}

// A login saved in a locked world stands at its bind point, or, that locked
// too, where a login without a place does; unlocked, where it was saved.
func TestALoginInALockedWorldIsAtItsBind(t *testing.T) {
	r := newCreationRig(t, entity.CreationRules{})
	s := r.session()
	rec := &database.CharacterRecord{CharName: "Lostin", AccountID: 5, World: 3, X: 5000, Y: 50, Z: 5000}
	if err := r.store.Create(rec); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveBind(rec.ServerID, database.BindRow{World: 1, X: 7000, Y: 60, Z: 7000, Spiritmaster: "Test"}); err != nil {
		t.Fatal(err)
	}
	place := func() database.CharacterRecord {
		at := *rec
		r.h.loginPlace(s, &at)
		return at
	}
	if at := place(); at.World != 3 || at.X != 5000 {
		t.Fatalf("the control: world %d (%.0f)", at.World, at.X)
	}
	lockContent(t, content.Lock{Kind: content.World, Ref: 3})
	if at := place(); at.World != 1 || at.X != 7000 {
		t.Errorf("locked: world %d (%.0f), want its bind in 1", at.World, at.X)
	}
	lockContent(t, content.Lock{Kind: content.World, Ref: 3}, content.Lock{Kind: content.World, Ref: 1})
	if at := place(); at.World != 0 {
		t.Errorf("its bind locked too: world %d, want 0", at.World)
	}
}

// A locked race or class is not made, and a character of one is refused entry,
// its row and name kept; its GM's bypass lets it in, and lets one be made.
func TestALockedRaceOrClassIsNotPlayed(t *testing.T) {
	r := newCreationRig(t, entity.CreationRules{})
	if r.createChar(r.session(), "Before", 0, 0, 0, 2) == nil {
		t.Fatal("the control: not made")
	}
	rec, _ := r.store.GetByName("Before")
	refused := func() bool { return r.h.contentRefused(r.session(), rec) }
	if refused() {
		t.Fatal("the control: refused")
	}
	for _, l := range []content.Lock{{Kind: content.Race, Ref: 0}, {Kind: content.Class, Ref: 0}} {
		lockContent(t, l)
		s := r.session()
		if r.createChar(s, "Newone", 0, 0, 0, 2) != nil || sentOp(s, protocol.OpcodeCreateCharFailed) == nil {
			t.Fatalf("%v: made, or no refusal sent", l)
		}
		s = r.session()
		if !r.h.contentRefused(s, rec) || sentOp(s, protocol.OpcodeCharSelectAreaUnavailable) == nil {
			t.Fatalf("%v: let in, or no notice sent", l)
		}
	}
	if again, err := r.store.GetByName("Before"); err != nil || again == nil {
		t.Fatalf("its name: %v", err)
	}
	setAside(t, uint32(rec.ServerID), 5)
	if refused() {
		t.Error("bypassed: refused")
	}
	if r.createChar(r.session(), "Newone", 0, 0, 0, 2) == nil {
		t.Error("the bypassed account's creation refused")
	}
}

// A race of our own that is locked is not made by a message naming it, though the
// config opens such races, nor played by a character that is one already.
func TestALockedRaceOfOursIsNotMade(t *testing.T) {
	r := newCreationRig(t, entity.CreationRules{Races: true, AllClasses: true})
	if r.createChar(r.session(), "Froggy", 10, 0, 0, 1) == nil {
		t.Fatal("the control: not made")
	}
	rec, _ := r.store.GetByName("Froggy")
	lockContent(t, content.Lock{Kind: content.Race, Ref: 10}, content.Lock{Kind: content.Race, Ref: 11}, content.Lock{Kind: content.Race, Ref: 12})
	for _, race := range []int64{10, 11, 12} {
		s := r.session()
		if r.createChar(s, "Newone", race, 0, 0, 1) != nil || sentOp(s, protocol.OpcodeCreateCharFailed) == nil {
			t.Errorf("race %d: made, or no refusal sent", race)
		}
	}
	if !r.h.contentRefused(r.session(), rec) {
		t.Error("the froglok made before is let in")
	}
	if got := mercOtherRaces(); len(got) != 0 {
		t.Errorf("a mercenary may still be %v", got)
	}
}

// A quest of a locked pack, and one whose reward is a locked item, are not
// offered; unlocked, they are.
func TestALockedQuestIsNotOffered(t *testing.T) {
	f := newQuestFixture(t)
	if !f.offered() {
		t.Fatal("the control: not offered")
	}
	for _, l := range []content.Lock{{Kind: content.Quest, Ref: 10010}, {Kind: content.Item, Ref: int64(f.aura)}} {
		lockContent(t, l)
		if f.offered() {
			t.Errorf("%v: offered", l)
		}
		content.Use(nil)
		if !f.offered() {
			t.Errorf("%v unlocked: not offered", l)
		}
	}
	lockContent(t, content.Lock{Kind: content.Quest, Ref: 10010})
	setAside(t, f.sid, 1)
	if !f.offered() {
		t.Error("bypassed: not offered")
	}
}

// A quest under way whose reward is locked takes nothing for it: the giver says
// so and the items stay. Unlocked, the same hand-in does the step.
func TestAHandInForALockedRewardTakesNothing(t *testing.T) {
	f, kellina := roomQuest(t)
	f.own(f.pincer, 2)
	lockContent(t, content.Lock{Kind: content.Item, Ref: int64(f.aura)})
	f.tw.talk(kellina)
	m := f.msgs()
	if len(m) > 0 && strings.Contains(strings.Join(m, "|"), "I have the pincers.") {
		f.tw.pick(boxID(m), 0)
		m = f.msgs()
	}
	if !strings.Contains(strings.Join(m, "|"), "cannot go on yet") {
		t.Errorf("not told: %q", m)
	}
	if s, _ := f.progress(10010); s != 2 || f.held(f.pincer) != 2 || f.held(f.aura) != 0 {
		t.Fatalf("locked: step %d, %d pincers, %d auras", s, f.held(f.pincer), f.held(f.aura))
	}
	content.Use(nil)
	f.handIn(kellina)
	if s, d := f.progress(10010); s != 0 || d != 1 || f.held(f.pincer) != 0 || f.held(f.aura) != 1 {
		t.Fatalf("unlocked: step %d, done %d, %d pincers, %d auras", s, d, f.held(f.pincer), f.held(f.aura))
	}
}

// A merchant neither lists nor sells a locked item; the other stays.
func TestAMerchantDoesNotSellALockedItem(t *testing.T) {
	f := newBackFixture(t)
	f.catalog(f.bait, 20, 100)
	f.catalog(f.sword, 1, 100)
	all := len(f.open().rows)
	lockContent(t, content.Lock{Kind: content.Item, Ref: int64(f.sword)})
	if got := len(f.open().rows); got != all-1 {
		t.Fatalf("%d wares, %d with one locked", all, got)
	}
}

// Nothing hands out a locked item but a GM's own gift.
func TestALockedItemIsNotGiven(t *testing.T) {
	f := newQuestFixture(t)
	pat, err := f.qe.items.GetItemPattern(f.aura)
	if err != nil {
		t.Fatal(err)
	}
	lockContent(t, content.Lock{Kind: content.Item, Ref: int64(f.aura)})
	if n, err := GiveItemNow(f.tw.s, f.tw.w, f.inv, *pat, 1); n != 0 || err != ErrItemLocked || f.held(f.aura) != 0 {
		t.Fatalf("given %d, %v", n, err)
	}
	if n, err := GMGiveItemNow(f.tw.s, f.tw.w, f.inv, *pat, 1); n != 1 || err != nil {
		t.Fatalf("a GM's: %d, %v", n, err)
	}
}

// A corpse holds none of a locked item, whether its loot was rolled before the
// lock or after; what else it holds is as it was, and at the unlock it drops again.
func TestACorpseHoldsNoLockedItem(t *testing.T) {
	_, h := ratesDB(t)
	names := func(seed uint64) []string {
		items, _ := corpseLoot(h, ratesScout(), seed)
		return lootNamesOf(items)
	}
	var seed uint64
	for s := uint64(1); s < 500 && seed == 0; s++ {
		if items, _ := corpseLoot(h, ratesScout(), s); slices.ContainsFunc(items, func(e database.CharInventoryEntry) bool { return e.Pattern.PatternID == ratesSword }) {
			seed = s
		}
	}
	if seed == 0 {
		t.Fatal("no seed drops the sword")
	}
	before := names(seed)
	lockContent(t, content.Lock{Kind: content.Item, Ref: ratesSword})
	for s := uint64(1); s < 500; s++ {
		items, _ := corpseLoot(h, ratesScout(), s)
		for _, it := range items {
			if it.Pattern.PatternID == ratesSword {
				t.Fatalf("seed %d drops the locked sword", s)
			}
		}
	}
	content.Use(nil)
	if got := names(seed); !slices.Equal(got, before) {
		t.Fatalf("unlocked: %v, was %v", got, before)
	}
}

// ReloadContent puts the tables in force and #content opens a pack only once
// confirmed, by a GM alone; #contentlock sets the locks aside for one.
func TestContentCommandOpensAPack(t *testing.T) {
	c, gs, gp, ps, _ := gmWorld(t)
	db, _ := newSafeDB(t)
	c.h.contentDB = db
	gp.CharServerID = 901
	t.Cleanup(func() { content.Use(nil); content.SetBypass(901, 1, false) })
	for _, q := range []string{
		`INSERT INTO contentpacks (pack, title, locked) VALUES ('frontiers', 'Frontiers', 1)`,
		`INSERT INTO contentlocks (pack, kind, ref) VALUES ('frontiers', 'world', 3), ('frontiers', 'level', 50)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReloadContent(db, c.gw, c.sm); err != nil {
		t.Fatal(err)
	}
	locked := func() bool { _, on := content.Locked(content.World, 3); return on }
	said := func(s *session.Session) string {
		var out []string
		for _, l := range heard(t, s) {
			out = append(out, l.text)
		}
		s.Queue().GetPending()
		return strings.Join(out, "|")
	}
	if !locked() {
		t.Fatal("not in force")
	}
	c.say(ps, "#content unlock frontiers")
	c.say(ps, "#content confirm")
	if !locked() || !strings.Contains(said(ps), "Unrecognized") {
		t.Fatal("a player's #content was taken")
	}
	c.say(gs, "#content")
	if m := said(gs); !strings.Contains(m, "frontiers [locked] Frontiers: 1 world, level cap 50") {
		t.Fatalf("the list: %s", m)
	}
	c.say(gs, "#content confirm") // nothing asked
	c.say(gs, "#content unlock Frontiers")
	if !locked() {
		t.Fatal("opened before its confirmation")
	}
	c.say(gs, "/content confirm")
	if locked() {
		t.Fatalf("confirmed, still locked: %s", said(gs))
	}
	if m := said(ps); strings.Contains(m, "New content") {
		t.Errorf("players were told unasked: %s", m)
	}
	c.say(gs, "#content lock frontiers")
	c.say(gs, "#content confirm")
	if !locked() {
		t.Fatal("not locked again")
	}
	c.say(gs, "#contentlock off")
	if _, on := content.LockedFor(901, content.World, 3); on || !locked() {
		t.Errorf("#contentlock off: for the GM %v, for all %v", on, locked())
	}
	c.say(gs, "/contentlock on")
	if _, on := content.LockedFor(901, content.World, 3); !on {
		t.Error("#contentlock on: still set aside")
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM gm_audit WHERE tbl = 'contentpacks' AND accountid = 1`).Scan(&n)
	if n != 2 {
		t.Errorf("%d audit lines, want 2", n)
	}
}

// A scroll of a locked spell is not scribed and is kept; unlocked, it is.
func TestAScrollOfALockedSpellIsKept(t *testing.T) {
	f := newScribeFixture(t)
	f.spell(458, "Minor Remedy", 4)
	f.own(f.item("Minor Remedy", true, healerMask, 4, 1), 1)
	f.loadList()
	lockContent(t, content.Lock{Kind: content.Spell, Ref: 458})
	mustOps(t, f.use(0), protocol.OpcodeColoredChat)
	content.Use(nil)
	mustOps(t, f.use(0), protocol.OpcodeRemoveInvItem, protocol.OpcodeAbilityAdd)
}

// A locked recipe, or one of a locked product, is not made and takes nothing.
func TestALockedRecipeIsNotMade(t *testing.T) {
	f := newCraftFixture(t)
	rec := &database.CraftRecipe{ID: testRecipe, Name: "Test Plate", Product: f.plate}
	if recipeLocked(f.sid, rec) != "" {
		t.Fatal("the control: locked")
	}
	for _, l := range []content.Lock{{Kind: content.Recipe, Ref: testRecipe}, {Kind: content.Item, Ref: int64(f.plate)}} {
		lockContent(t, l)
		if !strings.Contains(recipeLocked(f.sid, rec), "The Test Pack") {
			t.Errorf("%v: open", l)
		}
	}
}

// A locked trigger does not fire, and says so; unlocked, it does.
func TestALockedTriggerDoesNotFire(t *testing.T) {
	w := newTrigWorld(t)
	w.set(7, "The Test", "near", 0, `[{"do":"broadcast","text":"Hello."}]`)
	lockContent(t, content.Lock{Kind: content.Trigger, Ref: 7})
	if lines, err := w.fire(7); !errors.Is(err, ErrTriggerOff) || !strings.Contains(strings.Join(lines, "|"), "The Test Pack") {
		t.Fatalf("locked: %v, %v", lines, err)
	}
	content.Use(nil)
	if _, err := w.fire(7); err != nil {
		t.Fatalf("unlocked: %v", err)
	}
}

// The options of a step's choice a locked pack holds are not shown, two of them
// as one, and the caller's own list is left as it was.
func TestLockedOptionsAreNotShown(t *testing.T) {
	st := &database.QuestStep{Choices: database.StepChoices{Options: []database.StepOption{
		{Answer: "A", Reward: database.ClassReward{Spells: []int{901}}},
		{Answer: "B", Reward: database.ClassReward{Items: []database.ItemCount{{PatternID: 902}}}},
		{Answer: "C", Reward: database.ClassReward{Spells: []int{903}}},
	}}}
	if got := openOptions(7, st, nil); got != nil {
		t.Fatalf("nothing locked: %v, want nil (all of them)", got)
	}
	lockContent(t, content.Lock{Kind: content.Spell, Ref: 901}, content.Lock{Kind: content.Item, Ref: 902})
	if got := openOptions(7, st, nil); !slices.Equal(got, []bool{false, false, true}) {
		t.Errorf("two of three locked: %v", got)
	}
	shown := []bool{true, true, false}
	if got := openOptions(7, st, shown); !slices.Equal(got, []bool{false, false, false}) || !slices.Equal(shown, []bool{true, true, false}) {
		t.Errorf("two locked, the third not for it: %v, the caller's own list %v", got, shown)
	}
}
