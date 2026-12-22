package entity

import (
	"testing"

	"github.com/eqoa/server/internal/session"
)

// rigChecksOff turns this package's tests' own checks off for a rig's
// figures (the sets' full scans, the class keys made again), back at the
// end of the test.
func rigChecksOff(tb testing.TB) {
	sets, keys, view, roam, find, kind := npcSetsCheck, npcKeyCheck, chanViewCheck, roamKnownCheck, npcFindCheck, moveKindCheck
	npcSetsCheck, npcKeyCheck, chanViewCheck, roamKnownCheck, npcFindCheck, moveKindCheck = false, false, false, false, false, false
	session.SetBaseCheck(false)
	tb.Cleanup(func() {
		npcSetsCheck, npcKeyCheck, chanViewCheck, roamKnownCheck, npcFindCheck, moveKindCheck = sets, keys, view, roam, find, kind
		session.SetBaseCheck(true)
	})
}

// rigChecksOn turns back on the checks of the work the rig measures (not
// the sets' full scans, which would only cost).
func rigChecksOn(tb testing.TB) {
	npcKeyCheck = true
	chanViewCheck = true
	roamKnownCheck = true
	moveKindCheck = true
	session.SetBaseCheck(true)
}
