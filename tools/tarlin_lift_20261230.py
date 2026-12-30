#!/usr/bin/env python3
"""Slagbreath: Tarlin's Floating Tower (quest 100910) lifts the group, and lifts again (petition 8501).

The gem "will transport you and your group into Tarlin's tower" (eqoa.forumotion.com t129, 2010). Step 2's teleport
takes the group mates standing with the player; steps 3 and 4 (the guard, then Tarlin) lift from under the tower
again, so one who died up there has a way back. The place under the tower: its ground is at 40 to 44 and the floors
inside begin at 86, so 44 plus or minus 20 is the ground alone. RUN IT ONLY BEFORE A SERVER START WHOSE BUILD DOES A
NEAR TELEPORT (database.NearPlace): quests are read at the start.

Each row is checked against what it was first; one that differs stops the run with nothing written. Report only by
default; --apply writes in one transaction and logs each old row; a second run finds nothing to do; --undo puts back
the rows still as this tool left them.

    python3 -E -s tools/tarlin_lift_20261230.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import sqlite3
import sys

LOG = "tarlin_lift_1230_log"
QUEST = 100910
UP = {"world": 0, "x": 5632.5, "y": 94.1, "z": 9461.1, "group": True}
PLACE = {"world": 0, "x": 5630.0, "y": 44.0, "z": 9453.0, "radius": 40.0, "height": 20.0}
COLS = ["world", "x", "y", "z", "radius", "height", "events"]
STEP2 = [{"on": "done", "do": "popup", "text": "The gem flares, and the tower takes you in. Tarlin's guard bars the way."},
         {"on": "done", "do": "teleport", "world": 0, "x": 5632.5, "y": 94.1, "z": 9461.1}]
AGAIN = [{"on": "near", "do": "popup", "text": "The gem flares, and the tower takes you in again."},
         dict({"on": "near", "do": "teleport"}, **UP)]


class Refused(Exception):
    pass


def events(text):
    return json.loads(text) if text and text.strip() else []


def plan(db):
    """(step, old row, new values) for each row to change; Refused when a row is neither as expected nor done."""
    out = []
    for step, kind, target in ((2, "reach", ""), (3, "kill", "Tarlin's guard"), (4, "loot", "Tarlin")):
        row = db.execute("SELECT kind, target, world, x, y, z, radius, height, events FROM queststeps "
                         "WHERE questid=? AND step=?", (QUEST, step)).fetchone()
        if row is None or row["kind"] != kind or row["target"] != target:
            raise Refused(f"step {step} is not the {kind} of {target!r}")
        old = {c: row[c] for c in COLS}
        evs = events(row["events"])
        if step == 2:
            done = [dict(e, group=True) if e.get("do") == "teleport" else e for e in STEP2]
            if evs == done:
                continue
            if evs != STEP2:
                raise Refused("step 2's events moved")
            out.append((step, old, dict(old, events=json.dumps(done))))
            continue
        new = dict(old, **PLACE, events=json.dumps(AGAIN))
        if evs == AGAIN and all(old[c] == PLACE[c] for c in PLACE):
            continue
        if evs or old["x"] or old["z"]:
            raise Refused(f"step {step} has events or a place already")
        out.append((step, old, new))
    return out


def write(db, step, values):
    db.execute(f"UPDATE queststeps SET {', '.join(c + '=?' for c in COLS)} WHERE questid=? AND step=?",
               [values[c] for c in COLS] + [QUEST, step])


def apply(db):
    todo = plan(db)
    db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (step INTEGER PRIMARY KEY, old TEXT, new TEXT, at TEXT)")
    for step, old, new in todo:
        db.execute(f"INSERT OR REPLACE INTO {LOG} VALUES (?, ?, ?, datetime('now'))", (step, json.dumps(old), json.dumps(new)))
        write(db, step, new)
    return len(todo)


def undo(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name=?", (LOG,)).fetchone():
        return 0, 0
    back = left = 0
    for r in db.execute(f"SELECT step, old, new FROM {LOG} ORDER BY step").fetchall():
        new = json.loads(r["new"])
        now = db.execute(f"SELECT {', '.join(COLS)} FROM queststeps WHERE questid=? AND step=?", (QUEST, r["step"])).fetchone()
        if now is None or {c: now[c] for c in COLS} != new:
            left += 1
            continue
        write(db, r["step"], json.loads(r["old"]))
        db.execute(f"DELETE FROM {LOG} WHERE step=?", (r["step"],))
        back += 1
    return back, left


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    if a.apply or a.undo:
        db = sqlite3.connect(a.db, timeout=8, isolation_level=None)
        db.row_factory = sqlite3.Row
        db.execute("BEGIN IMMEDIATE")
    else:
        db = sqlite3.connect(f"file:{a.db}?mode=ro", uri=True, timeout=8)
        db.row_factory = sqlite3.Row
    try:
        if a.apply:
            n = apply(db)
            db.execute("COMMIT")
            print(f"applied: {n} row(s)")
        elif a.undo:
            back, left = undo(db)
            db.execute("COMMIT")
            print(f"undone: {back} row(s), {left} left as they are")
        else:
            print(f"{len(plan(db))} row(s) to change (report only; --apply to write)")
    except Refused as why:
        if a.apply or a.undo:
            db.execute("ROLLBACK")
        print(f"refused: {why}")
        sys.exit(1)


if __name__ == "__main__":
    main()
