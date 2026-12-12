#!/usr/bin/env python3
"""shard_sync_20261115.py's NPC matching on two small shards (petitions 2193, 2194, 2198: the 2026-11-15 run doubled
every NPC a GM had moved far, renamed or remade on one shard, and brought back rows a GM had deleted).

A row of the database both shards were cloned from (an id below SHARED_NPC_IDS) is the same NPC on both whatever a GM
did to it since: moved 120 away, renamed, given a new body. So is a row made since under the same id, name and world (the
same tool run on both), and a row the same audited insert made on each shard under different ids. Those are compared
and updated, never copied. A row only one shard has is copied, unless the other shard deleted it: by an audited delete
of that id (whatever name the row had by then), or, for a shared row, with no audit at all (left, listed)."""
import importlib.util
import json
import os
import sqlite3
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("shard_sync", os.path.join(HERE, "shard_sync_20261115.py"))
ss = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ss)

SCHEMA = """
CREATE TABLE accountinfo (accountid INTEGER PRIMARY KEY, username TEXT);
CREATE TABLE itempattern (patternid INTEGER PRIMARY KEY, itemname TEXT, equipslot INTEGER, levelreq INTEGER);
CREATE TABLE spellpattern (spellid INTEGER PRIMARY KEY, spellname TEXT, abilitylvl INTEGER);
CREATE TABLE quests (questid INTEGER PRIMARY KEY, source TEXT, name TEXT, giver TEXT);
CREATE TABLE heirlooms (patternid INTEGER PRIMARY KEY);
CREATE TABLE itemimported (patternid INTEGER PRIMARY KEY, base INTEGER);
CREATE TABLE familiars (patternid INTEGER PRIMARY KEY);
CREATE TABLE heroes_stock (id INTEGER PRIMARY KEY, patternid INTEGER);
CREATE TABLE npcloot (npc_name TEXT, tablename TEXT, PRIMARY KEY (npc_name, tablename));
CREATE TABLE npcs (id INTEGER PRIMARY KEY AUTOINCREMENT, npc_name TEXT, world INTEGER, x_coord REAL, y_coord REAL,
    z_coord REAL, facing INTEGER, npc_level INTEGER, modelid INTEGER, dt_kill DATE, hp_percent INTEGER, npc_id INTEGER);
CREATE TABLE npcrespawn (npc_row INTEGER PRIMARY KEY, seconds REAL NOT NULL, note TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'gm');
CREATE TABLE gm_audit (id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, accountid INTEGER NOT NULL,
    username TEXT NOT NULL, via TEXT NOT NULL, ip TEXT NOT NULL, action TEXT NOT NULL, tbl TEXT NOT NULL DEFAULT '',
    rowkey TEXT NOT NULL DEFAULT '', before TEXT, after TEXT, detail TEXT NOT NULL DEFAULT '', reverted_by INTEGER);
INSERT INTO accountinfo VALUES (1, 'dab');
"""

# (id, name, world, x, z, level, model): the rows both shards have as they were cloned
SHARED = [
    (122786, "Graumaud Ritualist", 0, 24395.5, 3539.7, 60, 1893243078),   # Heirloom's GM moves it 119 away
    (123092, "cillieane viturille", 5, 5718.0, 3032.0, 56, 1909591809),   # Heirloom renames it and gives it a body
    (118891, "reaver of Graumord", 0, 25100.0, 3600.0, 61, 555),          # left alone: its respawn must stay its own
    (123099, "plague toxicologist", 5, 5522.0, 3080.0, 57, 1478191744),   # Heirloom renames it, then deletes it
    (108167, "sphere of annihilation", 0, 14951.0, 27419.0, 62, 1145480715),  # Heirloom deletes it, no row audit
    (100, "a rat", 0, 100.0, 100.0, 1, 7),
]
SPLIT = ss.SHARED_NPC_IDS if hasattr(ss, "SHARED_NPC_IDS") else 162560


def row(i, name, world, x, z, level, model):
    return dict(id=i, npc_name=name, world=world, x_coord=x, y_coord=50.0, z_coord=z, facing=0, npc_level=level,
                modelid=model, dt_kill=None, hp_percent=100, npc_id=0)


def put(db, r):
    db.execute("INSERT INTO npcs (" + ", ".join(r) + ") VALUES (" + ", ".join("?" for _ in r) + ")", tuple(r.values()))


