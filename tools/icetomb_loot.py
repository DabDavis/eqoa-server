"""Stage the Named King's permanent equipment in an offline Heirloom database."""

import argparse
import datetime as dt
import json
from pathlib import Path
import sqlite3

from ascend_boss_loot import FIRST_ID, LAST_ID, SCALED, copy_columns

SOURCE = "icetomb_regalia"
SPEC = Path(__file__).with_suffix(".json")
RARES = SPEC.with_name("icetomb_rares.json")
KEYS = {"itempattern": ("patternid",), "itemascended": ("patternid",), "itemaura": ("patternid",),
        "itemspeed": ("patternid",),
        "loottables": ("id",), "npcloot": ("npc_name", "tablename"), "icetomb_infusion": ("input",)}


def signed(model):
    value = int(model, 16)
    return value - 2**32 if value >= 2**31 else value


def audit_writer(db, actor, tool):
    username = None
    if actor is not None:
        gm = db.execute("SELECT username FROM accountinfo WHERE accountid=? AND acctlevel>0", (actor,)).fetchone()
        if not gm:
            raise ValueError("apply needs the operator's GM account")
        username = gm[0]
    made = dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    changes = []

    def record(name, row):
        data = dict(row)
        key = {column: data[column] for column in KEYS[name]}
        audit = None
        if actor is not None:
            audit = db.execute("""INSERT INTO gm_audit
                (at,accountid,username,via,ip,action,tbl,rowkey,before,after,detail)
                VALUES (?,?,?,'tool','','insert',?,?,NULL,?,?)""",
                (made, actor, username, name, json.dumps(key), json.dumps(data, sort_keys=True),
                 f"[basis:owner Icetomb Heirloom] tools/{tool}")).lastrowid
        changes.append({"table": name, "row": data, "audit": audit})
        return data

    def insert(name, values):
        fields = ",".join('"' + k + '"' for k in values)
        marks = ",".join("?" for _ in values)
        return record(name, db.execute(
            f"INSERT INTO {name} ({fields}) VALUES ({marks}) RETURNING *", tuple(values.values())).fetchone())

    return made, changes, record, insert


