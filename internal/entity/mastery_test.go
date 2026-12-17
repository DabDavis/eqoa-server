package entity

import (
	"encoding/binary"
	"math"
	"net"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The stat cap before masteries is what SOE's live server sent: 400 at
// level 60 (Corsten's VIPlayer m_p44), 350 at 45 (Lostologist's). A cap
// rises only by the masteries the character BOUGHT (cmbuy.go): its STR MAX
// to CHA MAX, so the five general ranks of a stat and Godborn make 550 at 60
// (a GM's cap "including the normal 5 ranks", F3 20261025-163704) and a
// master class's +50 600. The controls: the server's old flat 475 is neither
// base, a character who bought nothing has the base alone (until F3 pass 17
// every character counted the general ranks as held: 550 at 60), and a cap
// raise of one stat leaves the others.
func TestStatCapsAreSOEsAndTheMasteriesBought(t *testing.T) {
	for _, c := range []struct{ level, base int }{{1, 350}, {10, 350}, {45, 350}, {46, 350}, {49, 350}, {50, 400}, {60, 400}} {
		if got := StatCapBase(c.level); got != c.base {
			t.Errorf("level %d: base cap %d, want %d", c.level, got, c.base)
		}
		p := &Player{Level: c.level}
		for st := StatStr; st <= StatCha; st++ {
			if got := p.StatCapOf(st); got != c.base {
				t.Errorf("level %d, nothing bought: stat %d's cap %d, want %d", c.level, st, got, c.base)
			}
		}
	}
	if old := 475; old == StatCapBase(60) || old == StatCapBase(45) {
		t.Fatal("the control: the old flat cap must differ from SOE's")
	}
	p := &Player{Level: 60}
	p.CMEffects[cmSlotCap] = 15 + 20 + 25 + 30 + 35 + 25 // Brawn 1-5, Godborn
	if got := p.StatCapOf(StatStr); got != 550 {
		t.Errorf("STR with Brawn 1-5 and Godborn: cap %d, want jib's 550", got)
	}
	if got := p.StatCapOf(StatSta); got != 400 {
		t.Errorf("STA beside them: cap %d, want 400 (the control: STR's ranks raise STR's alone)", got)
	}
	if p.CMEffects[cmSlotCap] += 50; p.StatCapOf(StatStr) != 600 {
		t.Errorf("with a master class's +50: %d, want jib's 600", p.StatCapOf(StatStr))
	}
}

// What a stat is past its cap counts for nothing: the stat channel's total,
// the maximum hit points from stamina and the maximum power. A GM, a
// level 60 enchanter, had INT 980 and STA 686 on the channel. The control:
// the same stats uncapped give more.
func TestStatsPastTheCapCountForNothing(t *testing.T) {
	p := &Player{Level: 60, Class: 12, BaseStr: 50, BaseSta: 80, BaseAgi: 70, BaseDex: 70, BaseWis: 55, BaseInt: 110, BaseCha: 60}
	p.Gear = Gear{Sta: 606, Agi: 725, Int: 870, Str: 355}
	for i := 0; i < 7; i++ {
		p.CMEffects[cmSlotCap+i] = 150 // every stat's five general ranks and Godborn bought: 550
	}
	p.RecalcStats(true)
	stat := func(off int) int {
		return int(int32(binary.LittleEndian.Uint32(SerializeStatUpdate(p)[off:])))
	}
	for _, c := range []struct {
		name string
		st   Stat
		off  int
		want int
	}{
		{"STR", StatStr, 0, 405},
		{"STA", StatSta, 4, 550},
		{"AGI", StatAgi, 8, 550},
		{"INT", StatInt, 20, 550},
	} {
		if got := p.StatNow(c.st); got != c.want {
			t.Errorf("%s now %d, want %d", c.name, got, c.want)
		}
		if got := stat(c.off); got != c.want {
			t.Errorf("%s on the stat channel %d, want %d", c.name, got, c.want)
		}
	}
	if got, want := p.MaxHPNow(), CalculateMaxHP(60, 12, 550); got != want {
		t.Errorf("max HP %d, want %d (stamina 550)", got, want)
	}
	if got, want := p.MaxPowerNow(), CalculateMaxPower(60, 12, 405, 550, 550, 70, 55, 550, 60); got != want {
		t.Errorf("max power %d, want %d (INT 550)", got, want)
	}
	// a spell's INT past the cap adds nothing, and its STR under it all
	p.Mods.Int, p.Mods.Str = 30, 30
	if got := p.StatNow(StatInt); got != 550 {
		t.Errorf("INT with a spell's 30: %d, want 550", got)
	}
	if got := p.StatNow(StatStr); got != 435 {
		t.Errorf("STR with a spell's 30: %d, want 435", got)
	}
	if got, want := p.MaxPowerNow(), CalculateMaxPower(60, 12, 435, 550, 550, 70, 55, 550, 60); got != want {
		t.Errorf("max power with the spells %d, want %d", got, want)
	}
	if CalculateMaxHP(60, 12, 80+606) == p.MaxHPNow() || CalculateMaxPower(60, 12, 405, 686, 795, 70, 55, 980, 60) == CalculateMaxPower(60, 12, 405, 550, 550, 70, 55, 550, 60) {
		t.Fatal("the control: uncapped stats must give other maxima")
	}
}

// A point costs what the live game's table says (eqoa.fandom.com's "CM
// Point XP Required"), the nth of the character's points: sixteen of its 151
// listed values, all of which round(125000 * 1.0061^(n-1)) gives. The
// control: a curve a hair flatter misses the table.
func TestAMasteryPointCostsTheLiveTables(t *testing.T) {
	table := map[int]int{
		1: 125000, 10: 132032, 100: 228236, 200: 419275, 300: 770218, 400: 1414909,
		500: 2599222, 600: 4774834, 700: 8771486, 770: 13426215, 800: 16113432,
		900: 29600767, 1000: 54377328, 1200: 183504899, 1400: 619266325, 1500: 1137607284,
	}
	missed := 0
	for n, want := range table {
		if got := CMPointXP(n); got != want {
			t.Errorf("point %d: %d, want the table's %d", n, got, want)
		}
		if int(math.Round(125000*math.Pow(1.006, float64(n-1)))) != want {
			missed++
		}
	}
	if missed < len(table)-1 {
		t.Fatalf("the control: 1.006 matched %d of the table's points", len(table)-missed)
	}
}

// Heirloom's world.mastery_xp_flat_from 1350: points 1350 to 2000 each cost
// the 1350th's experience, the points before it the table's; unset (the Live
// shard), the curve goes on to the cap.
func TestMasteryPointsCostTheSameFromTheFlatPoint(t *testing.T) {
	t.Cleanup(func() { SetMasteryXPFlatFrom(0) })
	curve := func(n int) int { return int(math.Round(125000 * math.Pow(1.0061, float64(n-1)))) }
	if CMPointXP(1500) != 1137607284 || CMPointXP(2000) != curve(2000) {
		t.Fatalf("unset: point 1500 %d, 2000 %d: want the curve", CMPointXP(1500), CMPointXP(2000))
	}

	SetMasteryXPFlatFrom(1350)
	flat := curve(1350)
	if flat != 456898796 {
		t.Fatalf("the 1350th point: %d, want 456898796", flat)
	}
	for _, n := range []int{1, 770, 1349} {
		if got := CMPointXP(n); got != curve(n) {
			t.Errorf("point %d: %d, want the curve's %d", n, got, curve(n))
		}
	}
	for _, n := range []int{1350, 1351, 1500, 1999, 2000} {
		if got := CMPointXP(n); got != flat {
			t.Errorf("point %d: %d, want the 1350th's %d", n, got, flat)
		}
	}

	// earning: 1349 held, three points' experience makes three points
	m := Mastery{Percent: 100, Spent: 1349}
	if made := gainMastery(&m, 3*flat, MaxLevel); made != 3 || m.XP != 0 {
		t.Errorf("1349 held, 3 points' experience: made %d, %d left over, want 3 and 0", made, m.XP)
	}

	SetMasteryXPFlatFrom(-4)
	if MasteryXPFlatFrom != 0 || CMPointXP(2000) != curve(2000) {
		t.Errorf("-4: flat from %d, point 2000 %d: want off", MasteryXPFlatFrom, CMPointXP(2000))
	}
}

// The most a level holds (#1816): 25 a level below the level cap, the
// shard's MasteryCap at it; a shard's lower cap holds the levels below too.
func TestMasteryCapAtTheLevel(t *testing.T) {
	t.Cleanup(func() { SetMasteryCap(0) })
	for lvl, want := range map[int]int{0: 0, 1: 25, 30: 750, 33: 825, 59: 1475, 60: 2000, 100: 2000} {
		if got := MasteryCapAt(lvl); got != want {
			t.Errorf("level %d: %d, want %d", lvl, got, want)
		}
	}
	SetMasteryCap(1000)
	for lvl, want := range map[int]int{30: 750, 41: 1000, 59: 1000, 60: 1000} {
		if got := MasteryCapAt(lvl); got != want {
			t.Errorf("a 1000 shard, level %d: %d, want %d", lvl, got, want)
		}
	}

	// world.mastery_per_level 0 (Heirloom, petition 2726): no cap by level
	t.Cleanup(func() { SetMasteryPerLevel(nil) })
	SetMasteryCap(0)
	zero := 0
	SetMasteryPerLevel(&zero)
	for _, lvl := range []int{1, 30, 59, 60} {
		if got := MasteryCapAt(lvl); got != 2000 {
			t.Errorf("no cap by level, level %d: %d, want 2000", lvl, got)
		}
	}
	SetMasteryCap(1500)
	for _, lvl := range []int{1, 30, 59, 60} {
		if got := MasteryCapAt(lvl); got != 1500 {
			t.Errorf("no cap by level on a 1500 shard, level %d: %d, want 1500", lvl, got)
		}
	}
	SetMasteryPerLevel(nil)
	if MasteryPerLevel != 25 {
		t.Errorf("unset: %d a level, want 25", MasteryPerLevel)
	}
	neg := -5
	SetMasteryPerLevel(&neg)
	if MasteryPerLevel != 0 {
		t.Errorf("-5: %d a level, want 0", MasteryPerLevel)
	}
}

// With world.mastery_per_level 0 (Heirloom, petition 2726) a character below
// 60 holding more than 25 a level (a GM's grant) still earns masteries up to
// MasteryCap: at 100% nothing goes to the level, a lower share divides the
// award, the bar is the masteries'. The control: at 0% all of it is the level's.
func TestNoCapByLevelSendsTheShareToTheMasteries(t *testing.T) {
	t.Cleanup(func() { SetMasteryPerLevel(nil) })
	zero := 0
	SetMasteryPerLevel(&zero)
	for _, c := range []struct {
		m                      Mastery
		level, debt, xp        int
		wantM, wantL, wantDebt int
	}{
		{Mastery{Percent: 100, Points: 1, Spent: 1250}, 46, 0, 6000, 6000, 0, 0},
		{Mastery{Percent: 25, Points: 1250}, 30, 0, 1000, 250, 750, 0},
		{Mastery{Percent: 100, Points: 1250}, 30, 1000, 1000, 500, 0, 500},
		{Mastery{Percent: 0, Points: 1250}, 30, 0, 1000, 0, 1000, 0},
	} {
		s := splitXP(c.m, c.level, c.debt, c.xp)
		if s.Mastery != c.wantM || s.Level != c.wantL || s.Debt != c.wantDebt || s.Lost != 0 {
			t.Errorf("%+v at %d owing %d, %d: %+v, want mastery %d level %d debt %d",
				c.m, c.level, c.debt, c.xp, s, c.wantM, c.wantL, c.wantDebt)
		}
	}
	m := Mastery{Percent: 100, Points: 1, Spent: 1250, XP: CMPointXP(1252) - 100}
	if made := gainMastery(&m, 30000, 46); made != 1 || m.Points+m.Spent != 1252 {
		t.Errorf("a point past 25 a level: made %d, holding %d", made, m.Points+m.Spent)
	}
	p := &Player{Level: 30, XPInLevel: 12345}
	p.Mastery = Mastery{Points: 1250, Percent: 100, XP: CMPointXP(1251) / 2}
	if got := p.BarXP(); got == 12345 || got == 0 {
		t.Errorf("level 30 holding 1250 at 100%%: the bar %d, want the masteries'", got)
	}
}

// Below the level cap with no debt the share divides each award (0-100 by
// one, the mastery points window's step), each point made when the
// masteries' part reaches its cost (CMPointXP of the point it would be);
// 1500 points held, spent and unspent, all of it goes to the level. The
// controls: 0% gives the masteries nothing, and a point is not made early.
func TestTheShareDividesExperience(t *testing.T) {
	for _, c := range []struct {
		m                     Mastery
		xp, lvl, cm, n, level int
	}{
		{Mastery{Percent: 100}, 6000, 0, 6000, 0, 30},
		{Mastery{Percent: 0}, 6000, 6000, 0, 0, 30},
		{Mastery{Percent: 25}, 1000, 750, 250, 0, 30},
		{Mastery{Percent: 33}, 1000, 670, 330, 0, 30},
		{Mastery{Percent: 100, XP: CMPointXP(1) - 1000}, 1200, 0, 1200, 1, 30},
		{Mastery{Percent: 100, XP: CMPointXP(1) - 1}, CMPointXP(2) + 1, 0, CMPointXP(2) + 1, 2, 30},
		{Mastery{Percent: 100, XP: CMPointXP(1) - 1}, CMPointXP(2), 0, CMPointXP(2), 1, 30},
		{Mastery{Percent: 100, XP: 0}, CMPointXP(1) - 1, 0, CMPointXP(1) - 1, 0, 30},
		{Mastery{Percent: 100, Points: 700, Spent: 69, XP: CMPointXP(770) - 5}, 10, 0, 10, 1, 60},
		{Mastery{Percent: 100, Points: 1500, Spent: 500}, 6000, 6000, 0, 0, 60},
		{Mastery{Percent: 100, Points: 1999, XP: CMPointXP(2000) - 100}, 30000, 0, 30000, 1, 60},
		// level 30 holds at most 750 (#1816)
		{Mastery{Percent: 100, Points: 700, Spent: 49, XP: CMPointXP(750) - 100}, 30000, 0, 30000, 1, 30},
		{Mastery{Percent: 100, Points: 700, Spent: 50}, 6000, 0, 0, 0, 30}, // lost (petition 2726)
		{Mastery{Percent: 25, Points: 750}, 1000, 1000, 0, 0, 30},
	} {
		level := c.level
		if level == 0 {
			level = 30
		}
		sh := splitXP(c.m, level, 0, c.xp)
		lvl, cm := sh.Level, sh.Mastery
		if lvl != c.lvl || cm != c.cm || sh.Debt != 0 {
			t.Errorf("%+v of %d: level %d, masteries %d, debt %d; want %d, %d, 0", c.m, c.xp, lvl, cm, sh.Debt, c.lvl, c.cm)
		}
		m := c.m
		if n := gainMastery(&m, cm, level); n != c.n {
			t.Errorf("%+v of %d: %d points made, want %d", c.m, c.xp, n, c.n)
		}
		if m.Points+m.Spent > MasteryCapAt(level) {
			t.Errorf("%+v: %d points held, past %d", c.m, m.Points+m.Spent, MasteryCapAt(level))
		}
	}
	// held at level 30's cap with a debt, the masteries' part pays the debt
	if sh := splitXP(Mastery{Percent: 100, Points: 750}, 30, 1000, 1000); sh.Debt != 1000 || sh.Level != 0 || sh.Mastery != 0 {
		t.Errorf("750 at level 30, a debt of 1000: %+v, want debt 1000, level 0", sh)
	}
	// the controls: one point under the level's cap the masteries still take
	// it all, and the level 60 rule is unchanged for the same 750
	if sh := splitXP(Mastery{Percent: 100, Points: 749}, 30, 0, 6000); sh.Mastery != 6000 {
		t.Fatalf("the control: 749 at level 30 gave the masteries %d", sh.Mastery)
	}
	if sh := splitXP(Mastery{Percent: 100, Points: 750}, 60, 0, 6000); sh.Mastery != 6000 {
		t.Fatalf("the control: 750 at level 60 gave the masteries %d", sh.Mastery)
	}
	// a point held back by the level keeps its experience toward the next
	m := Mastery{Percent: 100, Points: 749, XP: CMPointXP(750) - 10}
	if n := gainMastery(&m, CMPointXP(751)+500, 30); n != 1 || m.Points != 750 || m.XP != CMPointXP(751)+490 {
		t.Errorf("past level 30's cap: %d made, %+v; want 1, 750, the rest kept", n, m)
	}
	if n := gainMastery(&m, 0, 31); n != 0 {
		t.Errorf("nothing awarded makes nothing: %d", n)
	}
	if n := gainMastery(&m, 1, 31); n != 1 || m.Points != 751 {
		t.Errorf("at level 31 the kept experience makes point 751: %d, %+v", n, m)
	}
	// a character over its level's cap (a GM's grant) keeps every point
	over := Mastery{Percent: 100, Points: 1000, XP: 5}
	if n := gainMastery(&over, CMPointXP(1001)*2, 30); n != 0 || over.Points != 1000 {
		t.Errorf("1000 held at level 30: %d made, %+v", n, over)
	}
}

// A GM's rules (F3 20261026-042328): at the level cap every bit goes to the
// masteries whatever the window's share; while a debt is owed half of each
// award pays it (never more than is owed), at the cap the other half going to
// the masteries and below it divided by the share; masteries held at 1500 take
// nothing, their part paying what is left of the debt, then the level's. The
// controls: below the cap the share still divides an award (a level 59 at 0%
// gets no mastery experience), and with no debt nothing goes to one.
func TestTheCapAndTheDebtDivideExperience(t *testing.T) {
	full := Mastery{Points: 1500, Spent: 500}
	for _, c := range []struct {
		name            string
		m               Mastery
		level, debt, xp int
		lvl, cm, paid   int
	}{
		{"at the cap the share does not count", Mastery{Percent: 0}, 60, 0, 6000, 0, 6000, 0},
		{"at the cap, 40%", Mastery{Percent: 40}, 60, 0, 6000, 0, 6000, 0},
		{"at the cap with a debt, half each", Mastery{Percent: 0}, 60, 100000, 6000, 0, 3000, 3000},
		{"at the cap, a small debt paid off", Mastery{Percent: 0}, 60, 1000, 6000, 0, 5000, 1000},
		{"an odd award: the debt the smaller half", Mastery{}, 60, 100000, 6001, 0, 3001, 3000},
		{"below the cap, the share as before", Mastery{Percent: 25}, 59, 0, 1000, 750, 250, 0},
		{"below the cap at 0%: nothing to the masteries", Mastery{Percent: 0}, 59, 0, 1000, 1000, 0, 0},
		{"below the cap with a debt: half paid, the rest by the share", Mastery{Percent: 25}, 30, 100000, 1000, 375, 125, 500},
		{"masteries full at the cap: their part pays the debt", full, 60, 100000, 6000, 0, 0, 6000},
		{"masteries full, a small debt: the rest to the level", full, 60, 1000, 6000, 5000, 0, 1000},
		{"masteries full, no debt: all to the level", full, 60, 0, 6000, 6000, 0, 0},
		{"a debt below nothing owes nothing", Mastery{}, 60, -50, 6000, 0, 6000, 0},
		{"nothing awarded", Mastery{Percent: 50}, 60, 100, 0, 0, 0, 0},
	} {
		sh := splitXP(c.m, c.level, c.debt, c.xp)
		if sh.Level != c.lvl || sh.Mastery != c.cm || sh.Debt != c.paid {
			t.Errorf("%s: %+v; want level %d, masteries %d, debt %d", c.name, sh, c.lvl, c.cm, c.paid)
		}
		if sh.Level+sh.Mastery+sh.Debt != max(c.xp, 0) {
			t.Errorf("%s: %+v does not add up to %d", c.name, sh, c.xp)
		}
		if sh.Debt > max(c.debt, 0) {
			t.Errorf("%s: paid %d of a debt of %d", c.name, sh.Debt, c.debt)
		}
	}
	// the controls
	if sh := splitXP(Mastery{Percent: 0}, 59, 0, 1000); sh.Mastery != 0 {
		t.Fatalf("the control: a level 59 at 0%% got %d mastery experience", sh.Mastery)
	}
	if sh := splitXP(Mastery{Percent: 0}, 60, 0, 1000); sh.Debt != 0 || sh.Mastery != 1000 {
		t.Fatalf("the control: no debt, %+v", sh)
	}
}

// #grantcm as a GM asked: spent and unspent never past MasteryCap (2000 since
// 2026-11-13) together, the grant unspent. The control: a grant with no cap
// would give it all.
func TestGrantCMFollowsJibsExamples(t *testing.T) {
	for _, c := range []struct {
		m           Mastery
		amount      int
		give, after int
	}{
		{Mastery{Points: 100}, 2000, 1900, 2000},
		{Mastery{Points: 50, Spent: 50}, 2000, 1900, 1950},
		{Mastery{Points: 50, Spent: 50}, 100, 100, 150},
		{Mastery{Points: 0, Spent: 1500}, 10, 10, 10},
		{Mastery{Points: 0, Spent: 2000}, 10, 0, 0},
		{Mastery{}, 2500, 2000, 2000},
	} {
		m := c.m
		if give := grantMastery(&m, c.amount); give != c.give || m.Points != c.after {
			t.Errorf("%+v + %d: gave %d, %d unspent; want %d, %d", c.m, c.amount, give, m.Points, c.give, c.after)
		}
	}
	m := Mastery{Points: 50, Spent: 50}
	if m.Points += 2000; m.Points == 1950 {
		t.Fatal("the control: an uncapped grant must differ")
	}
}

// A kill's experience with a share set: CLIENT is told the points as its
// Recv03 reads them (0x1402, 3, unspent, spent: it announces "You have
// earned N mastery points."), the level the rest (0x0020), and a level
// that moves the stat cap the new cap (0x001C, 400 at 50). The control: no
// share, no 0x1402.
func TestAKillMakesMasteryPointsAndTellsTheCap(t *testing.T) {
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 7), Port: 7101}, 1, 1, 1, 2, true)
	p := &Player{ServerID: 1001, Name: "Mastery", Level: 49, XPInLevel: CharXPDict[49] - 100}
	w.Players[p.ServerID] = p
	s.SetECSEntity(p)
	s.SetCharacterInWorld(true)

	p.Mastery = Mastery{Percent: 50, XP: CMPointXP(1) - 1000}
	w.awardXP(s, p, 4000)
	if p.Mastery.Points != 1 || p.Mastery.XP != 1000 {
		t.Fatalf("mastery %+v, want a point and 1000 toward the next", p.Mastery)
	}
	if p.Level != 50 {
		t.Fatalf("level %d, want 50 (2000 of the 4000 to the level)", p.Level)
	}
	var points, statCap []byte
	for _, m := range s.Queue().PeekPending() {
		d := m.Data()
		switch protocol.GameOpcode(binary.LittleEndian.Uint16(d)) {
		case protocol.OpcodeClassMasteryServer:
			points = d[2:]
		case protocol.OpcodePlayerP44:
			statCap = d[2:]
		}
	}
	if len(points) != 9 || points[0] != 3 || binary.LittleEndian.Uint32(points[1:]) != 1 || binary.LittleEndian.Uint32(points[5:]) != 0 {
		t.Errorf("0x1402: % x, want 03, unspent 1, spent 0", points)
	}
	if len(statCap) != 4 || binary.LittleEndian.Uint32(statCap) != 400 {
		t.Errorf("0x001C: % x, want 400 (level 50)", statCap)
	}

	s.Queue().GetPending()
	p.Mastery.Percent = 0
	w.awardXP(s, p, 4000)
	for _, m := range s.Queue().PeekPending() {
		if protocol.GameOpcode(binary.LittleEndian.Uint16(m.Data())) == protocol.OpcodeClassMasteryServer {
			t.Fatal("the control: with no share, no mastery points")
		}
	}
}