def audit(db, at, user, action, rk, before, after, detail):
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 1, ?, 'game', '', ?, 'npcs', ?, ?, ?, ?)",
               (at, user, action, json.dumps(rk, separators=(",", ":")), json.dumps(before) if before else None,
                json.dumps(after) if after else None, detail))


def make(path, side):
    db = sqlite3.connect(path)
    db.executescript(SCHEMA)
    db.execute("CREATE TABLE shard_label(shard TEXT)")
    db.execute("INSERT INTO shard_label VALUES (?)", ("heirloom" if side == "H" else "live",))
    if side == "H":
        db.execute("INSERT INTO heirlooms VALUES (5)")
    for s in SHARED:
        put(db, row(*s))
    db.execute("INSERT INTO npcrespawn VALUES (118891, 3600, 'an hour', 'gm')")
    surgeon = "the Last House's named (the owner, 2026-11-10): tools/pod_wiki_20261110.py"
    feast = "the user: Freeport's Harvest Feast; ~/charmigrate/harvest_feast_20261108.py"
    tool = "the Dracoliche on the Isle of Dread (the owner, 2026-11-14): tools/dracoliche_20261114.py"
    if side == "H":
        b = row(*SHARED[0]); a = dict(b, x_coord=24276.9, z_coord=3544.9)
        db.execute("UPDATE npcs SET x_coord = 24276.9, z_coord = 3544.9 WHERE id = 122786")
        audit(db, "2026-11-14T02:19:12Z", "forestwood", "update", {"id": 122786}, b, a, "/move in the game: Graumaud Ritualist")
        b = row(*SHARED[1]); a = dict(b, npc_name="cyanea virullata", modelid=185486062, x_coord=5751.0)
        db.execute("UPDATE npcs SET npc_name = 'cyanea virullata', modelid = 185486062, x_coord = 5751.0 WHERE id = 123092")
        audit(db, "2026-11-13T08:33:36Z", "funyun", "update", {"id": 123092}, b, a, "")
        b = dict(row(*SHARED[3]), npc_name="last house toxicologist")
        db.execute("DELETE FROM npcs WHERE id = 123099")
        audit(db, "2026-11-12T17:24:15Z", "forestwood", "delete", {"id": 123099}, b, None,
              "/delete in the game: last house toxicologist (row 123099)")
        db.execute("DELETE FROM npcs WHERE id = 108167")
        # the same tool run on both shards, under its own id here, then moved far by a GM
        d = row(168709, "Dracoliche", 0, 25550.0, 3098.0, 70, 3981833002)
        put(db, dict(d, x_coord=25700.0))
        audit(db, "2026-11-14T04:53:02Z", "dracoliche", "insert", {"id": 168709}, None, d, tool)
        audit(db, "2026-11-14T06:10:54Z", "funyun", "update", {"id": 168709}, d, dict(d, x_coord=25700.0), "")
        # the same tool's row, cloned by a GM (a new body) and the first deleted: a clone of a clone is still that row
        m = row(SPLIT + 20, "Master Surgeon", 5, 4590.0, 3632.0, 58, 1893243078)
        put(db, dict(m, id=SPLIT + 40, x_coord=4547.0, z_coord=3725.0, modelid=-1482901058))
        audit(db, "2026-11-10T03:00:00Z", "dab", "insert", {"id": SPLIT + 20}, None, m, surgeon)
        audit(db, "2026-11-13T05:50:00Z", "forestwood", "insert", {"id": SPLIT + 30}, None, dict(m, id=SPLIT + 30),
              f"/clone in the game: Master Surgeon (row {SPLIT + 20}), a copy of NPC {SPLIT + 20}")
        audit(db, "2026-11-13T05:51:00Z", "forestwood", "delete", {"id": SPLIT + 20}, m, None, "/delete in the game")
        audit(db, "2026-11-13T05:52:58Z", "forestwood", "insert", {"id": SPLIT + 40}, None, dict(m, id=SPLIT + 40),
              f"/clone in the game: Master Surgeon (row {SPLIT + 30}), a copy of NPC {SPLIT + 30}")
        audit(db, "2026-11-13T05:53:08Z", "forestwood", "delete", {"id": SPLIT + 30}, dict(m, id=SPLIT + 30), None, "/delete in the game")
        # a feast both shards' tool made; Heirloom's GM took its own away
        f = row(SPLIT + 50, "Harvest Vendor", 0, 25290.0, 15740.0, 1, 77)
        audit(db, "2026-11-08T08:40:00Z", "dab", "insert", {"id": SPLIT + 50}, None, f, feast)
        audit(db, "2026-11-12T08:25:11Z", "funyun", "delete", {"id": SPLIT + 50}, f, None, "")
        # a named NPC an unaudited tool made on each shard under its own id; Heirloom's GM moved it far
        put(db, row(SPLIT + 60, "Noroxus Prime", 5, 4000.0, 3900.0, 60, 9))
        # Heirloom's own new content (an id of its own above the shared range)
        put(db, row(SPLIT + 5, "Equipment Dyer", 0, 18779.0, 10958.0, 50, 2749054946))
        audit(db, "2026-11-12T10:00:00Z", "dab", "insert", {"id": SPLIT + 5}, None,
              row(SPLIT + 5, "Equipment Dyer", 0, 18779.0, 10958.0, 50, 2749054946), "a dyer by the Outfitter")
    else:
        d = row(162773, "Dracoliche", 0, 25550.0, 3098.0, 70, 3981833002)
        put(db, d)
        audit(db, "2026-11-14T04:54:23Z", "dracoliche", "insert", {"id": 162773}, None, d, tool)
        m = row(SPLIT + 3, "Master Surgeon", 5, 4590.0, 3632.0, 58, 1893243078)
        put(db, m)
        audit(db, "2026-11-10T03:01:00Z", "dab", "insert", {"id": SPLIT + 3}, None, m, surgeon)
        f = row(SPLIT + 7, "Harvest Vendor", 0, 25290.0, 15740.0, 1, 77)
        put(db, f)
        audit(db, "2026-11-08T08:41:17Z", "dab", "insert", {"id": SPLIT + 7}, None, f, feast)
        put(db, row(SPLIT + 9, "Noroxus Prime", 5, 4300.0, 3600.0, 60, 9))
        # Live's own row under the id Heirloom's dyer has: another NPC
        put(db, row(SPLIT + 5, "Harvest Scarecrow", 0, 25212.0, 15559.0, 1, 3248582016))
        audit(db, "2026-11-08T08:41:17Z", "dab", "insert", {"id": SPLIT + 5}, None,
              row(SPLIT + 5, "Harvest Scarecrow", 0, 25212.0, 15559.0, 1, 3248582016), "Freeport's Harvest Feast")
    db.commit()
    db.close()


