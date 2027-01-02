#!/usr/bin/env python3
"""The 55 and 60 spell scrolls at their special places on Slagbreath (jib's board, question 850, option B; the owner,
2027-01-02: "lets add the missing vendors and pull 55/60 from city shops").

The live game sold each class's 55 and 60 spells in one out-of-the-way place (QuestMasters, "Buying 55 Spells", by Singz,
2006; the EQOA wiki's page of that name, 2010). Six classes already had their vendor there. This adds the six that were
missing, at the places those pages give:

    Paladin Zararene   Marr's Fist, the Temple of Light: "turn right down ramp turn right take first door way to right
                       and NPC is in room on left" (the library Paladin Freeland stands in)
    Rogue Vessik       a guard tower of Muniel's Tea Garden (the north-east one)
    Shaman Matilda     Spirit Talkers Wood (the shore of the portal's lake)
    Monk Tolvar        the Endless Tower, inside, with the Sandstalkers' level 43 quests
    Wizard Ismere      Highpass, up the ramp from the banker, inside the round tower
    Sage Within        South Barren Coast, the druid circle's hill (the druids' port to this coast)

(Vessik, Tolvar and Ismere are our names: the pages give none.) It also puts at the special places the scrolls no one
sold (Freezing Nova, Lightning Nova, Phoenix Glory for wizards; Nature's Mantle for druids; Destructive Dirge for
bards; Toxic Infusion for alchemists), moves Winged Doom, Form of the Predator and Tunare's Blessing to Druid
Elafamae, adds Electrified Blade to the Plane of Disease bosses' "pod spells" table, and takes those spells out of the
27 city shops that sold them (their other stock stays).

Refused unless every vendor, shop and scroll is as surveyed on 2027-01-02. Report only by default; --apply in one
transaction, a gm_audit line a row, each row logged in vendors55_20270102_log; --undo puts every row back.

WHEN IT TAKES EFFECT: a shop's stock and prices are read at each window; the new vendors stand after a server start.

    tools/special_vendors_20270102.py --db eqoa.db [--apply | --undo]
"""
import argparse
import datetime
import json
import sqlite3
import sys

LOG = "vendors55_20270102_log"
DETAIL = "question 850B: 55/60 spells at their special places: tools/special_vendors_20270102.py"
WHO, VIA = "claude", "tool"

# the row every new vendor's other columns are copied from (a merchant placed the same way)
TEMPLATE = (9292490, "Merchant Elarin")

# patternid: name, for every scroll this moves, adds or puts in the drop table
NAMES = {
    8660: "Thunderbolt", 8661: "Sunstrike", 8662: "Supernova", 8665: "Pillar of Flame", 8681: "Stupefy",
    8687: "Odus Gate", 8701: "Critical Attack", 8704: "Goad", 8757: "Call to Victory", 8764: "Diligence",
    8778: "Celestial Healing", 8785: "Vital Antidote", 8791: "Vital Curative", 8802: "Acumen", 8826: "Primal Spirit",
    8841: "Howling Spirits", 8849: "Toxic Bolt", 8856: "Form of the Great Bear", 700043: "Circle of Barren Coast",
    700045: "Phoenix Glory", 700046: "Toxic Infusion", 700049: "Avenge", 700051: "Bladecoat",
    700054: "Draw Strength", 700055: "Fiery Punch", 700057: "Harmony", 700058: "Heist", 700061: "Kinetic Mixture",
    700063: "Major Infusion", 700065: "Noxious Blade", 700066: "Poison Arrow", 700067: "Prodigious Thought",
    700068: "Spikeshield", 700073: "Torture Death", 700074: "Tumult", 700075: "Vital Purity", 700076: "Wasting Mist",
    700077: "Winged Doom", 700079: "Alchemical Hold", 700080: "Anthem of Conquest", 700081: "Arch Familiar",
    700084: "Cunning Intent", 700085: "Deathstrike", 700087: "Destructive Dirge", 700088: "Electrified Blade",
    700090: "Enshrouding Darkness", 700091: "Exonerating Ward", 700092: "Form of the Predator",
    700093: "Freezing Nova", 700099: "Infectious Spray", 700100: "Justice", 700101: "Lightning Nova",
    700103: "Mark of Sorrow", 700105: "Murderous Backstab", 700106: "Nature's Mantle", 700107: "Order",
    700108: "Predacious Instinct", 700109: "Resonant Blades", 700110: "Righteous Vengeance", 700111: "Roaring Dragon",
    700112: "Scoriae", 700114: "Septic Mixture", 700115: "Shimmering Blades", 700118: "Striking Couatl",
    700122: "Tunare's Blessing", 700123: "Wiles", 700124: "Zealous Defender", 901743: "Odus Escape", 901759: "Focus",
}

