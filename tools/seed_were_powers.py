#!/usr/bin/env python3
"""A were form's power without its look, an ability beside each form (jibrish,
2027-01-02: "give each were form an ability to cast that does not stack with the
regular wereform buff, but gives them the stats of the wereform buff without the
illusion").

For each were form a character can have (FORMS) one spell named for it
("Ratwere Power", "Feral Rat Power"), its record and effects copied from the
form's own as they stand, so its stats, cast and recast are the form's
(internal/entity/werepower.go makes the name mean what it does). Whatever
teaches the form teaches the power after it: the were line's third quest
(queststeps.spells) or the Feral mastery's rank (cmcatalog adds/add_spells).
Every character whose book holds the form gets the power at the next free place,
so nobody buys or quests again. Lionesswere is left out: nothing teaches it.

--undo takes out what --apply put in, by its log (were_powers_log): the rows
made, each character's copy, and the ids added to the quests and ranks, leaving
any other change made to those since.

Run it on the server code that has werepower.go: without it a power would show
the beast and stand beside its form. The mastery catalogue is read at the
server's start, so run this in the release's hold (before.sh). Report only by
default.

    tools/seed_were_powers.py [--db eqoa.db] [--apply | --undo]
"""
import argparse
import datetime
import json
import os
import sqlite3
import sys

DEFAULT_DB = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "eqoa.db")
SOURCE = "tools/seed_were_powers.py"
LOG = "were_powers_log"
FIRST_ID = 918201
BOOK = 252  # the book shows no display index past it (database.AddSpells)
# the form's spell and name, in the order their powers' ids go
FORMS = [
    (901824, "Wolfwere"), (901804, "Bearwere"), (1820, "Ratwere"), (1816, "Lionwere"), (901814, "Gatorwere"),
    (4386, "Feral Wolf Form"), (4412, "Dire Wolf Form"), (901808, "Feral Bear Form"), (901818, "Primordial Bear Form"),
    (1812, "Feral Rat Form"), (1817, "Mouse Form"), (1810, "Feral Lion Form"), (1821, "Sabretooth Lion Form"),
    (901811, "Feral Lioness Form"), (901822, "Sabretooth Lioness Form"), (901809, "Feral Gator Form"),
    (901819, "Primordial Gator Form"),
]
# "power of the beast" is what keeps it out of the classes' grants (database.IsWereAbility)
DESC = "This spell grants the power of the beast without changing your form. Remove Illusion ends it."


def power_name(form):
    return (form[:-len(" Form")] if form.endswith(" Form") else form) + " Power"


def has_table(db, name):
    return db.execute("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?", (name,)).fetchone() is not None


def row_of(db, table, where, args):
    cur = db.execute(f"SELECT * FROM {table} WHERE {where}", args)
    r = cur.fetchone()
    return None if r is None else dict(zip([c[0] for c in cur.description], r))


def insert(db, table, row):
    cols = list(row)
    return db.execute(f"INSERT INTO {table} ({', '.join(cols)}) VALUES ({', '.join('?' * len(cols))})",
                      [row[c] for c in cols]).lastrowid


