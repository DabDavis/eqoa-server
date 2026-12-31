#!/usr/bin/env python3
"""Sevens Marlowe and his craps table in Muniel's Tea Garden, Freeport (jibrish, 2026-12-31: "create a craps game in Muniels tea
garden, players need to roll the dice, the house has an edge and it should be a slight net draw out of the economy without crazy
insane payouts (aka no one should be able to hit a jackpot over 1mil)").

The game is the server's (internal/handlers/craps.go, database/crapstables.go). This puts in:

 - crapstables: his table, with the server's own stakes and most a roll pays.
 - npcs: the dealer, and his table (a chest to a PS2), in the court's corner just inside its entrance, across the path from
   Talvin Cinderbrush. The floor there is measured off the disc: 56.25, flat and clear for two units round.
 - decorart, lightstrings: to a client that draws decorations the table is Tunaria's cloth-covered one, with two dice and stacks
   of tunar on it.
 - npctitle, npcdialog: "Craps Dealer", and the lines he calls out.
 - gmseasons, npcseason, gmtriggers: he and his table are of the season "Tea Garden Craps", off, and a GM's trigger of that name
   (the first free line of the GM menu's eight) brings them, and sends them away again. A bet waiting on its point is kept.

A report by default; --apply in one transaction, a gm_audit line a row, logged in craps_table_1231_log; a second --apply changes
nothing; --undo puts back what it changed (a row changed since is left, and said) and says how many bets still wait on a point.

    python3 -E -s tools/craps_table_20261231.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import sqlite3
import sys
import time

from dice_table_20261230 import CHEST, CLOTH_TABLE, TOP, die, npc, rows

LOG, SRC = "craps_table_1231_log", "craps_table_20261231"
DETAIL = "[basis:owner jibrish 2026-12-31] a craps table in Muniel's Tea Garden; tools/craps_table_20261231.py"
DEALER, TABLE = "Sevens Marlowe", "Craps Table"
SEASON = "Tea Garden Craps"
COMES = "A craps table has opened in Muniel's Tea Garden in Freeport. Come and roll the dice!"
GOES = "The craps table in Muniel's Tea Garden has closed."
# the court turned as new_year_20261227.py has it: the table 4.6 across and 15 along from the lamp, the dealer behind it
FLOOR = 56.25
TABLE_AT, DEALER_AT = (23415.90, 19650.89), (23417.40, 19651.44)
TABLE_FACING, DEALER_FACING = 178, 178  # 256ths, 0 south, 64 east, 192 west: at the path
LOOK = {"modelid": 3637866488, "torso": 3, "forearm": 3, "gloves": 0, "legs": 3, "feet": 3, "hair_color": 4, "hair_length": 1, "hair_style": 1, "face": 2}

LINES = [
    "Step up and roll! The dice are in your hands, not mine.",
    "Seven or eleven on the first roll and you win. What could be simpler?",
    "Ten tunar is enough to roll. Finish your tea first.",
    "Easy with the dice, friend. Muniel counts the cups.",
    "Know your point, and pray it comes before the seven.",
    "Snake eyes pays thirty to one. Snakes are welcome here.",
    "The dice remember nothing. That is why I like them.",
    "New shooter! Give them room, please, and mind the teapot.",
]

SCHEMA = """
	CREATE TABLE IF NOT EXISTS crapstables (
		npc      TEXT PRIMARY KEY COLLATE NOCASE,
		open     INTEGER NOT NULL DEFAULT 1,
		stakes   TEXT NOT NULL DEFAULT '',
		most_win INTEGER NOT NULL DEFAULT 100000,
		bank     INTEGER NOT NULL DEFAULT 250000,
		table_npc TEXT NOT NULL DEFAULT 'Craps Table',
		note     TEXT NOT NULL DEFAULT '',
		source   TEXT NOT NULL DEFAULT 'gm'
	)"""  # as the server makes it (database/crapstables.go): this may run before the new server's first start


def on_the_table():
    boxes = die(-0.10, 0.12, 18, 4, (6, 1, 5, 2)) + die(0.22, -0.16, -27, 3, (1, 6, 2, 5))
    for x, z, high, yaw in ((0.52, 0.50, 0.18, 12), (0.38, 0.58, 0.10, 35), (0.58, 0.32, 0.06, 20), (-0.54, 0.48, 0.22, 8), (-0.56, -0.50, 0.12, 44),
                            (-0.40, -0.58, 0.05, 27)):
        boxes.append(dict(at=[x, TOP, z], size=[0.12, high, 0.12], yaw=yaw, color="FFC83C"))
    return boxes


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

    want("crapstables", ("npc",), dict(npc=DEALER, note="Muniel's Tea Garden, Freeport; stakes blank: the server's own", source=SRC))
    n = db.execute("SELECT max(id) FROM npcs").fetchone()[0] or 0
    if "sqlite_sequence" in have:  # never the id of a row that is gone: its title or tint may still be there
        n = max([n] + [r[0] for r in db.execute("SELECT seq FROM sqlite_sequence WHERE name = 'npcs'")])
    for name, at, facing, model, kind, level, look in ((DEALER, DEALER_AT, DEALER_FACING, LOOK["modelid"], 128, 50, LOOK),
                                                       (TABLE, TABLE_AT, TABLE_FACING, CHEST, 384, 1, {})):
        if not rows(db, "npcs", "npc_name = ? COLLATE NOCASE", (name,)):
            n += 1
            want("npcs", ("id",), {**npc(n, name, at, FLOOR, facing, model, kind, level), **look})
            if name == DEALER:
                want("npctitle", ("npcid",), dict(npcid=n, title="Craps Dealer", note="the craps table", source=SRC))
    want("decorart", ("name",), dict(name=TABLE, model=CLOTH_TABLE[0], world=0, zone=CLOTH_TABLE[1], source=SRC,
                                     note="a cloth-covered table of Tunaria (0x68603ACB); a PS2 sees a chest"))
    if not rows(db, "lightstrings", "npc = ? COLLATE NOCASE", (TABLE,)):
        i = (db.execute("SELECT max(id) FROM lightstrings").fetchone()[0] or 0) + 1
        want("lightstrings", ("id",), dict(id=i, npc=TABLE, world=0, shape="presents", season=SEASON, source=SRC, note="two dice and stacks of tunar on the craps table",
                                           params=json.dumps({"boxes": on_the_table()}, separators=(",", ":"))))
    if not rows(db, "npcdialog", "name = ? COLLATE NOCASE", (DEALER,)):
        for line in LINES:
            want("npcdialog", ("name", "line"), dict(name=DEALER, line=line, source=SRC, use="ambient"))
    for name in (DEALER, TABLE):
        want("npcseason", ("name",), dict(name=name, season=SEASON, note="the craps table", source=SRC))
    want("gmseasons", ("name",), dict(name=SEASON, active=0, by="jibrish", note="Sevens Marlowe's craps table in Muniel's Tea Garden; the trigger of its name turns it"))
    if not rows(db, "gmtriggers", "name = ? COLLATE NOCASE", (SEASON,)):
        used = {r["slot"] for r in rows(db, "gmtriggers", "1")}
        free = [s for s in range(1, 9) if s not in used]
        if not free:
            sys.exit("the GM menu's eight triggers are all taken")
        steps = [{"do": "season", "season": SEASON, "turn": "toggle", "text": COMES, "offtext": GOES}]
        want("gmtriggers", ("slot",), dict(slot=free[0], name=SEASON, enabled=1, scope="all", radius=0, world=0, x=DEALER_AT[0], y=FLOOR, z=DEALER_AT[1],
                                           steps=json.dumps(steps), notes="brings the craps table to Muniel's Tea Garden, or sends it away (bets on their point are kept)"))
    return out


def audit(db, act, tbl, key, before, after):
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 0, 'jibrish', 'tool', '', ?, ?, ?, ?, ?, ?)",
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
        # the season turned on or off since is not a change of ours: left, it would bring the table back on at the next --apply
        if not now or any(now[0][c] != v for c, v in row.items() if not (tbl == "gmseasons" and c in ("active", "changed", "by"))):
            left.append(f"{tbl} {key}")
            continue
        db.execute(f"DELETE FROM {tbl} WHERE {where}", tuple(key.values()))
        audit(db, "delete", tbl, key, row, {})
        db.execute(f"DELETE FROM {LOG} WHERE seq = ?", (seq,))
        done += 1
    if not left:
        db.execute(f"DROP TABLE {LOG}")
    return done, left


def waiting(db):
    """The bets still on a point, and the tunar in them."""
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = 'crapsrounds'").fetchone():
        return 0, 0
    return db.execute("SELECT count(*), COALESCE(sum(stake), 0) FROM crapsrounds").fetchone()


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
        n, tunar = waiting(db)
        if n:
            print(f"{n} bets of {tunar} tunar still wait on a point (crapsrounds): give them back, or put the table back")
    db.execute("COMMIT")
    print("The rows count at the server's next start.")


if __name__ == "__main__":
    main()
