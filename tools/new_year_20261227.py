#!/usr/bin/env python3
"""The New Year's ball drop at Muniel's Tea Garden in Freeport (jibrish, 2026-12-27: "a NYT style ball drop in freeport ...
right in the middle of muniels tea garden with the ball and the rod coming out of the top from the spot dead middle").

Rows only, all of season "New Year", which this makes OFF: turn it on in the panel (Seasons) when the server and the client
that draw the show are out. A keep restart makes the new NPCs stand (they are read at the start).

 - newyearshow: the show (handlers/newyear.go): its rod's foot at the lamp in the garden's middle, the ball's travel over the
   roof, eighteen places the fireworks go up from, and eight signs of lamps (four on the roof round the court, one on each
   outer wall) that show the clock.
 - lighttemplates, lightstrings: the rod (boxes) and its running lights, lights along the roof's two edges, strings from the
   rod to the roof's corners, and lettering on the walls. A client from before the show draws all of these.
 - itempattern, norentvanish: three fireworks and the champagne (handlers/partyitems.go finds them by name), NO RENT,
   gone at a logout. Refused where another record holds an id.
 - quests, queststeps, itempattern, itemeffect: Muniel's four quests, the Party Poppers and the costume draughts
   (handlers/partypopper.go); no experience, tunar, faction or marks. Offered only while the season is on.
 - npcs, npcitem, npcseason, npcmove, npcaggro: three gnome vendors who sell all four, a gnome timekeeper who tells how long
   until the next midnight, and four launchers in the street and
   four gnome apprentices in the court that set the visuals off for a client that draws no show (a PS2).

The garden (TUNARIA.ESF zone 109, measured off the disc): its lamp 0x58DAEBFB at (23416.69, 56.06, 19635.22); the building
turned 19.95 degrees; the court's opening 41 by 45, its rim at y 80; the eaves 62 by 79 at y 74.

A report by default; --apply in one transaction, a gm_audit line a row, logged in new_year_1227_log; a second --apply adds
only what is missing; --undo takes back exactly what it wrote (a row changed since, or an item someone holds, is left).

    python3 -E -s tools/new_year_20261227.py --db eqoa.db [--apply | --undo]
"""
import argparse
import json
import math
import re
import sqlite3
import sys
import time

LOG, SRC, SEASON = "new_year_1227_log", "new-year-2027", "New Year"
DETAIL = "[basis:owner jibrish 2026-12-27] the New Year's ball drop at Muniel's Tea Garden; tools/new_year_20261227.py"
LAMP = (23416.69, 56.06, 19635.22)
TURN = math.radians(19.9465)
LOW, HIGH, TOP = 37.0, 78.0, 84.0  # the ball's middle at the bottom and the top, and the rod's top, over the foot
RIM, EAVE = 80.2, 74.2
INNER, OUTER = (20.7, 22.7), (31.2, 39.7)  # half the court's rim and the eaves, along the building's own two ways
LETTER = {  # five columns, the low bit the top row
    "H": (0x7F, 8, 8, 8, 0x7F), "A": (0x7E, 0x11, 0x11, 0x11, 0x7E), "P": (0x7F, 9, 9, 9, 6), "Y": (7, 8, 0x70, 8, 7),
    "N": (0x7F, 4, 8, 0x10, 0x7F), "E": (0x7F, 0x49, 0x49, 0x49, 0x41), "W": (0x3F, 0x40, 0x38, 0x40, 0x3F),
    "R": (0x7F, 9, 0x19, 0x29, 0x46), "2": (0x42, 0x61, 0x51, 0x49, 0x46), "0": (0x3E, 0x51, 0x49, 0x45, 0x3E),
    "7": (1, 0x71, 9, 5, 3), " ": (0, 0, 0, 0, 0)}


def at(u, w, y):
    """A world place from the building's own ways: u and w from the lamp, y the world's."""
    c, s = math.cos(TURN), math.sin(TURN)
    return [round(LAMP[0] + u * c - w * s, 3), round(y, 3), round(LAMP[2] + u * s + w * c, 3)]


