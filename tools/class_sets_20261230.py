"""The class sets of the level 35 Highpass quests and the level 45 Castle Lightwolf quests (the owner, 2026-12-29).

Nine quests give each class its own piece: Highpass's six a set of six at level 35 (100775-100780), Castle Lightwolf's
three a weapon, a belt and a helm at level 45 (100787-100789). The import knew only some of the pieces and gave other
items of the level in their place, now and then one the class cannot wear or that is not there at all. This adds the 72
missing pieces, puts right a few figures and looks of pieces already there, and has the nine quests give all 135.

The figures are players' posts of 2003 and 2004 on the quests' pages at Allakhazam (17 of the level 35 pieces) and a
spreadsheet players kept, which agrees with those posts; where the two differ the post counts. The pictures are those of
the same class's or kind's other pieces.

class_sets_20261230.json is what it writes: "new" the pieces, "dec26" those a server may lack that was not given them on
December 26, "fix" the corrections (column: [as it was, as it should be]), "rewards" each quest's last step: the item a
class gets, by class id, and the ones the two servers gave for it before.

Reports what it would do; --apply does it in one transaction, a gm_audit line a row, logged in class_sets_1230_log; a
second --apply changes nothing; --undo puts back what it changed. What someone has changed since is left, and said.

    python3 -E -s tools/class_sets_20261230.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import sqlite3
import sys
import time
from pathlib import Path

LOG = "class_sets_1230_log"
DETAIL = "[basis:owner 2026-12-29] the level 35 Highpass and level 45 Castle Lightwolf class sets; tools/class_sets_20261230.py"
DATA = json.loads(Path(__file__).with_suffix(".json").read_text(encoding="utf-8"))
STATS = "str sta agi wis dex cha intelligence HPMAX POWMAX PoT HoT AC PR DR FR CR LR AR".split()
# an item's columns where a piece names no other
PLAIN = {**{f"unk{n}": 0 for n in range(1, 7)}, **{c: 0 for c in ("itemcost", "trade", "lore", "attacktype", "weapondamage", "procanim", "craft", "model",
         "weaponproc", "fish", *STATS)}, "rent": 1, "maxstack": 1, "raceuse": 1023, "itemdesc": "", "color": 0xFFFFFFFF}


def rows(db, tbl, where, args=()):
    cur = db.execute(f"SELECT * FROM {tbl} WHERE {where}", args)
    names = [c[0] for c in cur.description]
    return [dict(zip(names, r)) for r in cur.fetchall()]


def plan(db):
    """The changes to make: (table, key columns, before or None, the columns to write), and what is left alone, in words."""
    have = {r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
    missing = [t for t in ("itempattern", "queststeps", "gm_audit") if t not in have]
    if missing:
        sys.exit(f"no table {', '.join(missing)}")
    out, left, pieces = [], [], {}
    fix = {int(k): v for k, v in DATA["fix"].items()}
    for piece in DATA["new"] + DATA["dec26"]:
        pid = piece["patternid"]
        now = rows(db, "itempattern", "patternid = ?", (pid,))
        if now and now[0]["itemname"] != piece["itemname"]:
            sys.exit(f"item {pid} is {now[0]['itemname']!r} here, not {piece['itemname']!r}")
        if not now:
            pieces[pid] = {**PLAIN, **piece, **{c: new for c, (_, new) in fix.get(pid, {}).items()}}
            out.append(("itempattern", {"patternid": pid}, None, pieces[pid]))
    for pid, columns in fix.items():
        if pid in pieces:
            continue
        now = rows(db, "itempattern", "patternid = ?", (pid,))
        if not now:
            sys.exit(f"no item {pid}")
        was = {c: now[0][c] or 0 for c in columns}
        want = {c: new for c, (old, new) in columns.items() if was[c] == old}
        if want:
            out.append(("itempattern", {"patternid": pid}, {c: was[c] for c in want}, want))
            pieces[pid] = {**now[0], **want}
        left += [f"item {pid} {c}: {was[c]}, not {old}" for c, (old, new) in columns.items() if was[c] not in (old, new)]
    for quest, r in DATA["rewards"].items():
        quest, step = int(quest), r["step"]
        now = rows(db, "queststeps", "questid = ? AND step >= ?", (quest, step))
        if len(now) != 1 or now[0]["step"] != step:
            sys.exit(f"quest {quest} does not end with step {step}")
        by = json.loads(now[0]["byclass"] or "{}")
        level = r.get("level") or (35 if quest < 100787 else 45)
        for cls, pid in enumerate(r["items"]):
            piece = pieces.get(pid) or next(iter(rows(db, "itempattern", "patternid = ?", (pid,))), None)
            if not piece or piece["classuse"] != sum(1 << c for c, i in enumerate(r["items"]) if i == pid) or piece["levelreq"] != level:
                sys.exit(f"quest {quest}: item {pid} is no piece of class {cls}'s")
            cell = by.get(str(cls), {})
            gives = str(cell.get("items", "")).strip()
            if gives in {str(w[cls]) for w in r["was"]}:
                cell["items"] = str(pid)  # its spells and the rest stay
            elif gives != str(pid):
                left.append(f"quest {quest} step {step} class {cls}: gives {gives or 'nothing'}")
        want = json.dumps(by, separators=(",", ":"))
        if json.loads(now[0]["byclass"] or "{}") != by:
            out.append(("queststeps", {"questid": quest, "step": step}, {"byclass": now[0]["byclass"]}, {"byclass": want}))
    return out, left


def write(db, tbl, key, now, want):
    """Bring a row to want (None: gone), by its key; now is what it holds (None: not there)."""
    where = " AND ".join(f"{k} = ?" for k in key)
    if want is None:
        db.execute(f"DELETE FROM {tbl} WHERE {where}", tuple(key.values()))
    elif now is None:
        db.execute(f"INSERT INTO {tbl} ({', '.join(want)}) VALUES ({', '.join('?' * len(want))})", tuple(want.values()))
    else:
        db.execute(f"UPDATE {tbl} SET {', '.join(f'{c} = ?' for c in want)} WHERE {where}", (*want.values(), *key.values()))
    act = "delete" if want is None else "insert" if now is None else "update"
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 0, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)",
               (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), act, tbl, json.dumps(key), json.dumps(now or {}),
                json.dumps(want or {}), DETAIL))


def apply(db):
    changes, left = plan(db)
    if changes:
        db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY, tbl TEXT, rowkey TEXT, before TEXT, after TEXT)")
    for tbl, key, was, want in changes:
        write(db, tbl, key, was, want)
        db.execute(f"INSERT INTO {LOG} (tbl, rowkey, before, after) VALUES (?, ?, ?, ?)",
                   (tbl, json.dumps(key), json.dumps(was), json.dumps(want)))
    return len(changes), left


def undo(db):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone():
        return 0, []
    held = db.execute("SELECT 1 FROM sqlite_master WHERE name = 'charinventory'").fetchone()
    done, left = 0, []
    for seq, tbl, key, was, want in db.execute(f"SELECT * FROM {LOG} ORDER BY seq DESC").fetchall():
        key, was, want = json.loads(key), json.loads(was), json.loads(want)
        now = rows(db, tbl, " AND ".join(f"{k} = ?" for k in key), tuple(key.values()))
        if not now or any(now[0][c] != v for c, v in want.items()):
            left.append(f"{tbl} {key}: changed since")
        elif was is None and held and db.execute("SELECT 1 FROM charinventory WHERE patternid = ? LIMIT 1", (key["patternid"],)).fetchone():
            left.append(f"{tbl} {key}: a character has one")
        else:
            write(db, tbl, key, {c: now[0][c] for c in want}, was)
            db.execute(f"DELETE FROM {LOG} WHERE seq = ?", (seq,))
            done += 1
    if not left:
        db.execute(f"DROP TABLE {LOG}")
    return done, left


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    way = ap.add_mutually_exclusive_group()
    way.add_argument("--apply", action="store_true")
    way.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(f"file:{a.db}?mode={'rw' if a.apply or a.undo else 'ro'}", uri=True, timeout=30, isolation_level=None)
    if not a.apply and not a.undo:
        changes, left = plan(db)
        for tbl, key, was, want in changes:
            print(tbl, key, "new" if was is None else f"{was} ->", want)
        print(f"{len(changes)} rows to write" + "".join(f"\nleft as it is: {l}" for l in left))
        return
    db.execute("BEGIN IMMEDIATE")
    if a.apply:
        done, left = apply(db)
        print(f"{done} rows written" + "".join(f"\nleft as it is: {l}" for l in left))
    else:
        done, left = undo(db)
        print(f"{done} rows put back" + "".join(f"\nleft: {l}" for l in left))
    db.execute("COMMIT")
    print("The pieces count at once; the quests at the next start, or by an edit of queststeps in the GM panel.")


if __name__ == "__main__":
    main()