class NPCMatching(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.h, cls.l = os.path.join(cls.tmp.name, "h.db"), os.path.join(cls.tmp.name, "l.db")
        make(cls.h, "H")
        make(cls.l, "L")
        cls.sh = ss.Shards(cls.h, cls.l)
        cls.sh.compare()
        cls.out = cls.sh.classify_all()
        cls.npcs = cls.out["npcs"]

    @classmethod
    def tearDownClass(cls):
        for c in cls.sh.db.values():
            c.close()
        cls.tmp.cleanup()

    def rows_of(self, hid=None, lid=None):
        return [r for r in self.npcs if (hid is not None and hid in r.get("Hid", [])) or (lid is not None and lid in r.get("Lid", []))]

    def test_moved_row_is_paired_by_its_id(self):
        self.assertEqual(self.sh.PAIR["L"].get(122786), 122786)
        rs = self.rows_of(hid=122786, lid=122786)
        self.assertEqual(len(rs), 1, rs)
        self.assertEqual(rs[0]["action"], "update_L_from_H", rs[0])
        self.assertIn("x_coord", rs[0]["changed"])

    def test_renamed_remodelled_shared_row_is_paired_and_updated(self):
        self.assertEqual(self.sh.PAIR["L"].get(123092), 123092)
        rs = self.rows_of(hid=123092, lid=123092)
        self.assertEqual(len(rs), 1, rs)
        self.assertEqual(rs[0]["action"], "update_L_from_H", rs[0])
        self.assertIn("npc_name", rs[0]["changed"])     # a rename is content too, carried to the other shard
        self.assertIn("modelid", rs[0]["changed"])

    def test_untouched_row_keeps_its_side_rows(self):
        self.assertEqual(self.sh.PAIR["L"].get(118891), 118891)
        self.assertFalse(self.rows_of(hid=118891, lid=118891))
        self.assertFalse([r for r in self.out["npcrespawn"] if r["action"] != "leave"])

    def test_same_tool_run_twins_are_paired(self):
        self.assertEqual(self.sh.PAIR["L"].get(162773), 168709)
        rs = self.rows_of(hid=168709, lid=162773)
        self.assertEqual(len(rs), 1, rs)
        self.assertEqual(rs[0]["action"], "update_L_from_H", rs[0])

    def test_clone_of_a_clone_pairs_with_the_other_shards_row(self):
        self.assertEqual(self.sh.PAIR["L"].get(SPLIT + 3), SPLIT + 40)
        rs = self.rows_of(hid=SPLIT + 40, lid=SPLIT + 3)
        self.assertEqual([r["action"] for r in rs], ["update_L_from_H"], rs)

    def test_row_whose_twin_was_deleted_is_not_copied_back(self):
        rs = self.rows_of(lid=SPLIT + 7)
        self.assertEqual(len(rs), 1, rs)
        self.assertEqual(rs[0]["action"], "leave", rs[0])
        self.assertIn("deleted its own row", rs[0]["reason"])

    def test_one_named_npc_on_each_shard_is_paired(self):
        self.assertEqual(self.sh.PAIR["L"].get(SPLIT + 9), SPLIT + 60)
        self.assertFalse([r for r in self.npcs if r["action"].startswith("copy") and "noroxus" in r["key"][0].lower()])

    def test_renamed_then_deleted_row_is_deleted_not_copied_back(self):
        rs = self.rows_of(lid=123099)
        self.assertEqual(len(rs), 1, rs)
        self.assertEqual(rs[0]["action"], "delete_on_L", rs[0])

    def test_shared_row_deleted_without_audit_is_left(self):
        rs = self.rows_of(lid=108167)
        self.assertEqual(len(rs), 1, rs)
        self.assertEqual(rs[0]["action"], "leave", rs[0])
        self.assertNotEqual(rs[0]["action"], "copy_L_to_H")

    def test_same_id_of_another_npc_is_not_paired(self):
        self.assertNotIn(SPLIT + 5, self.sh.PAIR["L"])
        dyer = self.rows_of(hid=SPLIT + 5)
        scarecrow = self.rows_of(lid=SPLIT + 5)
        self.assertEqual([r["action"] for r in dyer], ["copy_H_to_L"])
        self.assertEqual([r["action"] for r in scarecrow], ["copy_L_to_H"])

    def test_nothing_is_copied_but_the_new_rows(self):
        copies = sorted((r["action"], tuple(r.get("Hid") or r.get("Lid"))) for r in self.npcs if r["action"].startswith("copy"))
        self.assertEqual(copies, [("copy_H_to_L", (SPLIT + 5,)), ("copy_L_to_H", (SPLIT + 5,))])


class CustomClassesStayOnHeirloom(unittest.TestCase):
    """The Totemcaller (classdefs, class 15; the owner 2026-11-28: "Live never gets it"): Heirloom's rows for a class
    past the game's fifteen are never copied to Live; the control, a Shaman's row made the same way, is."""

    def test_class_15_rows_are_left(self):
        with tempfile.TemporaryDirectory() as tmp:
            paths = {}
            for side in ("H", "L"):
                paths[side] = os.path.join(tmp, side + ".db")
                make(paths[side], side)
                db = sqlite3.connect(paths[side])
                db.executescript("""
                    CREATE TABLE classspells (class INTEGER, spellid INTEGER, source TEXT DEFAULT '', PRIMARY KEY (class, spellid));
                    CREATE TABLE startitems (id INTEGER PRIMARY KEY, race INTEGER, class INTEGER, humtype INTEGER, patternid INTEGER);
                    INSERT INTO spellpattern VALUES (9001, 'Ember Totem', 1);
                    INSERT INTO spellpattern VALUES (9002, 'Minor Healing', 1);
                    INSERT INTO itempattern VALUES (77, 'a staff', 14, 1);""")
                if side == "H":
                    db.executescript("""
                        INSERT INTO classspells VALUES (15, 9001, 'gm');
                        INSERT INTO classspells VALUES (8, 9002, 'gm');
                        INSERT INTO startitems VALUES (1, 12, 15, 0, 77);
                        INSERT INTO startitems VALUES (2, 6, 8, 0, 77);""")
                db.commit()
                db.close()
            sh = ss.Shards(paths["H"], paths["L"])
            sh.compare()
            out = sh.classify_all()
            for c in sh.db.values():
                c.close()
            got = {t: sorted((r["key"][1 if t == "startitems" else 0], r["action"], r.get("group", "")) for r in out.get(t, []))
                   for t in ("classspells", "startitems")}
            self.assertEqual([(k, a) for k, a, _ in got["classspells"]], [(8, "copy_H_to_L"), (15, "leave")], got)
            self.assertEqual([(k, a) for k, a, _ in got["startitems"]], [(8, "copy_H_to_L"), (15, "leave")], got)
            self.assertTrue(all(g == "heirloom-classes" for k, _, g in got["classspells"] + got["startitems"] if k == 15), got)


LOOT_SCHEMA = """
CREATE TABLE loottables (id INTEGER PRIMARY KEY AUTOINCREMENT, tablename TEXT NOT NULL, patternid INTEGER NOT NULL,
    weight INTEGER NOT NULL DEFAULT 1, minlevel INTEGER NOT NULL DEFAULT 1, maxlevel INTEGER NOT NULL DEFAULT 60,
    source TEXT NOT NULL DEFAULT 'gm');
CREATE TABLE lootpool (id INTEGER PRIMARY KEY AUTOINCREMENT, category TEXT NOT NULL, region TEXT NOT NULL DEFAULT '*',
    npc_name TEXT NOT NULL DEFAULT '', patternid INTEGER NOT NULL, weight INTEGER NOT NULL DEFAULT 1,
    minlevel INTEGER NOT NULL DEFAULT 1, maxlevel INTEGER NOT NULL DEFAULT 100, source TEXT NOT NULL DEFAULT 'gm');
CREATE TABLE itemascended (patternid INTEGER PRIMARY KEY, base INTEGER NOT NULL UNIQUE, made TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT '');
"""


def make_loot(path, side):
    db = sqlite3.connect(path)
    db.executescript(SCHEMA + LOOT_SCHEMA)
    db.execute("CREATE TABLE shard_label(shard TEXT)")
    db.execute("INSERT INTO shard_label VALUES (?)", ("heirloom" if side == "H" else "live",))
    items = [(1001, "Bone Sword", 12, 40), (1002, "archon's heart", 0, 40), (1003, "Teledic's Coif", 1, 45),
             (1004, "Snow Bracer", 7, 30), (700100, "Divinity", 0, 50)]
    if side == "H":
        items += [(990001, "Ascended Bone Sword", 12, 40), (994000, "Wolf Cloak", 2, 30), (994001, "Ascended Wolf Cloak", 2, 30),
                  (985117, "  ascended DIVINITY ", 0, 50), (990050, "Ascended Snow Bracer", 7, 30),
                  (967001, "Fear-Wrought Husk -Legacy", 7, 60), (966004, "Legacy Grimblade", 12, 60),
                  (967002, "Legacy-Free Bracer", 7, 30)]
    else:
        items += [(993500, "Wolf Cloak", 2, 30)]  # the same record under Live's own id
    db.executemany("INSERT INTO itempattern VALUES (?, ?, ?, ?)", items)
    if side == "H":
        db.executemany("INSERT INTO itemascended (patternid, base) VALUES (?, ?)", [(990001, 1001), (994001, 994000), (990050, 1004)])
        # Heirloom's boss table holds the Ascended versions; work 2582 deleted its row 4585 (an Ascended bracer)
        db.executemany("INSERT INTO loottables (id, tablename, patternid) VALUES (?, ?, ?)",
                       [(10, "boss x", 990001), (11, "boss x", 994001), (12, "boss x", 985117)])
        db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, detail) VALUES "
                   "('2026-11-29T01:00:00Z', 1, 'jibrish', 'panel', '', 'delete', 'loottables', '{\"id\":4585}', ?, 'work 2582')",
                   (json.dumps({"id": 4585, "tablename": "boss snowgrin", "patternid": 990050}),))
        db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, detail) VALUES "
                   "('2026-11-29T01:00:01Z', 1, 'jibrish', 'panel', '', 'delete', 'loottables', '{\"id\":4601}', ?, 'a drop gone')",
                   (json.dumps({"id": 4601, "tablename": "boss y", "patternid": 1004}),))
        db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, detail) VALUES "
                   "('2026-11-29T01:00:02Z', 1, 'jibrish', 'panel', '', 'delete', 'loottables', '{\"id\":4602}', NULL, 'no before')")
    else:
        db.executemany("INSERT INTO loottables (id, tablename, patternid) VALUES (?, ?, ?)",
                       [(20, "boss x", 1001), (21, "boss x", 993500), (22, "boss x", 700100), (23, "boss x", 1002),
                        (4585, "epic boss armour", 1003), (4601, "boss y", 1004), (4602, "boss z", 1002)])
    db.commit()
    db.close()


