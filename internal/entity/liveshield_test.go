package entity

import (
	"strings"
	"testing"
	"time"
)

// onShard makes this server that shard for the test (SetWornShieldShard).
func onShard(t *testing.T, id string) {
	t.Helper()
	SetWornShieldShard(id)
	t.Cleanup(func() { SetWornShieldShard("") })
}

// liveShield is the item as the Live shard reads it.
func liveShield(t *testing.T, id int, name string) WornShield {
	t.Helper()
	onShard(t, "live")
	s, ok := WornShieldOf(id, name)
	if !ok {
		t.Fatalf("%d %q does nothing at a hit on Live", id, name)
	}
	return s
}

// The Live shard's own worn items are its alone (work board 2689 and 2691):
// any other shard has the Tower of Woe as it was and nothing of Firesheen's.
func TestTheLiveShardsWornItemsAreItsOwn(t *testing.T) {
	woe := WornShield{Damage: 50, Heal: 25, HealResist: StatAR, ResistedHeal: 5}
	for _, id := range []string{"live", "Live", " LIVE "} {
		onShard(t, id)
		if s, ok := WornShieldOf(6069, "Firesheen Shield"); !ok || s != (WornShield{Item: "Firesheen Shield", Heal: 25}) {
			t.Errorf("shard %q: Firesheen %+v %v", id, s, ok)
		}
		woe.Item = " tower of woe "
		if s, ok := WornShieldOf(6089, " tower of woe "); !ok || s != woe {
			t.Errorf("shard %q: the Tower of Woe %+v %v", id, s, ok)
		}
	}
	for _, id := range []string{"", "heirloom", "vanilla", "live2"} {
		onShard(t, id)
		if s, ok := WornShieldOf(6069, "Firesheen Shield"); ok {
			t.Errorf("shard %q: Firesheen %+v", id, s)
		}
		if s, ok := WornShieldOf(6089, "Tower of Woe"); !ok || s != (WornShield{Item: "Tower of Woe", Damage: 90, Heal: 45}) {
			t.Errorf("shard %q: the Tower of Woe %+v %v", id, s, ok)
		}
	}
}

// No copy, namesake or other name takes a Live item's effect: each reads on
// Live as it does on Heirloom.
func TestNoCopyTakesALiveWornItem(t *testing.T) {
	SetAscendedItems(map[int]int{996059: 6069, 985341: 6089})
	SetImportedItems(map[int]int{990011: 6089})
	t.Cleanup(func() {
		SetAscendedItems(nil)
		SetImportedItems(nil)
	})
	for _, c := range []struct {
		id   int
		name string
	}{
		{996059, "Ascended Firesheen Shield"}, {996059, "Firesheen Shield"},
		{985341, "Ascended Tower of Woe"}, {985341, "Tower of Woe"},
		{990011, "Imported Tower of Woe"}, {990011, "Tower of Woe"},
		{1, "Weakened Tower of Woe"}, {6089, "Weakened Tower of Woe"},
		{1, "Firesheen Shield"}, {0, "Tower of Woe"},
		{6069, "Tower of Woe"}, {6089, "Firesheen Shield"}, {6069, "Another Shield"},
		{1, "Crown of the Jaguar"}, {1, "Breastplate of the Anointed"},
	} {
		onShard(t, "heirloom")
		want, wantOK := WornShieldOf(c.id, c.name)
		onShard(t, "live")
		if got, ok := WornShieldOf(c.id, c.name); ok != wantOK || got != want {
			t.Errorf("%d %q on Live: %+v %v, want Heirloom's %+v %v", c.id, c.name, got, ok, want, wantOK)
		}
	}
	// the controls: the copies of the Tower do answer
	for _, id := range []int{985341, 990011} {
		if s, ok := WornShieldOf(id, "Tower of Woe"); !ok || s.Damage == 0 || s.Damage == 50 || s.HealResist != StatNone {
			t.Errorf("copy %d: %+v %v", id, s, ok)
		}
	}
}

