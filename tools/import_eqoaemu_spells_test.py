#!/usr/bin/env python3
"""import_eqoaemu_spells.py on a database and a workbook of its own (made up
here: no row of the real workbook): the effects JSON of each kind of row, the
record's columns (updated, made, a shared record's owner), the ranges and
scopes, the areas, the class rows (a were's none), a vendor spell's scroll and
its merchants, the quest and drop spells listed, the line as the server's
reader takes it, a plan through a file, --apply's log, a second --apply
refused, and --undo exact with a row a GM changed since left."""
import collections
import contextlib
import json
import os
import sqlite3
import struct
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import import_eqoaemu_spells as im  # noqa: E402

SCROLL = im.SCROLL_ICON
F30, F45, F20 = im.range_bits(30), im.range_bits(4.5), im.range_bits(20)


def eff(i, typ, **kw):
    """An Effects-sheet row: every figure 0 unless given."""
    r = {"EffectID": i, "Name": kw.pop("Name", "x"), "TYPE": typ, "Level": "1", "Scope": kw.pop("Scope", "Target"),
         "Target Type": kw.pop("Target_Type", "Enemy"), "Modifier": "Str", "Percentage": "0", "Level Scaling?": "No",
         "%": "0", "Hate": "0", "Duration": "0", "Resist Basis": "None"}
    for c, _ in im.STAT_COLS:
        r[c] = "0"
    for c in ("HP1", "HP2", "DoT", "POW", "HP Factors", "OFF Mods", "DEF Mods", "SPEED"):
        r[c] = "0"
    r.update({k.replace("_", " "): str(v) for k, v in kw.items()})
    return r


def spell(i, name, **kw):
    r = {"SpellID": i, "Name": name, "Learn Method": "Scroll", "From CM#": "", "ScrollSource": "Vendor",
         "CLASS": "WIZ", "RACE": "HUM ELF", "Graphic": "", "TYPE": "Dmg/Heal", "Level": "10", "Range": "30",
         "CastTime": "2", "Recast": "3", "PowerCost": "40", "IconBGDColor": "Red", "Icon": "", "IconID": "11223344",
         "Scope": "Target", "Target Type": "Enemy", "StackType": "", "ArchType": "", "ReqEQuipment": "Any",
         "Duration": "0", "MinLevelEffect": "1", "EffectID1": "", "EffectID2": "", "EffectID3": "", "EffectID4": ""}
    r.update({k.replace("_", " "): str(v) for k, v in kw.items()})
    return r


EFFECTS = [
    eff("0001", "Dmg/Heal", HP1=-100, Modifier="DEX", Percentage=15, Resist_Basis="FR", Level=12),
    eff("0002", "Dmg/Heal", HP1=200, Duration=24, Scope="Target", Target_Type="Friendly"),       # a heal a tick
    eff("0003", "Statistic Change", DoT=50, Duration=30),                                         # a DoT written positive
    eff("0004", "Statistic Absolute", SPEED=-50, Duration=36, Resist_Basis="AR"),                 # a root
    eff("0005", "Statistic Change", STR=10, AC=20, Duration=0, Scope="Self", Target_Type="Self"),
    eff("0006", "Offensive Proc", Duration=300, ApplyProc1="0D01", Scope="Target", Target_Type="Friendly"),
    eff("0D01", "Dmg/Heal", HP1=-30, Resist_Basis="AR"),
    eff("0007", "Defensive Proc", Duration=300, ApplyProc1="0D02", Scope="Self", Target_Type="Self"),
    eff("0D02", "Dmg/Heal", HP1=-8, Resist_Basis="Pierce"),
    eff("0008", "Summon Pet", PetID="0001", Scope="Self", Target_Type="Self"),
    eff("0009", "Create Item", CreatedItemID=20001, QTY=3, Scope="Self", Target_Type="Self"),
    eff("000A", "Dmg/Heal", HP1=-60, HP2=-25, AoERadius=15),                                      # target AoE
    eff("000B", "Statistic Change", HPMAX=40, Duration=1800, AoERadius=30, Scope="Group", Target_Type="Friendly"),
    eff("000C", "Ressurect Player", RezDebtRemoval=-20, AoERadius=30, Scope="Group", Target_Type="Friendly"),
    eff("000D", "Alter Appearance", SpriteID="AABBCCDD", Duration=600, Scope="Self", Target_Type="Self"),
    eff("000E", "Statistic Change", STR=50, Duration=600, Scope="Self", Target_Type="Self"),
    eff("000F", "Modify Hate", Hate=300, Modifier="STR", Percentage=10),
    eff("0010", "Teleport", Location="Tunaria,100.5,50,200.25", AoERadius=30, Scope="Group", Target_Type="Friendly"),
    eff("0011", "Teleport", Location="Odus,7,8,9", Scope="Group", Target_Type="Friendly"),
    eff("0012", "Teleport", Location="Odus,7,8,9", Scope="Group", Target_Type="Friendly"),
    eff("0014", "Modify Hate", Hate=90, Modifier="STR", Percentage=16, AoERadius=10, Scope="PB AoE"),  # a shout's area
    eff("0015", "Modify Hate", Hate=450, Modifier="STR", Percentage=16, AoERadius=10),           # its target's
]
SPELLS = [
    spell("0100", "Ember bolt", EffectID1="0001", Level=12, CastTime=3),                        # ours: 101, renamed
    spell("0101", "Kind Mending", EffectID1="0002", Scope="Target", Target_Type="Friendly", CLASS="CL",
          IconBGDColor="Red", Range=1, Duration=24),                                             # ours: 102
    spell("0102", "Shared Name", EffectID1="0003", Level=5, CLASS="NEC"),                       # ours: 103 (its own)
    spell("0103", "Shared Name", EffectID1="0003", Level=30, CLASS="SHA"),                      # 103 split: 900259
    spell("0104", "Gripping Earth", EffectID1="0004", Duration=36),                             # new, vendor
    spell("0105", "Stance of Iron", EffectID1="0005", Scope="Self", Target_Type="Self", Range=30, Duration=300,
          IconBGDColor="Yellow", ReqEQuipment="1HB,1HS,1HP", CLASS="WAR", RACE="HUM BAR"),     # new, vendor
    spell("0106", "Burning Blade", EffectID1="0006", Scope="Target", Target_Type="Friendly", Duration=300,
          Learn_Method="CM", ScrollSource="", CLASS="ENC"),                                     # new, mastery
    spell("0107", "Thorn Skin", EffectID1="0007", Scope="Self", Target_Type="Self", Duration=300,
          ScrollSource="Quest", CLASS="DRD"),                                                   # new, quest
    spell("0108", "Pet Call", EffectID1="0008", Scope="Target", Target_Type="Friendly", ScrollSource="Drop",
          CLASS="MAG"),                                                                         # new, drop; a pet: self
    spell("0109", "Brew Fire", EffectID1="0009", Scope="Self", Target_Type="Self", CLASS="ALC"),  # new, vendor
    spell("010A", "Fire Storm", EffectID1="000A", Scope="TB AoE", Target_Type="Enemy", IconBGDColor="Green"),
    spell("010B", "Group Warding", EffectID1="000B", Scope="Group", Target_Type="Friendly", Range=20,
          Duration=1800, IconBGDColor="Purple", CLASS="CL"),                                    # ours: 104
    spell("010C", "Raise Fallen", EffectID1="000C", Scope="Group", Target_Type="Friendly", Range="", CLASS="CL"),  # ours: 105
    spell("010D", "Bearwere", EffectID1="000D", Scope="Self", Target_Type="Self", CLASS=" ".join(im.CLASSES),
          ScrollSource="Quest"),                                                                # new, a were form
    spell("010E", "Rage of Claws", EffectID1="000E", Scope="Self", Target_Type="Self", CLASS="RAN MNK"),  # a were quest's
    spell("010F", "Pet Strike", EffectID1="0001", CLASS="", Learn_Method="", ScrollSource=""),   # a pet's
    spell("0110", "Sure Taunt", EffectID1="000F", Level=20, Range=20, Recast=6),                 # ours: 106, the reference server's
    spell("0111", "Hearth Portal", EffectID1="0010", Scope="Group", Target_Type="Friendly", ScrollSource="Quest"),
    spell("0112", "Moon Portal", EffectID1="0011", Scope="Group", Target_Type="Friendly", ScrollSource="Quest"),
    spell("0113", "Sun Escape", EffectID1="0012", Scope="Group", Target_Type="Friendly", ScrollSource="Quest"),
    spell("0114", "Pour Cider", EffectID1="0013", Scope="Self", Target_Type="Self", CLASS="MAG", ScrollSource="Quest"),
    spell("0115", "Rallying Shout", EffectID1="0014", EffectID2="0015", CLASS="WAR", Learn_Method="CM",
          ScrollSource=""),                                                                     # new, a warrior's shout
]
MAP = {"0100": (101, "name"), "0101": (102, "name"), "0102": (103, "name"), "0103": (900259, "split", 103),
       "0111": (900273, "new"), "0112": (900274, "new"), "0113": (900275, "new"), "0114": (900276, "new"),
       "0104": (900260, "new"), "0105": (900261, "new"), "0106": (900262, "new"), "0107": (900263, "new"),
       "0108": (900264, "new"), "0109": (900265, "new"), "010A": (900266, "new"), "010B": (104, "name"),
       "010C": (105, "name"), "010D": (900269, "new"), "010E": (900270, "new"), "010F": (900271, "new"),
       "0110": (106, "name"), "0115": (900277, "new")}
def item(i, name, item_id, level, *effects):
    r = {"SpellID": i, "Name": name, "ItemID": str(item_id), "Level": str(level), "Scope": "Self", "Target Type": "Self"}
    for k, e in enumerate(effects, 1):
        r[f"EffectID{k}"] = e
    return r


ITEM_EFFECTS = [
    eff("0E01", "Statistic Change", PoT=8, Duration=120, Scope="Self", Target_Type="Self", DisspellOnCast=1,
        DisspellOnContact=1),
    eff("0E02", "Statistic Change", PoT=30, Duration=120, Scope="Self", Target_Type="Self"),
    eff("0E03", "Statistic Change", PoT=10, HP1=10, Duration=180, Scope="Self", Target_Type="Self"),
    eff("0E04", "Statistic Change", HP1=6, Duration=120, Scope="Self", Target_Type="Self", DisspellOnCast=1),
    eff("0E05", "Statistic Change", HoT=20, Duration=54, Scope="Self", Target_Type="Self"),
    eff("0E06", "Statistic Change", HP1=20, Duration=0, Scope="Self", Target_Type="Self"),
]
ITEMS = [
    {"ItemID": "20001", "Name": "Fire Mix Potion"},
    item("0901", "Well Water Effect", 30001, 5, "0E01"),          # ours: a drink, PoT 5
    item("0902", "Sweet Cider effect", 30002, 20, "0E02"),        # made as Well Water is
    item("0903", "Holy Fish Effect", 30003, 25, "0E03"),          # made, a meal with both
    item("0904", "Wild Berries", 30004, 5, "0E04"),               # ours: a meal, HoT 2
    item("0905", "Calm Concoction Effect", 30005, 30, "0E05"),    # a heal now and over time: a potion
    item("0906", "Calm Concoction Effect", 30005, 30, "0E06"),
]
WORKBOOK = {"Spells": SPELLS, "Effects": EFFECTS + [eff("0013", "Create Item", CreatedItemID=30002, QTY=3, Scope="Self",
                                                         Target_Type="Self")],
            "Created Item Info": ITEMS, "Created Item Effects": ITEM_EFFECTS,
            "Pets": [{"PetID": "0001", "PetName": "Fire Imp"}]}
WERES = {im.quest_fold("Rage of Claws"): ("Rage of Claws", "Weres/wolfwere/L40-melee")}


