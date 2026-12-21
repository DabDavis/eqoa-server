package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/cutscene"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

func icetombRallyFixture(t *testing.T, n int) (*dungeonsRig, *dungeonInst, *NPC) {
	t.Helper()
	r, in, b := icetombRaidRig(t, n)
	w := r.w
	g := w.groups[r.ps[0].GroupID]
	g.flagged, g.rules.loot = true, LootNeedGreed
	for i, p := range r.ps {
		in.markStood(p.CharServerID)
		w.PlaceRespawn(p.ServerID, b.X, b.Y, b.Z, 20)
		r.ss[i].AcceptCutscenes()
		r.ss[i].AcceptIcetombFinale()
		drain(r.ss[i])
	}
	b.CurrentEnemy = r.ps[0].ServerID
	w.stepIcetombLocked(in, r.now)
	in.icetomb.raid.stage = icetombFinal
	return r, in, b
}

func icetombFilms(s *session.Session) int {
	n := 0
	for _, m := range drain(s) {
		if len(m) > 2 && opOfMsg(m) == protocol.OpcodeCutscene && m[2] == protocol.IcetombFinale {
			n++
		}
	}
	return n
}

func TestIcetombFinaleFullRally(t *testing.T) {
	r, in, b := icetombRallyFixture(t, heroicRaidCap)
	w := r.w
	w.dungeons.defs[in.def].Intro = &cutscene.Scene{}
	var credits []KillCredit
	w.OnKill(func(k KillCredit) { credits = append(credits, k) })
	// No hate list during the Queen sequence. Six die. Three are already
	// released to bind, three still have an active death screen at victory.
	b.CurrentEnemy = 0
	b.Threats = nil
	for i := 1; i <= 6; i++ {
		p := r.ps[i]
		p.X += KillShareRange + 20
		w.playerDiedLocked(r.ss[i], p, r.now)
		if i <= 3 {
			w.riseLocked(p)
			w.PlaceRespawn(p.ServerID, 5000, 50, 5000, 0)
		}
	}
	for i := 7; i < 10; i++ {
		r.ps[i].Z += KillShareRange + 50
	}
	debts := map[uint32]int{}
	for _, p := range r.ps {
		debts[p.CharServerID] = p.Debt
	}
	q := in.icetomb.raid.queen
	if q == 0 || w.NPCs[q] == nil {
		t.Fatal("missing Queen fixture")
	}
	b.HP = 0
	w.killNPC(b)
	d := b.DeathTime
	w.awardNPCKillLocked(r.ss[0], r.ps[0], b)
	if w.NPCs[q] != nil || in.scenery["the red queen"] != 0 || in.icetomb.raid.queen != 0 || w.NPCs[b.ServerID] != b {
		t.Fatal("victory scenery cleanup was late or removed the King")
	}
	w.awardNPCKillLocked(r.ss[0], r.ps[0], b)
	w.stepIcetombLocked(in, d)
	if len(credits) != 1 || credits[0].Raid == nil {
		t.Fatalf("credits %+v", credits)
	}
	k := credits[0]
	if len(k.Raid.Seats) != 10 || len(k.Players) != 10 || len(in.intro.Viewers) != 0 {
		t.Fatalf("seats=%d players=%d intros=%d", len(k.Raid.Seats), len(k.Players), len(in.intro.Viewers))
	}
	seats := map[uint32]int{}
	for _, s := range k.Raid.Seats {
		seats[s.ServerID]++
	}
	if n := len(w.gates.due); n != 6 {
		t.Fatalf("got %d returns, want 6", n)
	}
	// The same callbacks as the tick, with just transport and dump I/O replaced.
	rises := 0
	w.OnPlayerRespawn(func(s *session.Session, p *Player) {
		at, face, ok := w.TakeIcetombRespawn(p.ServerID)
		if !ok || at.World != 20 {
			t.Fatal("ordinary bind won over victory return")
		}
		w.PlaceFacing(p.ServerID, at.X, at.Y, at.Z, at.World, face)
		rises++
	})
	w.runRespawns(w.playerRespawnSystem(d))
	if rises != 3 || len(w.playerRespawnSystem(d.Add(PlayerRespawnDelay))) != 0 {
		t.Fatal("missing or duplicate respawn")
	}
	trips, _ := w.takeTravelsLocked()
	deliverTravels(trips, func(tr GateTravel) {
		p := tr.P
		_, changed, ok := w.PlaceRespawn(p.ServerID, tr.To.X, tr.To.Y, tr.To.Z, tr.To.World)
		if !ok {
			t.Fatal("placement refused")
		}
		if changed {
			tr.Sess.HoldStateChannels(time.Minute)
		}
		w.FinishRaidEntry(p.ServerID, tr.RaidEntry)
	})
	w.stepIcetombLocked(in, d.Add(2*time.Second))
	for i, p := range r.ps {
		if seats[p.CharServerID] != 1 || p.Instance != in.id || p.World != 20 || p.X != b.X || p.Y != b.Y || p.Z != b.Z || p.Debt != debts[p.CharServerID] || p.IsDead() || p.respawnPending() {
			t.Fatalf("wrong seat/landing/vitals for %d: seats=%d instance=%d world=%d", i, seats[p.CharServerID], p.Instance, p.World)
		}
		if i >= 1 && i <= 6 && (p.HP != p.MaxHPNow() || p.Power != p.MaxPowerNow()) {
			t.Fatal("abnormal return vitals")
		}
		if n := icetombFilms(r.ss[i]); n != 0 {
			t.Fatal("film started during zone load")
		}
		r.ss[i].ReleaseStateChannels()
		r.ss[i].ConsumeWorldLoadPending()
	}
	start := d.Add(3 * time.Second)
	w.stepIcetombLocked(in, start)
	w.stepIcetombLocked(in, start.Add(time.Second))
	for i, s := range r.ss {
		if n := icetombFilms(s); n != 1 {
			t.Fatalf("player %d got %d films", i, n)
		}
	}
	release := start.Add(IcetombFinaleDuration)
	if !k.LootPending(release.Add(-time.Nanosecond)) || k.LootPending(release) || !in.icetomb.finaleUntil.Equal(release) {
		t.Fatal("loot not aligned with actual start")
	}
	if w.raidCloseStepLocked(in, release.Add(-time.Millisecond)) || !in.closeAt.IsZero() {
		t.Fatal("closed while film active")
	}
	if w.raidCloseStepLocked(in, release) || !in.closeAt.Equal(release.Add(RaidCloseAfter)) {
		t.Fatal("normal close timer did not resume")
	}
}

