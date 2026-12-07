#!/usr/bin/env python3
"""The class path quests' options name their paths, so a reward quest asks a character its own path's (jibrish, 2026-12-07:
the level 30, 40 and 49 path reward quests offered every player both paths' choices, whichever path they had taken; "It
should offer own path or a broken version of the other path if applicable.").

The server asks a step's options naming a path only of a character of that path (handlers/questpathoptions.go: its path the
Spell Archivist's, else the path of the option it picked last); this names them. The quests are the import's (quests.source
"EQOA-Data <key> (tools/import_quests.py)", as handlers/rehabpaths.go reads it): every class's level 20 class quest
(1-20/<city>/<class>/L20), whose pick is the path a character takes, and its level 30, 40 and 49 path rewards
(30,40,49/<group>/L<30|40|49>-<class>). Each option of a step's choice (queststeps.choices) gets "path": the line it is of,
named by the line's first spell, as the server's archivistPathLines names a class's lines (LINES below, held to it by the
test). The matching, an option at a time, its "stay" ones left:
  - by name: the names of the spells it gives (spellpattern) and of the items (itempattern: a level 20 pick's scroll is named
    as its spell), each read as the server's exactKey reads one, against the class's lines; an option naming spells of two
    lines is left, and named in the report;
  - by elimination: an option that gives a spell of no line (the cleric's 49 resist pick, a GM's later spell) at a step
    where other options matched, is of the class's one line in play (matched by any of its path quests here) that no
    option of the step matched, when there is exactly one and every such option of the step gives the same spells (one
    ability, a weapon an option); else it is left;
  - an option already naming a path is left as it is (one naming another than the lines' is said).
An option left names no path: every character is asked it, as before, and so is every option of a step none of whose
options is named (a weapon-only pick). A step is written only when an option of it is named here.

"A broken version of the other path" would be an option of a weaker record of the other path's spell or item, named for the
paths it is offered to. None is made here (no item is invented): the report lists any spellpattern or itempattern record
named "Weakened <name>" or "Broken <name>" for an option's spell or item, for the owner to decide; the repository has none
(its Weakened records, itempattern 965003, 965004 and 965008, are the Testing Heroes Vendor's).

The server before the code ignores "path" (an unknown field): the tags may go in first. The quests are read at the server's
start or a GM panel quest save: they are asked by path from the restart that brings the code. Report only by default;
--apply writes every step in one transaction, a gm_audit line each and a row in path_reward_tags_1207_log; a second run
finds nothing to do; --undo puts back every logged step whose choices are still what this tool wrote (else it is named and
left).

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
DETAIL = ("a path reward quest asks the character's own path (jibrish, 2026-12-07): the class path quests' options name "
          "their paths: tools/path_reward_tags_20261207.py")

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

RE_SOURCE = re.compile(r"^EQOA-Data (\S+) \(tools/import_quests\.py\)$")
RE_L20 = re.compile(r"^1-20/[^/]+/([a-z]+)/L20$")
RE_REWARD = re.compile(r"^30,40,49/group-[^/]+/L(30|40|49)-([a-z]+)$")
CLASS_TAG = re.compile(r"\s*\((?:[A-Za-z]{2,3}(?:\s*[,/]\s*)?)+\)\s*$")  # handlers/scribe.go's classTag
BROKEN = ("Weakened ", "Broken ")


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
    """Every import path quest: (questid, class, level, name) by id; level 20 a class quest's pick."""
    out = []
    for qid, name, source in db.execute("SELECT questid, name, source FROM quests ORDER BY questid"):
        m = RE_SOURCE.match((source or "").strip())
        if not m:
            continue
        key = m.group(1)
        if (k := RE_L20.match(key)) and k.group(1) in SLUGS:
            out.append((qid, SLUGS.index(k.group(1)), 20, name))
        elif (k := RE_REWARD.match(key)) and k.group(2) in SLUGS:
            out.append((qid, SLUGS.index(k.group(2)), int(k.group(1)), name))
    return out


class Names:
    """Spell and item names by id, read once each."""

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


def weakened(db):
    """Every spell and item record named "Weakened <name>" or "Broken <name>", by its base name's key: (table, id, name)."""
    out = {}
    for tbl, col, idc in (("spellpattern", "spellname", "spellid"), ("itempattern", "itemname", "patternid")):
        for rid, rname in db.execute(f"SELECT {idc}, {col} FROM {tbl} WHERE " +
                                     " OR ".join(f"lower(trim({col})) LIKE ?" for _ in BROKEN),
                                     tuple(pre.lower() + "%" for pre in BROKEN)):
            for pre in BROKEN:
                if (rname or "").strip().lower().startswith(pre.lower()):
                    out.setdefault(exact_key(rname.strip()[len(pre):]), []).append((tbl, rid, rname))
    return out


