#!/usr/bin/env python3
"""The Totemcaller's data on Heirloom (the owner, 2026-11-28: "make this totem a new class called totemcaller for every
heirloom race"; claude-notes/totemcaller-class-plan-20261128.md, its Decisions section). PREPARED, NOT APPLIED: run it
at the deploy, in the keep restart's before.sh, after a rehearsal on a copy.

What it writes (each row with a gm_audit line, logged in totemcaller_1128_log for an exact --undo):

1. classdefs 15, the Totemcaller: wire class 8 (Shaman: what it wears, a PS2's word), like class 8 (its HP, power,
   archetype, swing and balance rows), the Shaman's bonuses (-10 10 0 -5 15 -10 0), offered to the froglok (race 10),
   races 11 to 32 and the Dragon (33, harmless until its racedefs row is deployed): bits 10 to 33.
2. The seventeen totems of the plan's section 9 (decisions 3 and 4: no direct heal, its own slows, Spirit of Red at 16
   for 350 power, a real resurrection totem at 56): for each, a planting spell (spellpattern + spelleffect, ids
   913001-913017, in the class's book by classspells at its level: granted at level up, no scroll, decision 9), its
   pulse spell (ids 913101-913117, in no book, workbook effects JSON or a line), its totems row and its aura
   (npctint by the totem's name, one glow per element, decision 12; vanilla only).
3. The four totem masteries (the owner, 2026-11-28): cmcatalog 913201-913245, the class's own (category 3, classes
   32768: bit 15 alone, so no Shaman has them), five ranks each, 20 points a rank at levels 20 to 60 as the Shaman's
   class masteries: Enduring Spirits (TotemLife +10% a rank: its totems' hit points, so their life), Spirit Potency
   (TotemPotency +5%: their pulses' figures), Quickened Spirits (TotemRecast +5%: the totem spells' recasts shorter),
   Spirit Reach (TotemReach +10%: their pulses' radius). entity/totem.go reads the words.
4. A Spiritcaller beside each home's quest giver (the owner, 2026-11-28): for each race the row offers the class to
   that the database has (the froglok, racedefs 11-32; the Dragon, 33, once its racedefs row is there: run the tool
   again), the race's start spot as the server picks one for a Totemcaller (its Shaman row, else its first; the
   froglok an eastern human's), the quest giver nearest it in that world, and a Spiritcaller 3 to its side, in its
   body and zone (a copy of its npcs row: npc_type 128, no fight), npc_id its own id. It sells nothing (no npcitem
   row, no merchant bit). Its words (npcdialog by its name, one line a hail, at random: the owner, 2026-11-28, "give
   them dialog explaining the Totemcaller class"): what totems are, how long they stand and how they show on the pet
   bar, the masteries, and that the spells come at level up.
5. Nothing else: no start rows (a class with none starts on its like class's defaultcharacter row of its race, the
   homelands' Shaman rows, and carries the Shaman's startitems: database/newchar.go, startitems.go).

The figures are the plan's placeholders until the balance re-fit. Slows and haste (the owner, 2026-11-28: accepted):
Stone Totem and Totem of Lethargy take the creatures' offence (off_mod) down 15 and 30, Gale Totem raises its group's
10; the engine has no attack-speed effect and needs none. Storm Totem hits every creature in its radius (accepted).

Refused, writing nothing: a database with no heirloom records (the Live Server: decision 10, "Live never gets it"),
an id taken by another spell, a classdefs 15 or totems row of other figures not this tool's. Report by default;
--apply in one transaction; a second --apply finds nothing to do; --undo puts back exactly what was there (a row
changed since is left and listed). The tables classdefs and totems are made here as the Go schema makes them, so the
script can run in before.sh under a binary that does not know them yet.

    python3 -E -s tools/totemcaller_20261128.py --db eqoa.db [--apply | --undo]

TAKES EFFECT: classdefs, totems and the spells at the server's start (the keep restart this runs in); world.custom_classes
(config) turns creation on.
"""
import argparse
import datetime
import json
import sqlite3
import sys

