package entity

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// skyTwinsMarks is a pull of the twins with the marks on, and what each
// credited kill dropped.
type skyTwinsMarks struct {
	*dungeonsRig
	t     *testing.T
	in    *dungeonInst
	drops []string
}

func newSkyTwinsMarks(t *testing.T) *skyTwinsMarks {
	t.Helper()
	m := &skyTwinsMarks{dungeonsRig: newSkyTwins(t, 1), t: t}
	m.w.heroicMarks = true
	m.in = enterSkyTwins(t, m.dungeonsRig, 0)
	m.w.OnKill(func(c KillCredit) { m.drops = append(m.drops, c.HeroicBoss) })
	return m
}

func (m *skyTwinsMarks) twin(i int) *NPC {
	m.t.Helper()
	n := m.w.skyTwinLocked(m.in.skyTwins, i)
	if n == nil {
		m.t.Fatalf("twin %d is gone", i)
	}
	return n
}

// kill takes n's last hit point with a blow and checks what its credit drops.
func (m *skyTwinsMarks) kill(n *NPC, blow func(*skyTwinsMarks, *NPC), want ...string) {
	m.t.Helper()
	if n.Dead {
		m.t.Fatalf("%s was dead already", n.Name)
	}
	n.HP, m.drops = 1, nil
	if f := n.skyTwins; f != nil && f.phase.stage[f.index(n)] == twinFights {
		f.phase.stage[f.index(n)] = twinBack // a blow past its 75% (skytwinssides.go)
	}
	blow(m, n)
	if !n.Dead || !slices.Equal(m.drops, want) {
		m.t.Fatalf("%s (dead %v) dropped %q, want %q", n.Name, n.Dead, m.drops, want)
	}
}

// later waits until the clock has passed the fight's last death. Windows's goes
// in steps, and a kill in the same one would have that death's time.
func (m *skyTwinsMarks) later() {
	for died := m.in.skyTwins.lastDied; !time.Now().After(died); {
		time.Sleep(time.Millisecond)
	}
}

func skyTwinsTestBolt(target EntityID) *castState {
	return &castState{targets: []EntityID{target}, spell: CastSpell{Name: "Test Bolt",
		Def: SpellDef{Harmful: true, Effects: []SpellEffect{{Kind: EffectHP, Amount: -500, AmountMax: -500}}}}}
}

func skyTwinsBolt(m *skyTwinsMarks, n *NPC) {
	m.w.landLocked(skyTwinsTestBolt(n.ServerID), m.ps[0], m.now)
}

// skyTwinsBlows are the ways a player's side kills a twin, each through the
// code that takes its hit points and credits the kill.
var skyTwinsBlows = map[string]func(*skyTwinsMarks, *NPC){
	"melee": func(m *skyTwinsMarks, n *NPC) { m.w.playerHitLocked(m.ss[0], m.ps[0], n, 0) },
	"spell": skyTwinsBolt,
	"damage over time": func(m *skyTwinsMarks, n *NPC) {
		m.w.tickNPCEffectLocked(n, &ActiveEffect{SpellID: 9300, Name: "Test Poison", Caster: m.ps[0].ServerID,
			HPTick: -500, NextTick: m.now, Until: m.now.Add(time.Minute)}, m.now)
	},
	"pet": func(m *skyTwinsMarks, n *NPC) {
		pet := &NPC{ServerID: 940001, Name: "Pet", Level: 60, HP: 100, MaxHP: 100, Owner: m.ps[0].ServerID}
		m.w.petDamageLocked(&petState{owner: m.ps[0], npc: pet}, n, 500, m.now, numberMelee)
	},
	"mercenary": func(m *skyTwinsMarks, n *NPC) {
		merc := &NPC{ServerID: 940002, Name: "Merc", Level: 60, HP: 100, MaxHP: 100}
		merc.merc = &mercState{owner: m.ps[0], npc: merc, body: &Player{ServerID: merc.ServerID, Level: 60}}
		m.w.mercDamageLocked(merc.merc, n, 500, numberSpell, m.now)
	},
	"damage shield": func(m *skyTwinsMarks, n *NPC) {
		m.ps[0].Effects = []*ActiveEffect{{SpellID: 9301, Name: "Test Thorns", Until: m.now.Add(time.Minute),
			Shield: &Shield{Min: 500, Max: 500}}}
		m.w.playerShieldsLocked(m.ss[0], m.ps[0], n, m.now)
		m.ps[0].Effects = nil
	},
	"GM kill": func(m *skyTwinsMarks, n *NPC) { m.w.KillNPCNowBy(m.ss[0], n.ServerID) },
}

