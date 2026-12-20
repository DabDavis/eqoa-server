package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The user, 2026-11-11: "lets allow mage water pets to heal other group/raid
// members also on heirloom server". With world.pet_heal_group on, the Ghilan
// Noble's Mending (an either heal, below 60%) goes to its owner when it is below
// 60% (petitions 1819/1820), else to the worst off of its side; off, to its
// owner or itself as before.

// memberRig is the mage pets' rig with the Ghilan Noble out, its owner at
// 2000/4000, and a raid group of seven: its owner, four at full, Raider (the
// sixth to join, past its owner's window of four) at 1000/4000, and Duelist at
// 400/4000 in a duel; Far, a member 40 off, at 200/4000; a stranger at
// 300/4000 beside it.
type memberRig struct {
	*petRig
	pet                             *NPC
	ps                              *petState
	raider, duelist, far, stranger  *Player
	mending                         *templateAbility
	fullA, fullB, fullC, fullD      *Player
	raiderStart, duelStart, farHP   int
	strangerHP, ownerHP, mendingIdx int
}

func newMemberRig(t *testing.T, on bool) *memberRig {
	t.Helper()
	r, _ := magePetRig(t, false)
	pet, _ := r.summon(t, summonGhilanNoble, 0)
	ps := r.w.pets[r.p.ServerID]
	ab := ps.petAbilities()
	if len(ab) < 2 || ab[1].pinned == nil || ab[1].pinned.SpellID != 905456 || ab[1].TargetOr() != database.AbilityOnEither {
		t.Fatalf("the Ghilan Noble's second ability: %+v; want Ghilan's Mending, either", ab[1].TemplateAbility)
	}
	r.w.SetPetHealGroup(on)
	player := func(id EntityID, name string, dx float32, hp int) *Player {
		p := &Player{ServerID: id, Name: name, Class: 0, Level: 60, HP: hp, MaxHP: 4000, X: r.p.X + dx, Y: r.p.Y, Z: r.p.Z,
			World: r.p.World}
		r.w.Players[id] = p
		r.w.SpatialIndex.Insert(id, p.X, p.Z)
		return p
	}
	m := &memberRig{petRig: r, pet: pet, ps: ps, mending: &ab[1], mendingIdx: 1}
	m.fullA, m.fullB, m.fullC, m.fullD = player(2001, "A", 3, 4000), player(2002, "B", 4, 4000), player(2003, "C", 5, 4000),
		player(2004, "D", 6, 4000)
	m.raider = player(2005, "Raider", 7, 1000)
	m.duelist = player(2006, "Duelist", 5, 400)
	m.far = player(2007, "Far", 40, 200)
	m.stranger = player(2008, "Stranger", 5, 300)
	rival := player(2009, "Rival", 6, 4000)
	g := &Group{ID: 9, Members: []EntityID{r.p.ServerID, m.fullA.ServerID, m.fullB.ServerID, m.fullC.ServerID, m.fullD.ServerID,
		m.raider.ServerID, m.duelist.ServerID, m.far.ServerID}}
	if r.w.groups == nil {
		r.w.groups = map[uint32]*Group{}
	}
	r.w.groups[g.ID] = g
	for _, id := range g.Members {
		r.w.Players[id].GroupID = g.ID
	}
	if !g.isRaid() {
		t.Fatal("not a raid group")
	}
	r.w.duels.add(&Duel{ID: 3, A: m.duelist.ServerID, B: rival.ServerID, who: [2]*Player{m.duelist, rival}, Phase: duelOn})
	r.p.MaxHP, r.p.HP = 4000, 2000
	pet.HP = pet.MaxHP
	return m
}

// raiderInOwnersGroup numbers the raid so its owner, A, Raider and the duelist
// are group 1 (a pet in a raid heals its owner's group number alone, the
// owner's "group only", 2026-12-20): the tests of whom a pet heals of its side
// then keep those of their own.
func (m *memberRig) raiderInOwnersGroup() {
	g := m.w.groups[9]
	g.subs = map[EntityID]uint8{m.p.ServerID: 1, m.fullA.ServerID: 1, m.raider.ServerID: 1, m.duelist.ServerID: 1}
}

