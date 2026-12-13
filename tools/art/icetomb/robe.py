"""Build Tunare and her bone-bound crimson robe effects from a Frontiers disc."""

import copy
import json
import struct
import zlib
from pathlib import Path

import numpy as np
from knight import material
from mesh import encode_strips, materials, strips
from records import Record, find_sprites, iso_entries, iso_file, u32

TUNARE, HUMAN, ACTOR = 0x9C040E7F, 0x0D537335, 0xE7FA3501


def unpack_csf(raw):
    at = struct.unpack_from("<Q", raw, 24)[0]
    chunks = []
    for _ in range(u32(raw, 4)):
        packed, size = struct.unpack_from("<II", raw, at)
        data = zlib.decompress(raw[at + 8 : at + 8 + packed])
        assert len(data) == size
        chunks.append(data)
        at += 8 + packed
    return b"".join(chunks)


def forest(data):
    at = struct.unpack_from("<Q", data, 16)[0]
    while at + 12 <= len(data) and data[at : at + 2] != b"\0\0":
        node, at = Record.from_bytes(data, at)
        yield node


def rig(c):
    raw = c.child(0x2400).tail
    offset = 4 + 4 * u32(raw, 0)
    return offset, [
        struct.unpack_from("<i8fi3f", raw, offset + 4 + 52 * i)
        for i in range(u32(raw, offset))
    ]


def visible(t):
    if t.mat in (1, 2, 3, 4):
        return True
    if t.mat != 0:
        return False
    center = t.pos.mean(0)
    uv = t.uv.mean(0) % 1
    hand = abs(center[0]) > 0.635 and not (uv[0] < 0.32 and uv[1] < 0.35)
    return (
        hand
        or (abs(t.pos[:, 0]).max() < 0.115 and center[1] > 1.31)
        or center[1] < 0.19
    )


