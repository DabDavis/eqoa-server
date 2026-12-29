#!/usr/bin/env python3
"""Lucky Grix, his dice table and his game, by the well in Freeport (the owner, 2026-12-29: "a small casino npc with a table that
lets you roll and you have to guess what it will be ... he will say in chat come, try your luck", "make the npc a goblin", "put him
on a stool", "sink the table down into the ground a tad to make it shorter", "make this casino emissary a trigger").

The game is the server's (internal/handlers/dice.go, database/dicetables.go). This puts in:

 - dicetables: his game, with the server's own stakes and guesses.
 - npcs: the goblin; his table (a chest to a PS2); and the stool he stands on.
 - decorart, lightstrings: to a client that draws decorations the table is Tunaria's cloth-covered one, a quarter of a unit in the
   ground, with two dice and stacks of tunar on it, and the stool a wooden one. The client stands a creature on what is under it,
   so he is on the stool there; a PS2 stands every creature on the ground and is not shown the stool (decorart.kind only).
 - npctitle, npcdialog: "Casino Emissary", and the lines he calls out ({pot}: what his pot holds).
 - gmseasons, npcseason, gmtriggers: he, his table, his stool and what lies on it are of the season "Casino Emissary", off, and a
   GM's trigger of that name (the first free line of the GM menu's eight) brings them, and sends them away again, as the Giant
   Snowman's does. The pot is kept meanwhile.

A report by default; --apply in one transaction, a gm_audit line a row, logged in dice_table_1230_log; a second --apply changes
nothing; --undo puts back what it changed (a row changed since is left, and said).

    python3 -E -s tools/dice_table_20261230.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import math
import sqlite3
import sys
import time

LOG, SRC = "dice_table_1230_log", "dice_table_20261230"
DETAIL = "[basis:owner 2026-12-29] a goblin's dice game by the well in Freeport; tools/dice_table_20261230.py"
GRIX, TABLE, STOOL = "Lucky Grix", "Dice Table", "Dice Stool"
SEASON = "Casino Emissary"
COMES = "A casino emissary has set up a dice table by the well in Freeport. Come and try your luck!"
GOES = "The casino emissary has packed up the dice and left Freeport."
GOBLIN, CHEST = 0xBCDF0C04, 990449726
# TUNARIA.ESF's: (model, its zone's index). The table is 1.5 x 0.9 x 1.5, the stool 0.6 x 0.54 x 0.6
CLOTH_TABLE, WOOD_STOOL = (0x68603ACB, 49), (0xD06E3B85, 16)
FLOOR, SUNK, TOP = 54.1, 0.25, 0.9
TABLE_AT, GRIX_AT = (25287.6, 15747.0), (25288.95, 15747.6)
GRIX_SIZE, STOOL_SIZE, STOOL_HIGH = 1.25, 1.35, 0.54
GRIX_FACING = 188  # a heading's 256ths, (sin, cos): 0 south, 64 east, 192 west

LINES = [
    "Come, come! Try your luck! Grix has the dice, you have the tunar!",
    "Below thirty-three pays three times! Who feels lucky?",
    "You there! Yes, you! One little throw. What can go wrong?",
    "The pot holds {pot} tunar! Two hundreds in a row and it is yours!",
    "Ten tunar a throw! Even a rat catcher has ten tunar!",
    "Grix's dice are honest dice! Honest as Grix!",
    "Above ninety-five pays nineteen times! Grix has seen it happen. Once.",
    "Luck is like soup. Come while it is hot!",
    "Do not tell the guards you lost. Tell them you will be back!",
    "Somebody wins, somebody loses. Grix does not mind which. Grix lies. Grix minds.",
]

SCHEMA = """
	CREATE TABLE IF NOT EXISTS dicetables (
		npc       TEXT PRIMARY KEY COLLATE NOCASE,
		open      INTEGER NOT NULL DEFAULT 1,
		stakes    TEXT NOT NULL DEFAULT '',
		bets      TEXT NOT NULL DEFAULT '',
		most_win  INTEGER NOT NULL DEFAULT 120000,
		pot_pct   REAL NOT NULL DEFAULT 2,
		pot_seed  INTEGER NOT NULL DEFAULT 1000,
		pot_times INTEGER NOT NULL DEFAULT 200,
		note      TEXT NOT NULL DEFAULT '',
		source    TEXT NOT NULL DEFAULT 'gm'
	)"""  # as the server makes it (database/dicetables.go): this runs before the new server's first start

PIPS = {1: [(0, 0)], 2: [(-1, -1), (1, 1)], 3: [(-1, -1), (0, 0), (1, 1)], 4: [(-1, -1), (-1, 1), (1, -1), (1, 1)],
        5: [(-1, -1), (-1, 1), (1, -1), (1, 1), (0, 0)], 6: [(-1, -1), (-1, 0), (-1, 1), (1, -1), (1, 0), (1, 1)]}


def die(x, z, yaw, top, faces, side=0.24):
    """A die on the table: its cube, and its pips as thin dark boxes on its top and four sides (+z, -z, +x, -x)."""
    c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    pip, thin, off, half = side * 0.19, side * 0.05, side * 0.27, side / 2
    out = [dict(at=[x, TOP, z], size=[side] * 3, yaw=yaw, color="F4EFE2")]

    def put(u, h, w, size):  # a box's at is its bottom's middle, turned as the client turns a box by its yaw
        out.append(dict(at=[round(v, 4) for v in (x + u * c + w * s, h - size[1] / 2, z - u * s + w * c)],
                        size=[round(v, 4) for v in size], yaw=yaw, color="201818"))

    for u, w in PIPS[top]:
        put(u * off, TOP + side, w * off, (pip, thin, pip))
    for (nx, nz), n in zip(((0, 1), (0, -1), (1, 0), (-1, 0)), faces):
        for u, v in PIPS[n]:
            if nx:
                put(nx * half, TOP + half + v * off, u * off, (thin, pip, pip))
            else:
                put(u * off, TOP + half + v * off, nz * half, (pip, pip, thin))
    return out


def on_the_table():
    boxes = die(-0.22, 0.20, 24, 5, (3, 4, 1, 6)) + die(0.16, -0.08, -31, 6, (2, 5, 3, 4))
    for x, z, high, yaw in ((0.46, 0.44, 0.20, 10), (0.56, 0.27, 0.13, 40), (0.37, 0.58, 0.08, 25), (-0.52, -0.42, 0.16, 15),
                            (-0.40, -0.55, 0.24, 50), (-0.60, -0.24, 0.05, 5), (0.05, 0.52, 0.03, 33)):
        boxes.append(dict(at=[x, TOP, z], size=[0.12, high, 0.12], yaw=yaw, color="FFC83C"))
    return boxes


def npc(i, name, at, y, facing, model, kind, level, size=1.0):
    zero = ("zone unk_a unk_b world dt_kill unk_d unk_f unk_g primary_weapon secondary_weapon shield unk_h torso forearm gloves legs feet "
            "head hair_color hair_length hair_style face unk_j npc_id unk_k pd_icon unk_m unk_n unk_o").split()
    return dict(dict.fromkeys(zero, 0), id=i, npc_name=name, x_coord=at[0], y_coord=round(y, 3), z_coord=at[1], facing=facing, hp=100,
                hp_percent=255, modelid=model, size=size, robe_style="255", race="0", unk_i="0", npc_level=level, npc_type=kind)


def rows(db, tbl, where, args=()):
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where}", args)
    names = [c[0] for c in cur.description]
    return [dict(zip(names, r)) for r in cur.fetchall()]


def plan(db):
    """The rows to put in: (table, key columns, the row). Each only where none of the kind is there."""
    have = {r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
    missing = [t for t in ("npcs", "npctitle", "npcdialog", "decorart", "lightstrings", "gmseasons", "npcseason", "gmtriggers", "gm_audit")
               if t not in have]
    if missing:
        sys.exit(f"no table {', '.join(missing)}")
    out = []

    def want(tbl, key, row):
        if tbl not in have or not rows(db, tbl, " AND ".join(f"{k} = ?" for k in key), tuple(row[k] for k in key)):
            out.append((tbl, {k: row[k] for k in key}, row))

    note = "by the well in Freeport; stakes and guesses blank: the server's own"
    want("dicetables", ("npc",), dict(npc=GRIX, note=note, source=SRC))
    n = db.execute("SELECT max(id) FROM npcs").fetchone()[0] or 0
    if "sqlite_sequence" in have:  # never the id of a row that is gone: its title or tint may still be there
        n = max([n] + [r[0] for r in db.execute("SELECT seq FROM sqlite_sequence WHERE name = 'npcs'")])
    for name, at, y, facing, model, kind, level, size in (
            (GRIX, GRIX_AT, FLOOR + STOOL_SIZE * STOOL_HIGH, GRIX_FACING, GOBLIN, 128, 50, GRIX_SIZE),
            (TABLE, TABLE_AT, FLOOR - SUNK, 0, CHEST, 384, 1, 1.0),
            (STOOL, GRIX_AT, FLOOR, 0, CHEST, 384, 1, STOOL_SIZE)):
        if not rows(db, "npcs", "npc_name = ? COLLATE NOCASE", (name,)):
            n += 1
            want("npcs", ("id",), npc(n, name, at, y, facing, model, kind, level, size))
            if name == GRIX:
                want("npctitle", ("npcid",), dict(npcid=n, title=SEASON, note="the dice game", source=SRC))
    want("decorart", ("name",), dict(name=TABLE, model=CLOTH_TABLE[0], world=0, zone=CLOTH_TABLE[1], source=SRC,
                                     note="a cloth-covered table of Tunaria (0x68603ACB); a PS2 sees a chest"))
    want("decorart", ("name",), dict(name=STOOL, model=WOOD_STOOL[0], world=0, zone=WOOD_STOOL[1], kind="only", source=SRC,
                                     note="a wooden stool of Tunaria (0xD06E3B85) under Lucky Grix; a PS2 is not shown it"))
    if not rows(db, "lightstrings", "npc = ? COLLATE NOCASE", (TABLE,)):
        i = (db.execute("SELECT max(id) FROM lightstrings").fetchone()[0] or 0) + 1
        want("lightstrings", ("id",), dict(id=i, npc=TABLE, world=0, shape="presents", season=SEASON, source=SRC, note="two dice and stacks of tunar on the dice table",
                                           params=json.dumps({"boxes": on_the_table()}, separators=(",", ":"))))
    if not rows(db, "npcdialog", "name = ? COLLATE NOCASE", (GRIX,)):
        for line in LINES:
            want("npcdialog", ("name", "line"), dict(name=GRIX, line=line, source=SRC, use="ambient"))
    for name in (GRIX, TABLE, STOOL):
        want("npcseason", ("name",), dict(name=name, season=SEASON, note="the dice game", source=SRC))
    want("gmseasons", ("name",), dict(name=SEASON, active=0, by="dab", note="Lucky Grix and his dice by the well in Freeport; the trigger of its name turns it"))
    if not rows(db, "gmtriggers", "name = ? COLLATE NOCASE", (SEASON,)):
        used = {r["slot"] for r in rows(db, "gmtriggers", "1")}
        free = [s for s in range(1, 9) if s not in used]
        if not free:
            sys.exit("the GM menu's eight triggers are all taken")
        steps = [{"do": "season", "season": SEASON, "turn": "toggle", "text": COMES, "offtext": GOES}]
        want("gmtriggers", ("slot",), dict(slot=free[0], name=SEASON, enabled=1, scope="all", radius=0, world=0, x=GRIX_AT[0], y=FLOOR, z=GRIX_AT[1],
                                           steps=json.dumps(steps), notes="brings Lucky Grix and his dice table to Freeport's well, or sends them away (the pot is kept)"))
    return out


def audit(db, act, tbl, key, before, after):
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 0, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), act, tbl, json.dumps(key), json.dumps(before), json.dumps(after), DETAIL))


def apply(db):
    changes = plan(db)
    if changes:
        db.execute(SCHEMA)
        db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY, tbl TEXT, rowkey TEXT, after TEXT)")
    for tbl, key, row in changes:
        db.execute(f"INSERT INTO {tbl} ({', '.join(row)}) VALUES ({', '.join('?' * len(row))})", tuple(row.values()))
        audit(db, "insert", tbl, key, {}, row)
        whole = rows(db, tbl, " AND ".join(f"{k} = ?" for k in key), tuple(key.values()))[0]  # its defaults too: undo sees any change
        db.execute(f"INSERT INTO {LOG} (tbl, rowkey, after) VALUES (?, ?, ?)", (tbl, json.dumps(key), json.dumps(whole)))
    return len(changes)


def undo(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone():
        return 0, []
    done, left = 0, []
    for seq, tbl, key, row in db.execute(f"SELECT * FROM {LOG} ORDER BY seq DESC").fetchall():
        key, row = json.loads(key), json.loads(row)
        where = " AND ".join(f"{k} = ?" for k in key)
        now = rows(db, tbl, where, tuple(key.values()))
        if not now or any(now[0][c] != v for c, v in row.items()):
            left.append(f"{tbl} {key}")
            continue
        db.execute(f"DELETE FROM {tbl} WHERE {where}", tuple(key.values()))
        audit(db, "delete", tbl, key, row, {})
        db.execute(f"DELETE FROM {LOG} WHERE seq = ?", (seq,))
        done += 1
    if not left:
        db.execute(f"DROP TABLE {LOG}")
    return done, left


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    way = ap.add_mutually_exclusive_group()
    way.add_argument("--apply", action="store_true")
    way.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(f"file:{a.db}?mode={'rw' if a.apply or a.undo else 'ro'}", uri=True, timeout=30, isolation_level=None)
    if not a.apply and not a.undo:
        for tbl, key, row in plan(db):
            print(tbl, key, "new", {k: v for k, v in row.items() if v not in (0, "0") and k != "params"})
        return
    db.execute("BEGIN IMMEDIATE")
    if a.apply:
        print(f"{apply(db)} rows put in")
    else:
        done, left = undo(db)
        print(f"{done} rows taken out" + "".join(f"\nleft, changed since: {l}" for l in left))
    db.execute("COMMIT")
    print("The rows count at the server's next start.")


if __name__ == "__main__":
    main()
