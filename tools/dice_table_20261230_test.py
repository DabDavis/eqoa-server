"""tools/dice_table_20261230.py on a small database of the tables it touches."""
import json
import re
import sqlite3
import unittest
from pathlib import Path

import dice_table_20261230 as t

HERE = Path(__file__).parent.parent
CLIENT_BOXES, CLIENT_SIZE = 64, 10  # what a client takes of a presents string: boxes, and a box's side


class DiceTable(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:", isolation_level=None)
        self.db.executescript(f"""
            CREATE TABLE npcs (id INTEGER PRIMARY KEY AUTOINCREMENT, {', '.join(k for k in t.npc(1, '', (0, 0), 0, 0, 0, 0, 0) if k != 'id')});
            CREATE TABLE npctitle (npcid INTEGER PRIMARY KEY, title, note, source);
            CREATE TABLE npcdialog (id INTEGER PRIMARY KEY AUTOINCREMENT, name, line, source, use);
            CREATE TABLE decorart (name TEXT PRIMARY KEY, model, world, zone, sink DEFAULT 0, note, source, kind DEFAULT '');
            CREATE TABLE lightstrings (id INTEGER PRIMARY KEY, npc, world, shape, season, params, note, source);
            CREATE TABLE gmseasons (name TEXT PRIMARY KEY COLLATE NOCASE, active INTEGER DEFAULT 0, changed DEFAULT '', by, note);
            CREATE TABLE npcseason (name TEXT PRIMARY KEY, season, note, source);
            CREATE TABLE gmtriggers (slot INTEGER PRIMARY KEY, name, enabled, scope, radius, world, x, y, z, steps, notes);
            INSERT INTO gmtriggers (slot, name) VALUES (1, 'Giant Snowman'), (3, 'Another'), (9, 'Christmas Season');
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);
            INSERT INTO npcs (id, npc_name) VALUES (7, 'Coachman'), (40, 'Gone');
            DELETE FROM npcs WHERE id = 40;
            INSERT INTO npcdialog (name, line, source, use) VALUES ('Coachman', 'Mind the step.', 'gm', 'ambient');""")

    def dump(self):
        return [self.db.execute(f"SELECT * FROM {x} ORDER BY 1").fetchall() for x in
                ("npcs", "npctitle", "npcdialog", "decorart", "lightstrings", "gmseasons", "npcseason", "gmtriggers")]

    def test_apply_twice_and_undo(self):
        before = self.dump()
        rows = 1 + 3 + 1 + 2 + 1 + len(t.LINES) + 3 + 1 + 1
        self.assertEqual(t.apply(self.db), rows)
        self.assertEqual(t.apply(self.db), 0)
        self.assertEqual(self.db.execute("SELECT count(*) FROM gm_audit WHERE action = 'insert'").fetchone()[0], rows)
        self.assertEqual(self.db.execute("SELECT id, npc_name FROM npcs WHERE id > 7 ORDER BY id").fetchall(),
                         [(41, t.GRIX), (42, t.TABLE), (43, t.STOOL)])  # past the row that is gone
        self.assertEqual(self.db.execute("SELECT npcid, title FROM npctitle").fetchall(), [(41, "Casino Emissary")])
        self.assertEqual(self.db.execute("SELECT npc, open, stakes, bets, most_win, pot_times FROM dicetables").fetchall(), [(t.GRIX, 1, "", "", 120000, 200)])
        self.assertEqual(t.undo(self.db), (rows, []))
        self.assertEqual(self.dump(), before)
        self.assertEqual(self.db.execute("SELECT count(*) FROM dicetables").fetchone()[0], 0)

    def test_undo_leaves_a_row_changed_since(self):
        t.apply(self.db)
        self.db.execute("UPDATE dicetables SET stakes = '5 10'")
        done, left = t.undo(self.db)
        self.assertEqual(left, [f"dicetables {{'npc': '{t.GRIX}'}}"])
        self.assertEqual(done, 12 + len(t.LINES))

    def test_the_trigger_brings_all_of_it(self):
        t.apply(self.db)
        slot, enabled, scope, steps = self.db.execute("SELECT slot, enabled, scope, steps FROM gmtriggers WHERE name = ?", (t.SEASON,)).fetchone()
        self.assertEqual((slot, enabled, scope), (2, 1, "all"))  # the first free of the GM menu's eight
        step, = json.loads(steps)
        self.assertEqual((step["do"], step["season"], step["turn"]), ("season", t.SEASON, "toggle"))
        self.assertEqual(self.db.execute("SELECT active FROM gmseasons WHERE name = ?", (t.SEASON,)).fetchall(), [(0,)])
        made = {r[0] for r in self.db.execute("SELECT npc_name FROM npcs WHERE id > 7")}
        self.assertEqual({r[0] for r in self.db.execute("SELECT name FROM npcseason WHERE season = ?", (t.SEASON,))}, made)
        self.assertEqual(self.db.execute("SELECT DISTINCT season FROM lightstrings").fetchall(), [(t.SEASON,)])
        for text in (t.COMES, t.GOES):
            self.assertLessEqual(len(text), 200)

    def test_the_schema_is_the_servers(self):
        go = (HERE / "internal/database/dicetables.go").read_text(encoding="utf-8")
        said = lambda s: re.sub(r"\s+", " ", re.search(r"CREATE TABLE IF NOT EXISTS dicetables \((.*?)\n\t*\)", s, re.S)[1])
        self.assertEqual(said(t.SCHEMA), said(go))

    def test_what_lies_on_the_table(self):
        boxes = t.on_the_table()
        self.assertLessEqual(len(boxes), CLIENT_BOXES)
        for b in boxes:
            self.assertTrue(all(0 < s <= CLIENT_SIZE for s in b["size"]), b)
            self.assertGreaterEqual(b["at"][1], t.TOP)  # on it, not in it
            self.assertTrue(abs(b["at"][0]) < 0.75 and abs(b["at"][2]) < 0.75, b)  # and not over its edge
        pips = [b for b in boxes if b["color"] == "201818"]
        self.assertEqual(len(pips), (5 + 3 + 4 + 1 + 6) + (6 + 2 + 5 + 3 + 4))

    def test_he_stands_on_the_stool(self):
        t.apply(self.db)
        at = {n: (x, y, z, s) for n, x, y, z, s in self.db.execute("SELECT npc_name, x_coord, y_coord, z_coord, size FROM npcs WHERE id > 7")}
        him, table, stool = at[t.GRIX], at[t.TABLE], at[t.STOOL]
        self.assertEqual((him[0], him[2]), (stool[0], stool[2]))
        self.assertAlmostEqual(him[1] - stool[1], t.STOOL_HIGH * stool[3], places=2)
        self.assertLess(him[1] - stool[1], 1.5)  # as far as a client looks for a floor under a creature
        self.assertAlmostEqual(stool[1] - table[1], 0.25)

    def test_the_lines(self):
        for line in t.LINES:
            self.assertLessEqual(len(line), 120)
            self.assertTrue(line.isascii() and "%" not in line, line)
        self.assertEqual([l for l in t.LINES if "{" in l], [t.LINES[3]])
        self.assertEqual(json.loads(json.dumps(t.LINES)), t.LINES)


if __name__ == "__main__":
    unittest.main()