// answerHit is the worn item's answer to one hit of the creature's: what the
// wearer is healed, and what the creature takes.
func answerHit(t *testing.T, s WornShield, set func(r *procRig)) (healed, dealt int) {
	t.Helper()
	r := newProcRig(t)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.friend.Gear.Shields = []WornShield{s}
	r.friend.HP = r.friend.MaxHPNow() - 200
	if set != nil {
		set(r)
	}
	hp, foe := r.friend.HP, r.npc.HP
	r.w.playerShieldsLocked(r.fsess, r.friend, r.npc, r.at(0))
	return int(r.friend.HP - hp), int(foe - r.npc.HP)
}

// resists gives the rig's creature that much of those kinds, in percent.
func resists(kind string, pct int) func(r *procRig) {
	return func(r *procRig) {
		tm := &ClassTemplate{}
		tm.ResistKind, tm.ResistPct = kind, pct
		r.npc.tmpl = tm
	}
}

// Firesheen heals its wearer 25 at every hit, whatever the creature resists,
// and does it no damage.
func TestFiresheenHealsAtEveryHit(t *testing.T) {
	s := liveShield(t, 6069, "Firesheen Shield")
	for _, set := range []func(*procRig){nil, resists("AR", 100), resists("FR", 100)} {
		for range 10 {
			if healed, dealt := answerHit(t, s, set); healed != 25 || dealt != 0 {
				t.Fatalf("healed %d and dealt %d, want 25 and 0", healed, dealt)
			}
		}
	}
}

// The Tower of Woe deals 50 whatever the creature resists; its heal is 25 at
// none of the creature's AR, in a line down to 5 at all of it.
func TestTheTowerOfWoesHealFallsWithTheCreaturesAR(t *testing.T) {
	s := liveShield(t, 6089, "Tower of Woe")
	for pct, want := range map[int]int{0: 25, 1: 25, 2: 25, 3: 24, 25: 20, 50: 15, 75: 10, 90: 7, 98: 5, 100: 5} {
		if healed, dealt := answerHit(t, s, resists("AR", pct)); healed != want || dealt != 50 {
			t.Errorf("at %d%% AR: healed %d and dealt %d, want %d and 50", pct, healed, dealt, want)
		}
	}
	for what, set := range map[string]func(*procRig){"no template": nil, "another resist": resists("FR,CR,LR,PR,DR", 100)} {
		if healed, dealt := answerHit(t, s, set); healed != 25 || dealt != 50 {
			t.Errorf("%s: healed %d and dealt %d, want 25 and 50", what, healed, dealt)
		}
	}
	if healed, _ := answerHit(t, s, resists("FR,AR", 50)); healed != 15 {
		t.Errorf("AR among others at 50%%: healed %d, want 15", healed)
	}
	// out of range
	if lo, hi := s.atResist(25, -20), s.atResist(25, 250); lo != 25 || hi != 5 {
		t.Errorf("below none %d, over all %d, want 25 and 5", lo, hi)
	}
}

// A debuff of the creature's AR raises the Tower's heal while it is on, and
// another kind's does not.
func TestAnARDebuffRaisesTheTowersHeal(t *testing.T) {
	s := liveShield(t, 6089, "Tower of Woe")
	with := func(mods StatMods, until time.Duration) (int, int) {
		return answerHit(t, s, func(r *procRig) {
			resists("AR", 75)(r)
			r.npc.Effects = []*ActiveEffect{{SpellID: 1, Until: r.at(until), Mods: mods}}
		})
	}
	// 105 off is 25 points of the 75, as TestACreatureStrongInAResist has it
	if healed, dealt := with(StatMods{AR: -105}, time.Minute); healed != 15 || dealt != 50 {
		t.Errorf("105 AR off 75%%: healed %d and dealt %d, want 15 and 50", healed, dealt)
	}
	if healed, _ := with(StatMods{FR: -105}, time.Minute); healed != 10 {
		t.Errorf("105 FR off: healed %d, want 10", healed)
	}
}

// A hit the Tower's damage kills at heals by the creature's AR all the same.
func TestTheTowersKillingAnswerHealsByItsAR(t *testing.T) {
	s := liveShield(t, 6089, "Tower of Woe")
	var foe *NPC
	healed, _ := answerHit(t, s, func(r *procRig) {
		resists("AR", 100)(r)
		r.npc.HP = 10
		foe = r.npc
	})
	if !foe.Dead {
		t.Fatal("the creature lived")
	}
	if healed != 5 {
		t.Errorf("healed %d, want 5", healed)
	}
}

