#!/usr/bin/env python3
"""Chardith's Ritual Arena: Lord Chardith's fight in an instanced copy of his ritual room, for testing (Live petition
6017, Garrak: a test spawn of Chardith; work board #3077; the owner, 2026-12-10: "Instanced copy", a Chardith arena on
the Test Heroic Raids board as Icetomb's, each party its own copy, Heirloom only).

The open world's Lord Chardith (row 114277, Takish'Hiz) stands out of the world (npcspawnonly "lord chardith") until
Doombringer Koradin's ritual raises him (quests 100911/100926/100950, step 9's start). His arena is the ritual room's
zone as a world of its own (tools/worlds/chardith.json, world 21: TUNARIA.ESF zone 146, cell (9, 13); its dungeon
"chardith", via the Test Heroic Raids board), and each party's instance stands up a copy of every row of world 21 in
the dungeon's box at its opening (entity/dungeons.go's dungeonOpenLocked). This writes those rows:

  - npcs, world 21: a copy of row 114277 at his own spot, named "Echo of Lord Chardith": his look (model, size,
    weapons), his level (52) and his place. Not his name: every Chardith quest's loot step 9 takes a "Lord Chardith"
    anywhere (handlers/quests.go's stepKill, target and no place), so a copy of that name would drop the bone of
    Chardith in every test (and ahead to anyone). Under its own name it credits no quest and has none of his
    name's loot (lootpool/lootcreature "lord chardith": the trash seed); its corpse is the template's and the
    world's default.
  - npctemplate "#<row>" -> "lord chardith": his Heirloom fight as it is now (classtemplates "lord chardith": hp 547%,
    melee 200%, the AoE 908033 every 30 s and the lifedrain 760381 at 175% every 20 s, Critical Hit; petition 4260,
    work #3015). A row's template comes before its name's (entity/classtemplate.go's namedTemplateLocked).
  - npcclass "echo of lord chardith" -> 0, as "lord chardith" (his swing is a warrior's).
  - npcs, world 21: a Dungeon Warden beside the entrance, a copy of the Mythic Nagafen island's (world 18, row 198635):
    the way out of an instance, as the other raid arenas'.

Nothing of the open world changes: no quest, trigger or world 0 row is touched. The server reads these rows at its
start: run it in a keep restart's before.sh with world 21 (worlds/world21.ESF, world21.json, worlds/ground/21.*) in
place and 21 in world.server_worlds and world.dungeons.worlds. Refused when applied already, when world 21 has rows,
or when a row it copies is missing or moved; --undo deletes every row it wrote, refused when one changed since (a
GM's edit); exact. Report only by default; --apply in one transaction, a gm_audit line a row, log chardith_arena_1210_log.

    python3 -E -s tools/chardith_arena_20261210.py --db eqoa.db [--apply | --undo]
"""
import argparse
import importlib.util
import json
import math
import os
import sqlite3
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
_spec = importlib.util.spec_from_file_location("dungeons_base", os.path.join(HERE, "dungeons_20261112.py"))
base = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(base)

RUN, LOG = "chardith arena 20261210", "chardith_arena_1210_log"
DETAIL = ("Live petition 6017 (Garrak), work board #3077, the owner 2026-12-10: Chardith's Ritual Arena, an instanced "
          "test copy of his fight on the Test Heroic Raids board; tools/chardith_arena_20261210.py")
WORLD = 21
CHARDITH_ROW = 114277
CHARDITH_AT = (19507.9, 27393.6)
ECHO = "Echo of Lord Chardith"
TEMPLATE = "lord chardith"
WARDEN_ROW = 198635  # the Mythic Nagafen island's warden (world 18)
WARDEN_NAME = "Dungeon Warden"
ENTRANCE = (19507.5, 40.08, 27476.0)
WARDEN_AT = (19501.0, 40.08, 27478.0)  # beside the entrance, off the way to Chardith

base.PKS.setdefault("npcclass", ["name"])


