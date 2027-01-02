package entity

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A creature out of a fight (npcregen.go): its own clock, its first heal 10 s
// after its fight, then one every 6 s until whole; anything of a fight stops
// it and starts the clock again.

// regenStep is one of the world's 100 ms ticks, the regeneration's turn of
// it alone.
func (f *aggroFix) regenStep() {
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	f.now = f.now.Add(100 * time.Millisecond)
	f.w.TickCount++
	f.w.npcRegenSystem(f.now)
}

// regenFor runs regenStep for d and reports when (from the start) n's hit
// points rose, and to what.
func (f *aggroFix) regenFor(n *NPC, d time.Duration) (at []time.Duration, hp []int) {
	start, was := f.now, n.HP
	for f.now.Sub(start) < d {
		f.regenStep()
		if n.HP != was {
			if n.HP > was {
				at, hp = append(at, f.now.Sub(start)), append(hp, n.HP)
			}
			was = n.HP
		}
	}
	return at, hp
}

// endFight takes a creature out of the fight it was in, as its fight's end
// does (its enemy dead or gone: systems.go).
func (f *aggroFix) endFight(n *NPC) {
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	n.Threats, n.CurrentEnemy = nil, 0
}

// inFight puts n in a fight with the player.
func (f *aggroFix) inFight(n *NPC) {
	f.hit(n, 5)
}

// onTime reports at is when d is due, a tick late at most.
func onTime(at, d time.Duration) bool {
	return at >= d && at <= d+100*time.Millisecond
}

// Its first heal 10 s after its fight, then every 6 s, 20% of its maximum
// (rounded up) each, until whole and not after: from several starts and
// uneven maximums, under the seed rows' regen_pct (20) and with no rows.
func TestACreatureHealsTenSecondsAfterItsFightThenEverySix(t *testing.T) {
	for _, seed := range []bool{true, false} {
		for _, c := range []struct{ hp, max int }{
			{1, 1000}, {1, 997}, {500, 1000}, {999, 1000}, {1, 7}, {1, 5}, {3333, 123457},
		} {
			t.Run(fmt.Sprintf("seed=%v/%d of %d", seed, c.hp, c.max), func(t *testing.T) {
				f := newAggroFix(t, 10)
				if seed {
					f.w.balance = SeedBalance()
				}
				n := f.npc(100, "Black Bear", 20, bearBody, 1100, 1000)
				n.HP, n.MaxHP = c.hp, c.max
				f.inFight(n)
				if at, _ := f.regenFor(n, 30*time.Second); len(at) != 0 {
					t.Fatalf("healed in its fight at %v", at)
				}
				f.endFight(n)
				at, hp := f.regenFor(n, 90*time.Second)
				step := npcCalmHeal(c.max, 20)
				want := c.hp
				for i := range at {
					want = min(want+step, c.max)
					if due := npcCalmFirst + time.Duration(i)*npcCalmEvery; !onTime(at[i], due) || hp[i] != want {
						t.Fatalf("heal %d at %v to %d, want at %v to %d (all %v %v)", i+1, at[i], hp[i], due, want, at, hp)
					}
				}
				if want != c.max || n.HP != c.max {
					t.Fatalf("stopped at %d of %d (heals %v %v)", n.HP, c.max, at, hp)
				}
			})
		}
	}
	// from nothing to whole: the five heals of the rule, the last at 34 s
	f := newAggroFix(t, 10)
	f.w.balance = SeedBalance()
	n := f.npc(100, "Black Bear", 20, bearBody, 1100, 1000)
	n.HP, n.MaxHP = 1, 997
	at, _ := f.regenFor(n, 60*time.Second)
	if len(at) != 5 || !onTime(at[4], 34*time.Second) {
		t.Errorf("from 1 of 997: heals at %v, want 10, 16, 22, 28 and 34 s", at)
	}
}

// The rate is the level's regen_pct (balancelevel), on the new clock.
func TestTheHealIsTheLevelsRegenPct(t *testing.T) {
	f := newAggroFix(t, 10)
	f.w.balance = NewBalance([]database.BalanceLevel{{Level: 1, HPPct: 100, DamagePct: 100, ConPct: 100, PetHPPct: 100,
		PetDamagePct: 100, RegenPct: 10}}, nil)
	n := f.npc(100, "Black Bear", 20, bearBody, 1100, 1000)
	n.HP, n.MaxHP = 100, 1000
	at, hp := f.regenFor(n, 23*time.Second)
	if len(at) != 3 || hp[0] != 200 || hp[2] != 400 || !onTime(at[0], 10*time.Second) || !onTime(at[2], 22*time.Second) {
		t.Errorf("at 10%%: heals %v to %v, want 200, 300, 400 at 10, 16, 22 s", at, hp)
	}
}

