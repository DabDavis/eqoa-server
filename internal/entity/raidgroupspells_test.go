package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// Whom a group spell reaches in a raid with world.raid_group_spells_of_four on
// (raidgroupspells.go): its caster's four alone. Off is raid_test.go's
// TestAGroupSpellReachesARaidGroup and TestAGroupsAreaReachesARaidGroup.

// raidOfFours is the area rig's caster leading a raid of others more beside it, each
// with a pet, the rule on: the caster and the first three are group 1, the rest 2 and up.
func raidOfFours(t *testing.T, others int) (*areaRig, *Group, []*Player, []*NPC) {
	t.Helper()
	r := newAreaRig(t)
	r.w.SetRaidGroupSpellsOfFour(true)
	r.p.Class, r.p.HP, r.p.GroupID = 9, 1000, 7
	g := &Group{ID: 7, Members: []EntityID{r.p.ServerID}}
	var ps []*Player
	var pets []*NPC
	for i := 0; i < others; i++ {
		q := r.player(EntityID(1002+i), raidNames[i], 1002+float32(i), 1000)
		q.GroupID = 7
		g.Members = append(g.Members, q.ServerID)
		ps = append(ps, q)
		pets = append(pets, r.petOf(q, EntityID(2002+i), 1002+float32(i), 1001))
	}
	r.w.groups = map[uint32]*Group{7: g}
	return r, g, ps, pets
}

func groupResist() CastSpell {
	return spellOf(700396, 2, "Group Resist Affliction", "Group, Increase PR by 45, Increase DR by 45, 30min")
}

func buffNamed(p *Player, name string) bool {
	for _, e := range p.Effects {
		if e.Name == name {
			return true
		}
	}
	return false
}

// A buff with a range and a buff with a radius land on the caster's four alone.
func TestAGroupBuffInARaidReachesItsFour(t *testing.T) {
	wide := groupResist()
	wide.Area = SpellArea{Centre: AreaOnCaster, Radius: 30}
	for name, spell := range map[string]CastSpell{"by its range": groupResist(), "by its radius": wide} {
		t.Run(name, func(t *testing.T) {
			r, _, ps, _ := raidOfFours(t, 7)
			r.cast(t, spell, r.p.ServerID)
			if !buffNamed(r.p, spell.Name) {
				t.Error("the caster has no buff")
			}
			for i, q := range ps {
				if got, want := buffNamed(q, spell.Name), i < 3; got != want {
					t.Errorf("%s (other %d) buffed %v, want %v", q.Name, i+1, got, want)
				}
			}
		})
	}
}

// A group heal lands on the four and their pets, no other of the raid nor its pet.
func TestAGroupHealInARaidReachesItsFourAndTheirPets(t *testing.T) {
	r, _, ps, pets := raidOfFours(t, 7)
	r.cast(t, tideOfLife(), r.p.ServerID)
	for i := range ps {
		if got, want := ps[i].HP > 500, i < 3; got != want {
			t.Errorf("%s healed %v, want %v", ps[i].Name, got, want)
		}
		if got, want := pets[i].HP > 100, i < 3; got != want {
			t.Errorf("%s healed %v, want %v", pets[i].Name, got, want)
		}
	}
}

// It goes by the group numbers as they are when it is cast: a swap changes whom it reaches.
func TestAGroupSpellFollowsAMoveBetweenGroups(t *testing.T) {
	r, g, ps, _ := raidOfFours(t, 7)
	subs := r.w.settleSubgroupsLocked(g)
	subs[ps[0].ServerID], subs[ps[6].ServerID] = 2, 1
	r.cast(t, tideOfLife(), r.p.ServerID)
	for i, q := range ps {
		if got, want := q.HP > 500, i == 1 || i == 2 || i == 6; got != want {
			t.Errorf("%s healed %v, want %v", q.Name, got, want)
		}
	}
}

// A group that is no raid is whole as ever; a raid's flag on four members changes nothing
// while they are one group, and a member moved to another group is left out.
func TestAGroupSpellOutsideARaidIsUnchanged(t *testing.T) {
	for name, tc := range map[string]struct {
		flagged, moved bool
	}{"a group": {}, "a flagged four": {flagged: true}, "a flagged four, one moved": {flagged: true, moved: true}} {
		t.Run(name, func(t *testing.T) {
			r, g, ps, _ := raidOfFours(t, 3)
			g.flagged = tc.flagged
			if tc.moved {
				r.w.settleSubgroupsLocked(g)[ps[2].ServerID] = 2
			}
			r.cast(t, tideOfLife(), r.p.ServerID)
			for i, q := range ps {
				if got, want := q.HP > 500, !(tc.moved && i == 2); got != want {
					t.Errorf("%s healed %v, want %v", q.Name, got, want)
				}
			}
		})
	}
}

