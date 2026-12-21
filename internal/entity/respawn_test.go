package entity

import (
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// deathFixture is one player in a session, two NPCs on its threat lists and a
// second player one of them also hates.
type deathFixture struct {
	w      *World
	sess   *session.Session
	p      *Player
	other  *Player
	killer *NPC
	bystd  *NPC
	t0     time.Time
}

func newDeathFixture(t *testing.T) *deathFixture {
	t.Helper()
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	sess := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 7), Port: 7000}, 1, 1, 1, 2, true)
	p := &Player{ServerID: 1001, Name: "Tester", Level: 1, HP: 1, MaxHP: 47, Power: 3, MaxPower: 41,
		Breath: 40, X: 100, Y: 10, Z: 100}
	w.Players[p.ServerID] = p
	sess.SetECSEntity(p)
	sess.SetCharacterInWorld(true)
	sess.SetPlayerObjectID(0x00AA0001)
	other := &Player{ServerID: 1002, Name: "Other", Level: 1, HP: 47, MaxHP: 47, X: 104, Y: 10, Z: 100}
	w.Players[other.ServerID] = other
	// The killer hits hard enough that one blow is death, and hates the
	// other player a little too.
	killer := &NPC{ServerID: 2001, Name: "Training Dummy Lv50", Level: 50, HP: 5000, MaxHP: 5000,
		OffMod: 400, WeaponDamage: 60, X: 102, Y: 10, Z: 100, CurrentEnemy: p.ServerID,
		Threats: map[EntityID]int64{p.ServerID: 500, other.ServerID: 100}}
	bystd := &NPC{ServerID: 2002, Name: "Crab", Level: 2, HP: 30, MaxHP: 30, X: 103, Y: 10, Z: 101,
		CurrentEnemy: p.ServerID, Threats: map[EntityID]int64{p.ServerID: 50}}
	w.NPCs[killer.ServerID] = killer
	w.NPCs[bystd.ServerID] = bystd
	return &deathFixture{w: w, sess: sess, p: p, other: other, killer: killer, bystd: bystd,
		t0: time.Unix(1_700_000_000, 0)}
}

// kill lands the killer's blows until the player is dead, the way the AI's
// pass does (npcAttackPlayer under the lock).
func (f *deathFixture) kill(t *testing.T) {
	t.Helper()
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	for i := 0; i < 20 && !f.p.IsDead(); i++ {
		f.w.npcAttackPlayer(f.killer, f.p.ServerID, f.t0)
	}
	if !f.p.IsDead() {
		t.Fatal("the killer never killed the player")
	}
}

// died counts the 0x005E queued for the player's client.
func (f *deathFixture) died() int {
	n := 0
	for _, m := range f.sess.Queue().PeekPending() {
		d := m.Data()
		if len(d) >= 2 && protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeCharacterDied {
			n++
		}
	}
	return n
}

// A death drops the dead player off every NPC's threat list, at once: the NPC
// that also hated someone else turns on them (the old AI pass, finding its
// enemy dead, forgot every threat it held), and the one that hated only the
// corpse stands down. The death is told once, whatever hits or drowning
// ticks the corpse would have taken after it.
func TestDeathDropsAggroAndIsToldOnce(t *testing.T) {
	f := newDeathFixture(t)
	f.kill(t)

	if got := f.died(); got != 1 {
		t.Fatalf("%d CharacterDied queued at the death, want 1", got)
	}
	if _, ok := f.killer.Threats[f.p.ServerID]; ok {
		t.Error("the killer still lists the corpse")
	}
	if f.killer.CurrentEnemy != f.other.ServerID {
		t.Errorf("killer's enemy %d, want the other player %d", f.killer.CurrentEnemy, f.other.ServerID)
	}
	if f.killer.Threats[f.other.ServerID] != 100 {
		t.Errorf("killer's threat on the other player %d, want 100 kept", f.killer.Threats[f.other.ServerID])
	}
	if f.bystd.CurrentEnemy != 0 || len(f.bystd.Threats) != 0 {
		t.Errorf("the crab still fights the corpse: enemy %d threats %v", f.bystd.CurrentEnemy, f.bystd.Threats)
	}

	// The AI's next pass turns the killer on the other player instead of
	// clearing it, and nobody hits the corpse.
	f.w.mu.Lock()
	f.w.TickCount = 30
	f.w.aiSystem(f.t0.Add(3 * time.Second))
	f.w.mu.Unlock()
	if f.killer.CurrentEnemy != f.other.ServerID {
		t.Errorf("after the AI pass the killer's enemy is %d, want %d", f.killer.CurrentEnemy, f.other.ServerID)
	}
	if f.p.HP != 0 {
		t.Errorf("the corpse has %d HP", f.p.HP)
	}

	// More blows and a drowning pass on the corpse: still one 0x005E.
	f.w.mu.Lock()
	f.w.npcAttackPlayer(f.killer, f.p.ServerID, f.t0.Add(4*time.Second))
	f.p.Animation = AnimSwimSlow
	f.p.Breath, f.p.DrowningCounter = 0, 54
	f.w.TickCount = 36
	f.w.breathSystem(f.t0.Add(5 * time.Second))
	f.w.mu.Unlock()
	if got := f.died(); got != 1 {
		t.Errorf("%d CharacterDied after more damage to the corpse, want 1", got)
	}
}

