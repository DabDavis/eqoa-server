#!/usr/bin/env python3
"""The vampires' Sanctuary out of the closed Zaoran Plateau, for the time being (jibrish, 2026-12-29: "under mt hatespike is
PERFECT"): into the tunnel under Mount Hatespike in Tunaria, on the branch east of its fork, roofed and dry, off the way four
quests send players through it.

 --apply: Hinder, Creed, Weaver, Simmons and the Sanctuary's coffin stand there; the Sanctuary spell and the teleport of quest
   101394's step 2 (Grindal) lead there; and the five and the four vampire quests are the plateau raid stage's no more. The
   quests stay off.
 --open: the four quests on. It needs the move, and the bat camps (tools/bat_camps_20261229.py).
 --undo: all back in the Plateau; while its stage is closed the five are hidden and the quests off again, as its closing had
   them. Refused while it is closed and there are vampires, whose spell would lead into it.

The new server first: on an older one every coffin still leads into the Plateau, and another raid's opening turns the quests
off. The places are ours, by the ground files (level, dry, walked to, 17 of headroom or more). A report by default; each in one
transaction, a gm_audit line a row; a second run changes nothing.

    python3 -E -s tools/sanctuary_move_20261229.py --db eqoa.db [--apply | --open | --undo]
"""
import argparse
import json
import math
import sqlite3
import sys
import time

STAGE, NOTE = "plateau", "raid stage plateau"
QUESTS = (101394, 101395, 101396, 101397)
DETAIL = "[basis:owner jibrish 2026-12-29] the vampires' Sanctuary under Mount Hatespike; tools/sanctuary_move_20261229.py"
# world, x, y, z: the Plateau's, and the tunnel's
OLD, NEW = (5, 4322.19, 273.62, 6179.78), (0, 12947.6, 69.5, 11255.4)
# name: its place in each (x, y, z, facing byte), round the landing and toward it
PEOPLE = {
    "Hinder": ((4327.73, 273.62, 6182.08, 176), (12947.9, 71.6, 11261.2, 130)),
    "Creed": ((4326.43, 273.62, 6184.02, 160), (12953.7, 71.0, 11257.3, 179)),
    "Weaver": ((4326.43, 273.62, 6175.54, 224), (12942.4, 71.9, 11252.9, 46)),
    "Simmons": ((4327.73, 273.62, 6177.48, 208), (12948.2, 71.4, 11249.0, 252)),
    "Sanctuary coffin": ((4323.72, 273.62, 6183.48, 144), (12959.0, 70.0, 11252.6, 202)),
}


def rows(db, tbl, where, args=()):
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where}", args)
    names = [c[0] for c in cur.description]
    return [dict(zip(names, r)) for r in cur]


def near(row, world, x, z):
    return (row["world"] or 0) == world and math.hypot(row["x_coord"] - x, row["z_coord"] - z) < 1


def people(db, new):
    """Each one's row, and whether all stand at their old places, or their new."""
    out = {}
    for name, spots in PEOPLE.items():
        found = rows(db, "npcs", "npc_name = ? AND (world = 5 OR (x_coord BETWEEN 12900 AND 13000 AND z_coord BETWEEN 11200 AND 11300))", (name,))
        if len(found) != 1:
            sys.exit(f"{len(found)} rows of {name} in the Sanctuary, want 1")
        out[name] = found[0]
    side = 1 if new else 0
    world = (NEW if new else OLD)[0]
    return out, all(near(r, world, PEOPLE[n][side][0], PEOPLE[n][side][2]) for n, r in out.items())


def closed(db):
    return bool(rows(db, "raidstages", "stage = ? AND kind = 'closed'", (STAGE,)))


def teleport(events, to):
    """The step's events with its one teleport to a place."""
    ev = json.loads(events)
    ports = [e for e in ev if e.get("do") == "teleport"]
    if len(ports) != 1:
        sys.exit(f"quest {QUESTS[0]} step 2 has {len(ports)} teleports, want 1")
    ports[0].update(world=to[0], x=to[1], y=to[2], z=to[3])
    return json.dumps(ev, separators=(",", ":"))