// mend casts the Mending now and lands it.
func (m *memberRig) mend(t *testing.T) {
	t.Helper()
	now := m.at(60 * time.Second)
	if !m.w.petWantsLocked(m.ps, m.mending, now) {
		t.Fatal("the Mending is not wanted")
	}
	if !m.w.petCastLocked(m.ps, m.mendingIdx, nil, now) {
		t.Fatal("the Mending was not cast")
	}
	m.w.petCastSystemLocked(now.Add(10 * time.Second))
}

// On, its owner above the threshold (75%): the Mending lands on Raider, a raid
// group's member past its owner's window at 25%; not on the duelist (10%, in a
// fight of its own), the member 40 off (5%) nor the stranger (7.5%).
func TestWaterPetHealsTheWorstOffOfItsRaid(t *testing.T) {
	m := newMemberRig(t, true)
	m.raiderInOwnersGroup()
	m.p.HP = 3000
	m.w.mu.Lock()
	defer m.w.mu.Unlock()
	if got := m.w.petHealTargetLocked(m.ps, m.mending); got != database.AbilityOnMember {
		t.Fatalf("its Mending's target with the switch on: %q, want member", got)
	}
	m.mend(t)
	for _, c := range []struct {
		name      string
		got, want int
	}{
		{"Raider", m.raider.HP, 1800}, {"its owner", m.p.HP, 3000}, {"the duelist", m.duelist.HP, 400},
		{"the far member", m.far.HP, 200}, {"the stranger", m.stranger.HP, 300}, {"itself", m.pet.HP, m.pet.MaxHP},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d hit points after the Mending, want %d", c.name, c.got, c.want)
		}
	}
}

// On: its owner comes first (petitions 1819/1820: "They should
// always prioritize the mage for heals but otherwise use them on other damaged
// group or raid members"): below 60% it is healed though Raider (25%) and the
// rest are worse off; above it the rest are healed.
func TestWaterPetHealsItsOwnerFirst(t *testing.T) {
	m := newMemberRig(t, true)
	m.raiderInOwnersGroup()
	m.w.mu.Lock()
	defer m.w.mu.Unlock()
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.p.ServerID {
		t.Fatalf("its owner at 50%%, Raider at 25%%: picked %d, want its owner %d", got, m.p.ServerID)
	}
	m.mend(t)
	if m.p.HP != 2800 || m.raider.HP != 1000 {
		t.Fatalf("its owner %d, Raider %d after the Mending; want 2800 and 1000", m.p.HP, m.raider.HP)
	}
	m.p.HP = 3000 // 75%: the worst off of the rest
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.raider.ServerID {
		t.Fatalf("its owner at 75%%, Raider at 25%%: picked %d, want Raider %d", got, m.raider.ServerID)
	}
	m.p.HP = 2399 // just under 60%
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.p.ServerID {
		t.Fatalf("its owner just under 60%%: picked %d, want its owner", got)
	}
}

// On: a group mate is healed in a group of two too when its owner is above the
// threshold, and with no one but those it may not heal hurt below 60% it is not
// wanted.
func TestWaterPetHealsAGroupMateOverItsOwner(t *testing.T) {
	m := newMemberRig(t, true)
	g := m.w.groups[9]
	g.Members = []EntityID{m.p.ServerID, m.fullA.ServerID}
	m.fullA.HP = 1200
	m.p.HP = 2600
	m.w.mu.Lock()
	defer m.w.mu.Unlock()
	m.mend(t)
	if m.fullA.HP != 2000 || m.p.HP != 2600 {
		t.Fatalf("the mate %d, its owner %d after the Mending; want 2000 and 2600", m.fullA.HP, m.p.HP)
	}
	// its owner and the mate above 60%: the duelist, the far one and the stranger are not its to heal
	m.p.HP, m.fullA.HP = 3000, 3000
	g.Members = append(g.Members, m.duelist.ServerID, m.far.ServerID)
	if m.w.petWantsLocked(m.ps, m.mending, m.at(90*time.Second)) {
		t.Fatal("the Mending is wanted with no one of its side in reach below 60%")
	}
	// its owner is its own, wherever it stands
	m.p.HP = 1000
	m.p.X += 100
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.p.ServerID {
		t.Fatalf("its owner 100 off at 25%%: picked %d, want its owner", got)
	}
}

