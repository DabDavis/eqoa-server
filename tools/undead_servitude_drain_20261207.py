#!/usr/bin/env python3
"""Undead Servitude (907236) as a drain (jibrish, 2026-12-07, board jib #1244 item 11, #1161; Heirloom petition 4119,
Cucumber: "Im seeing a single 160 heal number"). jibrish's words: "check in era if they stacked, otherwise the damage
impacts the heal"; no era record (it is our buff, tools/undead_servant_20261112.py), so the heal follows the damage.

Its Offensive Proc (F807) was a hit of 80 and a fixed heal of 80, each 100% more on what its bearer debuffed. It becomes
one drain proc: 80, resisted by AR, giving its bearer all it takes (give_pct 100), debuffed_pct 100 kept (proc spells read
it from this build on: workbookmore.go's ProcSpell.DebuffedPct). Max HP and power +300 untouched; the stacking (#1163)
is as it was. Spells are read at the restart.

    undead_servitude_drain_20261207.py --db PATH [--apply | --undo]
"""
import argparse, json, sqlite3, sys, time

SPELL = 907236
WHY = "jib board #1244 item 11 (jibrish 2026-12-07, #1161): Undead Servitude's proc a drain of 80 (AR, all to its bearer, debuffed_pct 100 kept)"
OLD = [{"id": "F808", "type": "Dmg/Heal", "kind": "hp", "amount": -80, "debuffed_pct": 100, "on": "offense", "scope": "target",
        "target_type": "Enemy"},
       {"id": "F809", "type": "Dmg/Heal", "kind": "hp", "amount": 80, "debuffed_pct": 100, "on": "offense", "scope": "self",
        "target_type": "Self"}]
NEW = [{"id": "F808", "type": "Drain", "kind": "drain", "amount": -80, "debuffed_pct": 100, "resist": "ar", "on": "offense",
        "scope": "target", "target_type": "Enemy", "stat": "hp", "give_pct": 100}]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args()
    db = sqlite3.connect(a.db, timeout=30)
    row = db.execute("SELECT effects FROM spelleffect WHERE spellid = ?", (SPELL,)).fetchone()
    if row is None:
        sys.exit(f"no spelleffect {SPELL}")
    eff = json.loads(row[0])
    proc = next((e for e in eff["effects"] if e.get("id") == "F807"), None)
    if proc is None:
        sys.exit("no F807 proc")
    want_from, want_to = (NEW, OLD) if a.undo else (OLD, NEW)
    if proc["procs"] == want_to:
        print("nothing to do: already", "the old form" if a.undo else "a drain")
        return
    if proc["procs"] != want_from:
        sys.exit(f"F807's procs are not as expected: {json.dumps(proc['procs'])}")
    proc["procs"] = want_to
    after = json.dumps(eff, separators=(",", ":"))
    print(f"{SPELL} F807: {json.dumps(want_from)} -> {json.dumps(want_to)}")
    if not (a.apply or a.undo):
        print("(dry run)")
        return
    with db:
        db.execute("UPDATE spelleffect SET effects = ? WHERE spellid = ?", (after, SPELL))
        db.execute("""INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail)
                      VALUES (?, 1, 'dab', 'tool', '', 'update', 'spelleffect', ?, ?, ?, ?)""",
                   (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), json.dumps({"spellid": SPELL}),
                    json.dumps({"effects": row[0]}), json.dumps({"effects": after}), WHY + (" (undo)" if a.undo else "")))
    print("undone" if a.undo else "applied")


if __name__ == "__main__":
    main()
