"""tools/chess_tables_20261231.py on a small database of the tables it touches."""
import json
import math
import re
import sqlite3
import unittest
from pathlib import Path

import chess_tables_20261231 as t

HERE = Path(__file__).parent.parent
LAMP = (23416.69, 19635.22)


class ChessTables(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:", isolation_level=None)
        self.db.executescript(f"""
            CREATE TABLE npcs (id INTEGER PRIMARY KEY AUTOINCREMENT, {', '.join(k for k in t.npc(1, '', (0, 0), 0, 0, 0, 0, 0) if k != 'id')});
            CREATE TABLE decorart (name TEXT PRIMARY KEY, model, world, zone, sink DEFAULT 0, note, source, kind DEFAULT '');
            CREATE TABLE lightstrings (id INTEGER PRIMARY KEY, npc, world, shape, season DEFAULT '', params, note, source);
            CREATE TABLE gmseasons (name TEXT PRIMARY KEY COLLATE NOCASE, active INTEGER DEFAULT 0, changed DEFAULT '', by, note);
            CREATE TABLE npcseason (name TEXT PRIMARY KEY, season, note, source);
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);
            INSERT INTO npcs (id, npc_name) VALUES (7, 'Coachman'), (40, 'Gone');
            DELETE FROM npcs WHERE id = 40;""")

    def dump(self):
        return [self.db.execute(f"SELECT * FROM {x} ORDER BY 1").fetchall() for x in ("npcs", "decorart", "lightstrings", "gmseasons", "npcseason")]

    def test_apply_twice_and_undo(self):
        before = self.dump()
        self.assertEqual(t.apply(self.db), 4 * 8 + 1)
        self.assertEqual(t.apply(self.db), 0)
        self.assertEqual(self.db.execute("SELECT count(*) FROM gm_audit").fetchone()[0], 33)
        self.assertEqual(self.db.execute("SELECT id FROM npcs WHERE id > 7").fetchall(), [(i,) for i in range(41, 49)])
        self.assertEqual(self.db.execute("SELECT DISTINCT open, most_bet FROM chesstables").fetchall(), [(1, 100000)])
        self.assertEqual(self.db.execute("SELECT name, active FROM gmseasons").fetchall(), [(t.SEASON, 1)])
        self.assertEqual(self.db.execute("SELECT DISTINCT season FROM lightstrings UNION SELECT season FROM npcseason").fetchall(), [(t.SEASON,)])
        self.assertEqual(t.undo(self.db), (33, []))
        self.assertEqual(self.dump(), before)

    def test_a_table_can_be_targeted(self):
        """The server lets no one select an NPC that decorart names (entity/chancache.go), so the one talked to is not."""
        t.apply(self.db)
        self.assertEqual(self.db.execute("SELECT count(*) FROM chesstables c JOIN npcs n ON n.npc_name = c.npc").fetchone()[0], 4)
        self.assertEqual(self.db.execute("SELECT name FROM decorart WHERE name IN (SELECT npc FROM chesstables)").fetchall(), [])
        self.assertEqual(self.db.execute("SELECT count(*) FROM decorart d JOIN npcs n ON n.npc_name = d.name JOIN npcseason s ON s.name = d.name").fetchone()[0], 4)
        self.assertEqual(self.db.execute("SELECT count(*) FROM lightstrings l JOIN decorart d ON d.name = l.npc").fetchone()[0], 8)

    def test_undo_waits_for_the_games(self):
        t.apply(self.db)
        self.db.execute("CREATE TABLE chessgames (result)")
        self.db.execute("INSERT INTO chessgames VALUES ('')")
        with self.assertRaises(SystemExit):
            t.undo(self.db)
        self.db.execute("UPDATE chessgames SET result = 'white'")
        self.assertEqual(t.undo(self.db)[0], 33)

    def test_undo_leaves_a_row_changed_since(self):
        t.apply(self.db)
        self.db.execute("UPDATE chesstables SET most_bet = 5 WHERE npc = 'Chess Table One'")
        self.assertEqual(t.undo(self.db)[1], ["chesstables {'npc': 'Chess Table One'}"])

    def test_the_schema_is_the_servers(self):
        go = (HERE / "internal/database/chess.go").read_text(encoding="utf-8")
        said = lambda s: re.sub(r"\s+", " ", re.search(r"CREATE TABLE IF NOT EXISTS chesstables \((.*?)\n\t*\)", s, re.S)[1])
        self.assertEqual(said(t.SCHEMA), said(go))

    def test_the_places(self):
        """Each as far from the lamp as the one across it, and none near another."""
        at = [(x, z) for _, x, z in t.TABLES]
        self.assertEqual(len(at), 4)
        for (a, b) in ((0, 2), (1, 3)):
            for i in (0, 1):
                self.assertAlmostEqual((at[a][i] + at[b][i]) / 2, LAMP[i], delta=0.2)
        self.assertGreater(min(math.dist(a, b) for a in at for b in at if a != b), 12)

    def test_what_stands_on_a_table(self):
        b, p = t.board(), t.pieces()
        self.assertEqual((len(b), len(p)), (33, 32))  # the server takes 64 boxes a string
        self.assertEqual(len({tuple(x["at"]) for x in p}), 32)
        for x in b + p:
            self.assertTrue(all(abs(x["at"][i]) + x["size"][i] / 2 <= 0.75 for i in (0, 2)), x)
        json.dumps(b + p)
        go = (HERE / "internal/database/decorlights.go").read_text(encoding="utf-8")
        self.assertIn("const DecorMaxGifts = 64", go)


if __name__ == "__main__":
    unittest.main()
