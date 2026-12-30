import json
import os
import sqlite3
import subprocess
import sys
import tempfile
import unittest

import tarlin_lift_20261230 as tool

HERE = os.path.dirname(os.path.abspath(__file__))


class Lift(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.path = os.path.join(self.dir.name, "db")
        db = sqlite3.connect(self.path)
        db.execute("CREATE TABLE queststeps (questid, step, kind, target, world DEFAULT 0, x DEFAULT 0, y DEFAULT 0, "
                   "z DEFAULT 0, radius DEFAULT 15, height DEFAULT 0, events DEFAULT '')")
        db.execute("INSERT INTO queststeps (questid, step, kind, target, x, y, z, radius, events) VALUES "
                   "(100910, 2, 'reach', '', 5630, 94, 9453, 40, ?)", (json.dumps(tool.STEP2),))
        db.execute("INSERT INTO queststeps (questid, step, kind, target) VALUES (100910, 3, 'kill', 'Tarlin''s guard')")
        db.execute("INSERT INTO queststeps (questid, step, kind, target) VALUES (100910, 4, 'loot', 'Tarlin')")
        db.commit()
        db.close()

    def tearDown(self):
        self.dir.cleanup()

    def run_tool(self, *args):
        r = subprocess.run([sys.executable, "-E", "-s", os.path.join(HERE, "tarlin_lift_20261230.py"), "--db", self.path,
                            *args], capture_output=True, text=True)
        return r.returncode, r.stdout.strip()

    def rows(self):
        db = sqlite3.connect(self.path)
        out = db.execute("SELECT step, x, y, z, radius, height, events FROM queststeps ORDER BY step").fetchall()
        db.close()
        return out

    def test_report_apply_again_undo(self):
        before = self.rows()
        self.assertEqual(self.run_tool(), (0, "3 row(s) to change (report only; --apply to write)"))
        self.assertEqual(self.rows(), before)
        self.assertEqual(self.run_tool("--apply"), (0, "applied: 3 row(s)"))
        two, three, four = self.rows()
        self.assertTrue(json.loads(two[6])[1]["group"])
        self.assertEqual(three[1:6], (5630.0, 44.0, 9453.0, 40.0, 20.0))
        self.assertEqual(json.loads(four[6]), tool.AGAIN)
        self.assertEqual(self.run_tool("--apply"), (0, "applied: 0 row(s)"))
        self.assertEqual(self.run_tool("--undo"), (0, "undone: 3 row(s), 0 left as they are"))
        self.assertEqual(self.rows(), before)

    def test_a_moved_row_stops_it(self):
        db = sqlite3.connect(self.path)
        db.execute("UPDATE queststeps SET events='[{\"on\":\"done\",\"do\":\"popup\",\"text\":\"x\"}]' WHERE step=4")
        db.commit()
        db.close()
        before = self.rows()
        code, out = self.run_tool("--apply")
        self.assertEqual(code, 1, out)
        self.assertIn("refused", out)
        self.assertEqual(self.rows(), before)


if __name__ == "__main__":
    unittest.main()
