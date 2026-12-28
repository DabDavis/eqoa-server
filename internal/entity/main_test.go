package entity

import (
	"os"
	"testing"

	"github.com/eqoa/server/internal/session"
)

// TestMain runs the package's tests with the NPC sets checked, then removes
// what they shared: the pets' database (pettemplate_test.go).
func TestMain(m *testing.M) {
	// every set-based system checks its set against the whole NPC map, so a
	// change of an NPC's state made without its hook fails here (npcsets.go;
	// EQOA_CHECK_NPC_SETS=log lists them all instead)
	npcSetsCheck = true
	// every NPC class key kept is checked against one made afresh (npckey.go)
	npcKeyCheck = true
	// every channel is checked against a record made afresh at each pass's
	// end (chancache.go)
	chanViewCheck = true
	// every view on the ticks VisibilityTickInterval apart, which a scene's
	// ticks are counted by (tickpar_passes.go); viewspread_test.go turns it on
	viewSpread = false
	// every NPC's word that it is in the world is checked against the map
	// (npcsets.go's inWorldLocked)
	npcWorldCheck = true
	// what the tables say of an NPC's walk, kept on it, is checked against
	// them at each use (movement.go)
	moveKindCheck = true
	// every NPC filed by name and spawn is checked against the map at each
	// question put to the filing (npcfind.go)
	npcFindCheck = true
	// every pet's choice of a fight is checked against a look round every
	// creature near its owner (petfoes.go)
	petChoiceSeen = checkPetChoice
	// every channel's kept compare with its base is checked against a fresh
	// one (session.StateUpdateData.GenerateXORDelta)
	session.SetBaseCheck(true)
	// every scene's channel and view passes split across the tick's workers,
	// a session or more (tickpar.go); TestTickParallelIsSerial holds both
	// ways equal
	tickParMin = 1
	// and every scene's wander, a creature or more (roam.go);
	// TestRoamSplitIsSerial holds both ways equal
	roamParMin = 1
	code := m.Run()
	if petFixture.db != nil {
		petFixture.db.Close()
	}
	if petFixture.dir != "" {
		os.RemoveAll(petFixture.dir)
	}
	if keepFixture.db != nil {
		keepFixture.db.Close()
	}
	if keepFixture.dir != "" {
		os.RemoveAll(keepFixture.dir)
	}
	os.Exit(code)
}
