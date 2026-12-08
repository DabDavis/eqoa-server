#!/usr/bin/env python3
"""The Footman's Longspear (jibrish, 2026-12-07, board jib #1246 item 19, #958; Heirloom petition 3945, Aurea): quest
100580 "A Footman's Longspear" (Qeynos paladin, level 4) gave the Crude Iron Longspear (996109), there being no
Footman's Longspear record (Live's copy of it is 980226). A new record 1001300, the step's reward's copy (look, slot, attack type), level 4, damage 65, becomes
step 4's reward. --mail NAME sends one by in-game mail (Aurea's crude spear is gone: she is level 39 and holds none,
so she is given the new one, not swapped).

Quests load at the restart: apply in a restart's hold. gm_audit a row; --undo removes the record (and any mail it
sent, not yet taken) and puts the reward back.

    footman_longspear_20261207.py --db PATH [--apply [--mail NAME] | --undo]
"""
import argparse, json, sqlite3, sys, time

PID, QUEST, STEP = 1001300, 100580, 4
NAME, DESC = "Footman's Longspear", "A two-handed longspear, the weapon of a Qeynos footman."
WHY = "jib board #1246 item 19 (jibrish 2026-12-07, #958): the Footman's Longspear, quest 100580 step 4's reward"


def audit(db, action, tbl, key, before, after):
    db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                  VALUES (?, 1, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)""",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), action, tbl, json.dumps(key),
                None if before is None else json.dumps(before), None if after is None else json.dumps(after), WHY))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    ap.add_argument("--mail", action="append", default=[])
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    db.row_factory = sqlite3.Row
    step = db.execute("SELECT rewarditems FROM queststeps WHERE questid = ? AND step = ?", (QUEST, STEP)).fetchone()
    have = db.execute("SELECT * FROM itempattern WHERE patternid = ?", (PID,)).fetchone()
    if a.undo:
        if have is None or have["itemname"] != NAME:
            sys.exit(f"{PID} is not the {NAME}: nothing undone")
        with db:
            for m in db.execute("SELECT gramid FROM mail_attachments WHERE patternid = ?", (PID,)).fetchall():
                db.execute("DELETE FROM mail_attachments WHERE gramid = ?", (m[0],))
                db.execute("DELETE FROM mail_grams WHERE id = ?", (m[0],))
                audit(db, "delete", "mail_grams", {"id": m[0]}, {"patternid": PID}, None)
            db.execute("DELETE FROM itempattern WHERE patternid = ?", (PID,))
            audit(db, "delete", "itempattern", {"patternid": PID}, dict(have), None)
            src = db.execute("SELECT patternid FROM itempattern WHERE itemname = 'Crude Iron Longspear' AND levelreq = 3 "
                             "AND weapondamage = 59 AND model = ? ORDER BY patternid DESC LIMIT 1", (have["model"],)).fetchone()
            if step and step[0].strip() == str(PID) and src:
                db.execute("UPDATE queststeps SET rewarditems = ? WHERE questid = ? AND step = ?", (str(src[0]), QUEST, STEP))
                audit(db, "update", "queststeps", {"questid": QUEST, "step": STEP}, {"rewarditems": str(PID)}, {"rewarditems": str(src[0])})
        print("undone")
        return
    if have is not None:
        sys.exit(f"{PID} exists ({have['itemname']}): applied already")
    if step is None or not step[0].strip().isdigit():
        sys.exit(f"quest {QUEST} step {STEP} rewards {step and step[0]!r}")
    SRC = int(step[0])
    src = db.execute("SELECT * FROM itempattern WHERE patternid = ?", (SRC,)).fetchone()
    if src is None or src["itemname"] != "Crude Iron Longspear":
        sys.exit(f"quest {QUEST} step {STEP}'s reward {SRC} is not the Crude Iron Longspear")
    row = dict(src, patternid=PID, itemname=NAME, itemdesc=DESC, levelreq=4, weapondamage=65)
    mails = []
    for n in a.mail:
        c = db.execute("SELECT serverid, charName FROM characters WHERE charName = ? COLLATE NOCASE", (n,)).fetchone()
        if c is None:
            sys.exit(f"no character {n}")
        mails.append(c)
    print(f"{PID} {NAME}: {SRC}'s copy, level {src['levelreq']} -> 4, damage {src['weapondamage']} -> 65; "
          f"quest {QUEST} step {STEP} reward {SRC} -> {PID}; mail to {[c['charName'] for c in mails]}")
    if not a.apply:
        print("(dry run)")
        return
    now = int(time.time())
    with db:
        cols = list(row)
        db.execute(f"INSERT INTO itempattern ({', '.join(cols)}) VALUES ({', '.join('?' * len(cols))})", [row[c] for c in cols])
        audit(db, "insert", "itempattern", {"patternid": PID}, None, row)
        db.execute("UPDATE queststeps SET rewarditems = ? WHERE questid = ? AND step = ?", (str(PID), QUEST, STEP))
        audit(db, "update", "queststeps", {"questid": QUEST, "step": STEP}, {"rewarditems": str(SRC)}, {"rewarditems": str(PID)})
        for c in mails:
            gid = db.execute("""INSERT INTO mail_grams (owner, owner_id, sender, sender_id, recipients, subject, body, sent, seen, returned)
                                VALUES (?, ?, 'Sir Sturl Thornchild', 0, ?, ?, ?, ?, 0, 0)""",
                             (c["charName"].lower(), c["serverid"], c["charName"], NAME,
                              "Your longspear should have been a Footman's Longspear. Here it is, with my thanks for your patience.",
                              now)).lastrowid
            db.execute("""INSERT INTO mail_attachments (gramid, tunar, patternid, stack, remainhp, charges, itemname, from_id,
                          from_name, to_id, to_name, sent) VALUES (?, 0, ?, 1, ?, 0, ?, 0, 'Sir Sturl Thornchild', ?, ?, ?)""",
                       (gid, PID, row["maxhp"], NAME, c["serverid"], c["charName"], now))
            audit(db, "insert", "mail_grams", {"id": gid}, None, {"to": c["charName"], "patternid": PID})
            print(f"mailed {c['charName']} ({c['serverid']}), gram {gid}")
    print("applied")


if __name__ == "__main__":
    main()
