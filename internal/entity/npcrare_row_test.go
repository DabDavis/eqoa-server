package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A placeholder standing as its npcrare rare takes the rare's row's rules
// (row(): RareRow), never its placeholder's: its template, swing, pets, the
// damage formula's row and a kill's OriginalRow. Back as itself it has the
// placeholder's again. Its spot, ServerID, respawn and spawn-only check stay
// the placeholder's. A camp's kinds on a placeholder that is also a camp's
// spawn keep the spot's row, as before. Over rareDB's rows.

const rareCampKind EntityID = 225 // a camp kind of the placeholder rarePH2

// rareRowRig is rareDB with templates on the placeholder's row and the rare's
// row ("#221", "#223"), rarePH2 a camp's spawn of two kinds, and the rare
// rolled on every return.
func rareRowRig(t *testing.T, rareRules bool) (*database.SQLiteDB, *World) {
	t.Helper()
	db := rareDB(t, 10)
	if _, err := db.Exec(`INSERT INTO npcs (id, npc_name, world, x_coord, y_coord, z_coord, facing, modelid, size, npc_level, npc_type, race)
		VALUES (?, 'welahi-nai guard', 0, 2900, 10, 2000, 0, ?, 1.0, 58, 0, '0')`, int(rareCampKind), creatureModel); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO campspawns (npcid, camp, kinds) VALUES (?, 1, 'welahi-nai myrmidon, welahi-nai guard')`, int(rarePH2)); err != nil {
		t.Fatal(err)
	}
	qs := []string{
		`INSERT INTO classtemplates (name, class, hp_pct, abilities) VALUES ('ph row', 0, 50, '[]')`,
		`INSERT INTO classtemplates (name, class, hp_pct, abilities) VALUES ('rare row', 0, 300, '[]')`,
		`INSERT INTO classtemplates (name, class, hp_pct, abilities) VALUES ('unrelated', 0, 150, '[]')`,
		`INSERT INTO npctemplate (name, template) VALUES ('#221', 'ph row'), ('#222', 'ph row')`,
	}
	if rareRules {
		qs = append(qs, `INSERT INTO npctemplate (name, template) VALUES ('#223', 'rare row')`)
	}
	for _, q := range qs {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM npctemplate`)
		db.Exec(`DELETE FROM classtemplates WHERE name IN ('ph row', 'rare row', 'unrelated')`)
	})
	w := rareProcess(t, db)
	if _, err := w.LoadClassTemplates(db); err != nil {
		t.Fatal(err)
	}
	swing := database.NPCSwingRules{ByRow: map[int64]database.NPCSwingRule{int64(rarePH1): {Primary: 11}, int64(rarePH2): {Primary: 11}}}
	pets := []database.NPCPetRow{{Owner: RowKey(rarePH1), Pet: "ph pet", TemplateRow: uint32(rarePlain), Count: 1},
		{Owner: RowKey(rarePH2), Pet: "ph pet", TemplateRow: uint32(rarePlain), Count: 1}}
	if rareRules {
		swing.ByRow[int64(rareOrig)] = database.NPCSwingRule{Primary: 22}
		pets = append(pets, database.NPCPetRow{Owner: RowKey(rareOrig), Pet: "rare pet", TemplateRow: uint32(rareCampKind), Count: 1})
	}
	w.SetNPCSwing(swing)
	w.SetCreaturePets(pets)
	w.SetCorpseTimes(time.Millisecond, time.Millisecond)
	rareRand = func(*World) float64 { return 0 }
	t.Cleanup(func() { rareRand = func(w *World) float64 { return w.campRand().Float64() * 100 } })
	return db, w
}

// rules is what the row-keyed tables give n: its template's name, its swing's
// primary, its pets' name, its formula row.
func rareRules(w *World, n *NPC) (tmpl string, swing int, pet string, row int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n.tmpl != nil {
		tmpl = n.tmpl.Name
	}
	if n.swing.set {
		swing = n.swing.primary
	}
	if rs := w.creaturePetRulesLocked(n); len(rs) > 0 {
		pet = map[EntityID]string{rarePlain: "ph pet", rareCampKind: "rare pet"}[rs[0].Template]
	}
	return tmpl, swing, pet, sideRow(n)
}