// Off: today's either heal: its owner (50%) over itself (full), the raid's
// worse off left alone.
func TestWaterPetHealWithTheSwitchOffIsAsBefore(t *testing.T) {
	m := newMemberRig(t, false)
	m.w.mu.Lock()
	defer m.w.mu.Unlock()
	if got := m.w.petHealTargetLocked(m.ps, m.mending); got != database.AbilityOnEither {
		t.Fatalf("its Mending's target with the switch off: %q, want either", got)
	}
	m.mend(t)
	if m.p.HP != 2800 || m.raider.HP != 1000 {
		t.Fatalf("its owner %d, Raider %d after the Mending; want 2800 and 1000", m.p.HP, m.raider.HP)
	}
}

// Only a water pet: the switch leaves the other pets' heals as they were.
func TestPetHealGroupIsTheWaterPetsAlone(t *testing.T) {
	m := newMemberRig(t, true)
	other := &petState{owner: m.p, npc: &NPC{ServerID: 3999, Name: "Earth"}, tmpl: &petTemplate{tmpl: &ClassTemplate{
		ClassTemplate: database.ClassTemplate{Name: "pet earth"}}}}
	m.w.mu.Lock()
	defer m.w.mu.Unlock()
	if got := m.w.petHealTargetLocked(other, m.mending); got != database.AbilityOnEither {
		t.Fatalf("an earth pet's either heal with the switch on: %q", got)
	}
	tmplOnly := &petState{owner: m.p, npc: &NPC{ServerID: 3998}, tmpl: &petTemplate{tmpl: &ClassTemplate{
		ClassTemplate: database.ClassTemplate{Name: "pet water"}}}}
	if !waterPet(tmplOnly) || !waterPet(m.ps) {
		t.Fatal("a pet of template pet water or of a water petstats row is not a water pet")
	}
}

// A merc's water pet puts its merc (the mage) first, in reach and below the
// threshold, over its hirer and its group's worse off (Raider, moved into its
// hirer's group number: a merc's pet's side in a raid, petgroupheal.go); above
// it the worst off.
func TestMercWaterPetHealsItsMercFirst(t *testing.T) {
	m := newMemberRig(t, true)
	merc := &NPC{ServerID: 3990, Name: "Mage", World: m.pet.World, X: m.pet.X + 2, Y: m.pet.Y, Z: m.pet.Z, HP: 2500, MaxHP: 5000}
	ms := &mercState{owner: m.p, slot: 1, npc: merc}
	if m.w.mercs == nil {
		m.w.mercs = map[EntityID][]*mercState{}
	}
	m.w.mercs[m.p.ServerID] = append(m.w.mercs[m.p.ServerID], ms)
	m.ps.merc = ms
	m.w.groups[9].subs = map[EntityID]uint8{m.p.ServerID: 1, m.fullA.ServerID: 1, m.fullB.ServerID: 1, m.raider.ServerID: 1}
	m.w.mu.Lock()
	defer m.w.mu.Unlock()
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != merc.ServerID {
		t.Fatalf("its merc at 50%%, Raider at 25%%: picked %d, want its merc %d", got, merc.ServerID)
	}
	merc.HP = 4000
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.raider.ServerID {
		t.Fatalf("its merc at 80%%: picked %d, want Raider %d", got, m.raider.ServerID)
	}
	merc.HP, merc.X = 2500, m.pet.X+500 // out of reach: the worst off of the rest
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.raider.ServerID {
		t.Fatalf("its merc out of reach: picked %d, want Raider %d", got, m.raider.ServerID)
	}
}

