package entity

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func withOutgoingV2(t *testing.T) {
	t.Helper()
	was := OutgoingV2()
	SetOutgoingV2(true)
	t.Cleanup(func() { SetOutgoingV2(was) })
}

func outgoingWarrior() *Player {
	return &Player{Class: classWarrior, Level: 60, Str: 350, Dex: 300, BaseStr: 350, BaseDex: 300,
		Gear: Gear{WeaponDamage: 700, WeaponCond: 1}}
}

func outgoingLeast(int) int  { return 0 }
func outgoingMost(n int) int { return n - 1 }

// Off, the default, every roll is the first's, OFF adds nothing and draws no
// random number: backing out is the switch alone.
func TestOutgoingV2OffIsTheFirstRoll(t *testing.T) {
	if OutgoingV2() {
		t.Fatal("on by default")
	}
	n := 0
	for class := range 15 {
		for _, level := range []int{1, 20, 45, 60} {
			for _, dmg := range []int{0, 40, 300, 900} {
				for _, two := range []bool{false, true} {
					for _, off := range [][2]int{{0, 0}, {6, 0}, {0, 6}, {-3, 2}} {
						p := outgoingWarrior()
						p.Class, p.Level = class, level
						p.Gear.WeaponDamage, p.Gear.WeaponTwoHanded = dmg, two
						p.Mods.OffMod, p.CMEffects[cmSlotOff] = off[0], off[1]
						npc := &NPC{Level: level + 3}
						d, fl := float64(dmg), float64(dmg)
						if two {
							d, fl = d*offTwoHand, fl*offFloorTwo
						}
						a := offenceArchs[archetypeOf(class)]
						str, dex := float64(p.StatNow(StatStr)), float64(p.StatNow(StatDex))
						def := a.Defence*targetDefenceAt(npc, npc.Level-off[0]-off[1]) + npc.creatureDefence(level)
						high := int(math.Round(offHighD*d + offHighSTR*str + a.High - def))
						low := min(int(math.Round(a.LowShare*(offLowD+offLowDEX*dex)*d+a.Low-def)), high)
						floor := max(int(math.Floor(offFloorD*fl+offFloorSTR*str)), 1)
						if f, l, h := playerMeleeRoll(p, npc); f != floor || l != low || h != high {
							t.Fatalf("class %d level %d dmg %d two %t OFF %v: %d %d-%d, want %d %d-%d", class, level, dmg, two, off, f, l, h, floor, low, high)
						}
						draws := 0
						playerMeleeHit(p, npc, func(int) int { draws++; return 0 })
						if draws != 1 {
							t.Fatalf("%d random numbers a hit, want 1", draws)
						}
						n++
					}
				}
			}
		}
	}
	if n != 15*4*4*2*4 {
		t.Fatalf("%d rolls checked", n)
	}
}

// On, the owner's figures.
func TestOutgoingV2Roll(t *testing.T) {
	withOutgoingV2(t)
	npc := &NPC{Level: 60}
	p := outgoingWarrior()
	if f, l, h := playerMeleeRoll(p, npc); f != 80 || l != 193 || h != 579 {
		t.Errorf("a one-hander: %d %d-%d, want 80 193-579", f, l, h)
	}
	p.Gear.WeaponDamage, p.Gear.WeaponTwoHanded = 900, true
	if f, l, h := playerMeleeRoll(p, npc); f != 110 || l != 404 || h != 933 {
		t.Errorf("a two-hander: %d %d-%d, want 110 404-933", f, l, h)
	}
}

