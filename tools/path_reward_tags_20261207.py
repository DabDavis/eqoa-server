#!/usr/bin/env python3
"""The class path quests' options say what a path pick is and who the level 49 and 60 rewards are for, and the rewards get
the era's abilities they lack (jibrish, 2026-12-07: "It should offer own path or a broken version of the other path if
applicable"; then: "if a player picked path 1 at level 20 and level 30, then path 2 at 40 - those would all be the normal
spells. However, since they were mixed, it would offer a weakened version of both paths at 49 and 60"; then, the era read:
level 60 as the era had it, and the era's abilities a reward lacks added where a record of them exists).

The live game's rule and its weaker abilities (handlers/questpathoptions.go): Prima's guide (2003) gives each class's level
49 pair of each path, "Specialized" and "Non-Specialized", abilities of their own of the same kind and lower values (Infinite
Mind's 640 power, Boundless Mind's 540); a character of one path at 20, 30 and 40 took its path's specialized one, one who
mixed them the non-specialized of each (Allakhazam, 2005: "if you switch paths neither spell will be specialized"); ours, by
jibrish's word, one of a single path may take the other path's non-specialized instead. At 60 (TeamJosh's epic guide, 2007;
SOE's updates of 2005-08-29 and 2005-10-04) a path's specialists chose its two epic abilities, the "Broken" (mixed) the 49
specialized of each path, everyone a third. So the weaker versions are those records, named here (ERA49, ERA60): none is
made, and no factor scales anything.

The quests are the import's (quests.source "EQOA-Data <key> (tools/import_quests.py)", as handlers/rehabpaths.go reads it):
  - the level 20 city and homeland class quests (1-20/<city>/<class>/L20, homelands/<race>/L20/<class>) and the level 30
    and 40 path rewards (30,40,49/<group>/L<30|40>-<class>): each option gets "path", the class line it is of, named by the line's first spell (archivistPathLines, LINES
    below, held to it by the test). It asks no one less: these picks stay free. Matched by the names of its spells
    (spellpattern) and items (itempattern: a level 20 pick's scroll is named as its spell), each read as the server's
    exactKey reads one ("Ascended " before it read as its base); an option giving a spell of no line, at a step where others
    matched, by elimination: the class's one line in play (matched by any of its picks here) no option of the step matched,
    when every such option gives the same spells; else it is left;
  - the level 49 path reward (30,40,49/<group>/L49-<class>): an option giving a path's specialized ability (ERA49) gets
    "for" that path; one giving its non-specialized ability "for" the class's other lines and "mixed";
  - the level 60 epic reward's ability step (60/<group>/reward-<class>): a path's epic abilities (ERA60) "for" that path, a
    path's 49 specialized (the Broken reward) "for" "mixed" (and a line of no specialized 49: the paladin's Barrier, the
    cleric's Elemental), the third choice "all"; an epic ability of no table name, where exactly one path's are missing,
    by elimination.
An unmatched level 49 or 60 ability stays outside the offer. A tagged pick that bundled spells retains its designated
ability and gear at the same index. Existing "path" and "for" tags are preserved.

Then, at a 49 or 60 step that offers any of them, each era ability it lacks is added, at the end (a pick kept keeps its
option; a box of six shows the step as it was): a path's specialized or non-specialized 49, a path's named epic ability, the
Broken reward's 49 specialized of each path. Its record is found by name: "Ascended <name>" on a step whose spells are
Ascended (the 60 epics on Heirloom: tools/ascended_epics_20261111.py), the plain one otherwise; a class's own (classspells)
first. A 49 that pairs its ability with a weapon gets one option a weapon its options give ("<ability> and the <weapon>").
No record: "missing record", nothing made. A choice keeps at most 12 options (database.MaxForStepOptions). The report
prints every option it would add (quest, step, answer, spell id, items, for) and every missing record.

The server before the code ignores "path" and "for" (unknown fields) and keeps only six options: run --apply in the keep
restart's before.sh that brings the code (the quests are read at the server's start or a GM panel quest save). Report only
by default; --apply writes every step in one transaction, a gm_audit line each and a row in path_reward_tags_1207_log; a
second run finds nothing to do; --undo puts back every logged step whose choices are still what this tool wrote (its tags
and added options gone; else it is named and left).

    python3 -E -s tools/path_reward_tags_20261207.py --db eqoa.db [--apply | --undo]
"""
import argparse
import datetime
import json
import re
import sqlite3
import sys

LOG = "path_reward_tags_1207_log"
WHO, VIA = "claude", "tool"
DETAIL = ("the level 49 and 60 path rewards ask what the path picks earned, with the era's abilities they lacked (jibrish, "
          "2026-12-07; Prima 2003, TeamJosh 2007): tools/path_reward_tags_20261207.py")
