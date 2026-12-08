#!/usr/bin/env python3
"""Summoned pets' melee to a mark by level (jibrish, 2026-12-07, board jib #1241 item 6; Live petition 5864, Jibsha):
"A summoned pet at level 39 should land about 100-150 a hit on level-appropriate creatures ... Scale the other summoned
pets under 50 to the same mark for their level. Leave charmed pets, mercenaries and creatures alone. Both shards."

The mark: round(125 * L / 39) a hit at the pet's level L, on an even-con creature, every other figure as it is (balancesim
-pets -petalone, 12 fights; a pet whose spell's level is above its row's measured at the spell's level). A row measuring
above 1.2 x its mark has its petstats.melee_pct scaled by mark / measured; rows at or under it are kept, and so are the
rows set below 100 by the new-player balance (levels 1-8, balance-new-players-20261104: the mark's line through zero would
leave them nothing) and the familiars (no melee measured). Both shards measured the same; the plan is below. A merc's own
summon shares these rows. Pets are read at the restart. gm_audit a row; --undo puts each row's melee_pct back.

    pet_melee_mark_20261207.py --db PATH [--apply | --undo]
"""
import argparse, json, sqlite3, sys, time

WHY = "jib board #1241 item 6 (jibrish 2026-12-07): summoned pets' melee to round(125*L/39) a hit"
# spellid, pet, level measured at, melee_pct before, after, hit measured before, mark
PLAN = [
    (700103, 'Kindred Spirit', 8, 100, 26, 100, 26),
    (700108, 'Lumbering Bones', 10, 100, 26, 124, 32),
    (700186, 'Feral Spirit', 12, 100, 34, 111, 38),
    (700893, 'Lesser Guardian', 12, 100, 34, 111, 38),
    (700150, 'Hulking Bones', 13, 100, 29, 144, 42),
    (526, "Shalee's Animation", 13, 200, 37, 226, 42),
    (657, 'Earth Elementalkin', 16, 100, 37, 137, 51),
    (700230, 'Wilting Flesh', 16, 100, 30, 172, 51),
    (700891, "Gymon's Animation", 17, 200, 42, 257, 54),
    (700217, 'Spiritual Guide', 18, 100, 30, 196, 58),
    (914, 'Decaying Flesh', 20, 100, 32, 197, 64),
    (542, 'Clay Golem', 21, 200, 48, 279, 67),
    (918, 'Decaying Flesh', 22, 100, 32, 220, 71),
    (700302, 'Companion Spirit', 24, 100, 34, 224, 77),
    (900672, 'Earth Elementalkin', 24, 100, 57, 135, 77),
    (300675, 'Fire Elementalkin', 24, 100, 37, 208, 77),
    (925, 'Rotting Flesh', 24, 100, 35, 223, 77),
    (700929, 'Earthen Golem', 25, 200, 49, 329, 80),
    (700934, 'Guardian', 27, 100, 32, 274, 87),
    (932, 'Rotting Flesh', 27, 100, 33, 265, 87),
    (700345, 'Spiritual Guard', 27, 100, 33, 265, 87),
    (900682, 'Earth Elementalkin', 29, 100, 60, 154, 93),
    (900683, 'Fire Elementalkin', 29, 100, 36, 259, 93),
    (936, 'Putrid Flesh', 30, 100, 32, 303, 96),
    (566, 'Stone Golem', 30, 200, 58, 333, 96),
    (939, 'Putrid Flesh', 32, 100, 31, 331, 103),
    (693, 'Earth Elemental', 34, 100, 65, 167, 109),
    (760383, 'Fire Elemental', 34, 100, 36, 304, 109),
    (900696, 'Fire Elemental', 34, 100, 36, 304, 109),
    (942, 'Preserved Flesh', 34, 100, 33, 326, 109),
    (700447, 'Vigilant Spirit', 34, 100, 36, 304, 109),
    (700973, 'Ferrous Golem', 35, 200, 60, 374, 112),
    (700977, 'Greater Guardian', 36, 100, 35, 329, 115),
    (950, 'Preserved Flesh', 36, 100, 34, 338, 115),
    (700472, 'Spiritual Hunter', 37, 100, 36, 330, 119),
    (900704, 'Earth Elemental', 39, 100, 71, 175, 125),
    (900705, 'Fire Elemental', 39, 100, 38, 329, 125),
    (907300, 'Fire Elemental', 39, 100, 33, 376, 125),
    (955, 'Howling Death', 39, 100, 38, 326, 125),
    (586, 'Iron Golem', 40, 200, 66, 388, 128),
    (956, 'Howling Death', 42, 100, 21, 629, 135),
    (700607, 'Frenzied Spirit', 43, 100, 47, 296, 138),
    (900715, 'Earth Elemental', 44, 100, 76, 186, 141),
    (717, 'Fire Elemental', 44, 100, 44, 322, 141),
    (963, 'Ancient Death', 45, 100, 35, 411, 144),
    (591, 'Blade Swarm', 45, 200, 71, 406, 144),
    (701022, 'Elder Guardian', 45, 100, 45, 320, 144),
    (700648, 'Spiritual Warrior', 45, 100, 45, 320, 144),
    (900723, 'Greater Efreet', 46, 100, 46, 321, 147),
    (973, 'Ancient Death', 47, 100, 20, 746, 151),
    (700647, 'Spiritual Slayer', 47, 100, 44, 345, 151),
    (701037, 'Efreet', 49, 100, 49, 320, 157),
    (700736, 'Swarming Bones', 49, 100, 31, 499, 157),
]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    frm, to = (4, 3) if a.undo else (3, 4)
    todo, bad = [], []
    for p in PLAN:
        r = db.execute("SELECT name, melee_pct FROM petstats WHERE spellid = ?", (p[0],)).fetchone()
        if r is None or r[1] not in (p[frm], p[to]):
            bad.append((p[0], p[1], r))
        elif r[1] == p[frm]:
            todo.append(p)
    if bad:
        sys.exit(f"rows not as planned, nothing done: {bad}")
    for p in todo:
        print(f"{p[0]:>7} {p[1]:28} L{p[2]:<3} melee_pct {p[frm]} -> {p[to]}")
    print(f"{len(todo)} rows, {len(PLAN) - len(todo)} already done")
    if not (a.apply or a.undo):
        print("(dry run)")
        return
    now = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    with db:
        for p in todo:
            db.execute("UPDATE petstats SET melee_pct = ? WHERE spellid = ?", (p[to], p[0]))
            db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                          VALUES (?, 1, 'dab', 'tool', '', 'update', 'petstats', ?, ?, ?, ?)""",
                       (now, json.dumps({"spellid": p[0]}), json.dumps({"melee_pct": p[frm]}), json.dumps({"melee_pct": p[to]}),
                        WHY + (" (undo)" if a.undo else f": {p[1]} L{p[2]} measured {p[5]} a hit, mark {p[6]}")))
    print("undone" if a.undo else "applied")


if __name__ == "__main__":
    main()
