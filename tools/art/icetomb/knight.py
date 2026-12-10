"""Skull, fitted armor plates, crown mount and equipped frostblade."""

import itertools
import math
import struct

import numpy as np
from mesh import Strip, encode_strips, groups, strips
from PIL import Image
from records import Record, decode_surface, u32

MARR = 0xD1300BD3
DREAD = 0xDC3B3450
SPECTRAL = 0xDC3B344F
SHADE = 0xD8C9F052

WEAPON = 0xE7FA3481


def blade_clone(group, texture, material):
    header = group.child(0x2C10)
    header.tail = struct.pack("<I", WEAPON) + header.tail[4:]
    children = group.child(0x2C20)
    sprite = next(group.each(0x2000))
    children.children = [sprite]
    sh = sprite.child(0x2001)
    orig_id = sh.tail[:4]
    new = struct.pack("<I", WEAPON + 1)
    sh.tail = new + sh.tail[4:]
    members = group.child(0x2C30)
    mb = bytearray(members.tail)
    for i in range(u32(mb, 0)):
        q = 4 + i * 32
        if mb[q : q + 4] == orig_id:
            mb[q : q + 4] = new
    members.tail = mb
    palette = sprite.child(0x1110)
    palette.child(0x1111).tail = struct.pack("<I", WEAPON + 2)
    art = palette.child(0x1001)
    all_art = {u32(n.tail, 0): decode_surface(n)[:, :, :3] / 255.0 for n in art.children}
    art.children = []

    def tex(original, lo, hi, exp):
        im = all_art[original]
        l = np.sum(im * np.array([0.26, 0.54, 0.20]), axis=2)[:, :, None]
        tid = WEAPON + 8 + len(art.children)
        art.children.append(texture(tid, np.array(lo) + l**exp * (np.array(hi) - lo)))
        return tid

    grip = tex(0x1E2F24E8, [10, 14, 19], [120, 128, 135], 1.45)
    guard = tex(0xF5C2293C, [20, 24, 29], [172, 184, 190], 0.90)
    blade = tex(0x66B27357, [11, 22, 33], [124, 178, 206], 1.40)
    pommel = tex(0x8067A177, [8, 36, 59], [82, 198, 231], 1.1)
    mats = palette.child(0x1101)
    mats.children = [
        material(grip),
        material(guard),
        material(blade, emissive=(3, 13, 20)),
        material(blade, (102, 142, 165)),
        material(pommel, emissive=(12, 49, 68)),
        material(0, (72, 175, 214), emissive=(18, 75, 113)),
        material(0, (131, 218, 237), emissive=(34, 101, 130)),
    ]
    pb = sprite.child(0x1200)
    b = bytearray(pb.tail)
    struct.pack_into("<I", b, 0, WEAPON + 3)
    nstrip = u32(b, 12)
    p = 32
    scale = 2 ** u32(b, 20)
    edges = {}
    for k in range(nstrip):
        n, m = struct.unpack_from("<2i", b, p)
        p += 8
        arr = np.frombuffer(b, "u1", count=n * 17, offset=p).reshape(n, 17).copy()
        p += n * 17
        if m != 2:
            continue
        pts = np.ascontiguousarray(arr[:, :6]).view("<i2").reshape(n, 3)
        for j in range(n - 2):
            tri = pts[j : j + 3]
            if len(set(map(tuple, tri))) < 3:
                continue
            for a, c in [(tri[0], tri[1]), (tri[1], tri[2]), (tri[2], tri[0])]:
                # Both faces of a sharpened edge meet at its thinnest plane.
                if max(abs(int(a[1])), abs(int(c[1]))) > scale * 0.0045:
                    continue
                if min(a[2], c[2]) < scale * 0.21 or abs(int(a[0])) + abs(int(c[0])) < scale * 0.034:
                    continue
                if a[0] * float(c[0]) < 0:
                    continue
                key = tuple(sorted((tuple(int(v) for v in a), tuple(int(v) for v in c))))
                edges[key] = 1
    added = 0
    verts = 0
    for a, c in edges:
        a = np.array(a, dtype=float) / scale
        c = np.array(c, dtype=float) / scale
        if np.linalg.norm((a - c)[[0, 2]]) < 0.012:
            continue
        for face in [-1, 1]:
            for width, mat, offset in [(0.010, 5, 0.0016), (0.0030, 6, 0.0022)]:
                # The bevel follows each actual tooth and each long cutting edge.
                v = []
                for pt, inner in [(a, False), (a, True), (c, False), (c, True)]:
                    pp = pt.copy()
                    pp[1] += face * offset
                    if inner:
                        pp[0] -= np.sign(pp[0]) * min(width, abs(pp[0]) * 0.65)
                        pp[1] += face * 0.002
                    v.append(pp)
                if face * np.cross(v[2] - v[0], v[1] - v[0])[1] < 0:
                    v = [v[1], v[0], v[3], v[2]]
                b += struct.pack("<2i", 4, mat)
                for pp in v:
                    b += struct.pack(
                        "<5h3b4B",
                        *np.rint(pp * scale).astype(int),
                        0,
                        0,
                        0,
                        127 * face,
                        0,
                        255,
                        255,
                        255,
                        255,
                    )
                added += 1
                verts += 4
    struct.pack_into("<III", b, 8, len(mats.children), nstrip + added, u32(pb.tail, 16) + verts)
    pb.tail = b
    print("Sword ice bevel:", len(edges), "native edge segments;", added, "strips")
    return group


