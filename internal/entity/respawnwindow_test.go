package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// the owner, 2026-12-03: the raid bosses (Archon Vetash and Aereth, Dynmath the Tyrant, Kratas, the
// Thulite Golem) come back "at a random 7-11 h". npcrespawn.max_seconds above seconds is a
// window: each death's time is drawn in it, the same death always the same time, and the
// corpse system waits exactly that. A row with no window, or a max not above its seconds,
// is its seconds as before.
func TestARespawnWindowDrawsEachDeathsTime(t *testing.T) {
	db, err := database.NewSQLite(t.TempDir() + "/respawn.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO npcrespawn (npc_row, seconds, max_seconds) VALUES
		(501, 25200, 39600), (502, 32400, 0), (503, 600, 300)`); err != nil {
		t.Fatal(err)
	}
	w := NewWorld()
	w.SetCorpseTimes(0, 60*time.Second)
	boss, fixed, backwards := &NPC{ServerID: 501, Name: "Kratas"}, &NPC{ServerID: 502, Name: "Thulite Golem"}, &NPC{ServerID: 503, Name: "rat"}
	for _, n := range []*NPC{boss, fixed, backwards} {
		w.NPCs[n.ServerID] = n
	}
	if n, err := w.LoadRespawnRules(db); err != nil || n != 3 {
		t.Fatalf("read %d rows (%v), want 3", n, err)
	}
	if boss.RespawnTime != 7*time.Hour || boss.RespawnMax != 11*time.Hour {
		t.Fatalf("the boss's window %v-%v, want 7h-11h", boss.RespawnTime, boss.RespawnMax)
	}
	if backwards.RespawnMax != 0 {
		t.Errorf("a max below its seconds: window to %v, want none", backwards.RespawnMax)
	}

	died := time.Unix(1_800_000_000, 0)
	lo, hi := 11*time.Hour, time.Duration(0)
	seen := map[time.Duration]bool{}
	for i := 0; i < 400; i++ {
		boss.DeathTime = died.Add(time.Duration(i) * 37 * time.Minute)
		d := boss.respawnDue()
		if d != boss.respawnDue() {
			t.Fatalf("death %d: two answers for one death", i)
		}
		if d < 7*time.Hour || d >= 11*time.Hour {
			t.Fatalf("death %d: back in %v, outside 7h-11h", i, d)
		}
		lo, hi = min(lo, d), max(hi, d)
		seen[d.Round(time.Hour)] = true
		fixed.DeathTime, backwards.DeathTime = boss.DeathTime, boss.DeathTime
		if fixed.respawnDue() != 9*time.Hour || backwards.respawnDue() != 10*time.Minute {
			t.Fatalf("death %d: fixed rows back in %v and %v, want 9h and 10m", i, fixed.respawnDue(), backwards.respawnDue())
		}
	}
	if lo > 7*time.Hour+20*time.Minute || hi < 11*time.Hour-20*time.Minute || len(seen) < 5 {
		t.Errorf("400 deaths spread %v to %v over %d hours, want the whole window", lo, hi, len(seen))
	}

	// the corpse system waits this death's own time, no more and no less
	w.mu.Lock()
	defer w.mu.Unlock()
	boss.Dead, boss.HP, boss.MaxHP = true, 0, 10
	boss.DeathTime = died
	gone := died.Add(time.Minute)
	boss.CorpseGone = gone
	due := boss.respawnDue()
	w.sets.corpse.add(boss)
	w.corpseSystem(gone.Add(due - time.Second))
	if !boss.Dead {
		t.Fatalf("back a second before its drawn %v", due)
	}
	w.corpseSystem(gone.Add(due + time.Second))
	if boss.Dead {
		t.Errorf("not back a second after its drawn %v", due)
	}
}
