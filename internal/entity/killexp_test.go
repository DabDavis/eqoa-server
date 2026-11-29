package entity

import (
	"encoding/binary"
	"fmt"
	"net"
	"testing"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The game's own experience model (killexp.go, CLIENT viexperience.cpp):
// the reference server's one measured kill is exactly it (a level 2's solo kill of a
// level 2 Orc Pawn: 0x0020 from 6 to 380, 374 = LevelExp(2)); the control is
// the formula this server had, a creature's level x 100 (200 there). The
// level table is CLIENT's ExpForLevel, its upper branch from level 51 (the
// C# table's 189,027,675 at 50 was the lower one's).
func TestAKillIsWorthTheGamesOwnExperience(t *testing.T) {
	if got := groupExp(2, 2, []int{2}); got != 374 {
		t.Fatalf("a level 2's solo kill of a level 2: %d, want Sandstorm's 374", got)
	}
	if old := 2 * 100; old == groupExp(2, 2, []int{2}) {
		t.Fatal("the control: the old level x 100 would match Sandstorm too")
	}
	if ExpForLevel(2) != 424 || CharXPDict[1] != 424 {
		t.Errorf("level 1 to 2: ExpForLevel %d, table %d, want 424", ExpForLevel(2), CharXPDict[1])
	}
	if CharXPDict[50] != 181731870 || CharXPDict[49] != ExpForLevel(50) || CharXPDict[49] != 174625000 {
		t.Errorf("levels 49 and 50 take %d and %d, want 174,625,000 and 181,731,870 (51's upper branch)", CharXPDict[49], CharXPDict[50])
	}
	for l := 1; l < 60; l++ {
		if CharXPDict[l] != ExpForLevel(l+1) {
			t.Errorf("level %d takes %d, CLIENT's bar %d", l, CharXPDict[l], ExpForLevel(l+1))
		}
	}

	// a level 60 on a level 63 alone (a GM's report): LevelExp(63) x 1.15,
	// three mastery points' worth in one kill
	if got := groupExp(63, 60, []int{60}); got != 425820 {
		t.Errorf("a level 60's kill of a level 63: %d, want 425,820", got)
	}
	// grey: below three quarters of the highest level, nothing
	if groupExp(44, 60, []int{60}) != 0 || groupExp(45, 60, []int{60}) == 0 {
		t.Errorf("a level 60 on 44 and 45: %d and %d, want none and some", groupExp(44, 60, []int{60}), groupExp(45, 60, []int{60}))
	}
	// at most three times a member's own level's worth alone: a level 10 on
	// a level 20, 37,044 by the kill, held to 3 x 5,808
	if got := groupExp(20, 10, []int{10}); got != 17424 {
		t.Errorf("a level 10's kill of a level 20: %d, want the cap 17,424", got)
	}
	// a group: the kill worth 1.8 for two, shared by level squared; a member
	// below three quarters of the highest (six under, when nearer) gets none
	if a, b := groupExp(60, 60, []int{60, 60}), groupExp(60, 60, []int{60}); a != 294703 || b != 327448 {
		t.Errorf("two level 60s on a level 60: %d each, alone %d; want 294,703 and 327,448", a, b)
	}
	if got := groupExp(60, 30, []int{60, 30}); got != 0 {
		t.Errorf("a level 30 grouped with a level 60: %d, want none", got)
	}
}

// killWorld is a world with players in a group, each with its session.
type killWorld struct {
	w       *World
	players []*Player
	sess    []*session.Session
}

func newKillWorld(t *testing.T, levels ...int) *killWorld {
	t.Helper()
	k := &killWorld{w: NewWorld()}
	mgr := session.NewManager()
	k.w.SessionManager = mgr
	g := &Group{ID: 9}
	for i, l := range levels {
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 1, byte(i+1)), Port: 7200 + i}, uint32(i+1), 1, 1, 2, true)
		p := &Player{ServerID: EntityID(1001 + i), Name: "Sharer", Level: l, HP: 100, MaxHP: 100, X: 1000, Z: 1000}
		if len(levels) > 1 {
			p.GroupID = g.ID
			g.Members = append(g.Members, p.ServerID)
		}
		k.w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		k.players = append(k.players, p)
		k.sess = append(k.sess, s)
	}
	if len(levels) > 1 {
		if k.w.groups == nil {
			k.w.groups = map[uint32]*Group{}
		}
		k.w.groups[g.ID] = g
	}
	return k
}

// sentOf is what a session was sent: its chat lines and whether a 0x1402
// (mastery points) went.
func sentOf(s *session.Session) (lines []string, points bool) {
	for _, m := range s.Queue().GetPending() {
		d := m.Data()
		switch protocol.GameOpcode(binary.LittleEndian.Uint16(d)) {
		case protocol.OpcodeClientMessage:
			lines = append(lines, chatText(d))
		case protocol.OpcodeClassMasteryServer:
			points = true
		}
	}
	return lines, points
}

