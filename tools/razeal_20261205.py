#!/usr/bin/env python3
"""Upgrade the installed Razeal encounter using the guide-gap definitions.

Report by default. Prepare --save-plan on a current copy of the shard and
apply with --plan during the release. --apply is for a stopped copy. The
guide-gap plan checks old rows and commits all changes together. Restart the
server with the new quest, actors, templates and trigger loaded together.
"""

import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import sqlite3
from types import SimpleNamespace

import ascend_boss_loot as asc
import seed_guide_gaps as sgg


HERE = Path(__file__).resolve().parent
SET = "razeal-20261205"
BOSS = "razeal moloch"
GEAR = {8007: "Pendant of the Diviner", 7433: "Boots of the Chosen"}
ALLOY = (701572, "Marr Blessed Alloy")
TABLES = (
    "classtemplates", "npcs", "gmtriggers", "quests", "queststeps", "itempattern",
    "itemeffect", "itemascended", "loottables", "npcloot", "sqlite_sequence",
)


def encode(value):
    return json.dumps(value, separators=(",", ":"))


def exactly_one(db, sql, params, label):
    rows = db.execute(sql, params).fetchall()
    if len(rows) != 1:
        raise SystemExit(f"Expected one {label}, found {len(rows)}")
    return rows[0]


def configure_fight(db, seed):
    boss = next(t for t in seed["templates"] if t["name"] == BOSS)
    special, abilities = exactly_one(
        db, "SELECT special, abilities FROM classtemplates WHERE name=?", (BOSS,), "Razeal template",
    )
    if special not in ("", "Critical Hit"):
        raise SystemExit(f"Razeal has an unexpected special: {special!r}")
    spell_ids = {a["spell_id"] for a in boss["abilities"] if "spell_id" in a}
    found = {row[0] for row in db.execute(
        "SELECT p.spellid FROM spellpattern p JOIN spelleffect e USING(spellid) "
        "WHERE p.spellid IN (460, 905020, 905021, 905022)",
    )}
    if spell_ids != found:
        raise SystemExit(f"Missing Razeal spell/effect records: {sorted(spell_ids - found)}")
    melee_kinds = {a["melee_kind"] for a in boss["abilities"] if a["kind"] == "meleekind"}
    other_abilities = [
        ability for ability in json.loads(abilities or "[]")
        if ability.get("spell_id") not in spell_ids and ability.get("kind") != "rampage"
        and not (ability.get("kind") == "meleekind" and ability.get("melee_kind") in melee_kinds)
    ]
    db.execute(
        "UPDATE classtemplates SET hp_pct=?, melee_pct=?, resist_kind=?, resist_pct=?, "
        "special='', special_chance=0, special_damage=0, special_fixed=0, "
        "special_every=0, special_first=0, special_jitter=0, special_from=0, special_fx=0, abilities=?, note=? WHERE name=?",
        (boss["hp_pct"], boss["melee"], boss["resist_kind"], boss["resist_pct"],
         encode(boss["abilities"] + other_abilities), boss["note"], BOSS),
    )
    for name in ("mist of razeal", "spawning mist"):
        template = next(t for t in seed["templates"] if t["name"] == name)
        actor, = exactly_one(db, "SELECT id FROM npcs WHERE world=5 AND lower(npc_name)=?", (name,), name)
        exactly_one(db, "SELECT name FROM classtemplates WHERE name=?", (name,), f"{name} template")
        db.execute("UPDATE npcs SET npc_level=? WHERE id=?", (template["level"], actor))
        db.execute("UPDATE classtemplates SET hp_pct=?, note=? WHERE name=?", (template["hp_pct"], template["note"], name))


def configure_quest(db, seed, quest):
    trigger = next(t for t in seed["triggers"] if t["slot"] == 120)
    exactly_one(db, "SELECT slot FROM gmtriggers WHERE slot=120 AND name=?", (trigger["name"],), "trigger 120")
    db.execute("UPDATE gmtriggers SET steps=?, notes=? WHERE slot=120", (encode(trigger["steps"]), trigger["notes"]))

    quest_id, events = exactly_one(
        db, "SELECT questid, events FROM quests WHERE name=? AND giver=? AND repeatable=1",
        (quest["name"], quest["giver"]), "repeatable Destroy Razeal quest",
    )
    exactly_one(
        db, "SELECT step FROM queststeps WHERE questid=? AND step=1 AND kind='kill' AND lower(target)=?",
        (quest_id, BOSS), "Destroy Razeal kill step",
    )
    accept = [event for event in json.loads(events or "[]") if not (
        event.get("on") == "accept" and (
            event.get("do") == "trigger" and event.get("trigger") == trigger["name"]
            or event.get("do") == "popup" and "Four graves will call him" in event.get("text", "")
        )
    )]
    db.execute("UPDATE quests SET events=?, started=?, notes=? WHERE questid=?",
               (encode(accept) if accept else "", quest["started"], quest["notes"], quest_id))
    step = quest["steps"][0]
    prior, = db.execute("SELECT events FROM queststeps WHERE questid=? AND step=1", (quest_id,)).fetchone()
    near = json.loads(prior or "[]") + step["events"]
    db.execute(
        "UPDATE queststeps SET world=?, x=?, y=?, z=?, radius=?, height=?, journal=?, events=? WHERE questid=? AND step=1",
        (*[step[key] for key in ("world", "x", "y", "z", "radius", "height", "journal")], encode(near), quest_id),
    )


