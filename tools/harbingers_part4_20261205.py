"""Harbingers Part IV based on the original-service Harbingers guide, part IV.

Run against a copy first. Default mode rolls back every change. Applying
requires the server build that supports the teleport's quest exception.
"""

import argparse
import json
from pathlib import Path
import sqlite3


SOURCE = "Harbingers Part IV 20261205"
QUEST_KEY = "Misc/harbingers-of-khalimet/p4"
BLADE, HIDE, STINGER, REWARD = 718540, 718541, 718542, 718543
REWARD_SPELL = 918016
PORTAL_STEP = 2
ROOST = "Desmosdus Roost"
BREEDER = "Desmosdus Breeder"
GUARDIAN = "Desmosdus Guardian"
STRUCTURE = "khal portal structure"
KING = "chiktar king"
ROYAL_GUARD = "chiktar royal guard"
ROOST_AT = (5, 5060.0, 151.86, 6760.0)
HIVE_AT = (0, 19333.4, 24.97, 23158.7)
ROUTES = (
    ("Freeport", 110161, 4310, 718544, (0, 25363.0, 54.1, 15298.0),
     (0, 25350.3, 54.1, 15328.0), (0, 4848.0, 57.0, 5675.0)),
    ("Highpass", 110162, 4311, 718545, (0, 16911.0, 197.0, 15223.0),
     (0, 16892.5, 225.25, 15244.0), (0, 4885.0, 57.0, 5675.0)),
    ("Qeynos", 110163, 4312, 718546, (0, 4682.0, 57.66, 17164.0),
     (0, 4621.0, 57.66, 17186.0), (0, 4922.0, 57.0, 5675.0)),
)


def place(at):
    return dict(zip(("world", "x", "y", "z"), at, strict=True))


def insert(db, table, **record):
    cols = ", ".join(record)
    marks = ", ".join("?" for _ in record)
    return db.execute(f"INSERT INTO {table} ({cols}) VALUES ({marks})", tuple(record.values()))


def one(db, sql, *args):
    row = db.execute(sql, args).fetchone()
    if row is None:
        raise ValueError(f"missing source row for {args}")
    return row


def clone_item(db, donor, patternid, name, description, *, stack=1):
    row = dict(one(db, "SELECT * FROM itempattern WHERE patternid = ?", donor))
    row.update(patternid=patternid, itemname=name, itemdesc=description,
               maxstack=stack, itemcost=0, trade=1, rent=1)
    insert(db, "itempattern", **row)


def rule(db, table, **values):
    insert(db, table, **values, source=SOURCE)


def clone_npc(db, donor, name, at, level, *, spawn_only=True, npc_type=0, template=""):
    row = dict(one(db, "SELECT * FROM npcs WHERE npc_name = ? COLLATE NOCASE ORDER BY id LIMIT 1", donor))
    row.pop("id")
    loc = place(at)
    row.update(npc_id=0, npc_name=name, npc_level=level, npc_type=npc_type,
               world=loc["world"], x_coord=loc["x"], y_coord=loc["y"], z_coord=loc["z"])
    rid = insert(db, "npcs", **row).lastrowid
    if spawn_only:
        rule(db, "npcspawnonly", name=name.lower(), note=SOURCE)
    else:
        rule(db, "npcrespawn", npc_row=rid, seconds=300, note=SOURCE)
        rule(db, "npcaggro", npc_name=name.lower(), aggressive=0, note=SOURCE)
    if template:
        rule(db, "npctemplate", name=name.lower(), template=template, note=SOURCE)
    return rid


def trigger(db, slot, name, at, steps):
    insert(db, "gmtriggers", slot=slot, name=name, enabled=1, scope="near", radius=100,
           **place(at), steps=json.dumps(steps), notes=SOURCE)


def quest_step(db, quest, step, kind, journal, **fields):
    if "events" in fields:
        fields["events"] = json.dumps(fields["events"])
    insert(db, "queststeps", questid=quest, step=step, kind=kind, journal=journal, **fields)


def spawn(npc, at, *, count=1):
    return {"on": "start", "do": "spawn", "npc": npc, "hostile": True, "group": True,
            "count": count, **place(at)}