// The gods' blessings give their resists (a GM, F3 20261026-043542: "The
// first ranks gave +5 of the resist for their corresponding god"): Marr's
// arcane, Ro's fire, as EQOA-Data lists them (cmcatalog), each rank's figure
// adding to the ranks' below it as the cap masteries' must for the live 550:
// Marr Blessing 1 and 2 make 15. The control: none bought, none.
func TestTheGodsBlessingsGiveTheirResists(t *testing.T) {
	w := NewWorld()
	all, races := 32767, 2047
	w.SetCMCatalog([]database.CMRankRow{
		{ID: 201, Classes: all, Races: races, Mastery: "Marr Blessing", Rank: 1, Name: "Marr Blessing 1", Cost: 5, Level: 10, Effects: "AR:5", Enabled: true},
		{ID: 202, Classes: all, Races: races, Mastery: "Marr Blessing", Rank: 2, Name: "Marr Blessing 2", Parent: 201, Cost: 10, Level: 20, Effects: "AR:10", Enabled: true},
		{ID: 151, Classes: all, Races: races, Mastery: "Ro Blessing", Rank: 1, Name: "Ro Blessing 1", Cost: 5, Level: 10, Effects: "FR:5", Enabled: true},
	})
	p := &Player{Level: 60}
	resists := func(owned map[int]int) (int, int) {
		p.CMs = owned
		p.refreshCMLocked(w.cms)
		p.RecalcStats(false)
		return p.ArcaneR - PlayerBaseResist, p.FireR - PlayerBaseResist // each over a player's base
	}
	if ar, fr := resists(map[int]int{}); ar != 0 || fr != 0 {
		t.Fatalf("the control: none bought, AR %d FR %d", ar, fr)
	}
	if ar, fr := resists(map[int]int{201: 5}); ar != 5 || fr != 0 {
		t.Errorf("Marr Blessing 1: AR %d FR %d, want 5, 0", ar, fr)
	}
	if ar, fr := resists(map[int]int{201: 5, 202: 10, 151: 5}); ar != 15 || fr != 5 {
		t.Errorf("Marr Blessing 1 and 2, Ro Blessing 1: AR %d FR %d, want 15, 5", ar, fr)
	}
}

