package entity

import (
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/elemental"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Mythic Lord Nagafen (work board 2429; mythicnagafen.go): the request's "Before publishing" checks the server
// can run alone.

// mythicRig is a world with the dungeons on (world 14, none of its own) and Mythic Lord Nagafen's island served in
// world 18, entered only at the Heroic Raids board: the boss, the two valves, the guard's and the pool's rows and
// the way out (a warden standing in every instance) as the data tool writes them, and n players by the board.
type mythicRig struct {
	w   *World
	ps  []*Player
	ss  []*session.Session
	now time.Time
}

const (
	mythicTestBoss  EntityID = 930001
	mythicTestEast  EntityID = 930002
	mythicTestWest  EntityID = 930003
	mythicTestGuard EntityID = 930004
	mythicTestPool  EntityID = 930005
	mythicTestExit  EntityID = 930006
)

func mythicTestDef() DungeonDef {
	return DungeonDef{Key: "mythic_nagafen", Name: "Mythic Lord Nagafen", World: 18, Via: "Heroic Raids",
		Encounter: EncounterMythicNagafen, Spawned: []string{MythicGuardName, MythicPoolName},
		Boxes:    []DungeonBox{{X0: 4770, Z0: 4310, X1: 4910, Z1: 4445}},
		Entrance: HomeSpot{X: 4867.64, Y: -28.79, Z: 4423.88, Facing: 3.58}}
}

func newMythic(t *testing.T, n int) *mythicRig {
	t.Helper()
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	r := &mythicRig{w: w, now: time.Unix(1_800_000_000, 0)}
	w.mu.Lock()
	for _, b := range []*NPC{
		{ServerID: mythicTestBoss, Name: MythicBossName, X: 4841.72, Y: -28.25, Z: 4369.27, World: 18, Level: 65, HP: MythicBossHP, MaxHP: MythicBossHP},
		{ServerID: mythicTestEast, Name: MythicEastValveName, X: 4884, Y: -28.72, Z: 4398, World: 18, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1},
		{ServerID: mythicTestWest, Name: MythicWestValveName, X: 4798, Y: -29.09, Z: 4398, World: 18, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1},
		{ServerID: mythicTestGuard, Name: MythicGuardName, X: 4841, Y: -28.25, Z: 4395, World: 18, Level: 65, HP: 16770, MaxHP: 16770},
		{ServerID: mythicTestPool, Name: MythicPoolName, X: 4790, Y: -28.78, Z: 4425, World: 18, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1},
		{ServerID: mythicTestExit, Name: DungeonWardenName, X: 4852, Y: -29.08, Z: 4430, World: 18, NPCType: 0x80, Level: 60, HP: 1, MaxHP: 1},
	} {
		b.SpawnX, b.SpawnY, b.SpawnZ = b.X, b.Y, b.Z
		w.putNPCLocked(b)
		w.SpatialIndex.Insert(b.ServerID, b.X, b.Z)
	}
	w.mu.Unlock()
	w.SetDungeons(true, 14, []DungeonDef{mythicTestDef()}, DungeonSettings{CloseAfter: 10 * time.Minute})
	t.Cleanup(func() {
		for _, wd := range []uint8{14, 18} {
			SetInstancedWorld(wd, false)
			dungeonWorlds[wd].Store(false)
		}
	})
	old := mythicIntn
	mythicIntn = func(n int) int { return 0 }
	t.Cleanup(func() { mythicIntn = old })
	for i := 0; i < n; i++ {
		p := &Player{ServerID: EntityID(640000001 + i), Name: fmt.Sprintf("Mythic%d", i), Level: 60, HP: 8000, MaxHP: 8000,
			X: 5520 + float32(i), Y: 132.2, Z: 4016, World: 0, CharServerID: uint32(640000001 + i)}
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 4, 0, byte(i+1)), Port: 7400 + i}, uint32(400+i), uint32(400+i), 1, 2, true)
		w.Players[p.ServerID] = p
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		s.SetPlayerObjectID(uint32(0x18000000 + i))
		s.SetServerWorlds([]uint8{18})
		r.ps = append(r.ps, p)
		r.ss = append(r.ss, s)
	}
	return r
}

// land moves every due traveller to its spot.
func (r *mythicRig) land() {
	r.w.mu.Lock()
	due := r.w.gates.due
	r.w.gates.due = nil
	r.w.mu.Unlock()
	for _, t := range due {
		if t.HasFacing {
			r.w.PlaceFacing(t.P.ServerID, t.To.X, t.To.Y, t.To.Z, t.To.World, t.Facing)
		} else {
			r.w.PlaceRespawn(t.P.ServerID, t.To.X, t.To.Y, t.To.Z, t.To.World)
		}
	}
}

func (r *mythicRig) group(ps ...*Player) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	g := r.w.formGroupLocked(ps[0])
	for _, p := range ps[1:] {
		g.Members = append(g.Members, p.ServerID)
		p.GroupID = g.ID
	}
}

// enter sends player i in at the board (its party's instance), landed; it reports the instance.
func (r *mythicRig) enter(t *testing.T, i int) uint32 {
	t.Helper()
	if why, ok := r.w.DungeonEnterVia(r.ss[i], "mythic_nagafen", "Heroic Raids", r.now); !ok {
		t.Fatalf("%s not let in: %s", r.ps[i].Name, why)
	}
	r.land()
	if r.ps[i].World != 18 || r.ps[i].Instance == 0 {
		t.Fatalf("%s in world %d instance %d", r.ps[i].Name, r.ps[i].World, r.ps[i].Instance)
	}
	return r.ps[i].Instance
}

func TestMythicRosterLimitAndReturnDuringPull(t *testing.T) {
	r := newMythic(t, 12)
	r.group(r.ps...)
	tryEnter := func(i int) (string, bool) {
		return r.w.DungeonEnterVia(r.ss[i], EncounterMythicNagafen, HeroicRaidBoardName, r.now)
	}
	leave := func(i int) {
		t.Helper()
		if why, ok := r.w.DungeonLeave(r.ss[i]); !ok {
			t.Fatalf("player %d could not leave: %s", i, why)
		}
		r.land()
	}

	// All ten requests are queued before the travel hook lands any of them.
	for i := 0; i < 10; i++ {
		if why, ok := tryEnter(i); !ok {
			t.Fatalf("player %d was refused: %s", i, why)
		}
	}
	if why, ok := tryEnter(10); ok || !strings.Contains(why, "already has 10 players") {
		t.Fatalf("eleventh join: %q, %v", why, ok)
	}
	r.land()
	inst := r.ps[0].Instance
	leave(9)
	if got := r.enter(t, 10); got != inst {
		t.Fatalf("replacement went to instance %d, want %d", got, inst)
	}

	boss := r.boss(t, inst)
	r.pull(boss, r.ps[0])
	dead := r.ps[8]
	r.w.mu.Lock()
	dead.noteRezChance(1, r.now)
	dead.HP, dead.DiedAt = 0, r.now
	r.w.offerRezLocked(r.ps[0], dead, "Revive", 20, r.now)
	r.w.mu.Unlock()
	r.w.PlaceRespawn(dead.ServerID, 5520, 132, 4016, 0) // bind point outside the instance
	if why, ok := tryEnter(11); ok || !strings.Contains(why, "in progress") {
		t.Fatalf("mid-pull replacement: %q, %v", why, ok)
	}
	if why, ok := r.w.JoinInstanceOf(r.ps[11].ServerID, r.ps[0].ServerID, true); ok || !strings.Contains(why, "in progress") {
		t.Fatalf("mid-pull summoned replacement: %q, %v", why, ok)
	}
	if why := r.w.DungeonAddMember(r.ss[0], r.ps[11].Name, 0); why != instLineRaidPull {
		t.Fatalf("mid-pull add command: %q", why)
	}
	world, x, y, z, ok := r.w.TakeRezReturn(r.ss[8], true, r.now)
	if !ok || world != 18 || dead.Instance != inst {
		t.Fatalf("rez did not reserve the original instance: %v, world %d instance %d", ok, world, dead.Instance)
	}
	if placed, _, ok := r.w.PlaceRespawn(dead.ServerID, x, y, z, world); !ok || placed.Instance != inst || placed.HP != placed.MaxHPNow()/5 {
		t.Fatalf("rez did not return the raider alive: %v %+v", ok, placed)
	}

	leave(10)
	r.w.mu.Lock()
	boss.CurrentEnemy, boss.Threats = 0, nil
	r.w.mu.Unlock()
	r.step(mythicIdleGrace + 200*time.Millisecond)
	if got := r.enter(t, 11); got != inst {
		t.Fatalf("replacement after reset went to instance %d, want %d", got, inst)
	}

	r.w.mu.Lock()
	r.w.dungeons.set.Lockout = DefaultDungeonLockout
	r.w.dungeonCloseLocked(r.w.dungeons.insts[inst], "test", r.now)
	r.w.mu.Unlock()
	if got := r.enter(t, 0); got == inst {
		t.Fatal("the old closed instance did not clear")
	}
}

// A boss pulled and let go before the fight's next step saves no roster: one
// who enters after that is in the next pull's, and may be resurrected into it.
func TestMythicRosterIsSavedAtEachPull(t *testing.T) {
	r := newMythic(t, 3)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	boss := r.boss(t, inst)
	engage := func(on bool) {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		boss.CurrentEnemy, boss.Threats = 0, nil
		if on {
			boss.CurrentEnemy, boss.Threats = r.ps[0].ServerID, map[EntityID]int64{r.ps[0].ServerID: 1}
		}
	}
	engage(true)
	if why, ok := r.w.DungeonEnterVia(r.ss[2], EncounterMythicNagafen, HeroicRaidBoardName, r.now); ok || !strings.Contains(why, "in progress") {
		t.Fatalf("entry as the boss is pulled: %q, %v", why, ok)
	}
	engage(false)
	if got := r.enter(t, 2); got != inst {
		t.Fatalf("entry once the boss was let go went to %d, want %d", got, inst)
	}

	r.pull(boss, r.ps[0])
	dead := r.ps[2]
	r.w.mu.Lock()
	dead.noteRezChance(1, r.now)
	dead.HP, dead.DiedAt = 0, r.now
	r.w.offerRezLocked(r.ps[0], dead, "Revive", 20, r.now)
	r.w.mu.Unlock()
	r.w.PlaceRespawn(dead.ServerID, 5520, 132, 4016, 0)
	if _, _, _, _, ok := r.w.TakeRezReturn(r.ss[2], true, r.now); !ok {
		t.Fatal("a raider who was in the pull could not be resurrected into it")
	}
}