def prepare(db, recipe, actor=None):
    """The caller owns an immediate transaction. Return the exact rows staged."""
    if not db.in_transaction:
        raise ValueError("an explicit transaction is required")
    binding, table = recipe["binding"], recipe["table"]
    orb = recipe["orb"]
    models = [signed(item[k]) for item in recipe["items"] if "armor" not in item
              for k in ("model", "rusty", "uncharged")]
    if (len(recipe["items"]) != 6 or binding != "icetomb: the named king"
            or recipe["costs"] != [2, 6] or recipe["rolls"] != 2 or orb["rolls"] != 4
            or len(set(models)) != len(models)):
        raise ValueError("invalid Icetomb raid set")
    tables = table, orb["table"]
    if db.execute("SELECT 1 FROM npcloot WHERE npc_name=? OR tablename IN (?,?)", (binding, *tables)).fetchone() or \
            db.execute("SELECT 1 FROM loottables WHERE tablename IN (?,?)", tables).fetchone():
        raise ValueError("loot binding or table already exists")
    db.execute("""CREATE TABLE icetomb_infusion (
        input INTEGER PRIMARY KEY REFERENCES itempattern(patternid),
        output INTEGER UNIQUE NOT NULL REFERENCES itempattern(patternid),
        orb INTEGER NOT NULL REFERENCES itempattern(patternid),
        cost INTEGER NOT NULL CHECK(cost IN (2,6)),
        CHECK(input<>output AND orb<>input AND orb<>output))""")
    relic = db.execute("SELECT patternid,model FROM itempattern WHERE itemname='Icetomb Relic Sword'").fetchall()
    if len(relic) != 1 or relic[0]["model"] != signed("0xE7FA3481"):
        raise ValueError("expected the existing Heirloom encounter sword")
    made, changes, record, insert = audit_writer(db, actor, "icetomb_loot.py")

    orb_donor = db.execute("SELECT * FROM itempattern WHERE patternid=?", (orb["source"],)).fetchone()
    if orb_donor is None or orb_donor["equipslot"] != -1 or orb_donor["maxstack"] < 8:
        raise ValueError("wrong source for the orb")
    if db.execute("SELECT 1 FROM itempattern WHERE itemname=? COLLATE NOCASE", (orb["name"],)).fetchone():
        raise ValueError("orb name already in use")
    token = dict(orb_donor)
    del token["patternid"]
    for key in token:
        if key.lower() in SCALED or key.lower() in ("weaponproc", "fish"):
            token[key] = 0
    token.update(itemname=orb["name"], itemcost=0, trade=1, rent=1, lore=0, maxstack=999,
                 classuse=0, raceuse=0, levelreq=0, craft=0, procanim=0,
                 itemdesc="The Blue Queen takes 2 orbs to restore a Rusty piece, then 6 more to infuse it.")
    orb_id = insert("itempattern", token)["patternid"]
    next_id = db.execute("SELECT coalesce(max(patternid),?)+1 FROM itempattern WHERE patternid BETWEEN ? AND ?",
                         (FIRST_ID - 1, FIRST_ID, LAST_ID)).fetchone()[0]
    if next_id + len(recipe["items"]) - 1 > LAST_ID:
        raise ValueError("the reserved Ascended range is full")
    columns = [r[1] for r in db.execute("PRAGMA table_info(itempattern)")]
    sets, select, _ = copy_columns(columns)
    for offset, piece in enumerate(recipe["items"]):
        name = piece["name"]
        if db.execute("SELECT 1 FROM itempattern WHERE itemname COLLATE NOCASE IN (?,?,?,?)",
                      (name, "Ascended " + name, "Rusty " + name, "Uncharged " + name)).fetchone():
            raise ValueError("name already in use: " + name)
        donor = db.execute("SELECT * FROM itempattern WHERE patternid=?", (piece["source"],)).fetchone()
        # The tank axe retains its two-handed donor. The sword and
        # staff move from Primary to Secondary without changing type.
        armor = piece.get("armor")
        if donor is None or (donor["equipslot"], donor["attacktype"]) != {
            960145: (12, 1), 5421: (12, 3)
        }.get(piece["source"], (piece["slot"], piece["attack"])):
            raise ValueError("wrong source for " + name)
        if armor and donor["model"] != armor["set"]:
            raise ValueError("unexpected glove style")
        values = dict(donor)
        del values["patternid"]
        if not set(piece["stats"]).issubset({k for k in values if k.lower() in SCALED}):
            raise ValueError("unknown stat for " + name)
        # Keep the donor's encoding and icon, applying the recipe's slot. In
        # particular, never inherit a quest proc, a penalty or a relic flag.
        for key in values:
            if key.lower() in SCALED or key.lower() in ("weaponproc", "fish"):
                values[key] = 0
        values.update(itemname=name, itemdesc=piece["desc"], model=armor["set"] if armor else signed(piece["model"]),
                      equipslot=piece["slot"], attacktype=piece["attack"],
                      color=int(armor["final"] if armor else recipe["color"], 16),
                      classuse=piece["classes"], raceuse=recipe["raceuse"],
                      levelreq=recipe["level"], trade=1, rent=1, lore=1, maxstack=1, itemcost=0,
                      duration=80, maxhp=20000, procanim=0, craft=0)
        values.update(piece["stats"])
        base = insert("itempattern", values)
        pid = next_id + offset
        asc = record("itempattern", db.execute(
            f'INSERT INTO itempattern (patternid,{sets}) SELECT ?,{select} FROM itempattern WHERE patternid=? RETURNING *',
            (pid, base["patternid"])).fetchone())
        insert("itemascended", dict(patternid=pid, base=base["patternid"], made=made, source=SOURCE,
                                    basemodel=asc["model"], baseicon=asc["itemicon"]))
        # Scale the displayed final integers, after Ascended rounding. The two
        # earlier stages are independent gear, outside the start-up copy sync.
        stages = []
        for tier, desc in [
            ("rusty", "Dormant. Take this piece and 2 Icetomb Orbs to the Blue Queen."),
            ("uncharged", "Restored. The Blue Queen can awaken it with 6 more Icetomb Orbs."),
        ]:
            stage = dict(values, itemname=tier.title() + " " + name, itemdesc=desc,
                         model=armor["set"] if armor else signed(piece[tier]),
                         color=int(armor[tier], 16) if armor else 0xFFFFFFFF)
            for key in stage:
                if key.lower() in SCALED:
                    stage[key] = 0 if tier == "rusty" else (2 * asc[key] + 1) // 3
            stages.append(insert("itempattern", stage)["patternid"])
        if armor:
            for pattern, key in [(stages[1], "dull_trim"), (pid, "bright_trim")]:
                insert("itemaura", dict(patternid=pattern, kind=5, color=int(armor[key], 16), note=SOURCE))
        for src, dst, cost in zip(stages, [stages[1], pid], recipe["costs"]):
            insert("icetomb_infusion", dict(input=src, output=dst, orb=orb_id, cost=cost))
        insert("loottables", dict(tablename=table, patternid=stages[0], weight=piece["weight"],
                                  minlevel=1, maxlevel=60, source=SOURCE))
    insert("loottables", dict(tablename=orb["table"], patternid=orb_id, weight=1, minlevel=1, maxlevel=60, source=SOURCE))
    for group in (recipe, orb):
        insert("npcloot", dict(npc_name=binding, tablename=group["table"], chance=recipe["chance"],
                               rolls=group["rolls"], chances="", note="Heirloom Icetomb final victory", source=SOURCE))
    return changes


