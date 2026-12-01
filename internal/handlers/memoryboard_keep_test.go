package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A session that comes through a restart without its answer to the Board of Memories' window is offered the window
// again (a server from before the answer was kept wrote it down); one that comes with it keeps its window, and
// is not asked (the GM Jibrish, 2026-12-01: "now it uses dialogue box which is way worse").
func TestTheBoardsWindowComesThroughARestart(t *testing.T) {
	was := memoryBoards.Load()
	t.Cleanup(func() { memoryBoards.Store(was) })
	db := keepDB(t)
	for _, old := range []bool{false, true} {
		_, gw, sm := keepProcess(t, db)
		NewMemoryBoard(gw, db, nil).RegisterHandlers(NewRegistry())
		rs, err := sm.Resume(session.Kept{Addr: "203.0.113.7:5007", InstanceID: 7, SessionID: 500000007, ClientEndpoint: 7, ServerEndpoint: 1,
			State: session.StateInGame, HasInstance: true, DidServerInitiate: true, CharacterInWorld: true, InGame: true,
			AccountID: 3, CharServerID: 7, PlayerObjectID: 500000007, MemoryBoard: !old, MemoryForm: !old})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ResumeCharacter(rs, KeptExtras{}, entity.KeptPlayer{CharServerID: 7, Name: "Hero"}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got := queued(rs, protocol.OpcodeMemoryBoard); rs.MemoryBoard() == old || rs.MemoryForm() == old || (len(got) == 1) != old {
			t.Errorf("an older server's %v: window %v, form %v, offered % X", old, rs.MemoryBoard(), rs.MemoryForm(), got)
		}
	}
}
