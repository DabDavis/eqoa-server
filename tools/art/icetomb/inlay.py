"""Fit the blade's two luminous edge materials to the moving armor."""

import itertools
import math
import struct
from collections import defaultdict

import numpy as np
from knight import TEX, fresh_triangle, material, texture
from mesh import encode_strips, groups, materials, strips
from PIL import Image, ImageFilter
from records import Record


def positions(row):
    return tuple(np.rint(row * 4096).astype(int))


def open_edges(group):
    users = defaultdict(list)
    for t in group:
        for i, j, k in ((0, 1, 2), (1, 2, 0), (2, 0, 1)):
            a, b = positions(t.pos[i]), positions(t.pos[j])
            if a != b:
                users[tuple(sorted((a, b)))].append((t, i, j, k))
    return [entries[0] for entries in users.values() if len(entries) == 1]


def sample(values, uv):
    h, w = values.shape
    x, y = (uv * np.array([w, h]) - 0.5).T
    ix = np.floor(x).astype(int)
    fx = x - ix
    iy = np.floor(y).astype(int)
    fy = y - iy
    return (
        (1 - fx) * (1 - fy) * values[iy % h, ix % w]
        + fx * (1 - fy) * values[iy % h, (ix + 1) % w]
        + (1 - fx) * fy * values[(iy + 1) % h, ix % w]
        + fx * fy * values[(iy + 1) % h, (ix + 1) % w]
    )


def metal_edges(group, values):
    found = []
    for t, i, j, k in open_edges(group):
        # Read just inside the silhouette to measure the former gold bevel.
        v = t.uv
        mix = np.linspace(0.08, 0.92, 11)[:, None]
        mid = v[i] * mix + v[j] * (1 - mix)
        tests = [sample(values, mid * (1 - f) + v[k] * f) for f in (0.01, 0.04, 0.08)]
        found.append((t, i, j, k, np.max(tests, axis=0)))
    return found


def blade_finish(record):
    # A held item passes through the native hand dye. Body material colours
    # use those same post-dye values so their emission matches the equipped blade.
    hand_color = "A5E6FF"
    dye = np.frombuffer(bytes.fromhex(hand_color), dtype="u1").astype(float)
    color = np.frombuffer(record.tail, dtype="u1", count=3, offset=28).astype(float)
    emission = np.frombuffer(record.tail, dtype="u1", count=3, offset=8).astype(float)

    def nearest(c):
        return np.floor(c + 0.5).astype("u1")

    def glow(c):
        return nearest(dye * c.max() / 255)

    strength = (color.max() - color.min()) / color.max()
    tint = nearest(color * (0.75 + 0.25 * dye / 255))
    return tuple(nearest(tint * (1 - strength) + glow(color) * strength)), tuple(glow(emission))


def alpha_texture(ident, values):
    # The native palette holds white RGB and an 8-bit edge coverage in alpha.
    layer = Image.fromarray(np.rint(np.clip(values, 0, 1) * 255).astype("u1"))
    w, h = layer.size
    count = min(w, h).bit_length()
    buf = bytearray(struct.pack("<6I", ident, w, h, 1, count, 256))
    buf += b"".join(bytes((255, 255, 255, k)) for k in range(256))
    for i in range(count):
        level = layer if i == 0 else layer.resize((max(1, w >> i), max(1, h >> i)), Image.Resampling.BOX)
        buf += struct.pack("<I", level.width) + level.tobytes()
    return Record(0x1000, 0, tail=bytes(buf))


def resize_float(data, size):
    pic = Image.fromarray(data.astype("float32"))
    return np.clip(np.asarray(pic.resize(size, Image.Resampling.BICUBIC)), 0, 1)


def skeleton(mask):
    # Thin the old engraved trim to one centreline per band. It follows the
    # donor atlas, including both bracers' scallops and the breastplate's V.
    a = np.pad(mask.astype("u1"), 1)
    while True:
        removed = 0
        for second in (False, True):
            p = [
                a[:-2, 1:-1],
                a[:-2, 2:],
                a[1:-1, 2:],
                a[2:, 2:],
                a[2:, 1:-1],
                a[2:, :-2],
                a[1:-1, :-2],
                a[:-2, :-2],
            ]
            count = sum(p)
            rises = sum(((p[i] == 0) & (p[(i + 1) % 8] > 0)).astype("u1") for i in range(8))
            preserve = (
                (p[0] * p[2] * p[6] + p[0] * p[4] * p[6])
                if second
                else (p[0] * p[2] * p[4] + p[2] * p[4] * p[6])
            )
            drop = (a[1:-1, 1:-1] > 0) & (count >= 2) & (count <= 6) & (rises == 1) & (preserve == 0)
            removed += drop.sum()
            a[1:-1, 1:-1][drop] = 0
        if removed == 0:
            return a[1:-1, 1:-1]