def prepare_rares(db, recipe, actor=None):
    """Add two independent single-roll tables to the already deployed raid."""
    if not db.in_transaction:
        raise ValueError("an explicit transaction is required")
    king = recipe["binding"]
    dagger, boots = recipe["dagger"], recipe["boots"]
    if (king != "icetomb: the named king" or recipe["level"] != 60
            or dagger["chance"] != 2 or boots["chance"] != 5
            or dagger["name"] != "Rimefang" or dagger["model"] != "0xE7FA34D1"
            or dagger["classes"] != 114 or boots["classes"] != 896 or boots["speed"] != 3):
        raise ValueError("invalid Icetomb rares")
    # Check for the Heirloom install, including the later five-orb change.
    # Never invoke the original four-orb installer on a populated shard.
    groups = db.execute("""SELECT n.tablename,n.chance,n.rolls,n.chances,count(*)
        FROM npcloot n JOIN loottables l USING(tablename) JOIN itempattern p USING(patternid)
        WHERE n.npc_name=? AND ((n.tablename='icetomb regalia' AND p.itemname LIKE 'Rusty %')
             OR (n.tablename='icetomb orbs' AND p.itemname='Icetomb Orb'))
        GROUP BY n.tablename""", (king,)).fetchall()
    if {tuple(row) for row in groups} != {("icetomb regalia", 100, 2, "", 6), ("icetomb orbs", 100, 5, "", 1)}:
        raise ValueError("expected the Heirloom raid set with five orbs")
    if db.execute("SELECT 1 FROM itempattern WHERE model=?", (signed(dagger["model"]),)).fetchone():
        raise ValueError("dagger model already in use")
    _, changes, _, insert = audit_writer(db, actor, "icetomb_loot.py --rares-only")
    source = "icetomb_rares"
    for piece in (dagger, boots):
        name, table = piece["name"], piece["table"]
        if (db.execute("SELECT 1 FROM itempattern WHERE itemname=? COLLATE NOCASE", (name,)).fetchone()
                or db.execute("SELECT 1 FROM npcloot WHERE tablename=? COLLATE NOCASE", (table,)).fetchone()
                or db.execute("SELECT 1 FROM loottables WHERE tablename=? COLLATE NOCASE", (table,)).fetchone()):
            raise ValueError("item or loot table already exists: " + name)
        donor = db.execute("SELECT * FROM itempattern WHERE patternid=?", (piece["source"],)).fetchone()
        if (not donor or (donor["equipslot"], donor["attacktype"]) != (piece["slot"], piece["attack"])
                or (piece is boots and donor["model"] != signed(boots["model"]))):
            raise ValueError("wrong donor for " + name)
        values = dict(donor)
        del values["patternid"]
        stats = {k for k in values if k.lower() in SCALED}
        if not piece["stats"].keys() <= stats:
            raise ValueError("invalid or missing stat for " + name)
        values.update(dict.fromkeys(stats, 0))
        values.update(piece["stats"])
        values.update(itemname=name, itemdesc=piece["desc"], model=signed(piece["model"]),
                      color=int(piece["color"], 16), levelreq=recipe["level"], classuse=piece["classes"],
                      raceuse=1023, lore=1, trade=1, rent=1, maxstack=1, itemcost=0, maxhp=20000,
                      duration=80, procanim=0, weaponproc=0, fish=0, craft=0)
        pid = insert("itempattern", values)["patternid"]
        if piece is boots:
            insert("itemaura", dict(patternid=pid, kind=5, color=int(piece["trim"], 16), note=source))
            insert("itemspeed", dict(patternid=pid, pct=piece["speed"], note=name, source=source))
        insert("loottables", dict(tablename=table, patternid=pid, weight=1, minlevel=1, maxlevel=60, source=source))
        insert("npcloot", dict(npc_name=king, tablename=table, chance=piece["chance"], rolls=1,
                               chances="", note="Heirloom Icetomb final victory", source=source))
    return changes


def stage(db, actor=None, *, rares_only=False):
    db.row_factory = sqlite3.Row
    db.execute("BEGIN IMMEDIATE")
    try:
        fn, file = (prepare_rares, RARES) if rares_only else (prepare, SPEC)
        changes = fn(db, json.loads(file.read_text(encoding="utf8")), actor)
        if actor is None:
            db.rollback()
        else:
            db.commit()
        return changes
    except BaseException:
        db.rollback()
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--heirloom-db", type=Path, required=True, help="existing offline Heirloom database")
    parser.add_argument("--apply", action="store_true", help="commit the staged rows, otherwise roll back")
    parser.add_argument("--actor-account", type=int)
    parser.add_argument("--rares-only", action="store_true", help="add only the two rares to the five-orb raid")
    args = parser.parse_args()
    if args.apply and not args.actor_account:
        parser.error("--apply requires --actor-account")
    path = args.heirloom_db.resolve(strict=True)
    with sqlite3.connect(path.as_uri() + "?mode=rw", uri=True) as db:
        changes = stage(db, args.actor_account if args.apply else None, rares_only=args.rares_only)
    print(json.dumps(dict(applied=args.apply, changes=changes), indent=2))


if __name__ == "__main__":
    main()
