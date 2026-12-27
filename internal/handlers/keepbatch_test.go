package handlers

import (
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// keptHero is the session of keepDB's character as a restart puts it back,
// its client one that shows the characters' looks.
func keptHero(t *testing.T, sm *session.Manager, port int) *session.Session {
	t.Helper()
	k := session.Kept{Addr: (&net.UDPAddr{IP: net.IPv4(203, 0, 113, 7), Port: port}).String(), InstanceID: uint32(port), SessionID: 500000007,
		ClientEndpoint: 7, ServerEndpoint: 1, State: session.StateInGame, HasInstance: true, DidServerInitiate: true,
		CharacterInWorld: true, InGame: true, AccountID: 3, CharServerID: 7, PlayerObjectID: 500000007, RaceLooks: true}
	rs, err := sm.Resume(k)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// What the characters a restart puts back share waits for the last of them:
// the looks go to a client once, at the end. The control: outside a restart
// they go with the character.
func TestAResumeReadsWhatItsCharactersShareOnce(t *testing.T) {
	db := keepDB(t)
	_, _, sm := keepProcess(t, db)
	kp := entity.KeptPlayer{CharServerID: 7, Name: "Hero"}

	alone := keptHero(t, sm, 5007)
	if _, err := ResumeCharacter(alone, KeptExtras{}, kp, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := queuedOpcodes(alone)[protocol.OpcodeRaceLooks]; n != 1 {
		t.Fatalf("outside a restart: %d lists of looks", n)
	}

	end := BeginResume()
	first := keptHero(t, sm, 5008)
	if _, err := ResumeCharacter(first, KeptExtras{}, kp, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := queuedOpcodes(first)[protocol.OpcodeRaceLooks]; n != 0 {
		t.Fatalf("before the others are back: %d lists of looks", n)
	}
	end()
	if n := queuedOpcodes(first)[protocol.OpcodeRaceLooks]; n != 1 {
		t.Fatalf("with everyone back: %d lists of looks", n)
	}
	end() // a second end is nothing
	if n := queuedOpcodes(first)[protocol.OpcodeRaceLooks]; n != 1 || resumeBatch.Load() != nil {
		t.Fatalf("ended twice: %d lists of looks", n)
	}
}

// The quests' passes wait while a restart puts its characters back, and go on
// with the last hold let go; a kill told meanwhile is worked all the same.
func TestTheQuestsPassesWaitForAResume(t *testing.T) {
	q := &QuestEngine{kills: newKillQueue("Quests"), wake: make(chan struct{}, 1)}
	ran := 0
	pass := func() { ran++ }
	q.passes(pass)
	one, two := q.HoldPasses(), q.HoldPasses()
	q.passes(pass, pass)
	one()
	one() // let go once, however often it is called
	q.passes(pass)
	if ran != 1 {
		t.Fatalf("%d passes ran under a hold", ran-1)
	}
	select {
	case <-q.wake:
		t.Fatal("woken before the last hold is let go")
	default:
	}
	two()
	select {
	case <-q.wake:
	default:
		t.Fatal("not woken by the last hold")
	}
	q.passes(pass)
	if ran != 2 {
		t.Fatal("the passes did not go on")
	}
	// a hold begun during a pass ends the round after it
	q.passes(func() { ran++; q.HoldPasses() }, pass)
	if ran != 3 {
		t.Fatalf("a round went on past a hold: %d", ran)
	}
}

// The server's words about its own update come in a colour of their own (Live
// petition 7405).
func TestTheUpdatesLinesHaveTheirOwnColour(t *testing.T) {
	db := keepDB(t)
	_, _, sm := keepProcess(t, db)
	rs := keptHero(t, sm, 5007)
	if _, err := ResumeCharacter(rs, KeptExtras{}, entity.KeptPlayer{CharServerID: 7, Name: "Hero"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !ResumeDump(rs, false) {
		t.Fatal("no dump")
	}
	for _, l := range heard(t, rs) {
		if l.text == ResumeLine {
			if l.op != protocol.OpcodeColoredChat || l.rgb != updateRGB {
				t.Fatalf("said by %v in %v", l.op, l.rgb)
			}
			return
		}
	}
	t.Fatal("the line was not said")
}
