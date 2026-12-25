#!/usr/bin/env python3
"""The Giant Snowman of Freeport (the owner, 2026-12-25: "lets make a fake raid boss for freeport a giant
snowman that doesnt attack but aoes snowballs and the boss takes damage only from snowballs and dies after 4
million snowballs", "make it a trigger for gms").

Data for entity/snowboss.go, on one shard's database:
- tables snowboss and snowbosshits (made here too: a keep swap's before.sh runs before the new binary);
- an npcs row "Giant Snowman" (Snowgrin's body at size 10, unattackable) in Freeport's north plaza, with a
  title over its name;
- its season "Giant Snowman" (npcseason, gmseasons: off), so it stands nowhere until turned on;
- the GM trigger in slot 1 (the GM TEST menu's first TRIGGER line, #trigger 1, or the GM panel), which turns
  the season on and off.
Every row is written to gm_audit; --undo takes back what --apply wrote (and the hits counted since).

    snowman_20261225.py --db eqoa.db --apply | --undo
"""
import argparse, json, sqlite3, sys, time

NPC_ID = 9291450
NAME = "Giant Snowman"
SEASON = "Giant Snowman"
SNOWGRIN_MODEL = 1430376407  # 0x5541CFD7, CHAR.ESF's snowman: every client draws it
X, Y, Z, FACING = 25296.0, 54.1, 15728.0, 239  # open sand north of the tree, facing the plaza
SIZE = 10.0
SLOT = 1
NOTE = "the Giant Snowman (snowman_20261225.py)"
STEPS = [{"do": "season", "season": SEASON, "turn": "toggle",
          "text": "A giant snowman looms over Freeport's north plaza! Only snowballs can bring it down: "
                  "4,000,000 of them.",
          "offtext": "The giant snowman of Freeport is gone."}]

SCHEMA = """
CREATE TABLE IF NOT EXISTS snowboss (
    npc_id INTEGER PRIMARY KEY,
    needed INTEGER NOT NULL DEFAULT 4000000,
    taken  INTEGER NOT NULL DEFAULT 0,
    radius REAL    NOT NULL DEFAULT 45,
    every  REAL    NOT NULL DEFAULT 3,
    linger REAL    NOT NULL DEFAULT 180,
    melted INTEGER NOT NULL DEFAULT 0,
    round  INTEGER NOT NULL DEFAULT 1,
    season TEXT    NOT NULL DEFAULT '',
    note   TEXT    NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS snowbosshits (
    npc_id   INTEGER NOT NULL,
    round    INTEGER NOT NULL,
    serverid INTEGER NOT NULL,
    name     TEXT    NOT NULL DEFAULT '',
    hits     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (npc_id, round, serverid)
);
"""


def now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def audit(db, action, table, key, before, after):
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 1, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)",
               (now(), action, table, str(key), json.dumps(before) if before else None,
                json.dumps(after) if after else None, NOTE))


def insert(db, table, row, key):
    cols = ",".join(row)
    db.execute(f"INSERT INTO {table} ({cols}) VALUES ({','.join('?' * len(row))})", list(row.values()))
    audit(db, "insert", table, key, None, row)


def apply(db):
    db.executescript(SCHEMA)
    db.execute("BEGIN IMMEDIATE")
    for sql, args, what in (
            ("SELECT count(*) FROM npcs WHERE id = ? OR npc_name = ?", (NPC_ID, NAME), "the NPC"),
            ("SELECT count(*) FROM gmtriggers WHERE slot = ?", (SLOT,), f"trigger slot {SLOT}"),
            ("SELECT count(*) FROM npcseason WHERE name = ? OR season = ?", (NAME, SEASON), "the season's NPC"),
            ("SELECT count(*) FROM gmseasons WHERE name = ?", (SEASON,), "the season"),
            ("SELECT count(*) FROM npctitle WHERE npcid = ?", (NPC_ID,), "a title"),
            ("SELECT count(*) FROM snowboss WHERE npc_id = ?", (NPC_ID,), "the boss")):
        if db.execute(sql, args).fetchone()[0]:
            raise SystemExit(f"{what} is there already: nothing written")
    cur = db.execute("SELECT * FROM npcs WHERE npc_name = 'Holiday Elf'")  # an unattackable, selectable NPC's row
    names = [d[0] for d in cur.description]
    base = cur.fetchone()
    if base is None:
        raise SystemExit("no Holiday Elf to copy: nothing written")
    npc = dict(zip(names, base))
    npc.update(id=NPC_ID, npc_id=NPC_ID, npc_name=NAME, world=0, x_coord=X, y_coord=Y, z_coord=Z, facing=FACING,
               modelid=SNOWGRIN_MODEL, size=SIZE, npc_level=60, npc_type=128, primary_weapon=0,
               secondary_weapon=0, shield=0)
    insert(db, "npcs", npc, NPC_ID)
    insert(db, "npctitle", {"npcid": NPC_ID, "title": "Only snowballs can hurt it", "note": NOTE, "source": "gm"},
           NPC_ID)
    insert(db, "npcseason", {"name": NAME, "season": SEASON, "note": NOTE, "source": "gm"}, NAME)
    insert(db, "gmseasons", {"name": SEASON, "active": 0, "changed": now(), "by": "dab", "note": NOTE}, SEASON)
    insert(db, "snowboss", {"npc_id": NPC_ID, "needed": 4000000, "taken": 0, "radius": 45, "every": 3,
                            "linger": 180, "melted": 0, "round": 1, "season": SEASON, "note": NOTE}, NPC_ID)
    insert(db, "gmtriggers", {"slot": SLOT, "name": NAME, "enabled": 1, "scope": "all", "radius": 0, "world": 0,
                              "x": X, "y": Y, "z": Z, "steps": json.dumps(STEPS),
                              "notes": NOTE + ": brings it out, or sends it away (its count kept)"}, SLOT)
    db.commit()
    print("applied: the Giant Snowman (npcs %d), its season (off), trigger slot %d" % (NPC_ID, SLOT))


def undo(db):
    db.execute("BEGIN IMMEDIATE")
    for table, where, args, key in (
            ("gmtriggers", "slot = ? AND name = ?", (SLOT, NAME), SLOT),
            ("snowboss", "npc_id = ?", (NPC_ID,), NPC_ID),
            ("snowbosshits", "npc_id = ?", (NPC_ID,), NPC_ID),
            ("gmseasons", "name = ?", (SEASON,), SEASON),
            ("npcseason", "name = ?", (NAME,), NAME),
            ("npctitle", "npcid = ?", (NPC_ID,), NPC_ID),
            ("npcs", "id = ? AND npc_name = ?", (NPC_ID, NAME), NPC_ID)):
        n = db.execute(f"DELETE FROM {table} WHERE {where}", args).rowcount
        if n:
            audit(db, "delete", table, key, {"rows": n}, None)
    db.commit()
    print("undone")


ap = argparse.ArgumentParser()
ap.add_argument("--db", required=True)
g = ap.add_mutually_exclusive_group(required=True)
g.add_argument("--apply", action="store_true")
g.add_argument("--undo", action="store_true")
a = ap.parse_args()
db = sqlite3.connect(a.db, timeout=20, isolation_level=None)
try:
    apply(db) if a.apply else undo(db)
finally:
    db.close()