def make_schema(x):
    """The server's tables the import reads and writes, as a test database
    holds them (x: the connection's execute)."""
    x("""CREATE TABLE spellpattern (spellid INTEGER PRIMARY KEY AUTOINCREMENT, abilitylvl INTEGER NOT NULL,
         unk2 INTEGER NOT NULL, unk3 INTEGER NOT NULL, range INTEGER NOT NULL, casttime INTEGER NOT NULL,
         power INTEGER NOT NULL, iconColor INTEGER NOT NULL, icon INTEGER NOT NULL, scope INTEGER NOT NULL,
         recast INTEGER NOT NULL, eqprequire INTEGER NOT NULL, spellname TEXT NOT NULL, spelldesc TEXT NOT NULL)""")
    x("CREATE TABLE spelleffect (spellid INTEGER PRIMARY KEY, line TEXT NOT NULL, fxdict INTEGER NOT NULL, source TEXT NOT NULL)")
    x("CREATE TABLE classspells (class INTEGER NOT NULL, spellid INTEGER NOT NULL, source TEXT NOT NULL, PRIMARY KEY (class, spellid))")
    x("""CREATE TABLE itempattern (patternid INTEGER PRIMARY KEY AUTOINCREMENT, itemcost INTEGER NOT NULL,
         unk1 INTEGER NOT NULL, itemicon INTEGER NOT NULL, unk2 INTEGER NOT NULL, equipslot INTEGER NOT NULL,
         unk3 INTEGER NOT NULL, trade INTEGER NOT NULL, rent INTEGER NOT NULL, unk4 INTEGER NOT NULL,
         attacktype INTEGER NOT NULL, weapondamage INTEGER NOT NULL, unk5 INTEGER NOT NULL, levelreq INTEGER NOT NULL,
         maxstack INTEGER NOT NULL, maxhp INTEGER NOT NULL, duration INTEGER NOT NULL, classuse INTEGER NOT NULL,
         raceuse INTEGER NOT NULL, procanim INTEGER NOT NULL, lore INTEGER NOT NULL, unk6 INTEGER NOT NULL,
         craft INTEGER NOT NULL, itemname TEXT NOT NULL, itemdesc TEXT NOT NULL, model INTEGER NOT NULL,
         color INTEGER NOT NULL, str INTEGER, HoT INTEGER, PoT INTEGER)""")
    x("""CREATE TABLE itemeffect (patternid INTEGER PRIMARY KEY, line TEXT NOT NULL, name TEXT NOT NULL DEFAULT '',
         icon INTEGER NOT NULL DEFAULT 0, breaks TEXT NOT NULL DEFAULT '', wear INTEGER NOT NULL DEFAULT 0,
         area REAL NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'gm')""")
    x("""CREATE TABLE npcitem (itemid INTEGER PRIMARY KEY AUTOINCREMENT, npcid INTEGER NOT NULL,
         stackleft INTEGER NOT NULL DEFAULT 0, remainHP INTEGER NOT NULL DEFAULT 0, remaincharge INTEGER NOT NULL DEFAULT 0,
         patternid INTEGER NOT NULL, equiploc INTEGER NOT NULL DEFAULT 0, location INTEGER NOT NULL DEFAULT 1,
         listnumber INTEGER NOT NULL DEFAULT 0)""")
    x("CREATE TABLE sandstorm_import_rows (seq INTEGER PRIMARY KEY AUTOINCREMENT, tbl TEXT, key INTEGER, action TEXT, old TEXT)")
    x("CREATE TABLE spells (id INTEGER PRIMARY KEY AUTOINCREMENT, serverid INTEGER, spellid INTEGER)")
    x("CREATE TABLE charinventory (itemid INTEGER PRIMARY KEY AUTOINCREMENT, serverid INTEGER, patternid INTEGER)")
    x("CREATE TABLE queststeps (questid INTEGER, step INTEGER, rewarditems TEXT NOT NULL DEFAULT '', spells TEXT NOT NULL DEFAULT '', byclass TEXT NOT NULL DEFAULT '', choices TEXT NOT NULL DEFAULT '', PRIMARY KEY (questid, step))")
    x("CREATE TABLE quests (questid INTEGER PRIMARY KEY, classes TEXT NOT NULL DEFAULT '')")
    x("CREATE TABLE characters (serverid INTEGER PRIMARY KEY, tclass INTEGER NOT NULL)")
    x("""CREATE TABLE cmcatalog (id INTEGER PRIMARY KEY, classes INTEGER NOT NULL, name TEXT NOT NULL DEFAULT '',
         rank INTEGER NOT NULL DEFAULT 1, add_spells TEXT NOT NULL DEFAULT '', require_spells TEXT NOT NULL DEFAULT '',
         remove_spells TEXT NOT NULL DEFAULT '')""")
    x("""CREATE TABLE charbuffs (serverid INTEGER NOT NULL, seq INTEGER NOT NULL, spellid INTEGER NOT NULL,
         caster INTEGER NOT NULL, PRIMARY KEY (serverid, seq))""")


