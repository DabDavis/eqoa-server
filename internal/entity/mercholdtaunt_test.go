package entity

import (
	"testing"
	"time"
)

// mercholdtaunt.go: a tank merc keeps a lead on what fights it, and the power for a round of its
// quick taunts, with the taunt setting above 0. The spells, figures and settings are made up.

// holdKit is a tank's book: two quick taunts (200 and 100 hate, 50 and 30 power), a slow one
// (300 hate, recast 5 minutes), and what else is given.
func holdKit(extra ...CastSpell) []CastSpell {
	jeer := bookSpell(9701, "Test Jeer", 1, 0, 5*time.Second, 50, "Target, Increase Hate by 200")
	sneer := bookSpell(9702, "Test Sneer", 1, 0, 5*time.Second, 30, "Target, Increase Hate by 100")
	pillar := bookSpell(9703, "Test Pillar", 1, 0, 5*time.Minute, 70, "Target, Increase Hate by 300")
	return append([]CastSpell{pillar, jeer, sneer}, extra...)
}

// holdRig671 is a merc of class with the book, the setting add, and a creature fighting it on which
// it has 10,000 hate.
type holdRig671 struct {
	*mercRig
	ms   *mercState
	crab *NPC
}

func newHoldRig671(t *testing.T, class, add int, book ...CastSpell) *holdRig671 {
	t.Helper()
	r := newMercRig(t)
	ms := r.hire(r.kit(class, 0, 0, book...), MercAssist)
	crab := r.creature("a test crab", 40, 2)
	crab.HP, crab.MaxHP = 900000, 900000
	r.w.mu.Lock()
	r.w.tauntAddPct = add
	crab.Threats = map[EntityID]int64{ms.npc.ServerID: 10000}
	crab.CurrentEnemy = ms.npc.ServerID
	r.w.mu.Unlock()
	ms.npc.Power, ms.npc.MaxPower = 5000, 5000
	return &holdRig671{mercRig: r, ms: ms, crab: crab}
}

// turn runs fn on a fresh turn (nothing cast, nothing on cooldown) and returns the spell it began,
// "" for none.
func (h *holdRig671) turn(fn func(now time.Time) bool) string {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	h.w.mercCasts = nil
	h.ms.ready = map[int]time.Time{}
	h.ms.artReady, h.ms.busy = time.Time{}, time.Time{}
	now := h.at(time.Minute)
	if !fn(now) || len(h.w.mercCasts) == 0 {
		return ""
	}
	return h.w.mercCasts[len(h.w.mercCasts)-1].spell.Name
}

func (h *holdRig671) taunt() string {
	return h.turn(func(now time.Time) bool { return h.w.mercTauntTurnLocked(h.ms, h.crab, now) })
}

func (h *holdRig671) attack() string {
	return h.turn(func(now time.Time) bool { return h.w.mercAttackTurnLocked(h.ms, h.crab, now) })
}

func (h *holdRig671) debuff() string {
	return h.turn(func(now time.Time) bool { return h.w.mercDebuffTurnLocked(h.ms, h.crab, now) })
}

// set gives id hate on the crab.
func (h *holdRig671) set(id EntityID, hate int64) {
	h.w.mu.Lock()
	h.crab.Threats[id] = hate
	h.w.mu.Unlock()
}

func isQuick(name string) bool { return name == "Test Jeer" || name == "Test Sneer" }

// A holding tank taunts while its lead is under twice its strongest quick taunt's hate, and not at
// it or above: at two settings, for each tank class. The slow taunt's bigger hate is not the
// measure. With no one else on the list it does not taunt. The control: at 0 it never taunts what
// fights it.
func TestMercHoldTauntKeepsALead(t *testing.T) {
	// the strongest quick taunt's hate: 200 x 1.45 = 290, at the setting, then a tank's 105%
	for add, strongest := range map[int]int64{150: 457, 250: 761} {
		for _, class := range []int{0, 2, 3} {
			h := newHoldRig671(t, class, add, holdKit()...)
			var jeerHate int64
			h.w.mu.Lock()
			for _, sp := range h.ms.mercBook() {
				if sp.s.Name == "Test Jeer" {
					jeerHate = h.w.mercTauntHateLocked(h.ms, sp.s)
				}
			}
			h.w.mu.Unlock()
			if jeerHate != strongest {
				t.Fatalf("setting %d, class %d: the jeer's hate %d, want %d", add, class, jeerHate, strongest)
			}
			if got := h.taunt(); got != "" {
				t.Errorf("setting %d, class %d: no one else on the list, it cast %q", add, class, got)
			}
			const other EntityID = 99001
			for _, c := range []struct {
				lead  int64
				taunt bool
			}{{2*strongest - 1, true}, {2 * strongest, false}, {2*strongest + 1, false}, {-5000, true}} {
				h.set(other, 10000-c.lead)
				got := h.taunt()
				if c.taunt && !isQuick(got) || !c.taunt && got != "" {
					t.Errorf("setting %d, class %d, lead %d: cast %q, want a quick taunt %v", add, class, c.lead, got, c.taunt)
				}
			}
		}
	}
	h := newHoldRig671(t, 0, 0, holdKit()...)
	h.set(99001, 50000)
	if got := h.taunt(); got != "" {
		t.Errorf("at 0 a holding tank cast %q", got)
	}
}