class LootRows(unittest.TestCase):
    """jib board 470: (1) a Live drop is not copied to Heirloom where Heirloom's table holds its Ascended version (by
    itemascended, through a record of another id, a scroll by name), while (2) one with none there still is; (3) an
    id Heirloom deleted is not Live's row of that id when the deleted row was another drop, or its before is missing;
    (4) the same table and item still is."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.h, cls.l = os.path.join(cls.tmp.name, "h.db"), os.path.join(cls.tmp.name, "l.db")
        make_loot(cls.h, "H")
        make_loot(cls.l, "L")
        cls.sh = ss.Shards(cls.h, cls.l)
        cls.sh.compare()
        cls.out = cls.sh.classify_all()
        cls.loot = {tuple(r["key"]): r for r in cls.out["loottables"]}

    @classmethod
    def tearDownClass(cls):
        for c in cls.sh.db.values():
            c.close()
        cls.tmp.cleanup()

    def act(self, table, item):
        for k, r in self.loot.items():
            if k[0] == table and item in str(k[1]):
                return r["action"], r["group"]
        self.fail(f"no row for {table} {item}: {list(self.loot)}")

    def test_1_not_beside_its_ascended_version(self):
        for item in ("#1001", "n:wolf cloak|2|30", "#700100"):
            self.assertEqual(self.act("boss x", item), ("leave", "heirloom-ascended"), item)

    def test_2_a_drop_with_no_ascended_version_still_syncs(self):
        self.assertEqual(self.act("boss x", "#1002")[0], "copy_L_to_H")

    def test_3_another_drop_under_the_deleted_id_is_not_deleted(self):
        a, g = self.act("epic boss armour", "#1003")
        self.assertNotEqual(a, "delete_on_L", "Teledic's coif deleted for Heirloom's Ascended bracer of that id")
        a, g = self.act("boss z", "#1002")
        self.assertNotEqual(a, "delete_on_L", "a delete with no before matched")

    def test_4_the_same_drop_deleted_is_handled_as_before(self):
        self.assertEqual(self.act("boss y", "#1004"), ("delete_on_L", "deleted-on-other"))

    def test_5_legacy_records_stay_on_heirloom(self):
        """the Isle of Dread's Ascended tiers (2026-12-11): a holder's Legacy record is never copied to Live, and the
        tiers' table is no table the sync copies"""
        got = {}
        for r in self.out["itempattern"]:
            got[str(r["key"])] = (r["action"], r["group"])
        legacy = {k: v for k, v in got.items() if "legacy" in k.lower()}
        self.assertEqual(len(legacy), 3, got)
        for k, v in legacy.items():
            if "free" in k.lower():
                self.assertEqual(v[0], "copy_H_to_L", k)  # only a name that is a Legacy record's
            else:
                self.assertEqual(v, ("leave", "heirloom-items"), k)
        self.assertNotIn("ascendedtier", ss.SPECS)
        self.assertNotIn("itemlegacy", ss.SPECS)