LOG = "totemcaller_1128_log"
SOURCE = "totemcaller_20261128"
DETAIL = "the Totemcaller (the owner, 2026-11-28); tools/totemcaller_20261128.py"
WHO, VIA = "dab", "tool"
CLASS = 15

# the Go schemas, word for word (database/classdefs.go, database/totems.go)
CLASSDEFS_DDL = """CREATE TABLE IF NOT EXISTS classdefs (
		id          INTEGER PRIMARY KEY,
		name        TEXT NOT NULL,
		short_name  TEXT NOT NULL DEFAULT '',
		wire_class  INTEGER NOT NULL,
		like_class  INTEGER NOT NULL,
		bonus_str   INTEGER NOT NULL DEFAULT 0,
		bonus_sta   INTEGER NOT NULL DEFAULT 0,
		bonus_agi   INTEGER NOT NULL DEFAULT 0,
		bonus_dex   INTEGER NOT NULL DEFAULT 0,
		bonus_wis   INTEGER NOT NULL DEFAULT 0,
		bonus_int   INTEGER NOT NULL DEFAULT 0,
		bonus_cha   INTEGER NOT NULL DEFAULT 0,
		stat_mask   INTEGER NOT NULL DEFAULT 0,
		hp_factor   INTEGER NOT NULL DEFAULT 0,
		races       INTEGER NOT NULL DEFAULT 0,
		description TEXT NOT NULL DEFAULT '',
		note        TEXT NOT NULL DEFAULT '',
		source      TEXT NOT NULL DEFAULT 'gm'
	);"""
TOTEMS_DDL = """CREATE TABLE IF NOT EXISTS totems (
		spellid        INTEGER PRIMARY KEY,
		name           TEXT NOT NULL,
		model          INTEGER NOT NULL,
		size           REAL NOT NULL DEFAULT 1,
		hp             INTEGER NOT NULL DEFAULT 5000,
		drain          INTEGER NOT NULL DEFAULT 100,
		pulse_spell    INTEGER NOT NULL DEFAULT 0,
		pulse_every_ms INTEGER NOT NULL DEFAULT 6000,
		radius         REAL NOT NULL DEFAULT 20,
		targets        INTEGER NOT NULL DEFAULT 0,
		aura           TEXT NOT NULL DEFAULT '',
		note           TEXT NOT NULL DEFAULT '',
		source         TEXT NOT NULL DEFAULT 'gm'
	);"""

RACES = (1 << 10) | sum(1 << r for r in range(11, 34))  # the froglok, 11-32, the Dragon 33

CLASSDEF = {"name": "Totemcaller", "short_name": "TOT", "wire_class": 8, "like_class": 8,
            "bonus_str": -10, "bonus_sta": 10, "bonus_agi": 0, "bonus_dex": -5, "bonus_wis": 15, "bonus_int": -10,
            "bonus_cha": 0, "stat_mask": 0, "hp_factor": 0, "races": RACES,
            "description": ("Totemcallers speak with the spirits of fire, water, earth and air, and plant totems that do "
                            "their bidding: they burn foes, mend and quicken companions, and slow the enemy. A Totemcaller "
                            "fights beside its totems, never with a pet."),
            "note": "the owner, 2026-11-28: wire Shaman, its own spells by level (no scrolls), Heirloom only",
            "source": SOURCE}

# bodies (Heirloom petstats), signed as npcs.modelid
FIRE, WATER, EARTH, AIR = 0x8A41623F, 0xE7155302, 0x3787521F, 0xB620381F
KINDRED, FERAL, GUIDE = 0x7E4AEA3D, 0x30F8E159, 0x125E78F0
# one glow per element (decision 12), RGBA as npctint.glow
GLOW = {FIRE: 0xFF2000FF, WATER: 0x2060FFFF, EARTH: 0x40C040FF, AIR: 0xE0F0FFFF, KINDRED: 0xFFD040FF, FERAL: 0xC08040FF,
        GUIDE: 0xC080FFFF}