// Each thing of a fight (hate, an enemy, a chase, damage over time, a hit
// that made no hate) holds its healing off while it lasts, before its first
// heal and partway through its healing, and the whole 10 s start again once
// it is gone; what it healed it keeps.
func TestAnythingOfAFightStopsTheHealingAndResetsTheClock(t *testing.T) {
	type thing struct {
		name      string
		on, off   func(f *aggroFix, n *NPC)
		momentary bool // a hit: on and gone at once
	}
	things := []thing{
		{name: "hate", on: func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			n.Threats = map[EntityID]int64{f.p.ServerID: 3}
			f.w.mu.Unlock()
		}, off: func(f *aggroFix, n *NPC) { f.endFight(n) }},
		{name: "an enemy", on: func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			n.CurrentEnemy = f.p.ServerID
			f.w.wakeNPCLocked(n)
			f.w.mu.Unlock()
		}, off: func(f *aggroFix, n *NPC) { f.endFight(n) }},
		{name: "a chase", on: func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			n.chase = chaseState{on: true, fromX: n.X, fromZ: n.Z}
			f.w.mu.Unlock()
		}, off: func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			n.chase.on, n.chase.returning = false, true // on its way home: out of the fight
			f.w.mu.Unlock()
		}},
		{name: "a damage over time", on: func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			n.Effects = append(n.Effects, &ActiveEffect{SpellID: 9, Name: "a burn", HPTick: -1, NextTick: f.now.Add(time.Hour),
				Until: f.now.Add(time.Hour), Caster: f.p.ServerID})
			f.w.mu.Unlock()
		}, off: func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			n.Effects[0].Until = f.now // worn off
			f.w.mu.Unlock()
		}},
		{name: "a hit that made no hate", momentary: true, on: func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			took := f.w.npcTakesLocked(n, 1, f.now)
			n.HP -= took
			f.w.mu.Unlock()
		}},
	}
	for _, th := range things {
		for _, mid := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/partway=%v", th.name, mid), func(t *testing.T) {
				f := newAggroFix(t, 10)
				f.w.balance = SeedBalance()
				n := f.npc(100, "Black Bear", 20, bearBody, 1100, 1000)
				n.HP, n.MaxHP = 100, 10000
				f.inFight(n)
				f.endFight(n)
				wait := 5 * time.Second // before the first heal
				if mid {
					wait = 19 * time.Second // after two heals (10, 16 s)
				}
				at, _ := f.regenFor(n, wait)
				if mid && len(at) != 2 || !mid && len(at) != 0 {
					t.Fatalf("before: heals at %v", at)
				}
				th.on(f, n)
				kept := n.HP
				if !th.momentary {
					if at, _ := f.regenFor(n, 30*time.Second); len(at) != 0 {
						t.Fatalf("healed while it lasted, at %v", at)
					}
					th.off(f, n)
				}
				if n.HP != kept {
					t.Fatalf("HP %d after it, want %d kept", n.HP, kept)
				}
				at, hp := f.regenFor(n, 17*time.Second)
				if len(at) != 2 || !onTime(at[0], npcCalmFirst) || !onTime(at[1], npcCalmFirst+npcCalmEvery) || hp[0] != kept+2000 {
					t.Fatalf("after it: heals at %v to %v, want at 10 s (from %d by 2000) and 16 s", at, hp, kept)
				}
			})
		}
	}
}