WIZARD = (901743, 8687, 8665, 8681, 8660, 700045, 700081, 901759, 8661, 8662, 700093, 700101)

# the new vendors: row and npc id, where, how they look, what they sell, what their window says
NEW = [
    {"id": 9292540, "name": "Paladin Zararene", "world": 0, "pos": (23142.8, 71.0, 15695.0), "facing": 64, "level": 55,
     "look": {"modelid": 223572789, "size": 1.0, "torso": 4, "forearm": 4, "gloves": 4, "legs": 4, "feet": 4, "head": 0,
              "hair_color": 1, "hair_length": 0, "hair_style": 2, "face": 2, "robe_style": "255", "race": "0"},
     "sells": (700124, 8704, 700091, 700110),
     "says": "Marr's light upon you. The Temple keeps its highest prayers for those who have earned them."},
    {"id": 9292541, "name": "Rogue Vessik", "world": 0, "pos": (23506.5, 63.05, 19609.5), "facing": 192, "level": 55,
     "look": {"modelid": 2128125354, "size": 1.0, "torso": 2, "forearm": 2, "gloves": 2, "legs": 2, "feet": 2, "head": 0,
              "hair_color": 0, "hair_length": 1, "hair_style": 1, "face": 2, "robe_style": "255", "race": "2"},
     "sells": (700058, 700065, 700105, 700123),
     "says": "Keep your voice down. What I sell, you will not find in any city shop."},
    {"id": 9292542, "name": "Shaman Matilda", "world": 0, "pos": (10775.0, 54.12, 10840.0), "facing": 41, "level": 55,
     "look": {"modelid": 3293238550, "size": 1.0, "torso": 2, "forearm": 2, "gloves": 2, "legs": 2, "feet": 2, "head": 0,
              "hair_color": 1, "hair_length": 2, "hair_style": 1, "face": 1, "robe_style": "255", "race": "6"},
     "sells": (8802, 8841, 8785, 8791, 8778, 8856, 8826, 8849),
     "says": "The spirits are restless in these woods. Tell me what you would ask of them."},
    {"id": 9292543, "name": "Monk Tolvar", "world": 0, "pos": (21023.0, 157.97, 22943.0), "facing": 11, "level": 55,
     "look": {"modelid": 1893243078, "size": 1.0, "torso": 0, "forearm": 0, "gloves": 0, "legs": 0, "feet": 0, "head": 0,
              "hair_color": 2, "hair_length": 0, "hair_style": 0, "face": 3, "robe_style": "255", "race": "0"},
     "sells": (700055, 700075, 700111, 700118),
     "says": "The tower teaches patience. These scrolls teach the rest."},
    {"id": 9292544, "name": "Wizard Ismere", "world": 0, "pos": (16893.0, 201.77, 15315.0), "facing": 103, "level": 55,
     "look": {"modelid": 1327119550, "size": 1.0, "torso": 0, "forearm": 0, "gloves": 0, "legs": 0, "feet": 0, "head": 0,
              "hair_color": 3, "hair_length": 2, "hair_style": 1, "face": 1, "robe_style": "0", "race": "8"},
     "sells": WIZARD,
     "says": "High up and out of the way, as I like it. Looking for something with some force to it?"},
    {"id": 9292545, "name": "Sage Within", "world": 2, "pos": (10920.0, 112.22, 9808.0), "facing": 151, "level": 60,
     "look": {"modelid": 1893243078, "size": 1.0, "torso": 0, "forearm": 0, "gloves": 0, "legs": 0, "feet": 0, "head": 0,
              "hair_color": 4, "hair_length": 3, "hair_style": 2, "face": 1, "robe_style": "0", "race": "0"},
     "sells": (700043,),
     "says": "The sea wind carries you here. I can teach you the road to this shore."},
]

# what the special vendors already there are given
ADD = {
    112945: ("Keeper Danyrin", (700045, 700093, 700101)),
    115142: ("Druid Elafamae", (700077, 700092, 700122, 700106)),
    799: ("Bard Egrain", (700087,)),
    106254: ("Alchemist Fromel", (700046,)),
}

# the other special vendors that keep their stock, and the druids' and wizards' port seller
KEEP = {919: "Brother Danren", 104162: "Enchanter Driasa", 9292490: "Merchant Elarin", 105177: "Necromancer Jex",
        9292530: "Ranger Fennick", 101483: "Shadowknight Tersh", 120829: "Warrior Bruden", 123395: "Sage Wythin"}