def move(db, new):
    """The rows that put the Sanctuary at its new place, or its old: (table, key, columns to write; None: gone)."""
    here, _ = people(db, new)
    to = NEW if new else OLD
    out = []
    for name, r in here.items():
        x, y, z, facing = PEOPLE[name][1 if new else 0]
        out.append(("npcs", {"id": r["id"]}, dict(world=to[0], x_coord=x, y_coord=y, z_coord=z, facing=facing)))
    if not rows(db, "spellgates", "spell = 'sanctuary'"):
        sys.exit("no spellgates row of the Sanctuary spell")
    out.append(("spellgates", {"spell": "sanctuary"}, dict(world=to[0], x=to[1], y=to[2], z=to[3])))
    step = rows(db, "queststeps", "questid = ? AND step = 2", (QUESTS[0],))
    if not step:
        sys.exit(f"no quest {QUESTS[0]} step 2")
    out.append(("queststeps", {"questid": QUESTS[0], "step": 2}, dict(events=teleport(step[0]["events"], to))))
    ids = [r["id"] for r in here.values()]
    held = [("npc", i) for i in ids] + [("quest", q) for q in QUESTS]
    if new:
        out += [("npchidden", {"npc_row": i}, None) for i in ids if rows(db, "npchidden", "npc_row = ? AND note = ?", (i, NOTE))]
        out += [("raidstages", {"stage": STAGE, "kind": k, "target": t}, None) for k, t in held]
    elif closed(db):
        at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        out += [("npchidden", {"npc_row": i}, dict(by="jibrish", at=at, note=NOTE)) for i in ids if not rows(db, "npchidden", "npc_row = ?", (i,))]
        out += [("raidstages", {"stage": STAGE, "kind": k, "target": t}, dict(at=at)) for k, t in held
                if not rows(db, "raidstages", "stage = ? AND kind = ? AND target = ?", (STAGE, k, t))]
        out += [("quests", {"questid": q}, dict(enabled=0)) for q in QUESTS]
    return out


def vampires(db):
    return db.execute("SELECT count(*) FROM charvampire").fetchone()[0]


def plan(db, way):
    have = {r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
    missing = [t for t in ("npcs", "spellgates", "queststeps", "quests", "npchidden", "raidstages", "charvampire", "gm_audit") if t not in have]
    if missing:
        sys.exit(f"no table {', '.join(missing)}")
    moved = people(db, True)[1]
    if way == "open":
        if not moved:
            sys.exit("the Sanctuary is not moved: --apply first")
        if "batcamps" not in have or not rows(db, "batcamps", "1 LIMIT 1"):
            sys.exit("no bat camps: tools/bat_camps_20261229.py first")
        return [("quests", {"questid": q}, dict(enabled=1)) for q in QUESTS]
    if way == "undo":
        if not moved:
            return []
        if closed(db) and vampires(db):
            sys.exit("the Plateau is closed and there are vampires: open it first")
        return move(db, False)
    if not moved and not people(db, False)[1]:
        sys.exit("the Sanctuary's people are not where this tool knows them")
    return move(db, True)


def write(db, tbl, key, want):
    """Bring a row to want (None: gone); it reports whether that changed anything."""
    where, args = " AND ".join(f"{k} = ?" for k in key), tuple(key.values())
    now = rows(db, tbl, where, args)
    if want is None:
        if not now:
            return False
        act, was = "delete", now[0]
        db.execute(f"DELETE FROM {tbl} WHERE {where}", args)
    elif now:
        act, was = "update", {c: now[0][c] for c in want}
        if was == want:
            return False
        db.execute(f"UPDATE {tbl} SET {', '.join(f'{c} = ?' for c in want)} WHERE {where}", (*want.values(), *args))
    else:
        act, was, row = "insert", {}, {**key, **want}
        db.execute(f"INSERT INTO {tbl} ({', '.join(row)}) VALUES ({', '.join('?' * len(row))})", tuple(row.values()))
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 0, 'jibrish', 'tool', '', ?, ?, ?, ?, ?, ?)",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), act, tbl, json.dumps(key), json.dumps(was), json.dumps(want or {}), DETAIL))
    return True


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    for w in ("apply", "open", "undo"):
        g.add_argument("--" + w, dest="way", action="store_const", const=w)
    a = ap.parse_args()
    db = sqlite3.connect(f"file:{a.db}?mode={'rw' if a.way else 'ro'}", uri=True, timeout=30, isolation_level=None)
    if not a.way:
        for tbl, key, want in plan(db, "apply"):
            print(tbl, key, "gone" if want is None else want)
        return
    db.execute("BEGIN IMMEDIATE")
    n = sum(write(db, *c) for c in plan(db, a.way))
    db.execute("COMMIT")
    print(f"{n} rows changed. They count at the server's next start.")


if __name__ == "__main__":
    main()
