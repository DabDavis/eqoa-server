#!/usr/bin/env python3
import contextlib
import io
import sqlite3
import unittest

import icetomb_relic


class RelicInstallTest(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        self.db.row_factory = sqlite3.Row
        self.db.executescript("""
            CREATE TABLE itempattern (
                patternid INTEGER PRIMARY KEY, itemname TEXT, model INTEGER, itemdesc TEXT, itemcost INTEGER,
                trade INTEGER, rent INTEGER, levelreq INTEGER, raceuse INTEGER, classuse INTEGER,
                maxstack INTEGER, maxhp INTEGER, equipslot INTEGER, weapondamage INTEGER, lore INTEGER,
                duration INTEGER, craft INTEGER, weaponproc INTEGER
            );
            INSERT INTO itempattern (patternid,itemname,equipslot,weapondamage,weaponproc) VALUES (1996,'Donor',14,20,12);
            CREATE TABLE charinventory (patternid INTEGER REFERENCES itempattern(patternid));
            CREATE TABLE accountinfo (accountid INTEGER, username TEXT, acctlevel INTEGER);
            INSERT INTO accountinfo VALUES (1,'operator',2);
            CREATE TABLE gm_audit (
                id INTEGER PRIMARY KEY, at TEXT, accountid INTEGER, username TEXT, via TEXT, ip TEXT,
                action TEXT, tbl TEXT, rowkey TEXT, before TEXT, after TEXT, detail TEXT
            );
        """)
        self.relic = {"source_pattern": 1996, "name": "Icetomb Relic Sword", "model": -403032959}
        self.enterContext(contextlib.redirect_stdout(io.StringIO()))

    def apply(self, actor=1):
        with self.db:
            icetomb_relic.install(self.db, self.relic, True, actor)

    def undo(self):
        with self.db:
            icetomb_relic.undo(self.db, self.relic, 1)

    def test_dry_run_and_audited_lifecycle(self):
        icetomb_relic.install(self.db, self.relic, False)
        self.assertFalse(icetomb_relic.has_table(self.db, icetomb_relic.LOG))
        self.assertEqual(self.db.execute("SELECT count(*) FROM itempattern").fetchone()[0], 1)
        with self.assertRaisesRegex(ValueError, "GM account ID"):
            self.apply(None)
        self.assertEqual(self.db.execute("SELECT count(*) FROM itempattern").fetchone()[0], 1)
        self.apply()
        self.apply()
        item = self.db.execute("SELECT * FROM itempattern WHERE itemname=?", (self.relic["name"],)).fetchone()
        self.assertEqual((item["model"], item["equipslot"], item["trade"], item["rent"], item["classuse"], item["weaponproc"]),
                         (-403032959, 15, 1, 0, 0, None))
        self.assertEqual(self.db.execute("SELECT equipslot FROM itempattern WHERE patternid=1996").fetchone()[0], 14)
        self.undo()
        self.undo()
        self.assertEqual([r[0] for r in self.db.execute("SELECT action FROM gm_audit ORDER BY id")], ["insert", "delete"])
        self.assertEqual(self.db.execute("SELECT count(*) FROM itempattern").fetchone()[0], 1)

    def test_undo_preserves_held_or_edited_patterns(self):
        self.apply()
        pattern = self.db.execute("SELECT patternid FROM itempattern WHERE itemname=?", (self.relic["name"],)).fetchone()[0]
        with self.db:
            self.db.execute("INSERT INTO charinventory VALUES (?)", (pattern,))
        with self.assertRaisesRegex(ValueError, "still in an inventory"):
            self.undo()
        with self.db:
            self.db.execute("DELETE FROM charinventory WHERE patternid=?", (pattern,))
            self.db.execute("UPDATE itempattern SET itemcost=10 WHERE patternid=?", (pattern,))
        with self.assertRaisesRegex(ValueError, "changed since install"):
            self.undo()
        self.assertEqual(self.db.execute("SELECT itemcost FROM itempattern WHERE patternid=?", (pattern,)).fetchone()[0], 10)


if __name__ == "__main__":
    unittest.main()