// OFF: a mastery's lowers the foe and adds its percent, an effect's adds its
// percent alone, and an effect that lowers OFF still costs damage.
func TestOutgoingV2Off(t *testing.T) {
	withOutgoingV2(t)
	npc := &NPC{Level: 60}
	mk := func(buff, cm int) *Player {
		p := outgoingWarrior()
		p.Mods.OffMod, p.CMEffects[cmSlotOff] = buff, cm
		return p
	}
	for _, c := range []struct{ buff, cm, levels, lo, hi int }{
		{0, 0, 0, 0, 0}, {6, 0, 0, 900, 1350}, {0, 6, 6, 900, 1350}, {3, 3, 3, 900, 1350}, {-2, 6, 4, 600, 900}, {-3, 0, -3, 0, 0},
	} {
		p := mk(c.buff, c.cm)
		lo, hi := outgoingOffRange(p)
		if p.offLevelsOn(npc) != c.levels || lo != c.lo || hi != c.hi {
			t.Errorf("%+v: %d levels, %d-%d", c, p.offLevelsOn(npc), lo, hi)
		}
	}
	top := func(p *Player) int { return playerMeleeHit(p, npc, outgoingMost) }
	none, buff, cm, less := top(mk(0, 0)), top(mk(6, 0)), top(mk(0, 6)), top(mk(-3, 0))
	if buff != outgoingRaised(none, 1350) || cm <= buff || less >= none {
		t.Errorf("tops: none %d, a buff's 6 %d, a mastery's 6 %d, a debuff's 3 %d", none, buff, cm, less)
	}
	if outgoingRaised(1000, 900) != 1090 || outgoingRaised(101, 150) != 103 || outgoingRaised(100, 0) != 100 || outgoingRaised(0, 900) != 0 {
		t.Error("the rounding up")
	}
	// a bow's arrow too
	bow, plain := mk(6, 0), mk(0, 0)
	if a, b := playerRangedHit(bow, npc, outgoingMost), playerRangedHit(plain, npc, outgoingMost); a != outgoingRaised(b, 1350) {
		t.Errorf("an arrow with OFF 6 %d, without %d", a, b)
	}
}

// Expose (a DEF mod on the creature) still helps every hitter.
func TestOutgoingV2KeepsExpose(t *testing.T) {
	withOutgoingV2(t)
	exposed := &NPC{Level: 60, Effects: []*ActiveEffect{{SpellID: 901841, Until: time.Now().Add(time.Hour), Mods: StatMods{DefMod: -2}}}}
	p := outgoingWarrior()
	_, l0, h0 := playerMeleeRoll(p, &NPC{Level: 60})
	_, l1, h1 := playerMeleeRoll(p, exposed)
	p.CMEffects[cmSlotOff] = 2
	_, l2, h2 := playerMeleeRoll(p, &NPC{Level: 60})
	if l1 <= l0 || h1 <= h0 || l1 != l2 || h1 != h2 {
		t.Errorf("plain %d-%d, exposed %d-%d, a mastery's 2 %d-%d", l0, h0, l1, h1, l2, h2)
	}
}

// Duels, PvP and mercs keep the first roll.
func TestOutgoingV2LeavesDuelsAndMercs(t *testing.T) {
	npc := &NPC{Level: 60}
	mk := func(merc bool) *Player {
		p := outgoingWarrior()
		p.Mods.OffMod, p.CMEffects[cmSlotOff], p.mercBody = 3, 3, merc
		return p
	}
	for _, roll := range []func(int) int{outgoingLeast, outgoingMost} {
		duel, merc := playerShotHit(mk(false), duelStandIn(60), roll), playerShotHit(mk(true), npc, roll)
		SetOutgoingV2(true)
		duelOn, mercOn, player := playerShotHit(mk(false), duelStandIn(60), roll), playerShotHit(mk(true), npc, roll), playerShotHit(mk(false), npc, roll)
		SetOutgoingV2(false)
		if duelOn != duel || mercOn != merc || player == duel {
			t.Errorf("a duelist's %d then %d, a merc's %d then %d, a player's %d", duel, duelOn, merc, mercOn, player)
		}
	}
}

// OFF comes before the creature's own rules: a hit a heal shield takes as 1
// is still 1.
func TestOutgoingV2KeepsAHitOfOne(t *testing.T) {
	withOutgoingV2(t)
	p := outgoingWarrior()
	p.CMEffects[cmSlotOff] = 6
	npc := &NPC{Level: 60, HP: 10, MaxHP: 100000, tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{TakenPct: 100}}}
	npc.tmpl.healBelow = 50
	if !npc.healShieldUp() {
		t.Fatal("no heal shield up")
	}
	if got := playerMeleeHit(p, npc, outgoingMost); got != 1 {
		t.Errorf("a heal shield let %d through, want 1", got)
	}
}

// The stat window's and #stats' ends are the least and the most a hit lands.
func TestOutgoingV2IsShown(t *testing.T) {
	withOutgoingV2(t)
	p := outgoingWarrior()
	p.Mods.OffMod, p.CMEffects[cmSlotOff] = 2, 4
	npc := &NPC{Level: 60}
	_, lo, hi, _, _, _ := playerFigures(p)
	if least, most := playerMeleeHit(p, npc, outgoingLeast), playerMeleeHit(p, npc, outgoingMost); lo != least || hi != most {
		t.Errorf("shown %d-%d, landed %d-%d", lo, hi, least, most)
	}
	if line := outgoingWords(p); !strings.Contains(line, "9.00-13.50%") || !strings.Contains(line, "4 levels") {
		t.Errorf("#stats: %q", line)
	}
}