// How its fight ended is nothing to its clock: its enemy dead, gone (a log
// out, an evacuation's port away), the chase lost past its leash with somebody
// still at it (it heals on its way home; with nobody it is whole at once:
// giveUpLocked), or a fight ended in place.
func TestEveryEndOfAFightStartsTheSameClock(t *testing.T) {
	ends := map[string]func(f *aggroFix, n *NPC){
		"its enemy died": func(f *aggroFix, n *NPC) {
			f.p.HP = 0
			f.w.mu.Lock()
			f.w.aiSystem(f.now)
			f.w.mu.Unlock()
		},
		"its enemy left": func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			f.w.dropAggroLocked(f.p.ServerID)
			f.w.aiSystem(f.now)
			f.w.mu.Unlock()
		},
		"its enemy was taken away": func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			delete(f.w.Players, f.p.ServerID)
			f.w.aiSystem(f.now)
			f.w.mu.Unlock()
		},
		"it gave up the chase": func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			n.chase = chaseState{on: true, fromX: 1100, fromZ: 1000}
			n.X = 1250
			f.p.X, f.p.Z = 1252, 1000 // at it still
			f.w.giveUpLocked(n)
			f.w.mu.Unlock()
			if !n.chase.returning {
				t.Fatal("not on its way home")
			}
		},
		"its enemy died mid-chase: home": func(f *aggroFix, n *NPC) {
			f.w.mu.Lock()
			n.chase = chaseState{on: true, fromX: 1100, fromZ: 1000}
			n.X = 1120
			f.p.HP = 0
			f.w.aiSystem(f.now) // its enemy dropped
			f.w.aiSystem(f.now) // and home
			f.w.mu.Unlock()
			if !n.chase.returning {
				t.Fatal("not on its way home")
			}
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			f := newAggroFix(t, 10)
			f.w.balance = SeedBalance()
			n := f.npc(100, "Black Bear", 20, bearBody, 1100, 1000)
			n.HP, n.MaxHP = 100, 1000
			f.inFight(n)
			f.regenFor(n, 3*time.Second)
			end(f, n)
			if n.CurrentEnemy != 0 || len(n.Threats) != 0 || n.chase.on {
				t.Fatalf("still in its fight: enemy %d, threats %v, chase %v", n.CurrentEnemy, n.Threats, n.chase.on)
			}
			at, hp := f.regenFor(n, 11*time.Second)
			if len(at) != 1 || !onTime(at[0], npcCalmFirst) || hp[0] != 300 {
				t.Fatalf("heals at %v to %v, want one at 10 s to 300", at, hp)
			}
		})
	}
}

// Killed during its clock, and back: no clock carried into its next life.
func TestACreaturesClockDiesWithIt(t *testing.T) {
	f := newAggroFix(t, 10)
	f.w.balance = SeedBalance()
	n := f.npc(100, "Black Bear", 20, bearBody, 1100, 1000)
	n.HP, n.MaxHP = 100, 1000
	f.regenFor(n, 5*time.Second)
	if n.regenAt.IsZero() {
		t.Fatal("no clock running 5 s out of its fight")
	}
	f.w.mu.Lock()
	n.HP = 0
	f.w.killNPC(n)
	f.w.mu.Unlock()
	if !n.regenAt.IsZero() || n.healing {
		t.Fatalf("a corpse keeps its clock: %v, healing %v", n.regenAt, n.healing)
	}
	if at, _ := f.regenFor(n, 20*time.Second); len(at) != 0 || n.HP != 0 {
		t.Fatalf("a corpse healed: %v, HP %d", at, n.HP)
	}
	f.w.mu.Lock()
	f.w.respawnNPCLocked(n)
	f.w.mu.Unlock()
	if !n.regenAt.IsZero() || n.HP != n.MaxHP {
		t.Fatalf("back: clock %v, HP %d of %d", n.regenAt, n.HP, n.MaxHP)
	}
	// hurt in its new life with no fight: the full 10 s from then
	f.w.mu.Lock()
	n.HP -= f.w.npcTakesLocked(n, 900, f.now)
	f.w.mu.Unlock()
	at, _ := f.regenFor(n, 11*time.Second)
	if len(at) != 1 || !onTime(at[0], npcCalmFirst) {
		t.Fatalf("its new life's first heal at %v, want 10 s", at)
	}
}

