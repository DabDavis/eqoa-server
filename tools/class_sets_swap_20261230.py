"""Swaps what the nine class set quests gave in place of a class's own piece (the owner, 2026-12-29: all of them at once).

Until class_sets_20261230.py the last step of these quests gave a class whose piece was missing another item of the
level. Whoever has finished one and still holds that item gets the class's own piece for it: the same row, in the pack
or the bank, new and whole. A piece worn stays worn where the slot is the same; else it lies in the pack.

One for one. Some of these quests gave one another's pieces: a finished quest whose own piece the character holds is
done with, whichever quest gave it, and only what the quests gave beyond those is swapped, for the pieces still owed.
What each quest gave before December 26 is read off that day's log (quest_rewards_1226_log): those finished before it
whose class was put right that day are left out, unless --earlier.

Each character gets a tell-gram that names the pieces (the server reads the mail at its start: run this just before
one). Hardcore characters have no mail, and a full box is passed over.

Run it after class_sets_20261230.py --apply. Reports; --apply does it in one transaction, a gm_audit line a piece,
logged in class_sets_swap_1230_log; a second --apply takes only what is left; --undo puts the old pieces back,
--undo --char NAME one character's, for good (while it is out of the world: a pack is read at its login).

    python3 -E -s tools/class_sets_swap_20261230.py --db eqoa.db [--earlier] [--apply | --undo [--char NAME]]
"""
import argparse
import json
import sqlite3
import sys
import time
from collections import Counter, defaultdict
from pathlib import Path

LOG = "class_sets_swap_1230_log"
DETAIL = "[basis:owner 2026-12-29] a class set quest gave this character another item; its own piece for it; tools/class_sets_swap_20261230.py"
REWARDS = {int(q): r for q, r in json.loads(Path(__file__).with_name("class_sets_20261230.json").read_text(encoding="utf-8"))["rewards"].items()}
FIXED = "2026-12-26T21:05:27Z"  # the running world read December 26's rewards
LATE = 120  # seconds after the first --apply by which the world has restarted and the quests give the right piece
SENDER, SUBJECT, BOX, TEXT = "Dev Team", "Your quest armor", 100, 800  # a box keeps 100 grams
INTRO = ("Some of the level 35 Highpass quests and the level 45 Castle Lightwolf quests gave your class the wrong piece. We "
         "have swapped it for the right one. You now have: ")
OUTRO = (". Look in your pack or your bank, where the old one was. If you were wearing it, you may need to put the new one on. "
         "If something looks wrong or you would rather have the old one back, please send us a bug report. The Dev Team")
ROW = ("patternid", "stackleft", "remainHP", "remaincharge", "equiploc")


def stamp(at=None):
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(at))


def table(db, name):
    return bool(db.execute("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?", (name,)).fetchone())


def pieces(db):
    """What the quests give now, checked: it must be the class's own."""
    for name in ("quest_rewards_1226_log", "charquests", "charinventory", "mail_grams", "gm_audit"):
        if not table(db, name):
            sys.exit(f"no table {name}: this is for the server December 26's rewards were put right on")
    before, items = {}, {}
    for ref, was in db.execute("SELECT ref, before FROM quest_rewards_1226_log WHERE tbl = 'queststeps' AND col = 'byclass'"):
        before[ref] = {int(c): int(v.get("items") or 0) for c, v in json.loads(was or "{}").items() if str(v.get("items") or 0).isdigit()}
    for quest, r in REWARDS.items():
        now = db.execute("SELECT byclass FROM queststeps WHERE questid = ? AND step = ?", (quest, r["step"])).fetchone()
        gives = {int(c): str(v.get("items", "")) for c, v in json.loads(now[0] if now else "{}").items()}
        if any(gives.get(c) != str(pid) for c, pid in enumerate(r["items"])):
            sys.exit(f"quest {quest} does not give each class its own piece: class_sets_20261230.py --apply first")
        if f"{quest}/{r['step']}" not in before:
            sys.exit(f"quest {quest} is not in quest_rewards_1226_log")
        for pid in {*r["items"], *r["was"][0], *before[f"{quest}/{r['step']}"].values()} - {0}:
            row = db.execute("SELECT itemname, equipslot, maxhp, maxstack FROM itempattern WHERE patternid = ?", (pid,)).fetchone()
            if row:
                items[pid] = row
    return before, items


