package entity

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A GM's visit to a Heroic Raid (dungeonvisit.go).

// visit is player i's #gotoplayer, as a GM, to player to: the join, then the GM's move (handlers' teleportTo).
func (r *mythicRig) visit(t *testing.T, i, to int) string {
	t.Helper()
	line, ok := r.w.VisitInstanceOf(r.ps[i].ServerID, r.ps[to].ServerID)
	if !ok {
		t.Fatalf("%s not let in: %s", r.ps[i].Name, line)
	}
	r.w.mu.Lock()
	r.ps[i].World = r.ps[to].World
	r.ps[i].X, r.ps[i].Y, r.ps[i].Z = r.ps[to].X, r.ps[to].Y, r.ps[to].Z
	r.w.mu.Unlock()
	return line
}

func (r *mythicRig) seats(inst uint32) int {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	return len(r.w.raidOccupantsLocked(r.w.dungeons.insts[inst]))
}

func (r *mythicRig) lookFor(d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(time.Second)
		r.w.mu.Lock()
		r.w.dungeonsSystem(r.now)
		r.w.mu.Unlock()
	}
}

// A GM goes into a full raid, takes no seat and is left there; a player, a sub GM and a GM who is summoned are
// refused. The seat a raider leaves is another raider's.
func TestGMVisitsAFullRaid(t *testing.T) {
	r := newMythic(t, 14)
	r.group(r.ps[:11]...)
	const spare, gm, sub, gm2 = 10, 11, 12, 13
	r.ps[gm].GM, r.ps[sub].SubGM, r.ps[gm2].GM = true, true, true
	var inst uint32
	for i := 0; i < heroicRaidCap; i++ {
		inst = r.enter(t, i)
	}
	for _, i := range []int{spare, sub} {
		if why, ok := r.w.VisitInstanceOf(r.ps[i].ServerID, r.ps[0].ServerID); ok || !strings.Contains(why, "already has 10 players") || r.ps[i].Instance != 0 {
			t.Fatalf("%s, no GM: %q, %v, instance %d", r.ps[i].Name, why, ok, r.ps[i].Instance)
		}
	}
	if why, ok := r.w.JoinInstanceOf(r.ps[gm2].ServerID, r.ps[0].ServerID, true); ok || !strings.Contains(why, "already has 10 players") {
		t.Fatalf("a summoned GM: %q, %v", why, ok)
	}
	if line := r.visit(t, gm, 0); !strings.HasPrefix(line, "You are visiting Mythic Lord Nagafen") {
		t.Fatalf("the GM was told %q", line)
	}
	r.lookFor(3 * dungeonsGrace)
	r.land()
	if p := r.ps[gm]; p.World != 18 || p.Instance != inst || r.seats(inst) != heroicRaidCap {
		t.Fatalf("the GM in world %d instance %d, %d seats", p.World, p.Instance, r.seats(inst))
	}
	// moved within the raid (its own #gotoplayer again, another GM's summon), it is still a visitor
	if line := r.visit(t, gm, 1); line != "" {
		t.Fatalf("#gotoplayer within the raid said %q", line)
	}
	if why, ok := r.w.JoinInstanceOf(r.ps[gm].ServerID, r.ps[2].ServerID, true); !ok || r.seats(inst) != heroicRaidCap {
		t.Fatalf("summoned within the raid: %q, %v, %d seats", why, ok, r.seats(inst))
	}

	if why, ok := r.w.DungeonLeave(r.ss[9]); !ok {
		t.Fatal(why)
	}
	r.land()
	if got := r.enter(t, spare); got != inst || r.seats(inst) != heroicRaidCap {
		t.Fatalf("the free seat: instance %d (want %d), %d seats", got, inst, r.seats(inst))
	}
}

