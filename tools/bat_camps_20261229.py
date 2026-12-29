#!/usr/bin/env python3
"""The vampires' bat camps (entity/batcamp.go; jibrish, 2026-12-29: "Build carrier version").

 - batcamps: 21 camps in the six zones players of the live game named (Guardian Forest, Collonridge Cemetery, Widow's Peak,
   Burial Mounds, Jethro's Cast, Tomb of Kings), in three chains of seven, one of each chain up at a time, 40 minutes up and 5
   between. The zones, the parts of them, the landmarks, the times and two pairs of the order (Collonridge E then Widow's Peak
   NE; Guardian Forest SW then Jethro's Cast E) are players' words of 2009 and 2010 (work board 1346). OURS: the three chains
   and the rest of their orders, so that three zones have bats at once; each camp's exact place (dry, open, level ground by its
   landmark, or in its part of the zone where none is named, clear of other creatures); eight bats a camp and their levels; a dead
   one replaced in 30 seconds; and the carrier's 110 minutes of hunting on average, set by how long the weres' infections took on
   Slagbreath, 2026-12-24 to 29 (half of 35 in 1.8 hours, a quarter over 3.3).
 - npcspawnonly: the Desmodus bats that always stood stand no more; the camps' bats are copies of them.
 - queststeps 101394 step 1: one kill, the carrier's, and its journal line. Who is on it is kept.

The new server first: it makes table batcamps, and an older one would count any one bat. A report by default; --apply in one
transaction, a gm_audit line a row, logged in bat_camps_1229_log; a second --apply changes nothing; --undo puts back what it
changed (a row changed since is left, and said).

    python3 -E -s tools/bat_camps_20261229.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import sqlite3
import sys
import time

LOG, SRC = "bat_camps_1229_log", "bat_camps_20261229"
DETAIL = "[basis:owner jibrish 2026-12-29] the vampires' bat camps and their carrier; tools/bat_camps_20261229.py"
QUEST, STEP, BAT = 101394, 1, "Desmodus bat"
JOURNAL = ("Hunt the desmodus bats. Their camps move about Tunaria, and one bat alone carries the infection: it hits a "
           "little harder than the rest.")
CAMPS = [  # the three chains, each in order: name, x, y, z, level, where the live game's players had it
    [
        ("Collonridge Cemetery E", 23510, 69.97, 9440, 25, "the maundering soul's square hill, west side"),
        ("Widow's Peak NE", 13560, 69.81, 22220, 36, "by the big rock next to the gnoll camp"),
        ("Burial Mounds N", 18940, 53.76, 28180, 36, "north; no landmark named"),
        ("Guardian Forest NW", 10560, 64.75, 6330, 25, "east of the northern goblin camp"),
        ("Tomb of Kings NE", 21690, 59.81, 14390, 25, "a hill past the desert, north of the valley's mouth"),
        ("Jethro's Cast E, second", 5700, 55.94, 12800, 25, "three or four camps in the east; no landmark named"),
        ("Burial Mounds SW", 18170, 53.33, 29700, 36, "south-west"),
    ],
    [
        ("Guardian Forest SW", 10580, 54.12, 7530, 25, "east of the lower goblin camp and the treants"),
        ("Jethro's Cast E", 5660, 59.44, 13510, 25, "round the mountain from the cave on its north-east side"),
        ("Collonridge Cemetery W", 22330, 38.65, 8990, 25, "up the road from the cemetery's entrance"),
        ("Burial Mounds SE", 19730, 53.17, 29640, 36, "south-east; no landmark named"),
        ("Widow's Peak E", 13760, 64.07, 22980, 36, "the first hill north-west of the gatorwere camp"),
        ("Guardian Forest E", 10780, 62.29, 7760, 25, "the valley east of the north-east treant camp"),
        ("Tomb of Kings E", 21700, 82.34, 15100, 25, "outside, in the east"),
    ],
    [
        ("Burial Mounds NE", 19650, 67.53, 28540, 36, "the hill by the Taksehir craftsman"),
        ("Guardian Forest NE", 11710, 54.12, 6640, 25, "outside the Freezeblood berserkers' camp"),
        ("Jethro's Cast E, third", 5620, 56.42, 12320, 25, "three or four camps in the east; no landmark named"),
        ("Collonridge Cemetery N", 23080, 54.09, 8380, 25, "by the tower of the two Dragoons"),
        ("Guardian Forest C", 11020, 54.11, 6980, 25, "south-west of the Elders"),
        ("Burial Mounds S", 18880, 59.29, 29830, 36, "south; no landmark named"),
        ("Widow's Peak S", 13120, 52.38, 23570, 36, "by a mountain, amid four towering stones"),
    ],
]


def rows(db, tbl, where, args=()):
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where}", args)
    names = [c[0] for c in cur.description]
    return [dict(zip(names, r)) for r in cur.fetchall()]


def plan(db):
    """The changes to make: (table, key columns, before or None, the columns to write)."""
    have = {r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
    missing = [t for t in ("batcamps", "npcspawnonly", "npcs", "queststeps", "gm_audit") if t not in have]
    if missing:
        sys.exit(f"no table {', '.join(missing)}: start the new server on this database first")
    if not rows(db, "npcs", "npc_name = ? COLLATE NOCASE LIMIT 1", (BAT,)):
        sys.exit(f"no {BAT} in npcs")
    out = []
    camps = [(n, *camp) for n, chain in enumerate(CAMPS, 1) for camp in chain]
    for i, (chain, name, x, y, z, level, note) in enumerate(camps, 1):
        was = rows(db, "batcamps", "ord = ?", (i,))
        if was and was[0]["source"] != SRC:
            sys.exit(f"batcamps {i} is there already, not this tool's")
        if not was:
            out.append(("batcamps", {"ord": i}, None, dict(ord=i, chain=chain, name=name, npc=BAT, world=0, x=x, y=y, z=z, radius=20, bats=8,
                                                          level=level, respawn_seconds=30, hunt_minutes=110, up_minutes=40, gap_minutes=5, note=note, source=SRC)))
    if not rows(db, "npcspawnonly", "name = ? COLLATE NOCASE", (BAT,)):
        out.append(("npcspawnonly", {"name": BAT}, None, dict(name=BAT, note="the bat camps' alone (batcamps)", source=SRC)))
    step = rows(db, "queststeps", "questid = ? AND step = ?", (QUEST, STEP))
    if not step or step[0]["kind"] != "kill" or '"vampire"' not in step[0]["events"]:
        sys.exit(f"quest {QUEST} step {STEP} is not the bats' hunt")
    want = {"count": 1, "journal": JOURNAL}
    was = {c: step[0][c] for c in want}
    if was != want:
        out.append(("queststeps", {"questid": QUEST, "step": STEP}, was, want))
    return out


def write(db, tbl, key, now, want):
    """Bring a row to want (None: gone), by its key; now is what it holds (None: not there)."""
    where = " AND ".join(f"{k} = ?" for k in key)
    if want is None:
        db.execute(f"DELETE FROM {tbl} WHERE {where}", tuple(key.values()))
    elif now is None:
        db.execute(f"INSERT INTO {tbl} ({', '.join(want)}) VALUES ({', '.join('?' * len(want))})", tuple(want.values()))
    else:
        db.execute(f"UPDATE {tbl} SET {', '.join(f'{c} = ?' for c in want)} WHERE {where}", (*want.values(), *key.values()))
    act = "delete" if want is None else "insert" if now is None else "update"
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 0, 'jibrish', 'tool', '', ?, ?, ?, ?, ?, ?)",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), act, tbl, json.dumps(key), json.dumps(now or {}),
                json.dumps(want or {}), DETAIL))


def apply(db):
    changes = plan(db)
    if changes:
        db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY, tbl TEXT, rowkey TEXT, before TEXT, after TEXT)")
    for tbl, key, was, want in changes:
        write(db, tbl, key, was, want)
        db.execute(f"INSERT INTO {LOG} (tbl, rowkey, before, after) VALUES (?, ?, ?, ?)",
                   (tbl, json.dumps(key), json.dumps(was), json.dumps(want)))
    return len(changes)


def undo(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone():
        return 0, []
    done, left = 0, []
    for seq, tbl, key, was, want in db.execute(f"SELECT * FROM {LOG} ORDER BY seq DESC").fetchall():
        key, was, want = json.loads(key), json.loads(was), json.loads(want)
        now = rows(db, tbl, " AND ".join(f"{k} = ?" for k in key), tuple(key.values()))
        if not now or any(now[0][c] != v for c, v in want.items()):
            left.append(f"{tbl} {key}")
            continue
        write(db, tbl, key, {c: now[0][c] for c in want}, was)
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
        for tbl, key, was, want in plan(db):
            print(tbl, key, "new" if was is None else f"{was} ->", want)
        return
    db.execute("BEGIN IMMEDIATE")
    if a.apply:
        print(f"{apply(db)} rows written")
    else:
        done, left = undo(db)
        print(f"{done} rows put back" + "".join(f"\nleft, changed since: {l}" for l in left))
    db.execute("COMMIT")
    print("The rows count at the next start, or at once by an edit of each table in the GM panel.")


if __name__ == "__main__":
    main()
