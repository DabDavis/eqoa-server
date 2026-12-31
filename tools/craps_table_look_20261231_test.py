"""tools/craps_table_look_20261231.py on what craps_table_20261231.py leaves."""
import math
import re
import unittest
from pathlib import Path

import craps_table_20261231 as first
import craps_table_20261231_test as base
import craps_table_look_20261231 as t

HERE = Path(__file__).parent.parent


class Look(unittest.TestCase):
    def setUp(self):
        base.CrapsTable.setUp(self)
        first.apply(self.db)

    dump = base.CrapsTable.dump

    def test_apply_twice_and_undo(self):
        before = self.dump()
        self.assertEqual(t.apply(self.db), 4)
        self.assertEqual(t.apply(self.db), 0)
        self.assertEqual(self.db.execute("SELECT table_npc FROM crapstables").fetchall(), [(t.TABLE,)])
        self.assertEqual(self.db.execute("SELECT count(*) FROM gm_audit WHERE action = 'update'").fetchone()[0], 4)
        self.assertEqual(t.undo(self.db), (4, []))
        self.assertEqual(self.dump(), before)

    def test_a_table_a_gm_moved_stays(self):
        self.db.execute("UPDATE npcs SET x_coord = 100, z_coord = 200, y_coord = 5, facing = 0 WHERE npc_name = ?", (t.TABLE,))
        t.apply(self.db)
        x, y, z, f = self.db.execute("SELECT x_coord, y_coord, z_coord, facing FROM npcs WHERE npc_name = ?", (t.TABLE,)).fetchone()
        self.assertEqual((x, y, z, f), (100, 5, 200, 0))
        self.assertEqual(self.db.execute("SELECT x_coord, y_coord, z_coord, facing FROM npcs WHERE npc_name = ?", (t.DEALER,)).fetchone(), (100, 5, 200 - t.DEALER_BACK, 0))

    def test_the_place(self):
        for x, z in ((23405.2, 19646.3), (23413.62, 19643.68), (23421.2, 19646.1)):  # Talvin, New Year's nearest, a chess table
            self.assertGreater(math.hypot(t.NEW_TABLE[0] - x, t.NEW_TABLE[1] - z), 5)

    def test_the_shapes(self):
        boxes = t.table()
        self.assertLessEqual(len(boxes), 64)
        for b in boxes:
            self.assertTrue(all(0 < s <= 10 for s in b["size"]), b)
        go = (HERE / "internal/handlers/crapsshow.go").read_text(encoding="utf-8")
        said = {k: float(re.search(rf"{k}\s*= ([\d.]+)", go)[1]) for k in ("crapsBedWide", "crapsBedLong", "crapsFelt", "crapsRail")}
        self.assertEqual(said, dict(crapsBedWide=t.WIDE, crapsBedLong=t.LONG, crapsFelt=t.FELT, crapsRail=t.RAIL))


if __name__ == "__main__":
    unittest.main()