def wrote(db, now, tbl, key):
    """Log and audit a row just inserted (key: its primary key's columns)."""
    where = " AND ".join(f"{k} = ?" for k in key)
    after = base.rowd(db, tbl, where, list(key.values()))
    db.execute(f"INSERT INTO {LOG} (run, tbl, pk, after) VALUES (?, ?, ?, ?)",
               (RUN, tbl, json.dumps(key, sort_keys=True), json.dumps(after, sort_keys=True)))
    db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                  VALUES (?, 1, 'dab', 'tool', '', 'insert', ?, ?, NULL, ?, ?)""",
               (now, tbl, json.dumps(key), json.dumps(after, sort_keys=True), DETAIL))


def insert(db, now, tbl, vals):
    cols = list(vals)
    db.execute(f"INSERT INTO {tbl} ({', '.join(cols)}) VALUES ({', '.join('?' * len(cols))})", [vals[c] for c in cols])
    wrote(db, now, tbl, {k: vals[k] for k in base.PKS[tbl]})


def copy_npc(db, cols, row_id):
    db.execute(f"INSERT INTO npcs ({', '.join(cols)}) SELECT {', '.join(cols)} FROM npcs WHERE id = ?", (row_id,))
    return db.execute("SELECT last_insert_rowid()").fetchone()[0]


def ensure_log(db):
    db.execute(f"""CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY AUTOINCREMENT, run TEXT NOT NULL, tbl TEXT NOT NULL,
                   pk TEXT NOT NULL, after TEXT, at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
                   undone TEXT NOT NULL DEFAULT '')""")


def undo(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone():
        sys.exit("nothing applied: nothing done")
    rows = db.execute(f"SELECT seq, tbl, pk, after FROM {LOG} WHERE run = ? AND undone = '' ORDER BY seq DESC", (RUN,)).fetchall()
    if not rows:
        sys.exit("nothing applied: nothing done")
    for seq, tbl, pk, after in rows:
        key = json.loads(pk)
        cur = base.rowd(db, tbl, " AND ".join(f"{k} = ?" for k in key), list(key.values()))
        if cur is None or json.dumps(cur, sort_keys=True) != after:
            sys.exit(f"{tbl} {pk} changed since (a GM's edit?): nothing done")
    now = base.now_s()
    with db:
        for seq, tbl, pk, after in rows:
            key = json.loads(pk)
            db.execute(f"DELETE FROM {tbl} WHERE " + " AND ".join(f"{k} = ?" for k in key), list(key.values()))
            db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                          VALUES (?, 1, 'dab', 'tool', '', 'delete', ?, ?, ?, NULL, ?)""",
                       (now, tbl, pk, after, "undo of tools/chardith_arena_20261210.py"))
            db.execute(f"UPDATE {LOG} SET undone = ? WHERE seq = ?", (now, seq))
        db.execute("UPDATE sqlite_sequence SET seq = (SELECT MAX(id) FROM npcs) WHERE name = 'npcs'")
    print(f"undone: {len(rows)} rows")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", default="eqoa.db")
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    db.row_factory = None
    if a.undo:
        undo(db)
        return
    if db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone() and \
            db.execute(f"SELECT 1 FROM {LOG} WHERE run = ? AND undone = '' LIMIT 1", (RUN,)).fetchone():
        print("applied already: nothing done")
        return
    if not db.execute("SELECT 1 FROM classtemplates WHERE name = ?", (TEMPLATE,)).fetchone():
        sys.exit(f"classtemplates {TEMPLATE!r} is missing (not the Heirloom shard?): nothing done")
    n = db.execute("SELECT count(*) FROM npcs WHERE world = ?", (WORLD,)).fetchone()[0]
    if n:
        sys.exit(f"world {WORLD} has {n} npcs rows already: nothing done")
    c = base.rowd(db, "npcs", "id = ?", (CHARDITH_ROW,))
    if c is None or c["npc_name"] != "Lord Chardith" or c["world"] != 0 or \
            math.hypot(c["x_coord"] - CHARDITH_AT[0], c["z_coord"] - CHARDITH_AT[1]) > 5:
        sys.exit(f"npcs {CHARDITH_ROW} is not Lord Chardith at {CHARDITH_AT} in world 0: nothing done")
    w = base.rowd(db, "npcs", "id = ?", (WARDEN_ROW,))
    if w is None or w["npc_name"] != WARDEN_NAME:
        sys.exit(f"npcs {WARDEN_ROW} is not a {WARDEN_NAME}: nothing done")
    for tbl, col, key in (("npcclass", "name", ECHO.lower()), ("npctemplate", "name", None)):
        if key and db.execute(f"SELECT 1 FROM {tbl} WHERE lower({col}) = ?", (key,)).fetchone():
            sys.exit(f"{tbl} {key!r} exists already: nothing done")
    if db.execute("SELECT 1 FROM npcs WHERE lower(npc_name) = ?", (ECHO.lower(),)).fetchone():
        sys.exit(f"an npcs row named {ECHO!r} exists already: nothing done")
    cls = db.execute("SELECT class FROM npcclass WHERE lower(name) = ?", (TEMPLATE,)).fetchone()
    cls = 0 if cls is None else cls[0]
    ensure_log(db)
    db.commit()
    now = base.now_s()
    cols = [r[1] for r in db.execute("PRAGMA table_info(npcs)") if r[1] != "id"]
    db.execute("BEGIN")
    eid = copy_npc(db, cols, CHARDITH_ROW)
    db.execute("UPDATE npcs SET world = ?, npc_name = ?, npc_id = 0, dt_kill = NULL WHERE id = ?", (WORLD, ECHO, eid))
    wrote(db, now, "npcs", {"id": eid})
    if db.execute("SELECT 1 FROM npctemplate WHERE name = ?", (f"#{eid}",)).fetchone():
        sys.exit(f"npctemplate '#{eid}' exists already: nothing done")
    insert(db, now, "npctemplate", {"name": f"#{eid}", "template": TEMPLATE,
                                    "note": f"Chardith's Ritual Arena (world {WORLD}): Lord Chardith's fight on his echo, a copy of row {CHARDITH_ROW}",
                                    "source": RUN})
    insert(db, now, "npcclass", {"name": ECHO.lower(), "class": cls, "source": RUN})
    wid = copy_npc(db, cols, WARDEN_ROW)
    db.execute("UPDATE npcs SET world = ?, x_coord = ?, y_coord = ?, z_coord = ?, facing = ?, npc_id = 0 WHERE id = ?",
               (WORLD, *WARDEN_AT, base.facing_byte(WARDEN_AT[0], WARDEN_AT[2], ENTRANCE[0], ENTRANCE[2]), wid))
    wrote(db, now, "npcs", {"id": wid})
    e = base.rowd(db, "npcs", "id = ?", (eid,))
    print(f"npcs {eid}: {ECHO}, world {WORLD} at ({e['x_coord']:.1f}, {e['y_coord']:.2f}, {e['z_coord']:.1f}) facing "
          f"{e['facing']}, level {e['npc_level']}, model {e['modelid']}, size {e['size']} (a copy of row {CHARDITH_ROW})")
    print(f"npctemplate '#{eid}' -> {TEMPLATE!r}; npcclass {ECHO.lower()!r} -> {cls}")
    print(f"npcs {wid}: {WARDEN_NAME}, world {WORLD} at {WARDEN_AT} (a copy of row {WARDEN_ROW})")
    n = db.execute(f"SELECT count(*) FROM {LOG} WHERE run = ? AND undone = ''", (RUN,)).fetchone()[0]
    print(f"{n} rows")
    if a.apply:
        db.commit()
        print("applied")
    else:
        db.rollback()
        print("(report only: --apply writes it)")


if __name__ == "__main__":
    main()
