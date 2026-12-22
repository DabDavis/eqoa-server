package entity

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
)

// missLines is how often the fight's player was told its target is too far.
func missLines(f *fight) int {
	n := 0
	for _, m := range f.sess.Queue().PeekPending() {
		if opOfMsg(m.Data()) == protocol.OpcodeColoredChat && chatText(m.Data()) == swingTooFar {
			n++
		}
	}
	return n
}

// logged runs do and returns what it logged.
func logged(t *testing.T, do func()) string {
	t.Helper()
	var b bytes.Buffer
	old := log.Writer()
	log.SetOutput(&b)
	defer log.SetOutput(old)
	do()
	return b.String()
}

// A client's 0x00D8s, one every 2 s: the first is told and logged at once with
// where the server has the two, the next only swingMissEvery later, the ones
// between counted; another target is told at once.
func TestASwingOutOfReachIsToldAndLogged(t *testing.T) {
	f := newFight(t)
	f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0)
	f.p.AutoAttack = true
	f.npc.X = 110 // 10 off
	miss := func(at time.Duration) string {
		return logged(t, func() { f.w.SwingOutOfReach(f.sess, f.t0.Add(at)) })
	}
	if line := miss(0); missLines(f) != 1 || !strings.Contains(line, "too far by its client: here 10.00 off, reach 4.50, out of reach") {
		t.Fatalf("the first miss: told %d times, logged %q", missLines(f), line)
	}
	if line := miss(2*time.Second) + miss(4*time.Second); missLines(f) != 1 || line != "" {
		t.Fatalf("within swingMissEvery: told %d times, logged %q", missLines(f), line)
	}
	if line := miss(6 * time.Second); missLines(f) != 2 || !strings.Contains(line, "(and 2 more since the last line)") {
		t.Fatalf("after swingMissEvery: told %d times, logged %q", missLines(f), line)
	}
	f.p.swingMiss.target = 9999 // the last miss was at another creature
	if miss(7 * time.Second); missLines(f) != 3 {
		t.Fatal("a miss at a new target was not told at once")
	}
	if len(f.damage(t)) != 0 || f.p.AttackTarget == 0 {
		t.Fatal("being told changed the fight")
	}
}

// A client that finds a creature out of reach where the server has it beside the
// player: the line says so.
func TestAMissTheServerHasInReachSaysSo(t *testing.T) {
	f := newFight(t)
	f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0)
	line := logged(t, func() { f.w.SwingOutOfReach(f.sess, f.t0) })
	if missLines(f) != 1 || !strings.Contains(line, "here 2.00 off, reach 4.50, in reach") {
		t.Fatalf("told %d times, logged %q", missLines(f), line)
	}
}

// No 0x00D8 (the client had the target in reach) and the hit out of the server's:
// told once for the round, not for each of its hits, and nothing lands.
func TestAHitOutOfTheServersReachIsTold(t *testing.T) {
	f := newFight(t)
	f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0)
	f.p.AutoAttack = true
	f.npc.X = 110
	line := logged(t, func() {
		for at := 250 * time.Millisecond; at <= 3*time.Second; at += 50 * time.Millisecond {
			f.tick(at)
		}
	})
	if missLines(f) != 1 || strings.Count(line, "missed, too far by the server") != 1 || len(f.damage(t)) != 0 {
		t.Fatalf("told %d times, %d hits, logged %q", missLines(f), len(f.damage(t)), line)
	}
}

// What is not told: swings that land, a ranged swing (logged alone: the client says
// it itself), a dead target, and a 0x00D8 with no fight on.
func TestSwingsNotToldAsMisses(t *testing.T) {
	f := newFight(t)
	f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0)
	f.p.AutoAttack = true
	line := logged(t, func() {
		for at := 250 * time.Millisecond; at <= 9*time.Second; at += 50 * time.Millisecond {
			f.tick(at)
		}
	})
	if len(f.damage(t)) < 5 || missLines(f) != 0 || strings.Contains(line, "missed") {
		t.Fatalf("in reach: %d hits, told %d times", len(f.damage(t)), missLines(f))
	}

	f = newFight(t)
	f.w.EngageAttack(f.sess, f.npcID, Swing{Kind: swingRange4, Delay: 5 * time.Second, Reach: 20}, f.t0)
	f.npc.X = 160
	line = logged(t, func() { f.w.SwingOutOfReach(f.sess, f.t0) })
	if missLines(f) != 0 || !strings.Contains(line, "missed") {
		t.Fatalf("a bow: told %d times, logged %q", missLines(f), line)
	}

	f = newFight(t)
	f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0)
	f.npc.Dead = true
	f.w.SwingOutOfReach(f.sess, f.t0)
	f = newFight(t)
	f.w.SwingOutOfReach(f.sess, f.t0)
	if missLines(f) != 0 {
		t.Fatal("told with no fight on")
	}
}