# the city shops' rows that go: every 55/60 scroll they sold
CITY = {
    406: ("Chemist Carla", (700061, 700063, 700067, 700076, 700079, 700084, 700099, 700114)),
    105772: ("Merchant Acquine", (8778, 700068, 700077, 700092, 700112, 700122)),
    106168: ("Merchant Axelgard", (8701, 8757, 8764)),
    106280: ("Merchant Barx", (8701, 8757, 8764)),
    105748: ("Merchant Bodhi", (700055, 700075, 700111, 700118)),
    106181: ("Merchant Brezzler", (8778,)),
    563: ("Merchant Cordon", (700057, 700074, 700080, 700109)),
    102305: ("Merchant Diziria", (8778,)),
    106472: ("Merchant Ezzlebip", (8778, 8785, 8791, 700049, 700073, 700100, 700103, 700107)),
    105836: ("Merchant Gable", (8704, 700091, 700110, 700124)),
    105661: ("Merchant Gayle", (8778, 700068, 700077, 700092, 700112, 700122)),
    1909: ("Merchant Gulum", (8701, 8757, 8764)),
    1910: ("Merchant Gulun", (8701, 8757, 8764)),
    104101: ("Merchant Jimbra", (8778, 700068, 700077, 700092, 700112, 700122)),
    105725: ("Merchant Jorule", (8701, 8757, 8764)),
    105672: ("Merchant Laurel", (700051, 700066, 700108, 700115)),
    106020: ("Merchant Marith", (8778,)),
    103276: ("Merchant McAllistar", (8701, 8757, 8764)),
    113696: ("Merchant McDougal", (8778, 8785, 8791, 8802, 8826, 8841, 8849, 8856)),
    589: ("Merchant Morian", (700058, 700065, 700105, 700123)),
    1924: ("Merchant Planck", (8701, 8757, 8764)),
    106427: ("Merchant Riddal", (8701, 8757, 8764)),
    106438: ("Merchant Sandmill", (8778,)),
    599: ("Merchant Scurver", (700054, 700085, 700090)),
    101694: ("Merchant Terk", (8701, 8704, 8757, 8764)),
    106308: ("Merchant Wenda", (8778, 8785, 8791, 8802, 8826, 8841, 8849, 8856)),
    1935: ("Merchant Yornman", (8778,)),
}

# a price of one merchant's own (merchantprice): Sage Wythin's for the same port
PRICES = [("sage within", 700043, 13000, "gm", "as Sage Wythin's (QuestMasters: Sage Within sells the port for 15k, 'i believe')")]

LOOT = ("pod spells", 700088, 1, 1, 100, "owner-850B")

NPCITEM = ("itemid", "npcid", "stackleft", "remainHP", "remaincharge", "patternid", "equiploc", "location", "listnumber")


def table(db, name):
    return db.execute("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?", (name,)).fetchone() is not None


def go_json(m):
    if m is None:
        return "null"
    s = json.dumps(m, sort_keys=True, separators=(",", ":"), ensure_ascii=False, default=str)
    return s.replace("<", "\\u003c").replace(">", "\\u003e").replace("&", "\\u0026")


def audit(db, action, tbl, key, before, after, detail):
    if not table(db, "gm_audit"):
        return
    acct = db.execute("SELECT accountid FROM accountinfo WHERE username = ?", (WHO,)).fetchone() if table(db, "accountinfo") else None
    at = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?)",
               (at, acct[0] if acct else 0, WHO, VIA, action, tbl, go_json(key), go_json(before), go_json(after), detail))


def log_row(db, tbl, key, before, after, detail):
    db.execute(f"INSERT INTO {LOG} (tbl, rowkey, before, after) VALUES (?, ?, ?, ?)",
               (tbl, go_json(key), go_json(before), go_json(after)))
    action = "insert" if before is None else "delete" if after is None else "update"
    audit(db, action, tbl, key, before, after, detail)


def row_dict(db, tbl, where, args):
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where}", args)
    r = cur.fetchone()
    return None if r is None else dict(zip([c[0] for c in cur.description], r))


def insert(db, tbl, row, keycol):
    cur = db.execute(f"INSERT INTO {tbl} ({', '.join(row)}) VALUES ({', '.join('?' for _ in row)})", list(row.values()))
    key = {keycol: row.get(keycol, cur.lastrowid)}
    log_row(db, tbl, key, None, row_dict(db, tbl, f"{keycol} = ?", (key[keycol],)), DETAIL)


