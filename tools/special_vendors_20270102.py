#!/usr/bin/env python3
"""The rest of question 850, option B, on Slagbreath (the owner, 2027-01-02: "lets add the missing vendors and pull
55/60 from city shops").

jib's work item 4247 (06:49 UTC the same day) had already put the paladins', monks' and shamans' vendors at their
places, made Bal Stalker the rogues', moved Winged Doom, Form of the Predator and Tunare's Blessing to Druid
Elafamae and taken every 55/60 scroll off the city shops. This adds what was left:

    Wizard Ismere      Highpass, up the ramp from Banker Hallspaw, inside the round tower (the wizards' second shop,
                       as QuestMasters' "Buying 55 Spells" gives it; Keeper Danyrin in Kelinar is the other)
    Sage Within        South Barren Coast, the druid circle's hill (the druids' port to this coast, which Sage
                       Wythin also sells)

(Ismere is our name: the page gives none.) It puts at the special vendors the scrolls no one sold (Freezing Nova,
Lightning Nova, Phoenix Glory for wizards; Nature's Mantle for druids; Destructive Dirge for bards; Toxic Infusion
for alchemists) and adds Electrified Blade to the Plane of Disease bosses' "pod spells" table.

Refused unless the vendors and scrolls are as surveyed and none of those scrolls is sold yet. Report only by
default; --apply in one transaction, a gm_audit line a row, each row logged in vendors55_20270102_log; --undo takes
every row away again.

WHEN IT TAKES EFFECT: a shop's stock and prices are read at each window; the new vendors stand after a server start.

    tools/special_vendors_20270102.py --db eqoa.db [--apply | --undo]
"""
import argparse
import datetime
import json
import sqlite3
import sys

LOG = "vendors55_20270102_log"
DETAIL = "question 850B, what 4247 left: tools/special_vendors_20270102.py"
WHO, VIA = "claude", "tool"

# the row every new vendor's other columns are copied from (a merchant placed the same way)
TEMPLATE = (9292490, "Merchant Elarin")

# patternid: name, for every scroll this sells or puts in the drop table
NAMES = {
    8660: "Thunderbolt", 8661: "Sunstrike", 8662: "Supernova", 8665: "Pillar of Flame", 8681: "Stupefy",
    8687: "Odus Gate", 700043: "Circle of Barren Coast", 700045: "Phoenix Glory", 700046: "Toxic Infusion",
    700081: "Arch Familiar", 700087: "Destructive Dirge", 700088: "Electrified Blade", 700093: "Freezing Nova",
    700101: "Lightning Nova", 700106: "Nature's Mantle", 901743: "Odus Escape", 901759: "Focus",
}

# what the special vendors already there are given: the scrolls no one sold
ADD = {
    112945: ("Keeper Danyrin", (700045, 700093, 700101)),
    115142: ("Druid Elafamae", (700106,)),
    799: ("Bard Egrain", (700087,)),
    106254: ("Alchemist Fromel", (700046,)),
}

# Keeper Danyrin's list, what Ismere sells too
WIZARD = (901743, 8687, 8665, 8681, 8660, 700045, 700081, 901759, 8661, 8662, 700093, 700101)

# the new vendors: where, how they look, what they sell, what their window says
NEW = [
    {"name": "Wizard Ismere", "world": 0, "pos": (16893.0, 201.77, 15315.0), "facing": 103, "level": 55,
     "look": {"modelid": 1327119550, "size": 1.0, "torso": 0, "forearm": 0, "gloves": 0, "legs": 0, "feet": 0, "head": 0,
              "hair_color": 3, "hair_length": 2, "hair_style": 1, "face": 1, "robe_style": "0", "race": "8"},
     "sells": WIZARD,
     "says": "High up and out of the way, as I like it. Looking for something with some force to it?"},
    {"name": "Sage Within", "world": 2, "pos": (10920.0, 112.22, 9808.0), "facing": 151, "level": 60,
     "look": {"modelid": 1893243078, "size": 1.0, "torso": 0, "forearm": 0, "gloves": 0, "legs": 0, "feet": 0, "head": 0,
              "hair_color": 4, "hair_length": 3, "hair_style": 2, "face": 1, "robe_style": "0", "race": "0"},
     "sells": (700043,),
     "says": "The sea wind carries you here. I can teach you the road to this shore."},
]

# a price of one merchant's own (merchantprice): Sage Wythin's for the same port
PRICES = [("sage within", 700043, 13000, "gm", "as Sage Wythin's (QuestMasters: Sage Within sells the port for 15k, 'i believe')")]

# the Plane of Disease spell table's new row
LOOT = ("pod spells", 700088, 1, 1, 100, "owner-850B")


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


def row_dict(db, tbl, where, args):
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where}", args)
    r = cur.fetchone()
    return None if r is None else dict(zip([c[0] for c in cur.description], r))


def logged(db, tbl, key):
    after = row_dict(db, tbl, " AND ".join(f"{k} = ?" for k in key), list(key.values()))
    db.execute(f"INSERT INTO {LOG} (tbl, rowkey, after) VALUES (?, ?, ?)", (tbl, go_json(key), go_json(after)))
    audit(db, "insert", tbl, key, None, after, DETAIL)


def insert(db, tbl, row):
    return db.execute(f"INSERT INTO {tbl} ({', '.join(row)}) VALUES ({', '.join('?' for _ in row)})", list(row.values())).lastrowid


