#!/usr/bin/env python3
"""special_vendors_20270102.py on a database built from its own survey: report, apply, undo, and a refusal."""
import contextlib
import importlib.util
import io
import os
import sqlite3
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("vendors", os.path.join(HERE, "special_vendors_20270102.py"))
vendors = importlib.util.module_from_spec(spec)
spec.loader.exec_module(vendors)

NPC_COLUMNS = ("id INTEGER PRIMARY KEY, npc_name TEXT, zone INTEGER, x_coord REAL, y_coord REAL, z_coord REAL, facing INTEGER, "
               "world INTEGER, modelid INTEGER, size REAL, primary_weapon INTEGER, secondary_weapon INTEGER, shield INTEGER, "
               "torso INTEGER, forearm INTEGER, gloves INTEGER, legs INTEGER, feet INTEGER, head INTEGER, hair_color INTEGER, "
               "hair_length INTEGER, hair_style INTEGER, face INTEGER, robe_style TEXT, race TEXT, npc_level INTEGER, "
               "npc_type INTEGER, npc_id INTEGER")


def fixture(path):
    db = sqlite3.connect(path)
    db.executescript(f"""
        CREATE TABLE npcs ({NPC_COLUMNS});
        CREATE TABLE itempattern (patternid INTEGER PRIMARY KEY, itemname TEXT, equipslot INTEGER);
        CREATE TABLE npcitem (itemid INTEGER PRIMARY KEY AUTOINCREMENT, npcid INTEGER, stackleft INTEGER, remainHP INTEGER,
            remaincharge INTEGER, patternid INTEGER, equiploc INTEGER, location INTEGER, listnumber INTEGER);
        CREATE TABLE npcdialog (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, line TEXT, use TEXT, source TEXT);
        CREATE TABLE merchantprice (merchant TEXT, patternid INTEGER, price INTEGER, source TEXT, note TEXT,
            PRIMARY KEY (merchant, patternid));
        CREATE TABLE loottables (id INTEGER PRIMARY KEY AUTOINCREMENT, tablename TEXT, patternid INTEGER, weight INTEGER,
            minlevel INTEGER, maxlevel INTEGER, source TEXT);
    """)
    db.executemany("INSERT INTO itempattern VALUES (?, ?, -1)", vendors.NAMES.items())
    people = dict([vendors.TEMPLATE], **{})
    people.update(vendors.KEEP)
    people.update({n: v[0] for n, v in vendors.ADD.items()})
    people.update({n: v[0] for n, v in vendors.CITY.items()})
    for nid, name in people.items():
        db.execute("INSERT INTO npcs (id, npc_id, npc_name, npc_type) VALUES (?, ?, ?, 129)", (nid, nid, name))
    for nid, (_, pids) in vendors.CITY.items():
        for i, pid in enumerate((1,) + pids):  # a lower-level row that stays
            db.execute("INSERT INTO npcitem (npcid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber) "
                       "VALUES (?, 1, 0, 0, ?, -1, 1, ?)", (nid, pid, i))
    db.execute("INSERT INTO itempattern VALUES (1, 'leather strip', -1)")
    db.execute("INSERT INTO loottables (tablename, patternid, weight, minlevel, maxlevel, source) VALUES ('pod spells', 8850, 1, 1, 100, 'x')")
    db.commit()
    db.close()


def run(path, *args):
    old = sys.argv
    sys.argv = ["tool", "--db", path, *args]
    out = io.StringIO()
    try:
        with contextlib.redirect_stdout(out):
            code = vendors.main()
    finally:
        sys.argv = old
    return code, out.getvalue()


def dump(path):
    db = sqlite3.connect(path)
    out = {t: db.execute(f"SELECT * FROM {t} ORDER BY 1, 2").fetchall()
           for t in ("npcs", "npcitem", "npcdialog", "merchantprice", "loottables")}
    db.close()
    return out


class Vendors(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.db = os.path.join(self.dir.name, "t.db")
        fixture(self.db)

    def tearDown(self):
        self.dir.cleanup()

    def test_apply_and_undo(self):
        before = dump(self.db)
        self.assertEqual(run(self.db)[0], 0)
        self.assertEqual(dump(self.db), before)  # the report writes nothing
        code, out = run(self.db, "--apply")
        self.assertEqual(code, 0, out)
        db = sqlite3.connect(self.db)
        moved = [p for _, pids in vendors.CITY.values() for p in pids]
        marks = ",".join("?" * len(moved))
        sellers = db.execute(f"SELECT DISTINCT npcid FROM npcitem WHERE patternid IN ({marks})", moved).fetchall()
        self.assertFalse({s[0] for s in sellers} & set(vendors.CITY))
        for nid in vendors.CITY:  # the lower-level stock stays
            self.assertEqual(db.execute("SELECT COUNT(*) FROM npcitem WHERE npcid = ?", (nid,)).fetchone()[0], 1)
        for v in vendors.NEW:
            got = db.execute("SELECT patternid FROM npcitem WHERE npcid = ? ORDER BY listnumber", (v["id"],)).fetchall()
            self.assertEqual([g[0] for g in got], list(v["sells"]))
        self.assertEqual(db.execute("SELECT COUNT(*) FROM loottables WHERE patternid = 700088").fetchone()[0], 1)
        db.close()
        self.assertIn("done already", run(self.db, "--apply")[1])
        code, out = run(self.db, "--undo")
        self.assertEqual(code, 0, out)
        self.assertEqual(dump(self.db), before)

    def test_refuses_a_changed_shop(self):
        db = sqlite3.connect(self.db)
        db.execute("DELETE FROM npcitem WHERE npcid = 589 AND patternid = 700123")  # Morian lost Wiles
        db.commit()
        db.close()
        before = dump(self.db)
        code, out = run(self.db, "--apply")
        self.assertEqual(code, 1)
        self.assertIn("Merchant Morian", out)
        self.assertEqual(dump(self.db), before)


if __name__ == "__main__":
    unittest.main()
