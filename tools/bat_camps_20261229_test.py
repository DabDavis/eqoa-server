"""tools/bat_camps_20261229.py on a small database of the tables it touches."""
import re
import sqlite3
import unittest
from pathlib import Path

import bat_camps_20261229 as t

SCHEMA = re.search(r"const batCampSchema = `(.*?)`", (Path(__file__).parent.parent / "internal/database/batcamps.go").read_text(encoding="utf-8"), re.S)[1]


class BatCamps(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:", isolation_level=None)
        self.db.executescript(SCHEMA + """
            CREATE TABLE npcs (id INTEGER PRIMARY KEY, npc_name TEXT);
            CREATE TABLE npcspawnonly (name TEXT PRIMARY KEY, note TEXT, source TEXT);
            CREATE TABLE queststeps (questid INTEGER, step INTEGER, kind TEXT, count INTEGER, journal TEXT, events TEXT);
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);
            INSERT INTO npcs VALUES (1, 'Desmodus bat');
            INSERT INTO queststeps VALUES (101394, 1, 'kill', 5, 'old words', '[{"on":"done","do":"vampire"}]');""")

    def dump(self):
        return [self.db.execute(f"SELECT * FROM {x} ORDER BY 1, 2").fetchall() for x in ("batcamps", "npcspawnonly", "queststeps")]

    def test_apply_twice_and_undo(self):
        before = self.dump()
        self.assertEqual(t.apply(self.db), 23)
        self.assertEqual(t.apply(self.db), 0)
        self.assertEqual(self.db.execute("SELECT count(*), min(ord), max(ord), min(up_minutes), count(DISTINCT chain) FROM batcamps").fetchone(),
                         (21, 1, 21, 40, 3))
        self.assertEqual(self.db.execute("SELECT count, journal FROM queststeps").fetchone(), (1, t.JOURNAL))
        self.assertEqual(self.db.execute("SELECT count(*) FROM gm_audit").fetchone()[0], 23)
        self.assertEqual(t.undo(self.db), (23, []))
        self.assertEqual(self.dump(), before)

    def test_the_chains(self):
        chains = [[c[0] for c in chain] for chain in t.CAMPS]
        self.assertEqual([len(c) for c in chains], [7, 7, 7])
        self.assertEqual(len({n for c in chains for n in c}), 21)
        for first, then in (("Collonridge Cemetery E", "Widow's Peak NE"), ("Guardian Forest SW", "Jethro's Cast E")):  # the known pairs
            chain = next(c for c in chains if first in c)
            self.assertEqual(chain.index(then), chain.index(first) + 1)
        for turn in zip(*chains):  # three zones at once
            self.assertEqual(len({n[:12] for n in turn}), 3, turn)

    def test_undo_leaves_a_row_changed_since(self):
        t.apply(self.db)
        self.db.execute("UPDATE batcamps SET bats = 7 WHERE ord = 3")
        done, left = t.undo(self.db)
        self.assertEqual((done, len(left)), (22, 1))
        self.assertEqual(self.db.execute("SELECT ord, bats FROM batcamps").fetchall(), [(3, 7)])

    def test_refuses(self):
        self.db.execute("INSERT INTO batcamps (ord, x, y, z) VALUES (4, 1, 1, 1)")
        self.assertRaises(SystemExit, t.plan, self.db)
        self.db.execute("DROP TABLE batcamps")
        self.assertRaises(SystemExit, t.plan, self.db)


if __name__ == "__main__":
    unittest.main()
