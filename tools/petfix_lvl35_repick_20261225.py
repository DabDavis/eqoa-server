#!/usr/bin/env python3
"""Questions 49 and 50 (tickets 7023, 7024, 7025, 7027), dab 2026-12-25, both shards: the level-35 Highpass side
quests' class items re-picked (tools/lvl35_item_rewards_20261123.py gave most classes one slot twice and several a
level 36-37 item) so each class gets four different slots, all usable at 35, none repeating Yismay's Tea's item.
Changed: the quests' byclass cells; rewards already received (swapped in place); Heirloom's grants not yet taken;
and, where McCabe's or Deiphobus's reward was a second copy of Yismay's gloves, the new item granted (gloves kept).
Takes effect: quests at the next quest load or restart, items at the next login.
--undo exact (a grant already taken stays).  petfix_lvl35_repick_20261225.py --db eqoa.db --shard live --applied FILE
[--apply | --undo]
"""
import argparse
import json
import os
import sqlite3
import sys
import time

LOG = "petition_fix_log"
HERE = os.path.dirname(os.path.abspath(__file__))
KEYS = {'classtemplates': ('name',), 'npctemplate': ('name',), 'npcs': ('id',), 'factionhits': ('npc_name', 'faction'),
        'npcloot': ('npc_name', 'tablename'), 'itempattern': ('patternid',),
        'spellpattern': ('spellid',), 'spelleffect': ('spellid',), 'cmcatalog': ('id',),
        'queststeps': ('questid', 'step'), 'itemeffect': ('patternid',), 'spells': ('id',), 'itemascended': ('patternid',), 'queststeptargets': ('questid', 'step', 'target'), 'loottables': ('id',), 'npcfaction': ('id',), 'npccharm': ('name',), 'factionhitareas': ('id',), 'balancelevel': ('level',), 'npcpaths': ('npcid',), 'npcrare': ('npc_row',), 'npcspawnonly': ('name',), 'npcrespawn': ('npc_row',), 'npcwander': ('npcid',), 'lootcreature': ('npc_name',), 'lootpool': ('id',)}
KEYS['characters'] = ('serverid',)
KEYS['charinventory'] = ('itemid',)
KEYS['chartransfers'] = ('id',)
REFUSE = []


def dumps(v):
    return json.dumps(v, separators=(",", ":"), ensure_ascii=False)


def same(a, b):
    if isinstance(a, float) or isinstance(b, float):
        try:
            return abs(float(a) - float(b)) < 1e-6
        except (TypeError, ValueError):
            return False
    return a == b


def abilities_are(text, want):
    try:
        return json.loads(text or "[]") == want
    except ValueError:
        return False


CUR = [0]


def change(upd, db, tbl, key, old, new, json_cols=()):
    """An update of row key: refused unless each of old's columns holds its value (a JSON column by its parse); none
    when every column of new already holds its value."""
    r = full_row(db, tbl, key)
    if r is None:
        REFUSE.append(f"{tbl} {key}: missing")
        return
    def holds(c, v):
        return abilities_are(r[c], v) if c in json_cols else same(r[c], v)
    if all(holds(c, v) for c, v in new.items()):
        print(f"  there already: {tbl} {key}")
        return
    bad = [f"{c} is {r[c]!r}, not {v!r}" for c, v in old.items() if not holds(c, v)]
    if bad:
        REFUSE.append(f"{tbl} {key}: " + "; ".join(bad))
        return
    upd.append((tbl, key, {c: (dumps(v) if c in json_cols else v) for c, v in new.items()}, CUR[0]))


def add(ins, db, tbl, row, match):
    """A new row: none when a row with match's values is there with row's values; refused when one is there with
    others."""
    w = " AND ".join(f"{c} = ?" for c in match)
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {w}", tuple(match.values()))
    cols = [d[0] for d in cur.description]
    have = [dict(zip(cols, r)) for r in cur.fetchall()]
    if have:
        if any(all(same(h.get(c), v) for c, v in row.items()) for h in have):
            print(f"  there already: {tbl} {match}")
        else:
            REFUSE.append(f"{tbl} {match}: a row is there with other values: {dumps(have[0])[:200]}")
        return
    ins.append((tbl, row, CUR[0]))