// Heirloom petition 3186 (2026-11-26): "merc mage pet heals during lion fight in fp": two merc magicians'
// Ghilan Nobles healed their hirer all through Metal Moogie V3's challenge, a fight no merc helps in
// (ownfight.go). A merc's pet passes its hirer by in a fight of its own, its member heal and its group heal
// alike; the controls: a class pet heals its owner in it (a duel's own), and the merc's pet heals its hirer
// once the fight is over.
func TestMercPetPassesItsHirerByInAnOwnFight(t *testing.T) {
	m := newMemberRig(t, true)
	merc := &NPC{ServerID: 3990, Name: "Mage", World: m.pet.World, X: m.pet.X + 2, Y: m.pet.Y, Z: m.pet.Z, HP: 5000, MaxHP: 5000}
	ms := &mercState{owner: m.p, slot: 1, npc: merc}
	if m.w.mercs == nil {
		m.w.mercs = map[EntityID][]*mercState{}
	}
	m.w.mercs[m.p.ServerID] = append(m.w.mercs[m.p.ServerID], ms)
	m.raider.HP = m.raider.MaxHP // only the hirer (50%) is hurt in reach
	challenge := func() {
		m.w.metal = &metalDuel{npc: 999999, name: MetalMoogieV3Name, c: &npcChallenge{player: m.p.ServerID, who: m.p, name: m.p.Name},
			began: m.at(0)}
	}
	group := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityHeal, Target: database.AbilityOnGroup, Below: 60}}
	m.w.mu.Lock()
	defer m.w.mu.Unlock()

	// a class pet: its owner healed in its own fight
	challenge()
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.p.ServerID {
		t.Fatalf("a class pet, its owner in the challenge: picked %d, want its owner %d", got, m.p.ServerID)
	}
	// a merc's pet: its hirer passed by, member heal and group heal
	m.ps.merc = ms
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != 0 {
		t.Errorf("a merc's pet, its hirer in the challenge: picked %d, want none", got)
	}
	if m.w.petGroupHurtLocked(m.ps, group) {
		t.Errorf("a merc's pet's group heal is wanted for its hirer in the challenge")
	}
	// the fight over: healed again
	m.w.metal = nil
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.p.ServerID {
		t.Errorf("the challenge over: picked %d, want its hirer %d", got, m.p.ServerID)
	}
	if !m.w.petGroupHurtLocked(m.ps, group) {
		t.Errorf("the challenge over: the group heal is not wanted for its hirer")
	}
}