func TestIcetombFinaleTimeoutAndExclusions(t *testing.T) {
	r, in, b := icetombRallyFixture(t, 7)
	w := r.w
	var k KillCredit
	w.OnKill(func(c KillCredit) { k = c })
	r.ps[1].X += 100
	r.ps[2].Instance++
	r.ps[3].raidVisit = in.id
	r.ps[4].Fallen = true
	if in.removed == nil {
		in.removed = map[uint32]time.Time{}
	}
	in.removed[r.ps[5].CharServerID] = r.now
	w.PlaceRespawn(r.ps[6].ServerID, 5010, 51, 5020, 0) // no death in this pull
	w.killNPC(b)
	w.awardNPCKillLocked(r.ss[0], r.ps[0], b)
	if len(w.gates.due) != 1 || w.gates.due[0].P != r.ps[1] {
		t.Fatalf("should only move the distant fighter, got %d trips", len(w.gates.due))
	}
	if k.Raid == nil || len(k.Raid.Seats) != 2 {
		t.Fatalf("unexpected seats: %+v", k.Raid)
	}
	due := b.DeathTime.Add(icetombArrivalLimit)
	w.stepIcetombLocked(in, due)
	if icetombFilms(r.ss[0]) != 1 || k.LootPending(due.Add(IcetombFinaleDuration)) {
		t.Fatal("one stuck load blocked the other viewers or loot")
	}
	for i := 2; i < 7; i++ {
		if icetombFilms(r.ss[i]) != 0 {
			t.Fatalf("ineligible character %d shown film", i)
		}
	}
}

func TestIcetombFinaleWipeForgetsDeaths(t *testing.T) {
	r, in, b := icetombRallyFixture(t, 2)
	w := r.w
	p := r.ps[1]
	w.playerDiedLocked(r.ss[1], p, r.now)
	w.riseLocked(p)
	w.PlaceRespawn(p.ServerID, 5000, 40, 5000, 0)
	w.icetombResetRaidLocked(in, b)
	if w.NPCs[in.icetomb.raid.queen] == nil || len(in.icetomb.casualties) > 0 || in.icetomb.rally != nil {
		t.Fatal("wipe did not keep the Queen or clear old deaths")
	}
	b.CurrentEnemy = r.ps[0].ServerID
	w.stepIcetombLocked(in, r.now)
	in.icetomb.raid.stage = icetombFinal
	w.killNPC(b)
	w.awardNPCKillLocked(r.ss[0], r.ps[0], b)
	if p.Instance != 0 || icetombFilms(r.ss[1]) != 0 {
		t.Fatal("stale death summoned player into a new pull")
	}
}

