"""Stage the two level-60 Calidux routes on a copy of a shard's database.

Use the server build with the weaken quest event. Preview by default. The
option to fight without the gland, the popup before the pull, and the four
souls are documented in the original-service walkthroughs:
https://eqoa.forumotion.com/t141-good-tank
https://eqoa.forumotion.com/t148-evil-caster

The working potion name/appearance and the unweakened HP multiplier are
reconstruction choices. The weakened boss uses the shard's current HP.
"""

import argparse
import json
import sqlite3
from pathlib import Path


SOURCE = "restore-calidux"
POTION_NAME = "Calidux's Corpse Potion"
CALIDUX = "Calidux"
CORPSE = "An Ancient Corpse"
GLAND = 701151
SOUL = 701150
JOURNAL = 701163
ROUTES = (101038, 101101)
PLACE = dict(world=0, x=22873, y=60.2743, z=30148)


def packed(value):
    return json.dumps(value, separators=(",", ":"))


def need(condition, message):
    if not condition:
        raise ValueError(message)


def apply_step(db, quest, step, current, **updates):
    row = db.execute("SELECT * FROM queststeps WHERE questid=? AND step=?", (quest, step)).fetchone()
    need(row is not None, f"Quest {quest} is missing step {step}")
    if all(row[key] == value for key, value in updates.items()):
        return
    need(all(row[key].casefold() == value.casefold() if isinstance(value, str) else row[key] == value
             for key, value in current.items()),
         f"Quest {quest} step {step} differs from the expected data")
    db.execute(
        f"UPDATE queststeps SET {', '.join(f'{key}=?' for key in updates)} WHERE questid=? AND step=?",
        (*updates.values(), quest, step),
    )


def potion_pattern(db):
    potion = db.execute("SELECT * FROM itempattern WHERE itemname = ? COLLATE NOCASE", (POTION_NAME,)).fetchall()
    need(len(potion) <= 1, "Multiple patterns share the potion name")
    if potion:
        row = potion[0]
        need(row["trade"] == 1 and row["lore"] == 1 and row["maxstack"] == 1,
             "The existing potion does not match the proposed quest item")
        return row["patternid"]
    gland = db.execute("SELECT * FROM itempattern WHERE patternid=?", (GLAND,)).fetchone()
    need(gland is not None and gland["itemname"].lower() == "toxic siren gland", "Toxic Siren Gland pattern changed")
    item = dict(gland)
    del item["patternid"]
    item.update(itemname=POTION_NAME, itemdesc="Carry this to the Ancient Corpse and approach before the pull.",
                trade=1, lore=1, maxstack=1, itemcost=0)
    return db.execute(
        f"INSERT INTO itempattern ({', '.join(item)}) VALUES ({', '.join('?' for _ in item)})",
        tuple(item.values()),
    ).lastrowid


def potion_quest(db, potion):
    existing = db.execute("SELECT questid, source FROM quests WHERE name=?", (POTION_NAME,)).fetchall()
    need(len(existing) <= 1 and all(row["source"] == SOURCE for row in existing),
         "The potion quest name already belongs to a different record")
    if existing:
        quest = existing[0]["questid"]
        rows = db.execute(
            "SELECT kind,target,items,rewarditems FROM queststeps WHERE questid=? ORDER BY step", (quest,)
        ).fetchall()
        need([tuple(row) for row in rows] == [
            ("loot", "Plagued Siren", str(GLAND), ""), ("give", CALIDUX, str(GLAND), str(potion))
        ], "The existing potion quest differs from its intended setup")
        return quest
    quest = max(100000, db.execute("SELECT MAX(questid) FROM quests").fetchone()[0] or 0) + 1
    db.execute(
        """INSERT INTO quests (questid,name,enabled,giver,minlevel,maxlevel,requires,repeatable,offer,accept,decline,source)
           VALUES (?,?,1,?,60,60,'101036|101098',1,?,?,?,?)""",
        (quest, POTION_NAME, CALIDUX, "I can make a potion to weaken the Ancient Corpse. Bring me a Toxic Siren Gland.",
         "I'll bring you a gland.", "I'll fight without it.", SOURCE),
    )
    db.execute(
        """INSERT INTO queststeps (questid,step,kind,target,items,chance,journal)
           VALUES (?,1,'loot','Plagued Siren',?,1,?)""",
        (quest, str(GLAND), "Get a Toxic Siren Gland from a Plagued Siren. The camp in southwest Kerra Isle is one place to look."),
    )
    db.execute(
        """INSERT INTO queststeps (questid,step,kind,target,items,journal,says,rewarditems)
           VALUES (?,2,'give',?,?,?,?,?)""",
        (quest, CALIDUX, str(GLAND), "Trade the gland to Calidux at Qeynos Prison.",
         "Carry the potion close to the corpse. Wait for it to take effect before anyone attacks.", str(potion)),
    )
    return quest


def make_peaceful(db, name, note):
    current = db.execute("SELECT npc_name FROM npcaggro WHERE npc_name=? COLLATE NOCASE", (name,)).fetchall()
    need(len(current) <= 1, f"Conflicting aggro rules for {name}")
    if current:
        db.execute("UPDATE npcaggro SET aggressive=0 WHERE npc_name=? AND aggressive<>0", (current[0][0],))
    else:
        db.execute("INSERT INTO npcaggro (npc_name,aggressive,note,source) VALUES (?,0,?,?)", (name, note, SOURCE))


