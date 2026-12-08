#!/usr/bin/env python3
"""One Gypsy faction (jibrish, 2026-12-07, board jib #1243 item 7, #1005; Heirloom petition 3988, Hoofbite): "Gypsies of
Tunaria" (Prima 2003's name) and "Tunaria Gypsies" (the filmed name, a Nasehir kill's "+5 Tunaria Gypsies") are one
faction; it is "Tunaria Gypsies" everywhere, a character with standing in both keeping the higher.

  --world: the factions row (the default standing the higher of the two), kill hits (factionhits, factionhitareas),
           quest checks (quests.factionreq) and quest step changes (queststeps.factions) to the filmed name. Read at
           the restart: apply in a restart's hold. Undo: --undo gypsy_merge_world_<shard>.json.
  --sid N: one character's charfactions, only while it is out of the world (the driver runs it at once for one
           offline, else by watch-addr.sh at its logout; --since/--log refuse one logged in since): its old row
           renamed, or deleted with the higher of the two kept on the new one. Undo: --undo gypsy_merge_<shard>_<sid>.json.
  --list: the characters with an old row.
Every change gm_audit'd.
"""
import argparse, json, os, re, sqlite3, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
OLD, NEW = "Gypsies of Tunaria", "Tunaria Gypsies"
WHY = "jib board #1243 item 7 (jibrish 2026-12-07, #1005): 'Gypsies of Tunaria' merged into 'Tunaria Gypsies', the higher standing kept"
OLDRE = re.compile(r"(?<![A-Za-z])" + re.escape(OLD) + r"(?=\s*:)")


