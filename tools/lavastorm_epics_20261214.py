#!/usr/bin/env python3
"""Activate or undo #3228 on the offline Live Vanilla database after code deployment.

Keep the server stopped in maintenance from preflight through verification. Run
with --vanilla --server-stopped --matching-build-deployed for read-only preflight.
Add --apply --backup PATH to activate, or --undo --backup PATH to reverse the
change while the same code is still deployed. Restart only after verification.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import sqlite3
import sys


MEGA = {101068: "Ruddish the Devout", 101077: "Ozmo da Basher"}
AKTANA = {101058: "Magi'Kot", 101087: "Rashiroz the Rogue"}
QUEST_IDS = tuple(sorted(MEGA.keys() | AKTANA.keys()))
NPC_IDS = {
    "gargoyle patroller": (121428, 121429, 121430, 121431, 121432),
    "fire imp protector": (121433,),
    "megametamilipizon": (122685,),
}
GATES = tuple((name, "Quest-gated Lavastorm epic encounter", "#3228") for name in NPC_IDS)
ORES = "701131, 701132, 701133"
STEP_COLUMNS = ("step, kind, target, npcid, items, count, chance, world, x, y, z, "
                "radius, events, rewarditems")
SCOPE = "(?, ?, ?, ?)"


class PreconditionError(RuntimeError):
    pass


def require(condition, message):
    if not condition:
        raise PreconditionError(message)


def popup(message):
    return json.dumps([{"on": "done", "do": "popup", "text": message}], separators=(",", ":"))


OLD_MEGA_POPUP = popup(
    "The ores melt into the lava. It boils, and something vast and many-legged climbs out of it: the Megametamilipizon!")
NEW_MEGA_POPUP = popup("The ores melt into the lava. It boils, and a brood of millipedes climbs out.")
HEART_POPUP = popup(
    "The statue takes the heart and stirs. Round the mountain to the north, gargoyle patrollers wake.")
BRAIN_POPUP = popup("The statue cracks open. Aktana the Flamekissed steps out, burning!")
AKTANA_SPAWN = ('[{"on":"start","do":"spawn","npc":"Aktana the Flamekissed","hostile":true,'
                '"group":true,"minutes":30,"world":3,"x":7682,"y":54.125,"z":4782}]')


def ordinary(step, kind, target, item, chance=0, events=""):
    return (step, kind, target, 0, item, 1, chance, 0, 0, 0, 0, 15, events, "")


def expected_steps(quest, activated):
    if quest in MEGA:
        ores = ORES if activated or quest == 101077 else ""
        return [
            *(ordinary(step, "loot", "fire basilisk", str(701130 + step), 0.7)
              for step in (1, 2, 3)),
            (4, "reach", "", 0, ores, 1, 0, 3, 7200, 0, 4685, 45,
             NEW_MEGA_POPUP if activated else OLD_MEGA_POPUP, ""),
            ordinary(5, "loot", "Megametamilipizon", "701134", 1),
            ordinary(6, "give", MEGA[quest], "701134"),
        ]
    return [
        ordinary(1, "loot", "animated lava", "701135", 0.05),
        (2, "reach", "", 0, "701135" if activated else "", 1, 0, 3,
         7677.92, 0, 4788.25, 40, HEART_POPUP, ""),
        ordinary(3, "loot", "fire imp protector", "701136", 1),
        (4, "reach", "", 0, "701136" if activated else "", 1, 0, 3,
         7677.92, 0, 4788.25, 40, BRAIN_POPUP, ""),
        ordinary(5, "loot", "Aktana the Flamekissed", "701137", 1, AKTANA_SPAWN),
    ]


def normalized(column):
    return f"trim(rtrim(lower(trim({column})), '$'))"


def check_state(db, activated):
    require(db.execute("SELECT 1 FROM itemascended LIMIT 1").fetchone() is None,
            "Ascended links detected. Refusing this non-Vanilla database.")
    for table, condition in (("charquests", "AND (step <> 0 OR done <> 1)"), ("charquestresume", "")):
        count = db.execute(f"SELECT count(*) FROM {table} WHERE questid IN {SCOPE} {condition}",
                           QUEST_IDS).fetchone()[0]
        require(count == 0, f"{count} affected progress record(s) in {table}; resolve before retrying.")

    npc_keys = dict(NPC_IDS)
    ids = sorted(npc for group in NPC_IDS.values() for npc in group)
    key_sql = normalized("npc_name")
    rows = db.execute(f"SELECT id, {key_sql}, world FROM npcs "
                      f"WHERE {key_sql} IN (?, ?, ?) OR id IN (?, ?, ?, ?, ?, ?, ?)",
                      (*npc_keys, *ids)).fetchall()
    expected = {(npc, name, 3) for name, group in NPC_IDS.items() for npc in group}
    require(len(rows) == len(expected) and set(rows) == expected,
            "World 3 NPC identities or name uniqueness changed.")
    require(db.execute("SELECT count(*) FROM npcstands WHERE npc_row IN (?,?,?,?,?,?,?)",
                       ids).fetchone()[0] == 0, "A standing exception would defeat the spawn gates.")

    gate_keys = (*npc_keys, *(f"#{npc}" for npc in ids))
    marks = ", ".join("?" for _ in gate_keys)
    gates = db.execute(f"SELECT name, note, source FROM npcspawnonly "
                       f"WHERE {normalized('name')} IN ({marks})", gate_keys).fetchall()
    require(sorted(gates) == (sorted(GATES) if activated else []),
            "Existing spawn-only gates do not match the expected state.")
    require(db.execute(f"SELECT count(*) FROM npcdeath WHERE {normalized('name')} IN ({marks})",
                       gate_keys).fetchone()[0] == 0, "A conflicting NPC death trigger exists.")

    for quest in QUEST_IDS:
        flags = db.execute(
            "SELECT name, enabled, repeatable, minlevel, maxlevel, giver FROM quests WHERE questid=?",
            (quest,)).fetchone()
        title = "The Megametamilipizon" if quest in MEGA else "Aktana the Flamekissed"
        giver = (MEGA | AKTANA)[quest]
        require(flags == (title, 1, 0, 60, 60, giver), f"Quest {quest} header differs from Live preflight.")
        steps = db.execute(f"SELECT {STEP_COLUMNS} FROM queststeps WHERE questid=? ORDER BY step",
                           (quest,)).fetchall()
        want = expected_steps(quest, activated)
        if quest in AKTANA:
            # The release capture ends at the boss loot. Check the soul hand-in's
            # target and cost, and include its entire row in the undo fingerprint.
            require(len(steps) == 6 and steps[-1][:6] == (6, "give", giver, 0, "701137", 1),
                    f"Quest {quest} soul hand-in differs.")
            steps = steps[:5]
        require(steps == want, f"Quest {quest} steps differ from the expected {'active' if activated else 'original'} state.")
    require(db.execute(f"SELECT count(*) FROM queststeps WHERE questid IN {SCOPE} "
                       "AND kind='reach' AND (tunar<>0 OR height<>0)", QUEST_IDS).fetchone()[0] == 0,
            "A reach step has an unexpected tunar cost or height constraint.")


def step_changes(activated):
    for quest in QUEST_IDS:
        steps = (4,) if quest in MEGA else (2, 4)
        for step in steps:
            row = expected_steps(quest, activated)[step - 1]
            yield quest, step, row[4], row[12]


def digest(value):
    return hashlib.sha256(json.dumps(value, separators=(",", ":")).encode()).hexdigest()


def fingerprint(db, projected=None):
    # Hash public gameplay configuration. Never read or back up character rows.
    quests = db.execute(f"SELECT * FROM quests WHERE questid IN {SCOPE} ORDER BY questid",
                        QUEST_IDS).fetchall()
    steps = db.execute(f"SELECT * FROM queststeps WHERE questid IN {SCOPE} ORDER BY questid, step",
                       QUEST_IDS)
    columns = [column[0] for column in steps.description]
    rows = [list(row) for row in steps]
    if projected is not None:
        quest_col, step_col, item_col, event_col = map(columns.index, ("questid", "step", "items", "events"))
        by_key = {(row[quest_col], row[step_col]): row for row in rows}
        for quest, step, items, events in step_changes(projected):
            row = by_key[quest, step]
            row[item_col] = items
            row[event_col] = events
    return digest([quests, rows])


def change(db, activated):
    for quest, step, items, events in step_changes(activated):
        updated = db.execute("UPDATE queststeps SET items=?, events=? WHERE questid=? AND step=?",
                             (items, events, quest, step))
        require(updated.rowcount == 1, f"Quest {quest} step {step} was not updated exactly once.")
    if activated:
        db.executemany("INSERT INTO npcspawnonly (name, note, source) VALUES (?, ?, ?)", GATES)
    else:
        db.executemany("DELETE FROM npcspawnonly WHERE name=? AND note=? AND source=?", GATES)


def save_receipt(path, receipt):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as stream:
        json.dump(receipt, stream, indent=2)
        stream.write("\n")
        stream.flush()
        os.fsync(stream.fileno())


def run(args):
    path = args.database.resolve(strict=True)
    require(path.is_file(), "Database must be an existing file.")
    write = args.apply or args.undo
    db = sqlite3.connect(f"{path.as_uri()}?mode={'rw' if write else 'ro'}", uri=True,
                         isolation_level=None, timeout=0)
    try:
        db.execute("BEGIN EXCLUSIVE" if write else "BEGIN")
        check_state(db, activated=args.undo)
        if not write:
            db.rollback()
            return "Preflight passed. Dry-run, zero rows changed."

        stat = path.stat()
        identity = digest([str(path), stat.st_dev, stat.st_ino])
        current = fingerprint(db)
        if args.undo:
            require(args.backup.is_file() and args.backup.stat().st_size <= 4096,
                    "Undo requires the activation receipt.")
            receipt = json.loads(args.backup.read_text(encoding="utf-8"))
            require(isinstance(receipt, dict) and receipt.get("release") == 3228
                    and receipt.get("database") == identity,
                    "Activation receipt belongs to a different release or database.")
            require(receipt.get("after") == current, "Scoped quest configuration drifted after activation.")

        projected = fingerprint(db, projected=args.apply)
        change(db, activated=args.apply)
        check_state(db, activated=args.apply)
        changed = fingerprint(db)
        require(changed == projected, "A write changed quest fields outside the requested preimages.")
        if args.apply:
            save_receipt(args.backup, {"release": 3228, "database": identity,
                                       "before": current, "after": changed})
        else:
            require(receipt.get("before") == changed, "Undo did not reproduce the original scope.")
        db.commit()
    finally:
        db.close()
    return f"{'Activated' if args.apply else 'Undid'} #3228. Six quest steps and three spawn-only gates changed."


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("database", type=Path)
    parser.add_argument("--vanilla", action="store_true", required=True,
                        help="attest this is the Live Vanilla database")
    parser.add_argument("--server-stopped", action="store_true", required=True,
                        help="attest the server is stopped and held in maintenance")
    parser.add_argument("--matching-build-deployed", action="store_true", required=True,
                        help="attest the matching #3228 build is deployed")
    operation = parser.add_mutually_exclusive_group()
    operation.add_argument("--apply", action="store_true")
    operation.add_argument("--undo", action="store_true")
    parser.add_argument("--backup", type=Path, help="exclusive activation receipt path, required on apply and undo")
    args = parser.parse_args(argv)
    if (args.apply or args.undo) != (args.backup is not None):
        parser.error("--backup is required with --apply or --undo and reserved for those operations")
    try:
        print(run(args))
    except (OSError, ValueError, sqlite3.Error, PreconditionError) as error:
        print(f"#3228 refused: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