def make_robe(iso, recipe, variant=None):
    with iso.open("rb") as f:
        files = iso_entries(f)
        bodies = find_sprites(iso_file(f, files, "CHAR.ESF"), {TUNARE, HUMAN})
        cloth = unpack_csf(iso_file(f, files, "CHARCUST.CSF"))
        items = iso_file(f, files, "ITEM.ESF")
    tun, donor = bodies[TUNARE], bodies[HUMAN]
    settings = json.loads(recipe.read_text())
    actor = ACTOR
    if variant:
        actor = int(variant["actor_id"], 16)
        settings["garment"]["cloth_dye_rgba"] = variant["cloth_dye_rgba"]
        settings["aura"]["glow_rgba"] = variant["glow_rgba"]
    glow = np.array(list(bytes.fromhex(settings["aura"]["glow_rgba"])[:3])) / 255.
    assert int(settings["character"]["dict_id"], 16) == TUNARE
    heads, donor_bones = rig(tun), rig(donor)[1]
    off, bones = heads
    needed = {int(m["texture_id"], 16) for m in settings["garment"]["surfaces"]}
    textures = {
        u32(n.tail, 0): n
        for root in forest(cloth)
        for n in root.each(0x1000)
        if u32(n.tail, 0) in needed
    }
    body_mesh = [t for s in strips(tun) for t in s.triangles() if visible(t)]
    palette = tun.child(0x1110)
    if variant:
        # The original Queen already supplies the shared body surfaces.
        palette.child(0x1001).children = []
    mats = materials(tun)
    del mats[5:]
    for j, surface in enumerate(settings["garment"]["surfaces"]):
        key = int(surface["texture_id"], 16)
        tex = copy.deepcopy(textures[key])
        data = bytearray(tex.tail)
        tex_id = actor + 8 + j
        struct.pack_into("<I", data, 0, tex_id)
        rgba = np.frombuffer(data, "u1", count=4 * u32(data, 20), offset=24).reshape(
            -1, 4
        )
        dye = np.frombuffer(
            bytes.fromhex(settings["garment"]["cloth_dye_rgba"]), dtype="u1"
        )
        rgba[:, :3] = np.rint(rgba[:, :3].astype(float) * dye[:3] / 255).astype("u1")
        tex.tail = bytes(data)
        palette.child(0x1001).children.append(tex)
        mats.append(material(tex_id, blend=0))
        fitted = 0
        for s in strips(donor):
            if s.mat != surface["donor_palette_entry"]:
                continue
            for t in s.triangles():
                if (
                    np.linalg.norm(np.cross(t.pos[1] - t.pos[0], t.pos[2] - t.pos[0]))
                    <= 1e-10
                ):
                    continue
                # Every joint used by the actual garment has exactly the same world bind.
                # Its original positions, normals, joints and weights therefore skin directly to Tunare.
                for i in np.unique(t.bones[t.weight > 0]):
                    assert bones[i][:9] == donor_bones[i][:9], i
                t.mat = 5 + j
                body_mesh.append(t)
                fitted += 1
        assert fitted == surface["high_detail_triangles"], fitted
    next(tun.each(0x1210)).tail = encode_strips(body_mesh, len(mats))

    def head_id(n, ident):
        n.tail = struct.pack("<I", ident) + bytes(n.tail[4:])

    head_id(tun.child(0x2710), actor)
    head_id(palette.child(0x1111), actor + 1)
    head = next(tun.each(0x2321))
    head.tail = struct.pack("<II", actor + 2, actor + 1) + bytes(head.tail[8:])
    tun.child(0x2900).tail = struct.pack("<III", 1, actor + 2, 0)
    tun.child(0x2610).children = []  # native clips already resolve through CHAR.ESF
    tun.child(0x2930).tail = struct.pack("<7i", 2, 0, 5, 1, 3, 6, 1)
    definition = next(
        n
        for root in forest(items)
        for n in root.each(0xC000)
        if u32(n.child(0xC010).tail, 0) == 0xCB35AE2F
    )
    assert u32(definition.child(0xC020).tail, 0) == 0x61C1C6F3
    original = bytes(definition.child(0xC020).tail)
    rig_record = tun.child(0x2400)
    skeleton = bytearray(rig_record.tail)
    sites = json.loads(Path(__file__).with_name("robe-sites.json").read_text())
    struct.pack_into("<I", skeleton, off, len(bones) + len(sites))
    parts = bytearray(struct.pack("<I", len(sites)))
    fx = []
    for j, site in enumerate(sites):
        setting = j / (len(sites) - 1)
        # The authored joint is already in native bind space under its animated parent.
        skeleton.extend(
            struct.pack(
                "<i8fi3f",
                site["parent"],
                *site["quaternion"],
                site["scale"],
                *site["position"],
                0,
                1,
                1,
                1,
            )
        )
        effect = Record.from_bytes(definition.serialize(), 0)[0]
        id = actor + 64 + j
        head_id(effect.child(0xC010), id)
        effect.children = [c for c in effect.children if c.ty != 0x1000]
        attrs = bytearray(original)
        scalars = list(struct.unpack_from("<13f", attrs, 24))
        scalars[5] = (0.09 + 0.104 * setting) / scalars[3]
        for k in (7, 8, 9, 10):
            scalars[k] *= 0.042 + 0.053 * setting
        struct.pack_into("<13f", attrs, 24, *scalars)
        colors = np.frombuffer(attrs, "<f4", count=128, offset=108).reshape((-1, 4))
        colors[:, :3] = colors[:, :3].max(axis=1)[:, None] * glow
        effect.child(0xC020).tail = bytes(attrs)
        fx.append(effect)
        parts.extend(struct.pack("<I7i", id, 0, 0, len(bones) + j, 0, 0, 0, 0))
    rig_record.tail = bytes(skeleton)
    tun.child(0x2960).tail = bytes(parts)
    return (
        b"FJBO"
        + bytes(12)
        + struct.pack("<q", 24)
        + tun.serialize()
        + b"".join(n.serialize() for n in fx)
    )
