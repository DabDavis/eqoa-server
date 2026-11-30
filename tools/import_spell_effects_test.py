#!/usr/bin/env python3
"""import_spell_effects.py's guard: --apply and --clear replace or empty the whole spelleffect table, so they
refuse once a row carries effects (written since the import by other tools and the GM panel)."""
import os
import sqlite3
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import import_spell_effects as ise  # noqa: E402


def make(path, effects):
    db = sqlite3.connect(path)
    db.executescript("""
        CREATE TABLE spellpattern (spellid INTEGER PRIMARY KEY, spellname TEXT NOT NULL);
        CREATE TABLE spelleffect (spellid INTEGER PRIMARY KEY, line TEXT NOT NULL, fxdict INTEGER NOT NULL,
                                  source TEXT NOT NULL, effects TEXT NOT NULL DEFAULT '');
        INSERT INTO spellpattern VALUES (1, 'Bolt');
    """)
    db.execute("INSERT INTO spelleffect VALUES (1, 'Target, Decrease Hitpoints by 10', 0, 'gm', ?)", (effects,))
    db.commit()
    db.close()


class Guard(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp(dir=os.environ.get("TMPDIR"))
        self.path = os.path.join(self.dir, "eqoa.db")

    def run_tool(self, *args):
        return subprocess.run([sys.executable, os.path.join(HERE, "import_spell_effects.py"), "--db", self.path, *args],
                              capture_output=True, text=True)

    def rows(self):
        db = sqlite3.connect(self.path)
        try:
            return db.execute("SELECT spellid, line, effects FROM spelleffect").fetchall()
        finally:
            db.close()

    def test_clear_refused_with_effects(self):
        make(self.path, '{"v":1,"effects":[]}')
        before = self.rows()
        r = self.run_tool("--clear")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("refused", r.stderr)
        self.assertEqual(self.rows(), before)

    def test_apply_refused_with_effects(self):
        make(self.path, '{"v":1,"effects":[]}')
        before = self.rows()
        r = self.run_tool("--apply", "--eqoa-data", self.dir)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("refused", r.stderr)
        self.assertEqual(self.rows(), before)

    def test_counts(self):
        make(self.path, "")
        db = sqlite3.connect(self.path)
        self.assertEqual(ise.written_elsewhere(db), 0, "the import's own rows: no effects")
        db.execute("UPDATE spelleffect SET effects = '{}'")
        self.assertEqual(ise.written_elsewhere(db), 1)
        db.execute("DROP TABLE spelleffect")
        self.assertEqual(ise.written_elsewhere(db), 0, "no table yet")
        db.close()

    def test_clear_allowed_without_effects(self):
        make(self.path, "")
        r = self.run_tool("--clear")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.rows(), [])


if __name__ == "__main__":
    unittest.main()