ICON, ICON_COLOR = 638503769, 486870879  # Spirit of the Wolf's
GROUP, CREATURES = 0, 3


def eff(kind, amount=0, **kw):
    e = {"type": "Statistic Change", "kind": kind, "amount": amount}
    e.update(kw)
    return e


def friendly(duration, *effects):
    return json.dumps({"v": 1, "scope": "group", "target_type": "Friendly", "harmful": False, "duration_s": duration,
                       "stack": 3, "effects": list(effects)}, separators=(",", ":"))


def harmful(duration, *effects):
    return json.dumps({"v": 1, "scope": "target", "target_type": "Enemy", "harmful": True, "duration_s": duration,
                       "stack": 0, "effects": list(effects)}, separators=(",", ":"))


# (level, name, body, size, hp, power, cast s, recast s, every s, radius, targets, pulse name, effects JSON or None,
#  line, what it does)
TOTEMS = [
    (1, "Ember Totem", FIRE, 0.6, 1000, 15, 2, 90, 6, 8, CREATURES, "Ember Pulse",
     harmful(0, eff("hp", -6, level_pct=200, resist="fr")), "", "burns the creatures near it, 6 and 2 a level, every 6 s; stands 60 s"),
    (3, "Totem of Mending", WATER, 0.6, 5000, 40, 2, 300, 30, 20, GROUP, "Mending Pulse",
     friendly(30, eff("hp_tick", 8, level_pct=200)), "", "heals its group over 30 s, 8 and 2 a level a tick, every 30 s"),
    (6, "Stone Totem", EARTH, 0.6, 2000, 60, 2, 180, 12, 12, CREATURES, "Stone Pulse",
     harmful(12, eff("off_mod", -15)), "", "slows the creatures near it (their offence -15) every 12 s; stands 2 min"),
    (12, "Totem of Clarity", AIR, 1.0, 5000, 120, 2, 300, 6, 20, GROUP, "Clarity Pulse",
     friendly(0, eff("power", 3, level_pct=100)), "", "gives its group power every 6 s, 3 and 1 a level"),
    (16, "Spirit of Red", FIRE, 1.0, 5000, 350, 3, 300, 60, 30, GROUP, "Red Spirit",
     friendly(120, eff("speed", 130)), "", "Spirit of the Wolf on its group every 60 s, lasting 2 min (the owner's example)"),
    (16, "Totem of Warding", EARTH, 1.0, 5000, 200, 3, 300, 60, 25, GROUP, "Warding Pulse",
     friendly(120, eff("stat", 0, stat="ac", level_pct=500), *[eff("stat", 0, stat=r, level_pct=100) for r in ("fr", "cr", "lr", "pr", "dr")]),
     "", "its group's AC 5 a level and resists 1 a level, 2 min, every 60 s"),
    (20, "Totem of Thorns", FIRE, 1.0, 5000, 260, 3, 300, 60, 25, GROUP, "Thorns Pulse",
     None, "Group, Damage Shield Decrease Hitpoints by 20, 2min", "a damage shield of 20 on its group, 2 min, every 60 s"),
    (24, "Mire Totem", WATER, 1.0, 2000, 300, 3, 240, 12, 15, CREATURES, "Mire Pulse",
     harmful(12, eff("speed", -30)), "", "snares the creatures near it 30% every 12 s; stands 2 min"),
    (28, "Greater Mending", WATER, 0.9, 5000, 420, 3, 300, 30, 25, GROUP, "Greater Mending Pulse",
     friendly(30, eff("hp_tick", 20, level_pct=300)), "", "heals its group over 30 s, 20 and 3 a level a tick, every 30 s"),
    (32, "Gale Totem", AIR, 1.0, 5000, 480, 3, 300, 60, 25, GROUP, "Gale Pulse",
     friendly(120, eff("off_mod", 10)), "", "its group's offence +10 (in place of an attack speed the engine lacks), 2 min"),
    (36, "Inferno Totem", FIRE, 1.2, 1500, 520, 3, 120, 6, 12, CREATURES, "Inferno Pulse",
     harmful(0, eff("hp", -40, level_pct=400, resist="fr")), "", "burns the creatures near it, 40 and 4 a level, every 6 s; stands 90 s"),
    (40, "Spirit of the Pack", FERAL, 1.0, 5000, 600, 3, 300, 60, 35, GROUP, "Pack Spirit",
     friendly(120, eff("speed", 130), eff("stat", 0, stat="str", level_pct=50), eff("stat", 0, stat="agi", level_pct=50)),
     "", "Spirit of the Wolf and STR and AGI half a level on its group, 2 min, every 60 s"),
    (44, "Totem of Lethargy", EARTH, 1.2, 2000, 650, 3, 240, 12, 15, CREATURES, "Lethargy Pulse",
     harmful(12, eff("off_mod", -30)), "", "slows the creatures near it (their offence -30) every 12 s; stands 2 min"),
    (48, "Totem of Renewal", GUIDE, 1.0, 5000, 750, 3, 300, 6, 25, GROUP, "Renewal Pulse",
     friendly(0, eff("hp", 10, level_pct=100), eff("power", 5, level_pct=50)), "", "its group 10 HP and a level, 5 power and half a level, every 6 s"),
    (52, "Storm Totem", AIR, 1.2, 1500, 820, 3, 120, 6, 15, CREATURES, "Storm Pulse",
     harmful(0, eff("hp", -60, level_pct=400, resist="cr")), "", "lightning on the creatures near it, 60 and 4 a level, every 6 s; stands 90 s"),
    (56, "Totem of Rebirth", KINDRED, 1.0, 5000, 1000, 5, 900, 12, 20, GROUP, "Rebirth Pulse",
     friendly(0, eff("resurrect", 0, rez_pct=75)), "", "revives its group's dead near it at 75% of their latest death's debt, every 12 s"),
    (60, "Ancestral Totem", GUIDE, 1.5, 5000, 1500, 5, 600, 60, 35, GROUP, "Ancestral Pulse",
     friendly(120, eff("hp_tick", 10, level_pct=200), eff("stat", 0, stat="ac", level_pct=500), eff("speed", 130),
              eff("stat", 0, stat="str", level_pct=50), eff("stat", 0, stat="agi", level_pct=50)),
     "", "Renewal's, Warding's and the Pack's in one on its group, 2 min, every 60 s (the capstone)"),
]
PLANT0, PULSE0 = 913001, 913101

