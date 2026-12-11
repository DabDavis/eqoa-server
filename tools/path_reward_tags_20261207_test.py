"""path_reward_tags_20261207.py on a small made-up database: the report writes nothing and prints every option it would add;
--apply gives the level 20, 30 and 40 picks' options "path" (by their spells' and scrolls' names), the level 49 rewards'
"for" (a path's specialized ability for its path, its non-specialized for the other lines and the mixed, an option of both
a path's as its specialized) and the level 60 epics' (a path's epic abilities for it, a path's 49 specialized for the mixed
and a line of no specialized 49, the third for everyone, an epic of no table name by elimination); it adds, after the
options written before, the era's abilities a 49 or 60 step lacks (a 49's with each of its weapons, an Ascended step's
Ascended record), names a missing record and makes none; it leaves a stay option, an option tagged already, one of no path
a step can't place, an epic's item step and every other quest; a second run finds nothing to do; --undo puts back exactly
what it wrote, the added options gone, and leaves a step changed after it. LINES is the server's archivistPathLines, and
the era tables name its lines."""
import json
import os
import re
import sqlite3
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
TOOL = os.path.join(HERE, "path_reward_tags_20261207.py")
GO_LINES = os.path.join(HERE, "..", "internal", "handlers", "archivistpaths.go")
sys.path.insert(0, HERE)
import path_reward_tags_20261207 as tool  # noqa: E402

SPELLS = {700100: "Poison Ward", 700101: "Bind Wounds", 700601: "First Aid", 700602: "Remedy", 700700: "Ward of Blessings",
          700800: "Elemental Bulwark", 701001: "Ruddish's Unassailable Faith", 701002: "Ruddish's Inspiring Piety",
          701003: "Mega's Mighty Carapace", 701004: "Mega's Clutch Ward", 701005: "Abolish Death",
          700310: "Hallowed Bastion", 700311: "Granite Barrier", 700320: "Sacred Bastion", 700321: "Reinforce",
          700322: "Blessed Bastion", 700323: "Bulwark", 701101: "Talimus's Diamond Barrier", 701102: "Talimus's Adamantine Barrier",
          701103: "Ozmo's Infuriating Jeer", 701104: "Ozmo's Careful Teasing", 701105: "Celestial Light",
          700462: "Limitless Mind", 700468: "Power Surge", 6102: "Mind Rush", 700575: "Boundless Mind", 700618: "Infinite Mind",
          700650: "Power Flux", 700651: "Power Stream", 701201: "Ascended Ahrianna's Generous Gift",
          701202: "Ascended Ahrianna's Blessed Boon", 701203: "Ascended Jen`Tylis' Overarching Greed",
          701204: "Jen`Tylis' Lust for Power", 701205: "Ascended Power Flux", 701206: "Ascended Eldritch Rune",
          790618: "Ascended Infinite Mind"}
ASCENDED = (701201, 701202, 701203, 701205, 701206, 790618)  # spellascended: the Heirloom 60 epics' records
ITEMS = {5001: "Disease Ward", 5002: "Field Dress", 5101: "magic staff", 5102: "enchanted mace", 5201: "Hallowed Morningstar",
         980001: "Hammer of Absolution", 980002: "Mace of Repentence", 5011: "Fortify", 5012: "Shining Bastion",
         5013: "Clay Barrier", 5401: "Mithril Eagle Rod", 5402: "Glory of Elddar", 5501: "The Staff of Divinity",
         5502: "Judgement"}


def opt(answer, spells="", items="", **more):
    o = {"answer": answer, "says": "Then it is yours."}
    if spells:
        o["spells"] = spells
    if items:
        o["items"] = items
    o.update(more)
    return o


def ch(*opts):
    return json.dumps({"ask": "Which do you take?", "options": list(opts)}, separators=(",", ":"))


