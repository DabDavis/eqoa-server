#!/usr/bin/env python3
"""The other three tellings of one errand exclude each other, and a path's last step takes either telling (Live
petitions 5824/5826/5829, a player: "30 dark elf alc path keeps asking me to repeat the gathering items and lets
me turn in multiple times received hate splint twice", "after finishing 30 path still have quest in log for killing
monarch").

tools/quest_twins_20261115.py kept 100868/100770 apart (petition 2199); its --pairs found three more of the same kind,
a level 30 path step (tools/quests/data/30-40-49.json) told again as a side quest (23-47.json), the same NPC and the
same reward item:
  100768 The Sacred Monarch      ~ 100927 The Thulian Circlet      (Twindle Fizzmop, item 6430)
  100771 The U`Dedne Gem         ~ 100929 The Hatesplint Tunic     (J'Lisa U`Dedne, item 6625)
  100767 Max's Journal           ~ 100869 The Runed Stone Tablet   (Two-Eyed Jack, item 7139)
This tool is the 11-15 tool run with these three pairs (its excludes both ways, its digests, its stale rows: a
character who finished one and holds the other unfinished loses the unfinished row), under its own log.

And one thing the 11-15 tool missed: two twins excluding each other, a character who did the side quest first could
never take the path's step, and the path's last quest requires the path's step by id. So the two path finals now take
either telling (the requires column's "a|b"; each side quest gives the same item the final shows):
  100871 Three Tablets for Crikston: "100868, 100869, 100870" -> "100868|100770, 100869|100767, 100870"
  100930 Three Things for Holman:    "100927, 100928, 100929" -> "100927|100768, 100928, 100929|100771"
written only where the column holds what is expected, logged and audited, its import digest kept the import's own.

Report by default; --apply; --undo (requires back, then the 11-15 machinery's undo of the rest). Run --apply in a keep
restart's before.sh (the server stopped): quests load at the start.

    python3 -E -s tools/quest_twins_20261205.py --db eqoa.db [--apply | --undo]
"""
import argparse
import os
import sqlite3
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import quest_twins_20261115 as qt  # noqa: E402

qt.LOG = "quest_twins_1205_log"
qt.DETAIL = ("a path step and its side-quest telling exclude each other; path finals take either "
             "(Live petitions 5824/5826/5829): tools/quest_twins_20261205.py")
qt.TWINS = {
    100768: ("The Sacred Monarch", "23-47/30/freeport"),
    100927: ("The Thulian Circlet", "30,40,49/group-5-evil/L30-a"),
    100771: ("The U`Dedne Gem", "23-47/30/fortseriak"),
    100929: ("The Hatesplint Tunic", "30,40,49/group-5-evil/L30-c"),
    100767: ("Max's Journal", "23-47/30/trailsend"),
    100869: ("The Runed Stone Tablet", "30,40,49/group-1-good/L30-b"),
}
qt.PAIRS = [(100927, 100768), (100929, 100771), (100869, 100767)]

# questid -> (name, import key, requires before, requires after)
REQUIRES = {
    100871: ("Three Tablets for Crikston", "30,40,49/group-1-good/L30-final",
             "100868, 100869, 100870", "100868|100770, 100869|100767, 100870"),
    100930: ("Three Things for Holman", "30,40,49/group-5-evil/L30-final",
             "100927, 100928, 100929", "100927|100768, 100928, 100929|100771"),
}


def import_key(db, qid):
    if not qt.table(db, "quest_import_quests"):
        return None
    r = db.execute("SELECT key FROM quest_import_quests WHERE questid = ?", (qid,)).fetchone()
    return r[0] if r else None


