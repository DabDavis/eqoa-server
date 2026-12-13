"""Native held models for the Icetomb raid. Axes and blades already exist in the patch."""

import math
import struct

import numpy as np

from knight import material, texture
from axe import faces
from records import Record, u32

SHIELD = 0xE7FA34A1
STAFF = 0xE7FA34B1
CLAWS = 0xE7FA34C1

# The first seven slots are the relic's grip, guard, steel, shadow,
# cabochon, blue cutting edge and white-blue core. New slots use the
# same hand tint. Each new held item carries a local copy of the maps.
GRIP, IRON, STEEL, DARK, GEM, ICE, LIGHT, SILVER, NIGHT, AQUA, GLINT = range(11)


def palette_for(sword, ident):
    original = next(sword.each(0x2000)).child(0x1110)
    maps, ids = [], {}
    for i, rec in enumerate(original.child(0x1001).children):
        tid = ident + 8 + i
        ids[u32(rec.tail, 0)] = tid
        maps.append(Record(rec.ty, rec.ver, tail=struct.pack("<I", tid) + rec.tail[4:]))
    mats = []
    for mat in original.child(0x1101).children:
        b = bytearray(mat.tail)
        if tid := u32(b, 16):
            struct.pack_into("<I", b, 16, ids[tid])
        mats.append(Record(mat.ty, mat.ver, tail=bytes(b)))
    if len(mats) != 7 or len(maps) != 4:
        raise ValueError("Unexpected Ice Trim palette")
    mats += [
        material(color=(173, 190, 201)),
        material(color=(22, 35, 53)),
        material(color=(14, 87, 135), emissive=(5, 34, 68)),
        material(color=(184, 241, 255), emissive=(59, 118, 143)),
    ]
    nodes = []
    for child in original.children:
        if child.ty == 0x1111:
            nodes.append(Record(child.ty, child.ver, tail=struct.pack("<I", ident + 2)))
        elif child.ty in (0x1001, 0x1101):
            nodes.append(Record(child.ty, child.ver, maps if child.ty == 0x1001 else mats))
        else:
            raise ValueError("Unexpected palette member")
    return Record(0x1110, original.ver, nodes, original.tail)