// A GM of the raid's party comes in as a raider while there is room, as a visitor past it; one who is not of it is
// a visitor even with room. A visitor who left comes in at the board as a raider.
func TestGMOfThePartyIsARaiderWhenThereIsRoom(t *testing.T) {
	r := newMythic(t, 13)
	r.group(r.ps[:12]...)
	const gm, outside = 11, 12
	r.ps[gm].GM, r.ps[outside].GM = true, true
	inst := r.enter(t, 0)
	if line := r.visit(t, outside, 0); line == "" || r.seats(inst) != 1 {
		t.Fatalf("a GM not of the party, with room: told %q, %d seats; want a visitor and 1", line, r.seats(inst))
	}
	if line := r.visit(t, gm, 0); line != "" || r.seats(inst) != 2 {
		t.Fatalf("with room: told %q, %d seats; want nothing and 2", line, r.seats(inst))
	}
	leave := func(i int) {
		if why, ok := r.w.DungeonLeave(r.ss[i]); !ok {
			t.Fatal(why)
		}
		r.land()
	}
	leave(gm)
	for i := 1; i < heroicRaidCap; i++ {
		r.enter(t, i)
	}
	if line := r.visit(t, gm, 0); line == "" || r.seats(inst) != heroicRaidCap {
		t.Fatalf("full: told %q, %d seats", line, r.seats(inst))
	}
	leave(gm)
	if why, ok := r.w.DungeonEnterVia(r.ss[gm], EncounterMythicNagafen, HeroicRaidBoardName, r.now); ok || !strings.Contains(why, "already has 10 players") {
		t.Fatalf("the GM at a full raid's board: %q, %v", why, ok)
	}
	leave(9)
	if r.enter(t, gm); r.seats(inst) != heroicRaidCap || r.ps[gm].visitsRaid(inst) {
		t.Fatalf("the GM in at the board: %d seats, a visitor %v", r.seats(inst), r.ps[gm].visitsRaid(inst))
	}
}

// A GM visits mid-pull and is no part of the fight: not on its roster, not hurt by the heat, never branded, and a
// wipe with the GM still standing resets the room.
func TestGMVisitsAPull(t *testing.T) {
	r := newMythic(t, 4)
	r.group(r.ps[:3]...)
	const gm, late = 3, 2
	r.ps[gm].GM = true
	inst := r.enter(t, 0)
	r.enter(t, 1)
	boss := r.boss(t, inst)
	r.pull(boss, r.ps[0])
	if why, ok := r.w.VisitInstanceOf(r.ps[late].ServerID, r.ps[0].ServerID); ok || !strings.Contains(why, "in progress") {
		t.Fatalf("a player mid-pull: %q, %v", why, ok)
	}
	if line := r.visit(t, gm, 1); line == "" {
		t.Fatal("the GM is no visitor")
	}
	r.w.mu.Lock()
	f := r.w.dungeons.insts[inst].enc
	if pull := r.w.dungeons.insts[inst].raidPull; len(pull) != 2 || pull[r.ps[gm].CharServerID] {
		t.Errorf("the roster: %v", pull)
	}
	ids := r.w.mythicPlayersLocked(f)
	r.w.mu.Unlock()
	if len(ids) != 2 || ids[0] != r.ps[0] || ids[1] != r.ps[1] {
		t.Fatalf("%d in the fight, want the two raiders", len(ids))
	}
	r.w.mu.Lock()
	f.nextHeat = r.now
	gmHP, raiderHP := r.ps[gm].HP, r.ps[1].HP
	r.w.mythicHeatStepLocked(f, r.now)
	if r.ps[gm].HP != gmHP || r.ps[1].HP >= raiderHP {
		t.Errorf("the heat: the GM %d of %d, a raider %d of %d", r.ps[gm].HP, gmHP, r.ps[1].HP, raiderHP)
	}
	r.ps[1].HP, r.ps[1].DiedAt = 0, r.now // the tank and the GM alone stand: no one to brand
	f.nextBrand = r.now
	r.w.mythicBrandStepLocked(r.w.dungeons.insts[inst], f, boss, r.now)
	if f.brandOn != 0 {
		t.Errorf("the brand is on %d", f.brandOn)
	}
	r.ps[0].HP, r.ps[0].DiedAt = 0, r.now
	r.w.mu.Unlock()
	r.step(mythicWipeGrace + 300*time.Millisecond)
	if st := r.state(t, inst); st.Phase != mythicStaging.String() {
		t.Fatalf("a wipe with the GM standing: the fight is %q, want %q", st.Phase, mythicStaging.String())
	}
}