// The HUD's bar (BarXP; a GM's petition 1271): below the cap with
// some experience going to the level, the level's; at 100%, or at the cap
// whatever the share, the way to the next mastery point as the same share of
// the level's bar (half a point's experience fills half of it); empty again as
// a point is made, and empty holding MasteryCap points; a GM's level 100 stays
// under the client's 2^31.
func TestTheBarShowsTheWayToTheNextMasteryPoint(t *testing.T) {
	p := &Player{Level: 30, XPInLevel: 12345}
	p.Mastery = Mastery{Points: 10, Spent: 5, Percent: 50}
	if got := p.BarXP(); got != 12345 {
		t.Errorf("level 30 at 50%%: %d, want the level's 12345", got)
	}
	cost := CMPointXP(16)
	half := func(level int) int { return int(int64(ExpForLevel(level+1)) * int64(cost/2) / int64(cost)) }
	p.Mastery.Percent, p.Mastery.XP = 100, cost/2
	if got, want := p.BarXP(), half(30); got != want || want == 0 {
		t.Errorf("level 30 at 100%%, half a point: %d, want %d", got, want)
	}
	p.Level, p.Mastery.Percent = 60, 0
	if got, want := p.BarXP(), half(60); got != want {
		t.Errorf("level 60 at 0%%, half a point: %d, want %d", got, want)
	}
	p.Mastery.XP = 0
	if got := p.BarXP(); got != 0 {
		t.Errorf("a point just made: %d", got)
	}
	p.Mastery = Mastery{Points: MasteryCap, Percent: 100, XP: 999}
	if got := p.BarXP(); got != 0 {
		t.Errorf("holding the cap: %d", got)
	}
	// below the level cap holding its level's cap (#1816): the level's bar
	p.Level, p.XPInLevel = 30, 12345
	p.Mastery = Mastery{Points: 700, Spent: 50, Percent: 100, XP: 999}
	if got := p.BarXP(); got != 12345 {
		t.Errorf("level 30 holding 750 at 100%%: %d, want the level's 12345", got)
	}
	p.Mastery.Spent = 49
	if got := p.BarXP(); got == 12345 || got <= 0 {
		t.Errorf("the control: level 30 holding 749 at 100%%: %d, want the mastery bar", got)
	}
	p.Level, p.Mastery = 100, Mastery{Percent: 100, XP: CMPointXP(1) - 1}
	if got := p.BarXP(); got <= 0 || got > math.MaxInt32 {
		t.Errorf("a GM's level 100, a point all but made: %d", got)
	}
}