func TestARareOnAPlaceholderUsesItsOwnRowsRules(t *testing.T) {
	for _, own := range []bool{false, true} {
		t.Run(map[bool]string{false: "rare without row rules", true: "rare with row rules"}[own], func(t *testing.T) {
			_, w := rareRowRig(t, own)
			ph := w.NPCs[rarePH1]
			if tm, sw, pet, row := rareRules(w, ph); tm != "ph row" || sw != 11 || pet != "ph pet" || row != int(rarePH1) {
				t.Fatalf("the placeholder as itself: %q %d %q %d", tm, sw, pet, row)
			}
			heard := EntityID(0)
			w.mu.Lock()
			w.onKill = append(w.onKill, func(c KillCredit) { heard = c.OriginalRow })
			w.mu.Unlock()

			killAndBack(t, w, rarePH1)
			if ph.Name != "Lord Koreshaa" || ph.ServerID != rarePH1 || ph.X != 2700 || ph.SpawnOnly {
				t.Fatalf("setup: %s id %d at %v (spawn-only %v)", ph.Name, ph.ServerID, ph.X, ph.SpawnOnly)
			}
			wantT, wantS, wantP := "", 0, ""
			if own {
				wantT, wantS, wantP = "rare row", 22, "rare pet"
			}
			if tm, sw, pet, row := rareRules(w, ph); tm != wantT || sw != wantS || pet != wantP || row != int(rareOrig) {
				t.Fatalf("the rare: template %q swing %d pet %q row %d, want %q %d %q %d", tm, sw, pet, row, wantT, wantS, wantP, rareOrig)
			}
			if ph.Row() != rareOrig {
				t.Fatalf("Row (loot, loot categories, the GM's mob details): %d", ph.Row())
			}
			if w.respawnTimeLocked(ph.ServerID) != ph.RespawnTime {
				t.Fatal("the respawn time is not the placeholder's")
			}

			// a GM's #spawn copy of the standing rare: the rare's rules too
			w.mu.Lock()
			c := w.spawnCopyLocked(ph, 3000, 10, 2000, 0, 0)
			w.mu.Unlock()
			if tm, _, pet, row := rareRules(w, c); tm != wantT || pet != wantP || row != int(rareOrig) {
				t.Fatalf("a copy of the rare: %q %q row %d", tm, pet, row)
			}

			// its kill names the rare's row; back as itself, the placeholder's rules
			rareRand = func(*World) float64 { return 99 }
			killAndBack(t, w, rarePH1)
			if own := (func() EntityID {
				w.mu.Lock()
				defer w.mu.Unlock()
				return heard
			})(); own != 0 && own != rareOrig {
				t.Fatalf("the rare's kill named row %d", own)
			}
			if ph.Name != "welahi-nai myrmidon" || ph.RareRow != 0 {
				t.Fatalf("a miss: %s (rare row %d)", ph.Name, ph.RareRow)
			}
			if tm, sw, pet, row := rareRules(w, ph); tm != "ph row" || sw != 11 || pet != "ph pet" || row != int(rarePH1) {
				t.Fatalf("the placeholder back: %q %d %q %d", tm, sw, pet, row)
			}
		})
	}
}

// A kill of the standing rare credits the rare's row (OriginalRow).
func TestARaresKillNamesItsOwnRow(t *testing.T) {
	_, w := rareRowRig(t, true)
	killAndBack(t, w, rarePH1)
	ph := w.NPCs[rarePH1]
	var got EntityID
	w.mu.Lock()
	w.onKill = []KillFunc{func(c KillCredit) { got = c.OriginalRow }}
	p := &Player{ServerID: 9001, CharServerID: 9001, Name: "Hero"}
	ph.Dead, ph.DeathTime = true, time.Now()
	w.creditKillLocked(nil, p, ph)
	w.mu.Unlock()
	if got != rareOrig {
		t.Fatalf("the rare's kill names row %d, want %d", got, rareOrig)
	}
}