def add_drop(db, table, pattern):
    db.execute(
        "INSERT INTO loottables(tablename, patternid, weight, minlevel, maxlevel, source) VALUES (?, ?, 1, 1, 100, ?)",
        (table, pattern, SET),
    )


def configure_loot(db, shard):
    exactly_one(db, "SELECT npc_name FROM npcloot WHERE tablename=?", (BOSS,), "Razeal equipment table owner")
    exactly_one(db, "SELECT npc_name FROM npcloot WHERE tablename=? AND npc_name=?", (BOSS, BOSS), "Razeal loot binding")
    row, pendant = exactly_one(
        db, "SELECT l.id, l.patternid FROM loottables l JOIN itempattern i USING(patternid) "
        "WHERE l.tablename=? AND i.itemname='Pendant of Razeal'",
        (BOSS,), "bound Pendant of Razeal",
    )
    if db.execute("SELECT 1 FROM loottables WHERE tablename='razeal pendant'").fetchone():
        raise SystemExit("The dedicated Razeal pendant table is already present")
    db.execute("UPDATE itempattern SET lore=1 WHERE patternid=?", (pendant,))
    db.execute("UPDATE loottables SET tablename='razeal pendant', weight=1, minlevel=1, maxlevel=100, source=? WHERE id=?", (SET, row))
    db.execute("INSERT INTO npcloot(npc_name, tablename, chance, rolls, note, source) VALUES (?, 'razeal pendant', 100, 2, ?, ?)",
               (BOSS, "Two LORE pendants on the six sampled original-service corpses", SET))

    world = asc.World(db) if shard == "heirloom" else None
    # The guide-gap transaction snapshots the copied gear and its effects too.
    writer = SimpleNamespace(at=datetime.now(timezone.utc).isoformat(timespec="seconds"), run=SET, log=lambda *_: None)
    for base, name in (*GEAR.items(), ALLOY):
        exactly_one(db, "SELECT patternid FROM itempattern WHERE patternid=? AND itemname=? COLLATE NOCASE", (base, name), name)
        pattern = base
        if world is not None and base in GEAR:
            if not sgg.has(db, "itemascended") or world.kind(base) != "gear":
                raise SystemExit(f"Cannot make the Heirloom copy of {name}")
            pattern = world.copy_of.get(base) or asc.make_record(db, writer, world, base)
        if not db.execute("SELECT 1 FROM loottables WHERE tablename=? AND patternid=?", (BOSS, pattern)).fetchone():
            add_drop(db, BOSS, pattern)


def upgrade(db, shard, commit=False, plan_path=None):
    seed = json.loads((HERE / "guidegaps" / "razeal.json").read_text(encoding="utf-8"))
    quests = json.loads((HERE / "quests" / "data" / "razeal.json").read_text(encoding="utf-8"))
    quest = next(q for q in quests["quests"] if q["name"] == "Destroy Razeal")
    db.execute("BEGIN IMMEDIATE")
    try:
        if sgg.has(db, sgg.LOG) and db.execute(f"SELECT 1 FROM {sgg.LOG} WHERE setname=?", (SET,)).fetchone():
            raise SystemExit(f"{SET} is already applied")
        before = sgg.snapshot(db, TABLES)
        configure_fight(db, seed)
        configure_quest(db, seed, quest)
        configure_loot(db, shard)
        changes = sgg.changes(before, sgg.snapshot(db, TABLES))
        if plan_path is not None:
            plan_path.write_text(encode({"set": SET, "shard": shard, "changes": changes}), encoding="utf-8")
        print(encode({"shard": shard, "changes": [(table, op, row) for table, op, row, _, _ in changes]}))
        if commit:
            sgg.log_changes(db, SET, changes)
            db.execute("COMMIT")
        else:
            db.execute("ROLLBACK")
    except BaseException:
        db.execute("ROLLBACK")
        raise


def undo(db):
    if sgg.has(db, sgg.LOG):
        for pid, in db.execute(f"SELECT rid FROM {sgg.LOG} WHERE setname=? AND tbl='itempattern' AND op='added'", (SET,)):
            refs = [ref for ref in asc.referenced(db, pid) if ref != "loottables 1"]
            if refs:
                raise SystemExit(f"Ascended item {pid} is now referenced by {', '.join(refs)}")
    sgg.undo(db, SET, print)


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--db", required=True, type=Path)
    parser.add_argument("--shard", required=True, choices=("heirloom", "live"))
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--apply", action="store_true")
    modes.add_argument("--undo", action="store_true", help="on a stopped database before any new item has been awarded")
    modes.add_argument("--save-plan", type=Path)
    modes.add_argument("--plan", type=Path)
    args = parser.parse_args()
    if not args.db.is_file():
        parser.error(f"Database not found: {args.db}")
    db = sqlite3.connect(args.db, timeout=5, isolation_level=None)
    try:
        if args.plan:
            plan = json.loads(args.plan.read_text(encoding="utf-8"))
            if (plan.get("set"), plan.get("shard")) != (SET, args.shard):
                parser.error("The plan belongs to another update or shard")
            sgg.apply_plan(db, args.plan, print)
        elif args.undo:
            undo(db)
        else:
            upgrade(db, args.shard, args.apply, args.save_plan)
    finally:
        db.close()


if __name__ == "__main__":
    main()