ACTOR = 0xE7FA3401
PAL = ACTOR + 1
SKIN = ACTOR + 2
TEX = ACTOR + 32


def texture(tid, rgb):
    base = Image.fromarray(np.clip(rgb, 0, 255).astype("uint8"))
    indexed = base.quantize(colors=256, dither=Image.Dither.NONE)
    pal = bytes(indexed.getpalette()).ljust(768, b"\0")
    rgba = b"".join(pal[p : p + 3] + b"\xff" for p in range(0, 768, 3))
    w, h = base.size
    count = math.floor(math.log2(min(w, h))) + 1
    data = bytearray(struct.pack("<6I", tid, w, h, 1, count, 256) + rgba)
    for i in range(count):
        level = (
            base.resize((max(1, w >> i), max(1, h >> i)), Image.Resampling.BOX).quantize(
                palette=indexed, dither=Image.Dither.NONE
            )
            if i
            else indexed
        )
        data += struct.pack("<I", level.width) + level.tobytes()
    return Record(0x1000, 0, tail=bytes(data))


def surface(art, kind):
    r, g, b = art.transpose(2, 0, 1)
    val = 0.25 * r + 0.55 * g + 0.20 * b
    stops = {
        "metal": ([7, 10, 14], [171, 184, 193], 1.65),
        "skull": ([9, 15, 21], [140, 157, 169], 1.62),
        "hair": ([24, 29, 36], [236, 238, 232], 0.93),
        "cape": ([5, 9, 15], [66, 78, 90], 1.65),
    }
    lo, hi, exp = stops[kind]
    out = np.array(lo) + (np.array(hi) - lo) * val[:, :, None] ** exp
    if kind == "metal":
        # Preserve the bronze outlines painted on the disc, even on black plate.
        warm = np.clip((np.minimum(r - b, g - b) - 0.045) * 9, 0, 1)[:, :, None]
        bronze = np.array([28, 23, 18]) + val[:, :, None] ** 1.1 * np.array([175, 146, 101])
        out = out * (1 - warm) + bronze * warm
    return out


def material(tex=0, color=(255, 255, 255), emissive=(0, 0, 0), blend=0):
    uv = [1, 0, 0, 0, 1, 0, 0, 0, 1]
    data = struct.pack("<2I4B", 1, 0, *emissive, 0) + struct.pack(
        "<4I4B12f", 0, tex, 0, blend, *color, 255, *uv, 0.8, 0, 0
    )
    return Record(0x1100, 3, tail=data)


def bind(s, bone, mat):
    s.mat = mat
    s.bones[:] = (bone, 255, 255, 255)
    s.weight[:] = (127, 0, 0, 0)
    return s


def reshape(s, src, dst, scale):
    scale = np.array(scale)
    s.pos = (s.pos - src) * scale + dst
    n = s.n / scale
    s.n = n / np.maximum(1e-9, np.linalg.norm(n, axis=1))[:, None]
    return s


def fresh_triangle(a, b, c, material_id, bone, outward, uv=None):
    p = np.array([a, b, c], float)
    n = np.cross(p[1] - p[0], p[2] - p[0])
    n /= max(np.linalg.norm(n), 1e-12)
    tx = np.array(uv if uv is not None else [[0.3, 0.3], [0.7, 0.3], [0.5, 0.7]])
    if np.dot(n, outward) < 0:
        p = p[[0, 2, 1]]
        tx = tx[[0, 2, 1]]
        n = -n
    # The disc's first strip triangle indexes 0,2,1.
    return bind(
        Strip(
            material_id,
            p[[0, 2, 1]],
            tx[[0, 2, 1]],
            np.tile(n, (3, 1)),
            np.zeros((3, 4), int),
            np.zeros((3, 4), int),
        ),
        bone,
        material_id,
    )