# (mastery, its effects word, percent a rank, what it says)
MASTERIES = [
    ("Enduring Spirits", "TotemLife", 10, "Your totems stand longer: their hit points"),
    ("Spirit Potency", "TotemPotency", 5, "Your totems' pulses are stronger: their figures"),
    ("Quickened Spirits", "TotemRecast", 5, "Your totem spells come back sooner: their recasts"),
    ("Spirit Reach", "TotemReach", 10, "Your totems' pulses reach farther: their radius"),
]
CM0 = 913201
SPIRITCALLER = "Spiritcaller"
SPIRITCALLER_OFFSET = 3.0
# the Spiritcallers' words (%p the hearer's name, as npcdialog's)
SPIRITCALLER_LINES = [
    "The spirits of fire, water, earth and air answer a Totemcaller, %p. Call one into a totem and it works for you where it stands.",
    "A totem is rooted where you plant it. No foe can strike it and no blade can find it; only time wears it away.",
    "Watch your pet window when a totem stands: its strength there is its time. When it runs out, the spirit goes home.",
    "Plant as many totems as the spirits allow. Each call must rest before it is made again, and each totem lasts its own while.",
    "Fire totems burn and slow, water totems mend and snare, earth totems ward and weigh down, air totems quicken and strike.",
    "A Totemcaller keeps no beast at heel. Your totems are your companions, and they leave you if you fall, leave the land or rest.",
    "You need no scrolls, %p. As you grow, the spirits teach you their new calls themselves.",
    "Masters of the totems learn four ways: Enduring Spirits for longer totems, Spirit Potency for stronger ones, Quickened Spirits to call them sooner, Spirit Reach to carry them farther.",
    "At sixteen winters the Spirit of Red comes to you: it sends your companions running like the wolf.",
    "The deepest of the calls brings back the fallen. Totem of Rebirth, it is named. Earn it.",
]