def yaw(u, w):
    """The way (u, w) points, degrees, 0 toward +z."""
    x, _, z = at(u, w, 0)
    return round(math.degrees(math.atan2(x - LAMP[0], z - LAMP[2])), 2)


def ring(half, y, step):
    a, b = half
    out, corners = [], [(-a, -b), (a, -b), (a, b), (-a, b)]
    for i, (u, w) in enumerate(corners):
        nu, nw = corners[(i + 1) % 4]
        n = max(1, round(math.hypot(nu - u, nw - w) / step))
        out += [at(u + (nu - u) * k / n, w + (nw - w) * k / n, y) for k in range(n)]
    return out


def line(a, b, n, sag=0.0):
    return [[round(p + (q - p) * k / n - (sag * math.sin(math.pi * k / n) if i == 1 else 0), 3) for i, (p, q) in enumerate(zip(a, b))]
            for k in range(n + 1)]


def wall_text(text, side, along, y, dot):
    """Lamps spelling text on an outer wall: side (u, w) the way it faces, along where its middle is, y its foot."""
    pts, wide = [], (6 * len(text) - 1) * dot
    su, sw = side
    ru, rw = sw, -su  # a reader's right hand
    base = (OUTER[0] + 0.35) if su else (OUTER[1] + 0.35)
    for i, ch in enumerate(text):
        for cx, bits in enumerate(LETTER[ch]):
            for r in range(7):
                if bits >> r & 1:
                    o = along + (i * 6 + cx) * dot - wide / 2
                    pts.append(at(su * base + ru * o, sw * base + rw * o, y + (6 - r) * dot))
    return pts