// A reserved seat is let go when its player never arrives, and one who arrives
// and leaves by a direct move (a GM's teleport, Return Home) keeps none.
func TestMythicReservedSeatIsLetGo(t *testing.T) {
	r := newMythic(t, 3)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	seats := func() int {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		return len(r.w.raidOccupantsLocked(r.w.dungeons.insts[inst]))
	}
	check := func(d time.Duration) {
		r.now = r.now.Add(d)
		r.w.mu.Lock()
		r.w.dungeonsSystem(r.now)
		r.w.mu.Unlock()
	}
	move := func(i int, world uint8) {
		r.w.mu.Lock()
		r.ps[i].World = world
		r.w.mu.Unlock()
	}

	if why, ok := r.w.DungeonEnterVia(r.ss[1], EncounterMythicNagafen, HeroicRaidBoardName, r.now); !ok {
		t.Fatal(why)
	}
	check(2 * time.Second)
	check(raidEntryHold / 2)
	if got := seats(); got != 2 {
		t.Fatalf("%d seats while one player is on its way in, want 2", got)
	}
	check(raidEntryHold)
	if got := seats(); got != 1 || r.ps[1].Instance != 0 {
		t.Fatalf("%d seats after the player never arrived, want 1 (its instance %d)", got, r.ps[1].Instance)
	}

	if why, ok := r.w.JoinInstanceOf(r.ps[2].ServerID, r.ps[0].ServerID, true); !ok {
		t.Fatal(why)
	}
	move(2, 18)
	check(2 * time.Second)
	if got := seats(); got != 2 {
		t.Fatalf("%d seats with two players inside, want 2", got)
	}
	move(2, 0)
	if got := seats(); got != 1 {
		t.Fatalf("%d seats after the second left by a direct move, want 1", got)
	}
}

// boss is the instance's copy of the boss.
func (r *mythicRig) boss(t *testing.T, inst uint32) *NPC {
	t.Helper()
	st, ok := r.w.MythicStateOf(inst)
	if !ok || st.Boss == 0 {
		t.Fatalf("instance %d has no fight: %+v", inst, st)
	}
	return r.w.NPCs[st.Boss]
}

// step runs the fight's ticks over d, 100 ms at a time.
func (r *mythicRig) step(d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(100 * time.Millisecond)
		r.w.mu.Lock()
		r.w.encounterSystem(r.now)
		r.w.mu.Unlock()
	}
}

// pull puts the boss in a fight with p.
func (r *mythicRig) pull(b *NPC, p *Player) {
	r.w.mu.Lock()
	b.Threats = map[EntityID]int64{p.ServerID: 100}
	b.CurrentEnemy = p.ServerID
	r.w.mu.Unlock()
	r.step(100 * time.Millisecond)
}

// hit lands n on the boss as every hit does (npcTakesLocked first), reporting what landed.
func (r *mythicRig) hit(b *NPC, n int) int {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	n = r.w.npcTakesLocked(b, n, r.now)
	b.HP = max(b.HP-n, 0)
	if b.HP == 0 {
		r.w.killNPC(b)
	}
	return n
}

func (r *mythicRig) state(t *testing.T, inst uint32) MythicState {
	t.Helper()
	st, ok := r.w.MythicStateOf(inst)
	if !ok {
		t.Fatalf("no fight in instance %d", inst)
	}
	return st
}

// gateDone kills the guard and turns both valves with players a and b.
func (r *mythicRig) gateDone(t *testing.T, inst uint32, a, b *Player) {
	t.Helper()
	st := r.state(t, inst)
	if st.Gates > 0 {
		// Keep the fixture group healed while the previous operators wait for Burned hands to expire.
		for until := r.now.Add(mythicBurnedHandsFor); r.now.Before(until); {
			r.step(time.Second)
			for _, p := range r.ps {
				p.HP = p.MaxHPNow()
			}
		}
	}
	r.killGuard(t, inst)
	r.turn(t, a, st.Valves[0])
	r.turn(t, b, st.Valves[1])
	r.step(100 * time.Millisecond)
	if got := r.state(t, inst); got.Phase != "active" {
		t.Fatalf("the gate held after the guard and the pair: %+v", got)
	}
}

func (r *mythicRig) killGuard(t *testing.T, inst uint32) {
	t.Helper()
	st := r.state(t, inst)
	r.w.mu.Lock()
	g := r.w.NPCs[st.Guard]
	if g == nil {
		r.w.mu.Unlock()
		t.Fatalf("no guard: %+v", st)
	}
	g.HP = 0
	r.w.killNPC(g)
	r.w.mu.Unlock()
}

// turn walks p beside the valve and turns it.
func (r *mythicRig) turn(t *testing.T, p *Player, valve EntityID) string {
	t.Helper()
	r.w.mu.Lock()
	v := r.w.NPCs[valve]
	p.X, p.Y, p.Z = v.X+2, v.Y, v.Z+2
	r.w.mu.Unlock()
	line, ok := r.w.MythicTurnValve(p, valve, r.now)
	if !ok {
		t.Fatalf("valve %d is no fight's", valve)
	}
	return line
}

// toGate takes the boss down to gate k's threshold with one hit far past it, and waits out the gate's opening.
func (r *mythicRig) toGate(t *testing.T, inst uint32, b *NPC, k int) {
	t.Helper()
	want := int(int64(b.MaxHP) * int64(mythicGates[k]) / 100)
	r.hit(b, b.HP-want+500_000)
	if b.HP != want {
		t.Fatalf("gate %d: HP %d, want it held at %d", k+1, b.HP, want)
	}
	r.step(100 * time.Millisecond)
	for until := r.now.Add(30 * time.Second); r.state(t, inst).Opening && r.now.Before(until); {
		r.step(100 * time.Millisecond)
	}
	if st := r.state(t, inst); st.Phase != "gate" || st.Guard == 0 {
		t.Fatalf("gate %d not begun: %+v", k+1, st)
	}
}

// marks is the instance's marks of the name, each a body CLIENT draws nothing for and nothing stops at.
func (r *mythicRig) marks(t *testing.T, inst uint32, name string) (ms []*NPC) {
	t.Helper()
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	for _, c := range r.w.NPCs {
		if !c.Temporary || c.Name != name {
			continue
		}
		if c.ModelID != 0 || c.Instance != inst || c.World != 18 || c.NPCType&0x80 == 0 {
			t.Fatalf("a mark: model %d, instance %d, world %d, type %#x", c.ModelID, c.Instance, c.World, c.NPCType)
		}
		ms = append(ms, c)
	}
	return ms
}