def repolish(raw):
    r, g, b = raw.transpose(2, 0, 1)
    val = 0.25 * r + 0.55 * g + 0.20 * b
    warm = np.clip((np.minimum(r - b, g - b) - 0.045) * 9, 0, 1)
    steel = np.array([7, 10, 14]) + val[:, :, None] ** 1.65 * np.array([164, 174, 179])
    seat = np.array([10, 23, 32]) + val[:, :, None] ** 1.14 * np.array([60, 102, 128])
    return steel * (1 - warm[:, :, None]) + seat * warm[:, :, None], warm


def engraved_masks(warm):
    h, w = warm.shape
    # Trace at double resolution and soften at the atlas's subtexel scale.
    tracing = resize_float(warm, (w * 2, h * 2))
    spine = Image.fromarray((skeleton(tracing > 0.40) * 255).astype("u1"))
    size = (w * 4, h * 4)
    broad = (
        np.asarray(
            spine.filter(ImageFilter.MaxFilter(5))
            .filter(ImageFilter.GaussianBlur(0.8))
            .resize(size, Image.Resampling.BICUBIC)
        )
        / 255
    )
    fine = (
        np.asarray(spine.filter(ImageFilter.GaussianBlur(0.60)).resize(size, Image.Resampling.BICUBIC))
        / 255
    )
    w = resize_float(warm, size)
    bevel = w * (0.46 + 0.53 * broad)
    highlight = w * np.minimum(1, fine * 2.05)
    return bevel, highlight


def curve_distance(u, v, points):
    dist = np.full_like(u, 1e4, dtype=float)
    for (x0, y0), (x1, y1) in itertools.pairwise(points):
        dx = x1 - x0
        dy = y1 - y0
        f = np.clip(((u - x0) * dx + (v - y0) * dy) / (dx * dx + dy * dy), 0, 1)
        dist = np.minimum(dist, (u - x0 - f * dx) ** 2 + (v - y0 - f * dy) ** 2)
    return np.sqrt(dist)


def seam_masks():
    # Atlas coordinates are on the original 128 px Marr metal map. Cast light
    # along the actual rolled edges rather than drawing horizontal body stripes.
    norm = 8
    v, u = np.indices((32 * norm, 128 * norm), dtype=float)
    u = (u + 0.5) / norm
    v = 96 + (v + 0.5) / norm
    rows = [95.7, 99, 103, 106, 109, 112, 114, 116, 118, 120, 122, 124, 125, 126, 127.1, 128.3]
    us = [
        [
            21.60,
            21.60,
            21.55,
            21.30,
            20.65,
            19.60,
            18.55,
            17.30,
            15.75,
            13.75,
            11.40,
            8.70,
            6.80,
            4.60,
            2.70,
            2.25,
        ],
        [
            39.60,
            39.60,
            39.55,
            39.25,
            38.65,
            37.55,
            36.45,
            35.20,
            33.75,
            31.68,
            29.05,
            26.15,
            24.15,
            22.00,
            20.05,
            18.70,
        ],
        [
            57.55,
            57.55,
            57.45,
            57.15,
            56.55,
            55.45,
            54.35,
            53.08,
            51.65,
            49.55,
            46.90,
            43.90,
            41.65,
            39.25,
            37.05,
            35.55,
        ],
    ]
    # Include the narrow binding that turns around the top plate at the clasp.
    paths = [list(zip(centres, rows)) for centres in us]
    paths += [[(2.24, 95.7), (2.22, 119.0), (2.28, 124.5), (2.46, 126.7), (2.7, 127.1)]]
    d = np.minimum.reduce([curve_distance(u, v, path) for path in paths])
    broad = np.clip((0.50 + 0.11 - d) / 0.21, 0, 1)
    core = np.clip((0.165 + 0.07 - d) / 0.14, 0, 1) * 0.97
    return broad, core


