#!/usr/bin/env python3
"""Check, install or undo the temporary Icetomb relic item pattern."""

import argparse
import json
import sqlite3
from pathlib import Path


LOG = "icetomb_relic_install_log"


def has_table(db, table):
    return db.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name=?", (table,)).fetchone() is not None


def audit(db, actor_account, before, after):
    if not has_table(db, "gm_audit"):
        return
    actor = db.execute("SELECT username FROM accountinfo WHERE accountid=? AND acctlevel>0", (actor_account,)).fetchone()
    if actor is None:
        raise ValueError("provide the operator's GM account ID with --actor-account")
    row = after if after is not None else before
    entry = db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
        VALUES (strftime('%Y-%m-%dT%H:%M:%SZ','now'), ?, ?, 'tool', '', ?, 'itempattern', ?, ?, ?, ?)""",
        (actor_account, actor["username"], "insert" if after is not None else "delete",
         json.dumps({"patternid": row["patternid"]}), json.dumps(before, sort_keys=True) if before is not None else None,
         json.dumps(after, sort_keys=True) if after is not None else None,
         "[basis:owner Icetomb Heirloom] tools/icetomb_relic.py"))
    return entry.lastrowid


def install(db, relic, apply, actor_account=None):
    # Keep the stock sword's icon and item encoding. Remove the donor's
    # restrictions, stats and procs from the temporary encounter tool.
    row = db.execute(
        "SELECT * FROM itempattern WHERE patternid = ?", (relic["source_pattern"],)
    ).fetchone()
    if row is None or row["equipslot"] != 14 or row["weapondamage"] <= 0:
        raise ValueError("the recipe's source item must be an ordinary one-handed weapon")
    values = dict(row)
    del values["patternid"]
    values.update(
        itemname=relic["name"],
        model=relic["model"],
        equipslot=15,
        itemdesc="Equip and strike the Named King's ice. The sword belongs to this encounter.",
        itemcost=0,
        trade=1,
        rent=0,
        levelreq=1,
        raceuse=0,
        classuse=0,
        maxstack=1,
        maxhp=1000,
        weapondamage=1,
        lore=1,
        duration=0,
        craft=0,
    )
    for column, value in list(values.items()):
        if column.lower() in {
            "str", "sta", "agi", "wis", "dex", "cha", "intelligence", "hpmax", "powmax",
            "pot", "hot", "ac", "pr", "dr", "fr", "cr", "lr", "ar", "weaponproc", "fish",
        }:
            values[column] = None
    existing = db.execute(
        "SELECT * FROM itempattern WHERE itemname = ?", (relic["name"],)
    ).fetchall()
    if existing:
        if len(existing) != 1 or any(existing[0][k] != v for k, v in values.items()):
            raise ValueError("the relic's name is used by a different item")
        print(f"Already installed as pattern {existing[0]['patternid']}.")
        return
    if not apply:
        print(f"Would add {relic['name']} with model {relic['model'] & 0xFFFFFFFF:#010x}.")
        return
    names = ", ".join(f'"{column.replace(chr(34), chr(34) * 2)}"' for column in values)
    params = ", ".join("?" for _ in values)
    result = db.execute(f"INSERT INTO itempattern ({names}) VALUES ({params})", list(values.values()))
    pattern = result.lastrowid
    after = dict(db.execute("SELECT * FROM itempattern WHERE patternid=?", (pattern,)).fetchone())
    db.execute(f"""CREATE TABLE IF NOT EXISTS {LOG} (
        seq INTEGER PRIMARY KEY, patternid INTEGER NOT NULL, snapshot TEXT NOT NULL,
        undone INTEGER NOT NULL DEFAULT 0)""")
    db.execute(f"INSERT INTO {LOG} (patternid, snapshot) VALUES (?, ?)", (pattern, json.dumps(after, sort_keys=True)))
    audit_id = audit(db, actor_account, None, after)
    print(f"Installed {relic['name']} as pattern {pattern}." + (f" Audit {audit_id}." if audit_id else ""))


def undo(db, relic, actor_account=None):
    if not has_table(db, LOG):
        print("No active install recorded.")
        return
    entries = db.execute(f"SELECT seq, patternid, snapshot FROM {LOG} WHERE undone=0 ORDER BY seq DESC").fetchall()
    for entry in entries:
        saved = json.loads(entry["snapshot"])
        if saved["itemname"] != relic["name"]:
            continue
        pattern = entry["patternid"]
        current = db.execute("SELECT * FROM itempattern WHERE patternid=?", (pattern,)).fetchone()
        if current is None or dict(current) != saved:
            raise ValueError(f"pattern {pattern} changed since install")
        if has_table(db, "charinventory") and db.execute("SELECT 1 FROM charinventory WHERE patternid=? LIMIT 1", (pattern,)).fetchone():
            raise ValueError(f"pattern {pattern} is still in an inventory")
        db.execute("DELETE FROM itempattern WHERE patternid=?", (pattern,))
        db.execute(f"UPDATE {LOG} SET undone=1 WHERE seq=?", (entry["seq"],))
        audit_id = audit(db, actor_account, saved, None)
        print(f"Removed pattern {pattern}." + (f" Audit {audit_id}." if audit_id else ""))
        return
    print("No active install recorded.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--db", required=True, type=Path, help="SQLite database path")
    parser.add_argument(
        "--recipe", type=Path,
        default=Path(__file__).parent / "worlds" / "icetomb.json",
    )
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--apply", action="store_true")
    mode.add_argument("--undo", action="store_true")
    parser.add_argument("--actor-account", type=int, help="GM account ID for writes on databases with GM auditing")
    args = parser.parse_args()
    recipe = json.loads(args.recipe.read_text(encoding="utf-8"))
    if recipe["world"] != 20 or recipe["dungeons"][0]["via"] not in ("Heroic Raids", "Test Heroic Raids"):
        parser.error("expected a world-20 Heroic Raids recipe")
    relic = recipe["dungeons"][0]["icetomb"]["raid"]["relic_item"]
    write = args.apply or args.undo
    db = sqlite3.connect(args.db.resolve().as_uri() + ("?mode=rw" if write else "?mode=ro"), uri=True)
    try:
        db.row_factory = sqlite3.Row
        db.execute("PRAGMA foreign_keys=ON")
        with db:
            if write:
                db.execute("BEGIN IMMEDIATE")
            if args.undo:
                undo(db, relic, args.actor_account)
            else:
                install(db, relic, args.apply, args.actor_account)
    except (ValueError, sqlite3.DatabaseError) as exc:
        parser.exit(1, f"Icetomb relic: {exc}\n")
    finally:
        db.close()


if __name__ == "__main__":
    main()