class ImportTest(unittest.TestCase):
    def setUp(self):
        self.path = os.path.join(tempfile.mkdtemp(), "t.db")
        self.db = sqlite3.connect(self.path, isolation_level=None)
        x = self.db.execute
        make_schema(x)
        # the split: 103 is the necromancer's (5) and the shaman's (8) today; the shaman's row splits off
        x("INSERT INTO characters VALUES (21, 8), (22, 11)")
        x("INSERT INTO spells (id, serverid, spellid) VALUES (31, 21, 103), (32, 22, 103)")
        x("INSERT INTO charbuffs VALUES (21, 0, 103, 21), (22, 0, 103, 22)")
        x("INSERT INTO cmcatalog VALUES (41, 256, 'Shaman Thing', 1, '103, 777', '', ''), "
          "(42, 256, 'Shaman Other', 2, '', '103', '103'), (43, 2304, 'Both', 1, '103', '', '')")
        x("INSERT INTO quests VALUES (51, '8'), (52, ''), (53, '8, 11')")
        x("INSERT INTO queststeps (questid, step, spells, byclass) VALUES (51, 1, '103', ''), "
          "(52, 1, '', '{\"8\":{\"spells\":\"103\"},\"11\":{\"spells\":\"103\"}}'), (53, 1, '103', '')")
        rec = "INSERT INTO spellpattern VALUES (?, ?, 0, 0, ?, ?, ?, ?, ?, ?, ?, -1, ?, ?)"
        x(rec, (101, 10, F30, 2, 40, 486870879, 111, 1, 3, "Ember Bolt", "Single target fire spell."))
        x(rec, (102, 4, F30, 3, 20, 486870879, 222, 1, 1, "Kind Mending", "Heals the target."))
        x(rec, (103, 5, F30, 3, 20, 486870879, 333, 1, 1, "Shared Name", "Ours."))
        x(rec, (104, 20, F30, 3, 60, 593297002, 444, 2, 5, "Group Warding", "Wards the group."))
        x(rec, (105, 20, F30, 5, 100, 486870879, 555, 1, 1, "Raise Fallen", "A rez."))
        x(rec, (106, 20, im.range_bits(15), 0, 30, 486870879, 666, 1, 6, "Sure Taunt", "Taunts."))
        x("INSERT INTO sandstorm_import_rows (tbl, key, action) VALUES ('spellpattern', 106, 'inserted')")
        x("INSERT INTO spelleffect VALUES (101, 'Target, Decrease Hitpoints by 90', 1234, 'eqoa-data wizard')")
        x("INSERT INTO spelleffect VALUES (104, 'Group, Increase Maximum HP by 30, 30min', 0, 'eqoa-data cleric')")
        x("INSERT INTO classspells VALUES (11, 103, 'dump')")
        x("INSERT INTO classspells VALUES (8, 103, 'vendor')")
        x("INSERT INTO classspells VALUES (13, 101, 'dump')")
        # a wizard's scroll vendor (npc 50: levels 1-20, three scrolls), one full (npc 60), our potion
        item = ("INSERT INTO itempattern VALUES (?, ?, 0, ?, 0, ?, 0, 0, 1, 0, 0, 0, 0, ?, 1, 0, 0, ?, 1023, 2, 0, 0, 0, ?, '', 0, 0, "
                "NULL, NULL, NULL)")
        for pid, lv, cost in ((1, 1, 10), (2, 12, 160), (3, 20, 370)):
            x(item, (pid, cost, SCROLL, -1, lv, 1 << 13, f"Scroll {pid}"))
            x("INSERT INTO sandstorm_import_rows (tbl, key, action) VALUES ('itempattern', ?, 'inserted')", (pid,))
            x("INSERT INTO npcitem (npcid, stackleft, patternid, equiploc, location, listnumber) VALUES (50, 1, ?, -1, 1, ?)", (pid, pid))
            x("INSERT INTO npcitem (npcid, stackleft, patternid, equiploc, location, listnumber) VALUES (60, 1, ?, -1, 1, ?)", (pid, pid))
        for k in range(37):
            x("INSERT INTO npcitem (npcid, stackleft, patternid, equiploc, location, listnumber) VALUES (60, 1, 1, -1, 1, ?)", (10 + k,))
        x(item, (7, 5, 999, 0, 1, 1 << 14, "Fire Potion"))
        food = ("INSERT INTO itempattern VALUES (?, 0, 0, ?, 0, -1, 0, 1, 0, 0, 0, 0, 0, ?, 50, 0, 50, 32767, 1023, 2, 0, 0, "
                "0, ?, ?, 0, 0, NULL, ?, ?)")
        x(food, (8, 4242, 5, "Well Water", "A refreshing beverage that increases power regeneration.", None, 5))
        x(food, (9, 4343, 5, "wild berries", "Berries of the wild, a meal that will increase health regeneration.", 2, None))
        x(food, (10, 4444, 25, "Weak Draught", "A draught.", None, None))
        x("INSERT INTO itemeffect (patternid, line, source) VALUES (10, 'Self, Increase Power by 10', 'potions')")
        # the warrior's and the alchemist's vendors
        x(item, (4, 10, SCROLL, -1, 1, 1, "War Scroll A"))
        x(item, (5, 20, SCROLL, -1, 4, 1, "War Scroll B"))
        x(item, (6, 40, SCROLL, -1, 8, 1, "War Scroll C"))
        for pid in (4, 5, 6):
            x("INSERT INTO npcitem (npcid, stackleft, patternid, equiploc, location, listnumber) VALUES (70, 1, ?, -1, 1, ?)", (pid, pid))
        self.wb = im.Workbook(WORKBOOK)

    def plan(self, **kw):
        return im.plan(self.db, self.wb, MAP, weres=WERES, **kw)

    def dump(self):
        out = {}
        for (t,) in self.db.execute("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name"):
            out[t] = (self.db.execute(f"PRAGMA table_info({t})").fetchall(),
                      sorted(map(repr, self.db.execute(f"SELECT * FROM {t}").fetchall())))
        return out

    def by_id(self, p, key, sid):
        return [e for e in p[key] if e["spellid"] == sid]

    def effects(self, p, sid):
        e = self.by_id(p, "effects", sid)[0]
        return json.loads((e.get("row") or e.get("set"))["effects"])

    def line(self, p, sid):
        e = self.by_id(p, "effects", sid)[0]
        return (e.get("row") or e.get("set"))["line"]

    def test_effects_json(self):
        p = self.plan()
        j = self.effects(p, 101)
        self.assertEqual((j["v"], j["scope"], j["harmful"], j["level"]), (1, "target", True, 12))
        self.assertEqual(j["effects"], [{"id": "0001", "type": "Dmg/Heal", "kind": "hp", "amount": -100,
                                         "scale": "dex", "scale_pct": 15, "resist": "fr"}])
        heal = self.effects(p, 102)["effects"][0]
        self.assertEqual((heal["kind"], heal["amount"]), ("hp_tick", 200), "a heal with a duration ticks")
        dot = self.effects(p, 103)["effects"][0]
        self.assertEqual((dot["kind"], dot["amount"], dot["sheet_dot"]), ("hp_tick", -50, 50))
        self.assertEqual(dot["resist"], "none")
        root = self.effects(p, 900260)["effects"][0]
        self.assertEqual((root["kind"], root["amount"], root["absolute"], root["resist"]), ("speed", -50, True, "ar"))
        stance = self.effects(p, 900261)["effects"]
        self.assertEqual([(o["kind"], o["stat"], o["amount"]) for o in stance], [("stat", "str", 10), ("stat", "ac", 20)])
        self.assertTrue(all("duration_s" not in o for o in stance), "a row's 0 is its spell's time")
        proc = self.effects(p, 900262)["effects"][0]
        self.assertEqual(proc["kind"], "proc")
        self.assertEqual(proc["procs"], [{"id": "0D01", "type": "Dmg/Heal", "kind": "hp", "amount": -30, "resist": "ar",
                                          "on": "offense", "scope": "target", "target_type": "Enemy"}])
        self.assertEqual(self.effects(p, 900263)["effects"][0]["procs"][0]["on"], "defense")
        self.assertEqual(self.effects(p, 900264)["effects"][0]["pet"], {"sheet_pet_id": "0001", "name": "Fire Imp"})
        self.assertEqual(self.effects(p, 900265)["effects"][0]["item"],
                         {"count": 3, "name": "Fire Potion", "patternid": 7, "sheet_name": "Fire Mix Potion"},
                         "an item ours by our name for it: under ours, which the server's summon finds it by")
        aoe = self.effects(p, 900266)
        self.assertEqual((aoe["scope"], aoe["radius"]), ("target_aoe", 15))
        self.assertEqual([o["kind"] for o in aoe["effects"]], ["hp", "hp2"])

    def test_records(self):
        p = self.plan()
        up = {e["spellid"]: e for e in p["spells"] if e["action"] == "update"}
        self.assertEqual(up[101]["set"], {"abilitylvl": 12, "casttime": 3, "spellname": "Ember bolt",
                                          "icon": struct.unpack("<i", struct.pack(">I", 0x11223344))[0]},
                         "the workbook's on all: its icon and spelling too (its frame is ours already)")
        self.assertEqual(up[102]["set"].get("range"), F45, "the workbook's 1 on a target spell is touch")
        self.assertNotIn("abilitylvl", up.get(103, {}).get("set", {}), "the record's own row is its level's")
        self.assertNotIn("several rows on one record: not applied (the map's to settle)", p["lists"])
        self.assertEqual(up[104]["set"].get("range"), F20)
        self.assertNotIn("scope", up.get(105, {}).get("set", {}), "a rez keeps its scope")
        self.assertNotIn("range", up.get(105, {}).get("set", {}), "no range given: ours")
        self.assertEqual(up[106]["set"], {"casttime": 2, "power": 40, "range": F20,
                                          "icon": struct.unpack("<i", struct.pack(">I", 0x11223344))[0]},
                         "a Sandstorm record takes the workbook's too")
        new = {e["spellid"]: e["row"] for e in p["spells"] if e["action"] == "insert"}
        r = new[900261]
        self.assertEqual((r["scope"], r["range"], r["iconColor"], r["eqprequire"]), (0, F45, -1809115846, 21))
        self.assertEqual(r["icon"], struct.unpack("<i", struct.pack(">I", 0x11223344))[0])
        self.assertEqual(new[900264]["scope"], 0, "a pet is made beside its caster")
        self.assertEqual(new[900266]["iconColor"], im.FRAMES["Green"])
        self.assertEqual(new[900269]["spelldesc"], "Assume the form of the bearwere.")
        self.assertTrue(new[900270]["spelldesc"].startswith("Werewolf melee ability."))
        self.assertTrue(im.is_were_ability(new[900270]["spellname"], new[900270]["spelldesc"]))
        self.assertIn("chance to deal additional", new[900262]["spelldesc"], "a weapon proc says so")
        for sid, r in new.items():
            self.assertNotRegex(r["spelldesc"].lower(), r"\bproc\b", sid)

    def test_recasts(self):
        # a recast RECASTS names is the spell's, a new record's and ours alike;
        # the control: every other keeps the workbook's 3
        saved = im.RECASTS
        im.RECASTS = {"moon portal": 600, "ember bolt": 45}
        try:
            p = self.plan()
        finally:
            im.RECASTS = saved
        new = {e["spellid"]: e["row"] for e in p["spells"] if e["action"] == "insert"}
        up = {e["spellid"]: e for e in p["spells"] if e["action"] == "update"}
        self.assertEqual((new[900274]["recast"], new[900275]["recast"], new[900273]["recast"]), (600, 3, 3))
        self.assertEqual(up[101]["set"].get("recast"), 45)
        plain = {e["spellid"]: e for e in self.plan()["spells"] if e["action"] == "update"}
        self.assertNotIn("recast", plain[101]["set"], "without the rule: the workbook's 3, ours already")
        self.assertEqual(im.RECASTS, {"envaric acension": 3600, "circle of dead hills": 600})

    def test_durations(self):
        # a time DURATIONS names is the spell's where its row has none (the
        # workbook's Duration 0 on a lasting debuff), its line's too; and
        # with_duration makes of what the import writes without it what the
        # import writes with it (tools/fix_eqoaemu_places.py's live change);
        # the control: without the rule, no time
        plain = self.plan()
        saved = im.DURATIONS
        im.DURATIONS = {"ember bolt": 30}
        try:
            p = self.plan()
        finally:
            im.DURATIONS = saved
        j = self.effects(p, 101)
        keys = list(j)
        self.assertEqual((j["duration_s"], keys.index("duration_s")), (30, keys.index("harmful") + 1))
        self.assertNotIn("duration_s", self.effects(plain, 101), "without the rule: the workbook's 0")
        was = self.by_id(plain, "effects", 101)[0]
        was = was.get("row") or was.get("set")
        now = self.by_id(p, "effects", 101)[0]
        now = now.get("row") or now.get("set")
        self.assertTrue(now["line"].endswith(", 30sec"), now["line"])
        self.assertEqual(im.with_duration(was["effects"], was["line"], 30), (now["effects"], now["line"]))
        self.assertEqual(im.with_duration(was["effects"], None, 30), (now["effects"], None), "a line it did not write kept")
        self.assertIsNone(im.with_duration(now["effects"], now["line"], 30), "a time already: not the import's without one")
        self.assertIsNone(im.with_duration(json.dumps(json.loads(was["effects"])), was["line"], 30), "not as it writes JSON")
        self.assertEqual(im.DURATIONS, {"swamp stench": 30, "strategic blow": 30})

    def test_split(self):
        p = self.plan()
        new = {e["spellid"]: e["row"] for e in p["spells"] if e["action"] == "insert"}
        self.assertEqual((new[900259]["spellname"], new[900259]["abilitylvl"]), ("Shared Name", 30))
        self.assertEqual(p["moves"], [{"cls": 8, "spellid": 103, "source": "vendor"}], "the shaman's row moves")
        self.assertIn({"cls": 8, "spellid": 900259, "source": "vendor"}, p["links"])
        mig = {(m["tbl"], json.dumps(m["key"], sort_keys=True)): (m["before"], m["set"]) for m in p["migrations"]}
        self.assertEqual(mig[("spells", '{"id": 31}')], ({"spellid": 103}, {"spellid": 900259}), "the shaman's book")
        self.assertNotIn(("spells", '{"id": 32}'), mig, "the necromancer's book keeps 103")
        self.assertEqual(mig[("charbuffs", '{"seq": 0, "serverid": 21}')][1], {"spellid": 900259})
        self.assertEqual(mig[("cmcatalog", '{"id": 41}')], ({"add_spells": "103, 777"}, {"add_spells": "900259, 777"}))
        self.assertEqual(mig[("cmcatalog", '{"id": 42}')][1], {"require_spells": "900259", "remove_spells": "900259"})
        self.assertNotIn(("cmcatalog", '{"id": 43}'), mig, "a mastery of both classes is left")
        self.assertIn("43 Both 1 (add_spells): 900259 Shared Name from 103",
                      p["lists"]["a mastery of a split record's classes and others: left naming the shared record"])
        self.assertEqual(mig[("queststeps", '{"questid": 51, "step": 1}')][1], {"spells": "900259"})
        self.assertEqual(json.loads(mig[("queststeps", '{"questid": 52, "step": 1}')][1]["byclass"]),
                         {"8": {"spells": "900259"}, "11": {"spells": "103"}}, "byclass: the shaman's entry alone")
        self.assertNotIn(("queststeps", '{"questid": 53, "step": 1}'), mig, "a quest of both classes is left")

    def test_split_map(self):
        d = os.path.dirname(self.path)
        src, out = os.path.join(d, "map.tsv"), os.path.join(d, "split.tsv")
        with open(src, "w") as f:
            f.write("# a map\nsheet_id\tspellid\thow\tname\tclasses\tlearn\tsource\n"
                    "0102\t103\tname\tShared Name\tNEC\tScroll\tVendor\n0103\t103\tname\tShared Name\tSHA\tScroll\tVendor\n")
        done = im.split_map(self.db, self.wb, src, out)
        self.assertEqual([(h, frm, to) for h, _, _, frm, to in done], [("0103", 103, 900259)])
        m = im.read_map(out)
        self.assertEqual(m["0103"], (900259, "split", 103))
        self.assertEqual(m["0102"], (103, "name", None))
        self.assertEqual(im.split_map(self.db, self.wb, out, out + "2"), [], "a split map splits nothing again")

    def test_gates(self):
        p = self.plan()
        self.assertEqual(p["gates"], [{"spell": "hearth portal", "kind": "group", "place": "Hearth", "world": 0,
                                       "x": 100.5, "y": 50.0, "z": 200.2, "radius": 30.0,
                                       "note": "EQOAEmu's workbook (2020): Location Tunaria,100.5,50,200.25",
                                       "source": "eqoaemu"}])
        self.assertEqual(len(p["lists"]["a new teleport whose Location differently named teleports share "
                                        "(the workbook's stand-in: no row)"]), 2)

    def test_foods(self):
        p = self.plan()
        f = p["foods"]
        self.assertEqual(sorted((x["patternid"], x["set"]) for x in f["updates"]),
                         [(8, {"PoT": 8}), (9, {"HoT": 6})], "ours take the workbook's figures")
        made = {x["patternid"]: x["row"] for x in f["items"]}
        self.assertEqual(sorted(made), [940002, 940003, 940005])
        cider, fish, calm = made[940002], made[940003], made[940005]
        self.assertEqual((cider["itemname"], cider["PoT"], cider["itemicon"], cider["levelreq"]), ("Sweet Cider", 30, 4242, 20),
                         "a drink as our drink, its own figure and level")
        self.assertEqual((fish["HoT"], fish["PoT"], fish["itemicon"]), (10, 10, 4343), "a meal with both, as our meal")
        self.assertRegex(fish["itemdesc"], r"meal.*health regeneration")
        self.assertEqual((calm["itemicon"], calm["HoT"], calm["PoT"]), (4444, None, None), "a potion as our potion")
        self.assertEqual(f["itemeffects"], [{"patternid": 940005, "line": "Self, Increase Hitpoints by 20, Increase HP per tic by 20, 54sec",
                                             "name": "", "icon": 0, "breaks": "", "wear": 0, "area": 0.0, "source": "eqoaemu"}])
        fe = {x["patternid"]: (x["duration_s"], x["ends_on_cast"], x["ends_on_contact"]) for x in f["foodeffects"]}
        self.assertEqual(fe, {8: (120, 1, 1), 940002: (120, 0, 0), 940003: (180, 0, 0), 9: (120, 1, 0)})
        pour = self.effects(p, 900276)["effects"][0]
        self.assertEqual(pour["item"]["patternid"], 940002, "the summoning names the made item")
        self.assertEqual(self.line(p, 900276), "Self, Summon Sweet Cider x3")

    def test_errata_made_items_and_meal_rule(self):
        """MADE_ERRATA: a spell whose row makes another's item makes the one
        its table names (here two swapped: Brew Fire makes the Sweet Cider,
        Pour Cider the Fire Potion), its line saying so; MEAL_RULE: a meal of
        the workbook's ends as a meal of ours does (contact, not cast), its
        time the workbook's. The controls: without the tables' rows each makes
        its sheet's item and the meal ends as the workbook says (the foods
        test's (120, 1, 0)); a meal of ours the workbook lacks gets no row (a
        grocer's: the minute). The names made up."""
        x = self.db.execute
        x("INSERT INTO itempattern VALUES (11, 0, 0, 4343, 0, -1, 0, 1, 0, 0, 0, 0, 0, 5, 50, 0, 50, 32767, 1023, 2, 0, 0, "
          "0, 'Grocer Loaf', 'A loaf, a meal that will increase health regeneration.', 0, 0, NULL, 3, NULL)")
        saved = im.MADE_ERRATA, im.MEAL_RULE
        im.MADE_ERRATA = {"brew fire": "Sweet Cider effect", "pour cider": "Fire Mix Potion"}
        im.MEAL_RULE = {"wild berries"}
        try:
            p = self.plan()
        finally:
            im.MADE_ERRATA, im.MEAL_RULE = saved
        brew, pour = self.effects(p, 900265)["effects"][0]["item"], self.effects(p, 900276)["effects"][0]["item"]
        self.assertEqual((brew["patternid"], pour["patternid"]), (940002, 7), "each makes the item its erratum names")
        self.assertEqual((self.line(p, 900265), self.line(p, 900276)), ("Self, Summon Sweet Cider x3", "Self, Summon Fire Potion x3"))
        fe = {x["patternid"]: (x["duration_s"], x["ends_on_cast"], x["ends_on_contact"]) for x in p["foods"]["foodeffects"]}
        self.assertEqual(fe[9], (120, 0, 1), "a meal's ending, the workbook's time")
        self.assertNotIn(11, fe, "a grocer's meal: no row, the minute")
        plain = self.plan()
        self.assertEqual((self.effects(plain, 900265)["effects"][0]["item"]["patternid"],
                          self.effects(plain, 900276)["effects"][0]["item"]["patternid"]), (7, 940002), "the control")

    def test_areas_and_classes(self):
        p = self.plan()
        areas = {a["spellid"]: a["row"] if a["action"] == "insert" else a["set"] for a in p["areas"]}
        self.assertEqual((areas[900266]["centre"], areas[900266]["radius"]), (1, 15.0))
        self.assertEqual((areas[104]["centre"], areas[104]["radius"]), (2, 30.0))
        self.assertNotIn(105, areas, "a rez picks its own")
        self.assertEqual((areas[900277]["centre"], areas[900277]["radius"]), (2, 10.0),
                         "a target's spell whose area is its caster's (PB AoE): round its caster (the shouts)")
        links = {(x["cls"], x["spellid"]): x["source"] for x in p["links"]}
        self.assertEqual(links[(13, 900260)], "eqoaemu")
        self.assertEqual(links[(12, 900262)], "cm (eqoaemu)")
        self.assertFalse([k for k in links if k[1] in (900269, 900270, 900271)], "a were's and a pet's are no class's")
        self.assertFalse([k for k in links if k[1] < 900000], "ours keep their rows")

    def test_scrolls(self):
        p = self.plan()
        scrolls = {x["patternid"]: x["row"] for x in p["scrolls"]}
        self.assertEqual(sorted(scrolls), [900259, 900260, 900261, 900265, 900266])
        s = scrolls[900260]
        self.assertEqual((s["itemicon"], s["equipslot"], s["levelreq"], s["classuse"], s["raceuse"]),
                         (SCROLL, -1, 10, 1 << 13, 3))
        self.assertEqual(s["itemcost"], round(10 + (160 - 10) * 9 / 11), "on the scroll curve, between levels 1 and 12")
        stock = {(x["npcid"], x["patternid"]) for x in p["stock"]}
        self.assertIn((50, 900260), stock)
        self.assertNotIn((60, 900260), stock, "a full list takes no more")
        self.assertIn((70, 900261), stock)
        self.assertIn("900263 Thorn Skin (DRD L10)", p["lists"]["a new quest spell no quest gives (Scroll + Quest)"])
        self.assertIn("900264 Pet Call (MAG L10)", p["lists"]["a new drop spell (Scroll + Drop; no loot changed)"])

    def test_lines(self):
        p = self.plan()
        self.assertEqual(self.line(p, 101), "Target, Decrease Hitpoints by 100 ; Increase 15% based on DEX")
        self.assertEqual(self.line(p, 102), "Target, Increase HP per tic by 200, 24sec")
        self.assertEqual(self.line(p, 900260), "Target, Root, 36sec")
        self.assertEqual(self.line(p, 900262), "Target, Decrease Hitpoints by 30, 5min", "a weapon proc's hit, its desc says proc")
        self.assertEqual(self.line(p, 900263), "Self, Damage Shield Decrease Hitpoints by 8, 5min")
        self.assertEqual(self.line(p, 900264), "Summons a Fire Imp to aid you")
        self.assertEqual(self.line(p, 900265), "Self, Summon Fire Potion x3", "our item's own name")
        self.assertEqual(self.line(p, 900266), "Target, Decrease Hitpoints by 60 aoe Decrease Hitpoints by 25")
        self.assertEqual(self.line(p, 104), "Group, Increase Maximum HP by 40, Radius 30, 30min")
        self.assertEqual(self.line(p, 106), "Target, Increase Hate by 300 ; Increase 10% based on STR")

    def test_lines_keep_their_undead_target(self):
        """A harmful spell of ours whose line says "Target undead" keeps it in
        the new line (the server reads it there for the undead check); a
        friendly one's line says what the workbook's does (the control: 101's
        line as the fixture has it says "Target")."""
        self.db.execute("UPDATE spelleffect SET line = 'Target undead, Decrease Hitpoints by 90' WHERE spellid = 101")
        self.db.execute("INSERT INTO spelleffect VALUES (102, 'Target undead, Increase HP per tic by 9', 0, 'eqoa-data')")
        p = self.plan()
        self.assertEqual(self.line(p, 101), "Target undead, Decrease Hitpoints by 100 ; Increase 15% based on DEX")
        self.assertEqual(self.line(p, 102), "Target, Increase HP per tic by 200, 24sec", "a heal: the workbook's target")
        self.assertEqual(p["counts"]["lines keeping their undead target"], 1)

    def test_the_workbooks_undead_name_gives_the_line_its_target(self):
        """A harmful spell of ours that keeps its own name, taking a workbook
        row named "... Undead" (the server reads such a name as for undead
        alone), says "Target undead" in its line, so it stays for undead alone
        as the workbook's record is; the controls: ours named so too (the name
        says it), and a friendly row named so (a heal: the workbook's target).
        The names made up."""
        def plan_with(names, ours_name=None):
            spells = [dict(r, Name=names.get(r["SpellID"], r["Name"])) for r in SPELLS]
            wb = im.Workbook(dict(WORKBOOK, Spells=spells))
            if ours_name:
                self.db.execute("UPDATE spellpattern SET spellname = ? WHERE spellid = 101", (ours_name,))
            return im.plan(self.db, wb, MAP, weres=WERES)

        p = plan_with({"0100": "Ember Undead", "0101": "Kind Undead"})
        self.assertEqual(self.line(p, 101), "Target undead, Decrease Hitpoints by 100 ; Increase 15% based on DEX")
        self.assertEqual(p["counts"]["lines given the undead target the workbook's name gives"], 1)
        self.assertEqual(self.line(p, 102), "Target, Increase HP per tic by 200, 24sec", "a heal: the workbook's target")
        p = plan_with({"0100": "Ember Undead"}, ours_name="Ember Undead")
        self.assertEqual(self.line(p, 101), "Target, Decrease Hitpoints by 100 ; Increase 15% based on DEX",
                         "ours named for the undead: its name says it")
        self.assertNotIn("lines given the undead target the workbook's name gives", p["counts"])
        p = self.plan()
        self.assertEqual(self.line(p, 101), "Target, Decrease Hitpoints by 100 ; Increase 15% based on DEX",
                         "the control: the fixture's own names")

    def test_a_mirror_takes_its_originals_effects(self):
        """A spell of ours the workbook lacks (MIRRORS) takes the effects of
        the original a workbook row writes, mirrored: its own level, its lowest
        receiver's as far below it as the original's, its hate proc raising by
        the table's figure, the original's ids out; its record a target spell
        as the original is, its description ours. The control: without the
        table's row it is left. The names made up."""
        x = self.db.execute
        x("INSERT INTO spellpattern VALUES (120, 25, 0, 0, 16880, 1, 300, 486870879, 5, 1, 30, -1, 'Soothing Mask', 'Ours.')")
        x("INSERT INTO spellpattern VALUES (121, 15, 0, 0, 16880, 1, 45, 593297002, 5, 2, 30, -1, 'Glaring Mask', "
          "'Group, Enchant warriors weapon with taunt, 5min')")
        x("INSERT INTO spelleffect VALUES (121, 'Group, Enchant warriors weapon with taunt, 5min', 7, 'eqoa-data enchanter')")
        x("INSERT INTO classspells VALUES (12, 120, 'eqoa-data'), (12, 121, 'eqoa-data')")
        wb = im.Workbook(dict(WORKBOOK, Spells=SPELLS + [spell(
            "0120", "Soothing Mask", CLASS="ENC", Level=25, MinLevelEffect=15, StackType=1, Scope="Target",
            Target_Type="Friendly", Duration=300, EffectID1="0E30", TYPE="Offensive Proc", ArchType="Offensive Proc")],
            Effects=WORKBOOK["Effects"] + [eff("0E30", "Offensive Proc", Duration=300, ApplyProc1="0E31", Scope="Target",
                                               Target_Type="Friendly", Level=25), eff("0E31", "Modify Hate", Hate=-10, Level=25)]))
        smap = dict(MAP, **{"0120": (120, "name")})
        saved = im.MIRRORS
        im.MIRRORS = {"glaring mask": ("soothing mask", 15)}
        try:
            p = im.plan(self.db, wb, smap, weres=WERES)
        finally:
            im.MIRRORS = saved
        orig, mine = self.effects(p, 120), self.effects(p, 121)
        self.assertEqual(orig["effects"][0]["procs"][0]["amount"], -10)
        self.assertEqual((mine["level"], mine["min_level"], mine["stack"], mine["duration_s"]), (15, 5, 1, 300))
        self.assertEqual(mine["effects"], [{"type": "Offensive Proc", "kind": "proc", "procs": [
            {"type": "Modify Hate", "kind": "hate", "amount": 15, "on": "offense", "scope": "target", "target_type": "Enemy"}]}])
        self.assertEqual({k: v for k, v in mine.items() if k not in ("level", "min_level", "effects")},
                         {k: v for k, v in orig.items() if k not in ("level", "min_level", "effects")}, "the rest the original's")
        self.assertEqual(self.line(p, 121), "Target, Add Offensive Proc: Increase Hate by 15 when it hits, 5min")
        rec = next(e for e in p["spells"] if e["spellid"] == 121)
        self.assertEqual(rec["set"], {"scope": 1, "iconColor": im.FRAMES["Red"], "spelldesc": im.MIRROR_DESC})
        e = next(e for e in p["effects"] if e["spellid"] == 121)
        self.assertEqual(e["set"]["source"], "eqoa-data enchanter; effects ours: the mirror of the workbook's Soothing Mask")
        plain = im.plan(self.db, wb, smap, weres=WERES)
        self.assertNotIn(121, [e["spellid"] for e in plain["effects"] + plain["spells"]], "the control: no table row, left")

    def test_ours_makes_and_cures(self):
        """A spell of ours the workbook lacks that makes an item (MAKES) takes
        its maker's frame (as this plan writes the maker), making the count of
        our item by its name, at its own level; one that cures (CURES) is a
        cure of up to its count of harmful effects, a friendly target's as its
        record's scope has it; their lines and descriptions ours. The control:
        without the tables' rows they are left. The names made up."""
        x = self.db.execute
        x("INSERT INTO spellpattern VALUES (122, 20, 0, 0, 16528, 2, 50, -1809115846, 5, 0, 3, -1, 'Weak Brewing', "
          "'SELF Summon Weak Draught')")
        x("INSERT INTO spellpattern VALUES (123, 16, 0, 0, 16880, 2, 0, 486870879, 5, 1, 1, -1, 'Mending Tonic', "
          "'Dispel Effect x2')")
        x("INSERT INTO spelleffect VALUES (122, 'SELF Summon Weak Draught', 9, 'eqoa-data alchemist')")
        x("INSERT INTO spelleffect VALUES (123, 'Dispel Effect x2', 9, 'eqoa-data alchemist')")
        x("INSERT INTO classspells VALUES (14, 122, 'eqoa-data'), (14, 123, 'eqoa-data')")
        saved = im.MAKES, im.CURES, im.OURS_DESC
        im.MAKES, im.CURES = {"weak brewing": ("brew fire", "Weak Draught", 1)}, {"mending tonic": 2}
        im.OURS_DESC = {"weak brewing": "Makes a Weak Draught.", "mending tonic": "Cures two."}
        try:
            p = self.plan()
        finally:
            im.MAKES, im.CURES, im.OURS_DESC = saved
        brew = self.effects(p, 122)
        maker = self.effects(p, 900265)
        self.assertEqual(brew["effects"], [{"type": "Create Item", "kind": "create_item",
                                            "item": {"count": 1, "name": "Weak Draught", "patternid": 10}}])
        self.assertEqual({k: v for k, v in brew.items() if k not in ("level", "effects")},
                         {k: v for k, v in maker.items() if k not in ("level", "effects")}, "the maker's frame")
        self.assertEqual((brew["level"], self.line(p, 122)), (20, "Self, Summon Weak Draught"))
        cure = self.effects(p, 123)
        self.assertEqual((cure["scope"], cure["target_type"], cure["effects"]),
                         ("target", "Friendly", [{"type": "Remove Ability", "kind": "cure", "removes": "", "cure_max": 2}]))
        self.assertEqual(self.line(p, 123), "Target, Cure up to 2 harmful effects")
        descs = {e["spellid"]: e["set"].get("spelldesc") for e in p["spells"] if e["spellid"] in (122, 123)}
        self.assertEqual(descs, {122: "Makes a Weak Draught.", 123: "Cures two."})
        plain = self.plan()
        self.assertFalse({122, 123} & {e["spellid"] for e in plain["effects"] + plain["spells"]}, "the control: left")

    def test_apply_undo(self):
        before = self.dump()
        p = self.plan()
        path = os.path.join(os.path.dirname(self.path), "plan.json")
        with open(path, "w") as f:
            json.dump(p, f)
        with open(path) as f:
            p2 = json.load(f)
        done, stale = im.apply(self.db, p2)
        self.assertEqual(stale, 0)
        self.assertGreater(done, 20)
        self.assertIn("effects", im.columns(self.db, "spelleffect"))
        r = self.db.execute("SELECT fxdict, source FROM spelleffect WHERE spellid = 101").fetchone()
        self.assertEqual(r, (1234, "eqoa-data wizard; effects from EQOAEmu's workbook"), "the visual left alone")
        self.assertEqual(self.db.execute("SELECT icon, spellname FROM spellpattern WHERE spellid = 101").fetchone(),
                         (struct.unpack("<i", struct.pack(">I", 0x11223344))[0], "Ember bolt"), "the workbook's icon and name")
        self.assertEqual(self.db.execute("SELECT count(*) FROM npcitem WHERE patternid >= 900000").fetchone()[0],
                         len(p["stock"]))
        with self.assertRaises(SystemExit):
            im.apply(self.db, p2)
        # a GM edits a row the import wrote; undo leaves that one
        self.db.execute("UPDATE spellpattern SET power = 999 WHERE spellid = 900260")
        back, left, leftover = im.undo(self.db)
        self.assertEqual((left, leftover), (1, ['spellpattern {"spellid":900260}']))
        self.db.execute("DELETE FROM spellpattern WHERE spellid = 900260")
        self.db.execute("UPDATE sqlite_sequence SET seq = (SELECT max(spellid) FROM spellpattern) WHERE name = 'spellpattern'")
        self.db.execute("ALTER TABLE spelleffect DROP COLUMN effects")
        self.assertEqual(self.dump(), before, "all but the GM's row put back")

    def test_undo_exact(self):
        before = self.dump()
        im.apply(self.db, self.plan())
        back, left, _ = im.undo(self.db)
        self.assertEqual(left, 0)
        self.assertEqual(self.dump(), before)

    def test_undo_refused_while_held(self):
        im.apply(self.db, self.plan())
        self.db.execute("INSERT INTO spells (serverid, spellid) VALUES (7, 900260)")
        with self.assertRaises(SystemExit):
            im.undo(self.db)
        back, left, _ = im.undo(self.db, force=True)
        self.assertEqual(left, 0)
        self.assertEqual(self.db.execute("SELECT count(*) FROM spells WHERE spellid >= 900000").fetchone()[0], 0)
        self.assertEqual(self.db.execute("SELECT spellid FROM spells WHERE id = 31").fetchone()[0], 103,
                         "the shaman's book back on the shared record")

    def test_helpers(self):
        self.assertEqual(im.range_of(im.range_bits(4.5)), 4.5)
        self.assertEqual(im.equip_mask("Any"), -1)
        self.assertEqual(im.equip_mask("None"), 0)
        self.assertEqual(im.equip_mask("1HB,1HS,1HP, 2HB,2HS,2HP"), 63)
        self.assertEqual(im.equip_mask("Range"), 64)
        self.assertEqual(im.spell_key("Anthem of Hope +"), im.spell_key("Anthem of Hope"))
        self.assertEqual(im.quest_fold("Hunter's Scorn"), im.quest_fold("Hunters Scorn"))
        self.assertTrue(im.is_were_ability("Lionwere", ""))
        self.assertFalse(im.is_were_ability("Lion's Nobility", "Heals you."))
        self.assertEqual(im.scroll_spell([(1, "Anthem of Hope +", 20), (9, "Anthem of Hope", 20)], "Anthem of Hope", 20), 9,
                         "scribe.go's exact name before its key")
        self.assertEqual(im.scroll_spell([(1, "Anthem of Hope +", 20)], "Anthem of Hope", 20), 1, "the key when no exact")
        self.assertEqual(im.scroll_spell([(3, "Hide", 1), (8, "Hide", 6)], "Hide", 1, {8}.__contains__), 8,
                         "the class's record before the level's")
        self.assertTrue(im.rename_safe("Glimmering blades", "Glimmering Blades", self.db), "case alone")
        self.assertFalse(im.rename_safe("Kast Spark", "Kast's Spark", self.db), "another spelling")
        self.db.execute("CREATE TABLE spellgates (spell TEXT PRIMARY KEY)")
        self.db.execute("INSERT INTO spellgates VALUES ('mai`adra''s gate')")
        self.assertFalse(im.rename_safe("Mai`adra's Gate", "Mai'adra's Gate", self.db), "a gate keyed by the backtick")
        self.assertTrue(im.rename_safe("Mai`adra's Hope", "Mai'adra's Hope", self.db), "a backtick no key holds")


