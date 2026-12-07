#!/usr/bin/env python3
"""Off-race starters go on past level 3 (jib's board #1241 item 5; #972, #1029; Heirloom petitions 3953 Icarus and 4007
Oblivion). jibrish's words: "Join the home cities chain, but give them a portion option from the quest given to port
them to the next quest NPC".

tools/offrace_starters_20261121.py (petition 2540) gave each race/class pair with no starter in its own city a level
1-3 trio there, and the trio ended at level 3: nothing named its level 3 quest as a prerequisite. Here, for each of
those level 3 quests (quests.source "offrace-20261121 ..."):

  - THE CHAIN. The class's level 4 quest of a home city (minlevel 4, the class alone, a native quest: not offrace's),
    chosen as:
      1. one in the pair's home city, Qeynos for a good character, Freeport for an evil one (an evil one: a shadow
         knight or a necromancer, or a dark elf, troll or ogre that is no paladin; jibrish's example, halfling bards
         to Jenny Sweethy in Qeynos);
      2. else one already open to the race, nearest the level 3 quest's giver;
      2b. else a human city's (its races naming humans: Falwyn Breen's druids), nearest;
      3. else one whose native races are all of the character's side, nearest;
      4. else the nearest.
    That quest takes the level 3 quest as an alternative to its own prerequisite ("100609" -> "100609|103673": either
    one, database.ParseRequires), and the pair's races are added to it and to every later quest of the class that
    follows from it (a quest whose requires names one of the chain's, the class among its classes) where its races
    column names races and not those.
  - THE DRAUGHT. One item per chain's level 4 giver, "<giver>'s Draught": one use (lore, no trade, a stack of one),
    whose Use (table itemspell, as the Portal Shard of Zek's) casts a self gate (spellpattern, spelleffect and
    spellgates, made from "Nerius Gate"'s rows: no cast time, no power) to beside the giver's row.
  - THE OPTION. The level 3 quest's last give step asks, as the step is done: take the draught, or walk (the step's
    own reward, the class's spell, given either way). A step that already has a choice is left and flagged.
  - THE ONES WHO FINISHED IT ALREADY. A character with the level 3 quest done and nothing of the chain's level 4
    quest gets the draught by in-game mail (mail_grams + mail_attachments, from the level 4 giver, taken from the
    mailbox as any attachment); the chain is theirs by the requires above. A Hardcore character, who takes no mail,
    is listed and given nothing.

Quests, gates and item spells load at the restart: apply in a restart's hold. gm_audit a row; --undo puts back
exactly what was made and changed (offrace_chains_applied_<shard>.json beside this file, or --applied).

    offrace_chains_20261207.py --db PATH --shard heirloom|live [--apply | --undo] [--applied FILE]
"""
import argparse, json, math, os, re, sqlite3, sys, time

SRC_OFFRACE = "offrace-20261121"
SRC = "offrace-chains-20261207 (jib #1241 item 5)"
WHY = "jib's board #1241 item 5 (jibrish 2026-12-07: 'Join the home cities chain, but give them a portion option ...'): offrace_chains_20261207.py"
CL = ["warrior", "ranger", "paladin", "shadow knight", "monk", "bard", "rogue", "druid", "shaman", "cleric",
      "magician", "necromancer", "enchanter", "wizard", "alchemist"]
EVIL_RACES = {2, 5, 9}
CITIES = {"good": ("Qeynos", 0, 4400.0, 17200.0), "evil": ("Freeport", 0, 25400.0, 15600.0)}
CITY_RADIUS = 2500.0
GATE_FROM = "Nerius Gate"
FIRST_SPELL = 760600
KEYS = {"quests": ("questid",), "queststeps": ("questid", "step"), "itempattern": ("patternid",),
        "itemeffect": ("patternid",), "itemspell": ("patternid",), "spellpattern": ("spellid",),
        "spelleffect": ("spellid",), "spellgates": ("spell",), "mail_grams": ("id",), "mail_attachments": ("id",)}


def ints(s):
    return [int(x) for x in re.split(r"[,|\s]+", s or "") if x.strip().lstrip("-").isdigit()]


def side(race, cls):
    if cls == 2:
        return "good"
    if cls in (3, 11):
        return "evil"
    return "evil" if race in EVIL_RACES else "good"