def samples_mask(tri, mask):
    # This guard only limits duplicate triangles; the texture masks determine
    # the pixel coverage. Padding covers the bilinear footprint at UV edges.
    h, w = mask.shape
    lo = np.floor(tri.uv.min(0) * [w, h] - 1.5).astype(int)
    hi = np.ceil(tri.uv.max(0) * [w, h] + 1.5).astype(int)
    xx = np.arange(lo[0], min(hi[0] + 1, lo[0] + w)) % w
    yy = np.arange(lo[1], min(hi[1] + 1, lo[1] + h)) % h
    return bool(np.any(mask[np.ix_(yy, xx)] > 0.025))


def clasp(ss, broad, fine):
    def ring(f):
        rx = 0.070 - 0.012 * f
        ry = 0.045 - 0.008 * f
        z = 0.144 + 0.013 * f
        return [
            (rx * math.cos(k * math.tau / 8), 1.028 + ry * math.sin(k * math.tau / 8), z)
            for k in range(8)
        ]

    for start, end, m in ((0, 0.22, fine), (0.22, 1, broad)):
        outer, inner = ring(start), ring(end)
        for k in range(8):
            j = (k + 1) % 8
            for points in ((outer[k], outer[j], inner[j]), (outer[k], inner[j], inner[k])):
                ss.append(fresh_triangle(*points, m, 0, [0, 0, 1]))


def engraved_rims(src, warm):
    regions = []
    for group in groups([s for s in src if s.mat == 7]):
        if len(group) not in (14, 68):
            continue
        paths = []
        for t, i, j, k, samples in metal_edges(group, warm):
            if samples.mean() > 0.32:
                paths.append(t.pos[[i, j]])
        regions.append((group, paths, 0.0067 if len(group) == 14 else 0.0062, 0.0022, True))
    return regions


def toe_strips(src):
    # The disc wraps its toe artwork over several UV islands. Agree on the
    # crossing of every common 3D edge before placing the two colour bands.
    lines = []
    crossings = defaultdict(list)
    faces = []
    for s in src:
        if s.mat != 21:
            continue
        for t in s.triangles():
            faces.append(t)
            uv = t.uv * 128
            v = uv[:, 1] - 128 * math.floor(np.median(t.uv[:, 1]) - 0.00001) - 105.75
            if v.min() >= 0 or v.max() <= 0 or uv[:, 0].max() < 64:
                continue
            hits = []
            for i, j in ((0, 1), (1, 2), (2, 0)):
                if v[i] * v[j] >= 0:
                    continue
                p, q = t.pos[[i, j]]
                key = tuple(sorted((positions(p), positions(q))))
                f = v[i] / (v[i] - v[j])
                hits.append(key)
                crossings[key].append(p * (1 - f) + q * f)
            if len(hits) == 2:
                lines.append(hits)
    means = {key: np.mean(ps, axis=0) for key, ps in crossings.items()}
    return faces, [(means[left], means[right]) for left, right in lines], 0.0030, 0.00112, False