class LineItemsTest(unittest.TestCase):
    """Every made or taken item under the name the server finds it by: an item
    of ours by the workbook's name takes ours (a Fizzing Mix Potion is our
    Fizzing Potion), one it names none of ours of, or not at all, takes our line's
    (a cocktail's Grobb Cocktail, Feed's Unit of Blood, the vampires'
    reagents): the server reads the effects alone, so without it a summon
    makes nothing and a reagent is free."""

    NAMES = {709302: "Unit of Blood", 7: "Fire Potion", 50002: "Fizzing Potion", 50025: "Weak Brew",
             61: "Grobb Cocktail", 50104: "foraged herb"}

    def settle(self, j, line):
        ours = {im.fold(n): pid for pid, n in self.NAMES.items()}
        return im.settle_item_names(j, line, ours, self.NAMES)

    def test_named_as_the_line_names_it(self):
        feed = {"effects": [{"kind": "hp", "amount": -1}, {"kind": "create_item", "item": {"count": 1, "sheet_item_id": ""}}]}
        self.assertEqual(self.settle(feed, "Target, Drain HP by 40 to 60 give self, Summon Unit of Blood x1"),
                         ([], ["makes Unit of Blood x1"]))
        self.assertEqual(feed["effects"][1]["item"], {"count": 1, "name": "Unit of Blood", "patternid": 709302})
        gaze = {"effects": [{"kind": "hate", "amount": -500, "consume": {"count": 10, "sheet_item_id": ""}}]}
        self.assertEqual(self.settle(gaze, "Target, Set Aggro to 0, Reagent Unit of Blood x10"), ([], ["takes Unit of Blood x10"]))
        self.assertEqual(gaze["effects"][0]["consume"]["patternid"], 709302)
        # the workbook's count stays (Vitality: our line's 5, its 6)
        vit = {"effects": [{"kind": "stat", "consume": {"count": 6, "sheet_item_id": ""}}]}
        self.settle(vit, "Self, Increase HP by 1000, 60sec, Reagent Unit of Blood x5")
        self.assertEqual(vit["effects"][0]["consume"]["count"], 6)
        # an item the workbook names that is none of ours: our line's, the workbook's name kept
        cocktail = {"effects": [{"kind": "create_item", "item": {"count": 3, "name": "Dark Fire Potion"}}]}
        self.assertEqual(self.settle(cocktail, "SELF Summon Grobb Cocktail"),
                         ([], ["makes Grobb Cocktail x3 (the workbook's 'Dark Fire Potion', none of ours)"]))
        self.assertEqual(cocktail["effects"][0]["item"], {"count": 3, "name": "Grobb Cocktail", "patternid": 61,
                                                          "sheet_name": "Dark Fire Potion"})
        # the line's words as the server's reader takes them
        for line in ("Self, Summon Item: foraged herb", "Summons Foraged Herb X3", "SELF Summon foraged herb (a meal)"):
            j = {"effects": [{"kind": "create_item", "item": {"count": 1, "name": "Wild Roots"}}]}
            self.assertEqual(self.settle(j, line)[1], ["makes foraged herb x1 (the workbook's 'Wild Roots', none of ours)"], line)

    def test_ours_by_the_workbooks_name(self):
        acid = {"effects": [{"kind": "create_item", "item": {"count": 6, "name": "Fizzing Mix Potion", "patternid": 50002}}]}
        self.assertEqual(self.settle(acid, "Summon Fizzing Potion X3"), (["'Fizzing Mix Potion' -> 'Fizzing Potion'"], []))
        self.assertEqual(acid["effects"][0]["item"], {"count": 6, "name": "Fizzing Potion", "patternid": 50002,
                                                      "sheet_name": "Fizzing Mix Potion"})
        # matched here though the plan's item_ref had not (a consume, a name by a variant)
        dr = {"effects": [{"kind": "create_item", "item": {"count": 1, "name": "Weak Brew Potion"}}]}
        self.assertEqual(self.settle(dr, "")[0], ["'Weak Brew Potion' -> 'Weak Brew'"])
        # already ours by our own name: as it is
        fire = {"effects": [{"kind": "create_item", "item": {"count": 1, "name": "Fire Potion", "patternid": 7}}]}
        self.assertEqual(self.settle(fire, "SELF Summon Grobb Cocktail"), ([], []))
        self.assertNotIn("sheet_name", fire["effects"][0]["item"])

    def test_left_unnamed(self):
        for line in ("Self, Creates an item x6",                                    # no name in the line
                     "Self, Summon Ruby Shard x2",                                  # none of ours
                     "Self, Summon Unit of Blood, Summon Fire Potion",              # two: which is which
                     "Group, Summon Player", "Self, Summons a pet", "Summons a zombie to your aid"):
            j = {"effects": [{"kind": "create_item", "item": {"count": 1, "sheet_item_id": ""}}]}
            self.assertEqual(self.settle(j, line), ([], []), line)
            self.assertNotIn("name", j["effects"][0]["item"], line)
        # two made items none of ours: which is which, so neither
        two = {"effects": [{"kind": "create_item", "item": {"count": 1, "name": "A"}},
                           {"kind": "create_item", "item": {"count": 1, "name": "B"}}]}
        self.assertEqual(self.settle(two, "SELF Summon Grobb Cocktail"), ([], []))

    def test_gate_twins(self):
        self.assertTrue(im.one_letter_apart("mossvole circle", "mossvale circle"))
        self.assertTrue(im.one_letter_apart("thornwood circle", "thornwod circle"))
        self.assertFalse(im.one_letter_apart("odus gate", "odus gates"))              # too short to tell
        self.assertFalse(im.one_letter_apart("nerius portal", "melton portal"))
        db = sqlite3.connect(":memory:")
        db.execute("""CREATE TABLE spellgates (spell TEXT PRIMARY KEY, kind TEXT NOT NULL DEFAULT 'self',
                      place TEXT NOT NULL DEFAULT '', world INTEGER NOT NULL DEFAULT 0, x REAL NOT NULL DEFAULT 0,
                      y REAL NOT NULL DEFAULT 0, z REAL NOT NULL DEFAULT 0, radius REAL NOT NULL DEFAULT 0,
                      note TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'gm')""")
        db.execute("INSERT INTO spellgates VALUES ('mossvale circle', 'group', 'Saerk Towers', 0, 20333.3, 80.6, "
                   "12333.3, 0, 'seeded', 'seed')")
        lists, counts = collections.defaultdict(list), collections.Counter()
        out = im.plan_gates(db, [dict(spellid=900434, name="Mossvole Circle", location="", group=True, radius=0),
                                 dict(spellid=900429, name="Circle of Dead Hills", location="", group=True, radius=0)],
                            lists, counts)
        self.assertEqual([(g["spell"], g["place"], g["x"], g["source"]) for g in out],
                         [("mossvole circle", "Saerk Towers", 20333.3, "eqoaemu")])
        self.assertEqual(lists["a new teleport with no place in its Location (no spellgates row)"],
                         ["900429 Circle of Dead Hills: none"])