def lines_of(cls, names):
    """The class's lines (indices) the names are of."""
    keys = {exact_key(n) for n in names}
    return {i for i, line in enumerate(LINES.get(cls, [])) if any(exact_key(n) in keys for n in line)}


def plan(db):
    """Every step to write: (questid, step, before, after, said) and the report's lines."""
    names = Names(db)
    quests = path_quests(db)
    steps = {}  # questid -> [(step, choices text, parsed)]
    report = []
    for qid, cls, level, qname in quests:
        for step, text in db.execute("SELECT step, choices FROM queststeps WHERE questid = ? AND choices <> '' ORDER BY step",
                                     (qid,)):
            try:
                ch = json.loads(text)
                opts = ch["options"]
                assert isinstance(opts, list)
            except Exception:
                report.append(f"  left: quest {qid} {qname!r} step {step}: its choices are not read")
                continue
            steps.setdefault(qid, []).append((step, text, ch))
    # the lines in play: each class's lines any option of its path quests is of by name
    in_play = {}
    for qid, cls, level, qname in quests:
        for step, text, ch in steps.get(qid, []):
            for o in ch["options"]:
                if isinstance(o, dict) and not o.get("stay"):
                    in_play.setdefault(cls, set()).update(lines_of(cls, names.of(o)))
    todo, named_here, already, left, broken = [], 0, 0, 0, {}  # broken: (table, id, name) -> the options it is of
    weak = weakened(db)
    for qid, cls, level, qname in quests:
        for step, text, ch in steps.get(qid, []):
            opts = [o for o in ch["options"] if isinstance(o, dict)]
            found = {}  # option index -> line
            unmatched = []
            for i, o in enumerate(opts):
                if o.get("stay"):
                    continue
                ls = lines_of(cls, names.of(o))
                if len(ls) == 1:
                    found[i] = ls.pop()
                elif len(ls) > 1:
                    report.append(f"  left: quest {qid} {qname!r} step {step} option {o.get('answer')!r}: spells of "
                                  f"{len(ls)} paths ({', '.join(LINES[cls][k][0] for k in sorted(ls))})")
                elif ints(o.get("spells")):
                    unmatched.append(i)
            by_elim = set()
            if unmatched and found:
                rest = in_play.get(cls, set()) - set(found.values())
                same = len({tuple(sorted(ints(opts[i].get("spells")))) for i in unmatched}) == 1
                if len(rest) == 1 and same:
                    k = rest.pop()
                    for i in unmatched:
                        found[i] = k
                        by_elim.add(i)
                else:
                    for i in unmatched:
                        report.append(f"  left: quest {qid} {qname!r} step {step} option {opts[i].get('answer')!r}: "
                                      f"of no path by name, none by elimination")
            changed = False
            for i, o in enumerate(opts):
                if i not in found:
                    if not o.get("stay") and found:
                        left += 1
                    continue
                want = LINES[cls][found[i]][0]
                have = str(o.get("path") or "").strip()
                if have:
                    already += 1
                    if have.lower() != want.lower():
                        report.append(f"  left: quest {qid} {qname!r} step {step} option {o.get('answer')!r} names "
                                      f"{have!r}, the lines say {want!r}")
                    continue
                o["path"] = want
                changed = True
                named_here += 1
                how = " (by elimination)" if i in by_elim else ""
                report.append(f"  quest {qid} {qname!r} step {step}: {o.get('answer')!r} -> {want!r}{how}")
            if level > 20:
                for o in opts:
                    for nm in names.of(o):
                        for tbl, rid, rname in weak.get(exact_key(nm), []):
                            broken.setdefault((tbl, rid, rname), []).append(f"quest {qid} {qname!r} {o.get('answer')!r}")
            if changed:
                after = json.dumps(ch, separators=(",", ":"), ensure_ascii=False)
                todo.append((qid, step, text, after))
    report.append(f"{len(todo)} step(s) to write, {named_here} option(s) to name; {already} named already; "
                  f"{left} option(s) of named steps left naming no path (asked of every path)")
    report.append("broken versions of path rewards (Weakened/Broken records), not offered here: " +
                  (f"{len(broken)} record(s) found" if broken else "none found"))
    for (tbl, rid, rname), where in sorted(broken.items()):
        report.append(f"  {tbl} {rid} {rname!r}, of {'; '.join(where)}")
    return todo, report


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
