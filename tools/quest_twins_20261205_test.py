#!/usr/bin/env python3
"""tools/quest_twins_20261205.py on a made-up database: the three pairs made to exclude each other, the two path
finals' requires taking either twin, a character's unfinished twin taken, a second --apply a no-op, --undo exact,
and a final whose requires a GM changed left alone. No game data.

    python3 tools/quest_twins_20261205_test.py
"""
import contextlib
import io
import os
import sqlite3
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import import_quests as iq  # noqa: E402
import quest_twins_20261205 as t5  # noqa: E402

qt = t5.qt


def make_db(path):
    db = sqlite3.connect(path, isolation_level=None)
    db.executescript(iq.QUEST_DDL)
    db.executescript("""
    CREATE TABLE gm_audit (id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, accountid INTEGER NOT NULL,
        username TEXT NOT NULL, via TEXT NOT NULL, ip TEXT NOT NULL, action TEXT NOT NULL, tbl TEXT NOT NULL DEFAULT '',
        rowkey TEXT NOT NULL DEFAULT '', before TEXT, after TEXT, detail TEXT NOT NULL DEFAULT '', reverted_by INTEGER);
    CREATE TABLE characters (serverid INTEGER PRIMARY KEY, charName TEXT);
    CREATE TABLE quest_import_quests (key TEXT PRIMARY KEY, questid INTEGER NOT NULL, file TEXT NOT NULL,
        digest TEXT NOT NULL, enabled INTEGER NOT NULL);
    """)
    for qid, (name, key) in qt.TWINS.items():
        db.execute("INSERT INTO quests (questid, name, enabled) VALUES (?, ?, 1)", (qid, name))
        db.execute("INSERT INTO quest_import_quests VALUES (?, ?, 'x.json', ?, 1)", (key, qid, iq.digest(db, qid)))
    for qid, (name, key, before, _) in t5.REQUIRES.items():
        db.execute("INSERT INTO quests (questid, name, enabled, requires) VALUES (?, ?, 1, ?)", (qid, name, before))
        db.execute("INSERT INTO quest_import_quests VALUES (?, ?, 'x.json', ?, 1)", (key, qid, iq.digest(db, qid)))
    db.executemany("INSERT INTO characters VALUES (?, ?)", [(1, "PathFirst"), (2, "Both")])
    db.executemany("INSERT INTO charquests (serverid, questid, step, done, slot, updated) VALUES (?, ?, ?, ?, ?, ?)", [
        (1, 100927, 0, 1, 1, ""), (1, 100768, 2, 0, 2, ""),   # finished the path step, the side quest left in the log
        (2, 100929, 0, 1, 3, ""), (2, 100771, 0, 1, 4, ""),   # finished both: kept
    ])
    return db


def state(db):
    return (db.execute("SELECT * FROM charquests ORDER BY serverid, questid").fetchall(),
            db.execute("SELECT questid, excludes, requires FROM quests ORDER BY questid").fetchall(),
            db.execute("SELECT key, digest FROM quest_import_quests ORDER BY key").fetchall())


def run(*argv):
    with contextlib.redirect_stdout(io.StringIO()) as out:
        code = t5.main(list(argv))
    return code, out.getvalue()


class QuestTwins1205(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.path = os.path.join(self.dir.name, "q.db")
        self.db = make_db(self.path)

    def tearDown(self):
        self.db.close()
        self.dir.cleanup()

    def test_apply_and_undo(self):
        before = state(self.db)
        code, out = run("--db", self.path)
        self.assertEqual(code, 0)
        self.assertEqual(state(self.db), before, "a report wrote")
        self.assertIn("would set quest 100930", out)
        code, out = run("--db", self.path, "--apply")
        self.assertEqual(code, 0, out)
        ex = dict(self.db.execute("SELECT questid, excludes FROM quests WHERE questid IN (100767,100768,100771,100869,100927,100929)"))
        self.assertEqual(ex, {100927: "100768", 100768: "100927", 100929: "100771", 100771: "100929",
                              100869: "100767", 100767: "100869"})
        req = dict(self.db.execute("SELECT questid, requires FROM quests WHERE questid IN (100871, 100930)"))
        self.assertEqual(req, {100871: "100868|100770, 100869|100767, 100870",
                               100930: "100927|100768, 100928, 100929|100771"})
        held = {(s, q) for s, q in self.db.execute("SELECT serverid, questid FROM charquests")}
        self.assertEqual(held, {(1, 100927), (2, 100929), (2, 100771)})
        for qid in list(qt.TWINS) + list(t5.REQUIRES):
            key = self.db.execute("SELECT key FROM quest_import_quests WHERE questid = ?", (qid,)).fetchone()[0]
            dg = self.db.execute("SELECT digest FROM quest_import_quests WHERE key = ?", (key,)).fetchone()[0]
            self.assertEqual(dg, iq.digest(self.db, qid), qid)
        mid = state(self.db)
        code, out = run("--db", self.path, "--apply")
        self.assertEqual(code, 0, out)
        self.assertIn("already applied", out)
        self.assertEqual(state(self.db), mid)
        code, out = run("--db", self.path, "--undo")
        self.assertEqual(code, 0, out)
        self.assertEqual(state(self.db), before)

    def test_a_changed_final_is_left(self):
        self.db.execute("UPDATE quests SET requires = '100927' WHERE questid = 100930")
        code, out = run("--db", self.path, "--apply")
        self.assertEqual(code, 0, out)
        self.assertIn("quest 100930: requires is '100927'", out)
        self.assertEqual(self.db.execute("SELECT requires FROM quests WHERE questid = 100930").fetchone()[0], "100927")


if __name__ == "__main__":
    unittest.main()
