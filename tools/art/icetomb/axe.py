"""Fit both emissive cutting edges of the native barbed ice axe."""

import struct
from collections import defaultdict

import numpy as np
from records import u32

GLOW_AXE = 0xE7FA3491
TRIM = 2
BEVEL_WIDTH = 0.010
CORE_WIDTH = 0.003


def unpack(simple):
    b = simple.child(0x1200).tail
    _, kind, _, ns, _, ps, us, _ = struct.unpack_from("<I7i", b)
    assert kind == 2
    p = 32
    out = []
    for k in range(ns):
        length, mat = struct.unpack_from("<ii", b, p)
        p += 8
        buf = np.frombuffer(b, "u1", count=length * 17, offset=p).reshape(-1, 17).copy()
        p += length * 17
        pos = (
            np.ascontiguousarray(buf[:, :6]).view("<i2").reshape(-1, 3).astype(float)
            / 2**ps
        )
        uv = (
            np.ascontiguousarray(buf[:, 6:10]).view("<i2").reshape(-1, 2).astype(float)
            / 2**us
        )
        normals = buf[:, 10:13].view("i1").astype(float) / 127
        out.append((mat, pos, uv, normals, buf))
    assert p == len(b)
    return out


def faces(simple):
    out = []
    for m, pos, uv, n, buf in unpack(simple):
        for j in range(len(pos) - 2):
            ids = [j, j + 1, j + 2] if j % 2 == 0 else [j + 1, j, j + 2]
            tri = pos[ids]
            norm = np.cross(tri[2] - tri[0], tri[1] - tri[0])
            length = np.linalg.norm(norm)
            if length < 1e-8:
                continue
            out.append((m, tri, uv[ids], n[ids], norm / length))
    return out


def edge_key(a, b):
    return tuple(sorted((tuple(a), tuple(b))))


def replace_id(record, ident):
    record.tail = struct.pack("<I", ident) + record.tail[4:]


def cutting_edges(sprite):
    # The bevel meets its mirror at the sharpened edge. Interior panel seams
    # and transitions from the blue rim to the black blade are excluded.
    adjacent = defaultdict(list)
    for material, points, _, _, _ in faces(sprite):
        if material not in (2, 3):
            continue
        side = np.sign(points[:, 1].mean())
        for i, j in ((0, 1), (1, 2), (2, 0)):
            adjacent[edge_key(points[i], points[j])].append((material, side))
    segments = []
    for (a, b), neighbors in adjacent.items():
        if len(neighbors) != 2 or any(material != TRIM for material, _ in neighbors):
            continue
        if neighbors[0][1] * neighbors[1][1] < 0 and a[1] == b[1] == 0:
            segments.append((a, b))
    assert len(segments) >= 20
    # Every original sharpened segment must have a partner on the opposite bit.
    pairs = {edge_key(a, b) for a, b in segments}
    for a, b in pairs:
        assert edge_key((-a[0], a[1], a[2]), (-b[0], b[1], b[2])) in pairs
    return np.asarray(segments)


def distances(points, segments):
    starts = segments[:, 0]
    delta = segments[:, 1] - starts
    vectors = points[:, None, :] - starts
    f = np.clip(
        np.einsum("vsi,si->vs", vectors, delta) / np.sum(delta**2, axis=1), 0, 1
    )
    return np.linalg.norm(vectors - f[:, :, None] * delta, axis=2).min(axis=1)


def cut_polygon(poly, threshold, keep_below):
    # Vertices carry all native attributes and the signed bevel coordinate.
    # Interpolation at a shared triangle edge gives both polygons the same join.
    out = []
    prev = poly[-1]
    for cur in poly:
        prev_in = prev[-1] <= threshold if keep_below else prev[-1] >= threshold
        cur_in = cur[-1] <= threshold if keep_below else cur[-1] >= threshold
        if prev_in != cur_in:
            t = (threshold - prev[-1]) / (cur[-1] - prev[-1])
            intersection = prev + (cur - prev) * t
            intersection[-1] = threshold
            out.append(intersection)
        if cur_in:
            out.append(cur)
        prev = cur
    return out


