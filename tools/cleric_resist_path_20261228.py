#!/usr/bin/env python3
"""Slagbreath only: the cleric's resist path gives the all-resist wards (jibrish's chart of 2026-12-24, work #3669, #3816).

    level 20 Elemental Ward +25, 30 Guard +35, 40 Barrier +45, 49 Bulwark +55 (a mixed path's), all six resists, one
    target, 30 minutes; 49 Ward of Blessings and the 60's Mighty Carapace stay as they are; Mega's Clutch Ward is for one
    target, not the group.

The path's three records keep their ids (700184, 700339, 700454): they take the names, figures, icons and visuals of the
Elemental records (900258, 900277, 900288). So no spell book, hot bar or quest pick is touched, and a scroll of the name
finds one record. The Elemental records leave the cleric's class list, or each rank would be there twice. The quests keep
the path's name in their options ("Poison Ward"): every pick made still counts. RUN IT ONLY ON A SERVER WHOSE BUILD HAS
playerPathLines (handlers/archivistpaths.go): an older one's Spell Archivist reads the new names as a third path.

Every row is checked against what it was on 2026-12-28 first; one that differs stops the run with nothing written.
Report only by default; --apply writes in one transaction, a gm_audit line a row and a row in the log; a second run finds
nothing to do; --undo puts back every row still as this tool left it. Effects and quests changed outside the panel are
read at the server's start: run it in the update's restart.

    python3 -E -s tools/cleric_resist_path_20261228.py --db eqoa.db [--apply | --undo]
"""
import argparse
import datetime
import json
import sqlite3
import sys

LOG = "cleric_resist_path_1228_log"
DETAIL = ("[basis:owner jibrish 2026-12-24, his chart] board 3816: the cleric's resist path gives the all-resist wards: "
          "tools/cleric_resist_path_20261228.py")
CLERIC = 9
SCROLL = 8411

# the path's record, the Elemental record it takes after, level, amount, power, the names
RANKS = [(700184, 900258, 20, 25, 120, "Disease Ward", "Elemental Ward"),
         (700339, 900277, 30, 35, 180, "Poison Ward", "Elemental Guard"),
         (700454, 900288, 40, 45, 240, "Flame Ward", "Elemental Barrier")]
BULWARK, CLUTCH = 900299, 701184
STATS = ["fr", "cr", "lr", "pr", "dr", "ar"]

ASK = {"Disease Ward: +100 disease and arcane resist on a friend (more with WIS), for 30 minutes.":
       "Elemental Ward: +25 to all six resists on a friend, for 30 minutes.",
       "Poison Ward: +100 disease, poison and arcane resist on a friend (more with WIS), for 30 minutes.":
       "Elemental Guard: +35 to all six resists on a friend, for 30 minutes.",
       "Flame Ward: +100 disease, poison, fire and arcane resist on a friend (more with WIS), for 30 minutes.":
       "Elemental Barrier: +45 to all six resists on a friend, for 30 minutes."}
SAYS = {"Disease Ward stands between the body and sickness before it begins. A careful choice.":
        "Elemental Ward stands between the body and harm before it begins. A careful choice.",
        "Disease Ward shields your friends against sickness and rot. Bertoxxulous will not thank you for it, and good.":
        "Elemental Ward shields your friends against fire, frost, sickness and rot. Bertoxxulous will not thank you for it, and good."}
STEPS = {(100020, 8): 0, (100316, 13): 0, (100436, 8): 0, (100566, 11): 0, (100656, 16): 0, (100386, 14): 0,
         (100240, 16): 0, (100100, 11): 0, (100953, 1): 1, (100991, 1): 1, (100958, 1): 2, (100994, 1): 2}


class Refused(Exception):
    pass


def now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def row(db, table, key):
    where = " AND ".join(f"{k} = ?" for k in key)
    cur = db.execute(f"SELECT * FROM {table} WHERE {where}", tuple(key.values()))
    r = cur.fetchone()
    return None if r is None else dict(zip([c[0] for c in cur.description], r))


def need(db, table, key):
    r = row(db, table, key)
    if r is None:
        raise Refused(f"no {table} row {key}")
    return r


