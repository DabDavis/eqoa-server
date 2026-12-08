#!/usr/bin/env python3
"""Check quest content files (tools/quests/FORMAT.md) against a database.

    python3 tools/quests/check_quests.py --db eqoa.db [file.json ...]

With no files it checks every tools/quests/data/*.json. It checks each file's
shape, the chains (every `requires` names a quest of some file, a group of
alternatives each of its quests, no cycles),
the lengths CLIENT's windows take (handlers/quests.go: a box, which is a line
of what an NPC says, 218 characters, an answer 63, a journal line 127), and,
with --db, every name the
way the game matches one (case and surrounding spaces aside): givers and step
targets in npcs, step and reward items in itempattern or the file's `items`,
reward spells in spellpattern, a kill or loot target that can be attacked
(not npc_type 0x80), the factions a quest asks a standing with or moves in
factions. A quest's `unresolved` must list exactly the names that do not
resolve ("<name> (attackable)" for a target no one can attack). It prints a
summary per file and exits 1 on any error.

The later guides' fields are checked too: factions_required ([faction, min]
or [faction, min, max], -2000..2000), repeatable, unlocks ({"npc", "to"}: a
trip of internal/handlers/waysender.go's routes, a warning when it names none
yet or, with --db, an NPC no row has: an unlock is not a name the quest needs
to be played), a step's rewards.byclass (class ids 0-14, their items and
spells checked as the step's own), a talk, show or give step's choices (at
most six options, each an answer of 63 characters at most; their items and
spells checked) and its choose (the question); a made item's `set` (the
importer's ITEM_SET columns, whole numbers); a quest's classquest event (on
finish, a level 1-60).
"""
import argparse
import collections
import glob
import json
import os
import sqlite3
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import routes as travel  # noqa: E402

KINDS = {'talk', 'show', 'give', 'kill', 'loot', 'reach'}
EVENT_ON = {'accept', 'finish', 'start', 'done'}
# database.QuestEventActions; 'attack' (an NPC near the player turns on it: the step's target unless named) since 2026-11-01
EVENT_DO = {'popup', 'say', 'give', 'spawn', 'attack', 'visual', 'teleport', 'vampire', 'trigger', 'dostep', 'classquest'}
# tools/import_quests.py's ITEM_SET: the columns a made item's `set` may give
ITEM_SET = {'AC', 'HPMAX', 'POWMAX', 'str', 'sta', 'agi', 'dex', 'wis', 'intelligence', 'cha', 'PoT', 'HoT',
            'PR', 'DR', 'FR', 'CR', 'LR', 'AR', 'itemcost', 'levelreq', 'maxhp', 'classuse', 'raceuse', 'lore', 'trade'}
BOX, ANSWER, LINE = 218, 63, 127
TEXT = ('offer', 'accept', 'decline', 'declined', 'started')
FACTION_MIN, FACTION_MAX = -2000, 2000   # entity/faction.go
MAX_CLASS = 14


def fold(s):
    return (s or '').strip().lower()


class Names:
    def __init__(self, path):
        db = sqlite3.connect('file:' + path + '?mode=ro', uri=True)
        self.npc = collections.defaultdict(list)
        for name, t in db.execute('SELECT npc_name, npc_type FROM npcs WHERE npc_name IS NOT NULL'):
            self.npc[fold(name)].append(t or 0)
        self.item = {fold(n) for (n,) in db.execute('SELECT itemname FROM itempattern')}
        self.spell = {fold(n) for (n,) in db.execute('SELECT spellname FROM spellpattern')}
        # the server's own table (none: the factions are not checked)
        self.faction = None
        if db.execute("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'factions'").fetchone()[0]:
            self.faction = {fold(n) for (n,) in db.execute('SELECT name FROM factions')}
        # what a GM trigger spawns open to attack (a boss whose row only talks)
        self.spawned_foe = set()
        if db.execute("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'gmtriggers'").fetchone()[0]:
            for (steps,) in db.execute('SELECT steps FROM gmtriggers'):
                try:
                    for s in json.loads(steps or '[]'):
                        if s.get('do') == 'spawn' and (s.get('hostile') or s.get('attackable')):
                            self.spawned_foe.add(fold(s.get('npc')))
                except (ValueError, AttributeError):
                    pass
        db.close()

    def attackable(self, name):
        return any(t & 0x80 == 0 for t in self.npc.get(fold(name), [])) or fold(name) in self.spawned_foe


