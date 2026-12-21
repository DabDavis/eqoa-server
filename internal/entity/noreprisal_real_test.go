package entity

import (
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// Tallon Zek's camp on the real ground (EQOA_GROUND_DIR; skipped without it), the sentry and its summoner
// where Live's log had them on 2026-12-21, the pillar between: holding its post it gives up and is whole;
// free to run, it goes round the pillar and reaches him.
func TestRealSentryAndTheSummonerBehindThePillar(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names a baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for _, holds := range []bool{true, false} {
		c := summonerFight(t, g, holds, 4717.1, 218.3)
		c.p.Z, c.p.World = 7648.7, 5
		n := c.npc
		n.World, n.X, n.Y, n.Z = 5, 4715.1, 218.25, 7633.3
		n.SpawnX, n.SpawnY, n.SpawnZ = n.X, n.Y, n.Z
		if c.w.inSightLocked(5, n.X, n.Y, n.Z, c.p.X, c.p.Y, c.p.Z) {
			t.Fatal("nothing between them: is it world 5's ground?")
		}
		reached := false
		at := c.sendPets(0, 0, 40*time.Second, func(time.Duration) {
			reached = reached || distXZ(n.X, n.Z, c.p.X, c.p.Z) <= npcReach(n)
		})
		if holds && (at < 0 || n.HP != n.MaxHP) {
			t.Errorf("holding its post: gave up at %v with %d of %d hit points", at, n.HP, n.MaxHP)
		}
		if !holds && (at >= 0 || !reached) {
			t.Errorf("free to run: gave up at %v, reached him %v", at, reached)
		}
	}
}