MIXED = "mixed"  # database.MixedPaths
EVERYONE = "all"  # handlers/questpathoptions.go
MAX_FOR_OPTIONS = 12  # database.MaxForStepOptions: a choice whose options say "for" keeps twelve

# database.TransferClassSlugs: the classes as the import's keys spell them, by class id
SLUGS = ["warrior", "ranger", "paladin", "shadowknight", "monk", "bard", "rogue", "druid", "shaman", "cleric", "magician",
         "necromancer", "enchanter", "wizard", "alchemist"]

# handlers/archivistpaths.go's archivistPathLines, class id -> lines (a line's first is its name); the test holds them equal
LINES = {
    0: [["Roar", "Howl", "Battlecry", "Warcry", "Bellow"],
        ["Pillar of Strength", "Pillar of Force", "Pillar of Heroics", "Pillar of Deeds", "Pillar of Might"]],
    1: [["Raven Eye", "Hawk Eye", "Falcon Eye", "Eagle Eye", "Sparrow Eye"],
        ["Windblade", "Shockblade", "Stormblade", "Natureblade", "Strikeblade"]],
    2: [["Gleaming Bastion", "Hallowed Bastion", "Sacred Bastion", "Blessed Bastion", "Shining Bastion"],
        ["Secure", "Bolster", "Reinforce", "Bulwark", "Fortify"],
        ["Marble Barrier", "Granite Barrier", "Iron Barrier", "Steel Barrier", "Clay Barrier"]],
    3: [["Bloodraven", "Bloodleech", "Bloodghoul", "Bloodwraith", "Bloodwasp"],
        ["Umbral Tower", "Grim Tower", "Cursed Tower", "Doom Tower", "Shadow Tower"]],
    4: [["Adamant Stance", "Iron Stance", "Diamond Stance", "Steel Stance", "Stone Stance"],
        ["Deft Strike", "Balanced Strike", "Masterful Strike", "Facile Strike", "Stasis Strike"]],
    5: [["Power Twist", "Power Jig", "Power Groove", "Power Vibe", "Power Dance"],
        ["Flowing Flurry", "Fluid Flurry", "Decisive Flurry", "Elegant Flurry", "Sweeping Flurry"]],
    6: [["Evasion", "Evade", "Elude", "Escape", "Avoidance"],
        ["Lesser Wound", "Wound", "Grievous Wound", "Mortal Wound", "Minor Wound"]],
    7: [["Emberspark", "Inflame", "Emblaze", "Calefaction", "Enkindle"],
        ["Crawling Health", "Verdant Health", "Blooming Health", "Flowering Health", "Creeping Health"]],
    8: [["Sickening Wind", "Wilting Wind", "Withering Wind", "Decaying Wind"],
        ["Spiritual Guard", "Spiritual Hunter", "Spiritual Warrior", "Spiritual Guide"]],
    9: [["Poison Ward", "Flame Ward", "Disease Ward"],
        ["Bind Wounds", "Quick Stitching", "First Aid", "Remedy", "Field Dress"],
        ["Elemental Guard", "Elemental Barrier", "Elemental Bulwark", "Elemental Ward"]],
    10: [["Burning Mark", "Earthen Mark", "Elemental Mark", "Frozen Mark"],
         ["Ice Shard", "Fiery Pebble", "Frost Orb", "Lava Stone"]],
    11: [["Blood Squall", "Blood Storm", "Blood Tempest", "Blood Vortex", "Blood Gale"],
         ["Power Squall", "Power Storm", "Power Tempest", "Power Vortex", "Power Gale"]],
    12: [["Expansive Mind", "Limitless Mind", "Boundless Mind", "Infinite Mind", "Spacious Mind"],
         ["Power Jet", "Power Surge", "Power Stream", "Power Flux", "Power Boon"]],
    13: [["Static Clash", "Freezing Clash", "Burning Clash", "Shocking Clash", "Blazing Clash"],
         ["Mental Surge", "Mental Boost", "Heightened Mind", "Towering Mind", "Mental Focus"]],
    14: [["Teacher's Knack", "Professor's Knack", "Dean's Knack", "Inventor's Knack", "Student's Knack"],
         ["Moradhim Cocktail", "Neriak Cocktail", "Freeport Cocktail", "Qeynos Cocktail", "Klik'Anon Cocktail"]],
}

