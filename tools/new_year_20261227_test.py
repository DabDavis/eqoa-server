#!/usr/bin/env python3
"""new_year_20261227.py's rows: whole, within the server's bounds, and taken back exactly."""
import json
import math
import sqlite3
import unittest

import new_year_20261227 as t


class Shape(unittest.TestCase):
    def test_the_lights_are_within_a_messages_bounds(self):
        bulbs = 0
        for tpl, shape, p, _ in t.strings():
            if shape == "presents":
                self.assertTrue(all(0 < s <= 10 for b in p["boxes"] for s in b["size"]))
                self.assertLessEqual(len(p["boxes"]), 64)
            else:
                self.assertIn(tpl, [x[0] for x in t.TEMPLATES])
                self.assertLessEqual(len(p["points"]), 600)
                bulbs += len(p["points"])
        print("bulbs:", bulbs)
        self.assertLessEqual(bulbs, 1300)  # of 1,500, with room for another season's

    def test_the_signs_face_out(self):
        s = t.show()
        for x, _, z, yaw, w, h in json.loads(s["signs"]):
            a = math.radians(yaw)
            self.assertGreater(math.sin(a) * (x - t.LAMP[0]) + math.cos(a) * (z - t.LAMP[2]), 15)
        self.assertLessEqual(len(json.loads(s["spots"])), 24)

    def test_words_fit(self):
        for _, name, _, icon, _, words in t.ITEMS:
            self.assertNotEqual(icon, -607649328)  # the spell scrolls' (handlers/scribe.go)
            self.assertTrue(words.isascii() and "|" not in words and len(words) <= 200)
        self.assertTrue(all(len(v[0]) <= 24 for v in [*t.VENDORS, t.KEEPER]))


class Quests(unittest.TestCase):
    def test_every_word_fits_and_nothing_pays(self):
        ids = {i[0] for i in t.ITEMS + t.QUEST_ITEMS}
        for name, _, offer, accept, started, steps in t.QUESTS:
            self.assertLessEqual(len(t.asked(offer).split("\n")[-1]), 127, name)
            self.assertTrue(t.asked(offer).endswith("?"))
            for s in steps:
                self.assertLessEqual(len(s["journal"]), 127)
                self.assertFalse({"xp", "rewardtunar", "factions", "spells", "byclass"} & set(s))
                opts = json.loads(s["choices"])["options"] if s.get("choices") else []
                for a in [accept, s.get("answer", "")] + [o["answer"] for o in opts]:
                    self.assertLessEqual(len(a), 63)
                for words in [offer, started, s["says"]] + [o["says"] for o in opts]:
                    self.assertTrue(words.isascii() and "|" not in words)
                for it in filter(None, s.get("rewarditems", "").split(",")):
                    self.assertIn(int(it.split("*")[0]), ids)
        self.assertEqual([s["count"] for q in t.QUESTS for s in q[5] if s["kind"] == "cheer"], [5, 10, 20])


class Rows(unittest.TestCase):
    def setUp(self):
        self.db = d = sqlite3.connect(":memory:")
        npc = ", ".join(c for c in ["npc_name", "zone", "x_coord", "y_coord", "z_coord", "facing", "world", "npc_id", "hair_color", *t.VENDOR_LOOK])
        d.executescript(f"""CREATE TABLE npcs (id INTEGER PRIMARY KEY, {npc}); INSERT INTO npcs (id, npc_name) VALUES (405, 'Captain Scilond');
            CREATE TABLE gmseasons (name TEXT PRIMARY KEY, active INT DEFAULT 0, note TEXT); CREATE TABLE npcseason (name TEXT PRIMARY KEY, season, note, source);
            CREATE TABLE newyearshow (id INTEGER PRIMARY KEY, season, world, x, y, z, low, high, radius, spots, signs, note, source);
            CREATE TABLE lighttemplates (name TEXT PRIMARY KEY, colors, effect, period, size, bright, cord, cord_width, note, source);
            CREATE TABLE lightstrings (id INTEGER PRIMARY KEY, template, npc, world, shape, params, season, note, source);
            CREATE TABLE itempattern (patternid INTEGER PRIMARY KEY, {', '.join(t.ZERO)}, itemcost, itemicon, equipslot, levelreq, maxstack, duration, classuse, raceuse, procanim, itemname, itemdesc, color);
            CREATE TABLE norentvanish (patternid INTEGER PRIMARY KEY, note, source); CREATE TABLE npcmove (name TEXT PRIMARY KEY, roam, note, source);
            CREATE TABLE npcitem (itemid INTEGER PRIMARY KEY, npcid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber);
            CREATE TABLE itemeffect (patternid INTEGER PRIMARY KEY, line, name, icon, breaks, source, cooldown); CREATE TABLE newyearpops (serverid, partner); CREATE TABLE npcdialog (id INTEGER PRIMARY KEY, name, line, source);
            CREATE TABLE quests (questid INTEGER PRIMARY KEY, name, enabled, giver, minlevel, maxlevel, requires, offer, accept, decline, declined, started, source, marks, notes, events);
            CREATE TABLE queststeps (questid, step, kind, target, items, count, x, y, z, radius, height, journal, answer, says, rewarditems, choices, anyorder, PRIMARY KEY (questid, step));
            INSERT INTO npcs (id, npc_name) VALUES (1, 'Muniel'), (2, 'owl'), (3, 'brownie'), (4, 'marionette'), (5, 'gelatinous cube');
            CREATE TABLE npcaggro (npc_name TEXT PRIMARY KEY, aggressive, note, source); CREATE TABLE charinventory (patternid);
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);""")

    def whole(self):
        return {n: self.db.execute(f"SELECT * FROM {n}").fetchall() for (n,) in self.db.execute(
            "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT IN ('gm_audit', 'sqlite_sequence', ?)", (t.LOG,)).fetchall()}

    def test_applied_once_and_undone(self):
        was = self.whole()
        todo, no = t.plan(self.db)
        self.assertEqual(no, [])
        t.apply(self.db, todo)
        self.assertEqual(self.db.execute("SELECT active FROM gmseasons").fetchall(), [(0,)])
        self.assertEqual(self.db.execute("SELECT count(*) FROM npcitem").fetchone()[0], 12)
        self.assertEqual(self.db.execute("SELECT count(*), max(marks) FROM quests").fetchone(), (4, 0))
        self.assertEqual(self.db.execute("SELECT count(*) FROM npcitem i JOIN npcs n ON n.npc_id = i.npcid").fetchone()[0], 12)
        self.assertEqual(self.db.execute("SELECT count(*), max(npc_type) FROM npcs WHERE npc_name = ?", (t.KEEPER[0],)).fetchone(), (1, 128))
        self.assertEqual(self.db.execute("SELECT season FROM npcseason WHERE name = ?", (t.KEEPER[0],)).fetchone()[0], t.SEASON)
        self.assertEqual(t.plan(self.db), ([], []))
        self.db.execute("UPDATE gmseasons SET active = 0, note = 'turned'")
        self.assertEqual(t.undo(self.db)[1], [])
        self.assertEqual(self.whole(), was)

    def test_a_held_item_and_a_taken_id_are_left(self):
        t.apply(self.db, t.plan(self.db)[0])
        self.db.execute("INSERT INTO charinventory VALUES (993903)")
        self.assertEqual(len(t.undo(self.db)[1]), 2)
        self.db.execute("UPDATE itempattern SET itemname = 'Other'")
        self.assertTrue(any("993903" in n for n in t.plan(self.db)[1]))


if __name__ == "__main__":
    unittest.main()