def pack_triangle(vertices, material, position_scale, uv_scale, edge_side=None):
    data = bytearray(struct.pack("<ii", 3, material))
    coords = np.rint(np.stack(vertices)[:, :3] * position_scale).astype(int)
    if np.linalg.norm(np.cross(coords[1] - coords[0], coords[2] - coords[0])) < 1:
        return b""
    for position, v in zip(coords, vertices):
        if edge_side is None:
            uv = np.rint(v[3:5] * uv_scale).astype(int)
            normal = np.rint(np.clip(v[5:8], -1, 1) * 127).astype(int)
            rgba = np.rint(v[8:12]).clip(0, 255).astype(int)
        else:
            # Match the normal and vertex modulation of the reference sword edge.
            uv = (0, 0)
            normal = (0, 127 * edge_side, 0)
            rgba = (255, 255, 255, 255)
        data.extend(struct.pack("<5h3b4B", *position, *uv, *normal, *rgba))
    return bytes(data)


def model_bevel(sprite, materials_from_sword):
    materials = sprite.child(0x1110).child(0x1101).children
    original_trim = materials[TRIM]
    bevel, core = materials_from_sword
    bevel_index = len(materials)
    materials.extend((bevel, core))
    # Keep the original metal map across the wide inner section. The texture
    # modulates the same diffuse and emission values as the sword's blue bevel.
    old = original_trim.tail
    inner = bytearray(old)
    inner[8:11] = bevel.tail[8:11]
    inner[28:31] = bevel.tail[28:31]
    original_trim.tail = bytes(inner)
    segments = cutting_edges(sprite)
    prim = sprite.child(0x1200)
    header = bytearray(prim.tail[:32])
    pscale = 2 ** u32(header, 20)
    uscale = 2 ** u32(header, 24)
    output = bytearray()
    nstrips = nvertices = 0
    counts = defaultdict(int)
    for mat, pos, uv, normals, packed in unpack(sprite):
        if mat != TRIM:
            output += struct.pack("<ii", len(pos), mat) + packed.tobytes()
            nstrips += 1
            nvertices += len(pos)
            continue
        distance = distances(pos, segments)
        attrs = np.column_stack((pos, uv, normals, packed[:, 13:17], distance))
        for j in range(len(pos) - 2):
            ids = [j, j + 1, j + 2] if j % 2 == 0 else [j + 1, j, j + 2]
            tri = attrs[ids]
            zside = np.sign(tri[:, 1].mean())
            if (
                not zside
                or np.linalg.norm(
                    np.cross(tri[1, :3] - tri[0, :3], tri[2, :3] - tri[0, :3])
                )
                < 1e-9
            ):
                continue
            inner_piece = cut_polygon(tri, BEVEL_WIDTH, False)
            lip = cut_polygon(tri, BEVEL_WIDTH, True)
            mid_piece = cut_polygon(lip, CORE_WIDTH, False) if lip else []
            bright_piece = cut_polygon(lip, CORE_WIDTH, True) if lip else []
            for poly, m, side in (
                (inner_piece, mat, None),
                (mid_piece, bevel_index, int(zside)),
                (bright_piece, bevel_index + 1, int(zside)),
            ):
                for k in range(1, len(poly) - 1):
                    raw = pack_triangle(
                        [poly[0], poly[k], poly[k + 1]], m, pscale, uscale, side
                    )
                    if raw:
                        output += raw
                        nstrips += 1
                        nvertices += 3
                        counts[(m, int(zside))] += 1
    assert all(
        counts[(m, 1)] == counts[(m, -1)] > 0 for m in (bevel_index, bevel_index + 1)
    )
    struct.pack_into("<I", header, 0, GLOW_AXE + 3)
    struct.pack_into("<III", header, 8, len(materials), nstrips, nvertices)
    prim.tail = bytes(header + output)
    print(
        "Sharpened native segments",
        len(segments),
        "trim triangles by material and face",
        dict(counts),
        flush=True,
    )


def make_axe(group, sword):
    sprite = next(group.each(0x2000))
    blade = next(sword.each(0x2000))
    old_sprite = u32(sprite.child(0x2001).tail, 0)
    model_bevel(sprite, blade.child(0x1110).child(0x1101).children[5:7])
    replace_id(group.child(0x2C10), GLOW_AXE)
    replace_id(sprite.child(0x2001), GLOW_AXE + 1)
    replace_id(sprite.child(0x1110).child(0x1111), GLOW_AXE + 2)
    # The original item archive already owns the retail surfaces and emitters.
    sprite.child(0x1110).child(0x1001).children = []
    group.child(0x2C20).children = [sprite]
    table = group.child(0x2C30)
    refs = bytearray(table.tail)
    changed = 0
    for i in range(u32(refs, 0)):
        offset = 4 + 32 * i
        if u32(refs, offset) == old_sprite:
            struct.pack_into("<I", refs, offset, GLOW_AXE + 1)
            changed += 1
    assert changed == 1
    table.tail = bytes(refs)
    return group
