"""The raid set must survive Ascended sync and never repurpose an encounter sword."""

import json
import sqlite3
import unittest

import icetomb_loot as loot


class IcetombLootTest(unittest.TestCase):
    def setUp(self):
        self.db = db = sqlite3.connect(":memory:")
        self.addCleanup(db.close)
        db.row_factory = sqlite3.Row
        db.executescript("""
          CREATE TABLE itempattern (
            patternid INTEGER PRIMARY KEY, itemname TEXT, model INTEGER, color INTEGER,
            itemdesc TEXT, itemicon INTEGER, itemcost INTEGER, trade INTEGER, rent INTEGER,
            levelreq INTEGER, raceuse INTEGER, classuse INTEGER, maxstack INTEGER,
            maxhp INTEGER, equipslot INTEGER, attacktype INTEGER, weapondamage INTEGER,
            lore INTEGER, duration INTEGER, craft INTEGER, weaponproc INTEGER, procanim INTEGER,
            fish INTEGER, str INTEGER, sta INTEGER, dex INTEGER, wis INTEGER, cha INTEGER, agi INTEGER,
            intelligence INTEGER, HPMAX INTEGER, POWMAX INTEGER, PoT INTEGER, CR INTEGER, AC INTEGER
          );
          CREATE TABLE itemascended (patternid INTEGER PRIMARY KEY, base INTEGER UNIQUE,
            made TEXT, source TEXT, basemodel INTEGER, baseicon INTEGER);
          CREATE TABLE npcloot (npc_name TEXT, tablename TEXT, chance INTEGER, rolls INTEGER,
            chances TEXT, note TEXT, source TEXT, PRIMARY KEY(npc_name,tablename));
          CREATE TABLE loottables (id INTEGER PRIMARY KEY, tablename TEXT, patternid INTEGER,
            weight INTEGER, minlevel INTEGER, maxlevel INTEGER, source TEXT);
          CREATE TABLE accountinfo (accountid INTEGER, username TEXT, acctlevel INTEGER);
          CREATE TABLE itemaura (patternid INTEGER PRIMARY KEY, color INTEGER, kind INTEGER, note TEXT);
          INSERT INTO accountinfo VALUES(1,'local',2);
          CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at TEXT, accountid INTEGER, username TEXT,
            via TEXT, ip TEXT, action TEXT, tbl TEXT, rowkey TEXT, before TEXT, after TEXT, detail TEXT);
          INSERT INTO itempattern (patternid,itemname,model,rent,equipslot,weapondamage)
            VALUES(1000001,'Icetomb Relic Sword',-403032959,0,15,950);
          INSERT INTO itempattern (patternid,itemname,equipslot,maxstack,itemicon)
            VALUES(700406,'Orb donor',-1,999,1234);
        """)
        db.executemany("""INSERT INTO itempattern
            (patternid,equipslot,attacktype,itemicon,weaponproc,sta) VALUES(?,?,?,321,42,-30)""",
            [(718026, 15, 2), (960145, 12, 1), (6081, 13, 0), (5421, 12, 3), (701198, 14, 1), (1397, 19, 0)])
        db.execute("UPDATE itempattern SET model=7 WHERE patternid=1397")
        db.commit()

    def test_direct_rares(self):
        db = self.db
        loot.stage(db, 1)
        with self.assertRaisesRegex(ValueError, "five orbs"):
            loot.stage(db, 1, rares_only=True)
        db.executescript("""
            ALTER TABLE itempattern ADD COLUMN PR INTEGER;
            ALTER TABLE itempattern ADD COLUMN DR INTEGER;
            ALTER TABLE itempattern ADD COLUMN FR INTEGER;
            ALTER TABLE itempattern ADD COLUMN LR INTEGER;
            ALTER TABLE itempattern ADD COLUMN AR INTEGER;
            CREATE TABLE itemspeed (patternid INTEGER PRIMARY KEY, pct REAL, note TEXT, source TEXT);
            UPDATE npcloot SET rolls=5 WHERE tablename='icetomb orbs';
            INSERT INTO itempattern(patternid,equipslot,attacktype,model,itemicon,weaponproc,AC,CR)
                VALUES(2087,14,5,13,101,7,80,8),(7455,11,0,7,102,4,123,9);
        """)
        before = list(db.iterdump())
        self.assertEqual(len(loot.stage(db, rares_only=True)), 8)
        self.assertEqual(list(db.iterdump()), before)
        with self.assertRaisesRegex(ValueError, "GM account"):
            loot.stage(db, 99, rares_only=True)
        db.execute("UPDATE itempattern SET model=0 WHERE patternid=7455")
        db.commit()
        with self.assertRaisesRegex(ValueError, "wrong donor"):
            loot.stage(db, 1, rares_only=True)
        db.execute("UPDATE itempattern SET model=7 WHERE patternid=7455")
        db.commit()
        self.assertEqual(list(db.iterdump()), before)
        result = loot.stage(db, 1, rares_only=True)
        self.assertEqual(len({r["audit"] for r in result}), 8)
        self.assertEqual(db.execute("SELECT count(*) FROM gm_audit").fetchone()[0], 62)
        rows = db.execute("""SELECT p.*,n.tablename,n.chance,n.rolls,n.chances,l.weight
            FROM npcloot n JOIN loottables l USING(tablename) JOIN itempattern p USING(patternid)
            WHERE n.npc_name='icetomb: the named king' AND n.source='icetomb_rares'
                AND 52 BETWEEN l.minlevel AND l.maxlevel ORDER BY p.itemicon""").fetchall()
        blade, boots = rows
        self.assertNotEqual(blade["tablename"], boots["tablename"])
        for row, chance in ((blade, 2), (boots, 5)):
            self.assertEqual(tuple(row[k] for k in ("chance", "rolls", "chances", "weight")), (chance, 1, "", 1))
            self.assertEqual(tuple(row[k] for k in ("levelreq", "lore", "trade", "weaponproc")), (60, 1, 1, 0))
        self.assertEqual(tuple(blade[k] for k in ("itemname", "equipslot", "classuse", "weapondamage", "dex",
                                                 "sta", "HPMAX", "POWMAX", "AC", "CR")),
                         ("Rimefang", 14, 114, 940, 20, 20, 70, 50, 0, 0))
        self.assertEqual(tuple(boots[k] for k in ("itemname", "equipslot", "classuse", "AC", "wis", "cha",
                                                 "PR", "DR", "FR", "CR", "LR", "AR")),
                         ("Frostvein Treads", 11, 896, 75, 25, 15, 5, 5, 5, 5, 5, 5))
        speed = db.execute("""SELECT pct,kind,color FROM itemspeed JOIN itemaura USING(patternid)
                              WHERE patternid=?""", (boots["patternid"],)).fetchone()
        self.assertEqual(tuple(speed), (3, 5, 0x83DAEDFF))
        after = list(db.iterdump())
        with self.assertRaisesRegex(ValueError, "already in use"):
            loot.stage(db, 1, rares_only=True)
        self.assertEqual(list(db.iterdump()), after)

    def test_audited_raid_only(self):
        before = list(self.db.iterdump())
        self.assertEqual(len(loot.stage(self.db)), 54)
        self.assertEqual(list(self.db.iterdump()), before)
        result = loot.stage(self.db, 1)
        self.assertEqual(len({r["audit"] for r in result}), 54)
        self.assertEqual(self.db.execute("SELECT count(*) FROM gm_audit").fetchone()[0], 54)
        token = self.db.execute("""SELECT p.itemname,p.maxstack,p.lore,p.trade,p.patternid FROM npcloot n
            JOIN loottables l USING(tablename) JOIN itempattern p USING(patternid)
            WHERE n.npc_name='icetomb: the named king' AND n.chance=100 AND n.rolls=4""").fetchall()
        self.assertEqual(len(token), 1)
        self.assertEqual(tuple(token[0])[:4], ("Icetomb Orb", 999, 0, 1))
        choices = self.db.execute("""SELECT p.*, l.weight, l.patternid rusty, f.output partial, f.orb token
            FROM npcloot n JOIN loottables l USING(tablename)
            JOIN icetomb_infusion f ON f.input=l.patternid AND f.cost=2
            JOIN icetomb_infusion g ON g.input=f.output AND g.cost=6 AND g.orb=f.orb
            JOIN itemascended a ON a.patternid=g.output JOIN itempattern p ON p.patternid=g.output
            WHERE n.npc_name='icetomb: the named king' AND n.chance=100 AND n.rolls=2
            AND 52 BETWEEN l.minlevel AND l.maxlevel ORDER BY l.id""").fetchall()
        self.assertEqual(len(choices), 6)
        for row, spec in zip(choices, json.loads(loot.SPEC.read_text())["items"]):
            self.assertEqual(row["itemname"], "Ascended " + spec["name"])
            self.assertEqual(row["model"], spec["armor"]["set"] if "armor" in spec else loot.signed(spec["model"]))
            self.assertEqual((row["weight"], row["rent"], row["lore"], row["trade"], row["weaponproc"]),
                             (1, 1, 1, 1, 0))
            self.assertEqual((row["levelreq"], row["itemicon"], row["raceuse"]), (60, 321, 1023))
            self.assertEqual(row["token"], token[0]["patternid"])
            rusty, partial = (self.db.execute("SELECT * FROM itempattern WHERE patternid=?", (row[k],)).fetchone()
                              for k in ("rusty", "partial"))
            self.assertEqual(rusty["itemname"], "Rusty " + spec["name"])
            self.assertEqual(partial["itemname"], "Uncharged " + spec["name"])
            for stage in (rusty, partial):
                for field in ("equipslot", "attacktype", "classuse"):
                    self.assertEqual(stage[field], row[field], (stage["itemname"], field))
            for key in row.keys():
                if key.lower() in loot.SCALED:
                    self.assertEqual(row[key], (110 * spec["stats"].get(key, 0) + 50) // 100)
                    self.assertEqual(rusty[key], 0)
                    self.assertEqual(partial[key], (row[key]*2 + 1)//3)
        self.assertEqual([(r["equipslot"], r["attacktype"], r["classuse"]) for r in choices],
                         [(15, 2, 13), (14, 1, 99), (13, 0, 31744), (14, 3, 896), (14, 1, 16), (19, 0, 16384)])
        self.assertEqual(tuple(self.db.execute(
            "SELECT rent,equipslot,weapondamage FROM itempattern WHERE patternid=1000001").fetchone()), (0, 15, 950))
        with self.assertRaisesRegex(ValueError, "already exists"):
            loot.stage(self.db, 1)
        self.assertEqual(self.db.execute("SELECT count(*) FROM itempattern").fetchone()[0], 33)

    def test_bad_donor_rolls_back_previous_pieces_and_audit(self):
        self.db.execute("UPDATE itempattern SET attacktype=4 WHERE patternid=5421")
        self.db.commit()
        before = list(self.db.iterdump())
        with self.assertRaisesRegex(ValueError, "wrong source"):
            loot.stage(self.db, 1)
        self.assertEqual(list(self.db.iterdump()), before)


if __name__ == "__main__":
    unittest.main()
