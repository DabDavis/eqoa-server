package database

import (
	"path/filepath"
	"testing"
)

// The snowball boss's count (snowboss.go): written and read back, a thrower's row kept current.
func TestSnowBossCountIsKept(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "eqoa.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO snowboss (npc_id, season) VALUES (7, 'Giant Snowman')`); err != nil {
		t.Fatal(err)
	}
	for i, hits := range []int{3, 9} {
		if err := db.SaveSnowBoss(7, hits+1, 1, 0, []SnowBossHit{{ServerID: 42, Name: "Zed", Hits: hits}}); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	rows, err := db.SnowBosses()
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	b := rows[0]
	if b.NPCID != 7 || b.Needed != 4000000 || b.Taken != 10 || b.Round != 1 || b.Radius != 45 || b.Season != "Giant Snowman" {
		t.Errorf("read %+v", b)
	}
	got, err := db.SnowBossHits(7, 1)
	if err != nil || len(got) != 1 || got[0] != (SnowBossHit{ServerID: 42, Name: "Zed", Hits: 9}) {
		t.Errorf("hits %+v (%v)", got, err)
	}
	if other, _ := db.SnowBossHits(7, 2); len(other) != 0 {
		t.Errorf("the next round: %+v", other)
	}
}