# questid: (import key or other source, [(step, choices)])
QUESTS = {
    100100: ("1-20/fayspire/cleric/L20", [(3, ch(opt("Disease Ward", items="5001, 5101"), opt("Field Dress", items="5002,5102")))]),
    100101: ("homelands/jalraeth/L20/cleric", [(5, ch(opt("Disease Ward", items="5001"), opt("Field Dress", items="5002")))]),
    100957: ("30,40,49/group-1-good/L30-cleric", [(1, ch(opt("Poison Ward and the Morningstar", "700100", "5201"),
                                                         opt("Bind Wounds and the Morningstar", "700101", "5201")))]),
    100963: ("30,40,49/group-1-good/L49-cleric", [(1, ch(opt("First Aid and Remedy with the Hammer", "700601, 700602", "980001"),
                                                         opt("First Aid and Remedy with the Mace", "700601,700602", "980002"),
                                                         opt("Ward of Blessings with the Hammer", "700700", "980001"),
                                                         opt("Ward of Blessings with the Mace", "700700", "980002")))]),
    100901: ("60/good-healer/reward-cleric", [(1, ch(opt("Unassailable Faith", "701001"), opt("Inspiring Piety", "701002"),
                                                     opt("Mighty Carapace", "701003"), opt("Clutch Ward", "701004"),
                                                     opt("Ward of Blessings", "700700"), opt("Abolish Death", "701005"))),
                                              (2, ch(opt("The Staff", items="5501"), opt("The Hammer", items="980001")))]),
    100200: ("1-20/qeynos/paladin/L20", [(2, ch(opt("Fortify", items="5011"), opt("Shining Bastion", items="5012"),
                                                opt("Clay Barrier", items="5013")))]),
    100951: ("30,40,49/group-1-good/L40-paladin", [(1, ch(opt("Hallowed Bastion", "700310", path="Gleaming Bastion"),
                                                          opt("Granite Barrier", "700311"), opt("Not yet", stay=True)))]),
    100953: ("30,40,49/group-1-good/L49-paladin", [(1, ch(opt("Sacred Bastion", "700320"), opt("Reinforce", "700321"),
                                                          opt("Blessed Bastion", "700322"), opt("Bulwark", "700323"))),
                                                   (2, ch(opt("Judgement", items="5502"), opt("The Hammer", items="980001")))]),
    100902: ("60/good-tank/reward-paladin", [(1, ch(opt("Diamond Barrier", "701101"), opt("Adamantine Barrier", "701102"),
                                                    opt("Infuriating Jeer", "701103"), opt("Careful Teasing", "701104"),
                                                    opt("Blessed Bastion", "700322"), opt("Celestial Light", "701105")))]),
    100904: ("60/evil-caster/reward-enchanter", [(1, ch(opt("Generous Gift", "701201"), opt("Blessed Boon", "701202"),
                                                        opt("Overarching Greed", "701203"), opt("Ascended Power Flux", "701205"),
                                                        opt("Ascended Eldritch Rune", "701206")))]),
    100973: ("30,40,49/group-2-good/L40-enchanter", [(1, ch(opt("Limitless Mind", "700462"), opt("Power Surge", "700468"),
                                                            opt("Mind Rush", "6102")))]),
    100977: ("30,40,49/group-2-good/L49-enchanter", [(1, ch(opt("Boundless Mind", "700575"), opt("Infinite Mind", "700618"),
                                                            opt("Power Flux", "700650"), opt("Power Stream", "700651"))),
                                                     (2, ch(opt("The Rod", items="5401"), opt("The Glory", items="5402")))]),
    100500: ("1-20/fayspire/cleric/L10", [(1, ch(opt("Poison Ward", "700100"), opt("Bind Wounds", "700101")))]),
    100600: ("a GM's 30,40,49/group-1-good/L49-cleric", [(1, ch(opt("Remedy", "700602"), opt("First Aid", "700601")))]),
}

WANT = {  # (questid, step) -> (key, each option's tag)
    (100100, 3): ("path", ["Poison Ward", "Bind Wounds"]),
    (100101, 5): ("path", ["Poison Ward", "Bind Wounds"]),
    (100957, 1): ("path", ["Poison Ward", "Bind Wounds"]),
    (100963, 1): ("for", ["Bind Wounds", "Bind Wounds", "Poison Ward", "Poison Ward",  # then added: the non-specialized
                          "Bind Wounds, Elemental Guard, mixed", "Bind Wounds, Elemental Guard, mixed",
                          "Poison Ward, Elemental Guard, mixed", "Poison Ward, Elemental Guard, mixed"]),
    (100901, 1): ("for", ["Bind Wounds", "Bind Wounds", "Poison Ward", "Poison Ward", "Elemental Guard, mixed", "all",
                          "Elemental Guard, mixed"]),  # Remedy added: the Broken reward's other 49
    (100901, 2): ("for", [None, None]),
    (100200, 2): ("path", ["Secure", "Gleaming Bastion", "Marble Barrier"]),
    (100951, 1): ("path", ["Gleaming Bastion", "Marble Barrier", None]),
    (100953, 1): ("for", ["Secure, Marble Barrier, mixed", "Gleaming Bastion, Marble Barrier, mixed", "Gleaming Bastion", "Secure"]),
    (100953, 2): ("for", [None, None]),
    (100902, 1): ("for", ["Secure", "Secure", "Gleaming Bastion", "Gleaming Bastion", "Marble Barrier, mixed", "all",
                          "Marble Barrier, mixed"]),  # Bulwark added
    (100904, 1): ("for", ["Power Jet", "Power Jet", "Expansive Mind", "mixed", "all", "mixed"]),  # Ascended Infinite Mind added
    (100973, 1): ("path", ["Expansive Mind", "Power Jet", None]),
    (100977, 1): ("for", ["Power Jet, mixed", "Expansive Mind", "Power Jet", "Expansive Mind, mixed"]),
    (100977, 2): ("for", [None, None]),
    (100500, 1): ("path", [None, None]),
    (100600, 1): ("for", [None, None]),
}