// The other ways a group shares reach the four alone: a drain's take as it lands and at
// each tick, a restoring proc, a proc's group heal and a worn item's.
func TestAGroupsSharesInARaidReachItsFour(t *testing.T) {
	want := func(t *testing.T, ps []*Player) {
		t.Helper()
		for i, q := range ps {
			if got, want := q.HP > 500, i < 3; got != want {
				t.Errorf("%s healed %v, want %v", q.Name, got, want)
			}
		}
	}
	t.Run("a drain", func(t *testing.T) {
		r, _, ps, _ := raidOfFours(t, 7)
		cs := &castState{spell: spellOf(9100, 1, "Blood Line", "Target, Decrease Hitpoints by 10")}
		at := r.w.drainersLocked(cs, r.p, DrainGroup)
		tick := r.w.tickDrainersLocked(r.p, &ActiveEffect{TickDrain: DrainGroup, TickRange: 30})
		for _, got := range [][]*Player{at, tick} {
			if len(got) != 4 || got[0] != r.p || got[1] != ps[0] || got[2] != ps[1] || got[3] != ps[2] {
				t.Errorf("a group's drain goes to %d, want the caster and its three", len(got))
			}
		}
	})
	t.Run("a restoring proc", func(t *testing.T) {
		r, _, ps, _ := raidOfFours(t, 7)
		r.w.restoreProcLocked(r.sess, r.p, &WeaponProc{Item: "Test Mace", Kind: ProcRestore, Damage: 50}, 50)
		want(t, ps)
	})
	t.Run("a proc's group heal", func(t *testing.T) {
		r, _, ps, _ := raidOfFours(t, 7)
		ae := &ActiveEffect{Name: "Test Aura"}
		ae.Rules.ProcHealGroup = 30
		r.w.procHealGroupLocked(r.p, r.sess, ae, 50)
		want(t, ps)
	})
	t.Run("a worn item's", func(t *testing.T) {
		r, _, ps, _ := raidOfFours(t, 7)
		npc := r.creature(3001, "Rat", 1001, 1001)
		r.w.wornMartyrLocked(r.p, r.sess, npc, WornShield{Item: "Test Shield", GroupHeal: 50}, r.t0)
		want(t, ps)
	})
}

// A merc goes with its owner's number.
func TestAGroupSpellInARaidReachesTheFoursMercs(t *testing.T) {
	s := newMercScope(t)
	s.w.SetRaidGroupSpellsOfFour(true)
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	mercs := func() map[EntityID]bool {
		out := map[EntityID]bool{}
		for _, id := range s.w.groupMercsLocked(s.p, nil, 0) {
			out[id] = true
		}
		return out
	}
	if got := mercs(); len(got) != 3 {
		t.Fatalf("A in the caster's four: %d mercs, want its own two and A's", len(got))
	}
	s.w.settleSubgroupsLocked(s.g)[s.ps[0].ServerID] = 2
	if got := mercs(); len(got) != 2 || got[s.theirs.npc.ServerID] {
		t.Errorf("A in another group: %v, want the caster's own two mercs", got)
	}
}

// Group gates, Call of the Hero's list and a group's rez stay the whole raid's.
func TestPortsAndRezzesReachTheWholeRaid(t *testing.T) {
	r, _, ps, _ := raidOfFours(t, 7)
	for i, q := range ps {
		q.Debt, q.Rez = 1000, RezChance{Debt: 1000, Until: r.t0.Add(time.Hour)}
		s := r.w.SessionManager.CreateSession(r.sess.RemoteAddr(), uint32(50+i), 1, 1, 2, true)
		s.SetECSEntity(q)
		s.SetCharacterInWorld(true)
	}
	if got := r.w.gateTravellersLocked(r.p, database.SpellGate{Kind: database.GateGroup}); len(got) != 8 {
		t.Errorf("a group gate takes %d, want all 8", len(got))
	}
	if got := r.w.rezGroupNearLocked(r.p, 20, 30, r.t0); len(got) != 7 {
		t.Errorf("a group's rez reaches %d others, want all 7", len(got))
	}
	rez := wbRenew()
	rez.Scope = 2
	ids, why := r.w.castTargetsLocked(r.sess, r.p, &rez, 0)
	players := 0
	for _, id := range ids {
		if r.w.Players[id] != nil {
			players++
		}
	}
	if why != "" || players != 8 {
		t.Errorf("a group's rez by its scope names %d players (%q), want all 8", players, why)
	}
}

// A totem's group pulse is its owner's four's.
func TestATotemInARaidMendsItsOwnersFour(t *testing.T) {
	r, _, ps, _ := raidOfFours(t, 7)
	ts := &totemState{owner: r.p, npc: r.creature(3002, "Totem", 1000, 1000), def: &TotemDef{}}
	ts.def.Radius, ts.def.Targets = 30, database.TotemGroup
	count := func() (n int) {
		for _, id := range r.w.totemTargetsLocked(ts, &castState{spell: tideOfLife()}, r.t0) {
			if r.w.Players[id] != nil {
				n++
			}
		}
		return n
	}
	if n := count(); n != 4 {
		t.Errorf("a group's totem reaches %d players, want 4", n)
	}
	ts.def.Targets = database.TotemFriendly
	if n := count(); n != len(ps)+1 {
		t.Errorf("a friendly totem reaches %d players, want all %d", n, len(ps)+1)
	}
}