def scroll(npc, pattern, listnumber):
    return {"npcid": npc, "stackleft": 1, "remainHP": 0, "remaincharge": 0, "patternid": pattern, "equiploc": -1,
            "location": 1, "listnumber": listnumber}


def plan(db):
    refused = []

    def named(nid, name):
        r = db.execute("SELECT npc_name, npc_type FROM npcs WHERE id = ?", (nid,)).fetchone()
        if r is None or r[0] != name or not r[1] & 1:
            refused.append(f"npcs {nid} is {r!r}, not the merchant {name!r}")

    for pid, name in NAMES.items():
        r = db.execute("SELECT itemname, equipslot FROM itempattern WHERE patternid = ?", (pid,)).fetchone()
        if r is None or r[0] != name or r[1] != -1:
            refused.append(f"pattern {pid} is {r!r}, not the scroll {name!r}")
    named(*TEMPLATE)
    for nid, name in KEEP.items():
        named(nid, name)
    for nid, (name, pids) in ADD.items():
        named(nid, name)
        for pid in pids:
            if db.execute("SELECT 1 FROM npcitem WHERE npcid = ? AND patternid = ?", (nid, pid)).fetchone():
                refused.append(f"{name} already sells {NAMES[pid]}")
    for v in NEW:
        if db.execute("SELECT 1 FROM npcs WHERE id = ? OR npc_id = ? OR npc_name = ?", (v["id"], v["id"], v["name"])).fetchone():
            refused.append(f"{v['name']} (or row {v['id']}) is there already")
        if db.execute("SELECT 1 FROM npcitem WHERE npcid = ?", (v["id"],)).fetchone():
            refused.append(f"npcitem has rows for {v['id']} already")
    moved = {pid for _, pids in CITY.values() for pid in pids}
    for nid, (name, pids) in CITY.items():
        named(nid, name)
        have = sorted(r[0] for r in db.execute(
            f"SELECT patternid FROM npcitem WHERE npcid = ? AND patternid IN ({','.join('?' * len(moved))})",
            [nid, *moved]))
        if have != sorted(pids):
            refused.append(f"{name}'s 55/60 stock is {have}, not {sorted(pids)}")
    special = set(ADD) | set(KEEP)
    extra = db.execute(
        f"SELECT DISTINCT n.id, n.npc_name, i.patternid FROM npcitem i JOIN npcs n ON n.npc_id = i.npcid "
        f"WHERE n.npc_type & 1 AND i.patternid IN ({','.join('?' * len(moved))})", list(moved)).fetchall()
    for nid, name, pid in extra:
        if nid not in CITY and nid not in special:
            refused.append(f"{name} (row {nid}) sells {NAMES[pid]} too: not in the survey")
    if db.execute("SELECT 1 FROM loottables WHERE tablename = ? AND patternid = ?", (LOOT[0], LOOT[1])).fetchone():
        refused.append(f"{LOOT[0]} holds Electrified Blade already")
    if not db.execute("SELECT 1 FROM loottables WHERE tablename = ? LIMIT 1", (LOOT[0],)).fetchone():
        refused.append(f"no loot table {LOOT[0]!r}")
    return refused


def apply(db):
    db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY AUTOINCREMENT, tbl TEXT, rowkey TEXT, before TEXT, after TEXT)")
    template = row_dict(db, "npcs", "id = ?", (TEMPLATE[0],))
    for v in NEW:
        row = dict(template)
        row.update(v["look"])
        x, y, z = v["pos"]
        row.update(id=v["id"], npc_id=v["id"], npc_name=v["name"], zone=0, x_coord=x, y_coord=y, z_coord=z,
                   facing=v["facing"], world=v["world"], npc_level=v["level"], npc_type=129,
                   primary_weapon=0, secondary_weapon=0, shield=0)
        insert(db, "npcs", row, "id")
        for i, pid in enumerate(v["sells"]):
            insert(db, "npcitem", scroll(v["id"], pid, i), "itemid")
        insert(db, "npcdialog", {"name": v["name"], "line": v["says"], "use": "shop", "source": "gm"}, "id")
    for nid, (_, pids) in ADD.items():
        last = db.execute("SELECT COALESCE(MAX(listnumber), -1) FROM npcitem WHERE npcid = ?", (nid,)).fetchone()[0]
        for i, pid in enumerate(pids):
            insert(db, "npcitem", scroll(nid, pid, last + 1 + i), "itemid")
    for merchant, pid, price, source, note in PRICES:
        row = {"merchant": merchant, "patternid": pid, "price": price, "source": source, "note": note}
        if db.execute("SELECT 1 FROM merchantprice WHERE merchant = ? AND patternid = ?", (merchant, pid)).fetchone():
            raise SystemExit(f"REFUSED: {merchant} has a price for {pid} already")
        db.execute("INSERT INTO merchantprice (merchant, patternid, price, source, note) VALUES (?, ?, ?, ?, ?)", list(row.values()))
        log_row(db, "merchantprice", {"merchant": merchant, "patternid": pid}, None, row, DETAIL)
    tablename, pid, weight, lo, hi, source = LOOT
    insert(db, "loottables", {"tablename": tablename, "patternid": pid, "weight": weight, "minlevel": lo,
                              "maxlevel": hi, "source": source}, "id")
    gone = 0
    for nid, (_, pids) in CITY.items():
        for pid in pids:
            for (itemid,) in db.execute("SELECT itemid FROM npcitem WHERE npcid = ? AND patternid = ?", (nid, pid)).fetchall():
                before = row_dict(db, "npcitem", "itemid = ?", (itemid,))
                db.execute("DELETE FROM npcitem WHERE itemid = ?", (itemid,))
                log_row(db, "npcitem", {"itemid": itemid}, before, None, DETAIL)
                gone += 1
    return gone