def audit(db, action, tbl, key, before, after):
    db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                  VALUES (?, 1, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)""",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), action, tbl, json.dumps(key),
                None if before is None else json.dumps(before), None if after is None else json.dumps(after), WHY))


def world(db, apply, out):
    rec = {"factions": [], "updates": []}  # updates: [table, rowid, column, before, after]
    f = {n: s for n, s in db.execute("SELECT name, standing FROM factions WHERE name IN (?, ?)", (OLD, NEW))}
    plan = []
    for tbl, col in (("factionhits", "faction"), ("factionhitareas", "faction")):
        for rid, v in db.execute(f"SELECT rowid, {col} FROM {tbl} WHERE {col} = ?", (OLD,)):
            plan.append((tbl, rid, col, v, NEW))
    for tbl, col in (("quests", "factionreq"), ("queststeps", "factions")):
        for rid, v in db.execute(f"SELECT rowid, {col} FROM {tbl} WHERE {col} LIKE ?", (f"%{OLD}%",)):
            nv = OLDRE.sub(NEW, v)
            if nv != v:
                plan.append((tbl, rid, col, v, nv))
    for p in plan:
        print(f"  {p[0]} rowid {p[1]}: {p[3]!r} -> {p[4]!r}")
    print(f"factions: {f}; {len(plan)} rows")
    if OLD not in f and not plan:
        print("nothing to do")
        return
    if not apply:
        print("(dry run)")
        return
    if os.path.exists(out):
        sys.exit(f"{out} exists: applied already")
    with db:
        if OLD in f:
            rec["factions"] = [[n, s] for n, s in f.items()]
            db.execute("DELETE FROM factions WHERE name = ?", (OLD,))
            audit(db, "delete", "factions", {"name": OLD}, {"name": OLD, "standing": f[OLD]}, None)
            hi = max(f.values())
            if NEW in f:
                db.execute("UPDATE factions SET standing = ? WHERE name = ?", (hi, NEW))
            else:
                db.execute("INSERT INTO factions (name, standing) VALUES (?, ?)", (NEW, hi))
            audit(db, "update", "factions", {"name": NEW}, {"standing": f.get(NEW)}, {"standing": hi})
        for tbl, rid, col, v, nv in plan:
            db.execute(f"UPDATE {tbl} SET {col} = ? WHERE rowid = ?", (nv, rid))
            audit(db, "update", tbl, {"rowid": rid}, {col: v}, {col: nv})
            rec["updates"].append([tbl, rid, col, v, nv])
    json.dump(rec, open(out, "w"))
    print(f"applied ({out})")


def character(db, a):
    ch = db.execute("SELECT serverid, charName FROM characters WHERE serverid = ?", (a.sid,)).fetchone()
    if ch is None:
        sys.exit(f"{a.sid}: no character")
    name = ch[1]
    rows = {fa: s for fa, s in db.execute("SELECT faction, standing FROM charfactions WHERE serverid = ? AND faction IN (?, ?)",
                                          (a.sid, OLD, NEW))}
    if OLD not in rows:
        print(f"{name} ({a.sid}): no {OLD} row: nothing")
        return
    keep = max(rows.values())
    print(f"{name} ({a.sid}): {rows} -> {NEW} {keep}")
    if not a.apply:
        return
    if a.since and a.log:
        with open(a.log, "rb") as f:
            f.seek(max(0, os.path.getsize(a.log) - 300_000_000))
            tail = f.read().decode("latin-1")
        for line in tail.splitlines():
            if f"selected '{name}'" in line and line[:19] >= a.since:
                sys.exit(f"{name}: logged in since {a.since}: refused")
    out = os.path.join(a.json_dir, f"gypsy_merge_{a.shard}_{a.sid}.json")
    if os.path.exists(out):
        sys.exit(f"{out} exists: applied already")
    with db:
        db.execute("DELETE FROM charfactions WHERE serverid = ? AND faction = ?", (a.sid, OLD))
        audit(db, "delete", "charfactions", {"serverid": a.sid, "faction": OLD}, {"standing": rows[OLD]}, None)
        if NEW in rows:
            db.execute("UPDATE charfactions SET standing = ? WHERE serverid = ? AND faction = ?", (keep, a.sid, NEW))
        else:
            db.execute("INSERT INTO charfactions (serverid, faction, standing) VALUES (?, ?, ?)", (a.sid, NEW, keep))
        audit(db, "update" if NEW in rows else "insert", "charfactions", {"serverid": a.sid, "faction": NEW},
              None if NEW not in rows else {"standing": rows[NEW]}, {"standing": keep})
    json.dump({"sid": a.sid, "name": name, "rows": rows}, open(out, "w"))
    print(f"{name} ({a.sid}): applied ({out})")


def undo(db, path):
    rec = json.load(open(path))
    with db:
        if "sid" in rec:
            sid, rows = rec["sid"], rec["rows"]
            db.execute("DELETE FROM charfactions WHERE serverid = ? AND faction IN (?, ?)", (sid, OLD, NEW))
            for fa, s in rows.items():
                db.execute("INSERT INTO charfactions (serverid, faction, standing) VALUES (?, ?, ?)", (sid, fa, s))
            audit(db, "update", "charfactions", {"serverid": sid}, None, rows)
        else:
            for tbl, rid, col, v, nv in rec["updates"]:
                db.execute(f"UPDATE {tbl} SET {col} = ? WHERE rowid = ? AND {col} = ?", (v, rid, nv))
            if rec["factions"]:
                db.execute("DELETE FROM factions WHERE name IN (?, ?)", (OLD, NEW))
                for n, s in rec["factions"]:
                    db.execute("INSERT INTO factions (name, standing) VALUES (?, ?)", (n, s))
            audit(db, "update", "factions", {"undo": os.path.basename(path)}, None, None)
    os.rename(path, path + ".undone")
    print("undone", os.path.basename(path))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    ap.add_argument("--shard", choices=["heirloom", "live"])
    ap.add_argument("--world", action="store_true")
    ap.add_argument("--sid", type=int)
    ap.add_argument("--list", action="store_true")
    ap.add_argument("--since", default="")
    ap.add_argument("--log", default="")
    ap.add_argument("--apply", action="store_true")
    ap.add_argument("--undo", default="")
    ap.add_argument("--json-dir", default=HERE)
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    if a.undo:
        undo(db, a.undo)
    elif a.list:
        for sid, n in db.execute("SELECT c.serverid, ch.charName FROM charfactions c JOIN characters ch USING (serverid) "
                                 "WHERE c.faction = ? ORDER BY c.serverid", (OLD,)):
            print(sid, n)
    elif a.world:
        if not a.shard:
            sys.exit("--shard")
        world(db, a.apply, os.path.join(a.json_dir, f"gypsy_merge_world_{a.shard}.json"))
    elif a.sid:
        if not a.shard:
            sys.exit("--shard")
        character(db, a)
    else:
        sys.exit("--world, --sid N or --list")


if __name__ == "__main__":
    main()
