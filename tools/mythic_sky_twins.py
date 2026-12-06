#!/usr/bin/env python3
"""Stage the Mythic Plane of Sky Twins in an offline Heirloom database.

Report by default. Use --apply on a rehearsal copy or a backed-up stopped
shard after approval. The world build and config are separate release steps.

--apply writes in one transaction, logs every row it writes in
mythic_sky_twins_log, and is refused while its rows are in. --undo, on a
stopped shard too, deletes exactly those rows and puts the id counters back
where nothing else has used them since. It is refused, with nothing changed,
when any of them has changed or gone.
"""

import argparse
from contextlib import closing
import json
import math
from pathlib import Path
import sqlite3


SOURCE = "mythic_sky_twins"
LOG = "mythic_sky_twins_log"
KEYS = {
    "spellpattern": ("spellid",),
    "spelleffect": ("spellid",),
    "classtemplates": ("name",),
    "npcs": ("id",),
    "npctemplate": ("name",),
    "npcaggro": ("npc_name",),
    "npctalk": ("npc", "node"),
}
COUNTERS = ("npcs", "spellpattern")  # AUTOINCREMENT tables
TALON = "Mythic Veeshan's Talon"
BULWARK = "Mythic Veeshan's Bulwark"
WARDEN = "Dungeon Warden"
SIGN = "Twins Raid Sign"
BOARD = "Test Heroic Raids"
ACTORS = (
    (162494, 4, "Veeshan's Talon", 2957408071, TALON, "talon"),
    (162495, 4, "Veeshan's Bulwark", 2957408071, BULWARK, "bulwark"),
    (198635, 18, WARDEN, 2012826467, WARDEN, "exit"),
    (462, 0, "Freeport Announcements", 1786918188, SIGN, "sign"),
    (198629, 0, "Heroic Raids", 638497839, BOARD, "test_board"),  # not in the raid's world
)
TEMPLATES = {
    # Name, hp_pct, taken_pct, melee_pct, crit damage, run_speed (0: a
    # creature's usual), breath, debuff, opening offset.
    TALON: ("mythic sky talon", 7752, 100, 2616, 2969, 0, 905005, 905007, 0),
    BULWARK: ("mythic sky bulwark", 17889, 60, 1173, 1307, 11.48, 905006, 905008, 16),
}
RESIST = ("CR", 30)  # both twins' resist_kind and resist_pct
# Each twin's npcaggro radius and leash. The server holds a twin's leash at the
# isle's width (internal/entity/skytwins.go, skyTwinsLeash) whatever the row says;
# the row says the same. It was 55 to 2026-12-06.
AGGRO_RADIUS, LEASH = 22, 150
SPELLS = {
    905005: ("Talon's Breath", "fr", "breath"),
    905006: ("Bulwark's Breath", "cr", "breath"),
    905007: ("Talon's Searing", "fr", "debuff"),
    905008: ("Bulwark's Chill", "cr", "debuff"),
}