// A GM's request, 2026-12-08: "make sure mercenary pets, such as all the mage
// pet water pet line, is not able to heal raid members outside of that players
// group. They have an AoE heal now, that should be group only". In a raid a
// merc's pet heals its hirer's group number alone (raidsubgroups.go: its hirer,
// A, B and C are group 1; D, Raider, the duelist and Far group 2) with their
// mercs, its group heal and its member heal alike. A player's own pet is held
// the same way since the owner's "group only" (2026-12-20, Heirloom 4978). The
// controls: Raider moved into its hirer's group is healed; a plain group (four
// or fewer, no flag) is all of it.
func TestMercPetHealsItsHirersRaidGroupAlone(t *testing.T) {
	m := newMemberRig(t, true)
	hire := func(id EntityID, name string, owner *Player) *mercState {
		n := &NPC{ServerID: id, Name: name, World: m.pet.World, X: m.pet.X + 2, Y: m.pet.Y, Z: m.pet.Z, HP: 5000, MaxHP: 5000}
		ms := &mercState{owner: owner, slot: 1, npc: n}
		if m.w.mercs == nil {
			m.w.mercs = map[EntityID][]*mercState{}
		}
		m.w.mercs[owner.ServerID] = append(m.w.mercs[owner.ServerID], ms)
		return ms
	}
	mage := hire(3990, "Mage", m.p)                  // the pet's merc, whole
	mateMerc := hire(3991, "MateMerc", m.fullA)      // a group 1 mate's
	raiderMerc := hire(3992, "RaiderMerc", m.raider) // a group 2 member's
	m.ps.merc = mage
	m.p.HP = 3000 // its hirer at 75%: above the 60% of both heals
	raiderMerc.npc.HP = 1000
	group := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityHeal, Target: database.AbilityOnGroup, Below: 60}}
	m.w.mu.Lock()
	defer m.w.mu.Unlock()
	g := m.w.groups[9]
	if subs := m.w.subgroupsLocked(g); subs[m.p.ServerID] != 1 || subs[m.fullC.ServerID] != 1 || subs[m.fullD.ServerID] != 2 ||
		subs[m.raider.ServerID] != 2 {
		t.Fatalf("the raid's group numbers: %v", subs)
	}

	// Raider (25%) and its merc (20%) of group 2 the only ones hurt: neither heal is wanted
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != 0 {
		t.Errorf("a merc's pet, group 2 alone hurt: picked %d, want none", got)
	}
	if m.w.petGroupHurtLocked(m.ps, group) {
		t.Error("a merc's pet's group heal is wanted for group 2 alone")
	}

	// A (50%) and its merc (52%) of group 1 hurt, D (50%) of group 2: A picked, the group heal lands on group 1
	m.fullA.HP, mateMerc.npc.HP, m.fullD.HP = 2000, 2600, 2000
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.fullA.ServerID {
		t.Errorf("a merc's pet, A at 50%%: picked %d, want A %d", got, m.fullA.ServerID)
	}
	if !m.w.petGroupHurtLocked(m.ps, group) {
		t.Fatal("a merc's pet's group heal is not wanted for A at 50%")
	}
	m.w.petGroupHealLocked(m.ps, &CastSpell{Name: "Ghilan's Rain"}, 500)
	for _, c := range []struct {
		name      string
		got, want int
	}{
		{"its hirer", m.p.HP, 3500}, {"A", m.fullA.HP, 2500}, {"A's merc", mateMerc.npc.HP, 3100},
		{"D, of group 2", m.fullD.HP, 2000}, {"Raider, of group 2", m.raider.HP, 1000},
		{"Raider's merc, of group 2", raiderMerc.npc.HP, 1000}, {"the stranger", m.stranger.HP, 300},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d hit points after the group heal, want %d", c.name, c.got, c.want)
		}
	}

	// a player's own pet (the owner, 2026-12-20, "group only"): group 1 alone
	// too, so Raider's merc (20%, group 2) is passed by for A (50%, group 1)
	m.ps.merc = nil
	m.fullA.HP = 2000 // 50% again after the group heal
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != m.fullA.ServerID {
		t.Errorf("a class pet in a raid: picked %d, want A %d of its owner's group", got, m.fullA.ServerID)
	}
	m.fullA.HP, mateMerc.npc.HP = 4000, 5000
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != 0 {
		t.Errorf("a class pet in a raid, group 2 alone hurt: picked %d, want none", got)
	}
	if m.w.petGroupHurtLocked(m.ps, group) {
		t.Error("a class pet's group heal is wanted for group 2 alone")
	}

	// Raider moved into its hirer's group: the merc's pet heals Raider's merc
	m.ps.merc = mage
	g.subs = map[EntityID]uint8{m.p.ServerID: 1, m.fullA.ServerID: 1, m.fullB.ServerID: 1, m.raider.ServerID: 1}
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != raiderMerc.npc.ServerID {
		t.Errorf("Raider in group 1: picked %d, want Raider's merc %d", got, raiderMerc.npc.ServerID)
	}

	// a plain group of three: all of it
	g.Members, g.subs = []EntityID{m.p.ServerID, m.fullD.ServerID, m.raider.ServerID}, nil
	if raidingLocked(g) {
		t.Fatal("a group of three is a raid")
	}
	if got := m.w.petMemberPickLocked(m.ps, m.mending); got != raiderMerc.npc.ServerID {
		t.Errorf("a plain group: picked %d, want Raider's merc %d", got, raiderMerc.npc.ServerID)
	}
}