// What the client is told of the caps (petition 1375): CLIENT has one m_p44
// for the seven stats and stops a base at it (GetP44Total(-1)), so m_p44 is
// the highest cap and each m_bonus its stat's cap less it; GetP44Total(stat),
// m_p44 + m_bonus, is then each stat's own cap. The controls: holding no rank
// that raises a cap, a character is told what SOE's server told (m_p44 the
// level's, 400 or 350, and no bonus), and a raise of all seven alike is m_p44
// alone.
func TestTheTrainerIsToldEachStatsCap(t *testing.T) {
	for _, level := range []int{45, 60} {
		p := &Player{Level: level}
		if p.TrainerCap() != StatCapBase(level) || p.TrainerBonuses() != [7]int{} {
			t.Errorf("level %d, no raise: m_p44 %d, bonuses %v; want %d and none", level, p.TrainerCap(), p.TrainerBonuses(), StatCapBase(level))
		}
	}
	p := &Player{Level: 60}
	for i, v := range [7]int{150, 25, 45, 220, 25, 25, 25} { // Corsten's raises
		p.CMEffects[cmSlotCap+i] = v
	}
	if p.TrainerCap() != 620 {
		t.Errorf("m_p44 %d, want DEX's 620", p.TrainerCap())
	}
	b := p.TrainerBonuses()
	for i := range 7 {
		if got, want := p.TrainerCap()+b[i], p.StatCapOf(StatStr+Stat(i)); got != want || b[i] > 0 {
			t.Errorf("stat %d: m_p44 + m_bonus = %d, want its cap %d (bonus %d)", i, got, want, b[i])
		}
	}
	all := &Player{Level: 60}
	for i := range 7 {
		all.CMEffects[cmSlotCap+i] = 25 // Godborn
	}
	if all.TrainerCap() != 425 || all.TrainerBonuses() != [7]int{} {
		t.Errorf("Godborn alone: m_p44 %d, bonuses %v; want 425 and none", all.TrainerCap(), all.TrainerBonuses())
	}
}