def plan(db, earlier=False):
    """[(character, name, quest, row now, row to be)], and the counts of what is left alone, by why."""
    before, items = pieces(db)
    logged, spent, until = set(), set(), "9"
    if table(db, LOG):
        for item, sid, quest in db.execute(f"SELECT itemid, serverid, questid FROM {LOG}"):
            logged.add((sid, quest))
            spent.add(item)
        if first := db.execute(f"SELECT MIN(at) FROM {LOG}").fetchone()[0]:
            until = stamp(first + LATE)
    done = defaultdict(list)
    for quest, r in REWARDS.items():
        for sid, name, cls, at in db.execute("SELECT q.serverid, c.charName, c.tclass, q.updated FROM charquests q JOIN characters c "
                                             "ON c.serverid = q.serverid WHERE q.questid = ? AND q.done = 1 AND COALESCE(q.updated, '') < ?", (quest, until)):
            right, then = r["items"][cls], r["was"][0][cls]
            gave = before[f"{quest}/{r['step']}"].get(cls, 0) if (at or "") < FIXED else then
            done[sid, name].append((at or "", quest, right, then, gave))
    out, left = [], Counter()
    for (sid, name), quests in sorted(done.items()):
        held = defaultdict(list)  # by item, the one worn last
        for x in db.execute(f"SELECT itemid, {', '.join(ROW)} FROM charinventory WHERE serverid = ? ORDER BY equiploc < 0 DESC, itemid", (sid,)):
            held[x[1]].append(x)
        owed = [q for q in sorted(quests) if not (held[q[2]] and held[q[2]].pop()) and (sid, q[1]) not in logged]
        wrong = Counter(gave for _, quest, right, _, gave in quests if gave != right and (sid, quest) not in logged)
        held = {i: [x for x in held[i] if x[0] not in spent][:n] for i, n in wrong.items() if i in items}
        # each quest its own item first, then what is over
        for own in (True, False):
            for q in list(owed):
                at, quest, right, then, gave = q
                rest = held.get(gave) if own else next((x for x in held.values() if x), None)
                if not rest:
                    continue
                owed.remove(q)
                item, *was = rest.pop(0)
                if then == right and not earlier:
                    left["given before December 26, the class put right that day"] += 1
                    continue
                (_, slot, *_), (_, new, whole, _) = items[was[0]], items[right]
                out.append((sid, name, quest, item, dict(zip(ROW, was)),
                            {"patternid": right, "stackleft": 1, "remainHP": whole, "remaincharge": 0, "equiploc": was[-1] if slot == new else -1}))
        left["owed, and no longer held"] += len(owed)
    return out, left, items


def audit(db, act, tbl, key, was, want, detail=DETAIL):
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, 0, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)",
               (stamp(), act, tbl, json.dumps(key), json.dumps(was), json.dumps(want), detail))


def put(db, item, sid, now, want):
    """The row to want, if it is still what it was; False: it is not."""
    where = " AND ".join(f"{c} = ?" for c in now)
    n = db.execute(f"UPDATE charinventory SET {', '.join(f'{c} = ?' for c in want)} WHERE itemid = ? AND serverid = ? AND {where}",
                   (*want.values(), item, sid, *now.values())).rowcount
    if n:
        audit(db, "update", "charinventory", {"itemid": item}, now, want)
    return n == 1


def letter(swaps, items):
    text = INTRO + "; ".join(f"{items[new['patternid']][0]} (for {items[old['patternid']][0]})" for old, new in swaps) + OUTRO
    if len(text) > TEXT or not text.isascii() or "|" in text:
        raise ValueError(f"no letter: {text!r}")
    return text