def amounts(effects):
    return {e["stat"]: (e["amount"], e.get("scale_pct", 0)) for e in effects["effects"]}


def ward_line(amount):
    return "Target, " + ", ".join(f"Increase {s.upper()} by {amount}" for s in STATS) + ", 30min"


def lasting(effects_text, amount):
    """The Elemental record's effects JSON at 30 minutes, checked to be the chart's."""
    e = json.loads(effects_text)
    if e["scope"] != "target" or amounts(e) != {s: (amount, 0) for s in STATS}:
        raise Refused(f"an Elemental record is not +{amount} to all six on one target: {effects_text}")
    if e["duration_s"] not in (600, 1800):
        raise Refused(f"an Elemental record lasts {e['duration_s']} s")
    e["duration_s"] = 1800
    return json.dumps(e, separators=(",", ":"))


def step_choices(text, old, new):
    c = json.loads(text)
    olds = [o for o in c["options"] if old in o["answer"]]
    if not olds:
        if any(new in o["answer"] for o in c["options"]):
            return text  # done already
        raise Refused(f"a choice offers neither {old} nor {new}")
    for k, v in ASK.items():
        c["ask"] = c["ask"].replace(k, v)
    for o in olds:
        if o.get("path") != "Poison Ward":
            raise Refused(f"the option {o['answer']!r} is not of the path")
        o["answer"] = o["answer"].replace(old, new)
        o["says"] = SAYS.get(o.get("says", ""), o.get("says", ""))
    if old in json.dumps({"ask": c["ask"], "o": [[o["answer"], o.get("says", "")] for o in c["options"]]}):
        raise Refused(f"{old} is still named: {c['ask']}")
    return json.dumps(c, separators=(",", ":"), ensure_ascii=False)


def plan(db):
    """The changes, (action, table, key, new values)."""
    todo = []

    def update(table, key, **new):
        before = need(db, table, key)
        new = {k: v for k, v in new.items() if before[k] != v}
        if new:
            todo.append(("update", table, key, new))

    for mine, model, level, amount, power, old, name in RANKS:
        p, m = need(db, "spellpattern", {"spellid": mine}), need(db, "spellpattern", {"spellid": model})
        if p["spellname"] not in (old, name) or p["abilitylvl"] != level or m["spellname"] != name or m["abilitylvl"] != level:
            raise Refused(f"{mine} {p['spellname']!r} and {model} {m['spellname']!r} are not level {level}'s {old} and {name}")
        e = need(db, "spelleffect", {"spellid": model})
        effects = lasting(e["effects"], amount)
        desc = f"Raises the target's fire, cold, lightning, poison, disease and arcane resists by {amount} for 30 minutes."
        for sid in (mine, model):
            update("spellpattern", {"spellid": sid}, spellname=name, spelldesc=desc, power=power, casttime=3, recast=5,
                   scope=1, icon=m["icon"], iconColor=m["iconColor"], range=m["range"])
            update("spelleffect", {"spellid": sid}, line=ward_line(amount), fxdict=e["fxdict"], effects=effects)
        need(db, "classspells", {"class": CLERIC, "spellid": mine})
        if row(db, "classspells", {"class": CLERIC, "spellid": model}):
            todo.append(("delete", "classspells", {"class": CLERIC, "spellid": model}, None))

    b = need(db, "spelleffect", {"spellid": BULWARK})
    update("spelleffect", {"spellid": BULWARK}, line=ward_line(55), effects=lasting(b["effects"], 55))
    update("spellpattern", {"spellid": BULWARK},
           spelldesc="Raises the target's fire, cold, lightning, poison, disease and arcane resists by 55 for 30 minutes.")

    c = need(db, "spelleffect", {"spellid": CLUTCH})
    e = json.loads(c["effects"])
    if e["scope"] not in ("group", "target") or e["duration_s"] != 1800 or amounts(e) != {s: (85, 10) for s in STATS}:
        raise Refused(f"Clutch Ward is not +85 and 10% of WIS to all six for 30 minutes: {c['effects']}")
    e["scope"] = "target"
    e.pop("radius", None)
    update("spelleffect", {"spellid": CLUTCH}, effects=json.dumps(e, separators=(",", ":")),
           line=c["line"].replace("Group, ", "Target, ", 1).replace(", Radius 30", ""))
    update("spellpattern", {"spellid": CLUTCH}, scope=1)

    s = need(db, "itempattern", {"patternid": SCROLL})
    if s["itemname"] not in ("Disease Ward", "Elemental Ward") or s["levelreq"] != 20:
        raise Refused(f"item {SCROLL} is {s['itemname']!r}")
    update("itempattern", {"patternid": SCROLL}, itemname="Elemental Ward",
           itemdesc="This allows you to scribe Elemental Ward.")

    for (q, st), k in STEPS.items():
        key = {"questid": q, "step": st}
        update("queststeps", key, choices=step_choices(need(db, "queststeps", key)["choices"], RANKS[k][5], RANKS[k][6]))
    return todo