// A GM visits a won raid: no fighter of it, its use of the way out closes nothing, and its standing there holds off
// no close, which sends it out.
func TestGMVisitsAWonRaid(t *testing.T) {
	r := newWonRig(t, 4, 2)
	const gm, gm2 = 2, 3
	r.w.mu.Lock()
	r.ps[gm].GM, r.ps[gm2].GM = true, true
	r.w.leaveGroupLocked(r.ps[gm2])
	r.w.mu.Unlock()
	for _, i := range []int{gm, gm2} { // one of the party, one not
		if line := r.visit(t, i, 0); line == "" {
			t.Fatalf("%s is no visitor", r.ps[i].Name)
		}
	}
	r.look(3 * dungeonsGrace)
	r.w.mu.Lock()
	fought := len(r.w.dungeons.insts[r.inst].raidPull)
	r.w.mu.Unlock()
	if fought != 2 {
		t.Fatalf("%d fighters, want 2", fought)
	}
	for i := 0; i < 2; i++ { // the fighters respawned outside, and may come back for their loot
		r.w.PlaceRespawn(r.ps[i].ServerID, 5520, 132, 4016, 0)
	}
	r.leave(gm)
	r.look(5 * time.Second)
	r.want(true, "only a visitor used the way out")
	r.enter(t, 0)
	r.leave(0)
	r.look(2 * time.Second)
	r.want(false, "a fighter used the way out, a visitor still in it")
	r.look(dungeonsGrace + 2*time.Second)
	r.land()
	if r.ps[gm2].World != 0 {
		t.Fatalf("the visitor is still in world %d", r.ps[gm2].World)
	}
}

// A restart that keeps the sessions keeps a visitor one, so the raiders put back after it all keep their seats.
func TestGMVisitKeepRestart(t *testing.T) {
	const gm = heroicRaidCap
	build := func() *mythicRig {
		r := newMythic(t, heroicRaidCap+1)
		r.group(r.ps[:heroicRaidCap]...)
		r.ps[gm].GM = true
		return r
	}
	r := build()
	var inst uint32
	for i := 0; i < heroicRaidCap; i++ {
		inst = r.enter(t, i)
	}
	r.visit(t, gm, 0)
	b, err := json.Marshal(r.w.KeepDungeons(r.now))
	if err != nil {
		t.Fatal(err)
	}
	gmFirst := []int{gm, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	gmLast := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, gm}
	for _, c := range []struct {
		kept  bool
		order []int // how the players are put back
	}{{true, gmFirst}, {true, gmLast}, {false, gmFirst}} { // false, the control: what a restart would do without it
		kept := c.kept
		var k KeptDungeons
		if err := json.Unmarshal(b, &k); err != nil {
			t.Fatal(err)
		}
		if v := k.Insts[0].Visiting; len(v) != 1 || v[0] != r.ps[gm].CharServerID || len(k.Insts[0].In) != heroicRaidCap+1 {
			t.Fatalf("kept: visiting %v, in %v", v, k.Insts[0].In)
		}
		if !kept {
			k.Insts[0].Visiting = nil
		}
		r2 := build()
		r2.w.RestoreDungeons(&k)
		r2.w.mu.Lock()
		back := 0
		for _, i := range c.order {
			p := r2.ps[i]
			p.World, p.GroupID = 18, 0 // the groups come back after the players
			p.X, p.Z = r.ps[i].X, r.ps[i].Z
			p.Instance = r2.w.dungeonInstanceOnLoadLocked(p)
			if i != gm && p.Instance == inst {
				back++
			}
		}
		visiting := r2.ps[gm].Instance == inst && r2.ps[gm].visitsRaid(inst)
		r2.w.mu.Unlock()
		r2.w.DungeonsResumed(r2.now)
		if want := map[bool]int{true: heroicRaidCap, false: heroicRaidCap - 1}[kept]; back != want || visiting != kept {
			t.Fatalf("kept %v: %d raiders back (want %d), the GM visiting %v", kept, back, want, visiting)
		}
		if r2.w.dungeons.resumeVisit != nil {
			t.Fatal("the visitors being put back are still kept")
		}
	}
}
