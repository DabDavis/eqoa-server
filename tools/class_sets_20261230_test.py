"""tools/class_sets_20261230.py: its data, and what it does to a small database of the tables it touches."""
import json
import sqlite3
import unittest
from collections import Counter

import class_sets_20261230 as t

NEW, DEC, FIX, REWARDS = (t.DATA[k] for k in ("new", "dec26", "fix", "rewards"))
COLUMNS = ["patternid", "itemname", "levelreq", "maxhp", "duration", "classuse", "equipslot", "itemicon", *t.PLAIN]
WEAPONS, HANDS = {12, 14, 15, 16}, {12, 14, 15, 16, 18}


def server(which):
    """One of the two as it was: 0 has December 26's pieces, 1 has not."""
    db = sqlite3.connect(":memory:", isolation_level=None)
    db.execute(f"CREATE TABLE itempattern ({', '.join(COLUMNS)}, PRIMARY KEY (patternid))")
    db.executescript("CREATE TABLE queststeps (questid, step, kind, byclass);"
                     "CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);"
                     "CREATE TABLE charinventory (itemid INTEGER PRIMARY KEY, serverid, patternid);")

    def item(**row):
        db.execute(f"INSERT INTO itempattern ({', '.join(row)}) VALUES ({', '.join('?' * len(row))})", tuple(row.values()))
    for piece in DEC if which == 0 else []:
        item(**{**t.PLAIN, **piece})
    made = {p["patternid"] for p in NEW + DEC}
    for quest, r in REWARDS.items():
        level = 35 if int(quest) < 100787 else 45
        for cls, pid in enumerate(r["items"]):
            if pid not in made:
                item(**{**t.PLAIN, "patternid": pid, "itemname": f"old {pid}", "levelreq": level, "maxhp": 9000, "duration": 1, "classuse": 1 << cls, "equipslot": 0, "itemicon": 0,
                        **{c: old for c, (old, new) in FIX.get(str(pid), {}).items() if which == 1 or pid == 5758}, **({c: new for c, (_, new) in FIX.get(str(pid), {}).items()} if which == 0 and pid != 5758 else {})})
        by = {str(cls): {"items": str(pid), "spells": f"{cls + 7}"} for cls, pid in enumerate(r["was"][which])}
        db.execute("INSERT INTO queststeps VALUES (?, 1, 'talk', '')", (int(quest),))
        db.execute("INSERT INTO queststeps VALUES (?, ?, 'talk', ?)", (int(quest), r["step"], json.dumps(by, separators=(",", ":"))))
    return db


def dump(db):
    return [db.execute(f"SELECT * FROM {x} ORDER BY 1, 2").fetchall() for x in ("itempattern", "queststeps")]


class Data(unittest.TestCase):
    def test_the_pieces(self):
        self.assertEqual([p["patternid"] for p in NEW], list(range(1001700, 1001772)))
        self.assertEqual(Counter(p["levelreq"] for p in NEW), {35: 41, 45: 31})
        for p in NEW:
            self.assertLessEqual(set(p), set(COLUMNS), p)
            self.assertEqual(p["maxhp"], {35: 7000, 45: 9000}[p["levelreq"]], p)
            self.assertEqual(bin(p["classuse"]).count("1"), 1, p)
            self.assertTrue(p["itemicon"] and p["itemcost"] and p["duration"] == 50, p)
            self.assertEqual("weapondamage" in p, p["equipslot"] in WEAPONS, p)
            self.assertEqual("attacktype" in p, p["equipslot"] in WEAPONS, p)
            self.assertEqual("AC" in p, p["equipslot"] not in HANDS, p)
            self.assertTrue(p["itemname"].isascii() and p["itemname"] == p["itemname"].strip(), p)

    def test_each_class_gets_its_own_set(self):
        self.assertEqual(sorted(int(q) for q in REWARDS), [*range(100775, 100781), 100787, 100788, 100789])
        given = Counter(pid for r in REWARDS.values() for pid in r["items"])
        self.assertEqual((len(given), set(given.values())), (135, {1}))
        self.assertLessEqual({p["patternid"] for p in NEW + DEC}, set(given))
        pieces = {p["patternid"]: p for p in NEW + DEC}
        slots = {100777: {7}, 100778: {19}, 100779: {11}, 100780: {10}, 100787: {12, 14, 15}, 100788: {9}, 100789: {1}}
        for quest, r in REWARDS.items():
            self.assertEqual([len(r["items"]), *map(len, r["was"])], [15, 15, 15])
            for cls, pid in enumerate(r["items"]):
                if p := pieces.get(pid):
                    self.assertEqual((p["classuse"], p["levelreq"]), (1 << cls, 35 if int(quest) < 100787 else 45), p)
                    self.assertIn(p["equipslot"], slots.get(int(quest), {5, *HANDS}), p)

    def test_a_set_of_one_look(self):
        """A class's level 35 armor is of one kind and color, December 26's pieces with it."""
        for bit in range(15):
            looks = set()
            for p in NEW + DEC:
                p = {**t.PLAIN, **p, **{c: new for c, (_, new) in FIX.get(str(p["patternid"]), {}).items()}}
                if p["classuse"] == 1 << bit and p["levelreq"] == 35 and p["equipslot"] not in HANDS:
                    looks.add((p["model"], p["color"]))
            self.assertLessEqual(len(looks), 1, (bit, looks))