def make_heroic(path, side, same_id):
    """heroic dungeon gear (an item whose description says "Raid gear of <dungeon>'s instance") dropped by an open-world
    boss on Heirloom; Live's copy of that drop deleted on Live (under Live's own id, or under Heirloom's); and an ordinary
    drop, in each loot table, deleted on Live under another id"""
    db = sqlite3.connect(path)
    db.executescript(SCHEMA + LOOT_SCHEMA)
    db.execute("ALTER TABLE itempattern ADD COLUMN itemdesc TEXT")
    db.execute("CREATE TABLE shard_label(shard TEXT)")
    db.execute("INSERT INTO shard_label VALUES (?)", ("heirloom" if side == "H" else "live",))
    coil = 995016 if side == "H" else 1000065   # each shard minted its own record id
    db.executemany("INSERT INTO itempattern VALUES (?, ?, ?, ?, ?)", [
        (coil, "Abyssal Coil", 9, 60, "Raid gear of Blackburrow's instance, as strong as a raid belt."),
        (1001, "Bone Sword", 12, 40, "A sword."), (1002, "archon's heart", 0, 40, "")])
    delete = "INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, detail) VALUES " \
             "(?, 1, 'gm', 'panel', '', 'delete', ?, ?, ?, ?)"
    coil_row = 3963 if same_id else 4354
    if side == "H":
        db.execute("INSERT INTO loottables (id, tablename, patternid, maxlevel) VALUES (?, 'boss megaladon', ?, 70)", (coil_row, coil))
        db.execute("INSERT INTO loottables (id, tablename, patternid) VALUES (600, 'boss y', 1001)")
        db.execute("INSERT INTO lootpool (id, category, region, npc_name, patternid) VALUES (610, 'rare', '*', 'a bandit', 1002)")
    else:
        # Live's own row under the coil's Heirloom id is another drop
        if not same_id:
            db.execute("INSERT INTO loottables (id, tablename, patternid) VALUES (4354, 'grimrik trolls', 1002)")
        db.execute(delete, ("2026-11-30T13:21:20Z", "loottables", json.dumps({"id": 3963}),
                            json.dumps({"id": 3963, "tablename": "boss megaladon", "patternid": coil, "maxlevel": 70}),
                            "heroic dungeon gear off the open-world boss"))
        db.execute(delete, ("2026-11-30T13:22:00Z", "loottables", json.dumps({"id": 700}),
                            json.dumps({"id": 700, "tablename": "boss y", "patternid": 1001}), "a drop gone"))
        db.execute(delete, ("2026-11-30T13:23:00Z", "lootpool", json.dumps({"id": 710}),
                            json.dumps({"id": 710, "category": "rare", "region": "*", "npc_name": "a bandit", "patternid": 1002}),
                            "a drop gone"))
    db.commit()
    db.close()


