"""Fit the approved blue-black hair and swept knee fins to the knight."""

import json
import struct
from collections import Counter
from pathlib import Path

import numpy as np
from knight import TEX, bind, material, texture
from mesh import Strip, encode_strips, groups, materials, strips
from records import Record, decode_surface, u32


def replace_hair(actor):
    bank = actor.child(0x1110).child(0x1001).children
    # Each stain follows the original bands of light in the existing indexed
    # texture. The palettes are the only hair bytes touched, mipmaps included.
    stops = np.asarray(
        [
            (4, 8, 15),
            (10, 16, 28),
            (18, 30, 47),
            (32, 50, 70),
            (52, 76, 98),
            (79, 104, 125),
        ],
        float,
    )
    for slot, mat in ((0, 0), (7, 19)):
        src = bank[slot]
        tid, _, _, _, _, colors = struct.unpack_from("<6I", src.tail)
        assert tid == u32(materials(actor)[mat].tail, 16)
        pixels = decode_surface(src)[:, :, :3].astype(float)
        luma = np.array([0.25, 0.55, 0.20])
        anchors = np.percentile(pixels @ luma, [0.2, 17, 50, 78, 94.4, 99.8])
        buf = bytearray(src.tail)
        palette = np.frombuffer(buf, dtype="u1", offset=24, count=colors * 4).reshape(
            -1, 4
        )
        lum = palette[:, :3] @ luma
        palette[:, :3] = np.rint(
            np.stack([np.interp(lum, anchors, channel) for channel in stops.T], axis=1)
        ).astype("u1")
        bank[slot] = Record(src.ty, src.ver, tail=bytes(buf))


def verts(tri):
    # Match geometry AND its UV island so a neighbouring plate cannot match.
    values = np.column_stack((np.rint(tri.pos * 4096), np.rint(tri.uv * 8192))).astype(
        int
    )
    return tuple(sorted(map(tuple, values)))


def kneecaps(donor, mat):
    results = {}
    for block in groups([s for s in donor if s.mat == mat]):
        if len(block) != 28:
            continue
        p = np.concatenate([t.pos for t in block])
        if not (0.32 < p[:, 1].min() < 0.51 and 0.25 < p[:, 2].max() < 0.29):
            continue
        results[1 if p[:, 0].mean() > 0 else -1] = block
    assert set(results) == {-1, 1}
    return results


def take_off_skulls(src, marr):
    folded = set()
    for side in (-1, 1):
        for native in marr[side]:
            t = native.cut(slice(None))
            mask = (t.pos[:, 1] > 0.48) & (t.pos[:, 1] < 0.64) & (t.pos[:, 2] > 0.112)
            t.pos[mask, 2] = 0.112 + (t.pos[mask, 2] - 0.112) * 0.11
            folded.add(verts(t))
    kept = []
    removed = Counter()
    for s in src:
        if s.mat in (10, 11):
            removed[s.mat] += len(s.pos) - 2
            continue
        if s.pos[:, 1].max() < 0.48 or s.pos[:, 1].min() > 0.66:
            kept.append(s)
            continue
        tris = list(s.triangles())
        keep = [t for t in tris if verts(t) not in folded]
        if len(keep) == len(tris):
            kept.append(s)
        else:
            removed[s.mat] += len(tris) - len(keep)
            kept.extend(keep)
    assert removed[1] == 56 and removed[10] == 64 and removed[11] == 64, removed
    return kept


def fit_actor(actor, original_marr, spectral, metal):
    replace_hair(actor)
    pieces = take_off_skulls(strips(actor), kneecaps(original_marr, 1))
    bank = actor.child(0x1110).child(0x1001).children
    ident = TEX + len(bank)
    luminance = metal @ np.array([0.26, 0.54, 0.20])
    low, high = np.array([11, 16, 22]), np.array([138, 150, 160])
    bank.append(texture(ident, low + (high - low) * luminance[:, :, None] ** 1.32))
    palette = materials(actor)
    plate = len(palette)
    palette.append(material(ident))
    for color in [(54, 66, 78), (90, 106, 117), (135, 152, 161)]:
        palette.append(material(color=color))
    panels = kneecaps(spectral, 0)
    fittings = json.loads(Path(__file__).with_name("fins.json").read_text())
    for side, fitting in zip((-1, 1), fittings):
        bone = 29 if side > 0 else 33
        tips = {r["face"]: r for r in fitting["tip_facets"]}
        for i, original in enumerate(panels[side]):
            t = original.cut(slice(None))
            point = t.pos[:, 2] > 0.247
            t.pos[point, 1] = 0.463
            t.pos[point, 2] = 0.222
            t.pos = (t.pos - [side * 0.164, 0.426, 0.015]) * [0.96, 0.90, 0.72] + [
                side * 0.106,
                0.55,
                0.065,
            ]
            bind(t, bone, plate)
            n = t.n / np.array([0.96, 0.90, 0.72])
            t.n = n / np.maximum(1e-7, np.linalg.norm(n, axis=1))[:, None]
            if i in tips:
                t.mat = plate + 1 + tips[i]["finish"]
                t.n[:] = np.asarray(tips[i]["normal"]) / 127
            pieces.append(t)
        # These twelve artist-fitted facets are in native position, UV and normal units.
        for f in fitting["fins"]:
            t = Strip(
                0,
                np.asarray(f["position"]) / 4096,
                np.asarray(f["uv"]) / 8192,
                np.tile(np.asarray(f["normal"]) / 127, (3, 1)),
                np.zeros((3, 4), "u1"),
                np.zeros((3, 4), "u1"),
            )
            pieces.append(bind(t, bone, plate + 1 + f["finish"]))
    next(actor.each(0x1210)).tail = encode_strips(pieces, len(palette))