def plan(db):
    db.row_factory = sqlite3.Row
    pos = {}
    for n in db.execute("SELECT npc_name, world, x_coord, y_coord, z_coord FROM npcs ORDER BY id"):
        pos.setdefault(n["npc_name"].strip().lower(), (n["world"], n["x_coord"], n["y_coord"], n["z_coord"]))
    l3 = [dict(q) for q in db.execute("SELECT * FROM quests WHERE source LIKE ? AND minlevel = 3 AND enabled = 1 ORDER BY questid",
                                      (SRC_OFFRACE + "%",))]
    natives = [dict(q) for q in db.execute("SELECT * FROM quests WHERE enabled = 1 AND minlevel = 4 AND source NOT LIKE ? "
                                           "AND classes NOT LIKE '%,%' AND trim(classes) != ''", (SRC_OFFRACE + "%",))]
    for q in natives:
        q["_g"] = pos.get(q["giver"].strip().lower())
        q["_r"] = set(ints(q["races"]))

    def dist(a, b):
        if a is None or b is None or a[0] != b[0]:
            return 1e12
        return math.hypot(a[1] - b[1], a[3] - b[3])

    pairs, flags = [], []
    for q in l3:
        cls = int(q["classes"])
        races = ints(q["races"])
        race = races[0]
        sd = side(race, cls)
        here = pos.get(q["giver"].strip().lower())
        cand = [t for t in natives if int(t["classes"]) == cls and t["_g"] is not None]
        if not cand:
            flags.append(f"quest {q['questid']} ({CL[cls]}, races {q['races']}): no level 4 chain of the class anywhere")
            continue
        city = CITIES[sd]
        pick, why = None, ""
        incity = [t for t in cand if t["_g"][0] == city[1] and math.hypot(t["_g"][1] - city[2], t["_g"][3] - city[3]) < CITY_RADIUS]
        if incity:
            pick, why = min(incity, key=lambda t: t["questid"]), f"{city[0]} ({sd})"
        if pick is None:
            open_ = [t for t in cand if set(races) <= t["_r"]]
            if open_:
                pick, why = min(open_, key=lambda t: dist(t["_g"], here)), "open to the race already, nearest"
        if pick is None:
            human = [t for t in cand if 0 in t["_r"]]
            if human:
                pick, why = min(human, key=lambda t: dist(t["_g"], here)), "a human city's, nearest"
        if pick is None:
            same = [t for t in cand if t["_r"] and all(side(r, cls) == sd for r in t["_r"] if r != 10)]
            if same:
                pick, why = min(same, key=lambda t: dist(t["_g"], here)), f"of the {sd} side, nearest"
        if pick is None:
            pick, why = min(cand, key=lambda t: dist(t["_g"], here)), "nearest"
        last = db.execute("SELECT * FROM queststeps WHERE questid = ? AND kind = 'give' ORDER BY step DESC LIMIT 1",
                          (q["questid"],)).fetchone()
        if last is None:
            flags.append(f"quest {q['questid']}: no give step: no option")
        elif (last["choices"] or "").strip():
            flags.append(f"quest {q['questid']} step {last['step']}: has a choice already: no option")
        pairs.append({"l3": q["questid"], "name": q["name"], "giver": q["giver"], "cls": cls, "races": races,
                      "side": sd, "target": pick["questid"], "tgiver": pick["giver"], "tname": pick["name"], "why": why,
                      "tpos": pick["_g"], "step": None if last is None or (last["choices"] or "").strip() else last["step"]})
    return pairs, flags


def descendants(db, start, cls):
    """The chain's quests after start: requires naming one of them, the class among its classes (minlevel >= 4)."""
    rows = [dict(r) for r in db.execute("SELECT questid, classes, races, requires, minlevel FROM quests WHERE enabled = 1 AND minlevel >= 4")]
    got, todo = {start}, [start]
    while todo:
        cur = todo.pop()
        for r in rows:
            if r["questid"] in got or cls not in ints(r["classes"]):
                continue
            if cur in ints(r["requires"]):
                got.add(r["questid"])
                todo.append(r["questid"])
    return sorted(got)


def add_races(field, races):
    have = ints(field)
    if not have:
        return None  # open to every race: nothing to add
    new = sorted(set(have) | set(races))
    return None if new == sorted(set(have)) else ", ".join(str(x) for x in new)