def crest(ss, sections, metal, rim, bone=4):
    for i, ((a, b, c), (j, k, l)) in enumerate(itertools.pairwise(sections)):
        for u, v, x, y, mat in [(a, b, j, k, metal), (b, c, k, l, rim)]:
            for tri in [(u, v, y), (u, y, x)]:
                if (
                    np.linalg.norm(np.cross(np.subtract(tri[1], tri[0]), np.subtract(tri[2], tri[0])))
                    > 1e-7
                ):
                    ss.append(fresh_triangle(*tri, mat, bone, [0, 0, 1]))


def forelocks(ss):
    # Each strand bends from the animated temple onto the front of the breastplate.
    for side, length in ((-1, 1.0), (1, 0.82)):
        control = np.array(
            [
                (0.068, 1.747, 0.044, 0.010),
                (0.096, 1.687, 0.062, 0.013),
                (0.110, 1.610, 0.096, 0.015),
                (0.119, 1.551, 0.132, 0.015),
                (0.094, 1.493, 0.163, 0.014),
                (0.111, 1.419, 0.174, 0.009),
                (0.090, 1.343, 0.176, 0.001),
            ]
        )
        path = []
        for k in range(len(control) - 1):
            a, b, c, d = control[[max(0, k - 1), k, k + 1, min(len(control) - 1, k + 2)]]
            for f in (0, 0.33, 0.67):
                path.append(
                    0.5
                    * (
                        (2 * b)
                        + (-a + c) * f
                        + (2 * a - 5 * b + 4 * c - d) * f * f
                        + (-a + 3 * b - 3 * c + d) * f * f * f
                    )
                )
        path.append(control[-1])
        rows = []
        for k, (x, y, z, width) in enumerate(path):
            y = 1.747 - (1.747 - y) * length
            row = [[side * x - width, y, z], [side * x, y, z + 0.008], [side * x + width, y, z]]
            rows.append(row)
        for i, (a, b) in enumerate(itertools.pairwise(rows)):
            for j in range(2):
                u0 = 0.05 + j * 0.45
                u1 = u0 + 0.45
                v0 = 0.06 + 0.84 * i / (len(rows) - 1)
                v1 = v0 + 0.84 / (len(rows) - 1)
                for verts, uv in [
                    ((a[j], a[j + 1], b[j + 1]), [(u0, v0), (u1, v0), (u1, v1)]),
                    ((a[j], b[j + 1], b[j]), [(u0, v0), (u1, v1), (u0, v1)]),
                ]:
                    t = fresh_triangle(*verts, 19, 4, [0, 0, 1], uv)
                    w = np.clip((t.pos[:, 1] - 1.52) / 0.14, 0, 1)
                    t.bones[:] = (4, 2, 255, 255)
                    t.weight[:, 0] = np.rint(127 * w)
                    t.weight[:, 1] = 127 - t.weight[:, 0]
                    ss.append(t)