// A restart that keeps the creatures (keepnpc.go) carries no clock: one 9 s
// out of its fight before it waits its whole 10 s again after it, never an
// early heal.
func TestARestartNeverHealsEarly(t *testing.T) {
	db := keepNPCDB(t)
	w := keepNPCProcess(t, db)
	w.SetBalance(SeedBalance())
	now := time.Unix(1_800_000_000, 0)
	w.mu.Lock()
	wolf := w.NPCs[keepBoss]
	wolf.HP = wolf.MaxHP / 10
	w.wakeNPCLocked(wolf)
	for i := 0; i < 90; i++ { // 9 s out of its fight
		now = now.Add(100 * time.Millisecond)
		w.TickCount++
		w.npcRegenSystem(now)
	}
	if wolf.regenAt.IsZero() || wolf.HP != wolf.MaxHP/10 {
		t.Fatalf("before the restart: clock %v, HP %d", wolf.regenAt, wolf.HP)
	}
	w.mu.Unlock()
	kept := keepFile(t, keptOf(w.KeepNPCs(), keepBoss))

	w2 := keepNPCProcess(t, db)
	w2.SetBalance(SeedBalance())
	w2.RestoreNPCs(kept)
	w2.mu.Lock()
	defer w2.mu.Unlock()
	back := w2.NPCs[keepBoss]
	start, hp := back.HP, back.HP
	if hp >= back.MaxHP || !back.regenAt.IsZero() {
		t.Fatalf("restored: HP %d of %d, clock %v", hp, back.MaxHP, back.regenAt)
	}
	from := now
	for i := 0; i < 120; i++ {
		now = now.Add(100 * time.Millisecond)
		w2.TickCount++
		w2.npcRegenSystem(now)
		if back.HP != hp {
			if d := now.Sub(from); d < npcCalmFirst {
				t.Fatalf("healed %v after the restart (from %d to %d)", d, start, back.HP)
			}
			return
		}
	}
	t.Fatalf("no heal in 12 s after the restart: HP %d", back.HP)
}

// What heals as before or not here: a pet (summoned or charmed) on the
// shared tick as a player, a dummy, a corpse, a scene's held actor, one
// barred from healing, a siege's piece; a template's fight_regen in its fight
// on the shared tick; a charmed creature let go is a creature again.
func TestTheExceptionsAreAsBefore(t *testing.T) {
	f := newAggroFix(t, 10)
	f.w.balance = SeedBalance()
	pet := f.npc(100, "Iron Golem", 20, bearBody, 1100, 1000)
	pet.HP, pet.MaxHP, pet.Owner = 10, 1000, f.p.ServerID
	dummy := f.npc(101, "Training Dummy Lv20", 20, bearBody, 1110, 1000)
	dummy.HP, dummy.MaxHP, dummy.Dummy = 10, 1000, TrainingDummy
	corpse := f.npc(102, "Black Bear", 20, bearBody, 1120, 1000)
	corpse.HP, corpse.MaxHP, corpse.Dead = 0, 1000, true
	scene := f.npc(103, "a held actor", 20, bearBody, 1130, 1000)
	scene.HP, scene.MaxHP, scene.sceneDown = 1, 1000, true
	barred := f.npc(104, "Metal Moogie", 20, bearBody, 1140, 1000)
	barred.HP, barred.MaxHP, barred.noHeal = 10, 1000, true
	siege := f.npc(105, "a gate", 20, bearBody, 1150, 1000)
	siege.HP, siege.MaxHP, siege.siege = 10, 1000, &npcSiege{}
	boss := f.npc(106, "a regenerating boss", 20, bearBody, 1160, 1000)
	boss.HP, boss.MaxHP = 100, 1000
	boss.tmpl = &ClassTemplate{}
	boss.tmpl.FightRegen = 7
	f.inFight(boss)
	charmed := f.npc(107, "Black Bear", 20, bearBody, 1170, 1000)
	charmed.HP, charmed.MaxHP, charmed.Owner, charmed.Charm = 500, 2000, f.p.ServerID, &charmHold{}

	f.regenFor(pet, 18*time.Second+50*time.Millisecond) // three shared ticks (6, 12, 18 s)
	if pet.HP != 70 || charmed.HP != 620 {
		t.Errorf("pets: %d and %d, want 70 and 620 (a 50 a shared tick)", pet.HP, charmed.HP)
	}
	if dummy.HP != 10 || corpse.HP != 0 || scene.HP != 1 || barred.HP != 10 || siege.HP != 10 {
		t.Errorf("healed here: dummy %d, corpse %d, scene %d, barred %d, siege %d", dummy.HP, corpse.HP, scene.HP, barred.HP, siege.HP)
	}
	if boss.HP != 121 {
		t.Errorf("fight_regen 7 a shared tick, three ticks in its fight: HP %d, want 121", boss.HP)
	}

	// a scene's actor let go waits its whole 10 s
	f.w.mu.Lock()
	scene.sceneDown = false
	f.w.mu.Unlock()
	at, _ := f.regenFor(scene, 11*time.Second)
	if len(at) != 1 || !onTime(at[0], npcCalmFirst) {
		t.Errorf("a scene's actor let go: heals at %v, want 10 s", at)
	}

	// the charmed creature let go: the creature's rule from then
	f.w.mu.Lock()
	f.w.unCharmLocked(charmed)
	charmed.Threats, charmed.CurrentEnemy = nil, 0 // as if it went home calm
	f.w.mu.Unlock()
	was := charmed.HP
	at, hp := f.regenFor(charmed, 17*time.Second)
	if len(at) != 2 || !onTime(at[0], npcCalmFirst) || !onTime(at[1], npcCalmFirst+npcCalmEvery) || hp[0] != was+400 {
		t.Errorf("let go: heals at %v to %v, want 10 and 16 s, 20%% (400) each", at, hp)
	}
}