def undo(db):
    rows = db.execute(f"SELECT tbl, rowkey, before, after FROM {LOG} ORDER BY seq DESC").fetchall()
    for tbl, key, before, after in rows:
        key, before, after = json.loads(key), json.loads(before), json.loads(after)
        where = " AND ".join(f"{k} = ?" for k in key)
        now = row_dict(db, tbl, where, list(key.values()))
        if after is None:  # a row this deleted: put it back with its id
            if now is not None:
                raise SystemExit(f"REFUSED: {tbl} {key} is taken again")
            db.execute(f"INSERT INTO {tbl} ({', '.join(before)}) VALUES ({', '.join('?' for _ in before)})", list(before.values()))
            audit(db, "insert", tbl, key, None, before, "undo: " + DETAIL)
            continue
        if now is None:
            raise SystemExit(f"REFUSED: {tbl} {key} is gone")
        # a GM may have moved or dressed a vendor since: only who it is must hold
        same = ("npc_name", "npc_id") if tbl == "npcs" else ("npcid", "patternid") if tbl == "npcitem" else \
            ("patternid",) if tbl in ("loottables", "merchantprice") else ("name",)
        if any(now[c] != after[c] for c in same):
            raise SystemExit(f"REFUSED: {tbl} {key} changed since")
        db.execute(f"DELETE FROM {tbl} WHERE {where}", list(key.values()))
        audit(db, "delete", tbl, key, now, None, "undo: " + DETAIL)
    db.execute(f"DROP TABLE {LOG}")
    return len(rows)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, isolation_level=None, timeout=20)
    # the report only reads, beside a running server; a write takes the database's lock at once
    db.execute("BEGIN IMMEDIATE" if a.apply or a.undo else "BEGIN")
    try:
        done = table(db, LOG)
        if a.undo:
            if not done:
                db.execute("ROLLBACK")
                print("nothing to undo")
                return 0
            n = undo(db)
            db.execute("COMMIT")
            print(f"put back {n} rows")
            return 0
        if done:
            db.execute("ROLLBACK")
            print("done already (--undo puts it back)")
            return 0
        refused = plan(db)
        for r in refused:
            print("REFUSED:", r)
        if refused:
            db.execute("ROLLBACK")
            return 1
        city = sum(len(p) for _, p in CITY.values())
        print(f"{len(NEW)} vendors added ({', '.join(v['name'] for v in NEW)}); "
              f"{sum(len(p) for _, p in ADD.values())} scrolls added to {len(ADD)} special vendors; "
              f"Electrified Blade to {LOOT[0]!r}; {city} rows out of {len(CITY)} city shops")
        if not a.apply:
            db.execute("ROLLBACK")
            print("report only (--apply to write)")
            return 0
        gone = apply(db)
        if gone != city:
            raise SystemExit(f"REFUSED: {gone} city rows to delete, not {city}")
        db.execute("COMMIT")
        n = sqlite3.connect(a.db).execute(f"SELECT COUNT(*) FROM {LOG}").fetchone()[0]
        print(f"applied: {n} rows logged in {LOG}")
        return 0
    except BaseException:
        if db.in_transaction:
            db.execute("ROLLBACK")
        raise


if __name__ == "__main__":
    sys.exit(main())
