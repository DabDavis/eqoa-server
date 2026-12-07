#!/usr/bin/env python3
"""The lotus talisman as a port (jibrish's yes, board jib #1232 item 4; Heirloom 4162 Pdanny, Live 5801 Indulgence):
"port, 1 charge, they have to talk to the NPC to get it again, 30 minute cooldown for the npc to do it".

- Spell 918101 "Lotus Talisman" (a copy of Khalimet's Call 907430: self, no power, its icon and Nerius Gate's visual)
  sends its caster to The Black Lotus's end point at Sarek's tower, world 1 (4310, 219.25, 2590): The Black Lotus
  (101321) step 7's own teleport. Its spellgates row ("lotus talisman", self) is where it lands.
- Item 701498 (lotus talisman, procanim 7 already) casts it: itemspell 701498 -> 918101, itemeffect one charge (a
  charge-1 item is used up by its use, as Khalimet's Call). The holders' copies (3 Heirloom, 1 Live) port too.
- Quest 110180 "The Lotus Talisman" at Dalius Toziuf (who gives the talisman at 101321 step 7): for a character who
  has finished The Black Lotus, a talk to him gives a new talisman; repeatable 30, at most once every 30 minutes
  (the server's quest cooldown, repeatable 3 or more: that many minutes after the last finish).

Every row it adds is logged in lotus_talisman_1232_log; --undo deletes each and drops the log. A second --apply is
refused while the log is there. Report only by default. Quests load at the server's start: apply in a swap's
before.sh (the cooldown needs that build too). Spells, gates and items are read at once.

    tools/lotus_talisman_20261207.py --db eqoa.db [--apply | --undo]
"""

import argparse
import json
import sqlite3
import sys

SPELL, KHALIMET, ITEM, QUEST, LOTUS = 918101, 907430, 701498, 110180, 101321
GIVER = "Dalius Toziuf"
WORLD, X, Y, Z = 1, 4310.0, 219.25, 2590.0
PLACE = "Sarek's tower in the water"
LINE = "Self, Teleports the caster to Sarek's tower in the water"
LOG = "lotus_talisman_1232_log"
SOURCE = "lotus talisman 20261207 (jib #1232)"


def rows(db):
    """(table, key column(s), row) for each row it adds, made from the database's own Khalimet's Call."""
    db.row_factory = sqlite3.Row
    sp = db.execute("SELECT * FROM spellpattern WHERE spellid = ?", (KHALIMET,)).fetchone()
    se = db.execute("SELECT * FROM spelleffect WHERE spellid = ?", (KHALIMET,)).fetchone()
    if sp is None or se is None:
        sys.exit(f"no Khalimet's Call ({KHALIMET}) to copy: nothing done")
    sp = dict(sp)
    sp.update(spellid=SPELL, spellname="Lotus Talisman", spelldesc=LINE)
    eff = json.loads(se["effects"])
    eff["effects"][0]["location"] = f"Odus,{X},{Y},{Z}"
    out = [
        ("spellpattern", ("spellid",), sp),
        ("spelleffect", ("spellid",), {"spellid": SPELL, "line": LINE, "fxdict": se["fxdict"],
                                       "source": SOURCE + " (visual Khalimet's Call's)", "effects": json.dumps(eff)}),
        ("spellgates", ("spell",), {"spell": "lotus talisman", "kind": "self", "place": PLACE, "world": WORLD,
                                    "x": X, "y": Y, "z": Z, "radius": 0, "note": "the lotus talisman's port", "source": "gm"}),
        ("itemspell", ("patternid",), {"patternid": ITEM, "spellid": SPELL, "rest_s": 0.0,
                                       "note": "the lotus talisman carries its user to Sarek's tower", "source": SOURCE}),
        ("itemeffect", ("patternid",), {"patternid": ITEM, "line": LINE, "name": "Lotus Talisman", "icon": 0, "breaks": "",
                                        "wear": 0, "area": 0.0, "source": SOURCE, "body": 0, "target_line": "",
                                        "charges": 1, "cooldown": 0.0}),
        ("quests", ("questid",), {"questid": QUEST, "name": "The Lotus Talisman", "enabled": 1, "giver": GIVER,
                                  "minlevel": 1, "maxlevel": 60, "requires": str(LOTUS), "repeatable": 30,
                                  "offer": "", "source": SOURCE,
                                  "notes": "a new lotus talisman for one who finished The Black Lotus, every 30 minutes (jibrish)"}),
        ("queststeps", ("questid", "step"), {"questid": QUEST, "step": 1, "kind": "talk", "target": GIVER,
                                             "journal": "Ask Dalius Toziuf for a new lotus talisman.",
                                             "says": "Another talisman, then. Use it well: it carries you to Sarek's tower once.",
                                             "rewarditems": str(ITEM)}),
    ]
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    has_log = db.execute("SELECT count(*) FROM sqlite_master WHERE name = ?", (LOG,)).fetchone()[0] == 1
    if a.undo:
        if not has_log:
            sys.exit("nothing to undo")
        with db:
            for tbl, key in db.execute(f"SELECT tbl, key FROM {LOG} ORDER BY seq DESC").fetchall():
                k = json.loads(key)
                db.execute(f"DELETE FROM {tbl} WHERE " + " AND ".join(f"{c} = ?" for c in k), list(k.values()))
                print("deleted", tbl, k)
            db.execute(f"DROP TABLE {LOG}")
        return
    if has_log:
        sys.exit(f"{LOG} is there: applied already (--undo first)")
    if db.execute("SELECT count(*) FROM itempattern WHERE patternid = ?", (ITEM,)).fetchone()[0] != 1:
        sys.exit(f"no item {ITEM}: nothing done")
    if db.execute("SELECT count(*) FROM quests WHERE questid = ?", (LOTUS,)).fetchone()[0] != 1:
        sys.exit(f"no quest {LOTUS}: nothing done")
    plan = rows(db)
    for tbl, keycols, r in plan:
        k = {c: r[c] for c in keycols}
        taken = db.execute(f"SELECT count(*) FROM {tbl} WHERE " + " AND ".join(f"{c} = ?" for c in k), list(k.values())).fetchone()[0]
        print(("TAKEN " if taken else "") + "add", tbl, k)
        if taken:
            sys.exit(f"{tbl} {k} is taken: nothing done")
    if not a.apply:
        return
    with db:
        db.execute(f"CREATE TABLE {LOG} (seq INTEGER PRIMARY KEY AUTOINCREMENT, tbl TEXT NOT NULL, key TEXT NOT NULL, row TEXT NOT NULL)")
        for tbl, keycols, r in plan:
            cols = list(r)
            db.execute(f"INSERT INTO {tbl} ({','.join(cols)}) VALUES ({','.join('?' * len(cols))})", [r[c] for c in cols])
            db.execute(f"INSERT INTO {LOG} (tbl, key, row) VALUES (?, ?, ?)",
                       (tbl, json.dumps({c: r[c] for c in keycols}), json.dumps(r)))
    print("applied", len(plan), "rows")


if __name__ == "__main__":
    main()