# The level 49 path abilities, class -> line (LINES' first name) -> (non-specialized, specialized) names: Prima's guide
# (2003-11, its class pages: "Level 49 Non-Specialized: Battlecry or Pillar of Deeds"). Also, as the server spells them: the
# bard's combat path as Flurries (renamed 2026-11-30) and "Power Grove"; the cleric's resist path after Class Balancing
# (2006: Elemental Bulwark unspecialized, Ward of Blessings specialized, SOE's test notes), the server's pair, first. A
# name's first spelling with a record is the one an added option gives.
ERA49 = {
    0: {"Roar": (["Battlecry"], ["Warcry"]), "Pillar of Strength": (["Pillar of Deeds"], ["Pillar of Heroics"])},
    1: {"Raven Eye": (["Falcon Eye"], ["Eagle Eye"]), "Windblade": (["Stormblade"], ["Natureblade"])},
    2: {"Gleaming Bastion": (["Sacred Bastion"], ["Blessed Bastion"]), "Secure": (["Reinforce"], ["Bulwark"])},
    3: {"Bloodraven": (["Bloodghoul"], ["Bloodwraith"]), "Umbral Tower": (["Doom Tower"], ["Cursed Tower"])},
    4: {"Adamant Stance": (["Steel Stance"], ["Diamond Stance"]), "Deft Strike": (["Facile Strike"], ["Masterful Strike"])},
    5: {"Power Twist": (["Power Vibe"], ["Power Groove", "Power Grove"]),
        "Flowing Flurry": (["Decisive Flurry", "Decisive Combat"], ["Elegant Flurry", "Elegant Combat"])},
    6: {"Evasion": (["Elude"], ["Escape"]), "Lesser Wound": (["Grievous Wound"], ["Mortal Wound"])},
    7: {"Emberspark": (["Emblaze"], ["Calefaction"]), "Crawling Health": (["Blooming Health"], ["Flowering Health"])},
    8: {"Sickening Wind": (["Withering Wind"], ["Atrophic Wind"]),
        "Spiritual Guard": (["Spiritual Warrior"], ["Spiritual Slayer"])},
    9: {"Poison Ward": (["Elemental Bulwark", "Ice Ward"], ["Ward of Blessings", "Lightning Ward"]),
        "Bind Wounds": (["First Aid"], ["Remedy"])},
    10: {"Burning Mark": (["Shocking Mark"], ["Elemental Mark"]), "Ice Shard": (["Frost Orb"], ["Scoria Stone"])},
    11: {"Blood Squall": (["Blood Tempest"], ["Blood Vortex"]), "Power Squall": (["Power Tempest"], ["Power Vortex"])},
    12: {"Expansive Mind": (["Boundless Mind"], ["Infinite Mind"]), "Power Jet": (["Power Stream"], ["Power Flux"])},
    13: {"Static Clash": (["Burning Clash"], ["Shocking Clash"]), "Mental Surge": (["Heightened Mind"], ["Towering Mind"])},
    14: {"Teacher's Knack": (["Dean's Knack"], ["Inventor's Knack"]),
         "Moradhim Cocktail": (["Qeynos Cocktail"], ["Freeport Cocktail"])},
}

