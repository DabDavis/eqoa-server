"""Finish The Hunt's upper pool in a stopped shard DB before starting the new server.

Back up first. Without --apply the entire transaction is rehearsed and rolled back.
The four new lower spawns and the two original rhinos must already be present.
"""
import argparse
import json
import sqlite3
from contextlib import closing
from math import hypot
from pathlib import Path


NAME = "raging rhinoceros"
OLD = 104905
FIXED = 118691
# Land positions occupied by roaming wildlife. X, Y, Z, initial band seed, radius.
SITES = (
    (5561.668, 61.250, 10137.173, 48, 110),
    (5213.109, 65.328, 10291.260, 49, 115),
    (4669.792, 64.948, 10340.222, 50, 110),
    (4639.472, 67.375, 10950.531, 48, 115),
    (5105.151, 61.250, 11184.372, 49, 115),
)


def require(condition, message):
    if not condition:
        raise ValueError(message)


def population(db):
    return {r["id"]: r for r in db.execute(
        """SELECT n.*, w.radius FROM npcs n LEFT JOIN npcwander w ON w.npcid=n.id
           WHERE n.world=2 AND n.npc_name=? COLLATE NOCASE
             AND n.x_coord>=4000 AND n.x_coord<6000 AND n.z_coord>=10000 AND n.z_coord<12000""",
        (NAME,))}


def check(db, rows, complete):
    require(len(rows) == (11 if complete else 6), "unexpected Hunt rhino count")
    require(FIXED in rows and rows[FIXED]["npc_level"] == 46, "original 46 changed")
    require(OLD in rows and rows[OLD]["npc_level"] == (50 if complete else 56),
            "original upper rhino changed")
    require(sum(r["npc_level"] in (46, 47) for r in rows.values()) == 5, "lower count changed")
    require(db.execute("""SELECT 1 FROM npctemplate t JOIN classtemplates c ON t.template=c.name
                          JOIN npccharm a ON a.name=t.name WHERE t.name=? AND a.charmable=1
                          AND a.template='charm rhino' AND c.hp_pct=1638 AND c.special='Critical Hit'
                          AND c.special_damage=7.4 AND c.special_every=30""", (NAME,)).fetchone(),
            "combat or charm profile changed")
    if not complete:
        require(rows[OLD]["radius"] is None, "unexpected wander override")
        return
    upper = [r for r in rows.values() if r["npc_level"] in (48, 49, 50)]
    require(len(upper) == 6 and rows[OLD]["radius"] == 65, "unexpected upper pool")
    require({tuple(r[k] for k in ("x_coord", "y_coord", "z_coord", "npc_level", "radius"))
             for r in upper if r["id"] != OLD} == set(SITES), "upper placements changed")
    camps = list(db.execute("""SELECT x_coord,z_coord FROM npcs WHERE world=2 AND
        (npc_name LIKE '%kobold%' OR npc_name IN ('Augur Rurrg','Slayer Demaeog'))
        AND x_coord BETWEEN 3800 AND 6200 AND z_coord BETWEEN 9800 AND 12200"""))
    require(camps, "no kobold camps found")
    for r in rows.values():
        x, z = r["x_coord"], r["z_coord"]
        radius = r["radius"] if r["radius"] is not None else 70
        require(radius > 0 and min(hypot(x-a, z-b) for a, b in camps) >= radius + 50,
                f"wander too close to camp for {r['id']}")
        rule = db.execute("""SELECT see_invis FROM npcaggroplace WHERE world=2 AND npc_name=?
            AND see_invis>=0 AND (x-?)*(x-?)+(z-?)*(z-?)<=radius*radius
            ORDER BY radius LIMIT 1""", (NAME, x, x, z, z)).fetchone()
        require(rule and rule[0] == 1, f"missing see invisibility for {r['id']}")


def finish(db, apply=False):
    db.row_factory = sqlite3.Row
    db.execute("BEGIN IMMEDIATE")
    try:
        before = population(db)
        if len(before) == 11:
            check(db, before, True)
            return {"status": "already applied", "ids": sorted(before)}
        check(db, before, False)
        source = dict(before[OLD])
        for key in ("id", "radius"):
            del source[key]
        source.update(npc_id=0, dt_kill=None)
        columns = ",".join('"' + k.replace('"', '""') + '"' for k in source)
        marks = ",".join("?" for _ in source)
        db.execute("UPDATE npcs SET npc_level=50 WHERE id=? AND npc_level=56", (OLD,))
        wander = [(OLD, 65)]
        for x, y, z, seed, radius in SITES:
            source.update(x_coord=x, y_coord=y, z_coord=z, npc_level=seed)
            row = db.execute(f"INSERT INTO npcs ({columns}) VALUES ({marks})", tuple(source.values()))
            wander.append((row.lastrowid, radius))
        db.executemany("""INSERT INTO npcwander (npcid,radius,note,source)
                          VALUES (?,?,'The Hunt upper pool, clear of kobold camps','hunt_rhinos')""", wander)
        check(db, population(db), True)
        if apply:
            db.commit()
        return {"status": "applied" if apply else "dry run", "changed": OLD,
                "inserted": [i for i, _ in wander[1:]], "wander": wander}
    finally:
        db.rollback()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("database", type=Path)
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    with closing(sqlite3.connect(args.database.resolve().as_uri() + "?mode=rw", uri=True)) as conn:
        print(json.dumps(finish(conn, args.apply)))
