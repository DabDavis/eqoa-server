"""tools/sanctuary_move_20261229.py on a small database of the tables it touches, the Plateau closed as its stage closes it."""
import json
import sqlite3
import unittest

import sanctuary_move_20261229 as t

TABLES = ("npcs", "spellgates", "queststeps", "quests", "npchidden")


class SanctuaryMove(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:", isolation_level=None)
        self.db.executescript("""
            CREATE TABLE npcs (id INTEGER PRIMARY KEY, npc_name TEXT, world INTEGER, x_coord REAL, y_coord REAL, z_coord REAL, facing INTEGER);
            CREATE TABLE spellgates (spell TEXT PRIMARY KEY, world INTEGER, x REAL, y REAL, z REAL);
            CREATE TABLE queststeps (questid INTEGER, step INTEGER, events TEXT, PRIMARY KEY (questid, step));
            CREATE TABLE quests (questid INTEGER PRIMARY KEY, enabled INTEGER);
            CREATE TABLE npchidden (npc_row INTEGER PRIMARY KEY, by TEXT, at TEXT, note TEXT);
            CREATE TABLE raidstages (stage TEXT, kind TEXT, target INTEGER, at TEXT, PRIMARY KEY (stage, kind, target));
            CREATE TABLE charvampire (serverid INTEGER PRIMARY KEY);
            CREATE TABLE batcamps (ord INTEGER PRIMARY KEY);
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);
            INSERT INTO spellgates VALUES ('sanctuary', 5, 4322.19, 273.62, 6179.78);
            INSERT INTO queststeps VALUES (101394, 2, '[{"on":"done","do":"teleport","world":5,"x":4322.19,"y":273.62,"z":6179.78}]');
            INSERT INTO npcs VALUES (99, 'Simmons', 0, 20000, 50, 20000, 0), (98, 'coffin', 0, 25516, 54, 15529, 253);
            INSERT INTO raidstages VALUES ('plateau', 'closed', 0, 'x'), ('plateau', 'npc', 50, 'x'), ('plateau', 'quest', 101471, 'x');
            INSERT INTO npchidden VALUES (50, 'livereset', 'x', 'raid stage plateau');""")
        for i, (name, (old, _)) in enumerate(t.PEOPLE.items(), 1):
            self.db.execute("INSERT INTO npcs VALUES (?, ?, 5, ?, ?, ?, ?)", (i, name, *old))
            self.db.execute("INSERT INTO npchidden VALUES (?, 'livereset', 'x', 'raid stage plateau')", (i,))
            self.db.execute("INSERT INTO raidstages VALUES ('plateau', 'npc', ?, 'x')", (i,))
        for q in t.QUESTS:
            self.db.execute("INSERT INTO quests VALUES (?, 0)", (q,))
            self.db.execute("INSERT INTO raidstages VALUES ('plateau', 'quest', ?, 'x')", (q,))

    def run_(self, way):
        return sum(t.write(self.db, *c) for c in t.plan(self.db, way))

    def dump(self):
        hidden = "SELECT npc_row, note FROM npchidden ORDER BY 1"
        return [self.db.execute(hidden if x == "npchidden" else f"SELECT * FROM {x} ORDER BY 1, 2").fetchall() for x in TABLES] + [
            self.db.execute("SELECT stage, kind, target FROM raidstages ORDER BY 1, 2, 3").fetchall()]

    def one(self, sql):
        return self.db.execute(sql).fetchone()

    def test_move_open_and_back(self):
        before = self.dump()
        self.assertEqual(self.run_("apply"), 5 + 1 + 1 + 5 + 9)
        self.assertEqual(self.run_("apply"), 0)
        self.assertEqual(self.one("SELECT world, x, y, z FROM spellgates"), t.NEW)
        ev = json.loads(self.one("SELECT events FROM queststeps")[0])
        self.assertEqual(ev, [dict(on="done", do="teleport", world=0, x=t.NEW[1], y=t.NEW[2], z=t.NEW[3])])
        self.assertEqual(self.one("SELECT count(*), min(world), max(world) FROM npcs WHERE id < 10"), (5, 0, 0))
        self.assertEqual(self.one("SELECT x_coord FROM npcs WHERE id = 99")[0], 20000)  # a namesake elsewhere
        self.assertEqual(self.one("SELECT count(*) FROM npchidden")[0], 1)
        self.assertEqual(self.one("SELECT count(*) FROM raidstages")[0], 3)
        self.assertEqual(self.one("SELECT sum(enabled) FROM quests")[0], 0)
        with self.assertRaises(SystemExit):  # no bat camps
            t.plan(self.db, "open")
        self.db.execute("INSERT INTO batcamps VALUES (1)")
        self.assertEqual(self.run_("open"), 4)
        self.assertEqual(self.one("SELECT count(*) FROM gm_audit")[0], 25)
        self.assertEqual(self.run_("apply"), 0)
        self.assertEqual(self.one("SELECT sum(enabled) FROM quests")[0], 4)
        self.db.execute("INSERT INTO charvampire VALUES (7)")
        with self.assertRaises(SystemExit):  # his spell would lead into the closed Plateau
            t.plan(self.db, "undo")
        self.db.execute("DELETE FROM charvampire")
        self.run_("undo")
        self.assertEqual(self.dump(), before)
        self.assertEqual(self.run_("undo"), 0)

    def test_back_into_the_open_plateau(self):
        self.run_("apply")
        self.db.execute("INSERT INTO batcamps VALUES (1)")
        self.run_("open")
        self.db.execute("DELETE FROM raidstages")
        self.db.execute("DELETE FROM npchidden")
        self.db.execute("INSERT INTO charvampire VALUES (7)")
        self.run_("undo")
        self.assertEqual(self.one("SELECT count(*) FROM npchidden")[0], 0)
        self.assertEqual(self.one("SELECT count(*) FROM raidstages")[0], 0)
        self.assertEqual(self.one("SELECT sum(enabled) FROM quests")[0], 4)
        self.assertEqual(self.one("SELECT count(*), min(world) FROM npcs WHERE id < 10"), (5, 5))

    def test_refusals(self):
        with self.assertRaises(SystemExit):  # not moved yet
            t.plan(self.db, "open")
        self.assertEqual(t.plan(self.db, "undo"), [])
        self.db.execute("UPDATE npcs SET x_coord = x_coord + 40 WHERE id = 1")
        with self.assertRaises(SystemExit):  # someone else moved one
            t.plan(self.db, "apply")


if __name__ == "__main__":
    unittest.main()
