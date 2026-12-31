"""tools/craps_table_20261231.py on a small database of the tables it touches."""
import json
import math
import re
import sqlite3
import unittest
from pathlib import Path

import craps_table_20261231 as t

HERE = Path(__file__).parent.parent


class CrapsTable(unittest.TestCase):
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
            INSERT INTO gmtriggers (slot, name) VALUES (1, 'Giant Snowman'), (2, 'Casino Emissary'), (9, 'Christmas Season');
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);
            INSERT INTO npcs (id, npc_name) VALUES (7, 'Coachman'), (40, 'Gone');
            DELETE FROM npcs WHERE id = 40;""")

    def dump(self):
        return [self.db.execute(f"SELECT * FROM {x} ORDER BY 1").fetchall() for x in
                ("npcs", "npctitle", "npcdialog", "decorart", "lightstrings", "gmseasons", "npcseason", "gmtriggers")]

    def test_apply_twice_and_undo(self):
        before, count = self.dump(), 1 + 2 + 1 + 1 + 1 + len(t.LINES) + 2 + 1 + 1
        self.assertEqual(t.apply(self.db), count)
        self.assertEqual(t.apply(self.db), 0)
        self.assertEqual(self.db.execute("SELECT count(*) FROM gm_audit WHERE action = 'insert'").fetchone()[0], count)
        self.assertEqual(self.db.execute("SELECT id, npc_name FROM npcs WHERE id > 7 ORDER BY id").fetchall(), [(41, t.DEALER), (42, t.TABLE)])
        self.assertEqual(self.db.execute("SELECT npcid, title FROM npctitle").fetchall(), [(41, "Craps Dealer")])
        self.assertEqual(self.db.execute("SELECT npc, open, stakes, most_win FROM crapstables").fetchall(), [(t.DEALER, 1, "", 100000)])
        self.assertEqual(self.db.execute("SELECT slot FROM gmtriggers WHERE name = ?", (t.SEASON,)).fetchall(), [(3,)])
        self.assertEqual(self.db.execute("SELECT active FROM gmseasons").fetchall(), [(0,)])  # off as shipped
        self.assertEqual(t.waiting(self.db), (0, 0))
        self.assertEqual(t.undo(self.db), (count, []))
        self.assertEqual(self.dump(), before)

    def test_undo_leaves_a_row_changed_since(self):
        t.apply(self.db)
        self.db.execute("UPDATE crapstables SET stakes = '5 10'")
        self.assertEqual(t.undo(self.db)[1], [f"crapstables {{'npc': '{t.DEALER}'}}"])

    def test_undo_while_it_is_on(self):
        count = t.apply(self.db)
        self.db.execute("UPDATE gmseasons SET active = 1, changed = 'now', by = 'A GM'")
        self.assertEqual(t.undo(self.db), (count, []))
        t.apply(self.db)
        self.assertEqual(self.db.execute("SELECT active FROM gmseasons").fetchall(), [(0,)])

    def test_the_schema_is_the_servers(self):
        go = (HERE / "internal/database/crapstables.go").read_text(encoding="utf-8")
        said = lambda s: re.sub(r"\s+", " ", re.search(r"CREATE TABLE IF NOT EXISTS crapstables \((.*?)\n\t*\)", s, re.S)[1])
        self.assertEqual(said(t.SCHEMA), said(go))

    def test_the_place(self):
        dx, dz = t.TABLE_AT[0] - t.DEALER_AT[0], t.TABLE_AT[1] - t.DEALER_AT[1]
        self.assertTrue(1.2 < math.hypot(dx, dz) < 2)
        # he looks over the table: a heading's (sin, cos), 0 south (+z), 64 east (+x)
        a = math.tau * t.DEALER_FACING / 256
        self.assertGreater((math.sin(a) * dx + math.cos(a) * dz) / math.hypot(dx, dz), 0.99)
        for x, z in ((23405.2, 19646.3), (23413.62, 19643.68)):  # Talvin Cinderbrush, and New Year's nearest
            self.assertGreater(math.hypot(t.TABLE_AT[0] - x, t.TABLE_AT[1] - z), 5)

    def test_what_lies_on_it_and_the_lines(self):
        boxes = t.on_the_table()
        self.assertLessEqual(len(boxes), 64)
        for b in boxes:
            self.assertGreaterEqual(b["at"][1], t.TOP)
            self.assertTrue(abs(b["at"][0]) < 0.75 and abs(b["at"][2]) < 0.75, b)
        for line in t.LINES:
            self.assertLessEqual(len(line), 120)
            self.assertTrue(line.isascii() and "%" not in line and "{" not in line, line)
        json.dumps(boxes)


if __name__ == "__main__":
    unittest.main()