// Whatever kills them and whichever falls first, the first twin drops no
// marks and the second drops the fight's.
func TestSkyTwinsMarksDropWithTheSecondDeath(t *testing.T) {
	for name, blow := range skyTwinsBlows {
		for first := range 2 {
			t.Run(fmt.Sprintf("%s, twin %d first", name, first), func(t *testing.T) {
				m := newSkyTwinsMarks(t)
				m.kill(m.twin(first), blow, "")
				m.kill(m.twin(1-first), blow, EncounterMythicSkyTwins)
			})
		}
	}
	m := newSkyTwinsMarks(t)
	m.w.heroicMarks = false
	m.kill(m.twin(0), skyTwinsBolt, "")
	m.kill(m.twin(1), skyTwinsBolt, "")
}

// Killing one twin and resetting the fight, over and over and whichever it
// is, drops nothing: both must fall in one pull. Nor does anything drop once
// the fight is complete.
func TestSkyTwinsMarksCannotBeFarmed(t *testing.T) {
	m := newSkyTwinsMarks(t)
	w, p := m.w, m.ps[0]
	for _, reset := range []struct {
		name string
		do   func(alive *NPC)
	}{
		{"wipe", func(*NPC) {
			p.HP = 0
			w.encounterSystem(m.now)
			p.HP = p.MaxHP
		}},
		{"leash", func(alive *NPC) {
			w.updateAggro(alive, p.ServerID, 10)
			w.giveUpLocked(alive)
			w.encounterSystem(m.now)
		}},
		{"walk away", func(alive *NPC) {
			alive.Threats, alive.CurrentEnemy = nil, 0
			w.encounterSystem(m.now)
			w.encounterSystem(m.now.Add(skyTwinsIdleGrace))
		}},
		{"wipe after the corpse is gone", func(*NPC) {
			for i := range 2 {
				if n := m.twin(i); n.Dead {
					w.removeNPCLocked(n)
				}
			}
			p.HP = 0
			w.encounterSystem(m.now)
			p.HP = p.MaxHP
		}},
	} {
		for _, i := range []int{0, 0, 1, 1, 0} {
			m.kill(m.twin(i), skyTwinsBolt, "")
			reset.do(m.twin(1 - i))
			if a, b := m.twin(0), m.twin(1); a.Dead || b.Dead || m.in.encounterDone() {
				t.Fatalf("%s: dead %v %v, complete %v", reset.name, a.Dead, b.Dead, m.in.encounterDone())
			}
		}
	}
	m.kill(m.twin(0), skyTwinsBolt, "")
	m.kill(m.twin(1), skyTwinsBolt, EncounterMythicSkyTwins)

	m.later()
	for _, i := range []int{1, 0, 1} {
		n := m.twin(i)
		if !w.RespawnNPCNow(n.ServerID) {
			t.Fatalf("a GM could not bring %s back", n.Name)
		}
		m.kill(n, skyTwinsBolt, "")
		c := w.spawnCopyLocked(n, n.X, n.Y, n.Z, 0, n.World)
		c.Instance = m.in.id
		m.kill(c, skyTwinsBolt, "")
	}
	for _, n := range []*NPC{
		w.NPCs[930901], // the room's own row
		{ServerID: 940010, Name: "Veeshan's Talon", World: 4, MaxHP: 100},
		{ServerID: 940011, Name: "Veeshan's Bulwark", World: 4, MaxHP: 100},
	} {
		w.NPCs[n.ServerID] = n
		m.kill(n, skyTwinsBolt, "")
	}
}

