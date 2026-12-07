"""path_reward_tags_20261207.py on a small made-up database: the report writes nothing; --apply names each path quest
option's path by its spells' and scrolls' names (a level 20 pick, the 30/40/49 rewards), the cleric's 49 resist pick by
elimination, and leaves a stay option, an option already named, one of no path a step can't place (the enchanter's
merchant spell beside its two paths'), a weapon-only step and
every other quest; a Weakened record of a reward is reported, not offered; a second run finds nothing to do; --undo puts
back exactly what it wrote and leaves a step changed after it. LINES is the server's archivistPathLines."""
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
          700300: "Gleaming Bastion", 700301: "Marble Barrier", 700310: "Hallowed Bastion", 700311: "Granite Barrier",
          700462: "Limitless Mind", 700468: "Power Surge", 6102: "Mind Rush", 990001: "Weakened Marble Barrier"}
ITEMS = {5001: "Disease Ward", 5002: "Field Dress", 5101: "magic staff", 5102: "enchanted mace", 5201: "Hallowed Morningstar",
         980001: "Hammer of Absolution", 980002: "Mace of Repentence", 5011: "Fortify", 5012: "Shining Bastion",
         5013: "Clay Barrier", 5301: "Sword of Purity", 5302: "Hammer of Humility", 5401: "Mithril Eagle Rod",
         5402: "Crystal Staff"}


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


# questid: (import key or other source, step, choices)
QUESTS = {
    100100: ("1-20/fayspire/cleric/L20", 3, ch(opt("Disease Ward", items="5001, 5101"), opt("Field Dress", items="5002,5102"))),
    100957: ("30,40,49/group-1-good/L30-cleric", 1, ch(opt("Poison Ward and the Morningstar", "700100", "5201"),
                                                        opt("Bind Wounds and the Morningstar", "700101", "5201"))),
    100963: ("30,40,49/group-1-good/L49-cleric", 1, ch(opt("First Aid and Remedy with the Hammer", "700601, 700602", "980001"),
                                                        opt("First Aid and Remedy with the Mace", "700601,700602", "980002"),
                                                        opt("Ward of Blessings with the Hammer", "700700", "980001"),
                                                        opt("Ward of Blessings with the Mace", "700700", "980002"))),
    100200: ("1-20/qeynos/paladin/L20", 2, ch(opt("Fortify", items="5011"), opt("Shining Bastion", items="5012"),
                                              opt("Clay Barrier", items="5013"))),
    100950: ("30,40,49/group-1-good/L30-paladin", 1, ch(opt("Gleaming Bastion and the Sword", "700300", "5301"),
                                                         opt("Gleaming Bastion and the Hammer", "700300", "5302"),
                                                         opt("Marble Barrier and the Sword", "700301", "5301"),
                                                         opt("Marble Barrier and the Hammer", "700301", "5302"),
                                                         opt("Not yet", stay=True))),
    100951: ("30,40,49/group-1-good/L40-paladin", 1, ch(opt("Hallowed Bastion", "700310", path="Gleaming Bastion"),
                                                         opt("Granite Barrier", "700311"))),
    100973: ("30,40,49/group-2-good/L40-enchanter", 1, ch(opt("Limitless Mind", "700462"), opt("Power Surge", "700468"),
                                                           opt("Mind Rush", "6102"))),
    100977: ("30,40,49/group-2-good/L49-enchanter", 1, ch(opt("The Rod", items="5401"), opt("The Staff", items="5402"))),
    100500: ("1-20/fayspire/cleric/L10", 1, ch(opt("Poison Ward", "700100"), opt("Bind Wounds", "700101"))),
    100600: ("a GM's 30,40,49/group-1-good/L30-cleric", 1, ch(opt("Poison Ward", "700100"), opt("Bind Wounds", "700101"))),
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
            reverted_by INTEGER);""")
        for qid, (key, step, choices) in QUESTS.items():
            source = key if key.startswith("a GM") else f"EQOA-Data {key} (tools/import_quests.py)"
            db.execute("INSERT INTO quests VALUES (?, ?, 1, ?)", (qid, f"Quest {qid}", source))
            db.execute("INSERT INTO queststeps VALUES (?, ?, 'talk', 'Trainer', 'Choose.', ?)", (qid, step, choices))
            db.execute("INSERT INTO queststeps VALUES (?, ?, 'talk', 'Trainer', 'Talk.', '')", (qid, step + 10))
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

    def paths(self, qid):
        (text,), = self.q("SELECT choices FROM queststeps WHERE questid = ? AND choices <> ''", qid)
        return [o.get("path") for o in json.loads(text)["options"]]

    def test_report_apply_again_undo(self):
        before = self.snap()
        out = self.run_tool()
        self.assertIn("7 step(s) to write, 18 option(s) to name; 1 named already", out)
        self.assertIn("'Ward of Blessings with the Hammer' -> 'Poison Ward' (by elimination)", out)
        self.assertIn("'Mind Rush': of no path by name, none by elimination", out)
        self.assertIn("1 record(s) found", out)
        self.assertIn("spellpattern 990001 'Weakened Marble Barrier', of quest 100950", out)
        self.assertEqual(self.snap(), before)

        out = self.run_tool("--apply")
        self.assertIn("applied: 7 step(s)", out)
        self.assertEqual(self.paths(100100), ["Poison Ward", "Bind Wounds"])
        self.assertEqual(self.paths(100957), ["Poison Ward", "Bind Wounds"])
        self.assertEqual(self.paths(100963), ["Bind Wounds", "Bind Wounds", "Poison Ward", "Poison Ward"])
        self.assertEqual(self.paths(100200), ["Secure", "Gleaming Bastion", "Marble Barrier"])
        self.assertEqual(self.paths(100950), ["Gleaming Bastion", "Gleaming Bastion", "Marble Barrier", "Marble Barrier", None])
        self.assertEqual(self.paths(100951), ["Gleaming Bastion", "Marble Barrier"])
        self.assertEqual(self.paths(100973), ["Expansive Mind", "Power Jet", None])
        for qid in (100977, 100500, 100600):
            self.assertEqual(self.paths(qid), [None] * len(json.loads(QUESTS[qid][2])["options"]), qid)
        # the rest of each option as it was
        (text,), = self.q("SELECT choices FROM queststeps WHERE questid = 100950 AND step = 1")
        got = json.loads(text)
        for o in got["options"]:
            o.pop("path", None)
        self.assertEqual(got, json.loads(QUESTS[100950][2]))
        self.assertEqual(self.q("SELECT count(*) FROM gm_audit WHERE tbl = 'queststeps' AND action = 'update'")[0][0], 7)

        self.assertIn("0 step(s) to write, 0 option(s) to name; 19 named already", self.run_tool())
        self.assertIn("undone: 7 step(s), 0 left", self.run_tool("--undo"))
        self.assertEqual(self.snap(), before)
        self.assertIn("undone: 0 step(s), 0 left", self.run_tool("--undo"))

    def test_a_step_changed_since_is_left(self):
        self.run_tool("--apply")
        db = sqlite3.connect(self.db)
        db.execute("UPDATE queststeps SET choices = 'a GM edit' WHERE questid = 100963 AND step = 1")
        db.commit()
        db.close()
        self.assertIn("undone: 6 step(s), 1 left", self.run_tool("--undo"))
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

    def test_lines_are_the_servers(self):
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


if __name__ == "__main__":
    unittest.main()