LOG_DDL = f"""CREATE TABLE IF NOT EXISTS {LOG} (
    seq    INTEGER PRIMARY KEY AUTOINCREMENT,
    tbl    TEXT NOT NULL,
    rowkey TEXT NOT NULL,
    before TEXT,
    after  TEXT NOT NULL,
    audit  INTEGER NOT NULL
)"""


def signed(v):
    return v - (1 << 32) if v >= 1 << 31 else v


def table(db, name):
    return db.execute("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?", (name,)).fetchone() is not None


def row(db, tbl, key):
    if not table(db, tbl):
        return None
    where = " AND ".join(f"{k} = ?" for k in key)
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where}", tuple(key.values()))
    r = cur.fetchone()
    return None if r is None else dict(zip([d[0] for d in cur.description], r))


def go_json(m):
    return None if m is None else json.dumps(m, separators=(",", ":"), sort_keys=True, default=str)


def audit(db, tbl, key, action, before, after):
    acct = db.execute("SELECT accountid FROM accountinfo WHERE username = ?", (WHO,)).fetchone() if table(db, "accountinfo") else None
    at = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    cur = db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
                     "VALUES (?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?)",
                     (at, acct[0] if acct else 0, WHO, VIA, action, tbl, go_json(key), go_json(before), go_json(after), DETAIL))
    return cur.lastrowid


def put(db, tbl, key, want):
    before = row(db, tbl, key)
    where = " AND ".join(f"{k} = ?" for k in key)
    if want is None:
        db.execute(f"DELETE FROM {tbl} WHERE {where}", tuple(key.values()))
        action = "delete"
    elif before is None:
        cols = dict(key, **want)
        db.execute(f"INSERT INTO {tbl} ({', '.join(cols)}) VALUES ({', '.join('?' * len(cols))})", tuple(cols.values()))
        action = "insert"
    else:
        sets = {k: v for k, v in want.items() if k not in key}
        db.execute(f"UPDATE {tbl} SET {', '.join(f'{k} = ?' for k in sets)} WHERE {where}", tuple(sets.values()) + tuple(key.values()))
        action = "update"
    after = row(db, tbl, key)
    return key, before, after, audit(db, tbl, key, action, before, after)


