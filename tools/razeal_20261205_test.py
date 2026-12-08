"""Exercise the Razeal data update and guarded installer on both shard modes."""

from contextlib import redirect_stdout
import io
import json
from pathlib import Path
import sqlite3
import tempfile
import unittest

import razeal_20261205 as raid
import seed_guide_gaps as sgg


def installed_raid():
    db = sqlite3.connect(":memory:", isolation_level=None)
    db.executescript("""
        CREATE TABLE classtemplates (
            name TEXT PRIMARY KEY, hp_pct INTEGER, melee_pct INTEGER, special TEXT DEFAULT '', special_chance INTEGER DEFAULT 0,
            special_damage REAL DEFAULT 0, special_fixed INTEGER DEFAULT 0, special_every REAL DEFAULT 0,
            special_first REAL DEFAULT 0, special_jitter REAL DEFAULT 0, special_from INTEGER DEFAULT 0,
            special_fx INTEGER DEFAULT 0, abilities TEXT DEFAULT '[]', note TEXT DEFAULT '',
            resist_kind TEXT DEFAULT '', resist_pct INTEGER DEFAULT 0
        );
        CREATE TABLE npcs (id INTEGER PRIMARY KEY, world INTEGER, npc_name TEXT, npc_level INTEGER);
        CREATE TABLE gmtriggers (slot INTEGER PRIMARY KEY, name TEXT, enabled INTEGER, steps TEXT, notes TEXT);
        CREATE TABLE quests (questid INTEGER PRIMARY KEY, name TEXT, giver TEXT, repeatable INTEGER, events TEXT, started TEXT, notes TEXT);
        CREATE TABLE queststeps (
            questid INTEGER, step INTEGER, kind TEXT, target TEXT, world INTEGER, x REAL, y REAL, z REAL, radius REAL, height REAL,
            journal TEXT, events TEXT, items TEXT, rewarditems TEXT, byclass TEXT, choices TEXT, PRIMARY KEY (questid, step)
        );
        CREATE TABLE charquests (serverid INTEGER, questid INTEGER, step INTEGER, done INTEGER);
        CREATE TABLE itempattern (
            patternid INTEGER PRIMARY KEY, itemname TEXT, lore INTEGER DEFAULT 0, HPMAX INTEGER DEFAULT 100, itemicon INTEGER DEFAULT 0,
            equipslot INTEGER DEFAULT 4, attacktype INTEGER DEFAULT 0, maxstack INTEGER DEFAULT 1, rent INTEGER DEFAULT 1
        );
        CREATE TABLE itemascended (patternid INTEGER PRIMARY KEY, base INTEGER UNIQUE, made TEXT, source TEXT);
        CREATE TABLE charinventory (patternid INTEGER);
        CREATE TABLE loottables (
            id INTEGER PRIMARY KEY AUTOINCREMENT, tablename TEXT, patternid INTEGER, weight INTEGER, minlevel INTEGER, maxlevel INTEGER, source TEXT
        );
        CREATE TABLE npcloot (npc_name TEXT, tablename TEXT, chance INTEGER, rolls INTEGER, note TEXT, source TEXT, PRIMARY KEY (npc_name, tablename));
        CREATE TABLE spellpattern (spellid INTEGER PRIMARY KEY);
        CREATE TABLE spelleffect (spellid INTEGER PRIMARY KEY);
        INSERT INTO classtemplates (name, hp_pct, melee_pct, special, special_damage, abilities) VALUES
            ('razeal moloch', 2188, 1450, 'Critical Hit', 38.235, '[{"kind":"rampage","chance":15}]'),
            ('mist of razeal', 42, 100, '', 0, '[]'), ('spawning mist', 42, 120, '', 0, '[]');
        INSERT INTO npcs VALUES (162533, 5, 'Mist of Razeal', 60), (162534, 5, 'Spawning Mist', 60), (50, 0, 'Mist of Razeal', 51);
        INSERT INTO gmtriggers VALUES (120, 'Razeal Moloch', 1, '[]', 'old raid'), (121, 'Spawning Mist Multiplies', 1, '[]', 'same');
        INSERT INTO quests VALUES (101443, 'Destroy Razeal', 'Razeal Moloch', 1,
            '[{"on":"accept","do":"trigger","trigger":"Razeal Moloch"}]', '', '');
        INSERT INTO queststeps (questid, step, kind, target, events) VALUES (101443, 1, 'kill', 'Razeal Moloch', '');
        INSERT INTO charquests VALUES (100, 101443, 1, 0), (200, 101443, 1, 1);
        INSERT INTO itempattern (patternid, itemname, equipslot) VALUES
            (960148, 'Pendant of Razeal', 4), (990483, 'Pendant of Razeal', 4), (8007, 'Pendant of the Diviner', 4),
            (7433, 'Boots of the Chosen', 11), (701572, 'Marr Blessed Alloy', -1), (990580, 'glowing amethyst', -1);
        INSERT INTO npcloot VALUES ('razeal moloch', 'razeal moloch', 100, 3, '', 'guide gaps'),
            ('razeal moloch', 'zp armour gems', 100, 1, '', 'guide gaps');
        INSERT INTO loottables (tablename, patternid, weight, minlevel, maxlevel, source) VALUES
            ('razeal moloch', 960148, 1, 1, 100, 'guide gaps'), ('zp armour gems', 990580, 1, 1, 100, 'guide gaps');
        INSERT INTO spellpattern VALUES (460), (905020), (905021), (905022);
        INSERT INTO spelleffect SELECT spellid FROM spellpattern;
    """)
    return db