class Check:
    def __init__(self, names, routes=None):
        self.names = names
        self.routes = routes   # waysender.go's (npc, to); None: the unlocks' routes not checked
        self.errors = []
        self.warnings = []
        self.misses = {}   # quest key -> what of it does not resolve (with --db), as `unresolved` must list it

    def err(self, where, msg):
        self.errors.append(f'{where}: {msg}')

    def warn(self, where, msg):
        self.warnings.append(f'{where}: {msg}')

    def paragraphs(self, where, field, text, limit):
        # a line a box (handlers/quests.go: sayLines; an offer's paragraph is its lines, the last one the question):
        # a line past a box is cut into more than one
        for line in [l.strip() for l in (text or '').split('\n') if l.strip()]:
            if len(line) > limit:
                self.warn(where, f'a line of {field} is {len(line)} characters (a box takes {limit}: it is cut into more than one)')

    def items_of(self, where, lst):
        out = []
        if not isinstance(lst, list):
            self.err(where, 'items is not a list')
            return out
        for it in lst:
            if not isinstance(it, dict) or not isinstance(it.get('item'), str) or not it['item'].strip():
                self.err(where, f'bad item entry {it!r}')
                continue
            if not isinstance(it.get('count', 1), int) or it.get('count', 1) < 1:
                self.err(where, f"bad count in {it!r}")
            out.append(it['item'])
        return out

    def event(self, where, ev, allowed_on, npcs, items):
        if not isinstance(ev, dict):
            self.err(where, f'event {ev!r} is not an object')
            return
        if ev.get('on') not in allowed_on:
            self.err(where, f"event on {ev.get('on')!r} (here: {sorted(allowed_on)})")
        do = ev.get('do')
        if do not in EVENT_DO:
            self.err(where, f'event does {do!r}')
        if do in ('popup', 'say') and not (ev.get('text') or '').strip():
            self.err(where, f'{do} event without text')
        if do == 'say' or do == 'spawn':
            if not (ev.get('npc') or '').strip():
                self.err(where, f'{do} event without npc')
            else:
                npcs.append(ev['npc'])
        if do == 'give':
            items += self.items_of(where, ev.get('items', []))
        if do == 'popup':
            self.paragraphs(where, 'popup', ev.get('text'), BOX)
        if do == 'trigger' and not (ev.get('trigger') or '').strip():
            self.err(where, 'trigger event without trigger')
        if do == 'classquest':
            # the player's own city class quest of that level finished too: a quest's, on its finish
            lv = ev.get('level')
            if allowed_on != {'accept', 'finish'} or ev.get('on') != 'finish':
                self.err(where, "a classquest event is a quest's, on its finish")
            if not isinstance(lv, int) or isinstance(lv, bool) or not 1 <= lv <= 60:
                self.err(where, f'classquest event with level {lv!r} (1-60)')

    def quest(self, fname, q, file_items):
        key = q.get('key', '?')
        where = f'{fname} {key}'
        for f in ('key', 'name', 'giver'):
            if not isinstance(q.get(f), str) or not q[f].strip():
                self.err(where, f'{f} missing')
        if isinstance(q.get('key'), str) and any(ch.isspace() for ch in q['key']):
            self.err(where, 'the key has a space in it (the server reads a key off the quest\'s source up to a space)')
        for f in ('classes', 'races', 'requires', 'steps', 'unresolved', 'factions_required', 'unlocks'):
            if not isinstance(q.get(f, []), list):
                self.err(where, f'{f} is not a list')
        for r in q.get('requires', []) if isinstance(q.get('requires', []), list) else []:
            group = r if isinstance(r, list) else [r]
            if not group or not all(isinstance(k, str) and k.strip() for k in group):
                self.err(where, f'requires {r!r}: a key, or a list of keys any one of which will do')
        if not isinstance(q.get('repeatable', False), bool):
            self.err(where, f"repeatable {q.get('repeatable')!r} is not true or false")
        factions = []
        for fr in q.get('factions_required', []) if isinstance(q.get('factions_required', []), list) else []:
            ok = isinstance(fr, list) and len(fr) in (2, 3) and isinstance(fr[0], str) and fr[0].strip() and \
                all(isinstance(v, int) and not isinstance(v, bool) and FACTION_MIN <= v <= FACTION_MAX for v in fr[1:])
            if not ok or (len(fr) == 3 and fr[2] < fr[1]):
                self.err(where, f'factions_required {fr!r} is not [faction, min] or [faction, min, max] '
                                f'({FACTION_MIN}..{FACTION_MAX}, min not above max)')
            else:
                factions.append(fr[0])
        for u in q.get('unlocks', []) if isinstance(q.get('unlocks', []), list) else []:
            if not isinstance(u, dict) or not isinstance(u.get('npc'), str) or not u['npc'].strip() \
                    or not isinstance(u.get('to'), str) or not u['to'].strip():
                self.err(where, f'unlock {u!r} is not {{"npc", "to"}}')
                continue
            if self.names and fold(u['npc']) not in self.names.npc:
                self.warn(where, f"it unlocks {u['npc']!r}'s trip to {u['to']!r}, and no NPC is named {u['npc']!r}")
            if self.routes is not None and travel.route_of(u['npc'], u['to'], self.routes) is None:
                theirs = [r[1] for r in self.routes if travel.npc_key(r[0]) == travel.npc_key(u['npc'])]
                self.warn(where, f"it unlocks {u['npc']!r}'s trip to {u['to']!r}, which is no route of waysender.go yet"
                                 + (f" (its routes: {', '.join(theirs)})" if theirs else ' (it has no routes)'))
        for c in q.get('classes', []):
            if not isinstance(c, int) or not 0 <= c <= 14:
                self.err(where, f'class {c!r}')
        # 0-10 the game's races and the froglok (a race of the server's takes them as the race it passes as), 11-52 a
        # race of racedefs by its own id, that race alone (entity.FirstCustomRace, LastCustomRace)
        for r in q.get('races', []):
            if not isinstance(r, int) or isinstance(r, bool) or not 0 <= r <= 52:
                self.err(where, f'race {r!r} (0-10 the game\'s, 11-52 a race of racedefs)')
        lo, hi = q.get('minlevel', 1), q.get('maxlevel', 60)
        if not (isinstance(lo, int) and isinstance(hi, int) and 1 <= lo <= hi <= 60):
            self.err(where, f'levels {lo!r}..{hi!r}')
        for f in TEXT:
            if not isinstance(q.get(f, ''), str):
                self.err(where, f'{f} is not text')
        self.paragraphs(where, 'offer', q.get('offer'), BOX)
        self.paragraphs(where, 'declined', q.get('declined'), BOX)
        self.paragraphs(where, 'started', q.get('started'), BOX)
        for f in ('accept', 'decline'):
            if len((q.get(f) or '').strip()) > ANSWER:
                self.warn(where, f'{f} is longer than an answer ({ANSWER})')
        npcs, items, spells, unattackable = [q.get('giver', '')], [], [], []
        steps = q.get('steps') or []
        if not steps:
            self.err(where, 'no steps')
        for i, st in enumerate(steps, 1):
            sw = f'{where} step {i}'
            if not isinstance(st, dict):
                self.err(sw, 'not an object')
                continue
            kind = st.get('kind')
            if kind not in KINDS:
                self.err(sw, f'kind {kind!r}')
                continue
            if kind != 'reach':
                if not (st.get('target') or '').strip():
                    self.err(sw, 'no target')
                else:
                    npcs.append(st['target'])
                    if kind in ('kill', 'loot') and self.names and fold(st['target']) in self.names.npc \
                            and not self.names.attackable(st['target']):
                        unattackable.append(st['target'])
            if kind in ('show', 'loot') and not st.get('items'):
                self.err(sw, f'{kind} without items')
            if kind == 'give' and not st.get('items') and not st.get('tunar'):
                self.err(sw, 'give without items or tunar')
            if kind == 'loot' and len(st.get('items', [])) != 1:
                self.err(sw, 'loot takes one item')
            items += self.items_of(sw, st.get('items', []))
            if kind in ('kill', 'loot') and (not isinstance(st.get('count', 1), int) or st.get('count', 1) < 1):
                self.err(sw, f"count {st.get('count')!r}")
            if kind == 'loot':
                c = st.get('chance')
                if not isinstance(c, (int, float)) or not 0 < c <= 1:
                    self.err(sw, f'chance {c!r}')
                if st.get('items') and st['items'][0].get('count', 1) != st.get('count', 1):
                    self.warn(sw, 'loot count and item count differ')
            if kind == 'reach':
                for f in ('world', 'x', 'y', 'z', 'radius'):
                    if not isinstance(st.get(f), (int, float)):
                        self.err(sw, f'reach without {f}')
            if not isinstance(st.get('tunar', 0), int) or st.get('tunar', 0) < 0:
                self.err(sw, f"tunar {st.get('tunar')!r}")
            if not (st.get('journal') or '').strip():
                self.err(sw, 'no journal line')
            elif len(st['journal'].strip()) > LINE:
                self.warn(sw, f'journal line is {len(st["journal"].strip())} characters (the journal takes {LINE})')
            for f in ('says', 'waiting', 'notyet', 'reminder'):
                self.paragraphs(sw, f, st.get(f), BOX)
            rw = st.get('rewards')
            if rw is not None:
                if not isinstance(rw, dict):
                    self.err(sw, 'rewards is not an object')
                else:
                    for f in ('xp', 'tunar'):
                        if not isinstance(rw.get(f, 0), int) or rw.get(f, 0) < 0:
                            self.err(sw, f'reward {f} {rw.get(f)!r}')
                    items += [i for i in rw.get('items', []) if isinstance(i, str)]
                    spells += [s for s in rw.get('spells', []) if isinstance(s, str)]
                    for fct in rw.get('factions', []):
                        if not (isinstance(fct, list) and len(fct) == 2 and isinstance(fct[0], str) and isinstance(fct[1], int)):
                            self.err(sw, f'faction {fct!r}')
                        else:
                            factions.append(fct[0])
                    bc = rw.get('byclass', {})
                    if not isinstance(bc, dict):
                        self.err(sw, 'rewards.byclass is not an object of class ids')
                        bc = {}
                    for ck, cr in bc.items():
                        cw = f'{sw} rewards for class {ck}'
                        if not (isinstance(ck, str) and ck.strip().isdigit() and 0 <= int(ck) <= MAX_CLASS):
                            self.err(cw, f'{ck!r} is no class id (0 Warrior ... {MAX_CLASS} Alchemist)')
                        if not isinstance(cr, dict):
                            self.err(cw, 'not an object')
                            continue
                        for f in ('xp', 'tunar'):
                            if not isinstance(cr.get(f, 0), int) or cr.get(f, 0) < 0:
                                self.err(cw, f'{f} {cr.get(f)!r}')
                        for f in ('items', 'spells'):
                            if not isinstance(cr.get(f, []), list) or not all(isinstance(v, str) and v.strip() for v in cr.get(f, [])):
                                self.err(cw, f'{f} is not a list of names')
                        unknown = set(cr) - {'items', 'spells', 'xp', 'tunar'}
                        if unknown:
                            self.err(cw, f'gives {sorted(unknown)} (items, spells, xp and tunar are read)')
                        items += [i for i in cr.get('items', []) if isinstance(i, str)]
                        spells += [s for s in cr.get('spells', []) if isinstance(s, str)]
            ch = st.get('choices', [])
            if not isinstance(ch, list):
                self.err(sw, 'choices is not a list')
                ch = []
            if ch and kind not in ('talk', 'show', 'give'):
                self.err(sw, f'a {kind} step asks no choice (talk, show and give steps do)')
            if len(ch) > 6:
                self.err(sw, f'{len(ch)} choices: the client shows 6')
            if not isinstance(st.get('choose', ''), str):
                self.err(sw, 'choose is not text')
            elif len((st.get('choose') or '').strip()) > 127:
                self.warn(sw, 'choose is longer than a question (127)')
            for k, o in enumerate(ch, 1):
                ow = f'{sw} option {k}'
                if not isinstance(o, dict):
                    self.err(ow, 'not an object')
                    continue
                if not isinstance(o.get('answer'), str) or not o['answer'].strip():
                    self.err(ow, 'no answer')
                elif len(o['answer'].strip()) > ANSWER:
                    self.err(ow, f'the answer is longer than {ANSWER} characters')
                if not isinstance(o.get('says', ''), str) or not isinstance(o.get('stay', False), bool):
                    self.err(ow, 'says is not text or stay not true or false')
                unknown = set(o) - {'answer', 'says', 'stay', 'rewards'}
                if unknown:
                    self.err(ow, f'has {sorted(unknown)} (answer, says, stay and rewards are read)')
                orw = o.get('rewards', {})
                if not isinstance(orw, dict) or set(orw) - {'items', 'spells', 'xp', 'tunar'}:
                    self.err(ow, 'rewards is not {items, spells, xp, tunar}')
                    continue
                for f in ('xp', 'tunar'):
                    if not isinstance(orw.get(f, 0), int) or orw.get(f, 0) < 0:
                        self.err(ow, f'{f} {orw.get(f)!r}')
                for f in ('items', 'spells'):
                    if not isinstance(orw.get(f, []), list) or not all(isinstance(v, str) and v.strip() for v in orw.get(f, [])):
                        self.err(ow, f'{f} is not a list of names')
                items += [i for i in orw.get('items', []) if isinstance(i, str)]
                spells += [x for x in orw.get('spells', []) if isinstance(x, str)]
            for ev in st.get('events', []):
                self.event(sw, ev, {'start', 'done', 'near'}, npcs, items)
        for ev in q.get('events', []):
            self.event(where, ev, {'accept', 'finish'}, npcs, items)
        if not any('rewards' in st for st in steps if isinstance(st, dict)):
            self.warn(where, 'no rewards on any step')
        if self.names:
            missing = []
            for n in npcs:
                if n and fold(n) not in self.names.npc:
                    missing.append(n)
            for n in items:
                if fold(n) not in self.names.item and fold(n) not in file_items:
                    missing.append(n)
            for n in spells:
                if fold(n) not in self.names.spell:
                    missing.append(n)
            if self.names.faction is not None:
                missing += [n for n in factions if fold(n) not in self.names.faction]
            # a talker the quest itself spawns hostile is attackable: the copy loses the NPC bit (handlers/questevents.go)
            spawned = {fold(e.get('npc')) for st in steps if isinstance(st, dict) for e in (st.get('events') or [])
                       if isinstance(e, dict) and e.get('do') == 'spawn' and e.get('hostile')}
            missing += [f'{n} (attackable)' for n in unattackable if fold(n) not in spawned]
            self.misses[key] = missing
            want = {fold(m) for m in missing}
            have = {fold(u) for u in q.get('unresolved', [])}
            for m in sorted(want - have):
                self.err(where, f'{m!r} does not resolve and is not in unresolved')
            for u in sorted(have - want):
                self.err(where, f'unresolved {u!r} resolves')
        # every quest it names, a group's each (the chain's edges)
        reqs = q.get('requires', []) if isinstance(q.get('requires', []), list) else []
        return [k for r in reqs for k in (r if isinstance(r, list) else [r]) if isinstance(k, str)]

    def file(self, path, all_keys):
        fname = os.path.basename(path)
        try:
            doc = json.load(open(path))
        except (OSError, ValueError) as e:
            self.err(fname, f'cannot read: {e}')
            return None
        if not isinstance(doc, dict) or not isinstance(doc.get('quests'), list):
            self.err(fname, 'not a quest file (no quests list)')
            return None
        if not (doc.get('city') or '').strip():
            self.err(fname, 'no city')
        file_items = set()
        for it in doc.get('items', []):
            if not isinstance(it, dict) or not (it.get('name') or '').strip():
                self.err(fname, f'bad item {it!r}')
                continue
            if self.names and fold(it['name']) in self.names.item:
                self.warn(fname, f"item {it['name']!r} already exists in itempattern")
            if not (it.get('like') or '').strip():
                self.err(fname, f"item {it['name']!r} has no like")
            elif self.names and fold(it['like']) not in self.names.item:
                self.err(fname, f"item {it['name']!r}: like {it['like']!r} is not an item")
            sets = it.get('set', {})
            if not isinstance(sets, dict):
                self.err(fname, f"item {it['name']!r}: set is not an object of columns")
            else:
                for col, v in sets.items():
                    if col not in ITEM_SET or not isinstance(v, int) or isinstance(v, bool):
                        self.err(fname, f"item {it['name']!r}: set {col!r}: {v!r} (whole numbers for {', '.join(sorted(ITEM_SET))})")
            file_items.add(fold(it['name']))
        for q in doc['quests']:
            k = q.get('key')
            if k in all_keys:
                self.err(fname, f'key {k!r} is used twice')
            all_keys[k] = (fname, q)
        return doc, file_items