def wanted():
    """Every row the tool writes: [(tbl, key, want)], in order."""
    out = [("classdefs", {"id": CLASS}, dict(CLASSDEF))]
    for i, (lvl, name, body, size, hp, power, cast, recast, every, radius, targets, pname, effects, line, does) in enumerate(TOTEMS):
        plant, pulse = PLANT0 + i, PULSE0 + i
        out.append(("spellpattern", {"spellid": plant}, {"abilitylvl": lvl, "unk2": 0, "unk3": 0, "range": 0, "casttime": cast,
                                                          "power": power, "iconColor": ICON_COLOR, "icon": ICON, "scope": 0,
                                                          "recast": recast, "eqprequire": -1, "spellname": name,
                                                          "spelldesc": f"Plants a {name.lower()} at your feet that {does}."[:250]}))
        out.append(("spelleffect", {"spellid": plant}, {"line": "Self, plant a totem", "fxdict": 0, "source": SOURCE, "effects": ""}))
        out.append(("spellpattern", {"spellid": pulse}, {"abilitylvl": lvl, "unk2": 0, "unk3": 0, "range": 0, "casttime": 0,
                                                          "power": 0, "iconColor": ICON_COLOR, "icon": ICON,
                                                          "scope": 2 if targets == GROUP else 1, "recast": 0, "eqprequire": -1,
                                                          "spellname": pname, "spelldesc": f"{name}'s pulse."}))
        out.append(("spelleffect", {"spellid": pulse}, {"line": line or f"{'Group' if targets == GROUP else 'Target'}, {pname}",
                                                         "fxdict": 0, "source": SOURCE, "effects": effects or ""}))
        out.append(("totems", {"spellid": plant}, {"name": name, "model": signed(body), "size": size, "hp": hp, "drain": 100,
                                                    "pulse_spell": pulse, "pulse_every_ms": every * 1000, "radius": float(radius),
                                                    "targets": targets, "aura": name, "note": does, "source": SOURCE}))
        out.append(("classspells", {"class": CLASS, "spellid": plant}, {"source": SOURCE}))
        out.append(("npctint", {"name": name}, {"color": 0xFFFFFFFF, "glow": GLOW[body], "aura_kind": 0, "aura_source": 0,
                                                 "aura_nodes": 0, "note": "the Totemcaller's totem: its element's glow (decision 12)",
                                                 "source": SOURCE}))
    for m, (mastery, word, per, says) in enumerate(MASTERIES):
        for rank in range(1, 6):
            cid = CM0 + m * 10 + rank - 1
            out.append(("cmcatalog", {"id": cid}, {"category": 3, "classes": 1 << CLASS, "races": 2047, "mastery": mastery,
                                                   "rank": rank, "name": f"{mastery} {rank}", "parent": cid - 1 if rank > 1 else 0,
                                                   "cost": 20, "level": 10 + 10 * rank, "spent": 0, "minstats": "",
                                                   "requires": "", "require_spells": "", "effects": f"{word}:{per}",
                                                   "adds": "", "add_spells": "", "removes": "", "remove_spells": "",
                                                   "description": f"{says} {per}% more a rank.", "enabled": 1,
                                                   "source": SOURCE}))
    return out


def start_spot(db, race):
    """The start row a Totemcaller of race takes (database/newchar.go's placeOf: its own rows, the Shaman's first,
    a server's own world first; the froglok an eastern human's), (x, y, z, world), or None."""
    hum = 0
    if race == 10:
        race, hum = 0, 1
    r = db.execute("""SELECT x, y, COALESCE(z, 0), COALESCE(world, 0) FROM defaultcharacter WHERE race = ?
        ORDER BY humType = ? DESC, tclass = ? DESC, (tclass = ? AND COALESCE(world, 0) >= 6) DESC, tclass = 8 DESC, humType, tclass
        LIMIT 1""", (race, hum, CLASS, CLASS)).fetchone()
    return r


def spiritcallers(db):
    """[(race, the giver's row, the Spiritcaller's row)] for each race offered the class that has a home here."""
    races = [10] + [r[0] for r in db.execute("SELECT id FROM racedefs WHERE id BETWEEN 11 AND 33 ORDER BY id")] \
        if table(db, "racedefs") else [10]
    out = []
    for race in races:
        if not (RACES >> race) & 1:
            continue
        spot = start_spot(db, race)
        if spot is None:
            continue
        x, y, z, world = spot
        g = db.execute("""SELECT * FROM npcs WHERE world = ? AND npc_name IN (SELECT DISTINCT giver FROM quests)
            AND npc_name != ? ORDER BY (x_coord - ?) * (x_coord - ?) + (z_coord - ?) * (z_coord - ?) LIMIT 1""",
                       (world, SPIRITCALLER, x, x, z, z)).fetchone() if table(db, "quests") else None
        if g is None:
            continue
        cols = [d[1] for d in db.execute("PRAGMA table_info(npcs)")]
        giver = dict(zip(cols, g))
        want = {k: v for k, v in giver.items() if k not in ("id", "npc_id")}
        want.update({"npc_name": SPIRITCALLER, "x_coord": giver["x_coord"] + SPIRITCALLER_OFFSET, "dt_kill": None})
        out.append((race, giver, want))
    return out