def show():
    signs = []
    for u, w in ((1, 0), (-1, 0), (0, 1), (0, -1)):
        x, y, z = at(u * INNER[0], w * INNER[1], RIM + 4.6)
        signs.append([x, y, z, yaw(u, w), 30, 8])
    for (u, w), o in (((1, 0), -26), ((-1, 0), -26), ((0, 1), -18), ((0, -1), -18)):
        x, y, z = at(u * (OUTER[0] + 0.4) + w * o, w * (OUTER[1] + 0.4) - u * o, 69.4)
        signs.append([x, y, z, yaw(u, w), 20, 8])
    spots = []
    for i in range(18):  # round the building's walls, for those in the court, and farther out, for those in the streets
        a = math.tau * i / 9 + (i // 9) * 0.35
        ru, rw = (27, 32) if i < 9 else (66, 72)
        spots.append(at(ru * math.cos(a), rw * math.sin(a), 56 + (18 if i < 9 else 0)))
    return {"season": SEASON, "world": 0, "x": LAMP[0], "y": LAMP[1], "z": LAMP[2], "low": LOW, "high": HIGH, "radius": 170,
            "spots": json.dumps(spots), "signs": json.dumps(signs), "note": "Muniel's Tea Garden, Freeport", "source": SRC}


TEMPLATES = [  # name, colors, effect, period, size, bright, cord, cord_width, note
    ("New Year rod", "FFFFFF, 9AD0FF", "chase", 2.0, 1.5, 1.3, "none", 0.06, "running up the ball's rod"),
    ("New Year gold", "FFC848", "chase", 2.4, 1.1, 1.0, "6A5420", 0.07, "round the court's rim"),
    ("New Year eaves", "FF3A5A, 3A9BFF, FFD040, B060FF, 40E090", "twinkle", 1.8, 1.3, 1.0, "202020", 0.07, "along the eaves"),
    ("New Year canopy", "FFE2A0, FFFFFF", "twinkle", 3.0, 0.8, 0.9, "303030", 0.05, "from the rod to the roof's corners"),
    ("New Year letters", "FFD860", "steady", 1.0, 0.62, 1.0, "none", 0.06, "HAPPY NEW YEAR on the long walls"),
    ("New Year year", "FF4FA0, 6AB8FF", "alternate", 2.0, 1.0, 1.0, "none", 0.06, "2027 on the short walls"),
]


def strings():
    x, y, z = LAMP
    rod = []
    h = y - 0.1
    while h < y + TOP - 0.01:
        tall = min(10.0, y + TOP - h)
        rod.append({"at": [x, round(h, 2), z], "size": [0.8, round(tall, 2), 0.8], "yaw": round(-math.degrees(TURN), 1), "color": "B8C0CC"})
        h += tall
    # its collar and its cap, and the stand round the lamp
    rod.append({"at": [x, round(y + LOW - 5.6, 2), z], "size": [2.2, 0.7, 2.2], "yaw": 25, "color": "E0B040"})
    rod.append({"at": [x, round(y + TOP, 2), z], "size": [1.5, 1.0, 1.5], "yaw": 25, "color": "E0B040"})
    rod.append({"at": [x, round(y - 0.05, 2), z], "size": [2.4, 0.9, 2.4], "yaw": round(-math.degrees(TURN), 1), "color": "E0B040"})
    out = [("", "presents", {"boxes": rod}, "the ball's rod")]
    for o in ((0.55, 0), (-0.55, 0)):
        out.append(("New Year rod", "path", {"points": line(at(*o, y + 3), at(*o, y + TOP), 40)}, "the rod's lights"))
    gold, eave = ring(INNER, RIM, 1.7), ring(OUTER, EAVE, 2.7)
    out.append(("New Year gold", "path", {"points": gold + gold[:1]}, "the court's rim"))
    out.append(("New Year eaves", "path", {"points": eave + eave[:1]}, "the eaves"))
    for u, w in ((1, 1), (1, -1), (-1, 1), (-1, -1), (1, 0), (-1, 0), (0, 1), (0, -1)):
        out.append(("New Year canopy", "path", {"points": line(at(0, 0, y + 30), at(u * INNER[0], w * INNER[1], RIM), 16, 2.0)}, "over the court"))
    for side in ((1, 0), (-1, 0)):
        out.append(("New Year letters", "points", {"points": wall_text("HAPPY NEW YEAR", side, 12, 67.6, 0.56)}, "the long walls"))
    for side in ((0, 1), (0, -1)):
        out.append(("New Year year", "points", {"points": wall_text("2027", side, 11, 66.2, 1.0)}, "the short walls"))
    return out


ITEMS = [  # id, name, price, icon, stack, words
    (993900, "Dragonfire Rocket", 100, 209763529, 50, "Use it to breathe a dragon's fire and send a rocket up in red and gold. Vanishes when you log out."),
    (993901, "Frostbreath Rocket", 100, -649479524, 50, "Use it to breathe a dragon's frost and send a rocket up in glittering ice. Vanishes when you log out."),
    (993902, "Venombreath Rocket", 100, -1192765124, 50, "Use it to breathe a dragon's venom and send a rocket up in poison green. Vanishes when you log out."),
    (993903, "New Year's Champagne", 250, 1778128471, 20, "Drink it and the room sways for ten seconds a glass. Vanishes when you log out."),
]
# the quest's (handlers/partypopper.go finds them by name); gone at a logout but Muniel's own, which is LORE and NO TRADE
QUEST_ITEMS = [  # id, name, icon, stack, words, line
    (993904, "Party Popper", 209763529, 50, "Target another player and use it to shower them in confetti. Vanishes when you log out.", ""),
    (993905, "Muniel's Party Popper", 209763529, 1, "A gift from Muniel to the Life of the Party. It never runs out. Target another player and use it.", ""),
] + [(993906 + i, "Costume Draught: " + n, 1778128471, 5, "Drink it to wear another shape for ten minutes. Vanishes when you log out.", f"Self, Illusion: {n}, 10min")
     for i, n in enumerate(("Owl", "Brownie", "Marionette", "Gelatinous Cube"))]
KEPT = {993905}
QUEST = 110290  # and the three after it


def asked(words):
    """An offer, its last question on a line of its own: the box with the answers holds 127 characters."""
    return re.sub(r'(?<=[.!?]) (?=[^.!?]*\?$)', '\n', words)


def T(who, journal, says, answer="", **more):
    return {"kind": "talk", "target": who, "journal": journal, "says": says, "answer": answer, **more}


QUESTS = [  # name, requires, offer, accept, started, steps
    ("Last Call at the Tea Garden", "",
     "%p! Thank the stars. I agreed to host one quiet evening of tea, and now half of Tunaria is coming to ring in the new year. Will you help me get ready?",
     "You can count on me.", "Bless you! First, my teamasters and that champagne gnome are at war over the drinks. Go hear them out: Ree and Yismay up here, and Popp Corkwick by the lamp.", [
        T("Teamaster Ree", "Hear out Teamaster Ree on the drinks, upstairs at Muniel's Tea Garden, north side.", "Champagne? In a TEA garden? What is next, a boat in the bath house? Tell Muniel it is tea or I walk. Slowly, carrying a hot kettle.", "What should we serve tonight?", anyorder=1),
        T("Teamaster Yismay", "Hear out Teamaster Yismay on the drinks, upstairs at Muniel's Tea Garden, south side.", "I have steeped a midnight blend for nine days, %p. NINE. If one cork pops near it, I will weep into the pot, and then it will be salty.", "What should we serve tonight?", anyorder=1),
        T("Popp Corkwick", "Hear out Popp Corkwick on the drinks, by the lamp in the middle of Muniel's Tea Garden.", "Tea is for mornings and apologies! Midnight wants BUBBLES! I already opened forty bottles, so really this is about not being wasteful.", "What should we serve tonight?", anyorder=1),
        T("Muniel", "Tell Muniel, upstairs on the north side, what the party should drink.", "", "", choices=json.dumps({"ask": "Well? What will it be?", "options": [
            {"answer": "Tea. It is a tea garden.", "says": "A person of culture! Popp will sulk, but Popp is small, and so are the sulks. Now, the fireworks. Fizz set four launchers round the garden and swears they are mostly safe. Please go and check the word mostly."},
            {"answer": "Champagne! It is New Year's Eve!", "says": "Oh, very well. I shall hide the good cups and warn Yismay gently, from a distance. Now, the fireworks. Fizz set four launchers round the garden and swears they are mostly safe. Please go and check the word mostly."},
            {"answer": "Both, in the same cup.", "says": "Both? In the... that is monstrous. That is... actually, let me write that down. Now, the fireworks. Fizz set four launchers round the garden and swears they are mostly safe. Please go and check the word mostly."}]})),
    ] + [{"kind": "reach", "x": round(p[0], 1), "y": p[1], "z": round(p[2], 1), "radius": 9, "height": 12, "journal": f"Check the firework launcher {side} of Muniel's Tea Garden ({i} of 4).", "says": s}
         for i, (p, side, s) in enumerate(zip((at(34, 43, 54.1), at(-34, 43, 54.1), at(-34, -43, 54.1), at(34, -43, 54.1)), ("south", "west", "north", "east"), (
             "The first launcher hums quietly. Something inside it giggles.", "The second launcher is pointed at the sky. Good. A note on it says: THIS WAY UP, PROBABLY.",
             "The third launcher is warm. You decide not to ask why.", "The fourth launcher has a sandwich in it. You leave the sandwich.")), 1)] + [
        T("Bard Egrain", "Ask Bard Egrain for something cheerful at Muniel's Tea Garden.", "Cheerful? I had planned The Widow of Qeynos, all forty verses. But for you, %p, I will find a tune people can cry to HAPPILY. It is the best I can do.", "Do you know any happy songs?"),
        T("Muniel", "Tell Muniel that the launchers and the music are ready.", "Drinks, sparks and song! All we lack is cheer. Take these Party Poppers. Target someone and use one: five different people! If they pop you first, that counts too. Come to me if you run out.", rewarditems="993904*10"),
        {"kind": "cheer", "count": 5, "journal": "Share a Party Popper with 5 different people. Being popped counts too. Muniel has more poppers.", "says": "Five people cheered! Go and tell Muniel."},
        T("Muniel", "Tell Muniel that the party has begun.", "Listen to that! Laughing, in MY garden, and hardly anything is on fire. You did this, %p. Here is a party bag. Stay for the ball, and Happy New Year!", rewarditems="993900*4,993901*3,993902*3,993903*3"),
    ]),
    ("Life of the Party", str(QUEST),
     "You have a gift for this, %p. The garden is still filling, and I see far too many people standing about like guards. Would you keep the cheer going?",
     "Hand me more poppers.", "Wonderful! Ten different people in all, and everyone you have met already counts.", [
        {"kind": "cheer", "count": 10, "journal": "Share a Party Popper with 10 different people. Being popped counts too. Muniel has more poppers.", "says": "Ten people cheered! Go and tell Muniel."},
        T("Muniel", "Tell Muniel that ten people are cheering.", "TEN! Even the guards are tapping their feet. Try these on, they are the height of fashion. Now, do I dare ask for twenty?", rewarditems="993906*1,993907*1"),
        {"kind": "cheer", "count": 20, "journal": "Share a Party Popper with 20 different people. Being popped counts too. Muniel has more poppers.", "says": "Twenty people cheered! Go and tell Muniel."},
        T("Muniel", "Tell Muniel that twenty people are cheering.", "Twenty! They will be talking of this party until the next one. I raise my cup to you, %p, the Life of the Party!", rewarditems="993906*1,993907*1,993908*2,993909*2"),
    ]),
    ("Eight Wishes", str(QUEST),
     "Did you know every popper has a wish rolled up inside? There are eight, and only someone else can give you one. Will you collect them all?",
     "I will find all eight.", "Then go and be popped! Each new person who pops you brings a wish you do not have yet.", [
        {"kind": "wish", "count": 8, "journal": "Collect all 8 New Year's Wishes. Let 8 different people pop you.", "says": "You hold all eight New Year's Wishes! Go and tell Muniel."},
        T("Muniel", "Show Muniel your eight New Year's Wishes.", "All eight! Short corpse runs, quiet camps, a coach that waits... if even half come true, %p, you will be unbearable. Here, for your collection.", rewarditems="993900*2,993901*2,993902*2,993903*2,993908*1,993909*1"),
    ]),
    ("The Popper That Never Empties", f"{QUEST + 1},{QUEST + 2}",
     "Twenty people cheered and eight wishes kept. In all my years I have only made one of these, %p. It should belong to someone who will use it. Will you?",
     "I would be honored.", "Then hold out your hands. No, further from your face.", [
        T("Muniel", "Accept Muniel's gift at the Tea Garden.", "My own Party Popper. It never runs out, which was a mistake, but a lovely one. Pop someone who looks like they need it.", rewarditems="993905*1"),
    ]),
]
LINES = [
    ("Fuse Apprentice", "Fizz told me to stand well back. I asked how far. Fizz said yes."),
    ("Fuse Apprentice", "This is my first New Year's with all my eyebrows. I am trying not to get attached."),
    ("Fuse Apprentice", "If I shout, duck. If I run, run. If I am very quiet, it is probably fine."),
    ("Fuse Apprentice", "I count down from ten, and then I find out whether I packed the powder right."),
]
ZERO = ("unk1 unk2 unk3 trade rent unk4 attacktype weapondamage unk5 maxhp lore unk6 craft model str sta agi wis dex cha intelligence "
        "HPMAX POWMAX PoT HoT AC PR DR FR CR LR AR weaponproc fish").split()

# the three by the lamp face it, the flowerbeds behind them
VENDORS = [("Fizz Sparkwick", at(3.1, 3.1, 56.06), 160), ("Popp Corkwick", at(-3.1, -3.1, 56.06), 32), ("Dazzle Brightfuse", [23365.5, 54.2, 19632.5], 64)]
VENDOR_LOOK = {"modelid": 0xA99C6B15, "race": "3", "torso": 1, "forearm": 1, "gloves": 1, "legs": 1, "feet": 2, "head": 0, "robe_style": "255",
               "hair_length": 2, "hair_style": 1, "face": 2, "unk_o": 0, "size": 1.0, "primary_weapon": 0, "secondary_weapon": 0, "shield": 0,
               "npc_type": 129, "npc_level": 30}
KEEPER = ("Timekeeper Tock", at(3.1, -3.1, 56.06), 224)  # sells nothing: handlers/newyear.go answers for him
LAUNCHER = "Firework Launcher"
LAUNCHERS = [at(34, 43, 54.1), at(-34, 43, 54.1), at(34, -43, 54.1), at(-34, -43, 54.1)]
APPRENTICE = "Fuse Apprentice"  # inside the court, whose walls hide the launchers: for a PS2 alone
APPRENTICES = [(at(u, w, 56.06), round(yaw(u, w) * 256 / 360) % 256) for u, w in ((9, 0), (-9, 0), (0, 9), (0, -9))]
LAUNCHER_LOOK = {"modelid": 0x3B09103E, "size": 0.7, "npc_type": 384, "npc_level": 1}
COPY = "Captain Scilond"  # a row whose every column is a townsman's


def cols(db, t):
    return [r[1] for r in db.execute(f"PRAGMA table_info({t})")]


def row(db, t, key):
    c = db.execute(f"SELECT * FROM {t} WHERE " + " AND ".join(f"{k} = ?" for k in key), tuple(key.values()))
    r = c.fetchone()
    return None if r is None else dict(zip([d[0] for d in c.description], r))


def text(m):
    return None if m is None else json.dumps(m, sort_keys=True, separators=(",", ":"))


def audit(db, action, t, key, before, after):
    return db.execute("INSERT INTO gm_audit (at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail) VALUES (?, 0, 'jibrish', "
                      "'tool', '', ?, ?, ?, ?, ?, ?)", (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), action, t, text(key), text(before), text(after), DETAIL)).lastrowid


