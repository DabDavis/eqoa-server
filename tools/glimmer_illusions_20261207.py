#!/usr/bin/env python3
"""Glimmering Reality takes out the six Illusions its Glamours replace (jibrish 2026-12-07, board jib
#1251 item 35; Live petition 5812). The catalog row (cmcatalog 6651 removes/remove_spells) does it for a
purchase from now on; this does it for the characters who bought it before: their books lose the six
Illusions. No cmtaken row is written, so a refund gives back every spell the rank replaces, as an
untracked purchase always has (database/cmtaken.go), and they all held the six (the rank requires them).

An offline edit: run it for a character only while it is logged out (watch-addr.sh at its logout).

  --list                     the holders who still have any of the six
  --sid N --apply            one character; the rows taken are kept in table glimmer_illusions_1251_log
  --undo --sid N             put that character's rows back, exactly
"""
import argparse, sqlite3, sys

CM = 6651
ILLUSIONS = (700005, 700035, 700066, 700102, 700152, 700193)
LOG = "glimmer_illusions_1251_log"
COLS = "id, serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide"


def holders(db):
    q = f"""SELECT DISTINCT m.serverid, c.charName FROM charcms m JOIN characters c ON c.serverid = m.serverid
            JOIN spells s ON s.serverid = m.serverid AND s.spellid IN ({','.join('?' * len(ILLUSIONS))})
            WHERE m.cmid = ? ORDER BY m.serverid"""
    return db.execute(q, (*ILLUSIONS, CM)).fetchall()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    ap.add_argument("--sid", type=int)
    ap.add_argument("--list", action="store_true")
    ap.add_argument("--apply", action="store_true")
    ap.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} ({COLS}, at TEXT)")
    if a.list:
        for sid, name in holders(db):
            print(sid, name)
        return
    if a.sid is None:
        sys.exit("--sid N")
    if a.undo:
        n = db.execute(f"SELECT count(*) FROM {LOG} WHERE serverid = ?", (a.sid,)).fetchone()[0]
        if not n:
            sys.exit(f"{a.sid}: nothing to do (no logged rows)")
        with db:
            db.execute(f"INSERT INTO spells ({COLS}) SELECT {COLS} FROM {LOG} WHERE serverid = ?", (a.sid,))
            db.execute(f"DELETE FROM {LOG} WHERE serverid = ?", (a.sid,))
        print(f"{a.sid}: {n} rows put back")
        return
    if not db.execute("SELECT 1 FROM charcms WHERE serverid = ? AND cmid = ?", (a.sid, CM)).fetchone():
        sys.exit(f"{a.sid}: nothing to do (no Glimmering Reality)")
    ph = ",".join("?" * len(ILLUSIONS))
    rows = db.execute(f"SELECT {COLS} FROM spells WHERE serverid = ? AND spellid IN ({ph})", (a.sid, *ILLUSIONS)).fetchall()
    if not rows:
        sys.exit(f"{a.sid}: applied already (none of the six in the book)")
    print(f"{a.sid}: {len(rows)} Illusions to take: {sorted(r[2] for r in rows)}")
    if not a.apply:
        return
    with db:
        db.executemany(f"INSERT INTO {LOG} ({COLS}, at) VALUES (?,?,?,?,?,?,?,?, datetime('now'))", rows)
        db.execute(f"DELETE FROM spells WHERE serverid = ? AND spellid IN ({ph})", (a.sid, *ILLUSIONS))
    print(f"{a.sid}: taken")


if __name__ == "__main__":
    main()