// A charmed creature that kept its resists has those, not its template's; any
// other item's heal never falls.
func TestWhichARAWornHealReads(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tmpl := func(pct int) *ClassTemplate {
		tm := &ClassTemplate{}
		tm.ResistKind, tm.ResistPct = "AR", pct
		return tm
	}
	kept := &NPC{tmpl: tmpl(100), Charm: &charmHold{resists: tmpl(50)}}
	for what, c := range map[string]struct {
		npc  *NPC
		stat Stat
		want int
	}{
		"none": {nil, StatAR, 0}, "no template": {&NPC{}, StatAR, 0}, "its own": {&NPC{tmpl: tmpl(75)}, StatAR, 75},
		"kept through a charm": {kept, StatAR, 50}, "a charm that kept none": {&NPC{tmpl: tmpl(75), Charm: &charmHold{}}, StatAR, 75},
		"no resist": {kept, StatNone, 0}, "another": {kept, StatFR, 0},
	} {
		if got := creatureResistPct(c.stat, c.npc, now); got != c.want {
			t.Errorf("%s: %d, want %d", what, got, c.want)
		}
	}
	if got := (WornShield{Heal: 45}).atResist(45, 100); got != 45 {
		t.Errorf("another item's heal at 100%%: %d, want 45", got)
	}
	if healed, dealt := answerHit(t, WornShield{Damage: 90, Heal: 45}, resists("AR", 100)); healed != 45 || dealt != 90 {
		t.Errorf("another item at 100%% AR: healed %d and dealt %d, want 45 and 90", healed, dealt)
	}
}

// In a duel the Tower's damage is halved as every duel hit is. Its heal is
// whole against a duelist and a pet with no resists of its own, and falls
// only with those a charmed pet kept.
func TestTheTowerOfWoeInADuel(t *testing.T) {
	s := liveShield(t, 6089, "Tower of Woe")
	tm := &ClassTemplate{}
	tm.ResistKind, tm.ResistPct = "AR", 75
	for _, c := range []struct {
		what string
		pet  *NPC
		heal int
	}{
		{"a duelist", nil, 25},
		{"a pet", &NPC{ServerID: 3333, Name: "Pet", HP: 1000, MaxHP: 1000}, 25},
		{"a pet's template", &NPC{ServerID: 3333, Name: "Pet", HP: 1000, MaxHP: 1000, tmpl: tm}, 25},
		{"a charmed pet's kept resists", &NPC{ServerID: 3333, Name: "Pet", HP: 1000, MaxHP: 1000, Charm: &charmHold{resists: tm}}, 10},
	} {
		d := newDuelists(t)
		duel := d.start(t)
		d.b.Gear.Shields = []WornShield{s}
		d.b.HP = d.b.MaxHP - 100
		mark := duelMark{t: d.a}
		if c.pet != nil {
			c.pet.Owner = d.a.ServerID
			d.w.NPCs[c.pet.ServerID] = c.pet
			mark = duelMark{pet: c.pet}
		}
		aHP, bHP := d.a.HP, d.b.HP
		d.w.mu.Lock()
		d.w.duelAnswerLocked(duel, d.b, mark, d.at(time.Second))
		d.w.mu.Unlock()
		if got := d.b.HP - bHP; got != c.heal {
			t.Errorf("%s: healed %d, want %d", c.what, got, c.heal)
		}
		dealt := aHP - d.a.HP
		if c.pet != nil {
			dealt = 1000 - c.pet.HP
		}
		if dealt != 25 {
			t.Errorf("%s: took %d, want 25", c.what, dealt)
		}
	}
}

// The GM panel's reading of the two (item_reading).
func TestALiveWornItemIsExplained(t *testing.T) {
	if got := liveShield(t, 6089, "Tower of Woe").Explain(); !strings.Contains(got, "50 damage back") ||
		!strings.Contains(got, "25 (at none of the creature's Arcane) down to 5 (at all of it) health back") {
		t.Errorf("the Tower of Woe: %q", got)
	}
	if got := liveShield(t, 6069, "Firesheen Shield").Explain(); !strings.Contains(got, "25 health back") ||
		strings.Contains(got, "damage") || strings.Contains(got, "down to") {
		t.Errorf("Firesheen: %q", got)
	}
}