def tuned_spell(db, source_id, source_name, element, kind):
    pattern = db.execute("SELECT * FROM spellpattern WHERE spellid=?", (source_id,)).fetchone()
    effect = db.execute("SELECT * FROM spelleffect WHERE spellid=?", (source_id,)).fetchone()
    if pattern is None or effect is None or pattern["spellname"] != source_name:
        raise ValueError(f"source spell {source_id} no longer matches {source_name}")
    name = f"Mythic {source_name}"
    if db.execute("SELECT spellid FROM spellpattern WHERE spellname=? COLLATE NOCASE LIMIT 1", (name,)).fetchone():
        raise ValueError(f"spell name already exists: {name}")

    definition = json.loads(effect["effects"])
    entries = definition["effects"]
    if kind == "breath":
        if (definition.get("scope") != "target_aoe" or len(entries) != 1
                or entries[0].get("kind") != "hp2" or entries[0].get("resist") != element):
            raise ValueError(f"source breath {source_id} has unexpected effects")
        entries[0]["amount"] = -1200
        definition["radius"] = 16
        line = "Target, aoe Decrease Hitpoints by 1200, Radius 16"
        cast_time = 3
    else:
        amounts = {element: -60, "sta": -25, "agi": -25}
        if (definition.get("scope") != "target" or len(entries) != 3
                or {e.get("stat") for e in entries} != amounts.keys()
                or any(e.get("kind") != "stat" or e.get("resist") != element for e in entries)):
            raise ValueError(f"source debuff {source_id} has unexpected effects")
        for entry in entries:
            entry["amount"] = amounts[entry["stat"]]
        definition["duration_s"] = 24
        line = f"Target, Decrease {element.upper()} by 60, Decrease STA by 25, Decrease AGI by 25, 24s"
        cast_time = 1

    cloned_pattern = dict(pattern)
    del cloned_pattern["spellid"]
    cloned_pattern.update(spellname=name, spelldesc=line, casttime=cast_time)
    cloned_effect = dict(effect)
    del cloned_effect["spellid"]
    cloned_effect.update(line=line, source=SOURCE, effects=json.dumps(definition, separators=(",", ":")))
    return cloned_pattern, cloned_effect


def row_json(db, table, key):
    where = " AND ".join(f'"{column}"=?' for column in key)
    row = db.execute(f"SELECT * FROM {table} WHERE {where}", tuple(key.values())).fetchone()
    return None if row is None else json.dumps(dict(row), sort_keys=True)


def counter(db, table):
    row = db.execute("SELECT seq FROM sqlite_sequence WHERE name=?", (table,)).fetchone()
    return None if row is None else row["seq"]