// A restart that keeps the players, a GM's reload of unchanged rows and an
// edit of another template leave the standing rare as it is: the rare, its
// own template, its fight and hit points.
func TestAStandingRareKeepsItsRulesThroughRestartsAndReloads(t *testing.T) {
	db, old := rareRowRig(t, true)
	killAndBack(t, old, rarePH1)
	kept := keepFile(t, keptOf(old.KeepNPCs(), rarePH1))

	w := rareProcess(t, db)
	if _, err := w.LoadClassTemplates(db); err != nil {
		t.Fatal(err)
	}
	if res := w.RestoreNPCs(kept); res.Kind != 1 {
		t.Fatalf("restored: %s", res)
	}
	ph := w.NPCs[rarePH1]
	if tm, _, _, row := rareRules(w, ph); ph.Name != "Lord Koreshaa" || tm != "rare row" || row != int(rareOrig) {
		t.Fatalf("after the restart: %s, template %q, row %d", ph.Name, tm, row)
	}
	w.mu.Lock()
	ph.HP = ph.MaxHP / 3
	hp, maxHP := ph.HP, ph.MaxHP
	f := ph.fight()
	w.mu.Unlock()

	if _, _, err := w.ReloadNPCs(database.NewNPCStore(db)); err != nil {
		t.Fatal(err)
	}
	if w.NPCs[rarePH1] != ph || ph.Name != "Lord Koreshaa" || ph.HP != hp || ph.MaxHP != maxHP || ph.tfight != f || ph.RareRow != rareOrig {
		t.Fatalf("after a reload: %s HP %d/%d (want %d/%d), fight kept %v", ph.Name, ph.HP, ph.MaxHP, hp, maxHP, ph.tfight == f)
	}
	if _, err := db.Exec(`UPDATE classtemplates SET hp_pct = 175 WHERE name = 'unrelated'`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.LoadClassTemplates(db); err != nil {
		t.Fatal(err)
	}
	if tm, _, _, _ := rareRules(w, ph); tm != "rare row" || ph.HP != hp || ph.MaxHP != maxHP || ph.tfight != f {
		t.Fatalf("after another template's edit: %q HP %d/%d, fight kept %v", tm, ph.HP, ph.MaxHP, ph.tfight == f)
	}
	// its own template edited: the rare's new figures
	if _, err := db.Exec(`UPDATE classtemplates SET hp_pct = 400 WHERE name = 'rare row'`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.LoadClassTemplates(db); err != nil {
		t.Fatal(err)
	}
	if ph.MaxHP <= maxHP {
		t.Fatalf("its own template raised: max HP %d, was %d", ph.MaxHP, maxHP)
	}
}

// A placeholder that is also a camp's spawn: as its rare, the rare's rules;
// as one of its camp kinds, the spot's row's rules, as before.
func TestACampPlaceholdersRareAndKinds(t *testing.T) {
	_, w := rareRowRig(t, true)
	ph := w.NPCs[rarePH2]
	w.mu.Lock()
	r := w.rares[rarePH2]
	w.makeKindLocked(ph, r.own.rec, r.rare, time.Time{})
	w.mu.Unlock()
	if tm, _, pet, row := rareRules(w, ph); ph.Name != "Lord Koreshaa" || tm != "rare row" || pet != "rare pet" || row != int(rareOrig) {
		t.Fatalf("the camp placeholder's rare: %s %q %q row %d", ph.Name, tm, pet, row)
	}
	w.mu.Lock()
	spot, kind := w.camps.recs[int(rarePH2)], w.camps.recs[int(rareCampKind)]
	if spot == nil || kind == nil {
		w.mu.Unlock()
		t.Fatal("setup: the camp's records")
	}
	w.makeKindLocked(ph, spot.rec, kind, time.Time{})
	w.mu.Unlock()
	if tm, sw, pet, row := rareRules(w, ph); ph.Name != "welahi-nai guard" || ph.RareRow != 0 || tm != "ph row" || sw != 11 || pet != "ph pet" || row != int(rarePH2) {
		t.Fatalf("a camp kind: %s rare row %d, %q %d %q row %d", ph.Name, ph.RareRow, tm, sw, pet, row)
	}
}
