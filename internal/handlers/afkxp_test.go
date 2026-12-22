package handlers

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A player away opens no corpse, by the macro's attack or its merc; the corpse
// and its items stay, and one new chat line (not the last again) opens it.
func TestNoCorpseOpensForAPlayerAway(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "afk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := newRightsRig(t, 1)
	w := entity.NewWorld()
	r.player.AccountID = 21
	w.Players[r.player.ServerID] = r.player
	r.sess.SetECSEntity(r.player)
	r.h.afkLoot = func(p *entity.Player, id entity.EntityID, died, now time.Time) (string, bool) {
		return w.AFKLootRefused(p, id, died, now)
	}
	now := time.Now()
	w.SetAFKRule(entity.AFKRule{Minutes: 10, BlockLoot: true})
	w.ChatAttends(r.sess, "hail", now.Add(-20*time.Minute))
	w.ChatAttends(r.sess, "hail", now) // a macro's line again
	r.h.OpenCorpse(r.sess, r.npc)
	if opened(r.sess) {
		t.Fatal("a corpse opened for a player away")
	}
	keeper := NewAFKXP(db, w)
	keeper.pass(now)
	rows, err := db.AFKXP(now.Add(-time.Hour), 0, 10)
	if err != nil || len(rows) != 1 || rows[0].LootHeld != 1 || rows[0].Account != 21 {
		t.Fatalf("written: %+v, %v", rows, err)
	}

	// a GM lets the account off
	if err := db.SetAutomationExempt(21, []string{AFKLootFeature}, true, "", "a GM", now); err != nil {
		t.Fatal(err)
	}
	keeper.pass(now)
	if w.AFKLootHeld(r.player, now) {
		t.Fatal("an exempt account is held")
	}
	db.SetAutomationExempt(21, []string{AFKLootFeature}, false, "", "a GM", now)
	keeper.pass(now)
	if !w.AFKLootHeld(r.player, now) {
		t.Fatal("not held once the exemption was taken back")
	}

	w.ChatAttends(r.sess, "back", now)
	r.h.OpenCorpse(r.sess, r.npc)
	if !opened(r.sess) {
		t.Fatal("the corpse stayed closed to a player back")
	}

	// the old go
	if err := db.SaveAFKXP(nil, now.Add(31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rows, _ := db.AFKXP(time.Time{}, 0, 10); len(rows) != 0 {
		t.Fatalf("%d kept past a month", len(rows))
	}
}