func TestRezVitalsUseEffectiveMaxima(t *testing.T) {
	p := &Player{MaxHP: 1000, Power: 125, MaxPower: 150}
	p.Mods.MaxHP, p.Mods.MaxPower = 254, -70
	p.setRezVitals()
	if p.HP != 250 || p.Power != 0 || !p.StatsDirty {
		t.Fatalf("modified maxima gave %d HP, %d power, dirty %v", p.HP, p.Power, p.StatsDirty)
	}
	tiny := &Player{MaxHP: 4, MaxPower: 0}
	tiny.setRezVitals()
	if tiny.HP != 1 || tiny.Power != 0 {
		t.Fatalf("small maxima gave %d HP and %d power", tiny.HP, tiny.Power)
	}
}

// The respawn comes PlayerRespawnDelay after the death, not a tick sooner,
// and only once: HP, power and breath full, the hook handed
// the player and its session after the lock is let go.
func TestPlayerRespawnsAfterTheDelay(t *testing.T) {
	f := newDeathFixture(t)
	var calls []*Player
	f.w.OnPlayerRespawn(func(sess *session.Session, p *Player) {
		if sess != f.sess {
			t.Errorf("hook given session %p, want the player's %p", sess, f.sess)
		}
		// the lock is free: the hook moves the player through locked methods
		if _, ok := f.w.PlayerSnapshot(p.ServerID); !ok {
			t.Error("snapshot under the hook failed")
		}
		calls = append(calls, p)
	})
	f.kill(t)

	f.w.Tick(f.t0.Add(PlayerRespawnDelay - 100*time.Millisecond))
	if len(calls) != 0 || f.p.HP != 0 || !f.p.respawnPending() {
		t.Fatalf("respawned early: calls %d, HP %d", len(calls), f.p.HP)
	}

	f.w.TickCount = 59 // coincide with the six-second regeneration tick
	f.p.Mods.MaxHP, f.p.Mods.MaxPower = 25, -10
	f.w.Tick(f.t0.Add(PlayerRespawnDelay))
	if len(calls) != 1 || calls[0] != f.p {
		t.Fatalf("hook calls %d at the delay, want 1 with the player", len(calls))
	}
	if f.p.HP != f.p.MaxHPNow() || f.p.Power != f.p.MaxPowerNow() {
		t.Errorf("respawned at %d/%d HP, %d/%d power, want both full", f.p.HP, f.p.MaxHPNow(), f.p.Power, f.p.MaxPowerNow())
	}
	if f.p.Breath != BreathFull || f.p.respawnPending() || f.p.IsDead() {
		t.Errorf("breath %d, pending %v, dead %v after the respawn", f.p.Breath, f.p.respawnPending(), f.p.IsDead())
	}

	f.w.TickCount = 119
	f.w.Tick(f.t0.Add(PlayerRespawnDelay + RegenInterval))
	if f.p.HP <= 9 || f.p.Power <= 0 {
		t.Error("normal regeneration did not resume on the next tick")
	}
	if len(calls) != 1 {
		t.Errorf("hook called %d times, want once", len(calls))
	}
}

// A corpse does not heal: out of combat long enough to regenerate, it still
// waits at 0 HP for the respawn (the old regen raised it to 1 HP and more,
// alive to the server and dead on its client's screen).
func TestCorpseDoesNotRegenerate(t *testing.T) {
	f := newDeathFixture(t)
	f.kill(t)
	f.p.LastCombatTime = f.t0.Add(-time.Minute)

	f.w.mu.Lock()
	f.w.TickCount = 60 // a regen tick, every 6 s (regen.go)
	f.w.regenSystem(f.t0.Add(12 * time.Second))
	f.w.mu.Unlock()
	if f.p.HP != 0 || f.p.Power != 3 {
		t.Errorf("corpse regenerated to %d HP, %d power", f.p.HP, f.p.Power)
	}

	// and a living player beside it does (the skip is the corpse's alone)
	f.other.HP = 10
	f.w.mu.Lock()
	f.w.TickCount = 120
	f.w.regenSystem(f.t0.Add(18 * time.Second))
	f.w.mu.Unlock()
	if f.other.HP <= 10 {
		t.Errorf("the living player did not regenerate: %d HP", f.other.HP)
	}
}