def scroll(db, npc, pattern, listnumber):
    logged(db, "npcitem", {"itemid": insert(db, "npcitem", {"npcid": npc, "stackleft": 1, "remainHP": 0, "remaincharge": 0,
                                                            "patternid": pattern, "equiploc": -1, "location": 1,
                                                            "listnumber": listnumber})})


def sellers(db, pattern):
    return [r[0] for r in db.execute("SELECT n.npc_name FROM npcitem i JOIN npcs n ON n.npc_id = i.npcid "
                                     "WHERE i.patternid = ? AND n.npc_type & 1", (pattern,))]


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
    new = [p for _, pids in ADD.values() for p in pids]
    for nid, (name, pids) in ADD.items():
        named(nid, name)
    for pid in new + [LOOT[1]]:
        if sellers(db, pid):
            refused.append(f"{NAMES[pid]} is sold already, by {', '.join(sellers(db, pid))}")
    for pid in WIZARD:
        if pid not in new and "Keeper Danyrin" not in sellers(db, pid):
            refused.append(f"Keeper Danyrin does not sell {NAMES[pid]}")
    for v in NEW:
        if db.execute("SELECT 1 FROM npcs WHERE npc_name = ?", (v["name"],)).fetchone():
            refused.append(f"{v['name']} is there already")
    if db.execute("SELECT 1 FROM loottables WHERE tablename = ? AND patternid = ?", (LOOT[0], LOOT[1])).fetchone():
        refused.append(f"{LOOT[0]} holds Electrified Blade already")
    if not db.execute("SELECT 1 FROM loottables WHERE tablename = ? LIMIT 1", (LOOT[0],)).fetchone():
        refused.append(f"no loot table {LOOT[0]!r}")
    return refused


def apply(db):
    db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY AUTOINCREMENT, tbl TEXT, rowkey TEXT, after TEXT)")
    template = row_dict(db, "npcs", "id = ?", (TEMPLATE[0],))
    del template["id"]
    for v in NEW:
        row = dict(template)
        row.update(v["look"])
        x, y, z = v["pos"]
        row.update(npc_name=v["name"], zone=0, x_coord=x, y_coord=y, z_coord=z, facing=v["facing"], world=v["world"],
                   npc_level=v["level"], npc_type=129, npc_id=0, primary_weapon=0, secondary_weapon=0, shield=0)
        nid = insert(db, "npcs", row)
        db.execute("UPDATE npcs SET npc_id = id WHERE id = ?", (nid,))  # as the other placed merchants
        logged(db, "npcs", {"id": nid})
        for i, pid in enumerate(v["sells"]):
            scroll(db, nid, pid, i)
        logged(db, "npcdialog", {"id": insert(db, "npcdialog", {"name": v["name"], "line": v["says"], "use": "shop", "source": "gm"})})
    for nid, (_, pids) in ADD.items():
        last = db.execute("SELECT COALESCE(MAX(listnumber), -1) FROM npcitem WHERE npcid = ?", (nid,)).fetchone()[0]
        for i, pid in enumerate(pids):
            scroll(db, nid, pid, last + 1 + i)
    for merchant, pid, price, source, note in PRICES:
        if db.execute("SELECT 1 FROM merchantprice WHERE merchant = ? AND patternid = ?", (merchant, pid)).fetchone():
            raise SystemExit(f"REFUSED: {merchant} has a price for {pid} already")
        insert(db, "merchantprice", {"merchant": merchant, "patternid": pid, "price": price, "source": source, "note": note})
        logged(db, "merchantprice", {"merchant": merchant, "patternid": pid})
    tablename, pid, weight, lo, hi, source = LOOT
    logged(db, "loottables", {"id": insert(db, "loottables", {"tablename": tablename, "patternid": pid, "weight": weight,
                                                              "minlevel": lo, "maxlevel": hi, "source": source})})


# what must still hold of a row for undo to take it: a GM may have moved or dressed a vendor since
SAME = {"npcs": ("npc_name",), "npcitem": ("npcid", "patternid"), "npcdialog": ("name",),
        "merchantprice": ("patternid",), "loottables": ("patternid",)}


def undo(db):
    rows = db.execute(f"SELECT tbl, rowkey, after FROM {LOG} ORDER BY seq DESC").fetchall()
    for tbl, key, after in rows:
        key, after = json.loads(key), json.loads(after)
        where = " AND ".join(f"{k} = ?" for k in key)
        now = row_dict(db, tbl, where, list(key.values()))
        if now is None or any(now[c] != after[c] for c in SAME[tbl]):
            raise SystemExit(f"REFUSED: {tbl} {key} is gone or changed since")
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
            print(f"took away {n} rows")
            return 0
        if done:
            db.execute("ROLLBACK")
            print("done already (--undo takes it away)")
            return 0
        refused = plan(db)
        for r in refused:
            print("REFUSED:", r)
        if refused:
            db.execute("ROLLBACK")
            return 1
        print(f"vendors {', '.join(v['name'] for v in NEW)}; {sum(len(p) for _, p in ADD.values())} unsold scrolls to "
              f"{len(ADD)} special vendors; Electrified Blade to {LOOT[0]!r}")
        if not a.apply:
            db.execute("ROLLBACK")
            print("report only (--apply to write)")
            return 0
        apply(db)
        n = db.execute(f"SELECT COUNT(*) FROM {LOG}").fetchone()[0]
        db.execute("COMMIT")
        print(f"applied: {n} rows logged in {LOG}")
        return 0
    except BaseException:
        if db.in_transaction:
            db.execute("ROLLBACK")
        raise


if __name__ == "__main__":
    sys.exit(main())
