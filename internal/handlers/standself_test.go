package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Live petition 8752: a PS2 played on lying flat after a respawn. CLIENT's
// Msg005E lays the player's own sprite down and only a new sprite stands, so
// once the client answers the respawn's dump, its own entity comes off channel
// 0 until it has that, and the next write after puts it back.
func TestARespawnedPS2GetsItsOwnFigureAnew(t *testing.T) {
	for _, c := range []struct {
		name  string
		world uint8 // dies in Tunaria, or in Lavastorm: the respawn loads a world
	}{{"the same world", 0}, {"another world", 3}} {
		t.Run(c.name, func(t *testing.T) {
			f, state := downFixture(t, c.world)
			answerDump(t, f)
			if state.GetData()[0] != 0 {
				t.Fatal("the player's own entity is still on channel 0 after the dump's answer")
			}
			// the next writes are dropped until the client has the removal
			f.w.SyncSelfChannels(f.sess)
			if state.GetData()[0] != 0 {
				t.Fatal("a write took the removal's place before the client had it")
			}
			_, seq, _ := state.GenerateXORDelta()
			state.UpdateBaseXor(seq)
			f.w.SyncSelfChannels(f.sess)
			if state.GetData()[0] == 0 {
				t.Fatal("the entity was not put back once the client had the removal")
			}
			if f.sess.SelfDown() {
				t.Error("still marked as lying down")
			}
		})
	}
}

// Our own client stands itself up on the dump: its entity stays put.
func TestOurOwnClientKeepsItsFigureThroughARespawn(t *testing.T) {
	f, state := downFixture(t, 0)
	f.sess.SetOwnClient()
	answerDump(t, f)
	if state.GetData()[0] == 0 {
		t.Error("our client's own entity was taken off channel 0")
	}
	if f.sess.SelfDown() {
		t.Error("still marked as lying down")
	}
}

// A dump answered while the player still lies dead stands nothing: the one
// that brings it back does.
func TestADumpWhileDeadLeavesTheFigureDown(t *testing.T) {
	f := newRespawnFixture(t, 0, 25100, 54, 15500)
	f.w.SyncSelfChannels(f.sess)
	state := f.sess.Connection().GetServerObject(0)
	f.sess.SetSelfDown(true)
	answerDump(t, f)
	if state.GetData()[0] == 0 || !f.sess.SelfDown() {
		t.Errorf("flag %v, entity %d: want the player left as it is, lying", f.sess.SelfDown(), state.GetData()[0])
	}
}

// downFixture is a player a death laid down, respawned, its dump not yet
// answered; state is its channel 0.
func downFixture(t *testing.T, world uint8) (*respawnFixture, *session.StateUpdateData) {
	t.Helper()
	f := newRespawnFixture(t, world, 25100, 54, 15500)
	f.w.SyncSelfChannels(f.sess)
	state := f.sess.Connection().GetServerObject(0)
	f.sess.SetSelfDown(true) // as Msg005E's send does (TestADeathLaysTheFigureDown)
	f.respawnTick(t, f.t0.Add(entity.PlayerRespawnDelay))
	if state.GetData()[0] == 0 {
		t.Fatal("the respawn did not write the player onto channel 0")
	}
	return f, state
}

// answerDump is the client's 0x0014 after a dump.
func answerDump(t *testing.T, f *respawnFixture) {
	t.Helper()
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCharacterInWorld)
	if err := f.h.HandleCharacterInWorld(f.sess, msg); err != nil {
		t.Fatal(err)
	}
}