class RazealUpdateTest(unittest.TestCase):
    def test_plan_apply_and_undo_for_both_shards(self):
        for shard in ("live", "heirloom"):
            with self.subTest(shard=shard), tempfile.TemporaryDirectory() as home:
                db = installed_raid()
                self.addCleanup(db.close)
                before = sgg.snapshot(db, raid.TABLES)
                plans = Path(home) / "razeal-plan.json"
                with redirect_stdout(io.StringIO()):
                    raid.upgrade(db, shard, plan_path=plans)
                self.assertEqual(sgg.snapshot(db, raid.TABLES), before)

                sgg.apply_plan(db, plans, lambda _: None)
                hp, special, resist_kind, resist_pct, abilities = db.execute(
                    "SELECT hp_pct, special, resist_kind, resist_pct, abilities FROM classtemplates WHERE name=?", (raid.BOSS,),
                ).fetchone()
                self.assertEqual((hp, special, resist_kind, resist_pct), (10942, "", "AR:70,FR:70,CR,DR,LR,PR,MIND", 30))
                armor = {a["melee_kind"]: a["taken_pct"] for a in json.loads(abilities) if a["kind"] == "meleekind"}
                self.assertEqual(armor, {"slash": 75, "pierce": 75, "blunt": 75})
                self.assertEqual(db.execute("SELECT npc_level FROM npcs ORDER BY id").fetchall(), [(51,), (68,), (68,)])
                self.assertEqual(db.execute("SELECT lore FROM itempattern WHERE itemname='Pendant of Razeal' ORDER BY patternid").fetchall(), [(1,), (0,)])
                self.assertEqual(db.execute("SELECT chance, rolls FROM npcloot WHERE tablename='razeal pendant'").fetchone(), (100, 2))
                self.assertEqual(db.execute("SELECT patternid FROM loottables WHERE tablename='razeal pendant'").fetchall(), [(960148,)])
                self.assertEqual(db.execute("SELECT rolls FROM npcloot WHERE tablename='zp armour gems'").fetchone(), (1,))
                drops = db.execute("SELECT i.itemname FROM loottables l JOIN itempattern i USING(patternid) WHERE l.tablename=?", (raid.BOSS,)).fetchall()
                prefix = "Ascended " if shard == "heirloom" else ""
                self.assertCountEqual(drops, [(prefix + name,) for name in raid.GEAR.values()] + [(raid.ALLOY[1],)])
                events, = db.execute("SELECT events FROM queststeps WHERE questid=101443 AND step=1").fetchone()
                self.assertEqual(json.loads(events)[0]["on"], "near")
                self.assertEqual(db.execute("SELECT * FROM charquests ORDER BY serverid").fetchall(), [(100, 101443, 1, 0), (200, 101443, 1, 1)])

                if shard == "heirloom":
                    db.execute("INSERT INTO charinventory SELECT patternid FROM itemascended LIMIT 1")
                    with self.assertRaisesRegex(SystemExit, "is now referenced"):
                        raid.undo(db)
                    db.execute("DELETE FROM charinventory")
                with redirect_stdout(io.StringIO()):
                    raid.undo(db)
                self.assertEqual(sgg.snapshot(db, raid.TABLES), before)

    def test_stale_plan_refuses_the_whole_update(self):
        db = installed_raid()
        self.addCleanup(db.close)
        with tempfile.TemporaryDirectory() as home:
            plans = Path(home) / "razeal-plan.json"
            with redirect_stdout(io.StringIO()):
                raid.upgrade(db, "live", plan_path=plans)
            db.execute("UPDATE gmtriggers SET notes='edited after planning' WHERE slot=120")
            before = sgg.snapshot(db, raid.TABLES)
            with self.assertRaisesRegex(SystemExit, "changed since the plan"):
                sgg.apply_plan(db, plans, lambda _: None)
            self.assertEqual(sgg.snapshot(db, raid.TABLES), before)


if __name__ == "__main__":
    unittest.main()
