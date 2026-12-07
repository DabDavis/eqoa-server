#!/usr/bin/env python3
"""The "top modifiers" loot categories' rate (jibrish, 2026-12-07, board jib #1251 item 32, #970; Heirloom petition 3955,
Lonewulf): "The entire heartsblood alloy pool should only go down to dropping 1 in every 175 mobs at 60 (cap), with level
30 about 1 in every 250 from this pool". The pool is the six top modifiers (Heartsblood Alloy, Heartsblood Alloy Studs,
Mindflow Crystals, Mindflow Thread, Negative Energy Stone, Viscous Vampire Blood); the top gems are unchanged.

The chance a kill of the categories "top modifiers 30" .. "top modifiers 59" and "top modifiers 60+", every profile of the
active preset: 1 / (250 - 2.5 x (level - 30)), so 1 in 250 at 30, 225 at 40, 200 at 50, 177.5 at 59 and 175 at 60+ (was
1 / (200 - 5 x (level - 30)) and 1 in 50 at 60+). A row is changed only from the old figure; loot rates are read at each
corpse, so the change is at once. gm_audit a row; --undo puts the old figures back.

    top_modifiers_rate_20261207.py --db PATH [--apply | --undo]
"""
import argparse, json, sqlite3, sys, time

WHY = "jib board #1251 item 32 (jibrish 2026-12-07, #970): top modifiers 1 in 250 at 30 to 1 in 175 at 60+"


def level(cat):
    return 60 if cat.endswith("60+") else int(cat.rsplit(" ", 1)[1])


def old(L):
    return 1 / 50 if L >= 60 else 1 / (200 - 5 * (L - 30))


def new(L):
    return 1 / 175 if L >= 60 else 1 / (250 - 2.5 * (L - 30))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    frm, to = (new, old) if a.undo else (old, new)
    rows = db.execute("""SELECT r.rowid, r.preset, r.profile, r.category, r.rate FROM lootrate r JOIN lootpreset p
                         ON p.name = r.preset AND p.active = 1 WHERE r.category GLOB 'top modifiers *' ORDER BY r.category, r.profile""").fetchall()
    todo, done, odd = [], 0, []
    for rid, pre, prof, cat, rate in rows:
        L = level(cat)
        if abs(rate - frm(L)) < 1e-9:
            todo.append((rid, pre, prof, cat, rate, to(L)))
        elif abs(rate - to(L)) < 1e-9:
            done += 1
        else:
            odd.append((prof, cat, rate))
    if odd:
        print(f"left as they are (neither figure): {odd}")
    seen = set()
    for t in todo:
        if t[3] not in seen:
            seen.add(t[3])
            print(f"  {t[3]:18} 1 in {1 / t[4]:6.1f} -> 1 in {1 / t[5]:6.1f}")
    print(f"{len(todo)} rows to change, {done} done already")
    if not (a.apply or a.undo) or not todo:
        print("(dry run)" if todo else "nothing to do")
        return
    now = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    with db:
        for rid, pre, prof, cat, rate, nr in todo:
            db.execute("UPDATE lootrate SET rate = ? WHERE rowid = ?", (nr, rid))
            db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                          VALUES (?, 1, 'dab', 'tool', '', 'update', 'lootrate', ?, ?, ?, ?)""",
                       (now, json.dumps({"preset": pre, "profile": prof, "category": cat}), json.dumps({"rate": rate}),
                        json.dumps({"rate": nr}), WHY + (" (undo)" if a.undo else "")))
    print("undone" if a.undo else "applied")


if __name__ == "__main__":
    main()