// A death leaves the live game's experience debt for its level (the wiki's
// unrezzed chart, which SOE's Corsten state bears out: five level 49 deaths,
// 30,689,845 owed), told to the client (0x00D9, the debt itself) and added to
// what was owed; below level 6 a death costs nothing. The chart's blanks are
// CLIENT's ExpCost (deathdebt.go): 51 and 53 between their neighbours, 60 the
// forum thread's own.
func TestADeathLeavesTheLiveGamesDebt(t *testing.T) {
	debtSent := func(s *session.Session) []uint32 {
		var out []uint32
		for _, m := range s.Queue().PeekPending() {
			d := m.Data()
			if len(d) >= 6 && protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeExpDebt {
				out = append(out, binary.LittleEndian.Uint32(d[2:]))
			}
		}
		return out
	}
	f := newDeathFixture(t)
	f.p.Level = 49
	f.kill(t)
	if f.p.Debt != 6137969 {
		t.Fatalf("a level 49 death owes %d, want the chart's 6137969", f.p.Debt)
	}
	if got := debtSent(f.sess); len(got) != 1 || got[0] != 6137969 {
		t.Fatalf("0x00D9 sent %v, want the debt", got)
	}
	f.w.mu.Lock()
	f.p.DiedAt, f.p.HP = time.Time{}, 1 // back up, and down again
	f.w.mu.Unlock()
	f.kill(t)
	if f.p.Debt != 2*6137969 {
		t.Fatalf("two deaths owe %d, want %d", f.p.Debt, 2*6137969)
	}
	if 5*DeathDebt(49) != 30689845 {
		t.Fatalf("five level 49 deaths are %d, not Corsten's 30689845", 5*DeathDebt(49))
	}

	low := newDeathFixture(t)
	low.p.Level = 5
	low.kill(t)
	if low.p.Debt != 0 || len(debtSent(low.sess)) != 0 {
		t.Fatalf("a level 5 death owes %d, sent %v; want nothing", low.p.Debt, debtSent(low.sess))
	}
	for _, l := range []int{51, 53} {
		if d := DeathDebt(l); d <= DeathDebt(l-1) || d >= DeathDebt(l+1) {
			t.Errorf("level %d's debt %d is not between %d and %d", l, d, DeathDebt(l-1), DeathDebt(l+1))
		}
	}
	if d := DeathDebt(60); d != 13_752_774 {
		t.Errorf("level 60's debt %d, the thread's 13,752,774 (xpcalc_test.go)", d)
	}
}

// Debt stops at MaxDebt (the owner, 2026-11-15: "lets cap debt at 69
// million"): a death of a character near the cap adds only what is left
// under it, and a rez's chance gives back no more than that death added.
func TestDeathDebtStopsAtTheCap(t *testing.T) {
	w := NewWorld()
	w.SessionManager = session.NewManager()
	p := &Player{ServerID: 9001, Name: "Debtor", Level: 60, HP: 100, MaxHP: 100, Debt: MaxDebt - 1000}
	w.Players[p.ServerID] = p
	now := time.Unix(1_800_000_000, 0)
	w.mu.Lock()
	w.playerDownLocked(nil, p, now, DeathDebt(60))
	w.mu.Unlock()
	if p.Debt != MaxDebt {
		t.Fatalf("debt %d after a death near the cap, want %d", p.Debt, MaxDebt)
	}
	if p.Rez.Debt != 1000 {
		t.Errorf("the rez chance holds %d, want the 1000 the death added", p.Rez.Debt)
	}
	p.HP, p.DiedAt = 100, time.Time{} // respawned
	w.mu.Lock()
	w.playerDownLocked(nil, p, now.Add(time.Minute), DeathDebt(60))
	w.mu.Unlock()
	if p.Debt != MaxDebt || p.Rez.Debt != 0 {
		t.Errorf("a death at the cap: debt %d (want %d), rez %d (want 0)", p.Debt, MaxDebt, p.Rez.Debt)
	}
	if !w.SetDebt(p.ServerID, MaxDebt*2) || p.Debt != MaxDebt {
		t.Errorf("#debt above the cap: %d, want %d", p.Debt, MaxDebt)
	}
}
