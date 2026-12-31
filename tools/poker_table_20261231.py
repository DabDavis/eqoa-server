#!/usr/bin/env python3
"""A dealer and a table of Texas hold 'em in Muniel's Tea Garden (the owner, 2026-12-31: "create a poker table players can play in
muniels tea garden where the house has an edge, players can bet vs. each other").

The game is the server's (internal/handlers/poker.go, database/pokertables.go). This puts in:

 - pokertables: the table: blinds 5 and 10, a buy-in of 200 to 1,000, the house keeping 5% of a pot that sees a flop, 30 at most.
 - npcs: the dealer, and the table (a chest to a PS2), upstairs on the tea terrace beside Muniel, clear for six units around.
 - decorart, lightstrings: to a client that draws decorations the table is Tunaria's cloth-covered one with cards and chips on it.
 - npctitle, npcdialog: "Poker Dealer", and the lines called out.
 - gmseasons, npcseason, gmtriggers: all of it is of the season "Poker Table", off, and a GM's trigger of that name (the first free
   line of the GM menu's eight) brings it, and sends it away again. Sent away, a hand under way is played out and everyone is paid.

A report by default; --apply in one transaction, a gm_audit line a row, logged in poker_table_1231_log; a second --apply changes
nothing; --undo puts back what it changed (a row changed since is left, and said).

    python3 -E -s tools/poker_table_20261231.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import sqlite3
import sys
import time

from dice_table_20261230 import CHEST, CLOTH_TABLE, SUNK, TOP, npc, rows

LOG, SRC = "poker_table_1231_log", "poker_table_20261231"
DETAIL = "[basis:owner 2026-12-31] a hold 'em table in Muniel's Tea Garden; tools/poker_table_20261231.py"
DEALER, TABLE = "Tamsin Riverbend", "Poker Table"
SEASON, TITLE = "Poker Table", "Poker Dealer"
COMES = "A poker table has opened upstairs in Muniel's Tea Garden. Bring your tunar and your best straight face!"
GOES = "The poker table in Muniel's Tea Garden has closed."
HUMAN = 223572789  # a woman of the garden's own people
LOOK = dict(robe_style="3", hair_color=1, hair_length=3, hair_style=1)  # a robe and long hair
FLOOR = 65.0
TABLE_AT, DEALER_AT = (23446.0, 19612.0), (23446.0, 19610.4)
DEALER_FACING = 0  # south, over the table

LINES = [
    "Texas hold 'em! Two cards of your own, five for everyone. Pull up a chair!",
    "You play each other here, not the house. The house only sweeps the table.",
    "Blinds five and ten! Two hundred tunar buys you a seat!",
    "A good hand wins a pot. A good face wins the evening.",
    "Muniel pours the tea, I deal the cards. Mind which one you spill.",
    "Fold early, fold often, and you may still walk home in your own boots.",
]

SCHEMA = """
	CREATE TABLE IF NOT EXISTS pokertables (
		npc         TEXT PRIMARY KEY COLLATE NOCASE,
		open        INTEGER NOT NULL DEFAULT 1,
		small_blind INTEGER NOT NULL DEFAULT 5,
		big_blind   INTEGER NOT NULL DEFAULT 10,
		min_buy     INTEGER NOT NULL DEFAULT 200,
		max_buy     INTEGER NOT NULL DEFAULT 1000,
		rake_pct    REAL NOT NULL DEFAULT 5,
		rake_cap    INTEGER NOT NULL DEFAULT 30,
		seats       INTEGER NOT NULL DEFAULT 6,
		turn_secs   INTEGER NOT NULL DEFAULT 30,
		one_house INTEGER NOT NULL DEFAULT 1,
		note        TEXT NOT NULL DEFAULT '',
		source      TEXT NOT NULL DEFAULT 'gm'
	)"""  # as the server makes it (database/pokertables.go): this may run before the new server's first start


def on_the_table():
    """Five cards in a row, two hands of two face down, and stacks of chips."""
    card = lambda x, z, yaw, color: dict(at=[x, TOP, z], size=[0.15, 0.012, 0.21], yaw=yaw, color=color)
    boxes = [card(round(-0.38 + 0.19 * i, 2), 0, 0, "F4EFE2") for i in range(5)]
    for z, yaw in ((0.52, 8), (-0.5, -6)):
        boxes += [card(-0.09, z, yaw, "8C1F28"), card(0.08, z, yaw + 9, "8C1F28")]
    for x, z, high, color in ((0.42, 0.45, 0.14, "FFC83C"), (0.55, 0.34, 0.09, "2F6FB0"), (0.34, 0.6, 0.06, "3C8C4A"),
                              (-0.45, 0.5, 0.1, "FFC83C"), (-0.5, -0.45, 0.18, "FFC83C"), (-0.36, -0.56, 0.07, "2F6FB0"),
                              (0.48, -0.5, 0.12, "3C8C4A"), (0.02, 0.27, 0.05, "FFC83C"), (0.14, 0.29, 0.03, "2F6FB0")):
        boxes.append(dict(at=[x, TOP, z], size=[0.11, high, 0.11], yaw=20, color=color))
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

    want("pokertables", ("npc",), dict(npc=DEALER, note="Muniel's Tea Garden; blinds, buy-in and the house's part the server's own", source=SRC))
    n = db.execute("SELECT max(id) FROM npcs").fetchone()[0] or 0
    if "sqlite_sequence" in have:  # never the id of a row that is gone: its title or tint may still be there
        n = max([n] + [r[0] for r in db.execute("SELECT seq FROM sqlite_sequence WHERE name = 'npcs'")])
    for name, at, y, facing, model, kind, level in ((DEALER, DEALER_AT, FLOOR, DEALER_FACING, HUMAN, 128, 50), (TABLE, TABLE_AT, FLOOR - SUNK, 0, CHEST, 384, 1)):
        if not rows(db, "npcs", "npc_name = ? COLLATE NOCASE", (name,)):
            n += 1
            want("npcs", ("id",), dict(npc(n, name, at, y, facing, model, kind, level), **(LOOK if name == DEALER else {})))
            if name == DEALER:
                want("npctitle", ("npcid",), dict(npcid=n, title=TITLE, note="the poker table", source=SRC))
    want("decorart", ("name",), dict(name=TABLE, model=CLOTH_TABLE[0], world=0, zone=CLOTH_TABLE[1], source=SRC,
                                     note="a cloth-covered table of Tunaria (0x68603ACB); a PS2 sees a chest"))
    if not rows(db, "lightstrings", "npc = ? COLLATE NOCASE", (TABLE,)):
        i = (db.execute("SELECT max(id) FROM lightstrings").fetchone()[0] or 0) + 1
        want("lightstrings", ("id",), dict(id=i, npc=TABLE, world=0, shape="presents", season=SEASON, source=SRC, note="cards and chips on the poker table",
                                           params=json.dumps({"boxes": on_the_table()}, separators=(",", ":"))))
    if not rows(db, "npcdialog", "name = ? COLLATE NOCASE", (DEALER,)):
        for line in LINES:
            want("npcdialog", ("name", "line"), dict(name=DEALER, line=line, source=SRC, use="ambient"))
    for name in (DEALER, TABLE):
        want("npcseason", ("name",), dict(name=name, season=SEASON, note="the poker table", source=SRC))
    want("gmseasons", ("name",), dict(name=SEASON, active=0, by="tool", note="the hold 'em table in Muniel's Tea Garden; the trigger of its name turns it"))
    if not rows(db, "gmtriggers", "name = ? COLLATE NOCASE", (SEASON,)):
        used = {r["slot"] for r in rows(db, "gmtriggers", "1")}
        free = [s for s in range(1, 9) if s not in used]
        if not free:
            sys.exit("the GM menu's eight triggers are all taken")
        steps = [{"do": "season", "season": SEASON, "turn": "toggle", "text": COMES, "offtext": GOES}]
        want("gmtriggers", ("slot",), dict(slot=free[0], name=SEASON, enabled=1, scope="all", radius=0, world=0, x=DEALER_AT[0], y=FLOOR, z=DEALER_AT[1],
                                           steps=json.dumps(steps), notes="opens the poker table in Muniel's Tea Garden, or closes it (everyone is paid)"))
    return out


def audit(db, act, tbl, key, before, after):
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 0, 'tool', 'tool', '', ?, ?, ?, ?, ?, ?)",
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