def requires_plan(db):
    """([(qid, before, after)] to write, [lines said])."""
    todo, said = [], []
    for qid, (name, _, before, after) in REQUIRES.items():
        r = db.execute("SELECT name, requires FROM quests WHERE questid = ?", (qid,)).fetchone()
        if r is None:
            said.append(f"no quest {qid}: requires left")
        elif r[0] != name:
            said.append(f"quest {qid} is {r[0]!r}, not {name!r}: requires left")
        elif r[1] == after:
            said.append(f"quest {qid}: requires already {after!r}")
        elif r[1] != before:
            said.append(f"quest {qid}: requires is {r[1]!r}, not {before!r} (a GM's change?): left")
        else:
            todo.append((qid, before, after))
    return todo, said


def requires_apply(db):
    todo, said = requires_plan(db)
    for s in said:
        print(s)
    if not todo:
        return
    db.execute("BEGIN IMMEDIATE")
    try:
        qt.ensure_log(db)
        at = qt.now_text()
        for qid, before, after in todo:
            key = import_key(db, qid)
            was = None
            if key is not None:
                was = db.execute("SELECT digest FROM quest_import_quests WHERE key = ?", (key,)).fetchone()[0]
                mine = was == qt.iq.digest(db, qid)
            db.execute("UPDATE quests SET requires = ? WHERE questid = ?", (after, qid))
            db.execute(f"INSERT INTO {qt.LOG} (at, kind, questid, before, after) VALUES (?, 'requires', ?, ?, ?)",
                       (at, qid, before, after))
            qt.audit(db, "update", "quests", {"questid": qid}, {"requires": before}, {"requires": after})
            print(f"quest {qid} {REQUIRES[qid][0]!r}: requires {before!r} -> {after!r}")
            if key is not None and mine:
                new = qt.iq.digest(db, qid)
                db.execute("UPDATE quest_import_quests SET digest = ? WHERE key = ?", (new, key))
                db.execute(f"INSERT INTO {qt.LOG} (at, kind, questid, before, after) VALUES (?, 'rdigest', ?, ?, ?)",
                           (at, qid, was, new))
        db.execute("COMMIT")
    except BaseException:
        db.execute("ROLLBACK")
        raise


def requires_undo(db):
    if not qt.table(db, qt.LOG):
        return
    db.execute("BEGIN IMMEDIATE")
    try:
        for lid, kind, qid, before, after in db.execute(
                f"SELECT id, kind, questid, before, after FROM {qt.LOG} WHERE kind IN ('requires', 'rdigest') ORDER BY id DESC").fetchall():
            if kind == "requires":
                cur = db.execute("SELECT requires FROM quests WHERE questid = ?", (qid,)).fetchone()
                if cur is None or cur[0] != after:
                    print(f"quest {qid}: requires changed since ({cur[0] if cur else 'gone'!r}): left")
                else:
                    db.execute("UPDATE quests SET requires = ? WHERE questid = ?", (before, qid))
                    qt.audit(db, "update", "quests", {"questid": qid}, {"requires": after}, {"requires": before})
                    print(f"quest {qid}: requires back to {before!r}")
            else:
                key = import_key(db, qid)
                if key is not None:
                    db.execute("UPDATE quest_import_quests SET digest = ? WHERE key = ? AND digest = ?", (before, key, after))
            db.execute(f"DELETE FROM {qt.LOG} WHERE id = ?", (lid,))
        db.execute("COMMIT")
    except BaseException:
        db.execute("ROLLBACK")
        raise


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--db", default="eqoa.db")
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args(argv)
    db = sqlite3.connect(a.db, isolation_level=None, timeout=5)
    try:
        if a.apply:
            rc = qt.apply(db)
            if rc:
                return rc
            requires_apply(db)
            return 0
        if a.undo:
            requires_undo(db)
            return qt.undo(db)
        qt.report(db)
        todo, said = requires_plan(db)
        for qid, before, after in todo:
            print(f"would set quest {qid} {REQUIRES[qid][0]!r}: requires {before!r} -> {after!r}")
        for s in said:
            print(s)
        return 0
    finally:
        db.close()


if __name__ == "__main__":
    sys.exit(main())