def add_alternative(requires, alt):
    s = (requires or "").strip()
    if not s:
        return str(alt)
    groups = s.split(",")
    if str(alt) in ints(groups[0]):
        return None
    groups[0] = groups[0].strip() + "|" + str(alt)
    return ", ".join(g.strip() for g in groups)


def build(db, pairs):
    db.row_factory = sqlite3.Row
    ins, upd, notes = [], [], []  # ins: (tbl, row); upd: (tbl, key, before, after-columns)

    # the draughts, one per level 4 giver
    potion = db.execute("SELECT * FROM itempattern WHERE itemname = ? ORDER BY patternid LIMIT 1", ("Alchemist's Returning Potion",)).fetchone()
    if potion is None:
        sys.exit("no Alchemist's Returning Potion to make the draughts from")
    gate = db.execute("SELECT * FROM spellpattern WHERE lower(spellname) = lower(?) ORDER BY spellid LIMIT 1", (GATE_FROM,)).fetchone()
    gfx = gate and db.execute("SELECT * FROM spelleffect WHERE spellid = ?", (gate["spellid"],)).fetchone()
    if gate is None or gfx is None:
        sys.exit("no Nerius Gate rows to make the gates from")
    seq = db.execute("SELECT seq FROM sqlite_sequence WHERE name = 'itempattern'").fetchone()
    nextpid = max(seq[0] if seq else 0, db.execute("SELECT max(patternid) FROM itempattern").fetchone()[0]) + 1
    nextsid = FIRST_SPELL
    draught = {}
    for g in sorted({p["tgiver"] for p in pairs}):
        p0 = next(p for p in pairs if p["tgiver"] == g)
        name = f"{g}'s Draught"
        while db.execute("SELECT 1 FROM spellpattern WHERE spellid = ? UNION SELECT 1 FROM spelleffect WHERE spellid = ?",
                         (nextsid, nextsid)).fetchone():
            nextsid += 1
        if db.execute("SELECT 1 FROM itempattern WHERE itemname = ?", (name,)).fetchone():
            sys.exit(f"{name} exists already")
        pid, sid = nextpid, nextsid
        nextpid += 1
        nextsid += 1
        w, x, y, z = p0["tpos"]
        line = f"Self, Teleports the caster to {g}"
        r = dict(potion)
        r.update(patternid=pid, itemname=name, itemdesc=f"One use: drink it and it sets you before {g}, who goes on with your training.",
                 maxstack=1, lore=1, trade=0, levelreq=1, classuse=32767)
        ins.append(("itempattern", r))
        ins.append(("itemeffect", {"patternid": pid, "line": line, "name": name, "charges": 1, "source": SRC}))
        sp = dict(gate)
        sp.update(spellid=sid, spellname=f"Passage to {g}", abilitylvl=1, casttime=0, power=0, recast=0, spelldesc=line)
        ins.append(("spellpattern", sp))
        eff = json.loads(gfx["effects"]) if gfx["effects"] else {}
        if eff:
            eff["level"] = 1
            eff["min_level"] = 1
            for e in eff.get("effects", []):
                if e.get("kind") == "teleport":
                    e["location"] = f"{g},{x + 3:.1f},{y + 1:.1f},{z:.1f}"
        ins.append(("spelleffect", {"spellid": sid, "line": line, "fxdict": gfx["fxdict"], "source": f"{SRC}: visual {GATE_FROM}'s",
                                    "effects": json.dumps(eff, separators=(",", ":")) if eff else ""}))
        ins.append(("spellgates", {"spell": f"passage to {g}".lower(), "kind": "self", "place": g, "world": w,
                                   "x": round(x + 3, 1), "y": round(y + 1, 1), "z": round(z, 1), "radius": 0,
                                   "note": f"jib #1241 item 5: {name} sets its drinker beside {g}'s row", "source": SRC}))
        ins.append(("itemspell", {"patternid": pid, "spellid": sid, "rest_s": 0,
                                  "note": f"jib #1241 item 5: {name}, one use, to the off-race starters' next quest giver", "source": SRC}))
        draught[g] = (pid, name)

    # the chains: the level 3 quest an alternative prerequisite, the races added along the chain
    tq = {}
    races_by = {}
    for p in pairs:
        tq.setdefault(p["target"], []).append(p["l3"])
        own = set(ints(db.execute("SELECT races FROM quests WHERE questid = ?", (p["target"],)).fetchone()[0]))
        for d in descendants(db, p["target"], p["cls"]):
            dr = set(ints(db.execute("SELECT races FROM quests WHERE questid = ?", (d,)).fetchone()[0]))
            if dr and dr <= own:  # the city's own chain (its races the level 4 quest's), not a later path of its own races
                races_by.setdefault(d, set()).update(p["races"])
    for t, alts in sorted(tq.items()):
        before = dict(db.execute("SELECT * FROM quests WHERE questid = ?", (t,)).fetchone())
        req = before["requires"]
        for a in alts:
            req = add_alternative(req, a) or req
        if req != before["requires"]:
            upd.append(("quests", {"questid": t}, before, {"requires": req}))
    for qid, rs in sorted(races_by.items()):
        before = dict(db.execute("SELECT * FROM quests WHERE questid = ?", (qid,)).fetchone())
        nr = add_races(before["races"], rs)
        if nr is not None:
            prev = next((u for u in upd if u[0] == "quests" and u[1]["questid"] == qid), None)
            if prev:
                prev[3]["races"] = nr
            else:
                upd.append(("quests", {"questid": qid}, before, {"races": nr}))

    # the option on each level 3 quest's last give step
    for p in pairs:
        if p["step"] is None:
            continue
        pid, name = draught[p["tgiver"]]
        before = dict(db.execute("SELECT * FROM queststeps WHERE questid = ? AND step = ?", (p["l3"], p["step"])).fetchone())
        ch = {"ask": f"Your training goes on with {p['tgiver']}. Will you take a draught to carry you there?",
              "options": [{"answer": f"Take the draught", "says": f"Here. Drink it when you are ready, and it will set you before {p['tgiver']}.",
                           "items": str(pid)},
                          {"answer": "I will make my own way", "says": f"Then seek out {p['tgiver']}, and go well."}]}
        upd.append(("queststeps", {"questid": p["l3"], "step": p["step"]}, before, {"choices": json.dumps(ch, separators=(",", ":"))}))

    # the ones who finished it already: the draught by mail
    seqg = db.execute("SELECT seq FROM sqlite_sequence WHERE name = 'mail_grams'").fetchone()
    seqa = db.execute("SELECT seq FROM sqlite_sequence WHERE name = 'mail_attachments'").fetchone()
    gid = max(seqg[0] if seqg else 0, db.execute("SELECT coalesce(max(id), 0) FROM mail_grams").fetchone()[0]) + 1
    aid = max(seqa[0] if seqa else 0, db.execute("SELECT coalesce(max(id), 0) FROM mail_attachments").fetchone()[0]) + 1
    now = int(time.time())
    for p in pairs:
        pid, name = draught[p["tgiver"]]
        for c in db.execute("SELECT c.serverid, ch.charName, ch.hardcore FROM charquests c JOIN characters ch USING (serverid) "
                            "WHERE c.questid = ? AND c.done = 1 ORDER BY c.serverid", (p["l3"],)):
            if db.execute("SELECT 1 FROM charquests WHERE serverid = ? AND questid = ?", (c["serverid"], p["target"])).fetchone():
                notes.append(f"{c['charName']} ({c['serverid']}): on or past quest {p['target']} already: no draught")
                continue
            if c["hardcore"]:
                notes.append(f"{c['charName']} ({c['serverid']}): Hardcore, takes no mail: no draught (the chain is open)")
                continue
            body = (f"You finished your {CL[p['cls']]}'s level 3 quest, {p['name']}. Your training goes on with {p['tgiver']} "
                    f"({p['tname']}). This draught, used once, sets you before them.")
            ins.append(("mail_grams", {"id": gid, "owner": c["charName"].lower(), "owner_id": c["serverid"], "sender": p["tgiver"],
                                       "sender_id": 0, "recipients": c["charName"], "subject": "Your training goes on",
                                       "body": body, "sent": now, "seen": 0, "returned": 0}))
            ins.append(("mail_attachments", {"id": aid, "gramid": gid, "tunar": 0, "patternid": pid, "stack": 1, "remainhp": 0,
                                             "charges": 1, "itemname": name, "from_id": 0, "from_name": p["tgiver"],
                                             "to_id": c["serverid"], "to_name": c["charName"], "sent": now}))
            notes.append(f"{c['charName']} ({c['serverid']}): {name} by mail (gram {gid})")
            gid += 1
            aid += 1
    return ins, upd, notes, draught


