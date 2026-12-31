#!/usr/bin/env python3
"""The craps table in Muniel's Tea Garden made to look like one (jibrish, 2026-12-31: "I need a craps table with animations", "that a
gm can safely move"). craps_table_20261231.py put a cloth-covered table there with two dice lying on it.

 - lightstrings: the table's shapes, a craps table's: a long tub on a plinth, rails with chips in them, green felt with the boxes of
   the bets, a rack of chips before the dealer. No dice: the client that throws them draws them (internal/handlers/crapsshow.go,
   protocol.OpcodeCraps), and the print on the felt. Every client that draws decorations shows the table itself.
 - decorart: the cloth table's art gives way to a stool small enough to stand hidden in the plinth. A PS2 sees the chest as before.
 - npcs: the dealer and the table where the longer table has room, only while both stand where the first tool put them; a table a GM
   has moved stays where it is, and the dealer takes his place at its end.
 - crapstables: table_npc, the table's NPC by name (the server's column; here for a database it has not started on yet).

A report by default; --apply in one transaction, a gm_audit line a row, logged in craps_look_1231_log; a second --apply changes
nothing; --undo puts back what it changed (a row changed since is left, and said).

    python3 -E -s tools/craps_table_look_20261231.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import math
import sqlite3
import sys
import time

from craps_table_20261231 import DEALER, DEALER_AT, FLOOR, SEASON, TABLE, TABLE_AT
from dice_table_20261230 import WOOD_STOOL, rows

LOG, SRC = "craps_look_1231_log", "craps_table_look_20261231"
DETAIL = "[basis:owner jibrish 2026-12-31] the craps table's look; tools/craps_table_look_20261231.py"
# the bed inside the rails, the felt's height and the rails' over it: internal/handlers/crapsshow.go's
WIDE, LONG, FELT, RAIL = 1.44, 2.94, 0.92, 0.26
WALL = 0.09
# 5.6 across the court and 15.35 along from the lamp, the shooter's end to the path, the dealer 2.35 behind its middle
NEW_TABLE, FACING = (23416.71, 19651.56), 178
DEALER_BACK = 2.35

WOOD, DARK, FELTGREEN, PAD, CREAM, RED, GOLD = "5B2E17", "3A1C0E", "12683A", "1D4F33", "EFE6CF", "B3202A", "E0B040"


def table():
    """The shapes, in the table's own frame: +z the shooter's end, a box's at its bottom's middle."""
    b = []

    def box(x, y, z, w, h, d, color, yaw=0):
        b.append(dict(at=[round(v, 4) for v in (x, y, z)], size=[round(v, 4) for v in (w, h, d)], yaw=yaw, color=color))

    ow, ol = WIDE + 2 * WALL, LONG + 2 * WALL
    box(0, 0.0, 0, ow - 0.34, 0.08, ol - 0.34, DARK)           # the plinth's foot
    box(0, 0.08, 0, ow - 0.46, FELT - 0.30, ol - 0.46, WOOD)   # the plinth
    box(0, FELT - 0.24, 0, ow, 0.10, ol, DARK)                 # the tub's moulding
    box(0, FELT - 0.14, 0, WIDE, 0.14, LONG, FELTGREEN)        # the bed, its top the felt
    for s in (-1, 1):
        box(s * (WIDE + WALL) / 2, FELT - 0.14, 0, WALL, 0.14 + RAIL, ol, WOOD)              # the long walls
        box(0, FELT - 0.14, s * (LONG + WALL) / 2, WIDE, 0.14 + RAIL, WALL, WOOD)            # the ends
        box(s * (WIDE / 2 + 0.02), FELT + RAIL, 0, WALL + 0.10, 0.05, ol + 0.04, DARK)       # the armrests
        box(0, FELT + RAIL, s * (LONG / 2 + 0.02), WIDE - 0.06, 0.05, WALL + 0.10, DARK)
        box(s * (WIDE / 2 - 0.006), FELT, 0, 0.012, RAIL, LONG, PAD)                         # the padding the dice come back off
        box(0, FELT, s * (LONG / 2 - 0.006), WIDE, RAIL, 0.012, PAD)
    # brass at the corners
    for x in (-1, 1):
        for z in (-1, 1):
            box(x * (ow / 2 - 0.03), FELT - 0.14, z * (ol / 2 - 0.03), 0.075, 0.14 + RAIL, 0.075, GOLD)
    # the dealer's rack, and the chips in it
    rz = -LONG / 2 + 0.20
    box(0, FELT, rz, 0.92, 0.035, 0.26, DARK)
    for i, color in enumerate((RED, "2458A8", CREAM, "1E1E22", "7A3C96", RED, "2F8F4E")):
        for row in (-1, 1):
            box(-0.36 + i * 0.12, FELT + 0.035, rz + row * 0.06, 0.085, 0.03 + 0.022 * ((i * 5 + row * 3) % 4 + 1), 0.085, color, yaw=8 * i)
    # players' chips in the rails
    for s in (-1, 1):
        for i, (color, z) in enumerate(((RED, 0.35), (CREAM, 0.47), ("2458A8", 0.59), (RED, 1.02), ("1E1E22", 1.14))):
            box(s * (WIDE / 2 + 0.02), FELT + RAIL + 0.05, z * (1 if s > 0 else -0.8), 0.07, 0.02 + 0.018 * (i % 3), 0.07, color, yaw=20 * i)
    return b


def facing(f):
    a = math.tau * f / 256
    return math.sin(a), math.cos(a)


def plan(db):
    """The changes: (table, key, column values). Only what is not so yet."""
    out = []
    have = {r[1] for r in db.execute("PRAGMA table_info(crapstables)")}
    if not have:
        sys.exit("no table crapstables: craps_table_20261231.py first")

    def change(tbl, key, new):
        now = rows(db, tbl, " AND ".join(f"{k} = ?" for k in key), tuple(key.values()))
        if len(now) != 1:
            sys.exit(f"{tbl} {key}: {len(now)} rows")
        new = {c: v for c, v in new.items() if now[0][c] != v}
        if new:
            out.append((tbl, key, {c: now[0][c] for c in new}, new))

    t, d = rows(db, "npcs", "npc_name = ?", (TABLE,)), rows(db, "npcs", "npc_name = ?", (DEALER,))
    if len(t) != 1 or len(d) != 1:
        sys.exit(f"{len(t)} of {TABLE}, {len(d)} of {DEALER}: one of each is changed")
    t, d = t[0], d[0]
    near = lambda r, at: math.hypot(r["x_coord"] - at[0], r["z_coord"] - at[1]) < 0.02
    x, z, y, f = t["x_coord"], t["z_coord"], t["y_coord"], t["facing"]
    if near(t, TABLE_AT) and near(d, DEALER_AT) and t["world"] == 0:
        (x, z), y, f = NEW_TABLE, FLOOR, FACING
    s, c = facing(f)
    change("npcs", {"id": t["id"]}, dict(x_coord=x, y_coord=y, z_coord=z, facing=f))
    change("npcs", {"id": d["id"]}, dict(x_coord=round(x - DEALER_BACK * s, 2), z_coord=round(z - DEALER_BACK * c, 2), y_coord=y, facing=f, world=t["world"]))
    change("decorart", {"name": TABLE}, dict(model=WOOD_STOOL[0], zone=WOOD_STOOL[1], note="a stool of Tunaria hidden in the table's plinth (its shapes are lightstrings'); a PS2 sees a chest"))
    ls = rows(db, "lightstrings", "npc = ? COLLATE NOCASE AND season = ?", (TABLE, SEASON))
    if len(ls) != 1:
        sys.exit(f"{len(ls)} lightstrings on {TABLE}")
    change("lightstrings", {"id": ls[0]["id"]}, dict(params=json.dumps({"boxes": table()}, separators=(",", ":")), note="a craps table: tub, rails, felt, chips"))
    return out


def audit(db, tbl, key, before, after):
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 0, 'jibrish', 'tool', '', 'update', ?, ?, ?, ?, ?)",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), tbl, json.dumps(key), json.dumps(before), json.dumps(after), DETAIL))


def put(db, tbl, key, new):
    db.execute(f"UPDATE {tbl} SET {', '.join(f'{c} = ?' for c in new)} WHERE {' AND '.join(f'{k} = ?' for k in key)}", (*new.values(), *key.values()))


def apply(db):
    if "table_npc" not in {r[1] for r in db.execute("PRAGMA table_info(crapstables)")}:
        db.execute("ALTER TABLE crapstables ADD COLUMN table_npc TEXT NOT NULL DEFAULT 'Craps Table'")
    changes = plan(db)
    if changes:
        db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY, tbl TEXT, rowkey TEXT, before TEXT, after TEXT)")
    for tbl, key, before, new in changes:
        put(db, tbl, key, new)
        audit(db, tbl, key, before, new)
        db.execute(f"INSERT INTO {LOG} (tbl, rowkey, before, after) VALUES (?, ?, ?, ?)", (tbl, json.dumps(key), json.dumps(before), json.dumps(new)))
    return len(changes)


def undo(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone():
        return 0, []
    done, left = 0, []
    for seq, tbl, key, before, after in db.execute(f"SELECT * FROM {LOG} ORDER BY seq DESC").fetchall():
        key, before, after = json.loads(key), json.loads(before), json.loads(after)
        now = rows(db, tbl, " AND ".join(f"{k} = ?" for k in key), tuple(key.values()))
        if not now or any(now[0][c] != v for c, v in after.items()):
            left.append(f"{tbl} {key}")
            continue
        put(db, tbl, key, before)
        audit(db, tbl, key, after, before)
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
        for tbl, key, before, new in plan(db):
            short = lambda r: {k: (v if len(str(v)) < 90 else f"{len(str(v))} characters") for k, v in r.items()}
            print(tbl, key, short(before), "->", short(new))
        return
    db.execute("BEGIN IMMEDIATE")
    if a.apply:
        print(f"{apply(db)} rows changed")
    else:
        done, left = undo(db)
        print(f"{done} rows put back" + "".join(f"\nleft, changed since: {l}" for l in left))
    db.execute("COMMIT")
    print("The rows count at the server's next start.")


if __name__ == "__main__":
    main()