def audit(db, action, table, key, before, after):
    if has_table(db, "gm_audit"):
        db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                      VALUES (?, 1, 'dab', 'tool', '', ?, ?, ?, ?, ?, ?)""",
                   (datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"), action, table,
                    json.dumps(key), None if before is None else json.dumps(before),
                    None if after is None else json.dumps(after),
                    f"[basis:owner jibrish 2027-01-02] were powers; {SOURCE}"))


def note(db, kind, key, value):
    db.execute(f"INSERT INTO {LOG} (kind, rowkey, value) VALUES (?, ?, ?)", (kind, json.dumps(key), value))


def split(s, sep):
    return [x.strip() for x in s.split(sep) if x.strip()]


def apply(db):
    if has_table(db, LOG):
        sys.exit("the powers are in already: --undo first")
    db.execute(f"CREATE TABLE {LOG} (seq INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, rowkey TEXT NOT NULL, "
               "value TEXT NOT NULL DEFAULT '')")
    given, holders, full = 0, set(), 0
    for i, (form, name) in enumerate(FORMS):
        pid, power = FIRST_ID + i, power_name(name)
        pat = row_of(db, "spellpattern", "spellid = ?", (form,))
        eff = row_of(db, "spelleffect", "spellid = ?", (form,))
        if pat is None or eff is None or pat["spellname"].strip() != name:
            sys.exit(f"spell {form} is not {name!r} with its effects here: nothing done")
        taken = db.execute("SELECT spellname FROM spellpattern WHERE spellid = ? OR spellname = ?", (pid, power)).fetchone() \
            or db.execute("SELECT line FROM spelleffect WHERE spellid = ?", (pid,)).fetchone()
        if taken:
            sys.exit(f"{pid} {power!r} is taken ({taken[0]!r}): nothing done")
        pat.update(spellid=pid, spellname=power, spelldesc=DESC)
        eff.update(spellid=pid, source=f"{SOURCE}: spell {form}'s record (jibrish, 2027-01-02)")
        for table, row in (("spellpattern", pat), ("spelleffect", eff)):
            insert(db, table, row)
            audit(db, "insert", table, {"spellid": pid}, None, row)
            note(db, table, pid, "")

        taught = []
        for q, s, spells in db.execute("SELECT questid, step, spells FROM queststeps WHERE spells LIKE ?", (f"%{form}%",)).fetchall():
            if str(form) not in split(spells, ","):
                continue
            after = f"{spells},{pid}"
            db.execute("UPDATE queststeps SET spells = ? WHERE questid = ? AND step = ?", (after, q, s))
            audit(db, "update", "queststeps", {"questid": q, "step": s}, {"spells": spells}, {"spells": after})
            note(db, "queststeps", [q, s], str(pid))
            taught.append(f"quest {q} step {s}")
        for cid, adds, ids in db.execute("SELECT id, adds, add_spells FROM cmcatalog WHERE add_spells LIKE ?", (f"%{form}%",)).fetchall():
            if str(form) not in split(ids, ","):
                continue
            names = split(adds, ";")
            if len(names) != len(split(ids, ",")):
                sys.exit(f"mastery {cid}: {adds!r} and {ids!r} do not pair: nothing done")
            level = names[split(ids, ",").index(str(form))].partition("@")[2]
            entry = f"{power}@{level}" if level else power
            after = {"adds": f"{adds};{entry}", "add_spells": f"{ids},{pid}"}
            db.execute("UPDATE cmcatalog SET adds = ?, add_spells = ? WHERE id = ?", (after["adds"], after["add_spells"], cid))
            audit(db, "update", "cmcatalog", {"id": cid}, {"adds": adds, "add_spells": ids}, after)
            note(db, "cmcatalog", cid, json.dumps([entry, pid]))
            taught.append(f"mastery {cid}")
        if not taught:
            sys.exit(f"nothing teaches {name!r} ({form}) here: nothing done")

        n = 0
        for (sid,) in db.execute("SELECT DISTINCT serverid FROM spells WHERE spellid = ? ORDER BY serverid", (form,)).fetchall():
            used = {o for (o,) in db.execute("SELECT addedorder FROM spells WHERE serverid = ?", (sid,))}
            order = max(used) + 1
            if order >= BOOK:
                order = next((o for o in range(BOOK) if o not in used), None)
            if order is None:
                full += 1
                print(f"  character {sid}: the book is full, {power!r} not given")
                continue
            row = {"serverid": sid, "spellid": pid, "addedorder": order, "onHotBar": 0, "whereonBar": -1, "unk1": 0, "showhide": -1}
            rid = insert(db, "spells", row)
            audit(db, "insert", "spells", {"id": rid}, None, dict(row, id=rid))
            holders.add(sid)
            n += 1
        given += n
        print(f"{pid} {power}: {name}'s figures; taught by {', '.join(taught)}; given to {n}")
    print(f"{len(FORMS)} powers, {given} given to {len(holders)} characters, {full} books full")


def undo(db):
    if not has_table(db, LOG):
        sys.exit("no powers of this tool's here")
    for kind, key, value in db.execute(f"SELECT kind, rowkey, value FROM {LOG} ORDER BY seq DESC").fetchall():
        key = json.loads(key)
        if kind == "queststeps":
            r = row_of(db, kind, "questid = ? AND step = ?", key)
            if r is None:
                continue
            after = ",".join(x for x in split(r["spells"], ",") if x != value)
            db.execute("UPDATE queststeps SET spells = ? WHERE questid = ? AND step = ?", (after, *key))
            audit(db, "update", kind, {"questid": key[0], "step": key[1]}, {"spells": r["spells"]}, {"spells": after})
        elif kind == "cmcatalog":
            entry, pid = json.loads(value)
            r = row_of(db, kind, "id = ?", (key,))
            if r is None:
                continue
            after = {"adds": ";".join(x for x in split(r["adds"], ";") if x != entry),
                     "add_spells": ",".join(x for x in split(r["add_spells"], ",") if x != str(pid))}
            db.execute("UPDATE cmcatalog SET adds = ?, add_spells = ? WHERE id = ?", (after["adds"], after["add_spells"], key))
            audit(db, "update", kind, {"id": key}, {"adds": r["adds"], "add_spells": r["add_spells"]}, after)
        elif kind == "spelleffect":
            r = row_of(db, kind, "spellid = ?", (key,))
            db.execute("DELETE FROM spelleffect WHERE spellid = ?", (key,))
            audit(db, "delete", kind, {"spellid": key}, r, None)
        elif kind == "spellpattern":
            # every copy in a book, those learned since too: no book may name a spell that is gone
            ids = [i for (i,) in db.execute("SELECT id FROM spells WHERE spellid = ?", (key,))]
            for i in ids:
                audit(db, "delete", "spells", {"id": i}, row_of(db, "spells", "id = ?", (i,)), None)
            db.execute("DELETE FROM spells WHERE spellid = ?", (key,))
            if has_table(db, "charbuffs"):  # one still on would stay for good
                db.execute("DELETE FROM charbuffs WHERE spellid = ?", (key,))
            r = row_of(db, kind, "spellid = ?", (key,))
            db.execute("DELETE FROM spellpattern WHERE spellid = ?", (key,))
            audit(db, "delete", kind, {"spellid": key}, r, None)
            print(f"{key} out, from {len(ids)} books")
    db.execute(f"DROP TABLE {LOG}")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--db", default=DEFAULT_DB)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    if not os.path.exists(a.db):
        sys.exit(f"no database {a.db}")
    db = sqlite3.connect(a.db, timeout=30, isolation_level=None)
    try:
        db.execute("BEGIN IMMEDIATE")
        try:
            undo(db) if a.undo else apply(db)
        except BaseException:
            db.execute("ROLLBACK")
            raise
        db.execute("COMMIT" if a.apply or a.undo else "ROLLBACK")
    finally:
        db.close()
    print("written" if a.apply or a.undo else "dry run: nothing written (--apply writes it)")


if __name__ == "__main__":
    main()