def plan(db):
    writes, lines, refusals = [], [], []
    for t in ("spellpattern", "spelleffect", "classspells", "npctint", "cmcatalog", "gm_audit"):
        if not table(db, t):
            refusals.append(f"no {t} table here")
    if refusals:
        return writes, lines, refusals
    if not table(db, "heirlooms") or db.execute("SELECT COUNT(*) FROM heirlooms").fetchone()[0] == 0:
        return writes, lines, ["no heirloom records: this is not Heirloom (the Live Server never gets the Totemcaller)"]
    for ddl, t in ((CLASSDEFS_DDL, "classdefs"), (TOTEMS_DDL, "totems")):
        if not table(db, t):
            writes.append(("ddl", t, ddl))
            lines.append(f"  table {t} made (the Go schema's)")
    npctint_cols = {r[1] for r in db.execute("PRAGMA table_info(npctint)")}
    for tbl, key, want in wanted():
        if tbl == "npctint":
            want = {k: v for k, v in want.items() if k in npctint_cols}
        cur = row(db, tbl, key)
        mine = cur is not None and cur.get("source") == SOURCE
        if tbl == "spellpattern" and cur is not None and cur["spellname"] != want["spellname"]:
            refusals.append(f"spellpattern {key['spellid']} is {cur['spellname']!r}, not free")
            continue
        if tbl in ("classdefs", "totems", "npctint", "spelleffect", "cmcatalog") and cur is not None and not mine and \
                {k: cur.get(k) for k in want} != want:
            refusals.append(f"{tbl} {go_json(key)} holds another's row ({cur.get('name') or cur.get('line')!r}): not this tool's")
            continue
        if cur is not None and {k: cur.get(k) for k in want} == want:
            continue
        writes.append((tbl, key, want))
    if table(db, "npcs"):
        for race, giver, want in spiritcallers(db):
            near = db.execute("""SELECT id FROM npcs WHERE npc_name = ? AND world = ? AND abs(x_coord - ?) < 6 AND abs(z_coord - ?) < 6""",
                              (SPIRITCALLER, want["world"], want["x_coord"], want["z_coord"])).fetchone()
            if near:
                continue
            writes.append(("npcs", None, want))
            lines.append(f"  race {race}: a Spiritcaller beside {giver['npc_name']} (row {giver['id']}), world {want['world']} "
                         f"({want['x_coord']:.1f}, {want['z_coord']:.1f})")
    if table(db, "npcdialog"):
        cols = {r[1] for r in db.execute("PRAGMA table_info(npcdialog)")}
        for line in SPIRITCALLER_LINES:
            if len(line) > 250 or "|" in line:
                refusals.append(f"a Spiritcaller line of {len(line)} characters (at most 250, no '|')")
            if db.execute("SELECT 1 FROM npcdialog WHERE name = ? AND line = ?", (SPIRITCALLER, line)).fetchone():
                continue
            want = {"town": "", "role": "", "name": SPIRITCALLER, "mood": "", "race": -1, "line": line, "weight": 1, "source": SOURCE}
            writes.append(("npcdialog", None, {k: v for k, v in want.items() if k in cols}))
    n = {}
    for tbl, _, _ in writes:
        n[tbl] = n.get(tbl, 0) + 1
    lines.append("  rows to write: " + (", ".join(f"{t} {c}" for t, c in sorted(n.items())) or "none"))
    for i, t in enumerate(TOTEMS):
        lines.append(f"  L{t[0]:>2} {t[1]} (spell {PLANT0 + i}, pulse {PULSE0 + i}): {t[14]}")
    return writes, lines, refusals