def reward_item(db):
    clone_item(db, 700959, REWARD, "Shiimea'Roh",
               "Five uses. Grants brief invulnerability, but drains the user's power.")
    spell = dict(one(db, "SELECT * FROM spellpattern WHERE spellid = ?", 700672))
    line = "Self. Drains power and grants 12 seconds of invulnerability. Alchemists cannot drink while it lasts."
    spell.update(spellid=REWARD_SPELL, spellname="Shiimea'Roh", spelldesc=line, abilitylvl=55, casttime=0, power=0)
    insert(db, "spellpattern", **spell)
    effect = {"v": 1, "scope": "self", "duration_s": 12, "effects": [
        {"kind": "power", "amount": 0, "absolute": True},
        {"kind": "invulnerable", "mitigation": {"pct": 100, "incoming": True, "block_drink": True}},
    ]}
    rule(db, "spelleffect", spellid=REWARD_SPELL, line=line, fxdict=0, effects=json.dumps(effect))
    rule(db, "itemeffect", patternid=REWARD, line=line, name="Shiimea'Roh", charges=5)
    rule(db, "itemspell", patternid=REWARD, spellid=REWARD_SPELL, rest_s=12, note=SOURCE)


def build_route(db, city, qid, slot, shard, cavalry_at, warrior_at, portal_at):
    cavalry = f"Khal Cavalry ({city})"
    warrior = f"The Warrior ({city})"
    gnadriin = f"Gnadriin ({city})"
    portal = f"{city} Khal Portal"
    clone_npc(db, "Khal Cavalry", cavalry, cavalry_at, 62, spawn_only=False, template="khal garrison")
    clone_npc(db, "Guard Feston", warrior, warrior_at, 60, npc_type=128)
    clone_npc(db, "Gnadriin", gnadriin, warrior_at, 62, template="khal garrison")
    clone_npc(db, "Portal of Zek", portal, portal_at, 62, spawn_only=False, template=STRUCTURE)
    rule(db, "lootcreature", npc_name=portal.lower(), region="-")
    clone_item(db, 700959, shard, f"{city} Khal Portal Shard", f"A shard from the portal tied to {city}.")
    trigger(db, slot, f"The Warrior appears at {city}", warrior_at, [
        {"do": "lock", "lock": f"khal warrior {city.lower()}"},
        {"do": "spawn", "npc": warrior, "untouchable": True, "minutes": 10, "spread": 1},
    ])
    trigger(db, slot + 3, f"{city} portal ejection", portal_at, [
        {"do": "teleport", **place(warrior_at), "wakers_only": True, "unless_quest": qid, "unless_step": PORTAL_STEP},
    ])
    rule(db, "npcdeath", name=cavalry.lower(), trigger=f"The Warrior appears at {city}", chance=100, note=SOURCE)
    rule(db, "npcdeath", name=portal.lower(), trigger=f"{city} portal ejection", chance=100, note=SOURCE)
    others = ", ".join(str(other) for _, other, *_ in ROUTES if other != qid)
    insert(db, "quests", questid=qid, name=f"Harbingers of Khalimet: The Warrior ({city})",
           enabled=1, giver=warrior, minlevel=55, maxlevel=60, repeatable=0, excludes=others, source=SOURCE,
           offer="Your victory brought you to me. Come closer and see the face behind this disguise.",
           accept="Show yourself.", decline="I need more time.", declined="Then be on your way.")
    insert(db, "quest_import_quests", key=f"{QUEST_KEY}/{city.lower()}", questid=qid,
           file="tools/harbingers_part4_20261205.py", digest=SOURCE, enabled=1)
    quest_step(db, qid, 1, "loot", "Kill the Gnadriin who appeared and recover its blade.",
               target=gnadriin, items=str(BLADE), count=1, chance=1.0, events=[spawn(gnadriin, warrior_at)])
    quest_step(db, qid, PORTAL_STEP, "loot", f"Destroy the portal marked for {city} near the Khal camps south of Permafrost. The other portals can send you to their cities.",
               target=portal, items=str(shard), count=1, chance=1.0)
    quest_step(db, qid, 3, "show", "Show the blade and portal shard to Salin in Highbourne.",
               target="Salin", items=f"{BLADE}, {shard}",
               says="Find the Desmosdus roost on Zaoran Plateau. Break it to draw out the breeders and bring me five hides.")
    quest_step(db, qid, 4, "kill", "Destroy the Desmosdus Roost near the bats on Zaoran Plateau.",
               target=ROOST, count=1)
    quest_step(db, qid, 5, "loot", "Gather five Desmosdus Breeder Hides. Watch for the guardian.",
               target=BREEDER, items=str(HIDE), count=5, chance=1.0,
               events=[spawn(BREEDER, ROOST_AT, count=5), spawn(GUARDIAN, ROOST_AT)])
    quest_step(db, qid, 6, "give", "Bring the five hides to Salin.",
               target="Salin", items=f"{HIDE}*5",
               says="Go to the Chiktar Hive northwest of Oasis and bring me the king's stinger.")
    quest_step(db, qid, 7, "reach", "Enter the chamber of the Chiktar King.", **place(HIVE_AT), radius=24, height=12)
    quest_step(db, qid, 8, "loot", "Slay the Chiktar King and take its stinger.",
               target=KING, items=str(STINGER), count=1, chance=1.0,
               events=[spawn(KING, HIVE_AT), spawn(ROYAL_GUARD, HIVE_AT, count=5)])
    quest_step(db, qid, 9, "give", "Take the king's stinger back to Salin.",
               target="Salin", items=str(STINGER), rewarditems=str(REWARD), xp=300000, rewardtunar=50000)


