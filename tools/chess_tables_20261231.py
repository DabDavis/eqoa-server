#!/usr/bin/env python3
"""The four chess tables of Muniel's Tea Garden, Freeport (jibrish, 2026-12-31: "create a chess game in muniels tea garden,
players should play against each other, put 4 tables. They can bet each other up to 100k for a game").

The game is the server's (internal/handlers/chess.go, database/chess.go). This puts in:

 - chesstables: the four, open, with the server's most a player bets.
 - npcs: two at each place. "Chess Table One" is what a player targets and talks to: a small chest, hidden in the drawn table.
   "Chess Board One" is what is drawn. They are two because the server lets no one select an NPC that decorart names. One in each of the court's four beds, between the bed's plant and its hedges' corner, set
   round the lamp and turned as the court is. Measured off the disc: flat, and nothing within three units.
 - decorart, lightstrings: to a client that draws decorations each is Tunaria's cloth-covered table with a board on it, and the
   thirty-two pieces as they stand before a game.
 - gmseasons, npcseason: all of it is of the season "Tea Garden Chess", ON (a decoration shows only while its season is). Its row
   turned off takes the tables away; a game being played goes on to its end.

A report by default; --apply in one transaction, a gm_audit line a row, logged in chess_tables_1231_log; a second --apply changes
nothing; --undo puts back what it changed (a row changed since is left, and said), but not while a game is played: it holds bets.

    python3 -E -s tools/chess_tables_20261231.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import sqlite3
import sys
import time

from dice_table_20261230 import CHEST, CLOTH_TABLE, TOP, npc, rows

LOG, SRC = "chess_tables_1231_log", "chess_tables_20261231"
HIDDEN = 0.2  # the clicked chest's size: any bigger shows through the board
DETAIL = "[basis:owner jibrish 2026-12-31] four chess tables in Muniel's Tea Garden; tools/chess_tables_20261231.py"
TABLES = [  # name, x, z; the lamp is at 23416.69, 19635.22
    ("Chess Table One", 23411.9, 19624.4),
    ("Chess Table Two", 23427.2, 19629.8),
    ("Chess Table Three", 23421.2, 19646.1),
    ("Chess Table Four", 23406.4, 19640.8),
]
SEASON = "Tea Garden Chess"
FLOOR = 56.25
FACING = 242  # 256ths, 0 south: a side of the table to each hedge
SQ = 0.125

SCHEMA = """
	CREATE TABLE IF NOT EXISTS chesstables (
		npc      TEXT PRIMARY KEY COLLATE NOCASE,
		open     INTEGER NOT NULL DEFAULT 1,
		most_bet INTEGER NOT NULL DEFAULT 100000,
		note     TEXT NOT NULL DEFAULT '',
		source   TEXT NOT NULL DEFAULT 'gm'
	)"""  # as the server makes it (database/chess.go): this may run before the new server's first start


def at(col, row):
    return round((col - 3.5) * SQ, 4), round((row - 3.5) * SQ, 4)


def board():
    """The board: its wood, and the light squares on it (a1, at column 0 and row 0, is dark)."""
    out = [dict(at=[0, TOP, 0], size=[8 * SQ + 0.08, 0.03, 8 * SQ + 0.08], color="5A3A22")]
    for row in range(8):
        for col in range(8):
            if (col + row) % 2:
                x, z = at(col, row)
                out.append(dict(at=[x, TOP + 0.03, z], size=[SQ, 0.004, SQ], color="E9D9B0"))
    return out


def pieces():
    """The pieces at a game's start, taller the more they are worth."""
    high = [0.13, 0.15, 0.17, 0.21, 0.24, 0.17, 0.15, 0.13]
    out = []
    for row, tall, color in ((0, high, "F4EFE2"), (1, [0.09] * 8, "F4EFE2"), (6, [0.09] * 8, "2C211B"), (7, high, "2C211B")):
        for col in range(8):
            x, z = at(col, row)
            side = 0.05 if row in (1, 6) else 0.06
            out.append(dict(at=[x, TOP + 0.034, z], size=[side, tall[col], side], yaw=45 if col in (2, 5) and row in (0, 7) else 0, color=color))
    return out


def plan(db):
    """The rows to put in: (table, key columns, the row). Each only where none of the kind is there."""
    have = {r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
    missing = [t for t in ("npcs", "decorart", "lightstrings", "gmseasons", "npcseason", "gm_audit") if t not in have]
    if missing:
        sys.exit(f"no table {', '.join(missing)}")
    out = []

    def want(tbl, key, row):
        if tbl not in have or not rows(db, tbl, " AND ".join(f"{k} = ?" for k in key), tuple(row[k] for k in key)):
            out.append((tbl, {k: row[k] for k in key}, row))

    n = db.execute("SELECT max(id) FROM npcs").fetchone()[0] or 0
    if "sqlite_sequence" in have:  # never the id of a row that is gone: its title or tint may still be there
        n = max([n] + [r[0] for r in db.execute("SELECT seq FROM sqlite_sequence WHERE name = 'npcs'")])
    i = db.execute("SELECT max(id) FROM lightstrings").fetchone()[0] or 0
    for name, x, z in TABLES:
        want("chesstables", ("npc",), dict(npc=name, note="Muniel's Tea Garden, Freeport", source=SRC))
        if not rows(db, "npcs", "npc_name = ? COLLATE NOCASE", (name,)):
            n += 1
            want("npcs", ("id",), npc(n, name, (x, z), FLOOR, FACING, CHEST, 384, 1, HIDDEN))
        table, name = name, name.replace("Table", "Board")  # what is drawn from here on
        if not rows(db, "npcs", "npc_name = ? COLLATE NOCASE", (name,)):
            n += 1
            want("npcs", ("id",), npc(n, name, (x, z), FLOOR, FACING, CHEST, 384, 1))
        want("decorart", ("name",), dict(name=name, model=CLOTH_TABLE[0], world=0, zone=CLOTH_TABLE[1], source=SRC,
                                         note="a cloth-covered table of Tunaria (0x68603ACB); a PS2 sees a chest"))
        if not rows(db, "lightstrings", "npc = ? COLLATE NOCASE", (name,)):
            for what, boxes in (("the board", board()), ("the pieces", pieces())):
                i += 1
                want("lightstrings", ("id",), dict(id=i, npc=name, world=0, shape="presents", season=SEASON, source=SRC, note=f"{what} on {table}",
                                                   params=json.dumps({"boxes": boxes}, separators=(",", ":"))))
        want("npcseason", ("name",), dict(name=table, season=SEASON, note="a chess table", source=SRC))
        want("npcseason", ("name",), dict(name=name, season=SEASON, note="what is drawn of a chess table", source=SRC))
    want("gmseasons", ("name",), dict(name=SEASON, active=1, by="jibrish", note="the chess tables of Muniel's Tea Garden: off, they are gone"))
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
    if db.execute("SELECT 1 FROM sqlite_master WHERE name = 'chessgames'").fetchone():
        n = db.execute("SELECT COUNT(*) FROM chessgames WHERE result = ''").fetchone()[0]
        if n:
            sys.exit(f"{n} games are being played: shut the tables (chesstables.open 0) and wait for their end")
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