def audit(db, action, tbl, key, before, after):
    db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                  VALUES (?, 1, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)""",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), action, tbl, json.dumps(key),
                None if before is None else json.dumps(before, sort_keys=True),
                None if after is None else json.dumps(after, sort_keys=True), WHY))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    ap.add_argument("--shard", choices=["heirloom", "live"], required=True)
    ap.add_argument("--applied", default="")
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    applied = a.applied or os.path.join(os.path.dirname(os.path.abspath(__file__)), f"offrace_chains_applied_{a.shard}.json")
    db = sqlite3.connect(a.db, timeout=30)
    db.row_factory = sqlite3.Row
    if a.undo:
        rec = json.load(open(applied))
        with db:
            for tbl, key, before in reversed(rec["updated"]):
                cols = list(before)
                cur = db.execute(f"SELECT * FROM {tbl} WHERE " + " AND ".join(f"{c}=?" for c in key), tuple(key.values())).fetchone()
                db.execute(f"UPDATE {tbl} SET " + ", ".join(f"{c}=?" for c in cols) + " WHERE " + " AND ".join(f"{c}=?" for c in key),
                           [before[c] for c in cols] + list(key.values()))
                audit(db, "update", tbl, key, cur and dict(cur), before)
            for tbl, key in reversed(rec["inserted"]):
                w = " AND ".join(f"{c}=?" for c in key)
                r = db.execute(f"SELECT * FROM {tbl} WHERE {w}", tuple(key.values())).fetchone()
                if r:
                    db.execute(f"DELETE FROM {tbl} WHERE {w}", tuple(key.values()))
                    audit(db, "delete", tbl, key, dict(r), None)
        os.rename(applied, applied + ".undone")
        print("undone:", len(rec["updated"]), "updates,", len(rec["inserted"]), "inserts")
        return
    if a.apply and os.path.exists(applied):
        sys.exit("applied already: --undo first")
    pairs, flags = plan(db)
    ins, upd, notes, draught = build(db, pairs)
    for p in pairs:
        print(f"{p['l3']} {CL[p['cls']]:13} races {','.join(map(str, p['races'])):6} {p['side']:4} -> {p['target']} {p['tgiver']} "
              f"({p['why']}) draught {draught[p['tgiver']][0]}" + ("" if p["step"] else " NO OPTION"))
    for t, k, b, after in upd:
        if t == "quests":
            print(f"  quest {k['questid']} {b['name']!r}: " + "; ".join(f"{c} {b[c]!r} -> {v!r}" for c, v in after.items()))
    for f in flags:
        print("FLAG", f)
    for n in notes:
        print("MAIL", n)
    cnt = {}
    for t, _ in ins:
        cnt[t] = cnt.get(t, 0) + 1
    print(f"{len(pairs)} level 3 quests -> {len({p['target'] for p in pairs})} chains, {len(draught)} draughts; inserts {cnt}; "
          f"updates {len(upd)} ({sum(1 for u in upd if u[0] == 'queststeps')} options)")
    if not a.apply:
        print("(dry run)")
        return
    rec = {"inserted": [], "updated": []}
    with db:
        for tbl, row in ins:
            cols = list(row)
            db.execute(f"INSERT INTO {tbl} ({', '.join(cols)}) VALUES ({', '.join('?' * len(cols))})", [row[c] for c in cols])
            key = {c: row[c] for c in KEYS[tbl]}
            audit(db, "insert", tbl, key, None, row)
            rec["inserted"].append((tbl, key))
        for tbl, key, before, after in upd:
            db.execute(f"UPDATE {tbl} SET " + ", ".join(f"{c}=?" for c in after) + " WHERE " + " AND ".join(f"{c}=?" for c in key),
                       list(after.values()) + list(key.values()))
            audit(db, "update", tbl, key, {c: before[c] for c in after}, after)
            rec["updated"].append((tbl, key, {c: before[c] for c in after}))
    json.dump(rec, open(applied, "w"))
    print("applied:", len(rec["inserted"]), "inserts,", len(rec["updated"]), "updates; kept in", applied)


if __name__ == "__main__":
    main()