func mythicHasLine(ls []string, sub string) bool {
	for _, l := range ls {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

// The island is hidden: no warden's or board's choice names it, /dungeon's status leaves it out, and an entry by its
// key from anywhere but the Heroic Raids board answers as though there were none; the board's entry lets an
// ordinary player in, onto the landing in world 18. Opening leaves the guard and the pool out.
func TestMythicHiddenAndEnteredAtItsBoard(t *testing.T) {
	r := newMythic(t, 1)
	if got := r.w.DungeonChoices(r.ss[0]); len(got) != 0 {
		t.Fatalf("a warden offers %+v", got)
	}
	for _, via := range []string{"", DungeonWardenName, DungeonRaidBoardName, "heroic raid"} {
		if why, ok := r.w.DungeonEnterVia(r.ss[0], "mythic_nagafen", via, r.now); ok || !strings.Contains(why, "There is no dungeon named") {
			t.Fatalf("entered by key from %q: %v %q", via, ok, why)
		}
	}
	if why, ok := r.w.DungeonEnter(r.ss[0], "Mythic Lord Nagafen", r.now); ok {
		t.Fatalf("entered by its name: %q", why)
	}
	if got := r.w.DungeonViaChoices(r.ss[0], "heroic raids"); len(got) != 1 || got[0].Key != "mythic_nagafen" || got[0].World != 18 || !got[0].MayOpen {
		t.Fatalf("the board's choices: %+v", got)
	}
	inst := r.enter(t, 0)
	p := r.ps[0]
	if p.X != 4867.64 || p.Z != 4423.88 {
		t.Fatalf("landed at (%.2f, %.2f)", p.X, p.Z)
	}
	if line := r.w.DungeonStatus(r.ss[0]); strings.Contains(line, "Nagafen") {
		t.Fatalf("/dungeon names it: %q", line)
	}
	if line := r.w.DungeonReset(r.ss[0], "mythic_nagafen"); !strings.Contains(line, "There is no dungeon named") {
		t.Fatalf("/dungeon reset by key: %q", line)
	}
	names := map[string]int{}
	r.w.mu.RLock()
	for _, n := range r.w.NPCs {
		if n.Temporary && n.Instance == inst {
			names[n.Name]++
		}
	}
	r.w.mu.RUnlock()
	if names[MythicBossName] != 1 || names[MythicEastValveName] != 1 || names[MythicWestValveName] != 1 ||
		names[MythicGuardName] != 0 || names[MythicPoolName] != 0 {
		t.Fatalf("the instance holds %v", names)
	}
	if b := r.boss(t, inst); b.HP != MythicBossHP || b.World != 18 {
		t.Fatalf("the boss: %d/%d world %d", b.HP, b.MaxHP, b.World)
	}
	// a Scroll of Returning kept inside is refused, and a summon into it
	if res, line := r.w.DungeonReturnRead(r.ss[0], r.now); res != ReturnRefused || line != returnLineNotHere {
		t.Fatalf("a scroll read inside: %v %q", res, line)
	}
}

// Two parties' instances are their own: the second's boss, valves and fight stand apart; a gate in one is not in the
// other, and a player of one cannot turn the other's valves.
func TestMythicTwoPartiesApart(t *testing.T) {
	r := newMythic(t, 4)
	a1, a2, b1, b2 := r.ps[0], r.ps[1], r.ps[2], r.ps[3]
	r.group(a1, a2)
	r.group(b1, b2)
	ia := r.enter(t, 0)
	r.enter(t, 1)
	ib := r.enter(t, 2)
	r.enter(t, 3)
	if ia == ib || a2.Instance != ia || b2.Instance != ib {
		t.Fatalf("instances %d/%d, members in %d/%d", ia, ib, a2.Instance, b2.Instance)
	}
	ba, bb := r.boss(t, ia), r.boss(t, ib)
	if ba == bb || ba.Instance != ia || bb.Instance != ib {
		t.Fatalf("bosses %d (inst %d) and %d (inst %d)", ba.ServerID, ba.Instance, bb.ServerID, bb.Instance)
	}
	r.pull(ba, a1)
	r.toGate(t, ia, ba, 0)
	if st := r.state(t, ib); st.Phase != "staging" || bb.HP != MythicBossHP {
		t.Fatalf("the other instance moved: %+v, HP %d", st, bb.HP)
	}
	g := r.w.NPCs[r.state(t, ia).Guard]
	if g.Instance != ia || g.World != 18 || g.MaxHP != MythicGuardHP || g.HP != MythicGuardHP {
		t.Fatalf("the guard: instance %d world %d HP %d/%d", g.Instance, g.World, g.HP, g.MaxHP)
	}
	// b1 beside A's valve, in its own instance: not A's valve to turn
	stA := r.state(t, ia)
	r.w.mu.Lock()
	v := r.w.NPCs[stA.Valves[0]]
	b1.X, b1.Z = v.X+1, v.Z+1
	r.w.mu.Unlock()
	if line, _ := r.w.MythicTurnValve(b1, stA.Valves[0], r.now); line != mythicLineValveFar {
		t.Fatalf("another party's player turned it: %q", line)
	}
	if st := r.state(t, ia); st.FirstValve != -1 {
		t.Fatalf("the valve turned: %+v", st)
	}
	// B's valves are cold: B is at no gate
	stB := r.state(t, ib)
	if line := r.turn(t, b1, stB.Valves[0]); line != mythicLineValveCold {
		t.Fatalf("B's valve at staging: %q", line)
	}
}

// Hits stop at each of the 70%, 50% and 35% thresholds and deal zero damage while he shields. Full hits resume
// once the third gate releases.
func TestMythicThresholdsClamp(t *testing.T) {
	r := newMythic(t, 2)
	r.group(r.ps[0], r.ps[1])
	inst := r.enter(t, 0)
	r.enter(t, 1)
	b := r.boss(t, inst)
	r.pull(b, r.ps[0])
	if st := r.state(t, inst); st.Phase != "active" {
		t.Fatalf("not pulled: %+v", st)
	}
	r.toGate(t, inst, b, 0)
	if b.HP != 1_400_110 {
		t.Fatalf("gate 1 at %d, want 1,400,110 (70%% of 2,000,158)", b.HP)
	}
	if n := r.hit(b, 50_000); n != 0 || b.HP != 1_400_110 {
		t.Fatalf("a hit landed %d through the shield (HP %d)", n, b.HP)
	}
	r.w.mu.Lock()
	holds := r.w.mythicHoldsLocked(b, r.now)
	r.w.mu.Unlock()
	if !holds {
		t.Fatal("he swings while shielded")
	}
	if b.Threats[r.ps[0].ServerID] != 100 || b.CurrentEnemy != r.ps[0].ServerID {
		t.Fatalf("his hate dropped at the gate: %v %d", b.Threats, b.CurrentEnemy)
	}
	r.gateDone(t, inst, r.ps[0], r.ps[1])
	if b.Threats[r.ps[0].ServerID] != 100 || b.CurrentEnemy != r.ps[0].ServerID {
		t.Fatalf("his hate dropped at the release: %v %d", b.Threats, b.CurrentEnemy)
	}
	r.toGate(t, inst, b, 1)
	if b.HP != 1_000_079 {
		t.Fatalf("gate 2 at %d, want 1,000,079 (50%%)", b.HP)
	}
	r.gateDone(t, inst, r.ps[0], r.ps[1])
	r.toGate(t, inst, b, 2)
	if b.HP != 700_055 {
		t.Fatalf("gate 3 at %d, want 700,055 (35%%)", b.HP)
	}
	r.gateDone(t, inst, r.ps[0], r.ps[1])
	if st := r.state(t, inst); st.Gates != 3 || st.NextBrand.Sub(r.now.Add(mythicBrandFirst)).Abs() > 100*time.Millisecond {
		t.Fatalf("Brand did not resume after gate 3: %+v", st)
	}
	if n := r.hit(b, 600_000); n != 600_000 || b.HP != 100_055 {
		t.Fatalf("past the third gate a hit landed %d (HP %d)", n, b.HP)
	}
}

// A gate opens on the guard's death and a pair of turns: by two different living players, the second within 15 s of
// the first. One player turning both is refused; the same valve twice is refused; a pair missed turns back and the
// guard keeps its wounds; a pair done holds until the guard falls.
func TestMythicGuardAndValvePair(t *testing.T) {
	r := newMythic(t, 3)
	r.group(r.ps[0], r.ps[1], r.ps[2])
	inst := r.enter(t, 0)
	r.enter(t, 1)
	r.enter(t, 2)
	a, b, c := r.ps[0], r.ps[1], r.ps[2]
	boss := r.boss(t, inst)
	r.pull(boss, a)
	r.toGate(t, inst, boss, 0)
	st := r.state(t, inst)
	east, west := st.Valves[0], st.Valves[1]
	if line := r.turn(t, a, east); line != "" {
		t.Fatalf("the first turn: %q", line)
	}
	if line := r.turn(t, b, east); !strings.Contains(line, "turned already") {
		t.Fatalf("the same valve again: %q", line)
	}
	if b.hasEffect(mythicBurnedHandsID) {
		t.Fatal("an unsuccessful turn burned the second player's hands")
	}
	if line := r.turn(t, a, west); !strings.Contains(line, "hands are still burned") {
		t.Fatalf("one player turned both: %q", line)
	}
	// the guard wounded, then the window passes
	g := r.w.NPCs[st.Guard]
	g.HP = 20_000
	r.step(15*time.Second + 200*time.Millisecond)
	if st := r.state(t, inst); st.FirstValve != -1 || st.Latched || st.Phase != "gate" {
		t.Fatalf("a missed window held: %+v", st)
	}
	if g.HP != 20_000 || g.Dead {
		t.Fatalf("the guard's wounds: %d dead=%v", g.HP, g.Dead)
	}
	if !mythicHasLine(redLines(r.ss[2]), "grinds shut") {
		t.Fatalf("the miss not told: %q", lines(r.ss[2]))
	}
	if line := r.turn(t, a, east); !strings.Contains(line, "hands are still burned") {
		t.Fatalf("the missed pair cleared its operator's lockout: %q", line)
	}
	// a dead player turns none
	c.HP = 0
	if line := r.turn(t, c, west); line != mythicLineValveDead {
		t.Fatalf("a dead player's turn: %q", line)
	}
	c.HP = 8000
	// the retry: west by b, east by c 14 s later, both alive: it holds; the gate waits for the guard
	r.turn(t, b, west)
	r.step(14 * time.Second)
	r.turn(t, c, east)
	if st := r.state(t, inst); !st.Latched || st.Phase != "gate" {
		t.Fatalf("the pair: %+v", st)
	}
	r.step(30 * time.Second)
	if st := r.state(t, inst); !st.Latched || st.Phase != "gate" {
		t.Fatalf("the pair did not hold, or the gate opened with the guard alive: %+v", st)
	}
	if line := r.turn(t, a, west); line != mythicLinePairWait {
		t.Fatalf("a turn after the pair: %q", line)
	}
	r.killGuard(t, inst)
	r.step(100 * time.Millisecond)
	if st := r.state(t, inst); st.Phase != "active" || st.Gates != 1 {
		t.Fatalf("not released: %+v", st)
	}
	// its breath comes 18 s after the release
	if st := r.state(t, inst); !st.NextBreath.Equal(r.now.Add(mythicBreathFirst)) {
		t.Fatalf("next breath %v, now %v", st.NextBreath, r.now)
	}
}

func TestMythicBurnedHands(t *testing.T) {
	r := newMythic(t, 2)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	a, b := r.ps[0], r.ps[1]
	boss := r.boss(t, inst)
	r.pull(boss, a)
	r.toGate(t, inst, boss, 0)
	valves := r.state(t, inst).Valves
	firstTurn := r.now

	// A raider can already have both client effects displays full.
	for i := 0; i < BuffWindowPlayerMost; i++ {
		r.w.addEffectLocked(a, &ActiveEffect{SpellID: 10000 + i, Name: fmt.Sprintf("Buff %d", i),
			Icon: uint32(i + 1), Until: r.now.Add(time.Hour)}, r.now)
	}
	before := SerializeBuffUpdate(a)
	if line := r.turn(t, a, valves[0]); line != "" {
		t.Fatal(line)
	}
	window := r.w.buffWindowSetLocked(a, r.now)
	last := window[len(window)-1]
	if last.Name != "Burned hands" || last.Icon != 0x31782B37 || last.Removable || last.LeftMS != 60000 {
		t.Fatalf("timed debuff in the full effects window: %+v", last)
	}
	icons, names, _ := channel43(SerializeBuffUpdate(a), EffectRecordSize)
	if len(names) != MaxEffects || names[MaxEffects-1] != "Burned hands" || icons[MaxEffects-1] != last.Icon {
		t.Fatalf("legacy effects display: icons %v, names %v", icons, names)
	}

	r.step(5 * time.Second)
	r.killGuard(t, inst)
	if line := r.turn(t, b, valves[1]); line != "" {
		t.Fatal(line)
	}
	r.toGate(t, inst, boss, 1)
	r.w.clearSpellsLocked(b) // death and resurrection must not give a second turn
	if !b.hasEffect(mythicBurnedHandsID) {
		t.Fatal("the player's second valve turn gave no debuff surviving death")
	}
	rows := savedEffects(b, r.now)
	r.w.removeEffectLocked(b, mythicBurnedHandsID)

	r.step(firstTurn.Add(time.Minute - 100*time.Millisecond).Sub(r.now))
	if n := r.w.RestoreEffects(r.ss[1], rows, r.now); n != 1 {
		t.Fatalf("restored %d effects before the second operator's deadline", n)
	}
	for _, valve := range valves {
		if line := r.turn(t, a, valve); !strings.Contains(line, "still burned") {
			t.Fatalf("turn at 59.9 seconds: %q", line)
		}
	}
	r.step(100 * time.Millisecond)
	r.w.effectSystem(r.now)
	if !slices.Equal(SerializeBuffUpdate(a), before) {
		t.Fatal("the original effects display did not return on expiry")
	}
	if line := r.turn(t, a, valves[0]); line != "" {
		t.Fatalf("turn at exactly 60 seconds: %q", line)
	}
	if line := r.turn(t, b, valves[1]); !strings.Contains(line, "5s") {
		t.Fatalf("second operator's remaining cooldown after reconnect: %q", line)
	}
	r.w.removeEffectLocked(b, mythicBurnedHandsID)
	r.step(5 * time.Second)
	if n := r.w.RestoreEffects(r.ss[1], rows, r.now); n != 0 {
		t.Fatal("reconnecting restored an expired Burned hands")
	}
	if line := r.turn(t, b, valves[1]); line != "" || !r.state(t, inst).Latched {
		t.Fatalf("second operator could not complete the pair at their own 60-second deadline: %q", line)
	}
}

// An unattended party (four players, each with mercenaries in every slot, the mercs killing the guard) stalls at the
// first gate: mercenaries turn no valve, so he shields on, however long.
func TestMythicMercsAloneStallAtTheFirstGate(t *testing.T) {
	r := newMythic(t, 4)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	for i := 1; i < 4; i++ {
		r.enter(t, i)
	}
	boss := r.boss(t, inst)
	r.w.mu.Lock()
	if r.w.mercs == nil {
		r.w.mercs = map[EntityID][]*mercState{}
	}
	id := EntityID(931000)
	for _, p := range r.ps {
		p.HP, p.MaxHP = 30_000, 30_000 // survive the late doubled pulses between the test's heals
		for slot := 1; slot <= MercSlots; slot++ {
			n := &NPC{ServerID: id, Name: fmt.Sprintf("merc%d", id), Level: 60, HP: 9000, MaxHP: 9000, X: p.X, Y: p.Y, Z: p.Z,
				World: 18, Instance: inst, Owner: p.ServerID}
			n.merc = &mercState{owner: p, npc: n, slot: slot, body: &Player{ServerID: id, Name: n.Name, Level: 60, HP: 9000, MaxHP: 9000}}
			r.w.putNPCLocked(n)
			r.w.mercs[p.ServerID] = append(r.w.mercs[p.ServerID], n.merc)
			id++
		}
	}
	r.w.mu.Unlock()
	r.pull(boss, r.ps[0])
	r.toGate(t, inst, boss, 0)
	r.killGuard(t, inst) // the mercs' work
	for i := 0; i < 20; i++ {
		r.step(30 * time.Second)
		r.hit(boss, 100_000)
		// the players stand alive, healed between pulses, and touch nothing
		for _, p := range r.ps {
			p.HP = p.MaxHP
		}
	}
	if st := r.state(t, inst); st.Phase != "gate" || st.Gates != 0 || boss.HP != 1_400_110 {
		t.Fatalf("an unattended party passed the first gate: %+v, HP %d", st, boss.HP)
	}
}

// Furnace Breath warns 18 s after the pull and its beam begins 7 s later. He fights on until 2 s before it, when he
// stops and its line is set from where he stands to where its mark does: it moves no more, whoever steps off it or
// onto it. It lasts 2 s in four hits, 12,000 before resists or at most 29% of a mercenary's maximum HP in all, and he
// stands and does not swing until it ends.
func TestMythicBreath(t *testing.T) {
	r := newMythic(t, 4)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	for i := 1; i < 4; i++ {
		r.enter(t, i)
	}
	tank, in, out, side := r.ps[0], r.ps[1], r.ps[2], r.ps[3]
	boss := r.boss(t, inst)
	at := func(p *Player, dx, dz float32) { p.X, p.Y, p.Z = boss.X+dx, boss.Y, boss.Z+dz }
	at(tank, 0, 6)
	r.w.mu.Lock()
	m := &NPC{ServerID: 932001, Name: "merc", Level: 60, HP: 9000, MaxHP: 9000, World: 18, Owner: tank.ServerID}
	m.merc = &mercState{owner: tank, npc: m, slot: 1, body: &Player{ServerID: m.ServerID, Name: "merc", HP: 9000, MaxHP: 9000}}
	r.w.putNPCLocked(m)
	if r.w.mercs == nil {
		r.w.mercs = map[EntityID][]*mercState{}
	}
	r.w.mercs[tank.ServerID] = append(r.w.mercs[tank.ServerID], m.merc)
	r.w.mu.Unlock()
	holds := func() bool {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		return r.w.mythicHoldsLocked(boss, r.now)
	}
	r.pull(boss, tank)
	pulled := r.now
	r.step(18*time.Second - 200*time.Millisecond)
	if st := r.state(t, inst); !st.BreathImpact.IsZero() {
		t.Fatalf("a breath before 18 s: %+v", st)
	}
	r.step(200 * time.Millisecond)
	st := r.state(t, inst)
	began := r.now
	if want := pulled.Add(25 * time.Second); st.BreathImpact.Sub(want).Abs() > 150*time.Millisecond {
		t.Fatalf("its beam at %v, want 25s", st.BreathImpact.Sub(pulled))
	}
	if !mythicHasLine(redLines(r.ss[1]), "furnace breath toward Mythic0") {
		t.Fatalf("the warning not told: %q", lines(r.ss[1]))
	}

	// he moves and swings on while he draws it, his fire with him, and the line waits for both of them
	if n := len(r.marks(t, inst, mythicBreathName)); n != len(mythicMouth) {
		t.Fatalf("%d marks at his mouth, want %d", n, len(mythicMouth))
	}
	boss.X += 4
	boss.Facing = 1
	r.step(mythicBreathWarn - mythicBreathAim - 100*time.Millisecond)
	mx, my, mz := mythicMouth[0].from(boss.X, boss.Y, boss.Z, boss.Facing)
	if !slices.ContainsFunc(r.marks(t, inst, mythicBreathName), func(c *NPC) bool {
		return c.X == mx && c.Y == my && c.Z == mz && c.Facing == boss.Facing
	}) {
		t.Fatalf("no mark at his mouth (%.1f, %.1f, %.1f) after he moved", mx, my, mz)
	}
	if holds() {
		t.Fatal("he stands before he aims")
	}
	at(tank, 12, 0) // east of where he stands now
	r.step(100 * time.Millisecond)
	if !holds() || !mythicHasLine(redLines(r.ss[1]), "takes aim") {
		t.Fatalf("he does not stand and aim 2 s before the beam: %q", lines(r.ss[1]))
	}
	if want := headingTo(1, 0); math.Abs(float64(boss.Facing-want)) > 0.01 {
		t.Fatalf("he faces %.2f, want his mark at %.2f", boss.Facing, want)
	}
	lane := r.marks(t, inst, mythicBreathName)
	if len(lane) != len(mythicMouth)+len(mythicLane) {
		t.Fatalf("%d marks once he aims, want %d", len(lane), len(mythicMouth)+len(mythicLane))
	}
	if !slices.ContainsFunc(lane, func(c *NPC) bool {
		return distXZ(c.X, c.Z, boss.X+mythicBreathReach, boss.Z) < 0.01 && c.Y == boss.Y && c.Facing == boss.Facing
	}) {
		t.Fatal("no mark at the end of the line")
	}
	// after the aim: the tank steps off the line, another onto it; one beside it and one behind him
	at(tank, 12, mythicBeamHalf+1)
	at(in, 20, mythicBeamHalf-1)
	at(side, 20, -mythicBeamHalf-1)
	at(out, -8, 0)
	m.X, m.Y, m.Z = boss.X+30, boss.Y, boss.Z
	in.MaxHP = 20_000 // lives through a whole beam
	r.step(mythicBreathAim - 100*time.Millisecond)
	for _, p := range r.ps { // heal off the heat pulse at 20 s
		p.HP = p.MaxHP
	}
	m.HP = m.MaxHP
	var took []int
	for len(took) < mythicBeamHits {
		hp := in.HP
		r.step(100 * time.Millisecond)
		if in.HP == hp {
			t.Fatalf("hit %d of the beam did not land: %v", len(took)+1, took)
		}
		took = append(took, hp-in.HP)
		if !holds() {
			t.Fatalf("he moves in his breath, after hit %d", len(took))
		}
		hp = in.HP
		r.step(mythicBeamEvery - 100*time.Millisecond)
		if in.HP != hp {
			t.Fatalf("the beam burned between its hits: %d", hp-in.HP)
		}
	}
	whole := 0
	for _, n := range took {
		whole += n
	}
	if whole != mythicBreathFire {
		t.Fatalf("the whole beam took %d (%v), want %d", whole, took, mythicBreathFire)
	}
	if lost := m.MaxHP - m.HP; lost != m.MaxHP*mythicBreathMerc/100 {
		t.Fatalf("the whole beam took %d of the merc's %d, want 29%%", lost, m.MaxHP)
	}
	for i, p := range []*Player{tank, side, out} {
		if p.HP != p.MaxHP {
			t.Fatalf("off the line, %d of (the tank stepped aside, beside it, behind him) lost %d", i, p.MaxHP-p.HP)
		}
	}
	r.step(100 * time.Millisecond)
	if holds() {
		t.Fatal("he still stands after his breath")
	}
	hp := in.HP
	r.step(time.Second)
	if in.HP != hp {
		t.Fatalf("the breath burned on for %d", hp-in.HP)
	}
	if st := r.state(t, inst); !st.BeamUntil.IsZero() || !st.NextBreath.Equal(began.Add(mythicBreathEvery)) {
		t.Fatalf("after it: %+v, want the next 32 s after this one began", st)
	}
}

// Furnace Breath's numbers (jibrish, 2026-11-29): each of its four hits is 3,000 before resists, with no cap on a
// player ("no cap"): only a player's fire resist takes its share. A whole beam is at most 29% of a mercenary's maximum HP.
func TestMythicBreathDamage(t *testing.T) {
	was := CurrentResistModel()
	t.Cleanup(func() { SetResistModel(was) })
	SetResistModel(ResistModel{Version: ResistModelElemental, Mode: elemental.ModeMagnitudeOnly})
	r := newMythic(t, 3)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	r.enter(t, 2)
	boss := r.boss(t, inst)
	high, low, half := r.ps[0], r.ps[1], r.ps[2]
	high.HP, high.MaxHP = 60_000, 60_000
	low.HP, low.MaxHP = 10_000, 10_000
	half.HP, half.MaxHP, half.FireR = 10_000, 10_000, 175 // of 350: half of it
	for _, p := range r.ps {
		p.X, p.Y, p.Z = boss.X, boss.Y, boss.Z+10
	}
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	m := &NPC{ServerID: 932001, Name: "merc", Level: 60, HP: 9000, MaxHP: 9000, World: 18, Owner: high.ServerID,
		X: boss.X, Y: boss.Y, Z: boss.Z + 10}
	m.merc = &mercState{owner: high, npc: m, slot: 1, body: &Player{ServerID: m.ServerID, Name: "merc", HP: 9000, MaxHP: 9000}}
	r.w.putNPCLocked(m)
	r.w.mercs = map[EntityID][]*mercState{high.ServerID: {m.merc}}
	f := &mythicFight{inst: inst, world: 18, beam: mythicBeam{boss.X, boss.Z, 0, 1}}
	for k := 1; k <= 4; k++ {
		r.w.mythicBeamHitLocked(f, boss, r.now)
		if a, b, c := high.MaxHP-high.HP, low.MaxHP-low.HP, half.MaxHP-half.HP; a != 3000*k || b != min(3000*k, 10_000) || c != 1500*k {
			t.Fatalf("after hit %d: %d on 60,000 HP, %d on 10,000 and %d on 10,000 with half resisted, want %d, %d and %d",
				k, a, b, c, 3000*k, min(3000*k, 10_000), 1500*k)
		}
	}
	if !low.IsDead() || half.IsDead() {
		t.Fatalf("after a whole beam, dead: %v on 10,000 HP, %v with half resisted, want only the first", low.IsDead(), half.IsDead())
	}
	if lost := m.MaxHP - m.HP; lost != 2610 {
		t.Fatalf("a whole beam took %d of the merc's 9,000, want 2610", lost)
	}
}

// A gate opens with his run to his spawn, shielded: he calls his guard as he gets there, and the guard comes a second
// later. The Rising Heat's wait is held meanwhile and goes on from where it was. Only then do the valves turn, and
// his aura burns every player in his melee reach for 500 every 2 s, until the gate's release.
func TestMythicGateOpening(t *testing.T) {
	r := newMythic(t, 3)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	r.enter(t, 2)
	boss := r.boss(t, inst)
	near, far := r.ps[1], r.ps[2]
	for _, p := range r.ps {
		p.HP, p.MaxHP = 60_000, 60_000
	}
	r.pull(boss, r.ps[0])
	r.step(5 * time.Second)
	const run = 30
	boss.X += run
	left := r.state(t, inst).NextHeat.Sub(r.now) - 100*time.Millisecond // as the gate begins, a tick on
	r.hit(boss, boss.MaxHP)
	r.step(100 * time.Millisecond)
	st := r.state(t, inst)
	if st.Phase != "gate" || !st.Opening || st.Guard != 0 || !st.NextHeat.IsZero() || !st.NextAura.IsZero() {
		t.Fatalf("the opening: %+v", st)
	}
	if n := r.hit(boss, 1000); n != 0 {
		t.Fatalf("a hit landed %d on him in his run", n)
	}
	if line := r.turn(t, r.ps[0], st.Valves[0]); line != mythicLineValveCold {
		t.Fatalf("a valve in the opening: %q", line)
	}
	r.step(time.Second)
	if boss.X >= boss.SpawnX+run || boss.X <= boss.SpawnX || boss.VelX >= 0 || boss.Loco != LocoRun {
		t.Fatalf("not running home: x %.1f (spawn %.1f), velocity %.1f, locomotion %d", boss.X, boss.SpawnX, boss.VelX, boss.Loco)
	}
	if mythicHasLine(redLines(r.ss[1]), "defend me") {
		t.Fatal("he called his guard before he was home")
	}
	called := time.Time{}
	for until := r.now.Add(10 * time.Second); r.state(t, inst).Guard == 0 && r.now.Before(until); {
		r.step(100 * time.Millisecond)
		if called.IsZero() && mythicHasLine(redLines(r.ss[1]), "defend me") {
			called = r.now
			if boss.X != boss.SpawnX || boss.Z != boss.SpawnZ || boss.moving() {
				t.Fatalf("he called from (%.1f, %.1f), moving %v", boss.X, boss.Z, boss.moving())
			}
		}
	}
	if got := r.now.Sub(called); called.IsZero() || got != mythicCallPause {
		t.Fatalf("the guard came %v after his call, want %v", got, mythicCallPause)
	}
	st = r.state(t, inst)
	if st.Opening || !st.NextHeat.Equal(r.now.Add(left)) {
		t.Fatalf("the Rising Heat goes on with %v left, want %v", st.NextHeat.Sub(r.now), left)
	}

	ring := r.marks(t, inst, mythicAuraName)
	if len(ring) != mythicAuraMarks {
		t.Fatalf("%d marks of the aura, want %d", len(ring), mythicAuraMarks)
	}
	for _, c := range ring {
		if d := distXZ(c.X, c.Z, boss.X, boss.Z); math.Abs(float64(d-mythicAuraRing)) > 0.01 {
			t.Fatalf("a mark of the aura %.2f from him, want %.2f", d, mythicAuraRing)
		}
	}
	reach := npcReach(boss)
	near.X, near.Y, near.Z = boss.X+reach-0.1, boss.Y, boss.Z
	far.X, far.Y, far.Z = boss.X+reach+0.1, boss.Y, boss.Z
	for i := 0; i < 2; i++ {
		nearHP, farHP := near.HP, far.HP
		r.step(mythicAuraEvery - 100*time.Millisecond)
		if near.HP != nearHP {
			t.Fatalf("the aura burned %d early", nearHP-near.HP)
		}
		r.step(100 * time.Millisecond)
		if got := nearHP - near.HP; got != 500 || far.HP != farHP {
			t.Fatalf("the aura took %d in his reach and %d out of it, want 500 and 0", got, farHP-far.HP)
		}
	}
	r.gateDone(t, inst, r.ps[0], far)
	if st, left := r.state(t, inst), len(r.marks(t, inst, mythicAuraName)); !st.NextAura.IsZero() || left != 0 {
		t.Fatalf("the aura outlived the gate: %+v, %d marks", st, left)
	}
}

// A wipe in a gate takes the aura's marks too, and the fight's FX stay under what CLIENT plays at once: the beam's
// come in order, each of a mark there is.
func TestMythicMarksAndTheirFX(t *testing.T) {
	r := newMythic(t, 1)
	inst := r.enter(t, 0)
	boss := r.boss(t, inst)
	r.pull(boss, r.ps[0])
	r.toGate(t, inst, boss, 0)
	if n := len(r.marks(t, inst, mythicAuraName)); n != mythicAuraMarks {
		t.Fatalf("%d marks of the aura, want %d", n, mythicAuraMarks)
	}
	r.ps[0].HP = 0
	r.step(mythicWipeGrace + 200*time.Millisecond)
	if n := len(r.marks(t, inst, mythicAuraName)); n != 0 {
		t.Fatalf("%d marks of the aura after a wipe", n)
	}
	for i, show := range mythicBeamShow {
		if show.from >= len(mythicLane) || show.to < 0 || show.to >= len(mythicLane) || i > 0 && show.at < mythicBeamShow[i-1].at ||
			show.at <= -mythicBreathAim || show.at >= mythicBeamFor {
			t.Fatalf("the beam's FX %d: %+v", i, show)
		}
	}
	// every cast of a breath at once, though its warning's first are done by the beam, is within CLIENT's 24
	if n := len(mythicMouth)*len(mythicWarnShow) + len(mythicBeamShow); n > 24 {
		t.Fatalf("a breath casts %d FX", n)
	}
}

// Whatever holds up his run, he is put at his spawn, so a gate always opens.
func TestMythicGateOpeningEndsWhenHeIsHeldUp(t *testing.T) {
	r := newMythic(t, 1)
	inst := r.enter(t, 0)
	boss := r.boss(t, inst)
	r.pull(boss, r.ps[0])
	boss.X += 20
	r.hit(boss, boss.MaxHP)
	r.step(100 * time.Millisecond)
	held := 0
	for ; held < 100 && boss.X != boss.SpawnX; held++ {
		boss.X = boss.SpawnX + 20 // held where he was
		r.step(100 * time.Millisecond)
	}
	if want := int((time.Duration(20/float64(boss.chaseSpeed())*float64(time.Second)) + mythicRunSpare) / (100 * time.Millisecond)); held < want-2 || held > want+2 {
		t.Fatalf("held up for %d ticks, want about %d", held, want)
	}
	r.step(mythicCallPause)
	if st := r.state(t, inst); st.Opening || st.Guard == 0 {
		t.Fatalf("the gate did not open: %+v", st)
	}
}

// A gate, a wipe and his death each end a breath under way, and its marks go with it.
func TestMythicBreathDropped(t *testing.T) {
	for _, end := range []string{"gate", "wipe", "death"} {
		t.Run(end, func(t *testing.T) {
			r := newMythic(t, 2)
			r.group(r.ps...)
			inst := r.enter(t, 0)
			r.enter(t, 1)
			boss := r.boss(t, inst)
			r.pull(boss, r.ps[0])
			if end == "death" { // past every gate, so a hit can kill him
				for k := range mythicGates {
					r.toGate(t, inst, boss, k)
					r.gateDone(t, inst, r.ps[0], r.ps[1])
				}
			}
			for until := r.now.Add(90 * time.Second); r.state(t, inst).BeamUntil.IsZero() && r.now.Before(until); {
				r.step(100 * time.Millisecond)
				for _, p := range r.ps {
					p.HP = p.MaxHP
				}
			}
			marks := func() int { return len(r.marks(t, inst, mythicBreathName)) }
			if r.state(t, inst).BeamUntil.IsZero() || marks() == 0 {
				t.Fatalf("no beam, or no mark of it: %+v", r.state(t, inst))
			}
			switch end {
			case "gate":
				r.hit(boss, boss.MaxHP)
				r.step(100 * time.Millisecond)
			case "wipe":
				// a beam ends by itself before a wipe's grace does: its end is put off
				r.w.mu.Lock()
				f := r.w.dungeons.insts[inst].enc
				f.pauseUntil, f.beamUntil = r.now.Add(time.Minute), r.now.Add(time.Minute)
				r.w.mu.Unlock()
				for _, p := range r.ps {
					p.HP = 0
				}
				r.step(mythicWipeGrace + 200*time.Millisecond)
			case "death":
				r.hit(boss, boss.HP)
				r.step(100 * time.Millisecond)
			}
			if st := r.state(t, inst); !st.BeamUntil.IsZero() || !st.BreathImpact.IsZero() || marks() != 0 {
				t.Fatalf("the breath went on: %+v, %d marks", st, marks())
			}
		})
	}
}

// Cinder Brand starts 10 s after the 50% gate releases on a living player other than the tank. Its burst is
// 6 s on where that player stands; a pool lies 13 s, burning 22% of each player's maximum HP from a second after
// the burst and every 2 s (six burns).
func TestMythicBrandAndPool(t *testing.T) {
	r := newMythic(t, 3)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	r.enter(t, 2)
	tank, carrier, other := r.ps[0], r.ps[1], r.ps[2]
	boss := r.boss(t, inst)
	r.pull(boss, tank)
	r.toGate(t, inst, boss, 0)
	if st := r.state(t, inst); !st.NextBrand.IsZero() {
		t.Fatalf("a brand before the second gate: %+v", st)
	}
	r.gateDone(t, inst, carrier, other)
	r.toGate(t, inst, boss, 1)
	if st := r.state(t, inst); !st.NextBrand.IsZero() || st.BrandOn != 0 {
		t.Fatalf("a brand while the 50%% gate holds: %+v", st)
	}
	r.gateDone(t, inst, carrier, other)
	released := r.now.Add(-100 * time.Millisecond)
	if st := r.state(t, inst); st.NextBrand.Sub(released.Add(mythicBrandFirst)).Abs() > 150*time.Millisecond {
		t.Fatalf("the first brand due at %v after the release", st.NextBrand.Sub(released))
	}
	// Both players are on the west lane when the pool forms.
	carrier.X, carrier.Y, carrier.Z = 4790, -28.78, 4425
	other.X, other.Y, other.Z = carrier.X, carrier.Y, carrier.Z
	r.step(mythicBrandFirst - 100*time.Millisecond)
	st := r.state(t, inst)
	for st.BrandOn == 0 && r.now.Sub(released) < mythicBrandFirst+mythicBrandWarn {
		r.step(100 * time.Millisecond) // a heat pulse too near its burst puts it off a little
		st = r.state(t, inst)
	}
	if st.BrandOn != carrier.ServerID {
		t.Fatalf("the brand on %d, want the carrier (not the tank %d)", st.BrandOn, tank.ServerID)
	}
	marked := r.now
	const personalWarning = "Nagafen has branded you, move away from others"
	for i, s := range r.ss {
		lines := redLines(s)
		if slices.Contains(lines, personalWarning) != (r.ps[i] == carrier) {
			t.Errorf("wrong personal brand warning for %s: %q", r.ps[i].Name, lines)
		}
		if slices.Contains(lines, "Mythic1 bears a Cinder Brand!") != (r.ps[i] != carrier) {
			t.Errorf("wrong raid brand warning for %s: %q", r.ps[i].Name, lines)
		}
	}
	r.step(mythicBrandWarn - 200*time.Millisecond)
	if st := r.state(t, inst); st.Pools != 0 {
		t.Fatalf("the pool before 6 s: %+v", st)
	}
	carrier.Mods.MaxHP = 2000 // 10,000 effective maximum HP for the carrier, 8,000 for the other player
	const startingHP = 6000
	carrier.HP, other.HP = startingHP, startingHP
	r.step(200 * time.Millisecond)
	st = r.state(t, inst)
	if st.Pools != 1 || st.BrandOn != 0 || r.now.Sub(marked) != mythicBrandWarn {
		t.Fatalf("no pool at the burst (%v after the mark): %+v", r.now.Sub(marked), st)
	}
	r.w.dungeons.insts[inst].enc.nextHeat = r.now.Add(time.Hour) // no heat pulse in the count below
	if p := st.PoolSpots[0]; distXZ(p[0], p[2], 4790, 4425) > 0.01 {
		t.Fatalf("the pool at %v, not where its carrier stood", p)
	}
	if carrier.HP != startingHP || other.HP != startingHP {
		t.Fatalf("a burn at the burst: carrier HP %d, other HP %d", carrier.HP, other.HP)
	}
	r.step(mythicPoolDelay - 100*time.Millisecond)
	if carrier.HP != startingHP || other.HP != startingHP {
		t.Fatalf("a burn within the first second: carrier HP %d, other HP %d", carrier.HP, other.HP)
	}
	r.step(100 * time.Millisecond)
	if lost := startingHP - carrier.HP; lost != 2200 {
		t.Errorf("carrier's first burn took %d, want 2200", lost)
	}
	if lost := startingHP - other.HP; lost != 1760 {
		t.Errorf("other player's first burn took %d, want 1760", lost)
	}
	// Each later burn checks a different position relative to the resolved center.
	positions := []struct {
		dx, dy, dz float32
		burns      bool
	}{{9.99, 0, 0, true}, {6, 0, 8, true}, {10.01, 0, 0, false}, {8, 0, 8, false}, {0, 4.01, 0, false}}
	for i, pos := range positions {
		tick := i + 2
		other.X, other.Y, other.Z = carrier.X+pos.dx, carrier.Y+pos.dy, carrier.Z+pos.dz
		other.HP = startingHP
		carrier.HP = startingHP // heal between burns to observe the whole lifetime
		r.step(1900 * time.Millisecond)
		if carrier.HP != startingHP {
			t.Fatalf("burn %d landed early", tick)
		}
		r.step(100 * time.Millisecond)
		if lost := startingHP - carrier.HP; lost != 2200 {
			t.Fatalf("burn %d took %d, want 2200", tick, lost)
		}
		want := 0
		if pos.burns {
			want = 1760
		}
		if lost := startingHP - other.HP; lost != want {
			t.Fatalf("burn %d at offset %+v took %d, want %d", tick, pos, lost, want)
		}
	}
	r.step(1900 * time.Millisecond)
	if st := r.state(t, inst); st.Pools != 1 {
		t.Fatalf("the pool went before 13 s: %+v", st)
	}
	r.step(100 * time.Millisecond)
	if st := r.state(t, inst); st.Pools != 0 {
		t.Fatalf("the pool outlived 13 s: %+v", st)
	}
	if carrier.HP != startingHP-2200 || other.HP != startingHP {
		t.Fatalf("unexpected extra burn: carrier HP %d, other HP %d", carrier.HP, other.HP)
	}
}

func TestMythicPoolSendsBoundaryToItsInstance(t *testing.T) {
	r := newMythic(t, 3)
	inst := r.enter(t, 0)
	f := r.w.dungeons.insts[inst].enc
	f.brandX, f.brandY, f.brandZ = 4884, -28.72, 4398 // on the east valve
	// A witness in another copy of the same arena must never see this marker.
	r.ps[2].World, r.ps[2].Instance = f.world, inst+1
	r.w.mythicBrandBurstLocked(r.w.dungeons.insts[inst], f, r.now)
	r.w.mythicPoolsStepLocked(f, r.now)
	pool := f.pools[0]
	if pool.x != f.brandX || pool.z != f.brandZ {
		t.Fatal("the pool was moved off the valve")
	}
	check := func(viewer int, want ...uint32) {
		t.Helper()
		var got []uint32
		for _, msg := range r.ss[viewer].Queue().PeekPending() {
			b := msg.Data()
			if len(b) < 2 || protocol.GameOpcode(binary.LittleEndian.Uint16(b)) != protocol.OpcodeCinderPool {
				continue
			}
			if len(b) < 11 || b[2] != 18 || binary.LittleEndian.Uint32(b[3:]) != inst {
				t.Fatalf("bad boundary header %x", b)
			}
			left := binary.LittleEndian.Uint32(b[7:])
			got = append(got, left)
			if left == 0 {
				if len(b) != 11 {
					t.Fatalf("bad clear %x", b)
				}
				continue
			}
			if len(b) != 27 {
				t.Fatalf("bad boundary size %d", len(b))
			}
			for i, value := range []float32{pool.x, pool.y, pool.z, 10} {
				if math.Float32frombits(binary.LittleEndian.Uint32(b[11+4*i:])) != value {
					t.Fatalf("boundary differs from the damage circle: %x", b)
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("viewer %d got %v, want %v", viewer, got, want)
		}
	}
	check(0, 13000)
	check(1)
	check(2)
	r.ps[1].World, r.ps[1].Instance = f.world, inst
	r.w.mythicPoolsStepLocked(f, r.now.Add(5*time.Second))
	check(0, 13000)
	check(1, 8000)
	r.ps[1].Instance = inst + 1
	r.w.mythicPoolsStepLocked(f, r.now.Add(6*time.Second))
	check(1, 8000, 0)
	r.w.mythicClearSpawnsLocked(f) // the wipe, victory and close path
	check(0, 13000, 0)
	check(2)
}

// A pool lies where its player stands as the timer ends, not where it was marked or stood a tick before: on a valve,
// at the landing and at the way out too. The player who steps out of it within its first second is not burned; one
// who stays is.
func TestMythicPoolWhereItsPlayerStands(t *testing.T) {
	for name, at := range map[string][3]float32{
		"the east valve": {4884, -28.72, 4398}, "the west valve": {4798, -29.09, 4398},
		"by the east valve": {4876.2, -28.6, 4390}, "the landing": {4867.64, -28.79, 4423.88},
		"the way out": {4852, -29.08, 4430}, "open ground": {4816, -28.64, 4370},
	} {
		t.Run(name, func(t *testing.T) {
			r := newMythic(t, 3)
			r.group(r.ps...)
			inst := r.enter(t, 0)
			r.enter(t, 1)
			in, p, stays := r.w.dungeons.insts[inst], r.ps[0], r.ps[1]
			f, boss := in.enc, r.boss(t, inst)
			p.X, p.Y, p.Z = 4830, -28.3, 4400 // marked here
			f.brandOn, f.brandImpact = p.ServerID, r.now.Add(mythicBrandWarn)
			burst := f.brandImpact
			r.w.mythicBrandStepLocked(in, f, boss, r.now)
			p.X, p.Y, p.Z = at[0]-1.5, at[1], at[2]
			r.w.mythicBrandStepLocked(in, f, boss, burst.Add(-100*time.Millisecond))
			if len(f.pools) != 0 {
				t.Fatal("a pool before its time")
			}
			p.X, p.Y, p.Z = at[0], at[1], at[2]
			stays.X, stays.Y, stays.Z = at[0], at[1], at[2]
			r.w.mythicBrandStepLocked(in, f, boss, burst)
			if len(f.pools) != 1 {
				t.Fatal("no pool at the burst")
			}
			if pl := f.pools[0]; pl.x != at[0] || pl.y != at[1] || pl.z != at[2] {
				t.Fatalf("its player at %v, the pool at (%.1f, %.1f, %.1f)", at, pl.x, pl.y, pl.z)
			}
			if c := r.w.NPCs[f.pools[0].npc]; c == nil || c.X != at[0] || c.Y != at[1] || c.Z != at[2] {
				t.Fatalf("its player at %v, the pool's body is not", at)
			}
			hp, stayed := p.HP, stays.HP
			r.w.mythicPoolsStepLocked(f, burst)
			r.w.mythicPoolsStepLocked(f, burst.Add(900*time.Millisecond))
			if p.HP != hp || stays.HP != stayed {
				t.Fatalf("burned within the first second: %d and %d lost", hp-p.HP, stayed-stays.HP)
			}
			p.X += mythicPoolRadius + 0.5
			r.w.mythicPoolsStepLocked(f, burst.Add(time.Second))
			if p.HP != hp || stays.HP >= stayed {
				t.Fatalf("a second on: the one who left lost %d, the one who stayed %d", hp-p.HP, stayed-stays.HP)
			}
		})
	}
}

// Impacts at least 10 s apart, heat pulses at least 3 s from them: after the second gate the brand's first impact
// (release + 16 s) and the breath's (+25) would be 9 s apart, so the breath waits a second (its impact at +26), and
// every heat pulse in a long fight keeps 3 s from every impact.
func TestMythicImpactsApart(t *testing.T) {
	r := newMythic(t, 3)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	r.enter(t, 2)
	boss := r.boss(t, inst)
	r.pull(boss, r.ps[0])
	r.toGate(t, inst, boss, 0)
	r.gateDone(t, inst, r.ps[1], r.ps[2])
	r.toGate(t, inst, boss, 1)
	r.gateDone(t, inst, r.ps[1], r.ps[2])
	var impacts, heats []time.Time
	lastBreath, lastBrand := time.Time{}, time.Time{}
	lastHeat := r.state(t, inst).NextHeat
	for i := 0; i < 3000; i++ { // five minutes
		for _, p := range r.ps {
			p.HP = p.MaxHP
		}
		r.step(100 * time.Millisecond)
		st := r.state(t, inst)
		if !st.BreathImpact.IsZero() && !st.BreathImpact.Equal(lastBreath) {
			lastBreath = st.BreathImpact
			impacts = append(impacts, lastBreath)
		}
		if !st.BrandImpact.IsZero() && !st.BrandImpact.Equal(lastBrand) {
			lastBrand = st.BrandImpact
			impacts = append(impacts, lastBrand)
		}
		if !st.NextHeat.Equal(lastHeat) && st.NextHeat.Sub(r.now) == mythicHeatEvery {
			heats = append(heats, r.now)
		}
		lastHeat = st.NextHeat
	}
	if len(impacts) < 15 || len(heats) < 10 {
		t.Fatalf("%d impacts and %d heat pulses in five minutes", len(impacts), len(heats))
	}
	for i, a := range impacts {
		for _, b := range impacts[i+1:] {
			if d := a.Sub(b).Abs(); d < mythicImpactGap {
				t.Fatalf("two impacts %v apart", d)
			}
		}
		for _, h := range heats {
			if d := a.Sub(h).Abs(); d < mythicHeatGap {
				t.Fatalf("a heat pulse %v from an impact", d)
			}
		}
	}
}

// Rising Heat ramps every 20 s, including through successive valve shields. The shield bonus lasts until both
// valves are open and the guard is down. Mercenaries take 70% of their ordinary amount before the shield bonus.
func TestMythicRisingHeat(t *testing.T) {
	const targetPulse = 30
	if at := targetPulse * mythicHeatEvery; at != 10*time.Minute {
		t.Fatalf("pulse %d scheduled at %v, want 10m", targetPulse, at)
	}
	if player, merc := MythicHeat(targetPulse - 1); player != 4500 || merc != 2555 {
		t.Fatalf("pulse %d: %d / %d, want 4500 / 2555", targetPulse, player, merc)
	}

	r := newMythic(t, 4)
	r.group(r.ps[:3]...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	r.enter(t, 2)
	if otherInst := r.enter(t, 3); otherInst == inst {
		t.Fatal("the solo player joined the raid's instance")
	}
	boss := r.boss(t, inst)
	tank, player, outsider := r.ps[0], r.ps[1], r.ps[3]
	r.w.mu.Lock()
	merc := r.w.spawnMercLocked(player, 1, MercKit{Name: "raid mercenary", Gear: Gear{MaxHP: 4_000}}, MercAssist, r.now).npc
	otherMerc := r.w.spawnMercLocked(outsider, 1, MercKit{Name: "solo mercenary"}, MercAssist, r.now).npc
	r.w.mu.Unlock()
	r.pull(boss, tank)

	due := r.now.Add(mythicHeatEvery)
	pulse := func(wantPlayer, wantMerc int) {
		t.Helper()
		if got := r.state(t, inst).NextHeat; !got.Equal(due) {
			t.Fatalf("next heat at %v, want %v", got, due)
		}
		r.step(due.Sub(r.now) - 100*time.Millisecond)
		playerHP, mercHP := player.HP, merc.HP
		r.step(100 * time.Millisecond)
		if gotPlayer, gotMerc := playerHP-player.HP, mercHP-merc.HP; gotPlayer != wantPlayer || gotMerc != wantMerc {
			t.Fatalf("heat at %v took %d / %d, want %d / %d", due, gotPlayer, gotMerc, wantPlayer, wantMerc)
		}
		if outsider.HP != outsider.MaxHP || otherMerc.HP != otherMerc.MaxHP {
			t.Fatal("Rising Heat hit the other instance")
		}
		for _, p := range r.ps {
			p.HP = p.MaxHP
		}
		merc.HP = merc.MaxHP
		due = due.Add(mythicHeatEvery)
	}

	pulse(1000, 105)
	pulse(1121, 189)
	r.toGate(t, inst, boss, 0)
	due = due.Add(mythicCallPause) // he was at his spawn: the opening is his call's second alone
	valves := r.state(t, inst).Valves
	pulse(2068, 455)
	r.killGuard(t, inst)
	r.turn(t, tank, valves[0])
	pulse(2270, 596)              // the ramp rises even after the guard dies and the first turn expires
	r.step(2 * time.Second)       // release between pulses so a timer restart would change the next due time
	r.turn(t, r.ps[2], valves[0]) // the tank's hands are still burned from the missed pair
	r.turn(t, player, valves[1])
	pulse(1483, 443) // the shield's multiplier ends and the ramp advances
	pulse(1603, 527)

	r.toGate(t, inst, boss, 1)
	due = due.Add(mythicCallPause)
	pulse(2873, 1018)
	r.step(2 * time.Second)
	r.turn(t, tank, valves[1])
	r.turn(t, player, valves[0])
	if s := r.state(t, inst); s.Phase != "gate" || !s.Latched {
		t.Fatalf("the valves should be open while the living guard holds the shield: %+v", s)
	}
	pulse(3075, 1160)
	pulse(3276, 1301)
	for steps := 9; steps < targetPulse-1; steps++ {
		player, merc := MythicHeat(steps)
		pulse(player*5/3, merc*5/3)
	}
	pulse(7500, 4258)
}

// shownHit fails unless the messages sent to player i since the last look hold one number of n on it and the line
// saying so, and no smaller one.
func (r *mythicRig) shownHit(t *testing.T, i, n int, line string) {
	t.Helper()
	me := r.ss[i].PlayerObjectID()
	var got []int64
	msgs := drain(r.ss[i])
	for _, m := range msgs {
		if opOfMsg(m) != protocol.OpcodeDamageIndication {
			continue
		}
		rd := &vims{b: m[2:]}
		rd.u32() // whose it is
		if amount := int64(rd.signed()); rd.u32() == me {
			got = append(got, amount)
		}
	}
	if !slices.Equal(got, []int64{int64(-n)}) {
		t.Errorf("numbers on the player %v, want one of %d", got, -n)
	}
	if want, ls := fmt.Sprintf(line, n), linesOf(msgs); !mythicHasLine(ls, want) {
		t.Errorf("no line %q in %q", want, ls)
	}
}

// Every one of his fires is shown whole, whatever hit points are left: a GM in #testmode at 1 HP reads the Rising
// Heat's and the aura's real figures and stands at 1 HP, and one out of it reads its killing hit's, dead at 0 HP.
func TestMythicFireShownInFull(t *testing.T) {
	r := newMythic(t, 2)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	boss := r.boss(t, inst)
	gm, mortal := r.ps[0], r.ps[1]
	if on, ok := r.w.ToggleGMTestMode(gm.ServerID); !on || !ok {
		t.Fatalf("test mode on: %v %v", on, ok)
	}
	clear := func() {
		for _, s := range r.ss {
			for len(drain(s)) > 0 {
			}
		}
	}
	r.pull(boss, gm)

	// the Rising Heat's first pulse: 1,000 on the GM at 1 HP, and on one with 600 left, whom it kills
	r.step(r.state(t, inst).NextHeat.Sub(r.now) - 100*time.Millisecond)
	gm.HP, mortal.HP = 1, 600
	clear()
	r.step(100 * time.Millisecond)
	r.shownHit(t, 0, 1000, mythicLineHeat)
	r.shownHit(t, 1, 1000, mythicLineHeat)
	if gm.HP != 1 || gm.respawnPending() {
		t.Fatalf("the GM in test mode: HP %d, respawn pending %v", gm.HP, gm.respawnPending())
	}
	if mortal.HP != 0 || !mortal.respawnPending() {
		t.Fatalf("the player killed: HP %d, respawn pending %v", mortal.HP, mortal.respawnPending())
	}

	// nothing more lands on, or is shown to, the dead
	clear()
	r.w.mu.Lock()
	r.w.mythicHurtPlayerLocked(boss, mortal, 1000, mythicLineHeat, r.now)
	r.w.mu.Unlock()
	if msgs := drain(r.ss[1]); mortal.HP != 0 || len(msgs) != 0 {
		t.Fatalf("a hit on the dead: HP %d, %d messages", mortal.HP, len(msgs))
	}

	// the fire around him while he shields: 500 on the GM at 1 HP
	gm.HP = gm.MaxHP
	r.toGate(t, inst, boss, 0)
	gm.X, gm.Y, gm.Z = boss.X+npcReach(boss)-0.1, boss.Y, boss.Z
	r.step(r.state(t, inst).NextAura.Sub(r.now) - 100*time.Millisecond)
	gm.HP = 1
	clear()
	r.step(100 * time.Millisecond)
	r.shownHit(t, 0, mythicAuraDamage, mythicLineAuraHit)
	if gm.HP != 1 || gm.respawnPending() {
		t.Fatalf("the GM in his fire: HP %d, respawn pending %v", gm.HP, gm.respawnPending())
	}
}

// A wipe puts the room back to staging: no living player on the island for 3 s, and the boss is home at full
// health, his gates closed again, the guard gone; the next pull starts over.
func TestMythicWipeResets(t *testing.T) {
	r := newMythic(t, 2)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	boss := r.boss(t, inst)
	r.pull(boss, r.ps[0])
	r.step(2 * mythicHeatEvery) // the first pull has already increased its heat
	r.toGate(t, inst, boss, 0)
	guard := r.state(t, inst).Guard
	boss.X += 10
	for _, p := range r.ps {
		p.HP = 0
	}
	r.step(mythicWipeGrace + 200*time.Millisecond)
	st := r.state(t, inst)
	if st.Phase != "staging" || st.Gates != 0 || st.Guard != 0 || boss.HP != boss.MaxHP || boss.X != boss.SpawnX ||
		boss.CurrentEnemy != 0 || len(boss.Threats) != 0 {
		t.Fatalf("not staged again: %+v, boss HP %d at %.1f (spawn %.1f), enemy %d", st, boss.HP, boss.X, boss.SpawnX, boss.CurrentEnemy)
	}
	if r.w.NPCs[guard] != nil {
		t.Fatal("the guard stayed")
	}
	for _, p := range r.ps {
		p.HP = p.MaxHP
	}
	r.pull(boss, r.ps[0])
	if st := r.state(t, inst); st.Phase != "active" {
		t.Fatalf("the next pull: %+v", st)
	}
	hp := r.ps[1].HP
	r.step(mythicHeatEvery)
	if got := hp - r.ps[1].HP; got != 1000 {
		t.Fatalf("first heat after wipe took %d, want 1000", got)
	}
}

// His death completes the instance once: the line once, the fight done, and nothing more of it.
func TestMythicCompletesOnce(t *testing.T) {
	r := newMythic(t, 2)
	r.group(r.ps...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	boss := r.boss(t, inst)
	r.pull(boss, r.ps[0])
	for gate := range mythicGates {
		r.toGate(t, inst, boss, gate)
		r.gateDone(t, inst, r.ps[0], r.ps[1])
	}
	r.hit(boss, boss.HP)
	if !boss.Dead {
		t.Fatalf("the last hit did not kill him: %d", boss.HP)
	}
	r.step(time.Minute)
	st := r.state(t, inst)
	if !st.Completed || st.Phase != "done" {
		t.Fatalf("not complete: %+v", st)
	}
	n := 0
	for _, l := range redLines(r.ss[1]) {
		if strings.Contains(l, "This instance is complete") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the completion told %d times", n)
	}
	if st.Gates != len(mythicGates) {
		t.Fatalf("fight completed before all gates released: %+v", st)
	}
}

// Keep both completed fights and active gates. A hold longer than the valve
// window leaves the remaining time and the injured Forgeguard as they were.
func TestMythicKeepRestart(t *testing.T) {
	for _, done := range []bool{false, true} {
		r := newMythic(t, 2)
		r.group(r.ps...)
		inst := r.enter(t, 0)
		r.enter(t, 1)
		boss := r.boss(t, inst)
		r.pull(boss, r.ps[0])
		r.toGate(t, inst, boss, 0)
		var guard *NPC
		if done {
			r.gateDone(t, inst, r.ps[0], r.ps[1])
			for gate := 1; gate < len(mythicGates); gate++ {
				r.toGate(t, inst, boss, gate)
				r.gateDone(t, inst, r.ps[0], r.ps[1])
			}
			r.hit(boss, boss.HP)
			r.step(time.Second)
		} else {
			st := r.state(t, inst)
			guard = r.w.NPCs[st.Guard]
			r.hit(guard, guard.HP/2)
			r.turn(t, r.ps[0], st.Valves[0])
		}
		k := roundTripKeptDungeons(t, r.w, r.now)
		if k == nil || len(k.Insts) != 1 || k.Insts[0].Done != done {
			t.Fatalf("kept: %+v", k)
		}
		for _, n := range k.Insts[0].NPCs {
			if n.Name == MythicGuardName || n.Name == MythicPoolName {
				t.Fatalf("the encounter's spawn %q was kept", n.Name)
			}
		}
		r2 := newMythic(t, 2)
		if guard != nil {
			r2.w.putNPCLocked(&NPC{ServerID: guard.ServerID, Name: "Different creature", HP: 1, MaxHP: 1})
		}
		ids, _ := r2.w.RestoreDungeons(k)
		for i, p := range r2.ps {
			rejoinKeptDungeon(t, r2.w, p, r.ps[i])
		}
		const pause = 30 * time.Second
		r2.now = r.now.Add(pause)
		r2.w.DungeonsResumed(r2.now)
		st, ok := r2.w.MythicStateOf(inst)
		if !ok {
			t.Fatal("no fight made again")
		}
		if done {
			if !st.Completed {
				t.Fatalf("the completion was lost: %+v", st)
			}
			continue
		}
		b2 := r2.w.NPCs[st.Boss]
		if st.Phase != "gate" || st.Completed || st.FirstValve != 0 || b2 == nil || b2.HP != boss.HP || b2.CurrentEnemy != r2.ps[0].ServerID {
			t.Fatalf("made again: %+v boss %+v", st, b2)
		}
		g2 := r2.w.NPCs[st.Guard]
		if g2 == nil || st.Guard == guard.ServerID || st.Guard != ids[guard.ServerID] || g2.HP != guard.HP || g2.MaxHP != guard.MaxHP {
			t.Fatalf("Forgeguard restored as %+v", g2)
		}
		if !st.NextHeat.Equal(r.state(t, inst).NextHeat.Add(pause)) || len(r2.w.dungeons.insts[inst].raidPull) != 2 {
			t.Fatal("heat clock or pull roster changed during the hold")
		}
		r2.turn(t, r2.ps[1], st.Valves[1])
		r2.killGuard(t, inst)
		r2.step(100 * time.Millisecond)
		if got := r2.state(t, inst); got.Phase != "active" || got.Gates != 1 {
			t.Fatalf("the next valve and the same guard did not release the gate: %+v", got)
		}
	}
}

func TestMythicLegacyKeepUsesSavedHP(t *testing.T) {
	r := newMythic(t, 1)
	inst := r.enter(t, 0)
	boss := r.boss(t, inst)
	boss.HP = mythicThreshold(boss, 0) - 123
	k := roundTripKeptDungeons(t, r.w, r.now)
	k.Captured = time.Time{}
	fresh := newMythic(t, 0)
	ids, _ := fresh.w.RestoreDungeons(k)
	fresh.w.DungeonsResumed(r.now)
	got := fresh.w.NPCs[ids[boss.ServerID]]
	if got.HP != boss.HP || fresh.state(t, inst).Gates != 1 {
		t.Fatalf("legacy HP %d, want %d with one gate passed", got.HP, boss.HP)
	}
}