// Both twins dead before either kill is credited, or of one area spell: one
// corpse has the marks, even when both died at the same time to the clock.
func TestSkyTwinsMarksDropOnceWhenBothDieTogether(t *testing.T) {
	for last := range 2 {
		for _, creditLastFirst := range []bool{false, true} {
			m := newSkyTwinsMarks(t)
			first, second := m.twin(1-last), m.twin(last)
			first.HP, second.HP = 0, 0
			m.w.killNPC(first)
			m.w.killNPC(second)
			first.DeathTime = second.DeathTime
			credited, want := []*NPC{first, second}, []string{"", EncounterMythicSkyTwins}
			if creditLastFirst {
				slices.Reverse(credited)
				slices.Reverse(want)
			}
			for _, n := range credited {
				m.w.factionKillLocked(m.ss[0], m.ps[0], n)
			}
			if !slices.Equal(m.drops, want) {
				t.Errorf("twin %d last, its kill credited first %v: dropped %q", last, creditLastFirst, m.drops)
			}
		}
		m := newSkyTwinsMarks(t)
		m.twin(0).HP, m.twin(1).HP = 1, 1
		cs := skyTwinsTestBolt(m.twin(1 - last).ServerID)
		cs.others = []EntityID{m.twin(last).ServerID}
		cs.spell.Area = SpellArea{Centre: AreaOnTarget, Radius: 100}
		m.w.landLocked(cs, m.ps[0], m.now)
		if !slices.Equal(m.drops, []string{"", EncounterMythicSkyTwins}) {
			t.Errorf("one spell, twin %d last: dropped %q", last, m.drops)
		}
	}
}

// The marks are the completing death's even when it is credited to no one:
// nothing later drops them in its place. An uncredited first death takes
// nothing from the second.
func TestSkyTwinsMarksAndUncreditedKills(t *testing.T) {
	uncredited := func(m *skyTwinsMarks, n *NPC) { m.w.KillNPCNow(n.ServerID) }
	m := newSkyTwinsMarks(t)
	m.kill(m.twin(0), skyTwinsBolt, "")
	m.kill(m.twin(1), uncredited)
	m.later()
	for i := range 2 {
		m.w.RespawnNPCNow(m.twin(i).ServerID)
		m.kill(m.twin(i), skyTwinsBolt, "")
	}

	m = newSkyTwinsMarks(t)
	m.kill(m.twin(1), uncredited)
	m.kill(m.twin(0), skyTwinsBolt, EncounterMythicSkyTwins)

	// a Hardcore player's kill that someone else helped is no one's to loot
	hardcoreOn(t)
	m = newSkyTwinsMarks(t)
	m.ps[0].Hardcore = true
	m.kill(m.twin(0), skyTwinsBolt, "")
	helper := &Player{ServerID: 940020, Name: "Helper", Level: 60, HP: 100, MaxHP: 100, World: m.ps[0].World, Instance: m.in.id}
	m.w.Players[helper.ServerID] = helper
	m.w.addThreatLocked(m.twin(1), helper.ServerID, 10)
	m.kill(m.twin(1), skyTwinsBolt, "")
}

// A first death stays recorded across the restart. The survivor drops marks
// when it dies, and restoring a finished raid never earns a second set.
func TestSkyTwinsMarksAfterARestart(t *testing.T) {
	for _, complete := range []bool{false, true} {
		m := newSkyTwinsMarks(t)
		m.kill(m.twin(0), skyTwinsBolt, "")
		if complete {
			m.kill(m.twin(1), skyTwinsBolt, EncounterMythicSkyTwins)
		}
		now := time.Now() // the corpses still lie
		kept := roundTripKeptDungeons(t, m.w, now)
		id := m.in.id
		before := m.ps[0]
		m = &skyTwinsMarks{dungeonsRig: newSkyTwins(t, 1), t: t}
		m.w.heroicMarks = true
		m.w.RestoreDungeons(kept)
		rejoinKeptDungeon(t, m.w, m.ps[0], before)
		m.w.DungeonsResumed(now.Add(30 * time.Second))
		if m.in = m.w.dungeons.insts[id]; m.in == nil || m.in.skyTwins == nil || m.in.encounterDone() != complete {
			t.Fatalf("restored %+v, want complete %v", m.in, complete)
		}
		m.w.OnKill(func(c KillCredit) { m.drops = append(m.drops, c.HeroicBoss) })
		if !complete {
			if first := m.twin(0); first == nil || !first.Dead {
				t.Fatal("the defeated twin returned alive")
			}
			m.kill(m.twin(1), skyTwinsBolt, EncounterMythicSkyTwins)
			continue
		}
		for i := range 2 {
			n := m.twin(i)
			m.w.RespawnNPCNow(n.ServerID)
			m.kill(n, skyTwinsBolt, "")
		}
	}
}