# The level 60 epic abilities, class -> line -> its specialists' two, each its spellings (the first with a record is the
# one an added option gives), and "" -> the third, everyone's: TeamJosh's epic60 guide (Wayback 2007-07-30) and SOE's update
# of 2005-10-04, with the server's spellings. Not named there: the paladin's Bulwark path's two, the necromancer's Blood
# path's, the alchemist's second Knack and the magician's second Scoria (an epic of no name here is placed by
# elimination, never added); the paladin's Bastion two are inferred (SOE's descriptions match TeamJosh's two).
ERA60 = {
    0: {"Roar": [["Jakai's Rallying Cry"], ["Jakai's Invigorating Bellow"]],
        "Pillar of Strength": [["Ozmo's Maternal Asperation"], ["Ozmo's Unrelenting Ridicule"]], "": [["Punt"]]},
    1: {"Windblade": [["Graal's Venomus Strike", "Graal's Venomous Strike"], ["Graal's Final Strike"]],
        "Raven Eye": [["Gelledyn's Perfect Vision"], ["Gelledyn's Feral Imitation"]], "": [["Glimmering Blades"]]},
    2: {"Gleaming Bastion": [["Ozmo's Infuriating Jeer"], ["Ozmo's Careful Teasing"]], "Secure": [],
        "": [["Celestial Light"]]},
    3: {"Bloodraven": [["Quil'Eyne's Unspeakable Hunger"], ["Quil'Eyne's Cruel Embrace"]],
        "Umbral Tower": [["Ozmo's Echoing Mockery"], ["Goading Ridicule", "Ozmo's Goading Ridicule"]],
        "": [["Infectious Aura"]]},
    4: {"Deft Strike": [["Penetrating Blow"], ["Staggering Shot"]],
        "Adamant Stance": [["Melinis' Tranquil Stance"], ["Melinus' Harmonius Thoughts", "Melinis' Harmonious Thoughts"]],
        "": [["Strike of the Serpent"]]},
    5: {"Power Twist": [["Celedonicus' Inspiring Performance"], ["Celedonicus' Grand Finale"]],
        "Flowing Flurry": [["Pulsing Flurry", "Mervol's Pulsing Backbeat"], ["Staccato Flurry", "Mervol's Staccato Rhythm"]],
        "": [["Pandemonium"]]},
    6: {"Lesser Wound": [["Sothimus Critical wounding"], ["Sothimus Artiteral Targetting", "Sothimus Arterial Targeting"]],
        "Evasion": [["Rashiroz's Perfect Evasion"], ["Rashiroz's Persistent Vanishing"]], "": [["Strategic Blow"]]},
    7: {"Crawling Health": [["Mai'adra's Steadfast Assistance"], ["Mai`adra's Unrelenting Hope"]],
        "Emberspark": [["Synder's Burning Hatred"], ["Synder's Malevolent Mindset", "Synder's Burning Mindset"]],
        "": [["Shield of 1000 Needles", "Nature's Embrace"]]},
    8: {"Spiritual Guard": [["Yalgima's Fearsome Companion"], ["Yalgima's Menacing Defender"]],
        "Sickening Wind": [["Debilitating Hex"], ["Sinister Cantrip"]], "": [["Ethereal Healing"]]},
    9: {"Bind Wounds": [["Ruddish's Unassailable Faith"], ["Ruddish's Inspiring Piety"]],
        "Poison Ward": [["Mega's Mighty Carapace", "Megametamilipizion's Mighty Carapace"],
                        ["Mega's Clutch Ward", "Megametamilipizion's Clutch Ward"]], "": [["Abolish Death"]]},
    10: {"Burning Mark": [["Magi`Kot's Good Breeding"], ["Magi`Kot's Sacrificial Breeding"]],
         "Ice Shard": [["Teledic's Chilling Breath"]], "": [["Superior Mana Stone"]]},
    11: {"Power Squall": [["Calidux's Equitable Division"], ["Calidux's Insatiable Appetite"]], "Blood Squall": [],
         "": [["Agonize Death", "Agonize Undead", "Agony of the Dead"]]},
    12: {"Power Jet": [["Ahrianna's Generous Gift"], ["Ahrianna's Blessed Boon"]],
         "Expansive Mind": [["Jen`Tylis' Overarching Greed"], ["Jen`Tylis' Lust for Power"]],
         "": [["Eldritch Rune", "Eldrich Rune"]]},
    13: {"Mental Surge": [["Aktrana's Tower of Will"], ["Aktrana's Cerebral Fortress"]],
         "Static Clash": [["Vylinnuza's Tidal Destruction"], ["Vylinnuza's Merciless Undertow"]], "": [["Manaburn"]]},
    14: {"Moradhim Cocktail": [["Severupidus' Cocktail of Torment"], ["Severupidus' Cocktail of Death"]],
         "Teacher's Knack": [["Visage"]], "": [["Refreshing Concoction"]]},
}

RE_SOURCE = re.compile(r"^EQOA-Data (\S+) \(tools/import_quests\.py\)$")
RE_L20 = re.compile(r"^1-20/[^/]+/([a-z]+)/L20$")
RE_HOMELAND_L20 = re.compile(r"^homelands/[^/]+/L20/([a-z]+)$")
RE_REWARD = re.compile(r"^30,40,49/group-[^/]+/L(30|40|49)-([a-z]+)$")
RE_EPIC = re.compile(r"^60/[^/]+/reward-([a-z]+)$")  # handlers/dabrishepic.go's reEpic60Key
CLASS_TAG = re.compile(r"\s*\((?:[A-Za-z]{2,3}(?:\s*[,/]\s*)?)+\)\s*$")  # handlers/scribe.go's classTag


def exact_key(name):
    """handlers/scribe.go's exactKey: a name trimmed, a trailing $ and class tag off, ` as ', any case, spaces as one."""
    n = (name or "").strip()
    n = (n[:-1] if n.endswith("$") else n).strip()
    n = CLASS_TAG.sub("", n).replace("`", "'")
    return " ".join(n.lower().split())


def now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def go_json(m):
    return json.dumps(m, separators=(",", ":"), sort_keys=True, default=str)


def has_table(db, name):
    return db.execute("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?", (name,)).fetchone() is not None


def ints(s):
    out = []
    for f in str(s or "").split(","):
        f = f.strip()
        if f:
            try:
                out.append(int(f))
            except ValueError:
                pass
    return out


def item_ids(s):
    """The items of an option ("patternid*count, ..."), their ids."""
    out = []
    for f in str(s or "").split(","):
        f = f.strip().split("*")[0].strip()
        if f:
            try:
                out.append(int(f))
            except ValueError:
                pass
    return out