class IconTest(unittest.TestCase):
    """icon_of: the workbook's IconID byte-reversed, unless only the id as
    written is an icon on the disc; neither: none."""

    def test_the_way_round_the_disc_has(self):
        signed = lambda v: struct.unpack("<i", struct.pack("<I", v))[0]  # noqa: E731
        disc = {0x7C84475E, 0x5F49041D}
        self.assertEqual(im.icon_of("0x1D04495F", disc), signed(0x5F49041D), "reversed, as the workbook mostly writes it")
        self.assertEqual(im.icon_of("0x7C84475E", disc), signed(0x7C84475E), "written our way round: taken as written")
        self.assertIsNone(im.icon_of("0x12345678", disc), "no icon either way round")
        self.assertEqual(im.icon_of("0x12345678"), signed(0x78563412), "no disc read: reversed, as before")
        self.assertIsNone(im.icon_of("12 34", disc))


class LongHealTest(unittest.TestCase):
    """A Dmg/Heal row with a positive HP1: a heal each tick when it lasts a
    minute or less, a heal at the landing when it lasts longer (its time the
    buff's beside it); a negative one a hit either way."""

    def objs(self, **kw):
        ctx = dict(scope="Target", target_type="Friendly", duration=kw.get("Duration", 0), level=None, min_level=None,
                   radius=0)
        return im.effect_objects(eff("0F01", "Dmg/Heal", Target_Type="Friendly", **kw), ctx, im.Workbook(WORKBOOK), {})

    def test_by_its_time(self):
        self.assertEqual([(o["kind"], o["amount"]) for o in self.objs(HP1=200, Duration=24)], [("hp_tick", 200)])
        self.assertEqual([(o["kind"], o["amount"]) for o in self.objs(HP1=200, Duration=60)], [("hp_tick", 200)],
                         "a minute: still a tick")
        self.assertEqual([(o["kind"], o["amount"]) for o in self.objs(HP1=900, Duration=1800, Modifier="Wis",
                                                                      Percentage=10)], [("hp", 900)])
        self.assertEqual(self.objs(HP1=900, Duration=1800, Modifier="Wis", Percentage=10)[0]["scale"], "wis")
        self.assertEqual([o["kind"] for o in self.objs(HP1=-50, Duration=1800)], ["hp"], "a hit stays a hit")

    def test_the_line_heals_once(self):
        wb = im.Workbook(dict(WORKBOOK, Effects=WORKBOOK["Effects"] + [
            eff("0F02", "Dmg/Heal", HP1=900, Duration=1800, Scope="Target", Target_Type="Friendly"),
            eff("0F03", "Statistic Change", STR=50, HPMAX=900, Duration=1800, Scope="Target", Target_Type="Friendly")]))
        j, _ = im.spell_json(spell("0300", "Spirit Mantle", EffectID1="0F02", EffectID2="0F03", Scope="Target",
                                   Target_Type="Friendly", Duration=1800), wb, {})
        self.assertEqual(im.line_of(j), "Target, Increase Hitpoints by 900, Increase STR by 50, Increase Maximum HP by 900, 30min")


def invisible_of_ours(x):
    """An invisibility potion of ours and a speed one (their spells', their
    rows' and their uses), as tools/seed_potions.py made them: their times
    ours. Made up."""
    rec = "INSERT INTO spellpattern VALUES (?, 27, 0, 0, ?, 2, 100, -1809115846, 7, 0, 3, -1, ?, ?)"
    x(rec, (312, F45, "Hazy Sublimation", "Ours."))
    x(rec, (313, F45, "Brisk Mixture", "Ours."))
    x("INSERT INTO spelleffect VALUES (312, 'Self, Summon Hazy Potion x3', 0, 'eqoa-data')")
    x("INSERT INTO spelleffect VALUES (313, 'Self, Summon Brisk Potion x3', 0, 'eqoa-data')")
    x("INSERT INTO classspells VALUES (14, 312, 'eqoa-data'), (14, 313, 'eqoa-data')")
    item = ("INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, "
            "attacktype, weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, "
            "unk6, craft, itemname, itemdesc, model, color) VALUES (?, 0, 0, 512, 0, -1, 0, 0, 1, 0, 0, 0, 0, 1, 3, 0, "
            "50, 32767, 1023, 2, 0, 0, 0, ?, ?, 0, -1)")
    x(item, (60012, "Hazy Potion", "Drinking this potion makes you invisible for a time."))
    x(item, (60013, "Brisk Potion", "A potion of speed."))
    x("INSERT INTO itemeffect (patternid, line, name, icon, breaks, wear, source) VALUES "
      "(60012, 'Self, Invis, 1min', 'Hazy Sublimation', 9, 'attack,damage', 1, 'potions'), "
      "(60013, 'Self, Sow, 1min', 'Brisk Quickening', 8, 'attack', 0, 'potions')")


def made_spell(i, name, cls, level, effect, learn="Scroll", source="Vendor", **kw):
    return spell(i, name, CLASS=cls, Level=level, EffectID1=effect, Scope="Self", Target_Type="Self",
                 Learn_Method=learn, ScrollSource=source, TYPE="Create Item", **kw)


def info(name, item_id, cls, level, scope, ttype, *effects, rng=1):
    r = {"SpellID": "0A00", "Name": name, "ItemID": str(item_id), "CLASS": cls, "Level": str(level), "Scope": scope,
         "Target Type": ttype, "Range": str(rng), "IconID": "11223344"}
    for k, e in enumerate(effects, 1):
        r[f"EffectID{k}"] = e
    return r