def plan(db):
    """The rows to write, [(table, key or None for a new id, row)], and what forbids it."""
    todo, no = [], []
    need = "newyearshow gmseasons npcseason lighttemplates lightstrings itempattern norentvanish itemeffect npcdialog quests queststeps newyearpops npcs npcitem npcmove npcaggro gm_audit".split()
    have = {r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
    no += [f"no table {t}: this server is from before the show" for t in need if t not in have]
    if no:
        return todo, no

    def want(t, key, rest):
        cur = row(db, t, key)
        if cur is None:
            todo.append((t, key, {**key, **rest}))
        return cur

    want("gmseasons", {"name": SEASON}, {"active": 0, "note": "the ball drop at Muniel's Tea Garden, its vendors and lights"})
    if not db.execute("SELECT 1 FROM newyearshow WHERE source = ?", (SRC,)).fetchone():
        todo.append(("newyearshow", None, show()))
    for n, colors, effect, period, size, bright, cord, cw, note in TEMPLATES:
        cur = want("lighttemplates", {"name": n}, {"colors": colors, "effect": effect, "period": period, "size": size, "bright": bright, "cord": cord,
                                                   "cord_width": cw, "note": note, "source": SRC})
        if cur and cur["source"] != SRC:
            no.append(f"lighttemplates {n} is another's")
    if not db.execute("SELECT 1 FROM lightstrings WHERE source = ?", (SRC,)).fetchone():
        for tpl, shape, params, note in strings():
            todo.append(("lightstrings", None, {"template": tpl, "npc": "", "world": 0, "shape": shape, "params": json.dumps(params), "season": SEASON,
                                                "note": note, "source": SRC}))
    for pid, name, price, icon, stack, words in ITEMS:
        rec = {**dict.fromkeys(ZERO, 0), "itemcost": price, "itemicon": icon, "equipslot": -1, "levelreq": 1, "maxstack": stack, "duration": 50,
               "classuse": 32767, "raceuse": 32767, "procanim": 2, "itemname": name, "itemdesc": words, "color": 0xFFFFFFFF}
        cur = want("itempattern", {"patternid": pid}, rec)
        if cur and cur["itemname"] != name:
            no.append(f"record {pid} is {cur['itemname']!r}, not {name!r}")
        for (other,) in db.execute("SELECT patternid FROM itempattern WHERE itemname = ? AND patternid <> ?", (name, pid)):
            no.append(f"record {other} is named {name!r} too")
        want("norentvanish", {"patternid": pid}, {"note": f"{name}: no rent (jibrish, 2026-12-27)", "source": SRC})
    for pid, name, icon, stack, words, line in QUEST_ITEMS:
        kept = pid in KEPT
        rec = {**dict.fromkeys(ZERO, 0), "itemcost": 0, "itemicon": icon, "equipslot": -1, "levelreq": 1, "maxstack": stack, "duration": 50,
               "classuse": 32767, "raceuse": 32767, "procanim": 2, "itemname": name, "itemdesc": words, "color": 0xFFFFFFFF,
               "trade": int(kept), "lore": int(kept), "rent": int(kept)}
        cur = want("itempattern", {"patternid": pid}, rec)
        if cur and cur["itemname"] != name:
            no.append(f"record {pid} is {cur['itemname']!r}, not {name!r}")
        for (other,) in db.execute("SELECT patternid FROM itempattern WHERE itemname = ? AND patternid <> ?", (name, pid)):
            no.append(f"record {other} is named {name!r} too")
        if not kept:
            want("norentvanish", {"patternid": pid}, {"note": f"{name}: no rent (jibrish, 2026-12-28)", "source": SRC})
        if line:
            shape = name.split(": ")[1]
            if not db.execute("SELECT 1 FROM npcs WHERE npc_name = ? COLLATE NOCASE", (shape,)).fetchone():
                no.append(f"no {shape} in npcs, whose body {name!r} shows")
            want("itemeffect", {"patternid": pid}, {"line": line, "name": line.split(", ")[1], "icon": 2725727303, "breaks": "", "source": SRC, "cooldown": 5})
    for i, (name, requires, offer, accept, started, steps) in enumerate(QUESTS):
        cur = want("quests", {"questid": QUEST + i}, {"name": name, "enabled": 1, "giver": "Muniel", "minlevel": 1, "maxlevel": 60, "requires": requires,
                   "offer": asked(offer), "accept": accept, "decline": "Not right now.", "declined": "Do come back! The kettle is on, and possibly also on fire.",
                   "started": started, "source": SRC,
                   # the last is a gift: taken, it is handed over in the same talk
                   "events": '[{"on": "accept", "do": "dostep"}]' if len(steps) == 1 else "", "marks": 0, "notes": "The New Year's party; no experience, tunar or standing (jibrish, 2026-12-28)"})
        if cur and cur["source"] != SRC:
            no.append(f"quest {QUEST + i} is another's: {cur['name']!r}")
        for n, st in enumerate(steps, 1):
            want("queststeps", {"questid": QUEST + i, "step": n}, {"count": 1, **st})
    for name, line in LINES:
        if not db.execute("SELECT 1 FROM npcdialog WHERE name = ? AND line = ?", (name, line)).fetchone():
            todo.append(("npcdialog", None, {"name": name, "line": line, "source": SRC}))
    if not db.execute("SELECT 1 FROM npcs WHERE npc_name = 'Muniel'").fetchone():
        no.append("no Muniel in npcs")
    tpl = row(db, "npcs", {"npc_name": COPY})
    if not tpl:
        no.append(f"no {COPY} in npcs")
        return todo, no
    for name, spots, look in [(n, [(p, f)], VENDOR_LOOK) for n, p, f in VENDORS] + [(KEEPER[0], [KEEPER[1:]], {**VENDOR_LOOK, "npc_type": 128})] + [(LAUNCHER, [(p, 0) for p in LAUNCHERS], LAUNCHER_LOOK), (APPRENTICE, APPRENTICES, {**VENDOR_LOOK, "npc_type": 128})]:
        if not db.execute("SELECT 1 FROM npcs WHERE npc_name = ?", (name,)).fetchone():
            for (x, y, z), f in spots:
                for near, nx, nz in db.execute("SELECT npc_name, x_coord, z_coord FROM npcs WHERE world = 0 AND abs(x_coord - ?) < 3 AND abs(z_coord - ?) < 3", (x, z)):
                    if math.hypot(nx - x, nz - z) < 2:
                        no.append(f"{near} stands at {name}'s place")
                todo.append(("npcs", None, {**{k: v for k, v in tpl.items() if k != "id"}, "npc_name": name, "x_coord": x, "y_coord": y, "z_coord": z,
                                            "facing": f, "world": 0, "zone": 0, **look}))
        want("npcseason", {"name": name}, {"season": SEASON, "note": "the New Year's show", "source": SRC})
        want("npcmove", {"name": name.lower()}, {"roam": 0, "note": "stands (the New Year's show)", "source": SRC})
        want("npcaggro", {"npc_name": name}, {"aggressive": 0, "note": "the New Year's show: friendly", "source": SRC})
    return todo, no


def write(db, t, key, r):
    rid = db.execute(f"INSERT INTO {t} ({', '.join(r)}) VALUES ({', '.join('?' * len(r))})", tuple(r.values())).lastrowid
    if key is None:
        key = {"itemid" if t == "npcitem" else "id": rid}
    if t == "npcs":
        db.execute("UPDATE npcs SET npc_id = ? WHERE id = ?", (rid, rid))
    after = row(db, t, key)
    db.execute(f"INSERT INTO {LOG} (tbl, rowkey, after, audit) VALUES (?, ?, ?, ?)", (t, text(key), text(after), audit(db, "insert", t, key, None, after)))
    return rid


def apply(db, todo):
    db.execute(f"CREATE TABLE IF NOT EXISTS {LOG} (seq INTEGER PRIMARY KEY AUTOINCREMENT, tbl TEXT NOT NULL, rowkey TEXT NOT NULL, after TEXT NOT NULL, audit INTEGER NOT NULL)")
    vendors = {v[0] for v in VENDORS}
    for t, key, r in todo:
        rid = write(db, t, key, r)
        if t == "npcs" and r["npc_name"] in vendors:
            for i, it in enumerate(ITEMS):
                write(db, "npcitem", None, {"npcid": rid, "stackleft": 1, "remainHP": 0, "remaincharge": 0, "patternid": it[0], "equiploc": -1, "location": 1, "listnumber": i})


def undo(db):
    left = []
    if not db.execute("SELECT 1 FROM sqlite_master WHERE name = ?", (LOG,)).fetchone():
        return 0, left
    n = 0
    held = {it[0] for it in ITEMS + QUEST_ITEMS if db.execute("SELECT 1 FROM charinventory WHERE patternid = ?", (it[0],)).fetchone()}
    for seq, t, key, after in db.execute(f"SELECT seq, tbl, rowkey, after FROM {LOG} ORDER BY seq DESC").fetchall():
        key = json.loads(key)
        now = row(db, t, key)
        if now is not None:
            # a season turned on and off again is still this tool's
            same = text(now) == after or t == "gmseasons" and not now["active"]
            if not same or t in ("itempattern", "norentvanish", "itemeffect") and key["patternid"] in held:
                left.append(f"{t} {key}: changed since, or held: left")
                continue
            db.execute(f"DELETE FROM {t} WHERE " + " AND ".join(f"{k} = ?" for k in key), tuple(key.values()))
            audit(db, "delete", t, key, now, None)
            n += 1
        db.execute(f"DELETE FROM {LOG} WHERE seq = ?", (seq,))
    return n, left


def main(argv=None):
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--apply", action="store_true")
    g.add_argument("--undo", action="store_true")
    a = ap.parse_args(argv)
    db = sqlite3.connect(a.db, timeout=30)
    if a.undo:
        with db:
            n, left = undo(db)
        print(f"undone: {n} rows deleted", *left, sep="\n  ")
        return 0
    todo, no = plan(db)
    count = {}
    for t, _, _ in todo:
        count[t] = count.get(t, 0) + 1
    print("to write:", count or "nothing")
    if no:
        print("REFUSED:", *no, sep="\n  ")
        return 1
    if a.apply:
        with db:
            apply(db, todo)
        print("applied; the season is OFF until it is turned on")
    return 0


if __name__ == "__main__":
    sys.exit(main())