def path_quests(db):
    """Every import path quest: (questid, class, level, name) by id; level 20 a class quest's pick, 60 an epic reward."""
    out = []
    for qid, name, source in db.execute("SELECT questid, name, source FROM quests ORDER BY questid"):
        m = RE_SOURCE.match((source or "").strip())
        if not m:
            continue
        key = m.group(1)
        if (k := RE_L20.match(key) or RE_HOMELAND_L20.match(key)) and k.group(1) in SLUGS:
            out.append((qid, SLUGS.index(k.group(1)), 20, name))
        elif (k := RE_REWARD.match(key)) and k.group(2) in SLUGS:
            out.append((qid, SLUGS.index(k.group(2)), int(k.group(1)), name))
        elif (k := RE_EPIC.match(key)) and k.group(1) in SLUGS:
            out.append((qid, SLUGS.index(k.group(1)), 60, name))
    return out


class Names:
    """Spell and item names by id, read once each; spell records by name."""

    def __init__(self, db):
        self.db, self.spells, self.items = db, {}, {}

    def spell(self, sid):
        if sid not in self.spells:
            r = self.db.execute("SELECT spellname FROM spellpattern WHERE spellid = ?", (sid,)).fetchone()
            self.spells[sid] = r[0] if r else None
        return self.spells[sid]

    def item(self, pid):
        if pid not in self.items:
            r = self.db.execute("SELECT itemname FROM itempattern WHERE patternid = ?", (pid,)).fetchone()
            self.items[pid] = r[0] if r else None
        return self.items[pid]

    def of(self, o):
        """An option's spells' and items' names."""
        names = [self.spell(s) for s in ints(o.get("spells"))] + [self.item(i) for i in item_ids(o.get("items"))]
        return [n for n in names if n]

    def spell_named(self, name):
        """The ids of the spell records of a name (any case), for the report."""
        return [r[0] for r in self.db.execute("SELECT spellid FROM spellpattern WHERE lower(trim(spellname)) = ? ORDER BY spellid",
                                              (name.strip().lower(),))]


def lines_of(cls, names):
    """The class's lines (indices) the names are of."""
    keys = {base_key(n) for n in names}
    return {i for i, line in enumerate(LINES.get(cls, [])) if any(exact_key(n) in keys for n in line)}


def base_key(name):
    """A name's key without "Ascended " before it: an Ascended record is matched as its base."""
    k = exact_key(name)
    return k[len("ascended "):] if k.startswith("ascended ") else k


def others(cls, line):
    """The level 49 non-specialized ability's "for": the class's lines but its own, and the mixed."""
    return ", ".join([ln[0] for ln in LINES[cls] if ln[0] != line] + [MIXED])


def broken(cls):
    """The level 60 Broken reward's "for" (a 49 specialized at 60): the mixed, and a line of no specialized 49 of the era's
    (the paladin's Barrier, the cleric's Elemental: never specialized)."""
    return ", ".join([ln[0] for ln in LINES[cls] if ln[0] not in ERA49.get(cls, {})] + [MIXED])


def keyed(table):
    """A name table's names by key: key -> its entry."""
    return {exact_key(n): e for e, names in table for n in names}