class Tool(unittest.TestCase):
    def test_apply_twice_and_undo(self):
        for which, written in ((0, 72 + 7 + 9), (1, 72 + 14 + 1 + 5 + 9)):
            db = server(which)
            before = dump(db)
            self.assertEqual(t.apply(db), (written, []))
            self.assertEqual(t.apply(db), (0, []))
            for quest, r in REWARDS.items():
                by = json.loads(db.execute("SELECT byclass FROM queststeps WHERE questid = ? AND step = ?", (int(quest), r["step"])).fetchone()[0])
                self.assertEqual(by, {str(c): {"items": str(pid), "spells": str(c + 7)} for c, pid in enumerate(r["items"])})
            for pid, columns in FIX.items():
                for c, (_, new) in columns.items():
                    self.assertEqual(db.execute(f"SELECT {c} FROM itempattern WHERE patternid = ?", (int(pid),)).fetchone()[0], new)
            self.assertEqual(db.execute("SELECT count(*) FROM itempattern WHERE rent = 1 AND maxstack = 1 AND raceuse = 1023 AND patternid >= 1001600").fetchone()[0], 86)
            self.assertEqual(db.execute("SELECT count(*), min(username) FROM gm_audit").fetchone(), (written, "dab"))
            self.assertEqual(t.undo(db), (written, []))
            self.assertEqual(dump(db), before)

    def test_leaves_what_someone_changed(self):
        db = server(0)
        by = json.loads(db.execute("SELECT byclass FROM queststeps WHERE questid = 100787 AND step = 11").fetchone()[0])
        by["4"]["items"] = "77"
        db.execute("UPDATE queststeps SET byclass = ? WHERE questid = 100787 AND step = 11", (json.dumps(by),))
        db.execute("UPDATE itempattern SET color = 5 WHERE patternid = 1001654")
        done, left = t.apply(db)
        self.assertEqual((done, len(left)), (72 + 6 + 9, 2))
        now = json.loads(db.execute("SELECT byclass FROM queststeps WHERE questid = 100787 AND step = 11").fetchone()[0])
        self.assertEqual((now["4"]["items"], now["2"]["items"]), ("77", str(REWARDS["100787"]["items"][2])))
        self.assertEqual(db.execute("SELECT color FROM itempattern WHERE patternid = 1001654").fetchone()[0], 5)

    def test_undo_keeps_a_piece_someone_has(self):
        db = server(0)
        t.apply(db)
        db.execute("INSERT INTO charinventory (serverid, patternid) VALUES (9, 1001740)")
        db.execute("UPDATE itempattern SET AC = 1 WHERE patternid = 1001700")
        done, left = t.undo(db)
        self.assertEqual((done, len(left)), (72 + 7 + 9 - 2, 2))
        self.assertEqual([r[0] for r in db.execute("SELECT patternid FROM itempattern WHERE patternid >= 1001700")], [1001700, 1001740])

    def test_refuses(self):
        for sql in ("INSERT INTO itempattern (patternid, itemname, classuse, levelreq) VALUES (1001733, 'another', 4096, 35)", "DELETE FROM itempattern WHERE patternid = 5758",
                    "INSERT INTO queststeps VALUES (100780, 11, 'talk', '')", "UPDATE itempattern SET classuse = 3 WHERE patternid = 5994", "DROP TABLE gm_audit"):
            db = server(0)
            db.execute(sql)
            self.assertRaises(SystemExit, t.plan, db)


if __name__ == "__main__":
    unittest.main()