class T(unittest.TestCase):
    def setUp(self):
        self.d = tempfile.mkdtemp()
        self.db = os.path.join(self.d, "e.db")
        db = sqlite3.connect(self.db)
        db.executescript("""CREATE TABLE quests (questid INTEGER PRIMARY KEY, name TEXT, enabled INTEGER, source TEXT);
            CREATE TABLE queststeps (questid INTEGER, step INTEGER, kind TEXT, target TEXT, journal TEXT,
            choices TEXT NOT NULL DEFAULT '', PRIMARY KEY (questid, step));
            CREATE TABLE spellpattern (spellid INTEGER PRIMARY KEY, spellname TEXT);
            CREATE TABLE itempattern (patternid INTEGER PRIMARY KEY, itemname TEXT);
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, accountid INTEGER NOT NULL,
            username TEXT, via TEXT, ip TEXT, action TEXT, tbl TEXT, rowkey TEXT, before TEXT, after TEXT, detail TEXT,
            reverted_by INTEGER);
            CREATE TABLE spellascended (spellid INTEGER PRIMARY KEY, base INTEGER);""")
        db.executemany("INSERT INTO spellascended VALUES (?, 0)", [(i,) for i in ASCENDED])
        for qid, (key, steps) in QUESTS.items():
            source = key if key.startswith("a GM") else f"EQOA-Data {key} (tools/import_quests.py)"
            db.execute("INSERT INTO quests VALUES (?, ?, 1, ?)", (qid, f"Quest {qid}", source))
            for step, choices in steps:
                db.execute("INSERT INTO queststeps VALUES (?, ?, 'talk', 'Trainer', 'Choose.', ?)", (qid, step, choices))
            db.execute("INSERT INTO queststeps VALUES (?, 9, 'talk', 'Trainer', 'Talk.', '')", (qid,))
        db.executemany("INSERT INTO spellpattern VALUES (?, ?)", SPELLS.items())
        db.executemany("INSERT INTO itempattern VALUES (?, ?)", ITEMS.items())
        db.commit()
        db.close()

    def run_tool(self, *args):
        r = subprocess.run([sys.executable, "-E", "-s", TOOL, "--db", self.db, *args], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        return r.stdout

    def q(self, sql, *a):
        db = sqlite3.connect(self.db)
        try:
            return db.execute(sql, a).fetchall()
        finally:
            db.close()

    def snap(self):
        return self.q("SELECT questid, step, choices FROM queststeps ORDER BY questid, step")

    def tags(self, qid, step, key):
        (text,), = self.q("SELECT choices FROM queststeps WHERE questid = ? AND step = ?", qid, step)
        return [o.get(key) for o in json.loads(text)["options"]]

    def test_report_apply_again_undo(self):
        before = self.snap()
        out = self.run_tool()
        self.assertIn("12 step(s) to write, 41 option(s) to tag, 7 to add; 1 tagged already; 1 option(s) of tagged steps "
                      "left untagged; 1 missing record(s)", out)
        self.assertIn("'Diamond Barrier' for 'Secure' (by elimination)", out)
        self.assertIn("'Reinforce' for 'Gleaming Bastion, Marble Barrier, mixed' (the Secure path's non-specialized)", out)
        self.assertIn("'Blessed Bastion' for 'Marble Barrier, mixed' (the Gleaming Bastion path's 49 specialized: the Broken", out)
        self.assertIn("'Mind Rush': of no path by name, none by elimination", out)
        # every option it would add: quest, step, answer, spell id, items, for
        for add in ("add: quest 100963 'Quest 100963' step 1: 'Elemental Bulwark and the Hammer of Absolution' spell 700800 "
                    "items 980001 for 'Bind Wounds, Elemental Guard, mixed'",
                    "add: quest 100963 'Quest 100963' step 1: 'First Aid and the Mace of Repentence' spell 700601 items 980002 "
                    "for 'Poison Ward, Elemental Guard, mixed'",
                    "add: quest 100901 'Quest 100901' step 1: 'Remedy' spell 700602 for 'Elemental Guard, mixed'",
                    "add: quest 100902 'Quest 100902' step 1: 'Bulwark' spell 700323 for 'Marble Barrier, mixed'",
                    "add: quest 100904 'Quest 100904' step 1: 'Ascended Infinite Mind' spell 790618 for 'mixed'"):
            self.assertIn(add, out)
        self.assertEqual(out.count("  add: "), 7)
        # an Ascended step's record that does not exist is not made, nor the plain one offered
        self.assertIn("missing record: quest 100904 'Quest 100904' step 1: the Expansive Mind path's epic ability: Ascended "
                      "Jen`Tylis' Lust for Power (the plain record Jen`Tylis' Lust for Power [701204] is not offered", out)
        self.assertNotIn("add: quest 100953", out)  # the paladin's 49 has all four
        self.assertEqual(self.snap(), before)

        self.assertIn("applied: 12 step(s)", self.run_tool("--apply"))
        for (qid, step), (key, want) in WANT.items():
            self.assertEqual(self.tags(qid, step, key), want, (qid, step))
            other = "for" if key == "path" else "path"
            if (qid, step) != (100951, 1):
                self.assertEqual(self.tags(qid, step, other), [None] * len(want), (qid, step, other))
        # Keep the original option indices and gear, with one ability per pick.
        (text,), = self.q("SELECT choices FROM queststeps WHERE questid = 100963 AND step = 1")
        got = json.loads(text)
        for o in got["options"]:
            o.pop("for", None)
        was = json.loads(QUESTS[100963][1][0][1])
        was["options"][0]["answer"] = "Remedy and the Hammer of Absolution"
        was["options"][1]["answer"] = "Remedy and the Mace of Repentence"
        for o in was["options"][:2]:
            o["spells"] = "700602"
        self.assertEqual(got["options"][:4], was["options"])
        self.assertEqual(got["options"][4], {"answer": "Elemental Bulwark and the Hammer of Absolution", "says": "Then it is yours.",
                                             "spells": "700800", "items": "980001"})
        self.assertEqual(self.q("SELECT count(*) FROM gm_audit WHERE tbl = 'queststeps' AND action = 'update'")[0][0], 12)

        out = self.run_tool()
        self.assertIn("0 step(s) to write, 0 option(s) to tag, 0 to add; 49 tagged already", out)
        self.assertNotIn("  add: ", out)
        self.assertIn("undone: 12 step(s), 0 left", self.run_tool("--undo"))
        self.assertEqual(self.snap(), before)
        self.assertIn("undone: 0 step(s), 0 left", self.run_tool("--undo"))

    def test_a_step_changed_since_is_left(self):
        self.run_tool("--apply")
        db = sqlite3.connect(self.db)
        db.execute("UPDATE queststeps SET choices = 'a GM edit' WHERE questid = 100963 AND step = 1")
        db.commit()
        db.close()
        self.assertIn("undone: 11 step(s), 1 left", self.run_tool("--undo"))
        self.assertEqual(self.q("SELECT choices FROM queststeps WHERE questid = 100963 AND step = 1")[0][0], "a GM edit")

    def test_refused_without_the_audit(self):
        db = sqlite3.connect(self.db)
        db.execute("DROP TABLE gm_audit")
        db.commit()
        db.close()
        before = self.snap()
        self.assertIn("REFUSED: no gm_audit table", subprocess.run(
            [sys.executable, "-E", "-s", TOOL, "--db", self.db, "--apply"], capture_output=True, text=True).stdout)
        self.assertEqual(self.snap(), before)

    def test_exact_key_is_the_servers(self):
        for name, want in (("Disease Ward (CL)", "disease ward"), ("  Klik`Anon  Cocktail$ ", "klik'anon cocktail"),
                           ("Fortify (PAL, CL)", "fortify")):
            self.assertEqual(tool.exact_key(name), want)

    def test_lines_are_the_servers_and_the_era_names_them(self):
        with open(GO_LINES, encoding="utf-8") as f:
            src = f.read()
        body = src[src.index("var archivistPathLines = map[int][][]string{"):]
        body = body[:body.index("\n}\n")]
        go, cls = {}, None
        for line in body.splitlines()[1:]:
            if m := re.match(r"^\t(\d+): \{", line):
                cls = int(m.group(1))
                go[cls] = []
            elif m := re.match(r"^\t\t\{(.*)\},", line):
                go[cls].append(re.findall(r'"((?:[^"\\]|\\.)*)"', m.group(1)))
        self.assertEqual(go, tool.LINES)
        for table in (tool.ERA49, tool.ERA60):
            self.assertEqual(set(table), set(range(15)))
            for c, t in table.items():
                self.assertLessEqual(set(t) - {""}, {ln[0] for ln in tool.LINES[c]}, c)
        for c, t in tool.ERA49.items():
            self.assertEqual(len(t), 2, c)


if __name__ == "__main__":
    unittest.main()