// A mastery that moves the highest cap tells it (0x001C), where its trainer
// stops a base: a purchase, a removal, a GM's reload. The control: a rank
// raising a cap below the highest, or none, sends no 0x001C.
func TestAMasteryChangeTellsTheTrainersCap(t *testing.T) {
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	all, races := 32767, 2047
	w.SetCMCatalog([]database.CMRankRow{
		{ID: 1, Classes: all, Races: races, Name: "Brawn 1", Cost: 10, Level: 10, Effects: "STR:1,STRMax:15", Enabled: true},
		{ID: 21, Classes: all, Races: races, Name: "Vigor 1", Cost: 10, Level: 10, Effects: "STA:1,STAMax:15", Enabled: true},
		{ID: 3, Classes: all, Races: races, Name: "Plain", Cost: 10, Level: 1, Effects: "STR:5", Enabled: true},
	})
	s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 8), Port: 7102}, 1, 1, 1, 2, true)
	p := &Player{ServerID: 1002, CharServerID: 1002, Name: "Caps", Level: 60, BaseStr: 200, Mastery: Mastery{Points: 100}}
	w.Players[p.ServerID] = p
	s.SetECSEntity(p)
	s.SetCharacterInWorld(true)
	told := func() []uint32 {
		var out []uint32
		for _, m := range s.Queue().GetPending() {
			if d := m.Data(); protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodePlayerP44 {
				out = append(out, binary.LittleEndian.Uint32(d[2:]))
			}
		}
		return out
	}
	if r := w.BuyCM(s, 3, CMKnows{}); r.Refusal != "" {
		t.Fatal(r.Refusal)
	}
	if got := told(); len(got) != 0 {
		t.Errorf("the control: a rank raising no cap told %v", got)
	}
	if r := w.BuyCM(s, 1, CMKnows{}); r.Refusal != "" {
		t.Fatal(r.Refusal)
	}
	if got := told(); len(got) != 1 || got[0] != 415 {
		t.Errorf("Brawn 1 told %v, want [415]", got)
	}
	if r := w.BuyCM(s, 21, CMKnows{}); r.Refusal != "" {
		t.Fatal(r.Refusal)
	}
	if got := told(); len(got) != 0 {
		t.Errorf("the control: Vigor 1 (STA's 415, not past STR's) told %v", got)
	}
	if r := w.RemoveCM(s, 1); r.Refusal != "" {
		t.Fatal(r.Refusal)
	}
	if got := told(); len(got) != 0 {
		t.Errorf("removing Brawn 1 (Vigor's 415 stays the highest) told %v", got)
	}
	if _, ok := w.ReloadCMs(p.CharServerID, nil); !ok {
		t.Fatal("not in the world")
	}
	if got := told(); len(got) != 1 || got[0] != 400 {
		t.Errorf("a GM's reload to none told %v, want [400]", got)
	}
}