def main():
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument('--db', help='the database to resolve names in (read only)')
    ap.add_argument('files', nargs='*')
    a = ap.parse_args()
    files = a.files or sorted(glob.glob(os.path.join(os.path.dirname(os.path.abspath(__file__)), 'data', '*.json')))
    if not files:
        print('no quest files')
        return 1
    ck = Check(Names(a.db) if a.db else None, travel.travel_routes())
    if ck.routes is None:
        print(f'warning: no routes read from {travel.WAYSENDER}: the unlocks\' routes are not checked')
    all_keys, docs = {}, []
    for f in files:
        got = ck.file(f, all_keys)
        if got:
            docs.append((f, got[0], got[1]))
    graph = {}
    for f, doc, fitems in docs:
        for q in doc['quests']:
            graph[q.get('key')] = ck.quest(os.path.basename(f), q, fitems)
    for k, reqs in graph.items():
        for r in reqs:
            if r not in graph:
                ck.err(k, f'requires {r!r}, which no file has')
    state = {}

    def visit(k, path):
        if state.get(k) == 1:
            ck.err(k, 'requires chain loops: ' + ' -> '.join(path + [k]))
            return
        if state.get(k) == 2:
            return
        state[k] = 1
        for r in graph.get(k, []):
            if r in graph:
                visit(r, path + [k])
        state[k] = 2

    for k in graph:
        visit(k, [])
    for f, doc, _ in docs:
        qs = doc['quests']
        whole = sum(1 for q in qs if not q.get('unresolved'))
        un = collections.Counter(u for q in qs for u in q.get('unresolved', []))
        print(f"{os.path.basename(f)}: {len(qs)} quests, {whole} resolve fully, "
              f"{len(un)} unresolved names{': ' + ', '.join(sorted(un)) if un else ''}")
    for w in ck.warnings:
        print('warning:', w)
    for e in ck.errors:
        print('ERROR:', e)
    print(f'{len(ck.errors)} errors, {len(ck.warnings)} warnings')
    return 1 if ck.errors else 0


if __name__ == '__main__':
    sys.exit(main())