def applied(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name=?", (LOG,)).fetchone():
        return []
    return db.execute(f"SELECT * FROM {LOG} WHERE undone='' ORDER BY seq").fetchall()


def prepare(db, recipe):
    if applied(db):
        raise ValueError("already applied: --undo it first")
    world = recipe["world"]
    room = recipe["dungeons"][0]
    if room["via"] != BOARD:
        raise ValueError(f"the raid is entered at {room['via']}, not {BOARD}")
    if db.execute("SELECT id FROM npcs WHERE world=? LIMIT 1", (world,)).fetchone():
        raise ValueError(f"world {world} already has NPCs")
    for name in (TALON.lower(), BULWARK.lower(), SIGN.lower(), BOARD.lower()):
        if db.execute("SELECT npc_name FROM npcaggro WHERE npc_name=? COLLATE NOCASE", (name,)).fetchone():
            raise ValueError(f"aggro rule already exists: {name}")
        if db.execute("SELECT id FROM npcs WHERE npc_name=? COLLATE NOCASE LIMIT 1", (name,)).fetchone():
            raise ValueError(f"actor name already exists: {name}")
    for template, *_ in TEMPLATES.values():
        if db.execute("SELECT name FROM classtemplates WHERE name=? COLLATE NOCASE", (template,)).fetchone():
            raise ValueError(f"template already exists: {template}")
    if db.execute("SELECT node FROM npctalk WHERE npc=? COLLATE NOCASE LIMIT 1", (SIGN.lower(),)).fetchone():
        raise ValueError(f"talk tree already exists: {SIGN}")

    actors = []
    for row_id, source_world, source_name, model, name, spot in ACTORS:
        row = db.execute("SELECT * FROM npcs WHERE id=?", (row_id,)).fetchone()
        if row is None or (row["world"], row["npc_name"], row["modelid"] & 0xffffffff) != (source_world, source_name, model):
            raise ValueError(f"source NPC {row_id} no longer matches {source_name} in world {source_world}")
        if bool(row["npc_type"] & 0x80) != (name not in TEMPLATES):
            raise ValueError(f"source NPC {row_id} has unexpected interaction flags")
        clone = dict(row)
        del clone["id"]
        if spot == "test_board":
            at = room[spot]
            x, y, z = at["x"], at["y"], at["z"]
            clone.update(world=at["world"], facing=at["facing"])
        else:
            x, y, z = room["layout"][spot]
            clone.update(world=world, zone=0)
        clone.update(npc_name=name, x_coord=x, y_coord=y, z_coord=z,
                     dt_kill=None, hp=1, hp_percent=100, npc_id=0)
        if name in TEMPLATES:
            clone.update(npc_level=65)
        if spot == "sign":
            landing = room["entrance"]
            facing = math.atan2(landing["x"] - x, landing["z"] - z)
            clone["facing"] = round(facing * 128 / math.pi) % 256
        actors.append((row_id, clone))
    spells = {source_id: tuned_spell(db, source_id, *spec) for source_id, spec in SPELLS.items()}
    hints = room["sign_hints"]
    choices = [{"text": topic["label"], "next": node} for node, topic in enumerate(hints["topics"], 2)]
    nodes = [(1, hints["prompt"], choices)]
    nodes.extend((node, topic["text"], [{"text": "Back to hints", "next": 1}])
                 for node, topic in enumerate(hints["topics"], 2))
    return actors, spells, nodes


def insert(db, table, row):
    columns = ",".join(f'"{key}"' for key in row)
    values = ",".join("?" for _ in row)
    return db.execute(f"INSERT INTO {table} ({columns}) VALUES ({values})", tuple(row.values())).lastrowid


def apply(db, actors, spells, nodes):
    note = "Mythic Sky twins raid (tools/mythic_sky_twins.py)"
    counters = {table: counter(db, table) for table in COUNTERS}
    written = []
    spell_ids = {}
    for source_id, (pattern, effect) in spells.items():
        spell_id = insert(db, "spellpattern", pattern)
        insert(db, "spelleffect", dict(effect, spellid=spell_id))
        spell_ids[source_id] = spell_id
        written += [("spellpattern", (spell_id,)), ("spelleffect", (spell_id,))]

    for template, hp, taken, melee, crit, speed, breath, debuff, offset in TEMPLATES.values():
        abilities = [
            {"kind": "aoe", "spell_id": spell_ids[breath], "every": 32, "first": 12 + offset, "cast": 3},
            {"kind": "debuff", "spell_id": spell_ids[debuff], "every": 64, "first": 5 + offset, "cast": 1},
            {"kind": "rampage", "every": 32, "first": 20 + offset, "radius": 10, "damage_pct": 100},
        ]
        db.execute("""INSERT INTO classtemplates
                      (name,class,hp_pct,taken_pct,melee_pct,special,special_fixed,special_every,
                       run_speed,resist_kind,resist_pct,abilities,note,source)
                      VALUES (?,0,?,?,?,'Critical Hit',?,10,?,?,?,?,?,?)""",
                   (template, hp, taken, melee, crit, speed, *RESIST,
                    json.dumps(abilities, separators=(",", ":")), note, SOURCE))
        written.append(("classtemplates", (template,)))

    installed = []
    for source_id, actor in actors:
        row_id = insert(db, "npcs", actor)
        written.append(("npcs", (row_id,)))
        name = actor["npc_name"]
        if name in TEMPLATES:
            db.execute("UPDATE npcs SET npc_id=? WHERE id=?", (row_id, row_id))
            db.execute("INSERT INTO npctemplate (name,template,note,source) VALUES (?,?,?,?)",
                       (f"#{row_id}", TEMPLATES[name][0], note, SOURCE))
            db.execute("""INSERT INTO npcaggro (npc_name,aggressive,radius,leash,note,source)
                          VALUES (?,1,?,?,?,?)""", (name.lower(), AGGRO_RADIUS, LEASH, note, SOURCE))
            written += [("npctemplate", (f"#{row_id}",)), ("npcaggro", (name.lower(),))]
        installed.append((source_id, row_id, name))
    db.executemany("INSERT INTO npctalk (npc,node,says,choices,source) VALUES (?,?,?,?,?)",
                   ((SIGN.lower(), node, says, json.dumps(choices), SOURCE) for node, says, choices in nodes))
    written += [("npctalk", (SIGN.lower(), node)) for node, *_ in nodes]

    db.execute(f"""CREATE TABLE IF NOT EXISTS {LOG} (
        seq INTEGER PRIMARY KEY AUTOINCREMENT, tbl TEXT NOT NULL, pk TEXT NOT NULL, after TEXT NOT NULL,
        at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')), undone TEXT NOT NULL DEFAULT '')""")
    for table in COUNTERS:
        values = {"before": counters[table], "after": counter(db, table)}
        db.execute(f"INSERT INTO {LOG} (tbl,pk,after) VALUES ('sqlite_sequence',?,?)", (table, json.dumps(values)))
    for table, values in written:
        key = dict(zip(KEYS[table], values, strict=True))
        db.execute(f"INSERT INTO {LOG} (tbl,pk,after) VALUES (?,?,?)",
                   (table, json.dumps(key), row_json(db, table, key)))
    return installed, spell_ids


def undo(db):
    log = applied(db)
    if not log:
        raise ValueError("nothing is applied")
    rows = [(r["tbl"], json.loads(r["pk"]), r["after"]) for r in log if r["tbl"] != "sqlite_sequence"]
    for table, key, after in rows:
        if row_json(db, table, key) != after:
            raise ValueError(f"{table} {key} has changed or gone since: nothing undone")
    for table, key, _ in reversed(rows):
        where = " AND ".join(f'"{column}"=?' for column in key)
        db.execute(f"DELETE FROM {table} WHERE {where}", tuple(key.values()))
    for r in log:
        if r["tbl"] != "sqlite_sequence":
            continue
        table, values = r["pk"], json.loads(r["after"])
        if counter(db, table) != values["after"]:
            print(f"{table}: newer ids have been used, so its counter stays")
        elif values["before"] is None:
            db.execute("DELETE FROM sqlite_sequence WHERE name=?", (table,))
        else:
            db.execute("UPDATE sqlite_sequence SET seq=? WHERE name=?", (values["before"], table))
    db.execute(f"UPDATE {LOG} SET undone=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE undone=''")
    return len(rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--db", type=Path, required=True)
    action = parser.add_mutually_exclusive_group()
    action.add_argument("--apply", action="store_true")
    action.add_argument("--undo", action="store_true")
    args = parser.parse_args()
    recipe_path = Path(__file__).with_name("worlds") / f"{SOURCE}.json"
    recipe = json.loads(recipe_path.read_text(encoding="utf-8"))
    mode = "rw" if args.apply or args.undo else "ro"
    uri = f"{args.db.resolve().as_uri()}?mode={mode}"
    try:
        installed, spell_ids = [], {}
        with closing(sqlite3.connect(uri, uri=True)) as db, db:
            db.row_factory = sqlite3.Row
            if args.apply or args.undo:
                db.execute("BEGIN IMMEDIATE")
            if args.undo:
                print(f"Undone: {undo(db)} rows deleted.")
                return
            actors, spells, nodes = prepare(db, recipe)
            for _, actor in actors:
                print(f'{actor["npc_name"]} world {actor["world"]} at '
                      f'{actor["x_coord"]}, {actor["y_coord"]}, {actor["z_coord"]}')
            for source_id, (pattern, _) in spells.items():
                print(f'{source_id}: {pattern["spellname"]}. {pattern["spelldesc"]}')
            print(f"{SIGN}: {len(nodes) - 1} topics")
            if args.apply:
                installed, spell_ids = apply(db, actors, spells, nodes)
        for source_id, row_id, name in installed:
            print(f"NPC {source_id} -> {row_id}: {name}")
        for source_id, spell_id in spell_ids.items():
            print(f"Spell {source_id} -> {spell_id}")
        print(f"Applied 5 NPC rows, 2 templates, 2 template bindings, 2 aggro rules, 4 spell pairs and {len(nodes)} talk nodes."
              if args.apply else "Dry run passed. The database was opened read-only.")
    except (sqlite3.Error, ValueError, KeyError, TypeError) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    main()