// Whose hate counts: a higher player tank in the owner's group, and the owner's other tank merc,
// are left out (the lead is over the rest); the same player tank out of the group counts, and so
// does a group mate who is no tank.
func TestMercHoldTauntLeavesOutItsGroupsTanks(t *testing.T) {
	const add, strongest = 150, 457
	h := newHoldRig671(t, 0, add, holdKit()...)
	o := h.p
	if o.GroupID == 0 || h.w.groups[o.GroupID] == nil {
		t.Fatal("the hire made no group")
	}
	g := h.w.groups[o.GroupID]
	const outsider EntityID = 99001
	h.set(outsider, 10000-2*strongest) // a lead of exactly twice: no taunt
	_, tank := h.player("Grouptank", 0, 0)
	h.w.mu.Lock()
	g.Members = append(g.Members, tank.ServerID)
	tank.GroupID = o.GroupID
	h.w.mu.Unlock()
	h.set(tank.ServerID, 20000)
	if got := h.taunt(); got != "" {
		t.Errorf("a higher player tank of the group counted: cast %q", got)
	}
	h.w.mu.Lock()
	g.Members = g.Members[:len(g.Members)-1]
	tank.GroupID = 0
	h.w.mu.Unlock()
	if got := h.taunt(); !isQuick(got) {
		t.Errorf("the same tank out of the group: cast %q, want a quick taunt", got)
	}
	h.set(tank.ServerID, 0)

	_, healer := h.player("Grouphealer", 9, 0)
	h.w.mu.Lock()
	g.Members = append(g.Members, healer.ServerID)
	healer.GroupID = o.GroupID
	h.w.mu.Unlock()
	h.set(healer.ServerID, 20000)
	if got := h.taunt(); !isQuick(got) {
		t.Errorf("a group mate who is no tank: cast %q, want a quick taunt", got)
	}
	h.set(healer.ServerID, 0)

	second := h.hire(h.kit(2, 0, 0, holdKit()...), MercAssist) // the owner's other tank merc
	h.w.mu.Lock()
	// the hire set the crab's list back: the rig's again
	h.crab.Threats = map[EntityID]int64{h.ms.npc.ServerID: 10000, outsider: 10000 - 2*strongest}
	h.crab.CurrentEnemy = h.ms.npc.ServerID
	h.w.mu.Unlock()
	h.set(second.npc.ServerID, 20000)
	if got := h.taunt(); got != "" {
		t.Errorf("the owner's other tank merc counted: cast %q", got)
	}
}

// A loose creature fighting its owner comes first; a creature that fights another is taunted as
// it was (any ready taunt, the slow one first), at any setting.
func TestMercHoldTauntLooseFirstAndOthersAsBefore(t *testing.T) {
	for _, add := range []int{0, 150} {
		h := newHoldRig671(t, 0, add, holdKit()...)
		h.crab.CurrentEnemy = h.p.ServerID
		if got := h.taunt(); got != "Test Pillar" {
			t.Errorf("setting %d, its creature on its owner: cast %q, want its first ready taunt", add, got)
		}
	}
	h := newHoldRig671(t, 0, 150, holdKit()...)
	h.set(99001, 50000) // it would taunt to hold
	loose := h.creature("a loose crab", 40, 3)
	loose.HP, loose.MaxHP = 900000, 900000
	h.w.mu.Lock()
	h.w.updateAggro(loose, h.p.ServerID, 10) // its owner's fight: a call
	loose.CurrentEnemy = h.p.ServerID
	h.w.mu.Unlock()
	h.taunt()
	if h.ms.target != loose.ServerID {
		t.Errorf("the loose creature did not come first: its target %d, want %d", h.ms.target, loose.ServerID)
	}
}