class HeroicGearAndLootDeletes(unittest.TestCase):
    """jib board 594: heroic dungeon gear (Abyssal Coil) is Heirloom's alone: neither it nor a loot row that drops it
    goes to Live, and a delete of it on Live deletes nothing on Heirloom, whether the shards' rows share an id or not.
    A loot row one shard deleted under another id than the other shard's row of the same drop is listed for a person:
    neither copied back nor deleted."""

    def plan(self, same_id):
        with tempfile.TemporaryDirectory() as tmp:
            paths = {}
            for side in ("H", "L"):
                paths[side] = os.path.join(tmp, side + ".db")
                make_heroic(paths[side], side, same_id)
            sh = ss.Shards(paths["H"], paths["L"])
            sh.compare()
            out = sh.classify_all()
            for c in sh.db.values():
                c.close()
        return out

    def coil_rows(self, out):
        return [(t, r) for t, rows in out.items() for r in rows if "abyssal coil" in json.dumps(r["key"], default=str)]

    def assert_coil_untouched(self, out):
        rows = self.coil_rows(out)
        self.assertTrue(rows, "no Abyssal Coil row compared")
        for t, r in rows:
            self.assertEqual(r["action"], "leave", (t, r["key"], r["action"], r["reason"]))
            self.assertEqual(r["group"], "heirloom-heroic", (t, r["key"], r["reason"]))

    def test_heroic_gear_with_different_ids_is_left_on_both(self):
        self.assert_coil_untouched(self.plan(same_id=False))

    def test_heroic_gear_with_the_same_id_is_left_on_both(self):
        self.assert_coil_untouched(self.plan(same_id=True))

    def test_ordinary_drop_deleted_under_another_id_is_listed(self):
        out = self.plan(same_id=False)
        for t, key in (("loottables", ["boss y", "I<#1001>"]), ("lootpool", ["rare", "*", "a bandit", "I<#1002>"])):
            rows = [r for r in out[t] if r["key"] == key]
            self.assertEqual(len(rows), 1, (t, out[t]))
            self.assertEqual((rows[0]["action"], rows[0]["group"]), ("leave", "deleted-other-id"), rows[0])
            self.assertIn("listed for a person", rows[0]["reason"])
        # Live's own drop under the coil's Heirloom id is its own row, still compared as before
        self.assertEqual([r["action"] for r in out["loottables"] if r["key"] == ["grimrik trolls", "I<#1002>"]], ["copy_L_to_H"])


if __name__ == "__main__":
    unittest.main()
