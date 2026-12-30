"""cleric_resist_path_20261228.py on a small database of the rows it changes, as Slagbreath held them on 2026-12-28: the
report writes nothing; --apply gives the path's three records the chart's names, figures and 30 minutes under their own
ids, leaves every spell book row and every option's path, spells and items as they were, takes the Elemental records off
the class list, makes Clutch Ward one target's; a second run finds nothing to do; a row that is not what it was refuses
the lot; --undo puts back every row but one changed since."""
import json
import os
import sqlite3
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import cleric_resist_path_20261228 as tool  # noqa: E402

FIELD = "Field Dress: heals a friend 323 (more with CHA)."
OLD_ASK = list(tool.ASK)


def effects(amount, scope="target", secs=600, wis=0, **more):
    one = lambda s: {"id": "011E", "type": "Statistic Change", "kind": "stat", "stat": s, "amount": amount,
                     **({"scale": "wis", "scale_pct": wis} if wis else {})}
    return json.dumps({"v": 1, "scope": scope, "target_type": "Friendly", "harmful": False, "duration_s": secs, "stack": 1,
                       "effects": [one(s) for s in tool.STATS], **more}, separators=(",", ":"))


def choices(k, says="Then it is yours."):
    old = tool.RANKS[k][5]
    give = {"items": "8411, 5605"} if k == 0 else {"items": "700978", "spells": str(tool.RANKS[k][0])}
    return json.dumps({"ask": f"{OLD_ASK[k]} {FIELD}\nWhich do you take?", "options": [
        {"answer": f"{old} and the hammer", "says": says, **give, "path": "Poison Ward"},
        {"answer": "Field Dress and the mace", "says": "Then close wounds.", "items": "8412", "path": "Bind Wounds"}]},
        separators=(",", ":"))


def make(path):
    db = sqlite3.connect(path)
    db.executescript("""
        CREATE TABLE spellpattern (spellid INTEGER PRIMARY KEY, abilitylvl, range, casttime, power, iconColor, icon, scope,
            recast, spellname, spelldesc);
        CREATE TABLE spelleffect (spellid INTEGER PRIMARY KEY, line, fxdict, source, effects);
        CREATE TABLE classspells (class, spellid, source, PRIMARY KEY (class, spellid));
        CREATE TABLE itempattern (patternid INTEGER PRIMARY KEY, itemname, levelreq, itemdesc);
        CREATE TABLE queststeps (questid, step, choices, PRIMARY KEY (questid, step));
        CREATE TABLE spells (id INTEGER PRIMARY KEY, serverid, spellid, addedorder, onHotBar, whereonBar);
        CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after,
            detail, reverted_by);""")
    pat = "INSERT INTO spellpattern VALUES (?, ?, 16880, 3, ?, 486870879, ?, ?, ?, ?, ?)"
    for mine, model, level, amount, power, old, name in tool.RANKS:
        db.execute(pat, (mine, level, power, 1920746744, 1, 5, old, "Target, buff"))
        db.execute(pat, (model, level, 240 if level == 30 else power, 282007337, 1, 5, name, "A buff"))
        db.execute("INSERT INTO spelleffect VALUES (?, 'Target, buff', 0, 'made', '')", (mine,))
        db.execute("INSERT INTO spelleffect VALUES (?, 'x, 10min', 2479736036, 'made', ?)", (model, effects(amount)))
        db.executemany("INSERT INTO classspells VALUES (9, ?, 'made')", [(mine,), (model,)])
    db.execute(pat, (tool.BULWARK, 49, 294, 282007337, 1, 5, "Elemental Bulwark", "A buff"))
    db.execute("INSERT INTO spelleffect VALUES (?, 'x, 10min', 2479736036, 'made', ?)", (tool.BULWARK, effects(55)))
    db.execute(pat, (tool.CLUTCH, 60, 500, 282007337, 2, 4, "Mega's Clutch Ward", "85 (Target)"))
    db.execute("INSERT INTO spelleffect VALUES (?, 'Group, Increase FR by 85, Radius 30, 30min', 2479736036, 'made', ?)",
               (tool.CLUTCH, effects(85, "group", 1800, 10, radius=30)))
    db.execute("INSERT INTO itempattern VALUES (8411, 'Disease Ward', 20, 'This allows you to scribe Disease Ward.')")
    says = dict(zip([(100240, 16), (100316, 13)], tool.SAYS))
    for key, k in tool.STEPS.items():
        db.execute("INSERT INTO queststeps VALUES (?, ?, ?)", (*key, choices(k, says.get(key, "Then it is yours."))))
    db.executemany("INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar) VALUES (?, ?, ?, ?, ?)",
                   [(1, 700184, 4, 1, 3), (1, 700339, 9, 0, -1), (2, 700184, 2, 0, -1)])
    db.commit()
    db.close()


def dump(path, *tables):
    db = sqlite3.connect(path)
    try:
        return {t: sorted(db.execute(f"SELECT * FROM {t}").fetchall(), key=repr) for t in tables}
    finally:
        db.close()


