#!/usr/bin/env python3
"""seed_were_powers.py on a made-up database."""
import os
import sqlite3
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import seed_were_powers as tool  # noqa: E402

TABLES = ("spellpattern", "spelleffect", "spells", "queststeps", "cmcatalog")


class Powers(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.path = os.path.join(self.dir.name, "t.db")
        db = sqlite3.connect(self.path)
        db.executescript("""
            CREATE TABLE spellpattern (spellid INTEGER PRIMARY KEY, recast INTEGER, spellname TEXT, spelldesc TEXT);
            CREATE TABLE spelleffect (spellid INTEGER PRIMARY KEY, line TEXT, source TEXT, effects TEXT);
            CREATE TABLE spells (id INTEGER PRIMARY KEY AUTOINCREMENT, serverid INTEGER, spellid INTEGER, addedorder INTEGER,
                onHotBar INTEGER, whereonBar INTEGER, unk1 INTEGER, showhide INTEGER);
            CREATE TABLE queststeps (questid INTEGER, step INTEGER, spells TEXT, PRIMARY KEY (questid, step));
            CREATE TABLE cmcatalog (id INTEGER PRIMARY KEY, adds TEXT, add_spells TEXT);
            CREATE TABLE charbuffs (serverid INTEGER, spellid INTEGER);
        """)
        for i, (sid, name) in enumerate(tool.FORMS):
            db.execute("INSERT INTO spellpattern VALUES (?, 3, ?, 'a form')", (sid, name))
            db.execute("INSERT INTO spelleffect VALUES (?, 'line', 'src', ?)", (sid, f"fx{sid}"))
            if i < 5:
                db.execute("INSERT INTO queststeps VALUES (?, 2, ?)", (100 + i, str(sid)))
            else:
                db.execute("INSERT INTO cmcatalog VALUES (?, ?, ?)", (900 + i, name + "@30", str(sid)))
        db.execute("INSERT INTO queststeps VALUES (999, 1, '18201')")  # holds 1820 within another id
        for who, spell, order in ((1, 1820, 7), (1, 1812, 9), (2, 1820, 251), (2, 5, 0), (3, 5, 0)):
            db.execute("INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) "
                       "VALUES (?, ?, ?, 0, -1, 0, -1)", (who, spell, order))
        db.executemany("INSERT INTO spells (serverid, spellid, addedorder) VALUES (4, ?, ?)",
                       [(1820 if o == 0 else 5, o) for o in range(tool.BOOK)])  # a full book
        db.commit()
        db.close()

    def tearDown(self):
        self.dir.cleanup()

    def run_tool(self, *args):
        return subprocess.run([sys.executable, os.path.join(HERE, "seed_were_powers.py"), "--db", self.path, *args],
                              capture_output=True, text=True)

    def rows(self, sql):
        db = sqlite3.connect(self.path)
        try:
            return db.execute(sql).fetchall()
        finally:
            db.close()

    def state(self):
        return {t: self.rows(f"SELECT * FROM {t} ORDER BY 1, 2") for t in TABLES}

    def test_dry_run_apply_and_undo(self):
        before = self.state()
        self.assertEqual(self.run_tool().returncode, 0)
        self.assertEqual(self.state(), before)
        r = self.run_tool("--apply")
        self.assertEqual(r.returncode, 0, r.stderr)
        rat = tool.FIRST_ID + [f for f, _ in tool.FORMS].index(1820)
        feral = tool.FIRST_ID + [f for f, _ in tool.FORMS].index(1812)
        self.assertEqual(self.rows(f"SELECT p.recast, p.spellname, e.effects FROM spellpattern p JOIN spelleffect e USING (spellid) "
                                   f"WHERE spellid IN ({rat}, {feral}) ORDER BY spellid"),
                         [(3, "Ratwere Power", "fx1820"), (3, "Feral Rat Power", "fx1812")])
        self.assertEqual(self.rows("SELECT spells FROM queststeps WHERE questid IN (102, 999) ORDER BY questid"),
                         [(f"1820,{rat}",), ("18201",)])
        self.assertEqual(self.rows("SELECT adds, add_spells FROM cmcatalog WHERE add_spells LIKE '1812,%'"),
                         [("Feral Rat Form@30;Feral Rat Power@30", f"1812,{feral}")])
        self.assertEqual(self.rows(f"SELECT serverid, spellid, addedorder FROM spells WHERE spellid >= {tool.FIRST_ID} ORDER BY id"),
                         [(1, rat, 10), (2, rat, 1), (1, feral, 11)])
        self.assertNotEqual(self.run_tool("--apply").returncode, 0)
        # one learned since goes too
        db = sqlite3.connect(self.path)
        db.execute("INSERT INTO spells (serverid, spellid, addedorder) VALUES (3, ?, 1)", (rat,))
        db.commit()
        db.close()
        r = self.run_tool("--undo")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.state(), before)

    def test_a_form_not_as_expected_changes_nothing(self):
        db = sqlite3.connect(self.path)
        db.execute("UPDATE spellpattern SET spellname = 'Else' WHERE spellid = 901819")
        db.commit()
        db.close()
        before = self.state()
        self.assertNotEqual(self.run_tool("--apply").returncode, 0)
        self.assertEqual(self.state(), before)


if __name__ == "__main__":
    unittest.main()
