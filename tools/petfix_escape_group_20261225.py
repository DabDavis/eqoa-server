#!/usr/bin/env python3
"""Commons Escape takes the group (the owner, 2026-12-25: "the gates for wizard the merchant version should be self,
the cm should be group"; "evac/escapes should be group"; Live petition 7004).

What a teleport spell moves is its spellgates row's kind. Checked 2026-12-25 on both shards: the eight merchant gates
are self, the seven Relocation masteries' portals, the four other escapes and the three evacuations are group. The one
row against the owner's word is Commons Escape, seeded self after Allakhazam's 2004 "Self Only". This changes it:

  spellgates 'commons escape'   kind self -> group, radius 0 (20) -> 30 (its record's, as the other escapes'),
                                its note and source (seed -> gm)
  spellpattern 700364           its description's "Self," -> "Group,"

--gate-text (off by default, text only): also the four wizard teleports whose description says the opposite of what
they do: Commons Gate ("Group," but self), North Ro Gate and Kelinar's Gate ("group" but self), Melton Portal ("Self,"
but group).

Every value is checked to be exactly as read on 2026-12-25 (a value already as wanted is left and said); anything else
refuses the whole run. Report only by default; --apply in one transaction, with a gm_audit line a row and a
petition_fix_log line a column; --undo puts back exactly what --apply wrote (a value changed since is left and said).

The server holds spellgates in memory: after --apply or --undo on a running server, reload it: any spellgates edit in
the GM panel (the same value put back will do: gmweb/live_gates.go reads the table again), or a restart. A
description shows from the player's next login (the book is sent then).

    tools/petfix_escape_group_20261225.py --db eqoa.db --shard live|heirloom [--gate-text] [--apply | --undo]
"""
import argparse
import datetime
import json
import sqlite3
import sys

PETITION = {"live": 7004, "heirloom": 0}  # petition numbers are a shard's own: 7004 is Live's
WHO, VIA = "claude", "tool"
DETAIL = ("the owner 2026-12-25: every wizard escape and evacuation takes the group (Live petition 7004): "
          "tools/petfix_escape_group_20261225.py")

PLACE = ("the pyramid of Mu Lin's Reach (S), the one no source names: the Commons', ours (sprite 039FC839 at "
         "(22910.9, 20.7, 13572.5), on top)")
OLD_NOTE = "Self, Teleports ?, Increase Maximum Power by 10 for 12 seconds; Allakhazam: Self Only. Place: " + PLACE
NEW_NOTE = "Group (its record), as every escape is (the owner, 2026-12-25); Allakhazam: Self Only. Place: " + PLACE

# table, key column, the spell's name in spellpattern (checked), key, column, before, after
ESCAPE = [
    ("spellgates", "spell", None, "commons escape", "kind", "self", "group"),
    ("spellgates", "spell", None, "commons escape", "radius", 0.0, 30.0),
    ("spellgates", "spell", None, "commons escape", "note", OLD_NOTE, NEW_NOTE),
    ("spellgates", "spell", None, "commons escape", "source", "seed", "gm"),
    ("spellpattern", "spellid", "Commons Escape", 700364, "spelldesc",
     "Self, Teleports ?, Increase Maximum Power by 10 for 12 seconds",
     "Group, Teleports ?, Increase Maximum Power by 10 for 12 seconds"),
]
GATE_TEXT = [
    ("spellpattern", "spellid", "Commons Gate", 700365, "spelldesc",
     "Group, Teleports to Commons?, Increase Maximum Power by 10 for 12 seconds",
     "Self, Teleports to Commons?, Increase Maximum Power by 10 for 12 seconds"),
    ("spellpattern", "spellid", "North Ro Gate", 700437, "spelldesc", "Teleport group to N.Ro",
     "Self, Teleports to N.Ro"),
    ("spellpattern", "spellid", "Kelinar's Gate", 700502, "spelldesc", "Self, Teleports group to Kelinar",
     "Self, Teleports to Kelinar"),
    ("spellpattern", "spellid", "Melton Portal", 700400, "spelldesc", "Self, Teleport to Melton",
     "Group, Teleport to Melton"),
]

# whom the owner says each wizard teleport moves: read and said (nothing but Commons Escape is changed)
RULED = {name: "self" for name in ("nerius gate", "baga gate", "sslathis gate", "melton gate", "commons gate",
                                   "north ro gate", "kelinar's gate", "odus gate")}
RULED.update({name: "group" for name in (
    "commons escape", "nerius escape", "sslathis escape", "kelinar's escape", "odus escape",
    "freeport evacuation", "melton evacuation", "highpass evacuation",
    "sslathis portal", "desert hate portal", "wymondham portal", "zentar's keep portal", "cazic thule portal",
    "stonewatcher's portal", "theatre bizarre portal")})


def row_of(db, table, keycol, key):
    cur = db.execute(f"SELECT * FROM {table} WHERE {keycol} = ?", (key,))
    r = cur.fetchone()
    return None if r is None else dict(zip([d[0] for d in cur.description], r))


def go_json(m):
    s = json.dumps(m, sort_keys=True, separators=(",", ":"), ensure_ascii=False, default=str)
    return s.replace("<", "\\u003c").replace(">", "\\u003e").replace("&", "\\u0026")