def apply(db, writes):
    db.execute(LOG_DDL)
    for tbl, key, want in writes:
        if tbl == "ddl":
            db.execute(want)
            n = audit(db, key, {}, "create", None, {"sql": want})
            db.execute(f"INSERT INTO {LOG} (tbl, rowkey, before, after, audit) VALUES ('ddl', ?, NULL, ?, ?)", (key, want, n))
            continue
        if key is None and tbl == "npcs":  # a new NPC: the next id, its npc_id its own
            nid = db.execute("SELECT COALESCE(MAX(id), 0) + 1 FROM npcs").fetchone()[0]
            key, want = {"id": nid}, dict(want, npc_id=nid)
        elif key is None:  # a new row of an autoincrement table
            key = {"id": db.execute(f"SELECT COALESCE(MAX(id), 0) + 1 FROM {tbl}").fetchone()[0]}
        key, before, after, n = put(db, tbl, key, want)
        db.execute(f"INSERT INTO {LOG} (tbl, rowkey, before, after, audit) VALUES (?, ?, ?, ?, ?)",
                   (tbl, go_json(key), go_json(before), go_json(after), n))
    return len(writes)


def undo(db):
    """Every logged write put back, last first; a row changed since is left and listed; a table this tool made is
    dropped once empty."""
    back, left = 0, []
    if not table(db, LOG):
        return back, left
    for seq, tbl, rowkey, before, after in db.execute(f"SELECT seq, tbl, rowkey, before, after FROM {LOG} ORDER BY seq DESC").fetchall():
        if tbl == "ddl":
            if db.execute(f"SELECT COUNT(*) FROM {rowkey}").fetchone()[0]:
                left.append(f"table {rowkey}: holds rows, left")
                continue
            db.execute(f"DROP TABLE {rowkey}")
            audit(db, rowkey, {}, "drop", {"sql": after}, None)
            db.execute(f"DELETE FROM {LOG} WHERE seq = ?", (seq,))
            back += 1
            continue
        key = json.loads(rowkey)
        if tbl == "classdefs" and before is None:
            held = db.execute("SELECT COUNT(*) FROM characters WHERE tclass = ?", (CLASS,)).fetchone()[0] if table(db, "characters") else 0
            if held:
                left.append(f"classdefs 15: {held} characters of the class remain, left (move them first)")
                continue
        if go_json(row(db, tbl, key)) != after:
            left.append(f"{tbl} {rowkey}: changed since, left as it is")
            continue
        b = json.loads(before) if before else None
        put(db, tbl, key, None if b is None else {k: v for k, v in b.items() if k not in key})
        db.execute(f"DELETE FROM {LOG} WHERE seq = ?", (seq,))
        back += 1
    if not left:
        db.execute(f"DROP TABLE {LOG}")
    return back, left


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args(argv)
    db = sqlite3.connect(a.db, isolation_level=None, timeout=30)
    db.execute("BEGIN IMMEDIATE")
    try:
        if a.undo:
            back, left = undo(db)
            db.execute("COMMIT")
            print(f"undone: {back} rows back" + "".join(f"\n  left: {w}" for w in left))
            return 0 if not left else 1
        writes, lines, refusals = plan(db)
        print("\n".join(lines))
        if refusals:
            db.execute("ROLLBACK")
            print("REFUSED, nothing written:" + "".join(f"\n  {r}" for r in refusals))
            return 1
        if not writes:
            db.execute("ROLLBACK")
            print("nothing to do")
            return 0
        if not a.apply:
            db.execute("ROLLBACK")
            print(f"(report only: {len(writes)} writes; --apply to write)")
            return 0
        n = apply(db, writes)
        db.execute("COMMIT")
        print(f"applied: {n} writes, in gm_audit and {LOG}; the server reads them at its start")
        return 0
    except BaseException:
        db.execute("ROLLBACK")
        raise
    finally:
        db.close()


if __name__ == "__main__":
    sys.exit(main())
