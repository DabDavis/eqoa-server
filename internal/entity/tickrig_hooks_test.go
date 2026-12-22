package entity

import (
	"testing"

	"github.com/eqoa/server/internal/session"
)

// rigChecksOff turns this package's tests' own checks off for a rig's
// figures (the sets' full scans, the class keys made again), back at the
// end of the test.
func rigChecksOff(tb testing.TB) {
	sets, keys, view, roam, find := npcSetsCheck, npcKeyCheck, chanViewCheck, roamKnownCheck, npcFindCheck
	npcSetsCheck, npcKeyCheck, chanViewCheck, roamKnownCheck, npcFindCheck = false, false, false, false, false
	session.SetBaseCheck(false)
	tb.Cleanup(func() {
		npcSetsCheck, npcKeyCheck, chanViewCheck, roamKnownCheck, npcFindCheck = sets, keys, view, roam, find
		session.SetBaseCheck(true)
	})
}

// rigChecksOn turns back on the checks of the work the rig measures (not
// the sets' full scans, which would only cost).
func rigChecksOn(tb testing.TB) {
	npcKeyCheck = true
	chanViewCheck = true
	roamKnownCheck = true
	session.SetBaseCheck(true)
}
