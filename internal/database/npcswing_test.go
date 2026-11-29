package database

import "testing"

// npcswing's rows as the world reads them: a name's (its NPCClassKey) and a row's ("#id"); a row of a bad key, a type
// past 10 or below -1, or both hands -1 is skipped.
func TestNPCSwingRows(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/swing.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, r := range []struct {
		key  string
		p, s int
	}{{"Orc Warrior$", 2, -1}, {"#5001", 3, 7}, {"#x", 2, -1}, {"bad type", 11, -1}, {"both own", -1, -1}, {"low", -2, 1}} {
		if _, err := db.Exec(`INSERT INTO npcswing (npc, primary_type, secondary_type) VALUES (?, ?, ?)`, r.key, r.p, r.s); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.NPCSwing()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ByName) != 1 || got.ByName["orc warrior"] != (NPCSwingRule{2, -1}) || len(got.ByRow) != 1 || got.ByRow[5001] != (NPCSwingRule{3, 7}) {
		t.Errorf("read %+v", got)
	}
}