def paint_mesh(regions, ss, register):
    # Give each native face a small UV tile and paint the distance to the actual
    # edge on it. Adjacent faces evaluate the very same curve at their boundary.
    # This also rounds the joins where several faces meet at a breastplate corner.
    tile = 128
    margin = 5
    span = tile - 2 * margin
    yy, xx = np.indices((tile, tile), dtype=float)
    x = (xx + 0.5 - margin) / span
    y = (yy + 0.5 - margin) / span
    inside = (x >= -0.02) & (y >= -0.02) & (x + y < 1.02)
    tiles = []
    for faces, paths, width, narrow, taper in regions:
        degree = defaultdict(int)
        for a, b in paths:
            degree[positions(a)] += 1
            degree[positions(b)] += 1
        for t in faces:
            v = t.pos
            if np.linalg.norm(np.cross(v[1] - v[0], v[2] - v[0])) < 1e-8:
                continue
            choices = [
                (a, b)
                for a, b in paths
                if np.all(np.maximum(a, b) >= v.min(0) - width - 0.002)
                and np.all(np.minimum(a, b) <= v.max(0) + width + 0.002)
            ]
            if not choices:
                continue
            grid = v[0] + x[:, :, None] * (v[1] - v[0]) + y[:, :, None] * (v[2] - v[0])
            band = np.zeros((tile, tile), dtype="float32")
            core = band.copy()
            for a, b in choices:
                step = b - a
                length = np.linalg.norm(step)
                if length < 1e-7:
                    continue
                f = np.clip(np.einsum("ijk,k->ij", grid - a, step) / (length * length), 0, 1)
                distance = np.linalg.norm(grid - a - f[:, :, None] * step, axis=2)
                weight = 1.0
                if taper and degree[positions(a)] == 1:
                    weight = np.clip(f * length / 0.014, 0, 1)
                if taper and degree[positions(b)] == 1:
                    weight = weight * np.clip((1 - f) * length / 0.014, 0, 1)
                band = np.maximum(band, weight * np.clip((width + 0.00045 - distance) / 0.0009, 0, 1))
                core = np.maximum(core, weight * np.clip((narrow + 0.00035 - distance) / 0.0007, 0, 1))
            if np.max(band[inside]) > 0.02:
                tiles.append((t, band, core))
    for start in range(0, len(tiles), 64):
        page = tiles[start : start + 64]
        rows = 1 << (math.ceil(len(page) / 8) - 1).bit_length()
        out = [np.zeros((rows * tile, 8 * tile), dtype="float32") for _ in range(2)]
        for i, (_, band, core) in enumerate(page):
            tx = i % 8 * tile
            ty = i // 8 * tile
            for dst, im in zip(out, (band, core)):
                dst[ty : ty + tile, tx : tx + tile] = im
        ids = register(out)
        size = np.array([tile * 8, tile * rows])
        for i, (t, _, _) in enumerate(page):
            coords = (
                np.array([[0, 0], [span, 0], [0, span]])
                + [i % 8 * tile + margin, i // 8 * tile + margin]
            ) / size
            for m in ids:
                face = t.cut(slice(None))
                face.uv = coords
                face.mat = m
                face.pos += face.n * 0.00045
                ss.append(face)
    return len(tiles)


def inlay(actor, sword, textures):
    blade_mats = materials(next(sword.each(0x2000)))
    edge = [blade_finish(m) for m in blade_mats[5:7]]
    bank = actor.child(0x1110).child(0x1001).children
    mats = materials(actor)

    def register(arr):
        indices = []
        for coverage, (color, emission) in zip(arr, edge):
            texid = TEX + len(bank)
            bank.append(alpha_texture(texid, coverage))
            m = len(mats)
            mats.append(material(texid, color, emission, blend=3))
            indices.append(m)
        return tuple(indices)

    src = strips(actor)
    ss = [s for s in src if s.mat != 14]
    mats[14] = material(0, *edge[0])
    clasp_core = len(mats)
    mats.append(material(0, *edge[1]))
    clasp(ss, 14, clasp_core)
    art = [
        (1, 0xD5301582, (1, 4, 20, 21)),
        (2, 0xB0F60F1B, (2, 3)),
        (4, 0x704DDCD3, (7,)),
        (5, 0xDBE825CD, (18,)),
        (6, 0xBD308F78, (12, 13)),
    ]
    overlays = {}
    for slot, ident, surface_ids in art:
        cold, warm = repolish(textures[ident])
        bank[slot] = texture(TEX + slot, cold)
        if slot == 4:
            shoulder_gold = warm
            # The old hammered bevel is blue steel behind its fine luminous rim.
            overlays[7] = (register((warm * 0.19,)), warm)
            continue
        if (warm > 0.45).sum() < 3:
            continue
        band, sliver = engraved_masks(warm)
        target = register((band, sliver))
        for m in surface_ids:
            overlays[m] = (target, warm)
    seam_ids = register(seam_masks())
    regions = engraved_rims(src, shoulder_gold) + [toe_strips(src)]
    paint_mesh(regions, ss, register)
    for s in src:
        if s.mat not in overlays and s.mat != 4:
            continue
        for t in s.triangles():
            if s.mat in overlays:
                target, warm = overlays[s.mat]
                if samples_mask(t, warm):
                    for m in target:
                        copy = t.cut(slice(None))
                        copy.mat = m
                        ss.append(copy)
            if s.mat != 4:
                continue
            uv = t.uv * 128
            if np.any(uv[:, 1] < 95.5) or uv[:, 0].max() > 63.5:
                continue
            for m in seam_ids:
                copy = t.cut(slice(None))
                copy.mat = m
                copy.uv[:, 0] = uv[:, 0] / 128
                copy.uv[:, 1] = (uv[:, 1] - 96) / 32
                ss.append(copy)
    next(actor.each(0x1210)).tail = encode_strips(ss, len(mats))