class Steps:
    """A step's choice as it is written, what is to be tagged and added, and the report's lines of it."""

    def __init__(self, db, names, cls, qid, qname, step, opts, report):
        self.db, self.names, self.cls, self.opts, self.report = db, names, cls, opts, report
        self.where = f"quest {qid} {qname!r} step {step}"
        self.added, self.missing = [], 0
        ids = [sid for o in opts for sid in ints(o.get("spells"))]
        asc = set()
        if ids and has_table(db, "spellascended"):
            asc = {r[0] for r in db.execute(f"SELECT spellid FROM spellascended WHERE spellid IN ({','.join('?' * len(ids))})", ids)}
        # Ascended when its options' spells are (the 60 epics on Heirloom: tools/ascended_epics_20261111.py)
        self.ascended = any(sid in asc or exact_key(names.spell(sid) or "").startswith("ascended ") for sid in ids)

    def record(self, spellings):
        """The spell record an added option gives: the first spelling with one, "Ascended <it>" on an Ascended step, a
        record of the class's (classspells) first, then the lowest id; (id, name), or None and the report's words."""
        for name in spellings:
            want = ("Ascended " + name) if self.ascended else name
            rows = self.db.execute("SELECT spellid, spellname FROM spellpattern WHERE lower(trim(spellname)) = ? ORDER BY spellid",
                                   (want.strip().lower(),)).fetchall()
            if not self.ascended and has_table(self.db, "spellascended"):
                asc = {r[0] for r in self.db.execute("SELECT spellid FROM spellascended")}
                rows = [r for r in rows if r[0] not in asc]
            if rows and has_table(self.db, "classspells"):
                own = {r[0] for r in self.db.execute("SELECT spellid FROM classspells WHERE class = ?", (self.cls,))}
                rows = [r for r in rows if r[0] in own] or rows
            if rows:
                return rows[0], ""
        plain = [n for n in spellings if self.names.spell_named(n)]
        return None, ("Ascended " if self.ascended else "") + " or ".join(spellings) + \
            (f" (the plain record {plain[0]} {self.names.spell_named(plain[0])} is not offered on this Ascended step)"
             if self.ascended and plain else "")

    def add(self, spellings, tag, what):
        """An option of the era's ability that the step lacks: one a weapon its ability options give (the 49s that pair
        them), else one; at the end, so a pick already kept keeps its option and a box of six shows the step as it was."""
        found, why = self.record(spellings)
        if found is None:
            self.missing += 1
            self.report.append(f"  missing record: {self.where}: {what}: {why}")
            return
        sid, sname = found
        says = next((o.get("says") for o in self.opts if o.get("says")), "Then it is yours.")
        kits = []
        for o in self.opts:
            if ints(o.get("spells")) and not o.get("stay") and str(o.get("items") or "").strip() not in kits:
                kits.append(str(o.get("items") or "").strip())
        for items in kits or [""]:
            answer = sname
            if items:
                item = self.names.item(item_ids(items)[0]) if item_ids(items) else None
                answer = f"{sname} and the {item}" if item else sname
            if len(answer) > 63:
                self.report.append(f"  left: {self.where}: {answer!r} is longer than an answer's 63 characters")
                continue
            if len(self.opts) + len(self.added) >= MAX_FOR_OPTIONS:
                self.report.append(f"  left: {self.where}: no room for {answer!r} (a choice keeps {MAX_FOR_OPTIONS})")
                continue
            o = {"answer": answer, "says": says, "spells": str(sid)}
            if items:
                o["items"] = items
            o["for"] = tag
            self.added.append(o)
            self.report.append(f"  add: {self.where}: {answer!r} spell {sid}" + (f" items {items}" if items else "") +
                               f" for {tag!r} ({what})")

    def keep_spell(self, option, eligible, spells):
        """Keep the chosen version of the ability at an existing option index, with its gear."""
        matching = [sid for sid in spells if base_key(self.names.spell(sid) or "") in eligible]
        if not matching or len(spells) <= 1:
            return
        sid = matching[0]
        name = self.names.spell(sid)
        gear = item_ids(option.get("items"))
        item = self.names.item(gear[0]) if gear else None
        answer = f"{name} and the {item}" if item else name
        self.report.append(f"  single ability: {self.where}: {option.get('answer')!r} keeps {name!r} [{sid}]")
        option["answer"] = answer[:63].rstrip()
        option["spells"] = str(sid)


def plan(db):
    """Every step to write: (questid, step, before, after), and the report's lines."""
    names = Names(db)
    quests = path_quests(db)
    report, steps = [], {}  # questid -> [(step, choices text, parsed)]
    for qid, cls, level, qname in quests:
        for step, text in db.execute("SELECT step, choices FROM queststeps WHERE questid = ? AND choices <> '' ORDER BY step",
                                     (qid,)):
            try:
                ch = json.loads(text)
                assert isinstance(ch["options"], list)
            except Exception:
                report.append(f"  left: quest {qid} {qname!r} step {step}: its choices are not read")
                continue
            steps.setdefault(qid, []).append((step, text, ch))
    # the lines in play: each class's lines any option of its level 20, 30 and 40 picks is of by name
    in_play = {}
    for qid, cls, level, qname in quests:
        for step, text, ch in steps.get(qid, []) if level <= 40 else []:
            for o in ch["options"]:
                if isinstance(o, dict) and not o.get("stay"):
                    in_play.setdefault(cls, set()).update(lines_of(cls, names.of(o)))
    todo, count = [], {"named": 0, "already": 0, "left": 0, "added": 0, "missing": 0}
    for qid, cls, level, qname in quests:
        for step, text, ch in steps.get(qid, []):
            opts = [o for o in ch["options"] if isinstance(o, dict)]
            st = Steps(db, names, cls, qid, qname, step, opts, report)
            if level <= 40:
                tags = path_tags(cls, opts, names, in_play, st.where, report)
            elif level == 49:
                tags = for49_tags(cls, st)
            elif any(item_ids(o.get("items")) for o in opts) or not any(ints(o.get("spells")) for o in opts):
                continue  # an epic's item step: asked of everyone
            else:
                tags = for60_tags(cls, st)
            key = "path" if level <= 40 else "for"
            changed = False
            for i, o in enumerate(opts):
                if i not in tags:
                    if not o.get("stay") and tags and not str(o.get(key) or "").strip():
                        count["left"] += 1
                    continue
                want, how = tags[i]
                have = str(o.get(key) or "").strip()
                if have:
                    count["already"] += 1
                    if have.lower() != want.lower():
                        report.append(f"  left: {st.where} option {o.get('answer')!r} says {key} {have!r}, the tables {want!r}")
                    continue
                o[key] = want
                changed = True
                count["named"] += 1
                report.append(f"  {st.where}: {o.get('answer')!r} {key} {want!r}{how}")
            if st.added:
                ch["options"].extend(st.added)
                changed = True
            count["added"] += len(st.added)
            count["missing"] += st.missing
            if changed or ch != json.loads(text):
                todo.append((qid, step, text, json.dumps(ch, separators=(",", ":"), ensure_ascii=False)))
    report.append(f"{len(todo)} step(s) to write, {count['named']} option(s) to tag, {count['added']} to add; "
                  f"{count['already']} tagged already; {count['left']} option(s) of tagged steps left untagged; "
                  f"{count['missing']} missing record(s)")
    return todo, report


