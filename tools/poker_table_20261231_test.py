"""tools/poker_table_20261231.py on a small database of the tables it touches."""
import json
import re
import sqlite3
import unittest
from pathlib import Path

import poker_table_20261231 as t

HERE = Path(__file__).parent.parent
CLIENT_BOXES, CLIENT_SIZE = 64, 10  # what a client takes of a presents string: boxes, and a box's side


class PokerTable(unittest.TestCase):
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
        rows = 1 + 2 + 1 + 1 + 1 + len(t.LINES) + 2 + 1 + 1
        self.assertEqual(t.apply(self.db), rows)
        self.assertEqual(t.apply(self.db), 0)
        self.assertEqual(self.db.execute("SELECT count(*) FROM gm_audit WHERE action = 'insert'").fetchone()[0], rows)
        self.assertEqual(self.db.execute("SELECT id, npc_name FROM npcs WHERE id > 7 ORDER BY id").fetchall(), [(41, t.DEALER), (42, t.TABLE)])
        self.assertEqual(self.db.execute("SELECT robe_style, hair_length FROM npcs WHERE id > 7 ORDER BY id").fetchall(), [("3", 3), ("255", 0)])
        self.assertEqual(self.db.execute("SELECT active FROM gmseasons WHERE name = ?", (t.SEASON,)).fetchone(), (0,))
        slot, steps = self.db.execute("SELECT slot, steps FROM gmtriggers WHERE name = ?", (t.SEASON,)).fetchone()
        self.assertEqual((slot, json.loads(steps)[0]["season"]), (2, t.SEASON))
        self.assertEqual(t.undo(self.db), (rows, []))
        self.assertEqual(self.dump(), before)

    def test_undo_leaves_a_row_changed_since(self):
        t.apply(self.db)
        self.db.execute("UPDATE pokertables SET max_buy = 500")
        self.assertEqual(t.undo(self.db)[1], [f"pokertables {{'npc': '{t.DEALER}'}}"])

    def test_the_table_is_the_servers(self):
        go = (HERE / "internal/database/pokertables.go").read_text(encoding="utf-8")
        squeeze = lambda s: re.sub(r"\s+", " ", s).strip()
        self.assertIn(squeeze(t.SCHEMA), squeeze(go))

    def test_a_client_draws_what_is_on_it(self):
        boxes = t.on_the_table()
        self.assertLessEqual(len(boxes), CLIENT_BOXES)
        for b in boxes:
            self.assertTrue(all(0 < s <= CLIENT_SIZE for s in b["size"]))
            self.assertTrue(abs(b["at"][0]) < 0.7 and abs(b["at"][2]) < 0.7)  # on the cloth


if __name__ == "__main__":
    unittest.main()