def write(db, action, table, key, new, detail=DETAIL):
    """One change made and audited: the row before and after."""
    before = row(db, table, key)
    where = " AND ".join(f"{k} = ?" for k in key)
    if action == "update":
        db.execute(f"UPDATE {table} SET " + ", ".join(f"{k} = ?" for k in new) + f" WHERE {where}",
                   (*new.values(), *key.values()))
    elif action == "delete":
        db.execute(f"DELETE FROM {table} WHERE {where}", tuple(key.values()))
    else:
        db.execute(f"INSERT INTO {table} ({', '.join(new)}) VALUES ({', '.join('?' * len(new))})", tuple(new.values()))
    after = row(db, table, key)
    text = lambda r: "" if r is None else json.dumps(r, ensure_ascii=False)
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 1, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)",
               (now(), action, table, json.dumps(key, separators=(",", ":")), text(before), text(after), detail))
    return before, after


def undo(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone():
        return 0, 0
    n = left = 0
    for lid, action, table, key, before, after in db.execute(
            f"SELECT id, action, tbl, rowkey, before, after FROM {LOG} WHERE undone_at IS NULL ORDER BY id DESC").fetchall():
        key, before, after = json.loads(key), json.loads(before), json.loads(after)
        if row(db, table, key) != after:
            print(f"  left: {table} {key}: changed since")
            left += 1
            continue
        if action == "delete":
            write(db, "insert", table, key, before, "undo of " + DETAIL)
        else:
            write(db, "update", table, key, {k: v for k, v in before.items() if after[k] != v}, "undo of " + DETAIL)
        db.execute(f"UPDATE {LOG} SET undone_at = ? WHERE id = ?", (now(), lid))
        n += 1
    return n, left


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args(argv)
    db = sqlite3.connect(a.db, isolation_level=None, timeout=30)
    db.execute("BEGIN IMMEDIATE" if a.apply or a.undo else "BEGIN")
    try:
        if a.undo:
            n, left = undo(db)
            db.execute("COMMIT")
            print(f"undone: {n} row(s), {left} left")
            return 0
        todo = plan(db)
        for action, table, key, new in todo:
            print(f"  {action} {table} {key}" + (f": {', '.join(new)}" if new else ""))
        if not a.apply or not todo:
            db.execute("ROLLBACK")
            print(f"{len(todo)} row(s) to change" + (" (report only; --apply to write)" if todo else ""))
            return 0
        db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT, action TEXT, tbl TEXT, "
                   "rowkey TEXT, before TEXT, after TEXT, undone_at TEXT)")
        for action, table, key, new in todo:
            before, after = write(db, action, table, key, new)
            db.execute(f"INSERT INTO {LOG} (at, action, tbl, rowkey, before, after) VALUES (?, ?, ?, ?, ?, ?)",
                       (now(), action, table, json.dumps(key), json.dumps(before), json.dumps(after)))
        db.execute("COMMIT")
        print(f"applied: {len(todo)} row(s), each in gm_audit and {LOG}")
        return 0
    except Refused as why:
        db.execute("ROLLBACK")
        print(f"REFUSED, nothing written: {why}")
        return 1
    except BaseException:
        db.execute("ROLLBACK")
        raise
    finally:
        db.close()


if __name__ == "__main__":
    sys.exit(main())