def path_tags(cls, opts, names, in_play, where, report):
    """A level 20, 30 or 40 pick's options' "path": option index -> (line name, how)."""
    found, unmatched = {}, []
    for i, o in enumerate(opts):
        if o.get("stay"):
            continue
        ls = lines_of(cls, names.of(o))
        if len(ls) == 1:
            found[i] = ls.pop()
        elif len(ls) > 1:
            report.append(f"  left: {where} option {o.get('answer')!r}: spells of {len(ls)} paths")
        elif ints(o.get("spells")):
            unmatched.append(i)
    out = {i: (LINES[cls][k][0], "") for i, k in found.items()}
    if unmatched and found:
        rest = in_play.get(cls, set()) - set(found.values())
        if len(rest) == 1 and len({tuple(sorted(ints(opts[i].get("spells")))) for i in unmatched}) == 1:
            k = rest.pop()
            out.update({i: (LINES[cls][k][0], " (by elimination)") for i in unmatched})
        else:
            for i in unmatched:
                report.append(f"  left: {where} option {opts[i].get('answer')!r}: of no path by name, none by elimination")
    return out


def for49_tags(cls, st):
    """A level 49 reward's options' "for": a path's specialized ability for that path, its non-specialized for the class's
    other lines and the mixed (an option of both a path's is its specialized: the cleric's First Aid and Remedy); then each
    path's ability of the era's the step lacks, added, at a step that offers any."""
    era = ERA49.get(cls, {})
    non = keyed((line, ns) for line, (ns, _) in era.items())
    spec = keyed((line, ss) for line, (_, ss) in era.items())
    out, seen = {}, set()
    for i, o in enumerate(st.opts):
        if o.get("stay"):
            continue
        spells = ints(o.get("spells"))
        keys = [base_key(st.names.spell(sid) or "") for sid in spells]
        lines = {spec[k] for k in keys if k in spec} | {non[k] for k in keys if k in non}
        if len(lines) > 1:
            st.report.append(f"  left: {st.where} option {o.get('answer')!r}: abilities of {len(lines)} paths")
            continue
        if not lines:
            continue
        line = lines.pop()
        if any(k in spec for k in keys):
            out[i] = (line, " (specialized)")
            seen.add((line, "spec"))
            st.keep_spell(o, spec, spells)
        else:
            out[i] = (others(cls, line), f" (the {line} path's non-specialized)")
            seen.add((line, "non"))
            st.keep_spell(o, non, spells)
    if any(ints(o.get("spells")) for o in st.opts):
        for line, (ns, ss) in era.items():
            if (line, "spec") not in seen:
                st.add(ss, line, f"the {line} path's specialized 49")
            if (line, "non") not in seen:
                st.add(ns, others(cls, line), f"the {line} path's non-specialized 49")
    return out