def made_db(path):
    """MadeItemsTest's database: the potions, weapons and foods of ours the made
    items are modelled on, the spells of ours whose words make them, a spell
    gate (every name and figure made up)."""
    db = sqlite3.connect(path, isolation_level=None)
    x = db.execute
    make_schema(x)
    x("""CREATE TABLE foodeffect (patternid INTEGER PRIMARY KEY, duration_s INTEGER NOT NULL DEFAULT 0,
         ends_on_cast INTEGER NOT NULL DEFAULT 0, ends_on_contact INTEGER NOT NULL DEFAULT 0,
         source TEXT NOT NULL DEFAULT 'gm')""")
    x(im.SPELLGATES_DDL)
    x("INSERT INTO spellgates (spell, kind, place, world, x, y, z) VALUES ('moonwell circle', 'group', "
      "'Glimmer Hollow', 0, 5000, 40, 6000)")
    rec = "INSERT INTO spellpattern VALUES (?, 60, 0, 0, ?, 2, 100, -1809115846, 7, 0, 3, -1, ?, ?)"
    fx = "INSERT INTO spelleffect VALUES (?, ?, 0, 'eqoa-data')"
    # the spells of ours whose words make the potions the made ones are modelled on (their classes' rows)
    for sid, name, line, cls in ((301, "Wonder Mixture", "SELF Summon Wonder Draught", 14),
                                 (302, "Muddle Mixture", "SELF Summon Muddle Potion", 14),
                                 (401, "Small Distillation", "SELF Summon Small Corrective", 14),
                                 (402, "Old Cocktail", "SELF Summon Old Cocktail", 14),
                                 (403, "Summon Returning Potion", "SELF Summon Returning Potion", 14),
                                 (404, "Septic Mixture", "SELF Summon Septic Potion", 14),
                                 (405, "Forage Berries", "Self, Summon Item: foraged berries", 1),
                                 (406, "Summon: Weak Ale", "Self, Summon Weak Ale", 10)):
        x(rec, (sid, F45, name, "Ours."))
        x(fx, (sid, line))
        x("INSERT INTO classspells VALUES (?, ?, 'eqoa-data')", (cls, sid))
    item = ("INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, "
            "attacktype, weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, "
            "unk6, craft, itemname, itemdesc, model, color, HoT, PoT) "
            "VALUES (?, 0, 0, ?, 0, ?, 0, ?, ?, 0, ?, ?, ?, ?, ?, ?, 50, ?, 1023, ?, 0, 0, 0, ?, ?, ?, -1, ?, ?)")
    use = "INSERT INTO itemeffect (patternid, line, area, source) VALUES (?, ?, ?, 'potions')"
    # pid, icon, slot, trade, rent, type, damage, reach, level, stack, item HP, classes, item type, name, desc, model, HoT, PoT
    for r in ((50038, 501, -1, 0, 1, 0, 0, 0, 1, 3, 0, 32767, 2, "Small Corrective", "A corrective.", 0, None, None),
              (50021, 502, 16, 0, 1, 10, 0, 20, 49, 999, 0, 16384, 0, "Old Cocktail", "A cocktail.", 0, None, None),
              (50017, 503, 16, 0, 1, 10, 0, 20, 60, 999, 0, 16384, 0, "Septic Potion", "Thrown.", 0, None, None),
              (50046, 504, -1, 0, 1, 0, 0, 0, 1, 3, 0, 32767, 2, "Returning Potion", "Home.", 0, None, None),
              (5780, 505, 15, 0, 1, 4, 90, 0, 8, 1, 1600, 32766, 0, "Phase Staff", "A staff.", 77, None, None),
              (6001, 506, 15, 0, 1, 4, 300, 0, 29, 1, 6000, 32767, 0, "Oak Maul", "", 0, None, None),
              (6002, 506, 15, 0, 1, 4, 320, 0, 30, 1, 6200, 32767, 0, "Ash Maul", "", 0, None, None),
              (6003, 506, 15, 0, 1, 4, 340, 0, 31, 1, 6400, 32767, 0, "Elm Maul", "", 0, None, None),
              (705310, 507, 16, 0, 0, 10, 500, 25, 50, 2000, 5000, 31871, 0, "Shadow Knife", "A knife.", 88, None, None),
              (50101, 508, -1, 1, 1, 0, 0, 0, 5, 50, 0, 32767, 2, "foraged berries",
               "Berries, a meal that will increase health regeneration.", 0, 25, None),
              (705313, 509, -1, 1, 0, 0, 0, 0, 8, 50, 0, 32767, 2, "Weak Ale", im.DRINK_TEXT, 0, None, 12),
              (60001, 510, -1, 0, 1, 0, 0, 0, 1, 3, 0, 32767, 2, "Wonder Draught", "A draught.", 0, None, None),
              (60002, 511, -1, 0, 1, 0, 0, 0, 1, 3, 0, 32767, 2, "Muddle Potion", "A potion.", 0, None, None),
              # a scroll of a made item's name: never the item (the server's lookup)
              (60003, SCROLL, -1, 0, 1, 0, 0, 0, 44, 1, 0, 16384, 2, "Grand Corrective", "A scroll.", 0, None, None)):
        x(item, r)
    for pid, line, area in ((50038, "Self, Dispel Effect x1", 0), (50021, "Target, Decrease Hitpoints by 100", 10),
                            (50017, "Target, Decrease HP per tic by 10", 0), (50046, "Self, Return to bind point", 0)):
        x(use, (pid, line, area))
    x("INSERT INTO foodeffect VALUES (50101, 120, 1, 0, 'eqoaemu'), (705313, 120, 1, 1, 'eqoaemu')")
    return db


class MadeItemsTest(unittest.TestCase):
    """The items the spells make that are none of ours (MadeItems), on a
    database and a workbook of their own, every name and figure made up: a
    cure, a thrown splash, a teleport to a spell gate's place, a conjured
    staff and daggers no sheet gives, the racial food and drink, two items of
    ours with no use given one (drunk; thrown, its row made a thrown
    potion's), one cast at a friend left; each as ours of its kind, named as
    our records name such items and found by the server's lookup."""

    EFFECTS = [
        eff("0201", "Create Item", CreatedItemID=30101, QTY=1, Scope="Self", Target_Type="Self"),
        eff("0203", "Create Item", CreatedItemID=30102, QTY=3, Scope="Self", Target_Type="Self"),
        eff("0205", "Create Item", QTY=1, Scope="Self", Target_Type="Self"),
        eff("0207", "Create Item", CreatedItemID=39001, QTY=4, Scope="Self", Target_Type="Self"),
        eff("0209", "Create Item", QTY=6, Scope="Self", Target_Type="Self"),
        eff("020B", "Create Item", QTY=1, Scope="Self", Target_Type="Self"),
        eff("020D", "Create Item", QTY=1, Scope="Self", Target_Type="Self"),
        eff("020F", "Create Item", CreatedItemID=30103, QTY=3, Scope="Self", Target_Type="Self"),
        eff("0211", "Create Item", CreatedItemID=30104, QTY=3, Scope="Self", Target_Type="Self"),
        eff("0213", "Create Item", CreatedItemID=30105, QTY=1, Scope="Self", Target_Type="Self"),
        eff("0215", "Create Item", CreatedItemID=30101, QTY=3, Scope="Self", Target_Type="Self"),
    ]
    SPELLS = [
        made_spell("0200", "Grand Distillation", "ALC", 44, "0201", learn="CM", source=""),
        made_spell("0202", "Ruin Cocktail", "ALC", 60, "0203", source="Quest"),
        made_spell("0204", "Glimmer", "ALC", 20, "0205"),
        made_spell("0206", "Ember Staff", "MAG", 30, "0207", source="Quest"),
        made_spell("0208", "Shadow Daggers", "RGE", 51, "0209", learn="CM", source=""),
        made_spell("020A", "Bake", " ".join(im.CLASSES), 6, "020B", learn="CM", source="", RACE="HLF"),
        made_spell("020C", "Brew", " ".join(im.CLASSES), 6, "020D", learn="CM", source="", RACE="DWF"),
        made_spell("020E", "Wonder Mixture", "ALC", 60, "020F"),     # ours: 301
        made_spell("0210", "Muddle Mixture", "ALC", 60, "0211"),     # ours: 302
        made_spell("0212", "Kind Mixture", "ALC", 60, "0213", learn="CM", source=""),
        made_spell("0214", "Grand Distillations", "ALC", 44, "0215", learn="CM", source=""),
    ]
    MAP = {"0200": (900512, "new"), "0202": (900514, "new"), "0204": (900516, "new"), "0206": (900518, "new"),
           "0208": (900520, "new"), "020A": (900522, "new"), "020C": (900524, "new"), "020E": (301, "name"),
           "0210": (302, "name"), "0212": (900530, "new"), "0214": (900532, "new")}
    ITEM_EFFECTS = [
        eff("0E11", "Remove Ability", RemovesEffects="Grand Disease", Scope="Self", Target_Type="Self"),
        eff("0E12", "Dmg/Heal", HP1=-400, HP2=-400, AoERadius=10, Scope="TB AoE", Target_Type="Enemy"),
        eff("0E13", "Statistic Change", HoT=-300, Duration=18, AoERadius=10, Scope="TB AoE", Target_Type="Enemy",
            Resist_Basis="AR"),
        eff("0E14", "Teleport", Location="Tunaria,5003.5,40,6004.25", Scope="Self", Target_Type="Self"),
        eff("0E15", "Dmg/Heal", HP1=50, Duration=24, Scope="Self", Target_Type="Self"),
        eff("0E16", "Statistic Change", STR=-10, Duration=24, Scope="Target", Target_Type="Enemy"),
        eff("0E17", "Statistic Change", PR=20, Duration=600, Scope="Target", Target_Type="Friendly"),
    ]
    ITEMS = [
        info("Grand Cure Potion", 30101, "ALC", 44, "Self", "Self", "0E11"),
        info("Ruin Fire Potion", 30102, "ALC", 60, "TB AoE", "Enemy", "0E12", rng=30),
        info("Ruin Fire Potion", 30102, "ALC", 60, "TB AoE", "Enemy", "0E13", rng=30),
        info("Glimmer Potion", "", "ALC", 20, "Self", "Self", "0E14"),
        info("Wonder Mix Potion", 30103, "ALC", 60, "Self", "Self", "0E15"),
        info("Muddle Mix Potion", 30104, "ALC", 60, "Target", "Enemy", "0E16"),
        info("Kind Mix Potion", 30105, "ALC", 60, "Target", "Friendly", "0E17"),
    ]

    def setUp(self):
        self.path = os.path.join(tempfile.mkdtemp(), "m.db")
        self.db = made_db(self.path)
        self.wb = im.Workbook({"Spells": self.SPELLS, "Effects": self.EFFECTS, "Created Item Info": self.ITEMS,
                               "Created Item Effects": self.ITEM_EFFECTS, "Pets": []})

    def plan(self):
        return im.plan(self.db, self.wb, self.MAP, weres={})

    def made(self, p):
        return {x["patternid"]: x["row"] for x in p["made"]["items"]}

    def uses(self, p):
        return {x["patternid"]: x for x in p["made"]["itemeffects"]}

    def made_item(self, p, sid):
        e = next(e for e in p["effects"] if e["spellid"] == sid)
        r = e.get("row") or e.get("set")
        return [o["item"] for o in json.loads(r["effects"])["effects"] if o["kind"] == "create_item"][0], r["line"]

    def test_potions_as_ours_of_their_kind(self):
        p = self.plan()
        made, uses = self.made(p), self.uses(p)
        cure = made[940101]
        self.assertEqual((cure["itemname"], cure["itemicon"], cure["levelreq"], cure["maxstack"], cure["trade"]),
                         ("Grand Corrective", 501, 1, 3, 0), "the corrective line's name and row, level 1 as its sibling")
        self.assertEqual(uses[940101]["line"], "Self, Dispel Effect x1")
        self.assertEqual(cure["itemdesc"], "A potion that takes one harmful effect off its drinker.")
        ruin = made[940102]
        self.assertEqual((ruin["itemname"], ruin["equipslot"], ruin["attacktype"], ruin["unk5"], ruin["levelreq"],
                          ruin["classuse"], ruin["itemicon"]), ("Ruin Cocktail", 16, 10, 30, 60, 16384, 502),
                         "a thrown splash as our cocktail, its reach the workbook's range")
        self.assertEqual((uses[940102]["line"], uses[940102]["area"], uses[940102]["target_line"]),
                         ("Target, Decrease Hitpoints by 400, Decrease HP per tic by 300, 18sec", 10.0,
                          "Target, Decrease Hitpoints by 400"),
                         "the area's figure for all it reaches, the target's own share its own (HP1 beside HP2)")
        glimmer = made[950000 + 0x204]
        self.assertEqual((glimmer["itemname"], glimmer["itemicon"], glimmer["levelreq"]), ("Glimmer Potion", 504, 1),
                         "the sheets' item of no ItemID named for its spell, as our returning potion")
        self.assertEqual(uses[950000 + 0x204]["line"], "Self, Teleport to Glimmer Hollow", "the gate within 15's place")
        self.assertEqual(glimmer["itemdesc"], "Drinking this potion takes you to Glimmer Hollow.")
        listed = p["lists"]["a potion made (as its sibling of ours): its use"]
        self.assertFalse(any("own hit" in x for x in listed), "the target's own hit said, not listed")
        self.assertNotIn("target_line", uses[940101], "a use with no share of its own has none")

    def test_what_no_source_gives(self):
        p = self.plan()
        made = self.made(p)
        staff = made[910000 + 39001]
        self.assertEqual((staff["itemname"], staff["equipslot"], staff["attacktype"], staff["levelreq"], staff["rent"],
                          staff["weapondamage"], staff["maxhp"], staff["model"], staff["classuse"]),
                         ("Ember Staff", 15, 4, 30, 0, 320, 6200, 77, 32766),
                         "our conjured staff's row, NO RENT, its damage and item HP our two-handed blunts' median")
        self.assertEqual(staff["itemdesc"], "Conjured by the magician's Ember Staff.")
        dagger = made[950000 + 0x208]
        self.assertEqual((dagger["itemname"], dagger["weapondamage"], dagger["levelreq"], dagger["rent"], dagger["unk5"]),
                         ("Shadow Dagger", 500, 51, 0, 25), "the conjured knife's, a level from it: its own figures")
        pie, brew = made[950000 + 0x20A], made[950000 + 0x20C]
        self.assertEqual((pie["itemname"], pie["HoT"], pie["levelreq"], pie["trade"], pie["itemicon"]),
                         ("Halfling Pie", 25, 6, 1, 508), "a meal as the nearest a spell makes")
        self.assertRegex(pie["itemdesc"], im.MEAL_DESC)
        self.assertEqual((brew["itemname"], brew["PoT"], brew["rent"], brew["itemdesc"]), ("Dwarven Brew", 12, 0, im.DRINK_TEXT))
        fe = {x["patternid"]: (x["duration_s"], x["ends_on_cast"], x["ends_on_contact"]) for x in p["made"]["foodeffects"]}
        self.assertEqual(fe, {950000 + 0x20A: (120, 1, 0), 950000 + 0x20C: (120, 1, 1)}, "their models' food rows")
        self.assertEqual(len(p["lists"]["an item no source gives, made as ours of its kind (OURS)"]), 4)

    def test_the_spells_name_them(self):
        p = self.plan()
        it, line = self.made_item(p, 900512)
        self.assertEqual(it, {"count": 1, "name": "Grand Corrective", "sheet_name": "Grand Cure Potion", "patternid": 940101})
        self.assertEqual(line, "Self, Summon Grand Corrective")
        self.assertEqual(self.made_item(p, 900532)[0]["patternid"], 940101, "a second spell of one item: one item")
        self.assertEqual(self.made_item(p, 900518), ({"count": 4, "sheet_item_id": "39001", "name": "Ember Staff",
                                                      "patternid": 949001}, "Self, Summon Ember Staff x4"))
        self.assertEqual(self.made_item(p, 900520)[1], "Self, Summon Shadow Dagger x6")
        desc = {s["spellid"]: s["row"]["spelldesc"] for s in p["spells"] if s["action"] == "insert"}
        self.assertEqual(desc[900512], "CM: Creates 1 Grand Corrective.", "its description names the made item")
        self.assertEqual(len(self.made(p)), 7, "the cure, the splash, the teleport, staff, dagger, pie and brew")
        self.assertEqual(sorted(p["made_spells"]), [900512, 900514, 900516, 900518, 900520, 900522, 900524, 900532])

    def test_ours_given_a_use(self):
        p = self.plan()
        uses = self.uses(p)
        self.assertEqual(uses[60001]["line"], "Self, Increase HP per tic by 50, 24sec", "drunk: its row as it is")
        self.assertEqual(uses[60002]["line"], "Target, Decrease STR by 10, 24sec")
        upd = {x["patternid"]: x["set"] for x in p["made"]["updates"]}
        self.assertEqual(upd, {60002: {"equipslot": 16, "attacktype": 10, "unk5": 20, "procanim": 0, "maxstack": 999,
                                       "classuse": 16384, "levelreq": 60}}, "thrown: worn as our thrown potion is")
        self.assertEqual(self.made_item(p, 301)[0]["name"], "Wonder Draught", "named as our line names it")
        self.assertIn("50021 Old Cocktail", "".join(p["lists"].get("a potion made (as its sibling of ours): its use", [])))
        self.assertEqual(p["lists"]["a made item whose use is cast at a friend (the potion reader throws at enemies): not made"],
                         ["940105 Kind Potion (Kind Mixture's, L60)"])
        it, _ = self.made_item(p, 900530)
        self.assertNotIn("patternid", it, "the friend's potion: none made, the spell makes nothing")

    def test_a_second_plan_makes_nothing_again(self):
        before = self.dump()
        p = self.plan()
        done, stale = im.apply(self.db, p)
        self.assertEqual(stale, 0)
        self.assertEqual(self.db.execute("SELECT itemname, rent FROM itempattern WHERE patternid = 949001").fetchone(),
                         ("Ember Staff", 0))
        self.assertEqual(self.db.execute("SELECT line, area FROM itemeffect WHERE patternid = 940102").fetchone(),
                         ("Target, Decrease Hitpoints by 400, Decrease HP per tic by 300, 18sec", 10.0))
        q = self.plan()
        self.assertEqual((q["made"]["items"], q["made"]["itemeffects"], q["made"]["updates"]), ([], [], []),
                         "everything made is found by its name the second time")
        self.assertEqual(self.made_item(q, 900512)[0]["patternid"], 940101)
        back, left, _ = im.undo(self.db)
        self.assertEqual(left, 0)
        self.assertEqual(self.dump(), before, "--undo exact")

    def dump(self):
        out = {}
        for (t,) in self.db.execute("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name"):
            out[t] = sorted(map(repr, self.db.execute(f"SELECT * FROM {t}").fetchall()))
        return out

    def test_names(self):
        self.assertEqual(im.made_name("Frost Ember Effect"), "Frost Ember")
        self.assertEqual(im.made_name("Gale Mix Potion"), "Gale Potion")
        self.assertEqual(im.made_name("Harbor Fire Potion"), "Harbor Cocktail")
        self.assertEqual(im.made_name("Grand Cure Potion"), "Grand Corrective")
        self.assertEqual(im.made_name("Grand Restorative Potion"), "Grand Restorative")
        self.assertEqual(im.made_name("Mending Potion"), "Mending Potion", "else as written")