def done_or_refuse(upd, ins, dels=()):
    if REFUSE:
        for r in REFUSE:
            print("refused:", r)
        sys.exit("not as expected here: nothing done")
    return upd, ins, list(dels)


PET = 0
APPLIED = os.path.join(HERE, "petfix_lvl35_repick_20261225_applied.json")
DETAIL = "petfix_lvl35_repick_20261225.py: dab 2026-12-25 (questions 49, 50; tickets 7023-7027), the level-35 side quests' class items re-picked"
SRC = [None]
SHARD = [None]


def rowd(db, sql, args=()):
    cur = db.execute(sql, args)
    cols = [d[0] for d in cur.description]
    return [dict(zip(cols, r)) for r in cur.fetchall()]


# class: (old record, new record), by the quest (its last step)
REPICK = {
    100776: {6: (7802, 6725), 10: (4972, 1623), 12: (4974, 1623), 13: (6960, 6289)},
    100777: {1: (7085, 2226), 5: (6991, 6713), 7: (7103, 6439), 8: (7003, 7354), 10: (6889, 7581),
             11: (6939, 7587), 12: (6889, 7581), 13: (1783, 1623)},
    100779: {1: (7516, 4376), 7: (6392, 7609), 8: (6675, 5068), 11: (6972, 6691), 13: (5074, 7581), 14: (6295, 7581)},
}
LAST = {100776: 12, 100777: 7, 100779: 6}
# rewards already received: (itemid, serverid, old, new)
SWAPS = {"live": ((353413, 7201, 6675, 5068), (358357, 7786, 6939, 7587), (353602, 7202, 1783, 1623),
                  (353411, 7202, 5074, 7581)),
         "heirloom": ((106110, 308, 6991, 6713),)}
# Heirloom's grants of the old items, not yet taken: chartransfers id -> {old: new}
PENDING = {118: {6960: 6289, 1783: 1623, 5074: 7581}, 119: {7085: 2226, 7516: 4376}, 128: {6295: 7581},
           129: {4972: 1623, 6889: 7581}, 131: {4974: 1623, 6889: 7581}}
# the new item for a player whose reward was a second copy of gloves they had (kept)
GRANTS = {"live": ((7201, 7354, "Shaman"), (7202, 6289, "Wizard"))}
GRANT_FROM = "GM grant (petition 7025)"


def updates(db):
    upd, ins, dels = [], [], []
    shard = SHARD[0]
    CUR[0] = 7023
    for quest, cells in sorted(REPICK.items()):
        r = full_row(db, "queststeps", (quest, LAST[quest]))
        by = json.loads(r["byclass"])
        old_by, new_by = json.loads(r["byclass"]), json.loads(r["byclass"])
        for cls, (old, new) in cells.items():
            old_by[str(cls)]["items"] = str(old)
            new_by[str(cls)]["items"] = str(new)
        change(upd, db, "queststeps", (quest, LAST[quest]), {"byclass": old_by}, {"byclass": new_by}, json_cols=("byclass",))
    CUR[0] = 7024
    for itemid, sid, old, new in SWAPS[shard]:
        maxhp = db.execute("SELECT maxhp FROM itempattern WHERE patternid = ?", (new,)).fetchone()[0]
        change(upd, db, "charinventory", (itemid,), {"patternid": old, "serverid": sid, "equiploc": -1},
               {"patternid": new, "remainHP": maxhp})
    if shard == "heirloom":
        for tid, swaps in sorted(PENDING.items()):
            r = full_row(db, "chartransfers", (tid,))
            if r is None or r["status"] != "approved":
                print(f"  left: grant {tid} is {r and r['status']}")
                continue
            old, new = json.loads(r["plan"]), json.loads(r["plan"])
            items = [i["pattern"] for i in new["items"]]
            if all(v in items for v in swaps.values()):
                print(f"  there already: grant {tid}")
                continue
            if not all(k in items for k in swaps):
                REFUSE.append(f"grant {tid} holds {items}, not {sorted(swaps)}")
                continue
            for i in new["items"]:
                i["pattern"] = swaps.get(i["pattern"], i["pattern"])
            change(upd, db, "chartransfers", (tid,), {"plan": old, "status": "approved"}, {"plan": new}, json_cols=("plan",))
    CUR[0] = 7025
    now = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    for sid, pid, cls in GRANTS.get(shard, ()):
        acct, name = db.execute("SELECT accountid, charName FROM characters WHERE serverid = ?", (sid,)).fetchone()
        note = "petition 7025: the level-35 reward that was a second pair of gloves, re-picked; the gloves stay"
        plan = {"character": name, "serverid": sid, "note": note, "level": 0, "mastery_points": 0, "class_spells": False,
                "full_vitals": False, "to": "auto", "quests": [], "items": [{"pattern": pid, "count": 1}]}
        add(ins, db, "chartransfers", {"accountid": acct, "serverid": sid, "charname": name, "from_server": GRANT_FROM,
                                       "from_name": name, "from_class": cls, "notes": note, "status": "approved",
                                       "filed": now, "updated": now, "plan": json.dumps(plan), "decided": now,
                                       "decided_by": "dab"}, {"serverid": sid, "from_server": GRANT_FROM})
    return done_or_refuse(upd, ins, dels)