def for60_tags(cls, st):
    """A level 60 epic's ability options' "for" (the era's, jibrish 2026-12-07): a path's epic abilities for that path, a
    path's 49 specialized (the Broken reward) for the mixed, the third for everyone; an unknown epic ability, where exactly
    one path's are missing, by elimination. Then what the step lacks of them, added, at a step that offers any."""
    era = ERA60.get(cls, {})
    epic = {base_key(n): (line, k) for line, abilities in era.items() if line for k, names in enumerate(abilities)
            for n in names}
    third = {base_key(n) for names in era.get("", []) for n in names}
    spec = keyed((line, ss) for line, (_, ss) in ERA49.get(cls, {}).items())
    out, unknown, has_epic, has_spec, has_third = {}, [], set(), set(), False
    for i, o in enumerate(st.opts):
        if o.get("stay"):
            continue
        spells = ints(o.get("spells"))
        keys = [base_key(st.names.spell(sid) or "") for sid in spells]
        if any(k in third for k in keys):
            out[i] = (EVERYONE, " (the shared epic choice)")
            has_third = True
            st.keep_spell(o, third, spells)
            continue
        if lines := {epic[k] for k in keys if k in epic}:
            if len({ln for ln, _ in lines}) == 1:
                line, k = lines.pop()
                out[i] = (line, "")
                has_epic.add((line, k))
                st.keep_spell(o, {n for n, entry in epic.items() if entry == (line, k)}, spells)
            continue
        if lines := {spec[k] for k in keys if k in spec}:
            if len(lines) == 1:
                line = lines.pop()
                out[i] = (broken(cls), f" (the {line} path's 49 specialized: the Broken reward)")
                has_spec.add(line)
                st.keep_spell(o, spec, spells)
            continue
        if keys:
            unknown.append(i)
    bare = [ln for ln in era if ln and not any(line == ln for line, _ in has_epic)]
    if unknown and len(bare) == 1 and len(unknown) <= 2:
        out.update({i: (bare[0], " (by elimination)") for i in unknown})
        bare = []
    else:
        for i in unknown:
            st.report.append(f"  left: {st.where} option {st.opts[i].get('answer')!r}: no epic ability of the tables")
    if out:
        if not has_third and era.get(""):
            st.add([name for names in era[""] for name in names], EVERYONE, "the shared epic choice")
        for line, abilities in era.items():
            if not line:
                continue
            if not abilities and line in bare:
                st.report.append(f"  left: {st.where}: the {line} path's epic abilities are not named in the era sources")
            for k, names in enumerate(abilities):
                if (line, k) not in has_epic:
                    st.add(names, line, f"the {line} path's epic ability")
        for line, (_, ss) in ERA49.get(cls, {}).items():
            if line not in has_spec:
                st.add(ss, broken(cls), f"the Broken reward's {line} 49 specialized")
    return out


def step_row(db, q, s):
    cur = db.execute("SELECT * FROM queststeps WHERE questid = ? AND step = ?", (q, s))
    r = cur.fetchone()
    return None if r is None else dict(zip([d[0] for d in cur.description], r))


def set_choices(db, q, s, value):
    before = step_row(db, q, s)
    db.execute("UPDATE queststeps SET choices = ? WHERE questid = ? AND step = ?", (value, q, s))
    acct = db.execute("SELECT accountid FROM accountinfo WHERE username = ?", (WHO,)).fetchone() \
        if has_table(db, "accountinfo") else None
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, ?, ?, ?, '', 'update', 'queststeps', ?, ?, ?, ?)",
               (now(), acct[0] if acct else 0, WHO, VIA, go_json({"questid": q, "step": s}), go_json(before),
                go_json(step_row(db, q, s)), DETAIL))


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args(argv)
    db = sqlite3.connect(a.db, isolation_level=None, timeout=30)
    db.execute("BEGIN IMMEDIATE" if a.apply or a.undo else "BEGIN")  # a report takes no write lock from the server
    try:
        for t in ("quests", "queststeps", "spellpattern", "itempattern", "gm_audit"):
            if not has_table(db, t):
                db.execute("ROLLBACK")
                print(f"REFUSED: no {t} table here")
                return 1
        if a.undo:
            if not has_table(db, LOG):
                db.execute("ROLLBACK")
                print("undone: 0 step(s), 0 left (nothing logged)")
                return 0
            n = left = 0
            for lid, q, s, before, after in db.execute(
                    f"SELECT id, questid, step, before, after FROM {LOG} WHERE undone_at IS NULL ORDER BY id DESC").fetchall():
                r = step_row(db, q, s)
                if r is None or r["choices"] != after:
                    print(f"  left: quest {q} step {s}: its choices changed since")
                    left += 1
                    continue
                set_choices(db, q, s, before)
                db.execute(f"UPDATE {LOG} SET undone_at = ? WHERE id = ?", (now(), lid))
                n += 1
            db.execute("COMMIT")
            print(f"undone: {n} step(s), {left} left")
            return 0
        todo, report = plan(db)
        print("\n".join(report))
        if not todo or not a.apply:
            db.execute("ROLLBACK")
            if todo:
                print("(report only; --apply to write)")
            return 0
        db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT, questid INTEGER, "
                   "step INTEGER, before TEXT, after TEXT, undone_at TEXT)")
        for q, s, before, after in todo:
            set_choices(db, q, s, after)
            db.execute(f"INSERT INTO {LOG} (at, questid, step, before, after) VALUES (?, ?, ?, ?, ?)",
                       (now(), q, s, before, after))
        db.execute("COMMIT")
        print(f"applied: {len(todo)} step(s), each in gm_audit and {LOG}; asked by path from the restart that brings "
              "the server's code (quests are read at its start or a GM panel quest save)")
        return 0
    except BaseException:
        db.execute("ROLLBACK")
        raise
    finally:
        db.close()


if __name__ == "__main__":
    sys.exit(main())