class BodiesAndSharesTest(unittest.TestCase):
    """What a use's columns say now (2026-11-01): a made potion's body (its
    Alter Appearance sprite the other way round; the invisible body none, its
    line's Invis), and a record of ours the map spells otherwise making the
    item its line names, which takes the workbook's use over its own (its
    effect's name kept), the item the workbook's name found instead listed
    to be folded; a use the import wrote given its body or its target's own
    share on a plan made again, a GM's value left. Every name and figure made
    up, on MadeItemsTest's database."""

    EFFECTS = [
        eff("0231", "Create Item", CreatedItemID=30110, QTY=1, Scope="Self", Target_Type="Self"),
        eff("0233", "Create Item", CreatedItemID=30111, QTY=1, Scope="Self", Target_Type="Self"),
        eff("0235", "Create Item", CreatedItemID=30112, QTY=3, Scope="Self", Target_Type="Self"),
        eff("0237", "Create Item", CreatedItemID=30102, QTY=3, Scope="Self", Target_Type="Self"),
        eff("0239", "Create Item", CreatedItemID=30113, QTY=3, Scope="Self", Target_Type="Self"),
        eff("023B", "Create Item", CreatedItemID=30114, QTY=3, Scope="Self", Target_Type="Self"),
    ]
    SPELLS = [
        made_spell("0230", "Shiny Transmutation", "ALC", 60, "0231", learn="CM", source=""),   # ours as 310
        made_spell("0232", "Sourer Mixture", "ALC", 60, "0233", learn="CM", source=""),        # ours as 311
        made_spell("0234", "Faint Sublimation", "ALC", 20, "0235"),                             # new
        made_spell("0236", "Ruin Cocktail", "ALC", 60, "0237", source="Quest"),                 # new
        made_spell("0238", "Hazy Sublimation", "ALC", 27, "0239"),                              # ours as 312
        made_spell("023A", "Brisk Mixture", "ALC", 20, "023B"),                                 # ours as 313
    ]
    ITEM_EFFECTS = MadeItemsTest.ITEM_EFFECTS + [
        eff("0E20", "Alter Appearance", SpriteID="11223344", Duration=1800, Scope="Self", Target_Type="Self"),
        eff("0E21", "Dmg/Heal", HP1=300, Duration=1800, Scope="Self", Target_Type="Self"),
        eff("0E22", "Statistic Change", STR=30, HPMAX=300, Duration=1800, Scope="Self", Target_Type="Self"),
        eff("0E23", "Alter Appearance", SpriteID="55667788", Duration=24, Scope="Target", Target_Type="Enemy"),
        eff("0E24", "Statistic Change", STR=-10, Duration=24, Scope="Target", Target_Type="Enemy"),
        eff("0E25", "Alter Appearance", SpriteID="435EF663", Duration=300, Scope="Self", Target_Type="Self"),
        eff("0E26", "Invisible", Duration=300, Scope="Self", Target_Type="Self"),
        eff("0E27", "Alter Appearance", SpriteID="435EF663", Duration=600, Scope="Self", Target_Type="Self"),
        eff("0E28", "Invisible", Duration=600, Scope="Self", Target_Type="Self"),
        eff("0E29", "Statistic Absolute", SPEED=130, Duration=600, Scope="Self", Target_Type="Self"),
        eff("0E2A", "Statistic Absolute", SPEED=130, Duration=600, Scope="Self", Target_Type="Self"),
    ]
    ITEMS = MadeItemsTest.ITEMS + [
        info("Shiny Mix Potion", 30110, "ALC", 60, "Self", "Self", "0E20"),
        info("Shiny Mix Potion", 30110, "ALC", 60, "Self", "Self", "0E21"),
        info("Shiny Mix Potion", 30110, "ALC", 60, "Self", "Self", "0E22"),
        info("Sour Mix Potion", 30111, "ALC", 60, "Target", "Enemy", "0E23", "0E24"),
        info("Faint Potion", 30112, "ALC", 20, "Self", "Self", "0E25", "0E26"),
        info("Hazy Potion", 30113, "ALC", 27, "Self", "Self", "0E27", "0E28", "0E29"),
        info("Brisk Potion", 30114, "ALC", 20, "Self", "Self", "0E2A"),
    ]
    MAP = {"0230": (310, "spelled otherwise (Shiny Transformative, ours)"), "0232": (311, "spelled otherwise"),
           "0234": (900564, "new"), "0236": (900566, "new"), "0238": (312, "name"), "023A": (313, "name")}

    def setUp(self):
        self.path = os.path.join(tempfile.mkdtemp(), "b.db")
        self.db = made_db(self.path)
        x = self.db.execute
        rec = "INSERT INTO spellpattern VALUES (?, 60, 0, 0, ?, 2, 100, -1809115846, 7, 0, 3, -1, ?, ?)"
        x(rec, (310, F45, "Shiny Transformative", "Ours."))
        x(rec, (311, F45, "Sour Mixture", "Ours."))
        x("INSERT INTO spelleffect VALUES (310, 'Self, Summon Glimmer Pill', 0, 'gm')")
        x("INSERT INTO spelleffect VALUES (311, 'Self, Summon Sour Potion', 0, 'eqoa-data')")
        x("INSERT INTO classspells VALUES (14, 310, 'eqoa-data'), (14, 311, 'eqoa-data')")
        item = ("INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, "
                "attacktype, weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, "
                "unk6, craft, itemname, itemdesc, model, color) VALUES (?, 0, 0, 512, 0, -1, 0, 0, 1, 0, 0, 0, 0, 1, 1, 0, "
                "50, 32767, 1023, 2, 1, 0, 0, ?, ?, 0, -1)")
        x(item, (60010, "Glimmer Pill", "A pill of ours."))
        x(item, (60011, "Sour Potion", "A potion of ours."))
        x("INSERT INTO itemeffect (patternid, line, name, icon, source) VALUES (60010, "
          "'Self, Increase Maximum HP by 50, Increase Hitpoints by 50, 10min', 'Illusion: Troll', 77, 'gm')")
        invisible_of_ours(x)
        self.wb = im.Workbook({"Spells": self.SPELLS, "Effects": self.EFFECTS, "Created Item Info": self.ITEMS,
                               "Created Item Effects": self.ITEM_EFFECTS, "Pets": []})

    def plan(self):
        return im.plan(self.db, self.wb, self.MAP, weres={})

    def test_an_invisibility_of_ours_takes_the_workbooks_time(self):
        p = self.plan()
        upd = {x["patternid"]: x for x in p["made"]["itemeffect_updates"]}
        self.assertEqual((upd[60012]["before"], upd[60012]["set"]),
                         ({"line": "Self, Invis, 1min"}, {"line": "Self, Invis, 10min"}), "the workbook's 600 s")
        self.assertEqual(p["lists"]["an invisibility of ours given the workbook's time: what else its use does, not said"],
                         ["60012 Hazy Potion (the workbook's Hazy Potion): speed"])
        self.assertNotIn(60013, upd, "the control: a speed of ours keeps its own time")

    def test_bodies_the_other_way_round(self):
        self.assertEqual(im.sprite_body("0x11223344"), 0x44332211)
        self.assertEqual(im.sprite_body("435EF663"), 0, "the invisible body: invisibility, no body")
        self.assertEqual(im.sprite_body(""), 0)
        p = self.plan()
        uses = {x["patternid"]: x for x in p["made"]["itemeffects"]}
        faint = uses[910000 + 30112]
        self.assertEqual(faint["line"], "Self, Invis, 5min")
        self.assertNotIn("body", faint, "invisibility its line's, no body")
        sour = uses[60011]
        self.assertEqual((sour["line"], sour["body"]), ("Target, Decrease STR by 10, 24sec", 0x88776655),
                         "a thrown use's body, for its creature")

    def test_a_body_the_disc_lacks_is_listed(self):
        path = os.path.join(tempfile.mkdtemp(), "models.txt")
        with open(path, "w", encoding="utf-8") as f:
            f.write("# the bodies' edges\n44332211 1.000\n")
        self.assertEqual(im.read_bodies(path), {0x44332211})
        p = im.plan(self.db, self.wb, self.MAP, weres={}, bodies=im.read_bodies(path))
        upd = {x["patternid"]: x["set"] for x in p["made"]["itemeffect_updates"]}
        uses = {x["patternid"]: x for x in p["made"]["itemeffects"]}
        self.assertEqual(upd[60010]["body"], 0x44332211, "on the disc: written")
        self.assertNotIn("body", uses[60011], "no CSprite of it: not written")
        self.assertEqual(p["lists"]["a use's body no CSprite on the disc has (not written)"],
                         ["60011 Sour Potion (the workbook's Sour Mix Potion): 0x88776655"])

    def test_a_merged_spells_item_takes_the_workbooks_use(self):
        p = self.plan()
        upd = {x["patternid"]: x for x in p["made"]["itemeffect_updates"]}
        pill = upd[60010]
        self.assertEqual(pill["set"], {"body": 0x44332211, "line": "Self, Increase Hitpoints by 300, Increase STR by 30, "
                                       "Increase Maximum HP by 300, 30min", "icon": im.icon_of("11223344"),
                                       "source": "eqoaemu"})
        self.assertEqual(pill["before"]["line"], "Self, Increase Maximum HP by 50, Increase Hitpoints by 50, 10min")
        self.assertNotIn("name", pill["set"], "its effect's name kept")
        lvl = [x for x in p["made"]["updates"] if x["patternid"] == 60010]
        self.assertEqual([(x["before"], x["set"]) for x in lvl], [({"levelreq": 1}, {"levelreq": 60})],
                         "the workbook's item's level, nothing else of its row")
        e = next(e for e in p["effects"] if e["spellid"] == 310)
        it = [o["item"] for o in json.loads(e["set"]["effects"])["effects"] if o["kind"] == "create_item"][0]
        self.assertEqual((it["name"], it["patternid"], it["sheet_name"]), ("Glimmer Pill", 60010, "Shiny Mix Potion"))
        self.assertEqual(p["folds"], [], "a fresh import: no other item of the workbook's name")
        self.assertNotIn(910000 + 30110, {x["patternid"] for x in p["made"]["items"]}, "no Shiny Potion made")
        # the control: the map's row a new record, the workbook's item is made and ours keeps its use
        q = im.plan(self.db, self.wb, dict(self.MAP, **{"0230": (900560, "new")}), weres={})
        self.assertIn(910000 + 30110, {x["patternid"] for x in q["made"]["items"]})
        self.assertNotIn(60010, {x["patternid"] for x in q["made"]["itemeffect_updates"]})

    def test_the_item_found_by_the_workbooks_name_is_listed_to_fold(self):
        im.apply(self.db, im.plan(self.db, self.wb, dict(self.MAP, **{"0230": (900560, "new")}), weres={}))
        made = self.db.execute("SELECT itemname FROM itempattern WHERE patternid = ?", (910000 + 30110,)).fetchone()
        self.assertEqual(made, ("Shiny Potion",), "the import as it was: the workbook's item made")
        p = self.plan()
        self.assertEqual(p["folds"], [dict(name="Shiny Mix Potion", found=910000 + 30110, line=60010, spellid=310)])
        upd = {x["patternid"] for x in p["made"]["itemeffect_updates"]}
        self.assertIn(60010, upd, "the line's item takes the use all the same")

    def test_a_use_the_import_wrote_is_given_its_columns(self):
        im.apply(self.db, self.plan())
        self.assertEqual(self.db.execute("SELECT body, target_line FROM itemeffect WHERE patternid = 940102").fetchone(),
                         (0, "Target, Decrease Hitpoints by 400"))
        # as a database the import left before the columns: none said
        self.db.execute("UPDATE itemeffect SET target_line = '' WHERE patternid = 940102")
        self.db.execute("UPDATE itemeffect SET body = 0 WHERE patternid = 60011")
        p = self.plan()
        upd = {x["patternid"]: x["set"] for x in p["made"]["itemeffect_updates"]}
        self.assertEqual(upd, {940102: {"target_line": "Target, Decrease Hitpoints by 400"}, 60011: {"body": 0x88776655}})
        # a GM's value since is left, and said
        self.db.execute("UPDATE itemeffect SET target_line = 'Target, Decrease Hitpoints by 5' WHERE patternid = 940102")
        p = self.plan()
        self.assertNotIn(940102, {x["patternid"] for x in p["made"]["itemeffect_updates"]})
        self.assertEqual(p["lists"]["a use the import wrote that a GM changed since: those columns left"],
                         ["940102 Ruin Cocktail (the workbook's Ruin Fire Potion): target_line"])

    def test_columns_added_and_taken_back(self):
        before = {t: sorted(map(repr, self.db.execute(f"SELECT * FROM {t}"))) for (t,) in
                  self.db.execute("SELECT name FROM sqlite_master WHERE type = 'table'").fetchall()}
        cols = im.columns(self.db, "itemeffect")
        im.apply(self.db, self.plan())
        self.assertEqual(im.columns(self.db, "itemeffect"), cols + ["body", "target_line"])
        self.assertIsNone(im.plan(self.db, self.wb, self.MAP, weres={})["made"]["itemeffect_updates"] or None,
                          "a second plan: nothing")
        back, left, _ = im.undo(self.db)
        self.assertEqual(left, 0)
        self.assertEqual(im.columns(self.db, "itemeffect"), cols, "the columns it added gone again")
        after = {t: sorted(map(repr, self.db.execute(f"SELECT * FROM {t}"))) for (t,) in
                 self.db.execute("SELECT name FROM sqlite_master WHERE type = 'table'").fetchall()}
        self.assertEqual(after, before)