class Mesh:
    """One static ITEM.ESF sprite with flat facets, Z along the grip, Y out."""

    def __init__(self):
        self.data = bytearray()
        self.bounds = []

    def face(self, mat, a, b, c, outward):
        p = np.rint(np.array([a, b, c]) * 4096).astype(int)
        n = np.cross(p[2] - p[0], p[1] - p[0])
        if not n.any():
            raise ValueError("collapsed face")
        if n @ outward < 0:
            p = p[[0, 2, 1]]
            n = -n
        normal = np.rint(n * (127 / np.linalg.norm(n))).astype(int)
        self.data += struct.pack("<2i", 3, mat)
        for x, y, z in p:
            # Continuous planar projection for the sword's marbled metals.
            u, v = round(0.76 * x + 0.33 * y), round(-0.58 * z + 0.18 * y)
            self.data += struct.pack("<5h3b4B", x, y, z, u, v, *normal, 255, 255, 255, 255)
            self.bounds.append([x, y, z])

    def quad(self, mat, a, b, c, d, outward):
        self.face(mat, a, b, c, outward)
        self.face(mat, a, c, d, outward)

    def band(self, a, b, mat, side=1, closed=True):
        for i in range(len(a) if closed else len(a) - 1):
            j = (i + 1) % len(a)
            self.quad(mat, a[i], a[j], b[j], b[i], (0, side, 0))

    def panel(self, outline, rings, center, mat, side=1):
        # A sequence of nested bevels and a shallow pitched metal face.
        cx, cz = center
        last = None
        for scale, y, rim in rings:
            row = [(cx + scale * x, side * y, cz + scale * z) for x, z in outline]
            if last is not None:
                self.band(last, row, rim, side)
            last = row
        for i, p in enumerate(last):
            self.face(mat, p, last[i - 1], (cx, side * (y + .008), cz), (0, side, 0))

    def crystal(self, x, y, z, w, h, depth, side=1):
        # Eight-sided cut, with a raised bright seam on the long axis.
        rim = [(x + dx * w, side * y, z + dz * h) for dx, dz in
               [(0, 1), (.77, .42), (1, 0), (.68, -.38), (0, -1), (-.68, -.38), (-1, 0), (-.77, .42)]]
        for i, mat in enumerate([LIGHT, ICE, AQUA, GEM, ICE, AQUA, LIGHT, GLINT]):
            self.face(mat, rim[i], rim[(i + 1) % 8], (x - w * .16, side * (y + depth), z + h * .14), (0, side, 0))

    def spire(self, path, side, mirror, y, peak):
        # Each station gives the two edges of a curving tine in the XZ plane.
        rows = []
        for f, lift in [(0, 0), (.16, .004), (.52, peak), (.88, .004), (1, 0)]:
            rows.append([(mirror * (a + (b - a) * f), side * (y + lift), z) for z, a, b in path])
        for a, b, mat in zip(rows, rows[1:], [SILVER, STEEL, ICE, LIGHT]):
            self.band(a, b, mat, side, False)

    def lathe(self, profile, sides=10):
        last = None
        for z, radius, mat in profile:
            row = [(radius * math.cos(i * math.tau / sides), radius * math.sin(i * math.tau / sides), z)
                   for i in range(sides)]
            if last is not None:
                for i, point in enumerate(row):
                    j = (i + 1) % sides
                    angle = (i + .5) * math.tau / sides
                    normal = (math.cos(angle), math.sin(angle), (prev_r - radius) / (z - prev_z))
                    self.quad(mat, last[i], last[j], row[j], point, normal)
            else:
                bottom = row
            last, prev_z, prev_r = row, z, radius
        for face, side in [(bottom, -1), (last, 1)]:
            for i, p in enumerate(face):
                self.face(NIGHT, p, face[i - 1], (0, 0, p[2]), (0, 0, side))

    def group(self, sword, ident):
        palette = palette_for(sword, ident)
        n = len(self.bounds)
        header = struct.pack("<8I", ident + 3, 2, len(palette.child(0x1101).children), n // 3, n, 12, 10, 7)
        p = np.asarray(self.bounds) / 4096
        bounds = struct.pack("<6f", *p.min(axis=0), *p.max(axis=0))
        sprite = Record(0x2000, next(sword.each(0x2000)).ver, [
            Record(0x2001, 1, tail=struct.pack("<I", ident + 1) + bounds + struct.pack("<f", 500)),
            palette, Record(0x1200, 2, tail=header + self.data),
        ])
        # A single identity member, without the donor's collision or FX locators.
        return Record(0x2C00, sword.ver, [
            Record(0x2C10, 0, tail=struct.pack("<I", ident) + bounds),
            Record(0x2C20, 0, [sprite]),
            Record(0x2C30, 0, tail=struct.pack("<II7f", 1, ident + 1, 0, 0, 0, 1, 0, 0, 0)),
        ])


def ward():
    m = Mesh()
    # Crown over the boss, broad swept shoulders and a long lower point.
    half = [(0, .319), (.063, .229), (.145, .251), (.178, .205), (.260, .228),
            (.244, .083), (.206, -.052), (.149, -.161), (.075, -.242), (0, -.346)]
    outline = half + [(-x, z) for x, z in half[-2:0:-1]]
    m.panel(outline, [(1, .016, None), (.984, .031, SILVER), (.962, .036, LIGHT),
                      (.923, .040, ICE), (.86, .054, IRON), (.842, .047, SILVER),
                      (.825, .048, NIGHT), (.81, .051, ICE)], (0, 0), DARK)
    m.panel(outline, [(1, -.016, None), (.955, -.003, IRON), (.92, .002, NIGHT)], (0, 0), GRIP, -1)
    kite = [(0, .215), (.042, .091), (.146, .051), (.052, -.012),
            (0, -.214), (-.052, -.012), (-.146, .051), (-.042, .091)]
    m.panel(kite, [(1, .061, None), (.91, .067, LIGHT), (.72, .081, STEEL),
                   (.64, .082, SILVER)], (0, .008), NIGHT)
    for direction in (-1, 1):
        m.spire([(-.185, .021, .026), (-.080, .059, .098), (-.023, .093, .166),
                 (.046, .152, .195), (.133, .197, .203)], 1, direction, .060, .013)
        m.spire([(.088, .063, .07), (.116, .078, .140), (.175, .124, .136)],
                1, direction, .060, .012)
        for x, z in [(.168, .095), (.075, -.102), (.12, .202)]:
            m.crystal(direction * x, .071, z, .009, .015, .006)
    diamond = [(0, .121), (.062, .006), (0, -.135), (-.062, .006)]
    m.panel(diamond, [(1, .091, None), (.91, .096, SILVER), (.80, .096, ICE)], (0, .023), AQUA)
    m.crystal(0, .104, .023, .045, .092, .033)
    # Narrow back grip sits at the stock shield's origin.
    for x in (-.09, .09):
        m.panel([(-.023, .078), (.023, .078), (.023, -.078), (-.023, -.078)],
                [(1, .010, None), (.73, .031, IRON)], (x, 0), GRIP, -1)
    return m


def crook():
    m = Mesh()
    # Secondary 1HB. Keep the centred grip and the reach of a one-hand club.
    profile = [(-.242, .007, None), (-.185, .036, STEEL), (-.175, .036, LIGHT),
               (-.155, .024, IRON), (-.13, .019, GRIP), (.127, .019, GRIP),
               (.135, .028, SILVER), (.144, .028, ICE), (.152, .024, NIGHT),
               (.183, .023, IRON), (.192, .026, LIGHT), (.20, .024, STEEL),
               (.566, .016, DARK), (.58, .024, SILVER), (.60, .026, GRIP),
               (.608, .025, LIGHT), (.66, .021, STEEL), (.679, .031, IRON),
               (.699, .036, ICE), (.714, .044, SILVER), (.741, .045, NIGHT),
               (.749, .041, LIGHT), (.763, .024, STEEL), (.805, .004, LIGHT)]
    m.lathe(profile, 8)
    # An open crown frames a suspended shard. Both faces are finished.
    for side in (-1, 1):
        for mirror in (-1, 1):
            m.spire([(.705, .012, .029), (.768, .021, .104), (.852, .108, .154),
                     (.934, .128, .164), (1.017, .097, .133), (1.112, .090, .095)],
                    side, mirror, 0, .044)
            m.spire([(.767, .078, .082), (.846, .135, .197), (.932, .163, .211),
                     (.979, .179, .183)], side, mirror, 0, .021)
            m.spire([(.932, .125, .150), (1.009, .119, .191), (1.060, .184, .19)],
                    side, mirror, 0, .017)
        m.crystal(0, 0, .954, .065, .158, .054, side)
        m.crystal(0, .041, .748, .022, .053, .014, side)
        m.crystal(0, .030, -.181, .014, .030, .009, side)
        m.band([(-.003, side * .024, .208), (-.002, side * .017, .566)],
               [(.003, side * .024, .208), (.002, side * .017, .566)], ICE, side, False)
    return m


def talons(claw):
    # Keep the three blades and hand mount of the native secondary claws.
    mesh = Mesh()
    for mat, p, _, _, n in faces(next(claw.each(0x2000))):
        slot = [GRIP, IRON, STEEL, ICE][mat]
        if mat == 3 and n[2] > 0:
            slot = LIGHT
        mesh.face(slot, *p, n)
    return mesh


def regalia(sword, claw):
    return ward().group(sword, SHIELD), crook().group(sword, STAFF), talons(claw).group(sword, CLAWS)


def tier_models(final, recipe):
    """Match each finished silhouette, with pitted iron and then unlit silver."""
    x, y = np.indices((64, 64)) * (math.tau / 64)
    grain = np.random.default_rng(20).normal(size=x.shape)
    patches = np.sin(3*x + np.sin(4*y)) + np.cos(5*y + np.sin(3*x)) + np.sin(7*x + 3*y)
    oxide = np.clip(.43 + .17 * patches + .19 * grain, 0, 1)[..., None]
    rust = (1 - oxide) * [46, 37, 33] + oxide * [204, 107, 48]
    metal = np.clip(.74 + .08 * grain + .05 * patches, .38, 1)[..., None] * [177, 191, 207]
    held = [piece for piece in recipe["items"] if "armor" not in piece]
    for piece, original in zip(held, final, strict=True):
        if int(piece["model"], 16) != u32(original.child(0x2C10).tail, 0):
            raise ValueError("Icetomb loot and art do not match")
        for tier, finish in [("rusty", rust), ("uncharged", metal)]:
            ident = int(piece[tier], 16)
            item = Record.from_bytes(original.serialize(), 0)[0]
            sprite = next(item.each(0x2000))
            palette = sprite.child(0x1110)
            # Single identity member. The finished weapons' effect sockets
            # and retail materials must not light a dormant weapon.
            item.child(0x2C30).tail = struct.pack("<II7f", 1, ident + 1, 0, 0, 0, 1, 0, 0, 0)
            for offset, header in enumerate((item.child(0x2C10), sprite.child(0x2001),
                                             palette.child(0x1111), sprite.child(0x1200))):
                header.tail = struct.pack("<I", ident + offset) + header.tail[4:]
            palette.child(0x1001).children = [texture(ident + 8, finish)]
            mats = palette.child(0x1101)
            levels = ([.34, .6, .84, .54, .5, .72, .94, 1.] if len(mats.children) == 8 else
                      [.34, .7, .78, .41, .61, .88, 1., .93, .24, .49, 1.])
            for k in range(len(mats.children)):
                mats.children[k] = material(ident + 8, (round(255 * levels[k]),) * 3)
            if tier == "uncharged":
                # The outer two edges stay matte blue with no emission.
                edge = 6 if len(mats.children) == 8 else 5
                for j, color in enumerate(((37, 83, 117), (65, 121, 153))):
                    mats.children[edge + j] = material(color=color)
                if len(mats.children) == 8:
                    mats.children[2] = material(ident + 8, (70, 123, 161))
            yield item