// Petition 5386 (Jibrish, 2026-11-21): the cap is the shard's (world.mastery_cap):
// the Live shard's 1500 holds a grant there; unset, 2000.
func TestTheMasteryCapIsTheShards(t *testing.T) {
	t.Cleanup(func() { SetMasteryCap(0) })
	SetMasteryCap(1500)
	m := Mastery{Points: 50, Spent: 50}
	if give := grantMastery(&m, 2000); give != 1400 || m.Points+m.Spent != 1500 {
		t.Errorf("at 1500: gave %d, holding %d", give, m.Points+m.Spent)
	}
	SetMasteryCap(0)
	if MasteryCap != 2000 {
		t.Errorf("unset: %d, want 2000", MasteryCap)
	}
}

// Heirloom petition 2726 (the owner, 2026-11-23: "100% to CMs never levels"):
// below the level cap, all of it given to the masteries and its level's cap of
// points held, an award goes nowhere: the level gets none (it is lost), the
// cap still holds (no point made), a debt is still paid. The controls: a
// lower share at the cap goes to the level (#1816), and level 60 is as ever.
func TestAllToTheMasteriesAtTheCapNeverLevels(t *testing.T) {
	sh := splitXP(Mastery{Percent: 100, Points: 1251}, 46, 0, 6000)
	if sh.Level != 0 || sh.Mastery != 0 || sh.Lost != 6000 {
		t.Fatalf("100%% at level 46 holding 1251: %+v, want all 6000 lost", sh)
	}
	if sh := splitXP(Mastery{Percent: 100, Points: 1150}, 46, 1000, 6000); sh.Debt != 1000 || sh.Level != 0 || sh.Lost != 5000 {
		t.Errorf("with a debt of 1000: %+v, want the debt paid, 5000 lost", sh)
	}
	if sh := splitXP(Mastery{Percent: 99, Points: 1150}, 46, 0, 6000); sh.Level != 6000 || sh.Lost != 0 {
		t.Errorf("the control: 99%% at the cap: %+v, want all to the level", sh)
	}
	if sh := splitXP(Mastery{Percent: 100, Points: 1500, Spent: 500}, 60, 0, 6000); sh.Level != 6000 || sh.Lost != 0 {
		t.Errorf("the control: level 60 at MasteryCap: %+v, as before", sh)
	}
	m := Mastery{Percent: 100, Points: 1150}
	if n := gainMastery(&m, sh.Mastery, 46); n != 0 || m.Points != 1150 {
		t.Errorf("the cap held: %d made, %+v", n, m)
	}
}