def apply(db, earlier=False):
    changes, left, items = plan(db, earlier)
    if not changes:
        return changes, left, items, 0
    db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (itemid INTEGER PRIMARY KEY, serverid INTEGER, questid INTEGER, before TEXT, after TEXT, gram INTEGER, at INTEGER, undone INTEGER DEFAULT 0)")
    mine, now, sent = defaultdict(list), int(time.time()), 0
    for sid, name, quest, item, was, want in changes:
        if not put(db, item, sid, was, want):
            raise RuntimeError(f"item {item} changed under the tool")
        db.execute(f"INSERT INTO {LOG} (itemid, serverid, questid, before, after, gram, at) VALUES (?, ?, ?, ?, ?, 0, ?)", (item, sid, quest, json.dumps(was), json.dumps(want), now))
        mine[sid, name].append((was, want))
    for (sid, name), swaps in mine.items():
        full = db.execute("SELECT COUNT(*) FROM mail_grams WHERE owner = ?", (name.lower(),)).fetchone()[0] >= BOX
        if full or db.execute("SELECT COALESCE(hardcore, 0) FROM characters WHERE serverid = ?", (sid,)).fetchone()[0]:
            continue
        gram = db.execute("INSERT INTO mail_grams (owner, owner_id, sender, sender_id, recipients, subject, body, sent, seen, returned) "
                          "VALUES (?, ?, ?, 0, ?, ?, ?, ?, 0, 0)", (name.lower(), sid, SENDER, name, SUBJECT, letter(swaps, items), now)).lastrowid
        db.execute(f"UPDATE {LOG} SET gram = ? WHERE serverid = ? AND at = ?", (gram, sid, now))
        sent += 1
    return changes, left, items, sent


def undo(db, char=None):
    if not table(db, LOG):
        return 0, []
    done, left = 0, []
    for item, sid, was, want, gram in db.execute(f"SELECT itemid, serverid, before, after, gram FROM {LOG} WHERE undone = 0 ORDER BY itemid").fetchall():
        name = db.execute("SELECT charName FROM characters WHERE serverid = ?", (sid,)).fetchone()
        if char and (not name or name[0].lower() != char.lower()):
            continue
        was, want = json.loads(was), json.loads(want)
        now = db.execute(f"SELECT {', '.join(ROW)} FROM charinventory WHERE itemid = ? AND serverid = ?", (item, sid)).fetchone()
        now = dict(zip(ROW, now)) if now else None
        if not now or now["patternid"] != want["patternid"]:
            left.append(f"item {item} of character {sid}: gone or changed since")
            continue
        # worn again only if the player has changed nothing since: the new piece where the swap left it, the slot free
        loc = was["equiploc"]
        if now["equiploc"] not in (loc, want["equiploc"]) or db.execute(
                "SELECT 1 FROM charinventory WHERE serverid = ? AND location = 0 AND equiploc = ? AND itemid <> ?", (sid, loc, item)).fetchone():
            loc = -1
        put(db, item, sid, now, {**was, "equiploc": loc})
        # one character's stays logged: a later --apply is not to take it again
        db.execute(f"UPDATE {LOG} SET undone = 1 WHERE itemid = ?" if char else f"DELETE FROM {LOG} WHERE itemid = ?", (item,))
        db.execute("DELETE FROM mail_grams WHERE id = ? AND seen = 0", (gram,))
        done += 1
    return done, left


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    ap.add_argument("--earlier", action="store_true", help="those finished before December 26 too")
    ap.add_argument("--char", help="with --undo: this character alone")
    way = ap.add_mutually_exclusive_group()
    way.add_argument("--apply", action="store_true")
    way.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(f"file:{a.db}?mode={'rw' if a.apply or a.undo else 'ro'}", uri=True, timeout=20, isolation_level=None)
    if a.undo:
        db.execute("BEGIN IMMEDIATE")
        done, left = undo(db, a.char)
        db.execute("COMMIT")
        print(f"{done} pieces put back" + "".join(f"\nleft: {l}" for l in left))
        return
    if a.apply:
        db.execute("BEGIN IMMEDIATE")
        changes, left, items, sent = apply(db, a.earlier)
        db.execute("COMMIT")
    else:
        changes, left, items = plan(db, a.earlier)
    for sid, name, quest, item, was, want in changes:
        print(f"{sid} {name}: quest {quest}, item {item}: {items[was['patternid']][0]} ({was['patternid']}, "
              f"{'worn' if was['equiploc'] >= 0 else 'not worn'}) -> {items[want['patternid']][0]} ({want['patternid']}{', worn on' if want['equiploc'] >= 0 else ''})")
    print(f"{len(changes)} pieces of {len({c[0] for c in changes})} characters " + (f"swapped, {sent} tell-grams" if a.apply else "to swap")
          + "".join(f"\nleft alone, {why}: {n}" for why, n in left.items() if n))


if __name__ == "__main__":
    main()