def restore(db):
    for pattern, name in ((GLAND, "toxic siren gland"), (SOUL, "ancient corpse's soul"), (JOURNAL, "alizander's journal")):
        row = db.execute("SELECT itemname FROM itempattern WHERE patternid=?", (pattern,)).fetchone()
        need(row is not None and row["itemname"].lower() == name, f"Unexpected item pattern {pattern}")
    for npc, name in ((122657, CORPSE), (121675, CALIDUX)):
        row = db.execute("SELECT npc_name FROM npcs WHERE id=?", (npc,)).fetchone()
        need(row is not None and row["npc_name"] == name, f"Unexpected NPC row {npc}")
    potion = potion_pattern(db)
    side_quest = potion_quest(db, potion)
    for quest, step, giver in ((101037, 7, "Jakai"), (101099, 3, "Animator Jen`Tylis")):
        apply_step(db, quest, step, dict(kind="loot", target="Plagued Siren", items=str(GLAND)),
                   kind="talk", target=giver, items="", chance=0,
                   journal=f"Return to {giver}. You can still collect a Toxic Siren Gland for Calidux.",
                   events=packed([dict(on="start", do="dostep")]))
    for quest in ROUTES:
        apply_step(db, quest, 1, dict(kind="give", target=CALIDUX, items=str(GLAND)),
                   kind="talk", items="", says="", journal="Speak to Calidux in the dungeon of Qeynos Prison.",
                   choices=packed(dict(ask="Will you face the Ancient Corpse, or do you want a potion to weaken it?",
                                       options=[
                                           dict(answer="I'll face it without the potion.",
                                                says="Find it in northern Basher's Enclave. I can still make a potion if you change your mind."),
                                           dict(answer="I want the potion.",
                                                says="Speak to me again about the Toxic Siren Gland. Bring me one and I'll make it."),
                                       ])))
        apply_step(db, quest, 2, dict(kind="reach", world=0, x=22873, z=30148), y=PLACE["y"], height=35,
                   events=packed([dict(on="done", do="popup", text="An Ancient Corpse rises. Be ready before you pull.")]))
        apply_step(db, quest, 3, dict(kind="loot", target=CORPSE, items=str(SOUL)),
                   kind="kill", items="", count=1, chance=0,
                   height=35, **PLACE,
                   journal="Defeat An Ancient Corpse in northern Basher's Enclave and loot a soul.",
                   events=packed([
                       dict(on="start", do="spawn", npc=CORPSE, minutes=20, group=True, unweakened_hp_pct=200,
                            retry_npc=CALIDUX, retry_minutes=30, **PLACE),
                       dict(on="near", do="weaken", npc=CORPSE, required_item=potion, legacy_hand_in_step=1,
                            text="The potion weakens the Ancient Corpse. You can engage it now.", radius=35),
                   ]))
        apply_step(db, quest, 4, dict(kind="give", target=CALIDUX, items=str(SOUL)),
                   events=packed([dict(on="done", do="attack", npc=CALIDUX)]))

    db.execute("UPDATE itempattern SET lore=1, trade=1, maxstack=1 WHERE patternid=?", (SOUL,))
    make_peaceful(db, CORPSE, "Waits for the pull so the potion can take effect")
    make_peaceful(db, CALIDUX, "Attacks after the soul turn-in")
    table = "calidux quest souls"
    rows = db.execute("SELECT patternid,weight,minlevel,maxlevel,source FROM loottables WHERE tablename=?",
                      (table,)).fetchall()
    expected = (SOUL, 1, 62, 62, SOURCE)
    need(not rows or [tuple(row) for row in rows] == [expected], "The soul loot table is already in use")
    if not rows:
        db.execute("INSERT INTO loottables (tablename,patternid,weight,minlevel,maxlevel,source) VALUES (?,?,?,?,?,?)",
                   (table, *expected))
    db.execute(
        """INSERT INTO npcloot (npc_name,tablename,chance,rolls,note,source) VALUES (?,?,100,4,?,?)
           ON CONFLICT(npc_name,tablename) DO NOTHING""",
        (CORPSE.lower(), table, "Four shared LORE quest souls", SOURCE),
    )
    binding = db.execute("SELECT chance,rolls,source FROM npcloot WHERE npc_name=? AND tablename=?",
                         (CORPSE.lower(), table)).fetchone()
    need(tuple(binding) == (100, 4, SOURCE), "The soul loot binding is already in use")
    return potion, side_quest


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("database", type=Path, help="A checked-out offline shard database copy")
    parser.add_argument("--apply", action="store_true", help="Keep the changes in this offline copy")
    args = parser.parse_args()
    db = sqlite3.connect(args.database.resolve().as_uri() + "?mode=rw", uri=True)
    db.row_factory = sqlite3.Row
    try:
        db.execute("BEGIN IMMEDIATE")
        potion, quest = restore(db)
        if args.apply:
            db.commit()
        else:
            db.rollback()
        print(f"{'Applied' if args.apply else 'Previewed'} routes {ROUTES}, optional quest {quest}, potion {potion}")
    finally:
        db.close()


if __name__ == "__main__":
    main()
