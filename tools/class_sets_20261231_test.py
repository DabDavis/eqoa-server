"""tools/class_sets_20261231.json and its two tools, in a process of their own (they set the 20261230 tools' tables)."""
import json
import subprocess
import sys
import sqlite3
import tempfile
import unittest
from collections import Counter
from pathlib import Path

HERE = Path(__file__).parent
DATA = json.loads((HERE / "class_sets_20261231.json").read_text(encoding="utf-8"))
NEW, REWARDS = DATA["new"], DATA["rewards"]
KIND = {"100781": {9, 2}, "100782": {3}, "100783": {1}, "100785": {11}, "100786": {6, 7}, "100790": {8}, "100791": {6, 19}, "100792": {10}}
BODY = {37: (7400, {50}), 43: (8600, {50}), 47: (10000, {50, 60, 65, 75})}


class Data(unittest.TestCase):
    def test_the_pieces(self):
        self.assertEqual([p["patternid"] for p in NEW], [i for i in range(1001800, 1001867) if i != 1001855])  # clerics keep 1001634
        for p in NEW:
            hp, durations = BODY[p["levelreq"]]
            self.assertTrue(p["maxhp"] == hp and p["duration"] in durations and p["itemicon"] and p["itemcost"], p)
            self.assertEqual(bin(p["classuse"]).count("1"), 1, p)
            self.assertTrue(p["itemname"].isascii() and p["itemname"] == p["itemname"].strip(), p)
            self.assertEqual("model" in p, p["equipslot"] in {1, 7, 10, 11, 19}, p)
            self.assertGreaterEqual(len([k for k in p if k in "AC str sta agi wis dex cha intelligence HPMAX POWMAX PoT HoT PR DR FR CR LR AR".split()]), 2, p)

    def test_each_class_gets_its_own(self):
        self.assertEqual(set(REWARDS), set(KIND))
        pieces = {p["patternid"]: p for p in NEW}
        given = Counter(i for r in REWARDS.values() for i in r["items"])
        self.assertEqual({i: n for i, n in given.items() if n > 1}, {7051: 2})
        self.assertLessEqual(set(pieces), set(given))
        for quest, r in REWARDS.items():
            self.assertEqual((len(r["items"]), [len(w) for w in r["was"]]), (15, [15]))
            for cls, i in enumerate(r["items"]):
                if p := pieces.get(i):
                    self.assertEqual((p["classuse"], p["levelreq"]), (1 << cls, r["level"]), p)
                    self.assertIn(p["equipslot"], KIND[quest], p)


class Tools(unittest.TestCase):
    """--apply, the swap, and both undone, on a small database."""

    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.path = f"{self.dir.name}/t.db"
        sys.path.insert(0, str(HERE))
        from class_sets_20261230 import PLAIN
        columns = ["patternid", "itemname", "levelreq", "maxhp", "duration", "classuse", "equipslot", "itemicon", *PLAIN]
        db = sqlite3.connect(self.path)
        db.execute(f"CREATE TABLE itempattern ({', '.join(columns)}, PRIMARY KEY (patternid))")
        db.executescript("""
            CREATE TABLE queststeps (questid, step, kind, byclass);
            CREATE TABLE characters (serverid INTEGER PRIMARY KEY, charName, tclass, hardcore);
            CREATE TABLE charquests (serverid, questid, done, updated);
            CREATE TABLE charinventory (itemid INTEGER PRIMARY KEY AUTOINCREMENT, serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location);
            CREATE TABLE quest_rewards_1226_log (tbl, ref, col, before, after);
            CREATE TABLE mail_grams (id INTEGER PRIMARY KEY, owner, owner_id, sender, sender_id, recipients, subject, body, sent, seen, returned);
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);""")
        made = {p["patternid"] for p in NEW}
        for quest, r in REWARDS.items():
            for i in sorted({*r["items"], *r["was"][0]} - made):
                cls = sum(1 << c for c, x in enumerate(r["items"]) if x == i) or 32767
                row = {**PLAIN, "patternid": i, "itemname": f"Old {i}", "levelreq": r["level"], "maxhp": 7000, "duration": 50, "classuse": 8 if i == 7051 else cls, "equipslot": 0, "itemicon": 1}
                db.execute(f"INSERT OR IGNORE INTO itempattern ({', '.join(row)}) VALUES ({', '.join('?' * len(row))})", tuple(row.values()))
            by = json.dumps({str(c): {"items": str(i), "spells": str(c)} for c, i in enumerate(r["was"][0])})
            db.execute("INSERT INTO queststeps VALUES (?, ?, 'talk', ?)", (int(quest), r["step"], by))
            db.execute("INSERT INTO quest_rewards_1226_log VALUES ('queststeps', ?, 'byclass', ?, '')", (f"{quest}/{r['step']}", by))
        # a rogue who holds the boots the belt quest gave, a warrior whose belt was right
        for sid, name, cls, item in ((1, "Rogue", 6, REWARDS["100781"]["was"][0][6]), (2, "Warrior", 0, REWARDS["100781"]["items"][0])):
            db.execute("INSERT INTO characters VALUES (?, ?, ?, 0)", (sid, name, cls))
            db.execute("INSERT INTO charquests VALUES (?, 100781, 1, '2026-12-28T10:00:00Z')", (sid,))
            db.execute("INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location) VALUES (?, 1, 5, 0, ?, -1, 0)", (sid, item))
        db.commit()
        self.before = self.dump(db)
        db.close()

    def tearDown(self):
        self.dir.cleanup()

    @staticmethod
    def dump(db):
        return [db.execute(f"SELECT * FROM {t} ORDER BY 1, 2").fetchall() for t in ("itempattern", "queststeps", "charinventory", "mail_grams")]

    def run_tool(self, tool, *args):
        r = subprocess.run([sys.executable, "-E", "-s", str(HERE / tool), "--db", self.path, *args], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        return r.stdout

    def test_apply_swap_undo(self):
        self.assertIn(f"{len(NEW) + 1 + len(REWARDS)} rows written", self.run_tool("class_sets_20261231.py", "--apply"))
        self.assertIn("0 rows written", self.run_tool("class_sets_20261231.py", "--apply"))
        self.assertIn("1 pieces of 1 characters swapped, 1 tell-grams", self.run_tool("class_sets_swap_20261231.py", "--apply"))
        db = sqlite3.connect(self.path)
        self.assertEqual(db.execute("SELECT serverid, patternid, remainHP FROM charinventory ORDER BY serverid").fetchall(), [(1, 7051, 7000), (2, REWARDS["100781"]["items"][0], 5)])
        self.assertEqual(db.execute("SELECT classuse FROM itempattern WHERE patternid = 7051").fetchone()[0], 72)
        self.assertIn("level 37, 43 and 47", db.execute("SELECT body FROM mail_grams").fetchone()[0])
        db.close()
        self.assertIn("1 pieces put back", self.run_tool("class_sets_swap_20261231.py", "--undo"))
        self.assertIn(f"{len(NEW) + 1 + len(REWARDS)} rows put back", self.run_tool("class_sets_20261231.py", "--undo"))
        db = sqlite3.connect(self.path)
        self.assertEqual(self.dump(db), self.before)
        db.close()


if __name__ == "__main__":
    unittest.main()