// Only the regen's ticks count: the world's other ticks do nothing.
func TestOnlyTheRegensTicksCountForAPet(t *testing.T) {
	f := newAggroFix(t, 10)
	pet := f.npc(100, "Iron Golem", 20, bearBody, 1100, 1000)
	pet.HP, pet.MaxHP, pet.Owner = 10, 1000, f.p.ServerID
	f.w.mu.Lock()
	for tick := uint64(1); tick < 60*3; tick++ {
		if tick%60 == 0 {
			continue
		}
		f.w.TickCount = tick
		f.w.npcRegenSystem(f.now.Add(time.Duration(tick) * 100 * time.Millisecond))
	}
	f.w.mu.Unlock()
	if pet.HP != 10 {
		t.Errorf("between the shared ticks a pet healed to %d", pet.HP)
	}
}

// A pet, summoned or charmed, heals and gains power every tick as a player
// does (a 50 of each maximum), in a fight too, from the first tick; a
// creature that is nobody's pet heals nothing in its fight (the control).
func TestAPetHealsAndGainsPowerAsAPlayerDoes(t *testing.T) {
	f := newAggroFix(t, 10)
	f.w.balance = SeedBalance()
	pet := f.npc(100, "Iron Golem", 50, bearBody, 1100, 1000)
	pet.HP, pet.MaxHP, pet.Owner = 10, 1000, f.p.ServerID
	petPowerLocked(pet)
	if pet.MaxPower != 1400 || pet.Power != 1400 {
		t.Fatalf("a level 50 pet's power: %d/%d, want 1400", pet.Power, pet.MaxPower)
	}
	pet.Power = 0
	charmed := f.npc(101, "Black Bear", 20, bearBody, 1110, 1000)
	charmed.HP, charmed.MaxHP, charmed.Owner, charmed.Charm = 500, 2000, f.p.ServerID, &charmHold{}
	foe := f.npc(102, "Black Bear", 20, bearBody, 1120, 1000)
	foe.HP, foe.MaxHP = 300, 1000
	pet.CurrentEnemy, charmed.CurrentEnemy = foe.ServerID, foe.ServerID // fighting
	f.hit(foe, 10)
	f.regenFor(pet, 6*time.Second)
	if pet.HP != 30 || pet.Power != 28 || charmed.HP != 540 {
		t.Errorf("one tick: pet %d HP %d power, charmed %d HP; want 30, 28, 540", pet.HP, pet.Power, charmed.HP)
	}
	if foe.HP != 300 {
		t.Errorf("a creature in its fight healed: %d", foe.HP)
	}
	f.w.mu.Lock()
	f.w.unCharmLocked(charmed)
	f.w.mu.Unlock()
	if charmed.MaxPower != 0 || charmed.Power != 0 {
		t.Errorf("let go, a creature keeps power %d/%d", charmed.Power, charmed.MaxPower)
	}
}

// The speed of the regeneration's turn with many hurt creatures out of a
// fight (all in its set, each clock running), as every tick now visits them.
func BenchmarkNPCRegenManyHurt(b *testing.B) {
	for _, hurt := range []int{1000, 10000, 60000} {
		b.Run(fmt.Sprint(hurt), func(b *testing.B) {
			w := NewWorld()
			// a heal too small to make any of them whole: every one visited every tick
			w.SetBalance(NewBalance([]database.BalanceLevel{{Level: 1, HPPct: 100, DamagePct: 100, ConPct: 100,
				PetHPPct: 100, PetDamagePct: 100, RegenPct: 0.000001}}, nil))
			w.mu.Lock()
			defer w.mu.Unlock()
			for i := 0; i < hurt; i++ {
				w.putNPCLocked(&NPC{ServerID: EntityID(10000 + i), Name: "rat", HP: 1, MaxHP: 1 << 30, Level: 1})
			}
			now := time.Unix(1_800_000_000, 0)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				now = now.Add(100 * time.Millisecond)
				w.TickCount++
				w.npcRegenSystem(now)
			}
		})
	}
}