// earned is all the experience a player was given: into its levels, toward
// its mastery points (every point's cost and what is toward the next) and to
// its debt.
func earned(p *Player, debtBefore int) int {
	n := p.TotalXP + p.Mastery.XP + debtBefore - p.Debt
	for i := 1; i <= p.Mastery.Points+p.Mastery.Spent; i++ {
		n += CMPointXP(i)
	}
	return n
}

// A kill's experience goes to the killer and the group's members in its
// world within KillShareRange, each GroupExp's share of the members there;
// one away (or in another world) gets none and counts for none. (Level 60s:
// it is all mastery experience, a GM's rule: earned counts it wherever it went.)
func TestAKillIsSharedWithTheGroupNear(t *testing.T) {
	k := newKillWorld(t, 60, 60, 60)
	near, far := k.players[1], k.players[2]
	far.X += KillShareRange + 50
	npc := &NPC{ServerID: 5001, Name: "Froglok", Level: 60, X: 1000, Z: 1000}

	k.w.awardKillXPLocked(k.sess[0], k.players[0], npc)
	want := groupExp(60, 60, []int{60, 60})
	if earned(k.players[0], 0) != want || earned(near, 0) != want {
		t.Fatalf("killer %d, member near %d, want %d each (two sharing)", earned(k.players[0], 0), earned(near, 0), want)
	}
	if earned(far, 0) != 0 {
		t.Errorf("the member %v off got %d", KillShareRange+50, earned(far, 0))
	}

	// the control: alone, the whole of it
	solo := newKillWorld(t, 60)
	solo.w.awardKillXPLocked(solo.sess[0], solo.players[0], npc)
	if got := earned(solo.players[0], 0); got != groupExp(60, 60, []int{60}) || got == want {
		t.Errorf("alone %d, grouped %d", got, want)
	}
}

// A GM's report: a level 60 gets three points from one kill of a level 63
// (425,820: the first three cost 125,000, 125,763 and 126,530), told by
// 0x1402 and the reference server's one line, "You received N class mastery XP.", and
// at the level cap whatever the window's share (a GM's rule, F3
// 20261026-042328: 0% too); the control is a level 59 with no share: the
// level's line and no point.
func TestALevel60KillMakesAMasteryPoint(t *testing.T) {
	k := newKillWorld(t, 60)
	p := k.players[0]
	npc := &NPC{ServerID: 5002, Name: "Froglok Slayer", Level: 63, X: 1000, Z: 1000}
	left := 425820 - CMPointXP(1) - CMPointXP(2) - CMPointXP(3)
	for _, pct := range []int{100, 0} {
		p.Mastery = Mastery{Percent: pct}
		k.w.awardKillXPLocked(k.sess[0], p, npc)
		lines, told := sentOf(k.sess[0])
		if p.Mastery.Points != 3 || p.Mastery.XP != left || left != 48527 || !told {
			t.Fatalf("at %d%%: mastery %+v, told %v; want three points and 48,527 toward the fourth", pct, p.Mastery, told)
		}
		if len(lines) != 1 || lines[0] != "You received 425820 class mastery XP." {
			t.Errorf("at %d%%: the chat %q, want Sandstorm's one line", pct, lines)
		}
	}

	low := newKillWorld(t, 59)
	q := low.players[0]
	low.w.awardKillXPLocked(low.sess[0], q, npc)
	lines, told := sentOf(low.sess[0])
	worth := groupExp(63, 59, []int{59})
	if told || q.Mastery.Points != 0 || len(lines) != 1 || lines[0] != fmt.Sprintf("You receive %d XP.", worth) {
		t.Errorf("the control, a level 59 with no share: %q, told %v, mastery %+v", lines, told, q.Mastery)
	}
}