// Dummies, challenges and other roles are as they were above 0: no holding taunt at a dummy or in
// a challenge, and no power kept by a melee merc.
func TestMercHoldTauntDummiesChallengesRoles(t *testing.T) {
	strike := bookSpell(9711, "Test Strike", 1, 0, 6*time.Second, 40, "Target, Decrease Hitpoints by 300")
	for _, kind := range []string{"dummy", "challenge"} {
		h := newHoldRig671(t, 0, 150, holdKit(strike)...)
		if kind == "dummy" {
			h.crab.Dummy = RegularDummy
		} else {
			h.crab.challenge = &npcChallenge{}
		}
		h.set(99001, 50000)
		if got := h.taunt(); got != "" {
			t.Errorf("%s: a holding taunt %q", kind, got)
		}
		h.ms.npc.Power = 40
		if got := h.attack(); got != "Test Strike" {
			t.Errorf("%s: power kept, the strike %q", kind, got)
		}
	}
	h := newHoldRig671(t, 6, 150, holdKit(strike)...) // a rogue
	h.ms.npc.Power = 40
	if got := h.attack(); got != "Test Strike" {
		t.Errorf("a melee merc kept power: %q", got)
	}
}

// Power: an attack, a damage over time and a debuff that would leave one power under a round of
// the quick taunts (50 + 30; the slow taunt's 70 is not in it) wait, and leave exactly enough go;
// a free one always goes. The control: at 0 each goes with just its own cost.
func TestMercHoldTauntKeepsARoundOfPower(t *testing.T) {
	const round = 80
	strike := bookSpell(9711, "Test Strike", 1, 0, 6*time.Second, 40, "Target, Decrease Hitpoints by 300")
	bleed := bookSpell(9712, "Test Bleed", 1, 0, 10*time.Second, 30, "Target, Decrease HP per tic by 20, 30sec")
	weaken := debuffSpell(9713, 40, "Test Weaken", map[string]int{"str": -30}, 0)
	weaken.PowerCost = 25
	free := bookSpell(9714, "Test Jab", 1, 0, 6*time.Second, 0, "Target, Decrease Hitpoints by 100")
	for _, c := range []struct {
		spell CastSpell
		turn  func(*holdRig671) string
	}{{strike, (*holdRig671).attack}, {bleed, (*holdRig671).attack}, {weaken, (*holdRig671).debuff}} {
		h := newHoldRig671(t, 3, 150, holdKit(c.spell)...)
		h.ms.npc.Power = c.spell.PowerCost + round - 1
		if got := c.turn(h); got != "" {
			t.Errorf("%s with one power too few: cast %q", c.spell.Name, got)
		}
		h.ms.npc.Power = c.spell.PowerCost + round
		if got := c.turn(h); got != c.spell.Name {
			t.Errorf("%s with exactly enough: cast %q", c.spell.Name, got)
		}
		z := newHoldRig671(t, 3, 0, holdKit(c.spell)...)
		z.ms.npc.Power = c.spell.PowerCost
		if got := c.turn(z); got != c.spell.Name {
			t.Errorf("at 0, %s with its own cost: cast %q", c.spell.Name, got)
		}
	}
	h := newHoldRig671(t, 3, 150, holdKit(free)...)
	h.ms.npc.Power = 0
	if got := h.attack(); got != "Test Jab" {
		t.Errorf("a free hit with no power: cast %q", got)
	}
}

// A tank with one quick taunt (a low level's book): it holds with that one, and keeps its cost.
func TestMercHoldTauntOneTaunt(t *testing.T) {
	taunt := bookSpell(9721, "Test Taunt", 1, 0, 5*time.Second, 19, "Target, Increase Hate by 100")
	kick := bookSpell(9722, "Test Kick", 1, 0, 6*time.Second, 10, "Target, Decrease Hitpoints by 50")
	h := newHoldRig671(t, 0, 150, taunt, kick)
	// 100 x 1.45 = 145, x 1.5 = 217.5 -> 218, x 1.05 = 228.9 -> 229; twice is 458
	h.set(99001, 10000-457)
	if got := h.taunt(); got != "Test Taunt" {
		t.Errorf("a lead of 457: cast %q, want its one taunt", got)
	}
	h.set(99001, 10000-458)
	if got := h.taunt(); got != "" {
		t.Errorf("a lead of 458: cast %q", got)
	}
	h.ms.npc.Power = 28
	if got := h.attack(); got != "" {
		t.Errorf("a kick leaving 18 of the taunt's 19: cast %q", got)
	}
	h.ms.npc.Power = 29
	if got := h.attack(); got != "Test Kick" {
		t.Errorf("a kick leaving 19: cast %q", got)
	}
}
