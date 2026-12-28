package entity

import (
	"testing"

	"github.com/eqoa/server/internal/session"
)

// rigChecksOff turns this package's tests' own checks off for a rig's
// figures (the sets' full scans, the class keys made again), back at the
// end of the test.
func rigChecksOff(tb testing.TB) {
	sets, keys, view, world, find, kind := npcSetsCheck, npcKeyCheck, chanViewCheck, npcWorldCheck, npcFindCheck, moveKindCheck
	pets := petChoiceSeen
	npcSetsCheck, npcKeyCheck, chanViewCheck, npcWorldCheck, npcFindCheck, moveKindCheck = false, false, false, false, false, false
	petChoiceSeen = nil
	session.SetBaseCheck(false)
	tb.Cleanup(func() {
		npcSetsCheck, npcKeyCheck, chanViewCheck, npcWorldCheck, npcFindCheck, moveKindCheck = sets, keys, view, world, find, kind
		petChoiceSeen = pets
		session.SetBaseCheck(true)
	})
}

// rigChecksOn turns back on the checks of the work the rig measures (not
// the sets' full scans, which would only cost).
func rigChecksOn(tb testing.TB) {
	npcKeyCheck = true
	chanViewCheck = true
	npcWorldCheck = true
	moveKindCheck = true
	session.SetBaseCheck(true)
}