// While a debt is owed half of each kill pays it, never more than is owed: a
// level 60 owing 100,000 pays it all off out of a 425,820 kill and gets the
// rest as mastery experience, one owing 1,000,000 pays half (212,910) and
// still owes the rest; 0x00D9 tells CLIENT the debt left, and the chat says
// the live game's debt line, then the masteries' share. The control: no
// debt, no 0x00D9.
func TestADebtTakesHalfOfAKill(t *testing.T) {
	npc := &NPC{ServerID: 5003, Name: "Froglok Slayer", Level: 63, X: 1000, Z: 1000}
	debtOf := func(s *session.Session) (int, bool) {
		for _, m := range s.Queue().PeekPending() {
			d := m.Data()
			if protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeExpDebt {
				return int(binary.LittleEndian.Uint32(d[2:])), true
			}
		}
		return 0, false
	}
	for _, c := range []struct {
		debt, paid, left int
		line             string
	}{
		{100000, 100000, 0, "You received 425820 XP. 100000 was paid towards your debt of 100000."},
		{1000000, 212910, 787090, "You received 425820 XP. 212910 was paid towards your debt of 1000000."},
	} {
		k := newKillWorld(t, 60)
		p := k.players[0]
		p.Debt = c.debt
		k.w.awardKillXPLocked(k.sess[0], p, npc)
		sent, ok := debtOf(k.sess[0])
		lines, _ := sentOf(k.sess[0])
		if p.Debt != c.left || !ok || sent != c.left {
			t.Fatalf("a debt of %d: %d owed, 0x00D9 %v %d; want %d", c.debt, p.Debt, ok, sent, c.left)
		}
		if got := earned(p, c.debt); got != 425820 {
			t.Errorf("a debt of %d: %d earned in all, want the kill's 425,820", c.debt, got)
		}
		want := []string{c.line, fmt.Sprintf("You received %d class mastery XP.", 425820-c.paid)}
		if len(lines) != 2 || lines[0] != want[0] || lines[1] != want[1] {
			t.Errorf("a debt of %d: the chat %q, want %q", c.debt, lines, want)
		}
	}

	k := newKillWorld(t, 60)
	k.w.awardKillXPLocked(k.sess[0], k.players[0], npc)
	if _, ok := debtOf(k.sess[0]); ok {
		t.Fatal("the control: no debt, no 0x00D9")
	}
}

// An award that pays a debt says the live game's one line (board 789: two
// live tapes' readings, a level 6 warrior's) and no "You receive N XP.":
// the whole award, what paid the debt, the debt before it. The control:
// with no debt, "You receive N XP." alone.
func TestADebtAwardSaysTheLiveLine(t *testing.T) {
	for _, c := range []struct {
		debt, xp int
		want     string
	}{
		{2195, 2195, "You received 2195 XP. 1097 was paid towards your debt of 2195."},
		{58, 576, "You received 576 XP. 58 was paid towards your debt of 58."},
		{0, 576, "You receive 576 XP."},
	} {
		k := newKillWorld(t, 6)
		p := k.players[0]
		p.Debt = c.debt
		k.w.awardXP(k.sess[0], p, c.xp)
		if lines, _ := sentOf(k.sess[0]); len(lines) != 1 || lines[0] != c.want {
			t.Errorf("%d XP with %d owed: %q, want %q", c.xp, c.debt, lines, c.want)
		}
	}
}

// A kill worth nothing to a player says "You receive 0 XP." once (board 813:
// a level 5's rats, filmed): a level 20's level 5 rat. The control: a kill
// worth something says its own line, and no 0 XP line.
func TestAKillWorthNothingSaysZero(t *testing.T) {
	rat := &NPC{ServerID: 5004, Name: "a rat", Level: 5, X: 1000, Z: 1000}
	k := newKillWorld(t, 20)
	p := k.players[0]
	k.w.awardKillXPLocked(k.sess[0], p, rat)
	if lines, _ := sentOf(k.sess[0]); len(lines) != 1 || lines[0] != "You receive 0 XP." {
		t.Errorf("a level 20's rat: %q", lines)
	}
	k = newKillWorld(t, 5)
	k.w.awardKillXPLocked(k.sess[0], k.players[0], rat)
	if lines, _ := sentOf(k.sess[0]); len(lines) != 1 || lines[0] == "You receive 0 XP." {
		t.Errorf("the control, a level 5's rat: %q", lines)
	}
}

// Live petition 5717: a kill credited to the group's most damaging member
// (killcredit.go), who had died in the fight and stood up at a spiritmaster far
// off, gave that member its share there. The killer is held to the range as the
// rest are: the members by the kill share it, the one away gets none and counts
// for none.
func TestAKillCreditedToAFarMemberGivesItNothing(t *testing.T) {
	k := newKillWorld(t, 60, 60, 60)
	credited, a, b := k.players[0], k.players[1], k.players[2]
	credited.X += 5000 // at its spiritmaster
	npc := &NPC{ServerID: 5002, Name: "cutthroat", Level: 60, X: 1000, Z: 1000}

	k.w.awardKillXPLocked(k.sess[0], credited, npc)
	if got := earned(credited, 0); got != 0 {
		t.Errorf("the credited member 5000 off got %d", got)
	}
	want := groupExp(60, 60, []int{60, 60})
	if earned(a, 0) != want || earned(b, 0) != want {
		t.Errorf("members by the kill %d and %d, want %d each (two sharing)", earned(a, 0), earned(b, 0), want)
	}

	// the control: the credited member by the kill shares it with them
	k2 := newKillWorld(t, 60, 60, 60)
	k2.w.awardKillXPLocked(k2.sess[0], k2.players[0], npc)
	if want3 := groupExp(60, 60, []int{60, 60, 60}); earned(k2.players[0], 0) != want3 {
		t.Errorf("credited member by the kill %d, want %d", earned(k2.players[0], 0), want3)
	}
}