CHANGED = ("spellpattern", "spelleffect", "classspells", "itempattern", "queststeps")


class ClericResistPath(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.path = os.path.join(self.dir.name, "t.db")
        make(self.path)
        self.before = dump(self.path, *CHANGED, "spells")

    def tearDown(self):
        self.dir.cleanup()

    def run_tool(self, *args):
        return tool.main(["--db", self.path, *args])

    def one(self, sql, *args):
        db = sqlite3.connect(self.path)
        try:
            return db.execute(sql, args).fetchone()
        finally:
            db.close()

    def test_the_report_writes_nothing(self):
        self.assertEqual(self.run_tool(), 0)
        self.assertEqual(dump(self.path, *CHANGED, "spells"), self.before)
        self.assertEqual(self.one("SELECT count(*) FROM gm_audit"), (0,))

    def test_the_path_is_the_charts(self):
        self.assertEqual(self.run_tool("--apply"), 0)
        for mine, model, level, amount, power, _, name in tool.RANKS:
            self.assertEqual(self.one("SELECT spellname, power, casttime, recast, scope, icon FROM spellpattern WHERE spellid = ?", mine),
                             (name, power, 3, 5, 1, 282007337))
            for sid in (mine, model):
                e = json.loads(self.one("SELECT effects FROM spelleffect WHERE spellid = ?", sid)[0])
                self.assertEqual((e["scope"], e["duration_s"], tool.amounts(e)), ("target", 1800, {s: (amount, 0) for s in tool.STATS}))
            self.assertEqual(self.one("SELECT group_concat(spellid) FROM classspells WHERE spellid IN (?, ?)", mine, model), (str(mine),))
        e = json.loads(self.one("SELECT effects FROM spelleffect WHERE spellid = 900299")[0])
        self.assertEqual((e["duration_s"], e["effects"][0]["amount"]), (1800, 55))
        line, text = self.one("SELECT line, effects FROM spelleffect WHERE spellid = 701184")
        e = json.loads(text)
        self.assertEqual((e["scope"], "radius" in e, tool.amounts(e)["ar"]), ("target", False, (85, 10)))
        self.assertEqual(line, "Target, Increase FR by 85, 30min")
        self.assertEqual(self.one("SELECT scope FROM spellpattern WHERE spellid = 701184"), (1,))
        self.assertEqual(self.one("SELECT itemname FROM itempattern"), ("Elemental Ward",))

    def test_books_and_picks_keep_their_places(self):
        was = {(q, s): json.loads(c) for q, s, c in self.before["queststeps"]}
        self.run_tool("--apply")
        self.assertEqual(dump(self.path, "spells")["spells"], self.before["spells"])
        for q, s, c in dump(self.path, "queststeps")["queststeps"]:
            for old, new in zip(was[q, s]["options"], json.loads(c)["options"]):
                for k in ("path", "items", "spells"):
                    self.assertEqual(old.get(k), new.get(k))
            for gone in ("Disease Ward", "Flame Ward", "+100"):
                self.assertNotIn(gone, c)
            self.assertEqual(c.count("Poison Ward"), 1, "the path's name alone")

    def test_a_second_run_and_undo(self):
        self.run_tool("--apply")
        done = dump(self.path, *CHANGED)
        audits = self.one("SELECT count(*) FROM gm_audit")
        self.assertEqual(self.run_tool("--apply"), 0)
        self.assertEqual((dump(self.path, *CHANGED), self.one("SELECT count(*) FROM gm_audit")), (done, audits))
        self.assertEqual(self.run_tool("--undo"), 0)
        self.assertEqual(dump(self.path, *CHANGED, "spells"), self.before)

    def test_undo_leaves_a_row_changed_since(self):
        self.run_tool("--apply")
        db = sqlite3.connect(self.path)
        db.execute("UPDATE spellpattern SET power = 1 WHERE spellid = 700184")
        db.commit()
        db.close()
        self.run_tool("--undo")
        self.assertEqual(self.one("SELECT power, spellname FROM spellpattern WHERE spellid = 700184"), (1, "Elemental Ward"))
        self.assertEqual(self.one("SELECT spellname FROM spellpattern WHERE spellid = 700339"), ("Poison Ward",))

    def test_a_row_that_moved_refuses_the_lot(self):
        for sql in ("UPDATE spellpattern SET spellname = 'Other' WHERE spellid = 700454",
                    "UPDATE spelleffect SET effects = replace(effects, ':25', ':30') WHERE spellid = 900258",
                    "UPDATE queststeps SET choices = replace(choices, '+100', '+90') WHERE questid = 100994"):
            db = sqlite3.connect(self.path)
            db.execute(sql)
            db.commit()
            db.close()
            now = dump(self.path, *CHANGED)
            self.assertEqual(self.run_tool("--apply"), 1, sql)
            self.assertEqual(dump(self.path, *CHANGED), now)
            os.remove(self.path)
            make(self.path)


if __name__ == "__main__":
    unittest.main()
