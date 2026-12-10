#!/usr/bin/env python3
"""The Named King (the Icetomb Raid Arena, world 20) fights as Mythic Lord Nagafen (jib board #1650, work entry 3078,
jibrish's call 2026-12-10: "same HP, same outgoing melee, same abilities, but every fire resist changed to cold").

Writes two rows, Heirloom only:
  - classtemplates "the named king": a copy of "mythic nagafen" (his class for his swing, his melee, his crit, his
    proc), its proc resisted by CR in place of FR and named for the cold; hp_pct 100, the recipe's max_hp being his
    hit points (tools/worlds/icetomb.json; a template's hp_pct scales the recipe's figure).
  - npctemplate "the named king" -> "the named king": the King is a recipe's spawn with no npcs row, so his NAME
    gives him the template (entity/icetombking.go applies it at his spawn, as a reload does).

His breath, brand and pulse are the recipe's kit (entity/icetombkit.go), not these rows. Refused when either row
exists, when "mythic nagafen" is missing, or when its melee is not the request's (a GM's change since). --undo deletes
both, refused when either changed since; exact. Report only by default; --apply in one transaction, a gm_audit line a
row, log icetomb_king_1210_log.

    python3 -E -s tools/icetomb_king_template_20261210.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import sqlite3
import sys
from datetime import datetime, timezone

RUN, LOG = "icetomb king template 20261210", "icetomb_king_1210_log"
DETAIL = ("jib board #1650 / work 3078 (jibrish 2026-12-10): The Named King fights as Mythic Lord Nagafen, every fire "
          "resist cold; tools/icetomb_king_template_20261210.py")
SOURCE_TEMPLATE = "mythic nagafen"
KING = "the named king"
# the request's figures for his melee, checked on the row copied (a GM's edit since refuses the copy)
ASKED = {"melee_pct": 100, "melee_fixed": 1463, "melee_min": 780, "special": "Critical Hit", "special_fixed": 4000,
         "special_every": 30.0, "special_jitter": 5.0, "proc_chance": 35, "proc_damage": 3600}
CHANGED = {"name": KING, "hp_pct": 100, "proc_resist": "CR", "proc_name": "Rimefire",
           "note": "work 3078 (jib #1650, jibrish 2026-12-10): The Named King as Mythic Lord Nagafen (a copy of "
                   "'mythic nagafen'), his proc cold; HP is the recipe's max_hp; breath, brand and pulse are the recipe's "
                   "kit (entity/icetombkit.go)",
           "source": "icetomb-king-20261210"}
PKS = {"classtemplates": ["name"], "npctemplate": ["name"]}


def now_s():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def rowd(db, tbl, where, args):
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where}", args)
    r = cur.fetchone()
    return None if r is None else dict(zip([c[0] for c in cur.description], r))


def ensure_log(db):
    db.execute(f"""CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY AUTOINCREMENT, run TEXT NOT NULL, tbl TEXT NOT NULL,
                   pk TEXT NOT NULL, after TEXT, at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
                   undone TEXT NOT NULL DEFAULT '')""")


def insert(db, now, tbl, vals):
    cols = list(vals)
    db.execute(f"INSERT INTO {tbl} ({', '.join(cols)}) VALUES ({', '.join('?' * len(cols))})", [vals[c] for c in cols])
    key = {k: vals[k] for k in PKS[tbl]}
    after = rowd(db, tbl, " AND ".join(f"{k} = ?" for k in key), list(key.values()))
    db.execute(f"INSERT INTO {LOG} (run, tbl, pk, after) VALUES (?, ?, ?, ?)",
               (RUN, tbl, json.dumps(key, sort_keys=True), json.dumps(after, sort_keys=True)))
    db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                  VALUES (?, 1, 'dab', 'tool', '', 'insert', ?, ?, NULL, ?, ?)""",
               (now, tbl, json.dumps(key), json.dumps(after, sort_keys=True), DETAIL))
    return after


def undo(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone():
        sys.exit("nothing applied: nothing done")
    rows = db.execute(f"SELECT seq, tbl, pk, after FROM {LOG} WHERE run = ? AND undone = '' ORDER BY seq DESC", (RUN,)).fetchall()
    if not rows:
        sys.exit("nothing applied: nothing done")
    for seq, tbl, pk, after in rows:
        key = json.loads(pk)
        cur = rowd(db, tbl, " AND ".join(f"{k} = ?" for k in key), list(key.values()))
        if cur is None or json.dumps(cur, sort_keys=True) != after:
            sys.exit(f"{tbl} {pk} changed since (a GM's edit?): nothing done")
    now = now_s()
    with db:
        for seq, tbl, pk, after in rows:
            key = json.loads(pk)
            db.execute(f"DELETE FROM {tbl} WHERE " + " AND ".join(f"{k} = ?" for k in key), list(key.values()))
            db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                          VALUES (?, 1, 'dab', 'tool', '', 'delete', ?, ?, ?, NULL, ?)""",
                       (now, tbl, pk, after, "undo of tools/icetomb_king_template_20261210.py"))
            db.execute(f"UPDATE {LOG} SET undone = ? WHERE seq = ?", (now, seq))
    print(f"undone: {len(rows)} rows")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", default="eqoa.db")
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    if a.undo:
        undo(db)
        return
    if db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone() and \
            db.execute(f"SELECT 1 FROM {LOG} WHERE run = ? AND undone = '' LIMIT 1", (RUN,)).fetchone():
        print("applied already: nothing done")
        return
    src = rowd(db, "classtemplates", "name = ?", (SOURCE_TEMPLATE,))
    if src is None:
        sys.exit(f"classtemplates {SOURCE_TEMPLATE!r} is missing (not the Heirloom shard?): nothing done")
    off = {k: (src[k], v) for k, v in ASKED.items() if src[k] != v}
    if off:
        sys.exit(f"{SOURCE_TEMPLATE!r} is not the request's (row, asked): {off}: nothing done")
    for tbl in ("classtemplates", "npctemplate"):
        if db.execute(f"SELECT 1 FROM {tbl} WHERE lower(name) = ?", (KING,)).fetchone():
            sys.exit(f"{tbl} {KING!r} exists already: nothing done")
    ensure_log(db)
    db.commit()
    now = now_s()
    db.execute("BEGIN")
    row = dict(src)
    row.update(CHANGED)
    t = insert(db, now, "classtemplates", row)
    u = insert(db, now, "npctemplate", {"name": KING, "template": KING, "note": CHANGED["note"], "source": CHANGED["source"]})
    print(f"classtemplates {KING!r}: class {t['class']}, hp_pct {t['hp_pct']}, melee_pct {t['melee_pct']}, melee_fixed "
          f"{t['melee_fixed']}, melee_min {t['melee_min']}, {t['special']} fixed {t['special_fixed']} every "
          f"{t['special_every']} s jitter {t['special_jitter']}, proc {t['proc_chance']}% {t['proc_damage']} "
          f"{t['proc_resist']} ({t['proc_name']}) (a copy of {SOURCE_TEMPLATE!r}, its proc {src['proc_resist']})")
    print(f"npctemplate {u['name']!r} -> {u['template']!r}")
    print("2 rows")
    if a.apply:
        db.commit()
        print("applied")
    else:
        db.rollback()
        print("(report only: --apply writes it)")


if __name__ == "__main__":
    main()