def where(tbl):
    return " AND ".join(f"{c} = ?" for c in KEYS[tbl])


def keyof(tbl, row):
    return tuple(row[c] for c in KEYS[tbl])


def rowkey(tbl, key):
    """petition_fix_log's rowkey: its columns as JSON (the keys here are names)."""
    return dumps(dict(zip(KEYS[tbl], key)))


def key_of_rowkey(tbl, rk):
    d = json.loads(rk)
    return tuple(d[c] for c in KEYS[tbl])


def full_row(db, tbl, key):
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where(tbl)}", key)
    cols = [d[0] for d in cur.description]
    r = cur.fetchone()
    return None if r is None else dict(zip(cols, r))


def audit(db, tbl, key, before, after):
    action = "insert" if before is None else ("delete" if after is None else "update")
    db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                  VALUES (?, 1, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)""",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), action, tbl, dumps(dict(zip(KEYS[tbl], key))),
                None if before is None else json.dumps(before, sort_keys=True, separators=(",", ":")),
                None if after is None else json.dumps(after, sort_keys=True, separators=(",", ":")),
                DETAIL))


def log(db, tbl, key, col, before, after, pet=None):
    return db.execute(f"INSERT INTO {LOG} (petition, tbl, rowkey, col, before, after) VALUES (?, ?, ?, ?, ?, ?)",
                      (PET if pet is None else pet, tbl, rowkey(tbl, key), col, before, after)).lastrowid


def undo(db, applied):
    if not os.path.exists(applied):
        sys.exit("nothing applied: no " + applied)
    seqs = json.load(open(applied))
    with db:
        n = 0
        for seq in sorted(seqs, reverse=True):
            row = db.execute(f"SELECT tbl, rowkey, col, before, after, undone FROM {LOG} WHERE seq = ?", (seq,)).fetchone()
            if row is None or row[5]:
                continue
            tbl, rk, col, before, after, _ = row
            key = key_of_rowkey(tbl, rk)
            b0 = full_row(db, tbl, key)
            if col == "+row":
                if b0 is None or json.dumps(b0, sort_keys=True) != after:
                    print(f"  kept: {tbl} {key} (changed since)")
                    continue
                db.execute(f"DELETE FROM {tbl} WHERE {where(tbl)}", key)
                audit(db, tbl, key, b0, None)
            elif col == "-row":
                if b0 is not None:
                    print(f"  kept: {tbl} {key} (a row is there again)")
                    continue
                old = json.loads(before)
                cols = list(old)
                db.execute(f"INSERT INTO {tbl} ({', '.join(cols)}) VALUES ({', '.join('?' * len(cols))})", [old[c] for c in cols])
                audit(db, tbl, key, None, full_row(db, tbl, key))
            else:
                if b0 is None or str(b0[col]) != after:
                    print(f"  kept: {tbl} {key} {col} (changed since)")
                    continue
                cur = db.execute(f"SELECT typeof({col}) FROM {tbl} WHERE {where(tbl)}", key).fetchone()[0]
                val = int(before) if before is not None and cur == "integer" and before.lstrip("-").isdigit() else before
                db.execute(f"UPDATE {tbl} SET {col} = ? WHERE {where(tbl)}", (val, *key))
                audit(db, tbl, key, b0, full_row(db, tbl, key))
            db.execute(f"UPDATE {LOG} SET undone = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE seq = ?", (seq,))
            n += 1
    os.rename(applied, applied + ".undone-" + time.strftime("%Y%m%dT%H%M%SZ", time.gmtime()))
    print(f"undone: {n}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", default="eqoa.db")
    ap.add_argument("--applied", default=APPLIED)
    ap.add_argument("--src", default="")
    ap.add_argument("--shard", choices=["heirloom", "live"], required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=10)
    if a.undo:
        undo(db, a.applied)
        return
    SRC[0] = a.src
    SHARD[0] = a.shard
    if os.path.exists(a.applied):
        sys.exit("this run is applied already: --undo first")
    res = updates(db)
    upd, ins = res[0], res[1]
    dels = res[2] if len(res) > 2 else []
    plan = []
    for tbl, key, cols, pet in upd:
        r = full_row(db, tbl, key)
        for c, v in cols.items():
            if r[c] != v:
                plan.append((tbl, key, c, r[c], v, pet))
    for p in plan:
        print(f"{p[5]} {p[0]} {p[1]} {p[2]}: {str(p[3])[-90:]!r} -> {str(p[4])[-140:]!r}")
    for tbl, row, pet in ins:
        print(f"{pet} {tbl} +row {dumps(row)[:200]}")
    for tbl, key in dels:
        print(f"{PET} {tbl} -row {key} {dumps(full_row(db, tbl, key))[:200]}")
    print(f"{len(plan)} changes, {len(ins)} rows added, {len(dels)} rows removed")
    if not a.apply:
        return
    seqs = []
    with db:
        done = {}
        for tbl, key, c, b, n, pet in plan:
            if (tbl, key) not in done:
                done[(tbl, key)] = full_row(db, tbl, key)
            if db.execute(f"UPDATE {tbl} SET {c} = ? WHERE {where(tbl)} AND {c} IS ?", (n, *key, b)).rowcount != 1:
                raise RuntimeError(f"{tbl} {key} {c}: changed under us")
            seqs.append(log(db, tbl, key, c, None if b is None else str(b), str(n), pet))
        for (tbl, key), before in done.items():
            audit(db, tbl, key, before, full_row(db, tbl, key))
        for tbl, row, pet in ins:
            cols = list(row)
            cur = db.execute(f"INSERT INTO {tbl} ({', '.join(cols)}) VALUES ({', '.join('?' * len(cols))})", [row[c] for c in cols])
            key = keyof(tbl, row) if all(c in row for c in KEYS[tbl]) else (cur.lastrowid,)
            after = full_row(db, tbl, key)
            seqs.append(log(db, tbl, key, "+row", None, json.dumps(after, sort_keys=True), pet))
            audit(db, tbl, key, None, after)
        for tbl, key in dels:
            before = full_row(db, tbl, key)
            if before is None:
                raise RuntimeError(f"{tbl} {key}: gone under us")
            db.execute(f"DELETE FROM {tbl} WHERE {where(tbl)}", key)
            seqs.append(log(db, tbl, key, "-row", json.dumps(before, sort_keys=True), None))
            audit(db, tbl, key, before, None)
    json.dump(seqs, open(a.applied, "w"))
    print(f"applied: {len(seqs)} log rows kept in {a.applied}")


if __name__ == "__main__":
    import sqlite3
    main()
