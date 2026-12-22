package database

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/eqoa/server/internal/content"
)

func contentDB(t *testing.T) *SQLiteDB {
	t.Helper()
	db, err := NewSQLite(filepath.Join(t.TempDir(), "content.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestContentPacksAndLocks(t *testing.T) {
	db := contentDB(t)
	if s, warn, err := db.ContentSet(); s != nil || warn != nil || err != nil {
		t.Fatalf("a fresh database locks %v (%v, %v)", s, warn, err)
	}
	if _, err := db.Exec(`INSERT INTO contentpacks (pack, title, locked, sort) VALUES ('b', 'Second', 0, 2), ('a', 'First', 1, 1);
		INSERT INTO contentlocks (pack, kind, ref) VALUES ('a', 'world', 2), ('a', 'level', 50), ('a', 'cm', 7), ('b', 'world', 1), ('gone', 'npc', 3)`); err != nil {
		t.Fatal(err)
	}
	set, warn, err := db.ContentSet()
	if err != nil || len(warn) != 2 {
		t.Fatalf("warnings %q, %v: a kind there is none of and a pack of no row lock nothing, said", warn, err)
	}
	if len(set.Refs(content.World)) != 1 || set.Refs(content.World)[2] != "First" || set.Refs(content.NPC) != nil {
		t.Fatalf("locked %v", set)
	}
	packs, err := db.ContentPacks()
	if err != nil || len(packs) != 2 || packs[0].Pack != "a" || !packs[0].Locked || packs[0].LevelCap != 50 || packs[0].Counts[content.World] != 1 || packs[1].Locked {
		t.Fatalf("packs %+v, %v", packs, err)
	}

	who := GMEdit{AccountID: 1, Username: "gina", Via: "game"}
	p, changed, audit, err := db.SetContentPack(who, "a", false)
	if err != nil || !changed || audit == 0 || p.Locked || p.ChangedBy != "gina" || p.Changed == "" {
		t.Fatalf("unlock: %+v %v %d %v", p, changed, audit, err)
	}
	if _, changed, _, err := db.SetContentPack(who, "a", false); changed || err != nil {
		t.Fatal("unlocked already")
	}
	if _, _, _, err := db.SetContentPack(who, "none", true); !errors.Is(err, ErrNoContentPack) {
		t.Fatal(err)
	}
	if set, _, _ := db.ContentSet(); set != nil {
		t.Fatal("nothing is locked now")
	}
	if changed, _, err := db.SetContentLock(who, "b", content.Item, 9, true); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if changed, _, err := db.SetContentLock(who, "b", content.Item, 9, true); changed || err != nil {
		t.Fatal("there already")
	}
	if changed, _, err := db.SetContentLock(who, "b", content.World, 1, false); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if locks, n, err := db.ContentLocksOf("b", "", 10); err != nil || n != 1 || locks[0].Ref != 9 {
		t.Fatal(locks, n, err)
	}
	var lines int
	if err := db.QueryRow(`SELECT COUNT(*) FROM gm_audit WHERE tbl IN ('contentpacks', 'contentlocks') AND username = 'gina'`).Scan(&lines); err != nil || lines != 3 {
		t.Fatal("audit lines", lines, err)
	}
}

// A feature is kept by its name: read, listed, counted, added and taken out by
// it, with its abilities locked as spells are; a name there is none of locks
// nothing and is said.
func TestAContentLockOfAFeature(t *testing.T) {
	db := contentDB(t)
	if _, err := db.Exec(`INSERT INTO contentpacks (pack, title, locked) VALUES ('w', 'Weres', 1);
		INSERT INTO contentlocks (pack, kind, ref) VALUES ('w', 'feature', 'were'), ('w', 'feature', 'ghoul'), ('w', 'npc', 3);`); err != nil {
		t.Fatal(err)
	}
	for id, sp := range map[int][2]string{991820: {"Ratwere", "Assume the form of the ratwere."},
		760002: {"Vampire Form", "Assume the form of a vampire."}, 990055: {"Endure Fire", "Fire resistance."}} {
		if _, err := db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
			VALUES (?, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, ?, ?)`, id, sp[0], sp[1]); err != nil {
			t.Fatal(err)
		}
	}
	set, warn, err := db.ContentSet()
	if err != nil || len(warn) != 1 || set.Refs(content.Feature)[content.Were] != "Weres" {
		t.Fatalf("%v, warnings %q, %v", set, warn, err)
	}
	if !set.FeatureSpell(991820) || set.FeatureSpell(760002) || set.FeatureSpell(990055) || set.Refs(content.Spell)[991820] != "Weres" {
		t.Error("the weres' lock is not on their form alone")
	}
	if packs, err := db.ContentPacks(); err != nil || packs[0].Counts[content.Feature] != 2 {
		t.Fatal(packs, err)
	}
	who := GMEdit{AccountID: 1, Username: "gina", Via: "game"}
	if changed, _, err := db.SetContentLock(who, "w", content.Feature, content.Vampire, true); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if set, _, _ = db.ContentSet(); !set.FeatureSpell(760002) {
		t.Error("the vampires' lock is not on their form")
	}
	if changed, _, err := db.SetContentLock(who, "w", content.Feature, content.Were, false); !changed || err != nil {
		t.Fatal(changed, err)
	}
	locks, n, err := db.ContentLocksOf("w", content.Feature, 10)
	if err != nil || n != 2 || len(locks) != 1 || locks[0].Ref != content.Vampire || db.ContentRefName(content.Feature, content.Vampire) != "vampire" {
		t.Fatal(locks, n, err)
	}
}