def audit(db, table, keycol, key, before, after, detail):
    acct = db.execute("SELECT accountid FROM accountinfo WHERE username = ?", (WHO,)).fetchone()
    at = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) "
               "VALUES (?, ?, ?, ?, '', 'update', ?, ?, ?, ?, ?)",
               (at, acct[0] if acct else 0, WHO, VIA, table, go_json({keycol: key}), go_json(before), go_json(after),
                detail))


def plan(db, changes):
    """(to write, refusals, notes) over changes."""
    todo, refusals, notes = [], [], []
    for c in changes:
        table, keycol, name, key, col, before, after = c
        r = row_of(db, table, keycol, key)
        what = f"{table} {key} {col}"
        if r is None:
            refusals.append(f"{what}: no such row")
        elif name is not None and r["spellname"] != name:
            refusals.append(f"{what}: the spell is {r['spellname']!r}, not {name!r}")
        elif r[col] == after:
            notes.append(f"{what}: already {after!r}")
        elif r[col] != before:
            refusals.append(f"{what}: is {r[col]!r}, not {before!r}")
        else:
            todo.append(c)
    return todo, refusals, notes


def rows_of(changes):
    """The changes by row, in order."""
    rows = {}
    for c in changes:
        rows.setdefault((c[0], c[1], c[3]), []).append(c)
    return rows


def apply(db, petition, todo):
    for (table, keycol, key), cs in rows_of(todo).items():
        before = row_of(db, table, keycol, key)
        for _, _, _, _, col, old, new in cs:
            db.execute(f"UPDATE {table} SET {col} = ? WHERE {keycol} = ?", (new, key))
            db.execute("INSERT INTO petition_fix_log (petition, tbl, rowkey, col, before, after) VALUES (?, ?, ?, ?, ?, ?)",
                       (petition, table, go_json({keycol: key}), col, str(old), str(new)))
        audit(db, table, keycol, key, before, row_of(db, table, keycol, key), DETAIL)


def undo(db, petition):
    """(columns put back, left changed since) of what apply wrote and is not yet undone."""
    back = left = 0
    for (table, keycol, key), cs in rows_of(ESCAPE + GATE_TEXT).items():
        before, changed = row_of(db, table, keycol, key), False
        for _, _, _, _, col, old, new in cs:
            found = db.execute("SELECT seq FROM petition_fix_log WHERE petition = ? AND tbl = ? AND rowkey = ? AND col = ? "
                               "AND before = ? AND after = ? AND undone = '' ORDER BY seq DESC",
                               (petition, table, go_json({keycol: key}), col, str(old), str(new))).fetchone()
            if found is None:
                continue
            now = row_of(db, table, keycol, key)
            if now is None or now[col] != new:
                left += 1
                print(f"  left: {table} {key} {col}, changed since: {None if now is None else now[col]!r}")
                continue
            db.execute(f"UPDATE {table} SET {col} = ? WHERE {keycol} = ?", (old, key))
            db.execute("UPDATE petition_fix_log SET undone = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE seq = ?",
                       (found[0],))
            back, changed = back + 1, True
        if changed:
            audit(db, table, keycol, key, before, row_of(db, table, keycol, key), "undo: " + DETAIL)
    return back, left


def rulings(db):
    """The wizard teleports whose row does not move whom the owner says."""
    out = []
    for name, kind in sorted(RULED.items()):
        r = row_of(db, "spellgates", "spell", name)
        if r is None:
            out.append(f"{name}: no spellgates row")
        elif r["kind"] != kind:
            out.append(f"{name}: {r['kind']}, ruled {kind}")
    return out


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--db", required=True)
    ap.add_argument("--shard", required=True, choices=sorted(PETITION))
    ap.add_argument("--gate-text", action="store_true", help="also the four contradicting descriptions")
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    petition = PETITION[a.shard]
    db = sqlite3.connect(f"file:{a.db}?mode=rw", uri=True, isolation_level=None, timeout=30)
    db.execute("BEGIN IMMEDIATE" if a.apply or a.undo else "BEGIN")
    try:
        if a.undo:
            back, left = undo(db, petition)
            db.execute("COMMIT")
            print(f"put back {back} values, {left} left (changed since)" if back or left else "nothing to undo")
            if back:
                print("reload spellgates (a GM panel edit of it, or a restart)")
            return 0 if left == 0 else 1
        todo, refusals, notes = plan(db, ESCAPE + (GATE_TEXT if a.gate_text else []))
        for r in refusals:
            print("REFUSED:", r)
        if refusals:
            db.execute("ROLLBACK")
            return 1
        for table, _, _, key, col, old, new in todo:
            print(f"{table} {key} {col}: {old!r} -> {new!r}")
        for n in notes:
            print(n)
        if not todo or not a.apply:
            for line in rulings(db) or ["every wizard teleport moves whom the owner says"]:
                print("now:", line)
            db.execute("ROLLBACK")
            print(f"report only: {len(todo)} values would change (--apply to write)" if todo else "nothing to do")
            return 0
        apply(db, petition, todo)
        for line in rulings(db) or ["every wizard teleport moves whom the owner says"]:
            print("after:", line)
        db.execute("COMMIT")
        print(f"applied: {len(todo)} values; reload spellgates (a GM panel edit of it, or a restart)")
        return 0
    except BaseException:
        if db.in_transaction:
            db.execute("ROLLBACK")
        raise


if __name__ == "__main__":
    sys.exit(main())