func TestIcetombFinaleMidBind(t *testing.T) {
	r, in, b := icetombRallyFixture(t, 3)
	w := r.w
	var k KillCredit
	w.OnKill(func(c KillCredit) { k = c })
	for i := 1; i <= 2; i++ {
		p := r.ps[i]
		w.playerDiedLocked(r.ss[i], p, r.now)
		w.riseLocked(p)
		w.PlaceRespawn(p.ServerID, 5000, 40, 5000, 0)
		r.ss[i].HoldStateChannels(time.Minute)
	}
	w.killNPC(b)
	w.awardNPCKillLocked(r.ss[0], r.ps[0], b)
	d := b.DeathTime
	w.stepIcetombLocked(in, d.Add(time.Second))
	if len(w.gates.due) != 0 || len(k.Raid.Seats) != 3 || icetombFilms(r.ss[0]) != 0 {
		t.Fatal("overlapping travel, early film or lost seats")
	}
	// One returns, one remains stuck. The second never blocks the first.
	r.ss[1].ReleaseStateChannels()
	r.ss[1].ConsumeWorldLoadPending()
	w.stepIcetombLocked(in, d.Add(2*time.Second))
	w.stepIcetombLocked(in, d.Add(3*time.Second))
	trips, _ := w.takeTravelsLocked()
	if len(trips) != 1 || trips[0].P != r.ps[1] {
		t.Fatal("did not return once after load")
	}
	tr := trips[0]
	w.PlaceRespawn(tr.P.ServerID, tr.To.X, tr.To.Y, tr.To.Z, 20)
	w.FinishRaidEntry(tr.P.ServerID, tr.RaidEntry)
	w.stepIcetombLocked(in, d.Add(icetombArrivalLimit))
	if icetombFilms(r.ss[0]) != 1 || icetombFilms(r.ss[1]) != 1 || icetombFilms(r.ss[2]) != 0 {
		t.Fatal("wrong viewers after travel timeout")
	}
	if k.LootPending(d.Add(icetombArrivalLimit + IcetombFinaleDuration)) {
		t.Fatal("stalled player blocked loot")
	}
}

func TestIcetombFinaleQueenOnlyInWinningCopy(t *testing.T) {
	r := newDungeons(t, 2)
	w := r.w
	d := fullNamedKingRecipe(t)
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	for _, s := range r.ss {
		s.SetServerWorlds([]uint8{20})
		if why, ok := w.DungeonEnterVia(s, d.Key, d.Via, r.now); !ok {
			t.Fatal(why)
		}
	}
	r.land()
	a, other := w.dungeons.insts[r.ps[0].Instance], w.dungeons.insts[r.ps[1].Instance]
	queen, untouched := a.scenery["the red queen"], other.scenery["the red queen"]
	if a == other || queen == untouched || w.NPCs[queen] == nil || w.NPCs[untouched] == nil {
		t.Fatal("two copies required")
	}
	b := w.NPCs[a.icetomb.boss]
	w.PlaceRespawn(r.ps[0].ServerID, b.X, b.Y, b.Z, 20)
	b.CurrentEnemy = r.ps[0].ServerID
	w.stepIcetombLocked(a, r.now)
	a.icetomb.raid.stage = icetombFinal
	w.killNPC(b)
	w.awardNPCKillLocked(r.ss[0], r.ps[0], b)
	// No viewer negotiated a film. Check before any encounter tick.
	if w.NPCs[queen] != nil || a.scenery["the red queen"] != 0 || w.NPCs[b.ServerID] != b || !b.IcetombVictory() {
		t.Fatal("late removal or missing loot corpse")
	}
	for i := 0; i < 10; i++ {
		w.stepIcetombLocked(a, b.DeathTime.Add(time.Duration(i)*time.Second))
	}
	if w.NPCs[queen] != nil || w.NPCs[untouched] == nil || other.scenery["the red queen"] != untouched {
		t.Fatal("Queen returned or other copy lost her")
	}
}