def install(db):
    db.row_factory = sqlite3.Row
    before = db.total_changes
    db.execute("BEGIN IMMEDIATE")
    try:
        db.execute("""CREATE TABLE IF NOT EXISTS quest_import_quests (
            key TEXT PRIMARY KEY, questid INTEGER NOT NULL, file TEXT NOT NULL,
            digest TEXT NOT NULL, enabled INTEGER NOT NULL)""")
        clone_item(db, 701416, BLADE, "Gnadriin's Blade", "The blade carried by the impostor.")
        hide_donor = one(db, """SELECT patternid FROM itempattern
            WHERE lower(itemname) LIKE '%hide%' AND equipslot = -1
            AND maxstack >= 5 ORDER BY patternid LIMIT 1""")[0]
        clone_item(db, hide_donor, HIDE, "Desmosdus Breeder Hide", "A hide from a Desmosdus Breeder in Zaoran Plateau.", stack=5)
        clone_item(db, 701441, STINGER, "Chiktar King's Stinger", "Salin asked you to bring back the king's stinger.")
        reward_item(db)
        for template, melee in ((STRUCTURE, 1), (BREEDER.lower(), 950)):
            rule(db, "classtemplates", name=template, hp_pct=261, melee_pct=melee, **{"class": 0})
        clone_npc(db, "Portal of Zek", ROOST, ROOST_AT, 62, spawn_only=False, template=STRUCTURE)
        rule(db, "lootcreature", npc_name=ROOST.lower(), region="-")
        clone_npc(db, "bolash bat", BREEDER, ROOST_AT, 62, template=BREEDER.lower())
        clone_npc(db, "bolash bat", GUARDIAN, ROOST_AT, 63, template="khal reaver")
        for npc in (KING, ROYAL_GUARD):
            one(db, "SELECT id FROM npcs WHERE npc_name = ? COLLATE NOCASE AND world = 0 LIMIT 1", npc)
            rule(db, "npcspawnonly", name=npc, note=SOURCE)
        changed = db.execute("""UPDATE lootcreature SET region = '-', source = ?
            WHERE npc_name = ? AND region = 'desert' AND profile = '' AND source = 'category-seed'""",
            (SOURCE, ROYAL_GUARD)).rowcount
        if changed != 1:
            raise ValueError("Chiktar Royal Guard shared loot has changed since review")
        rule(db, "npccoins", npc_name=ROYAL_GUARD, coins_min=0, coins_max=0, note=SOURCE)
        for route in ROUTES:
            build_route(db, *route)
        return db.total_changes - before
    except BaseException:
        db.rollback()
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("db", type=Path)
    parser.add_argument("--apply", action="store_true", help="install after the dry run and server build have been verified")
    args = parser.parse_args()
    if not args.db.is_file():
        parser.error(f"not a database file: {args.db}")
    with sqlite3.connect(args.db) as db:
        changed = install(db)
        if args.apply:
            db.commit()
        else:
            db.rollback()
        print(f"{'Applied' if args.apply else 'Rehearsed and rolled back'} {changed} changes. "
              "The three city paths have nine steps each.")


if __name__ == "__main__":
    main()