# The workbook's errata (made up here: a pet buff's row carrying its "+"
# rank's effect beside its own, a record of ours whose description is cut off)
ERRATA_FX = [eff("0301", "Statistic Change", STR=20, STA=20, DEX=20, Duration=300, Scope="Pet", Target_Type="Friendly"),
             eff("0302", "Statistic Change", STR=40, STA=40, DEX=40, Duration=1800, Scope="Pet", Target_Type="Friendly"),
             eff("0305", "Dmg/Heal", HP1=-90, Resist_Basis="AR")]
ERRATA_ROWS = [spell("0300", "Bone Mastery", CLASS="NEC", Level=23, Scope="Pet", Target_Type="Friendly", Duration=300,
                     ScrollSource="Quest", IconBGDColor="Gray", TYPE="Statistic Change", ArchType="Pet Buff",
                     EffectID1="0301", EffectID2="0302"),
               spell("0304", "Grim Wailing", CLASS="NEC", Level=60, EffectID1="0305", ScrollSource="Quest")]
ERRATA_MAP = {"0300": (im.NEW_BASE + 0x300, "new"), "0304": (122, "name")}
TWO = {"bone mastery": ("Bone Mastery +", (2,))}
DESCS = {"bone mastery +": None, "grim wail": "Our own words, put right."}
BONE = im.NEW_BASE + 0x300


@contextlib.contextmanager
def errata(two=None, descs=None):
    """The import's errata tables as given (none: the import as it was
    before them)."""
    keep = {k: getattr(im, k, None) for k in ("TWO_SPELLS", "DESCRIPTIONS")}
    im.TWO_SPELLS, im.DESCRIPTIONS = two or {}, descs or {}
    try:
        yield
    finally:
        for k, v in keep.items():
            setattr(im, k, v)


def errata_of_ours(x):
    """The records of ours the errata name: the "+" pet buff (the old dump's
    line, a description naming charisma, its class's row) and the record
    whose description is cut off."""
    rec = "INSERT INTO spellpattern VALUES (?, ?, 0, 0, ?, 2, 40, ?, ?, ?, 3, -1, ?, ?)"
    icon = struct.unpack("<i", struct.pack(">I", 0x11223344))[0]
    x(rec, (120, 23, F30, im.FRAMES["Gray"], icon, 3, "Bone Mastery +", "CM: Raises your pet's charisma."))
    x(rec, (122, 60, F30, im.FRAMES["Red"], icon, 1, "Grim Wail", "Level 60 option. This ability uses the power of the de"))
    x("INSERT INTO spelleffect VALUES (120, 'Pet, Increase DEX & Str by 20, 5min', 0, 'eqoa-data necromancer')")
    x("INSERT INTO spelleffect VALUES (122, 'Target, Decrease Hitpoints by 80', 0, 'eqoa-data')")
    x("INSERT INTO classspells VALUES (11, 120, 'dump'), (11, 122, 'eqoa-data')")


class ErrataTest(unittest.TestCase):
    """The workbook's errors put right (the user, 2026-11-01: "yes fix it",
    "change it"): a row carrying a second spell's effects is two rows, its
    own and the second's, the second on the record of ours of its name; a
    record of ours DESCRIPTIONS names takes its description (ours, or made
    from its effects). The controls: without the errata the import is as it
    was; a second spell none of ours is named is listed and makes nothing.
    Every name and figure made up."""

    def setUp(self):
        self.db = sqlite3.connect(os.path.join(tempfile.mkdtemp(), "e.db"), isolation_level=None)
        make_schema(self.db.execute)
        errata_of_ours(self.db.execute)

    def plan(self, two=TWO, descs=DESCS):
        with errata(two, descs):
            wb = im.Workbook({"Spells": ERRATA_ROWS, "Effects": ERRATA_FX, "Created Item Info": [],
                              "Created Item Effects": [], "Pets": []})
            return wb, im.plan(self.db, wb, ERRATA_MAP, weres={})

    @staticmethod
    def of(p, key, sid):
        return [e for e in p[key] if e["spellid"] == sid]

    def test_a_row_of_two_spells_is_two(self):
        wb, p = self.plan()
        made = self.of(p, "effects", BONE)[0]["row"]
        j = json.loads(made["effects"])
        self.assertEqual((j["duration_s"], [(o["id"], o["stat"], o["amount"]) for o in j["effects"]]),
                         (300, [("0301", "str", 20), ("0301", "sta", 20), ("0301", "dex", 20)]), "its own effect alone")
        self.assertEqual(made["line"], "Pet, Increase STR by 20, Increase STA by 20, Increase DEX by 20, 5min")
        self.assertEqual(wb.errata, [("0300", "Bone Mastery", "Bone Mastery +", ["0302"])])
        self.assertEqual(p["errata"], {"first": [BONE], "second": [120], "description": [120, 122]})
        new = self.of(p, "spells", BONE)[0]["row"]
        self.assertEqual(new["spelldesc"], "A buff that increases your pet's STR, STA and DEX.")
        plus = self.of(p, "effects", 120)[0]
        j = json.loads(plus["set"]["effects"])
        self.assertEqual((j["duration_s"], [(o["id"], o["stat"], o["amount"]) for o in j["effects"]]),
                         (1800, [("0302", "str", 40), ("0302", "sta", 40), ("0302", "dex", 40)]),
                         "the second's on ours, its time its effect's")
        self.assertTrue(all("duration_s" not in o for o in j["effects"]))
        self.assertEqual(plus["set"]["line"], "Pet, Increase STR by 40, Increase STA by 40, Increase DEX by 40, 30min")
        self.assertEqual(plus["set"]["source"], "eqoa-data necromancer; effects from EQOAEmu's workbook")
        up = {e["spellid"]: e["set"] for e in p["spells"] if e["action"] == "update"}
        self.assertEqual(up[120]["spelldesc"], "CM: A buff that increases your pet's STR, STA and DEX.",
                         "made from its effects, a mastery's")
        self.assertEqual(up[122], {"spelldesc": "Our own words, put right."}, "ours, and nothing else of it")
        self.assertNotIn("not in the map", p["lists"], "the second row needs no map row")

    def test_the_controls(self):
        wb, p = self.plan(None, None)
        j = json.loads(self.of(p, "effects", BONE)[0]["row"]["effects"])
        self.assertEqual([o["id"] for o in j["effects"]], ["0301"] * 3 + ["0302"] * 3, "as the import was: both")
        self.assertEqual(self.of(p, "effects", 120), [], "and the record of ours untouched")
        self.assertNotIn(120, [e["spellid"] for e in p["spells"]])
        self.assertNotIn("spelldesc", {e["spellid"]: e for e in p["spells"]}.get(122, {}).get("set", {}))
        self.assertEqual(getattr(wb, "errata", []), [])
        self.assertEqual(p.get("errata", {"first": [], "second": [], "description": []}),
                         {"first": [], "second": [], "description": []})

    def test_a_second_spell_none_of_ours_is_named(self):
        # listed, nothing made of it, the first still cut
        self.db.execute("DELETE FROM spellpattern WHERE spellid = 120")
        wb, p = self.plan()
        self.assertEqual(p["lists"]["a workbook erratum's second spell: none of ours, or several, of its name (left)"],
                         ["0300 Bone Mastery +: none"])
        self.assertEqual([e["spellid"] for e in p["spells"] if e["action"] == "insert"], [BONE])
        j = json.loads(self.of(p, "effects", BONE)[0]["row"]["effects"])
        self.assertEqual([o["id"] for o in j["effects"]], ["0301"] * 3)
        # the row put right in the workbook (no effect at the second's place): left as it is
        rows = [dict(ERRATA_ROWS[0], EffectID2=""), ERRATA_ROWS[1]]
        with errata(TWO, DESCS):
            self.assertEqual(im.Workbook({"Spells": rows, "Effects": ERRATA_FX, "Created Item Info": [],
                                          "Created Item Effects": [], "Pets": []}).errata, [])

    def test_the_tables(self):
        self.assertEqual(im.TWO_SPELLS, {"flesh mastery": ("Flesh Mastery +", (2,))})
        self.assertEqual(sorted(im.DESCRIPTIONS), ["agonize death", "flesh mastery +"])
        self.assertIsNone(im.DESCRIPTIONS["flesh mastery +"])
        text = im.DESCRIPTIONS["agonize death"]
        self.assertLessEqual(len(text), 127, "the descriptions' 127 (desc_of's)")
        self.assertIn("undead foe", text)
        self.assertIn("24 seconds", text)
        self.assertNotRegex(text.lower(), r"\bproc\b", "a word the line's reader takes")


if __name__ == "__main__":
    unittest.main()