def make(bodies, textures, sword):
    actor = bodies[MARR]
    original = strips(actor)
    skullsrc = strips(bodies[SHADE])
    dread = strips(bodies[DREAD])
    spectral = strips(bodies[SPECTRAL])
    actor.child(0x2710).tail = struct.pack("<I", ACTOR) + actor.child(0x2710).tail[4:]
    actor.child(0x1110).child(0x1111).tail = struct.pack("<I", PAL)
    sub = next(actor.each(0x2321))
    sub.tail = struct.pack("<II", SKIN, PAL) + sub.tail[8:]
    skinref = actor.child(0x2900)
    skinref.tail = struct.pack("<III", 1, SKIN, 0)
    texlist = actor.child(0x1110).child(0x1001)
    texlist.children = []

    def add_texture(array):
        t = TEX + len(texlist.children)
        texlist.children.append(texture(t, array))
        return t

    hair = add_texture(surface(textures[0x6DCEF2D0], "hair"))
    metal = add_texture(surface(textures[0xD5301582], "metal"))
    chest = add_texture(surface(textures[0xB0F60F1B], "metal"))
    cape = add_texture(surface(textures[0xB0F60F1B], "cape"))
    pauldron = add_texture(surface(textures[0x704DDCD3], "metal"))
    cuff = add_texture(surface(textures[0xDBE825CD], "metal"))
    visor = add_texture(surface(textures[0xBD308F78], "metal"))
    hairart = textures[0x6DCEF2D0]
    h, w = hairart.shape[:2]
    _hy, hx = np.indices((h, w))
    raw = hairart.mean(2)
    streak = np.clip(
        (raw - np.percentile(raw, 8)) / max(0.1, np.percentile(raw, 94) - np.percentile(raw, 8)), 0, 1
    )
    ridge = 0.55 + 0.45 * np.sin(math.pi * (hx + 0.5) / w) ** 0.6
    locks = add_texture(
        (np.array([61, 72, 82]) + streak[:, :, None] ** 0.72 * np.array([155, 150, 138]))
        * ridge[:, :, None]
    )
    raw_skull = textures[0xDE220C94]
    skull = surface(raw_skull, "skull")
    yy, xx = np.indices(skull.shape[:2])
    u = (xx + 0.5) / skull.shape[1]
    v = (yy + 0.5) / skull.shape[0]
    x = u - 0.851
    y = v - 0.364 - 0.33 * x
    inner = np.exp(-((x / 0.050) ** 2 + (y / 0.022) ** 2) * 1.65)
    halo = np.exp(-((x / 0.077) ** 2 + (y / 0.047) ** 2) * 1.6)
    signal = halo[:, :, None] * [7, 72, 125] + inner[:, :, None] * [86, 185, 181]
    skulltex = add_texture(skull + signal * 0.65)
    eye = add_texture(signal)
    mats = [
        material(hair),
        material(metal),
        material(chest),
        material(chest),
        material(metal),
        material(0, (30, 38, 45)),
        material(cape),
        material(pauldron),
        material(skulltex),
        material(eye, emissive=(255, 255, 255), blend=1),
        material(skulltex, (187, 202, 212)),
        material(eye, (170, 210, 225), emissive=(185, 210, 235), blend=1),
        material(visor, (162, 183, 198)),
        material(visor, (238, 244, 251)),
        material(0, (144, 120, 84)),
        material(0, (13, 88, 132), emissive=(0, 25, 43)),
        material(0, (38, 174, 217), emissive=(14, 75, 100)),
        material(0, (121, 226, 247), emissive=(48, 111, 135)),
        material(cuff),
        material(locks),
        material(metal, (182, 193, 202)),
        material(metal, (133, 145, 159)),
    ]
    ss = []
    for s in original:
        if s.mat == 5:
            ss.extend(t for t in s.triangles() if np.mean(t.pos[:, 1]) < 1.588)
        elif s.mat == 0:
            for t in s.triangles():
                x, y, z = np.mean(t.pos, axis=0)
                if z < 0.030 or y > 1.743 or abs(x) > 0.077:
                    ss.append(t)
        else:
            if s.mat == 6:
                lower = np.clip((1.50 - s.pos[:, 1]) / 1.47, 0, 1)
                s.pos[:, 0] *= 1 + 0.30 * lower
                s.pos[:, 2] -= 0.025 * lower
            if s.mat in (1, 4):
                # Fit the existing kneecap behind its new sculpted guard.
                patch = (s.pos[:, 1] > 0.48) & (s.pos[:, 1] < 0.64) & (s.pos[:, 2] > 0.112)
                s.pos[patch, 2] = 0.112 + (s.pos[patch, 2] - 0.112) * 0.11
            if s.mat == 1 and np.any(np.isin(s.bones[:, 0], [30, 31, 32, 34, 35, 36])):
                for t in s.triangles():
                    bones = t.bones[:, 0]
                    t.mat = (
                        21
                        if np.isin(bones, [31, 32, 35, 36]).sum() >= 2
                        else (20 if np.isin(bones, [30, 34]).sum() >= 2 else 1)
                    )
                    ss.append(t)
            else:
                ss.append(s)
    # The Shade's own rigid skull fits the head, and is worn as blackened metal.
    for s in skullsrc:
        if s.mat != 3:
            continue
        reshape(s, [0, 1.673, 0], [0, 1.672, 0.015], [1.025, 0.92, 1.02])
        bind(s, 4, 8)
        ss.extend([s, bind(s.cut(slice(None)), 4, 9)])
    # Each Spectral Knight shoulder has a cap and three separate steel spikes.
    for group in groups([s for s in spectral if s.mat == 4]):
        count = len(group)
        if count == 68:
            # The engraved breastplate spans the ribs; the belly gives with the spine.
            for t in group:
                reshape(t, [0, 1.265, 0], [0, 1.325, 0.014], [1.025, 0.89, 1.12])
                bind(t, 2, 7)
                lower = np.clip((1.29 - t.pos[:, 1]) / 0.16, 0, 1) * 0.76
                t.bones[:] = (2, 1, 255, 255)
                t.weight[:, 1] = np.rint(127 * lower)
                t.weight[:, 0] = 127 - t.weight[:, 1]
                ss.append(t)
            continue
        if count not in (14, 3):
            continue
        pts = np.concatenate([t.pos for t in group])
        side = int(np.sign(pts[:, 0].mean()))
        arm = 20 if side > 0 else 11
        for t in group:
            reshape(t, [0.295 * side, 1.51, 0], [0.235 * side, 1.538, 0.006], [1.23, 1.13, 1.13])
            bind(t, 2, 7)
            outer = np.clip((np.abs(t.pos[:, 0]) - 0.15) / 0.23, 0, 1) * 0.30
            t.bones[:] = (2, arm, 255, 255)
            t.weight[:, 1] = np.rint(127 * outer)
            t.weight[:, 0] = 127 - t.weight[:, 1]
            ss.append(t)
    for s in spectral:
        if s.mat != 7:
            continue
        side = int(np.sign(s.pos[:, 0].mean()))
        joint = 21 if side > 0 else 12
        reshape(s, [0.74 * side, 1.415, -0.012], [0.575 * side, 1.462, -0.012], [0.88, 0.89, 0.78])
        ss.append(bind(s, joint, 18))
    # Dread's two skulls are distinct skinned ornaments in material eight.
    for s in dread:
        if s.mat != 8:
            continue
        side = int(np.sign(s.pos[:, 0].mean()))
        joint = 29 if side > 0 else 33
        reshape(s, [0.164 * side, 0.454, 0.131], [0.112 * side, 0.511, 0.152], [1.13, 1.13, 1.07])
        bind(s, joint, 10)
        ss.extend([s, bind(s.cut(slice(None)), joint, 11)])
    # A ridged steel nasal and a long central point run up through Daran's crown.
    center = []
    for y, z, half, depth in [
        (1.658, 0.145, 0.002, 0.004),
        (1.698, 0.142, 0.009, 0.010),
        (1.746, 0.106, 0.027, 0.018),
        (1.791, 0.081, 0.023, 0.017),
        (1.854, 0.057, 0.014, 0.012),
        (1.920, 0.027, 0.001, 0.003),
    ]:
        center.append(([-half, y, z], [0, y, z + depth], [half, y, z]))
    crest(ss, center, 12, 13)
    # Two narrow brow plates angle down towards the ridge, leaving the sockets open.
    for sign in (-1, 1):
        sec = []
        for x, y, z, rad in [
            (0.006, 1.689, 0.139, 0.003),
            (0.038, 1.709, 0.127, 0.010),
            (0.075, 1.729, 0.089, 0.010),
            (0.094, 1.736, 0.047, 0.002),
        ]:
            sec.append(
                ([x * sign, y - rad, z], [x * sign, y, z + 0.006], [x * sign, y + rad, z - 0.002])
            )
        crest(ss, sec, 12, 13)
        guard = []
        for x, y, z, w in [
            (0.080, 1.714, 0.073, 0.010),
            (0.079, 1.670, 0.072, 0.014),
            (0.068, 1.639, 0.081, 0.012),
            (0.045, 1.603, 0.103, 0.006),
            (0.026, 1.593, 0.106, 0.001),
        ]:
            guard.append(
                ([(x - w) * sign, y, z], [x * sign, y, z + 0.010], [(x + w) * sign, y, z - 0.005])
            )
        crest(ss, guard, 12, 13)
    forelocks(ss)
    # A recessed faceted ice stone set inside a brass-edged belt clasp.
    rings = []
    for rx, ry, z in [
        (0.070, 0.045, 0.144),
        (0.058, 0.037, 0.157),
        (0.045, 0.028, 0.158),
        (0.026, 0.016, 0.172),
    ]:
        rings.append(
            [
                [rx * math.cos(k * math.tau / 8), 1.028 + ry * math.sin(k * math.tau / 8), z]
                for k in range(8)
            ]
        )
    for j, mat in enumerate([14, 12, 15]):
        for k in range(8):
            l = (k + 1) % 8
            outer, inner = rings[j : j + 2]
            ss.append(fresh_triangle(outer[k], outer[l], inner[l], mat, 0, [0, 0, 1]))
            ss.append(fresh_triangle(outer[k], inner[l], inner[k], mat, 0, [0, 0, 1]))
    for k in range(8):
        ss.append(
            fresh_triangle(
                rings[-1][k],
                rings[-1][(k + 1) % 8],
                [0, 1.028, 0.182],
                17 if k in (1, 2) else 16,
                0,
                [0, 0, 1],
            )
        )
    actor.child(0x1110).child(0x1101).children = mats
    next(actor.each(0x1210)).tail = encode_strips(ss, len(mats))
    # The original disc already supplies these unaltered clips, with their original IDs.
    actor.child(0x2610).children = []
    return actor, blade_clone(sword, texture, material)
