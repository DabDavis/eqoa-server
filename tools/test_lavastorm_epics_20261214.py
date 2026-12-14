#!/usr/bin/env python3
"""Exercise #3228 against disposable SQLite files."""
import contextlib
import io
from pathlib import Path
import sqlite3
import tempfile
import unittest

import lavastorm_epics_20261214 as tool


SCHEMA = """
CREATE TABLE quests (questid INTEGER PRIMARY KEY, name TEXT, enabled INTEGER,
                     repeatable INTEGER, minlevel INTEGER, maxlevel INTEGER, giver TEXT);
CREATE TABLE queststeps (
    questid INTEGER, step INTEGER, kind TEXT, target TEXT, npcid INTEGER, items TEXT,
    count INTEGER, chance REAL, world INTEGER, x REAL, y REAL, z REAL, radius REAL,
    events TEXT, rewarditems TEXT, tunar INTEGER DEFAULT 0, height REAL DEFAULT 0,
    xp INTEGER DEFAULT 0, PRIMARY KEY (questid, step));
CREATE TABLE npcs (id INTEGER PRIMARY KEY, npc_name TEXT NOT NULL, world INTEGER);
CREATE TABLE npcspawnonly (name TEXT PRIMARY KEY, note TEXT NOT NULL, source TEXT NOT NULL);
CREATE TABLE npcdeath (name TEXT, trigger TEXT);
CREATE TABLE charquests (serverid INTEGER, questid INTEGER, done INTEGER NOT NULL, step INTEGER);
CREATE TABLE itemascended (id INTEGER);
CREATE TABLE npcstands (npc_row INTEGER);
CREATE TABLE charquestresume (serverid INTEGER, questid INTEGER);
"""


class ActivationTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.db = Path(directory.name) / "live copy.db"
        self.receipt = Path(directory.name) / "undo.json"
        with contextlib.closing(sqlite3.connect(self.db)) as db, db:
            db.executescript(SCHEMA)
            for quest, giver in (tool.MEGA | tool.AKTANA).items():
                title = "The Megametamilipizon" if quest in tool.MEGA else "Aktana the Flamekissed"
                db.execute("INSERT INTO quests VALUES (?, ?, 1, 0, 60, 60, ?)", (quest, title, giver))
                steps = tool.expected_steps(quest, activated=False)
                if quest in tool.AKTANA:
                    steps.append(tool.ordinary(6, "give", giver, "701137"))
                for row in steps:
                    db.execute(f"INSERT INTO queststeps (questid, {tool.STEP_COLUMNS}, xp) "
                               "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                               (quest, *row, 25000 if row[0] == 6 else 0))
            db.executemany("INSERT INTO npcs VALUES (?, ?, 3)", [
                (121428, "gargoyle patroller"), (121429, "gargoyle patroller"),
                (121430, "gargoyle patroller"), (121431, "gargoyle patroller"),
                (121432, "gargoyle patroller"), (121433, "fire imp protector"),
                (122685, "Megametamilipizon")])
            db.execute("INSERT INTO charquests VALUES (1, 101068, 1, 0)")
            db.execute("INSERT INTO npcspawnonly VALUES ('unrelated', '', 'other')")

    def sql(self, statement):
        with contextlib.closing(sqlite3.connect(self.db)) as db, db:
            return db.execute(statement).fetchall()

    def cli(self, *args):
        output = io.StringIO()
        with contextlib.redirect_stdout(output), contextlib.redirect_stderr(output):
            status = tool.main([str(self.db), "--vanilla", "--server-stopped",
                                "--matching-build-deployed", *map(str, args)])
        return status, output.getvalue()

    def activate(self):
        status, output = self.cli("--apply", "--backup", self.receipt)
        self.assertEqual(status, 0, output)

    def test_dry_run_activation_and_exact_undo(self):
        old = self.sql("SELECT * FROM queststeps ORDER BY questid, step")
        self.assertEqual(self.cli()[0], 0)
        self.assertFalse(self.receipt.exists())
        self.assertEqual(self.sql("SELECT * FROM queststeps ORDER BY questid, step"), old)
        self.activate()
        rows = self.sql("SELECT * FROM queststeps ORDER BY questid, step")
        updated = [(row[0], row[1], row[5]) for prev, row in zip(old, rows) if prev != row]
        self.assertEqual(updated, [
            (101058, 2, "701135"), (101058, 4, "701136"),
            (101068, 4, "701131, 701132, 701133"), (101077, 4, "701131, 701132, 701133"),
            (101087, 2, "701135"), (101087, 4, "701136")])
        for before, after in zip(old, rows):
            self.assertEqual(before[:5] + before[6:13] + before[14:],
                             after[:5] + after[6:13] + after[14:])
            if after[0] in tool.MEGA and after[1] == 4:
                self.assertIn("brood", after[13])
                self.assertNotIn("Megametamilipizon", after[13])
            else:
                self.assertEqual(before[13], after[13])
        self.assertEqual(self.sql("SELECT name FROM npcspawnonly ORDER BY name"),
                         [("fire imp protector",), ("gargoyle patroller",), ("megametamilipizon",), ("unrelated",)])
        self.assertEqual(self.sql("SELECT * FROM charquests"), [(1, 101068, 1, 0)])
        self.sql("INSERT INTO npcspawnonly VALUES ('later unrelated', '', 'other')")
        status, output = self.cli("--undo", "--backup", self.receipt)
        self.assertEqual(status, 0, output)
        self.assertEqual(self.sql("SELECT * FROM queststeps ORDER BY questid, step"), old)
        self.assertEqual(self.sql("SELECT name FROM npcspawnonly ORDER BY name"),
                         [("later unrelated",), ("unrelated",)])

    def test_refuses_in_flight_and_checkpoints_on_apply_and_undo(self):
        self.sql("INSERT INTO charquests VALUES (2, 101077, 0, 4)")
        self.assertIn("charquests", self.cli("--apply", "--backup", self.receipt)[1])
        self.sql("DELETE FROM charquests WHERE done=0")
        self.sql("INSERT INTO charquestresume VALUES (2, 101087)")
        self.assertIn("charquestresume", self.cli("--apply", "--backup", self.receipt)[1])
        self.assertFalse(self.receipt.exists())
        self.sql("DELETE FROM charquestresume")
        self.activate()
        self.sql("INSERT INTO charquestresume VALUES (2, 101087)")
        self.assertIn("charquestresume", self.cli("--undo", "--backup", self.receipt)[1])
        self.assertEqual(self.sql("SELECT count(*) FROM npcspawnonly"), [(4,)])

    def test_wrong_shard_and_standing_exception(self):
        self.sql("INSERT INTO itemascended VALUES (1)")
        self.assertIn("Ascended", self.cli("--apply", "--backup", self.receipt)[1])
        self.sql("DELETE FROM itemascended")
        self.sql("INSERT INTO npcstands VALUES (121431)")
        self.assertIn("standing exception", self.cli("--apply", "--backup", self.receipt)[1])
        self.assertFalse(self.receipt.exists())

    def test_selective_preconditions_reject_drift(self):
        variations = (
            ("INSERT INTO npcs VALUES (777, ' Gargoyle Patroller$ ', 2)", "identities"),
            ("UPDATE npcs SET world=2 WHERE id=121433", "identities"),
            ("INSERT INTO npcspawnonly VALUES ('#121428', '', 'other')", "gates"),
            ("INSERT INTO npcdeath VALUES ('gargoyle patroller', 'old event')", "death trigger"),
            ("UPDATE queststeps SET chance=0.5 WHERE questid=101087 AND step=3", "steps differ"),
            ("UPDATE queststeps SET tunar=33 WHERE questid=101068 AND step=4", "unexpected tunar"),
            ("UPDATE quests SET repeatable=1 WHERE questid=101068", "header"),
        )
        pristine = self.db.read_bytes()
        for statement, error in variations:
            with self.subTest(statement=statement):
                self.db.write_bytes(pristine)
                self.sql(statement)
                status, output = self.cli("--apply", "--backup", self.receipt)
                self.assertEqual(status, 1)
                self.assertIn(error, output)
                self.assertFalse(self.receipt.exists())

    def test_backup_exists_refusal_rolls_back(self):
        self.receipt.write_text("original", encoding="utf-8")
        old = self.sql("SELECT * FROM queststeps ORDER BY questid, step")
        self.assertEqual(self.cli("--apply", "--backup", self.receipt)[0], 1)
        self.assertEqual(self.receipt.read_text(encoding="utf-8"), "original")
        self.assertEqual(self.sql("SELECT * FROM queststeps ORDER BY questid, step"), old)
        self.assertEqual(self.sql("SELECT name FROM npcspawnonly"), [("unrelated",)])

    def test_failing_write_rolls_back(self):
        self.sql("""CREATE TRIGGER fail_gate BEFORE INSERT ON npcspawnonly
                    WHEN NEW.name='megametamilipizon' BEGIN SELECT raise(ABORT, 'test'); END""")
        old = self.sql("SELECT * FROM queststeps ORDER BY questid, step")
        self.assertIn("test", self.cli("--apply", "--backup", self.receipt)[1])
        self.assertEqual(self.sql("SELECT * FROM queststeps ORDER BY questid, step"), old)
        self.assertEqual(self.sql("SELECT name FROM npcspawnonly"), [("unrelated",)])
        self.assertFalse(self.receipt.exists())

    def test_unintended_same_scope_write_rolls_back(self):
        self.sql("""CREATE TRIGGER alter_xp AFTER UPDATE ON queststeps
                    WHEN NEW.questid=101068 AND NEW.step=4
                    BEGIN UPDATE queststeps SET xp=xp+1
                    WHERE questid=101068 AND step=6; END""")
        old = self.sql("SELECT * FROM queststeps ORDER BY questid, step")
        self.assertIn("outside the requested preimages", self.cli("--apply", "--backup", self.receipt)[1])
        self.assertEqual(self.sql("SELECT * FROM queststeps ORDER BY questid, step"), old)
        self.assertFalse(self.receipt.exists())

    def test_undo_rejects_drift_reapply_and_other_database(self):
        self.activate()
        self.assertEqual(self.cli("--apply", "--backup", self.receipt.with_name("new.json"))[0], 1)
        other = self.db.with_name("other.db")
        other.write_bytes(self.db.read_bytes())
        before, self.db = self.db, other
        self.assertIn("different release or database", self.cli("--undo", "--backup", self.receipt)[1])
        self.db = before
        self.sql("UPDATE queststeps SET xp=xp+1 WHERE questid=101068 AND step=6")
        self.assertIn("drifted", self.cli("--undo", "--backup", self.receipt)[1])
        self.assertEqual(self.sql("SELECT count(*) FROM npcspawnonly"), [(4,)])

    def test_missing_opt_in_or_server_attestation_is_rejected(self):
        for required in ("--vanilla", "--server-stopped", "--matching-build-deployed"):
            flags = ["--vanilla", "--server-stopped", "--matching-build-deployed"]
            flags.remove(required)
            with self.subTest(required=required), contextlib.redirect_stderr(io.StringIO()):
                with self.assertRaises(SystemExit) as exit_error:
                    tool.main([str(self.db), *flags])
                self.assertEqual(exit_error.exception.code, 2)


if __name__ == "__main__":
    unittest.main()
