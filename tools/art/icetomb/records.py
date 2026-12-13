"""Read the operator's Frontiers disc and its native model records."""

import struct

import numpy as np


def u16(v, p):
    return struct.unpack_from("<H", v, p)[0]


def u32(v, p):
    return struct.unpack_from("<I", v, p)[0]


def iso_entries(f):
    f.seek(16 * 2048)
    vd = f.read(2048)
    if vd[:7] != b"\x01CD001\x01":
        raise ValueError("Expected a primary ISO 9660 volume descriptor")
    found, seen = {}, set()

    def walk(lba, size):
        if lba in seen:
            return
        seen.add(lba)
        f.seek(lba * 2048)
        data = f.read(size)
        p = 0
        while p < len(data):
            n = data[p]
            if not n:
                p = ((p // 2048) + 1) * 2048
                continue
            entry = data[p : p + n]
            p += n
            name = entry[33 : 33 + entry[32]]
            if name in (b"\x00", b"\x01"):
                continue
            tag = name.decode("ascii").split(";")[0].upper()
            start, length = u32(entry, 2), u32(entry, 10)
            if entry[25] & 2:
                walk(start, length)
            else:
                found.setdefault(tag, (start * 2048, length))

    root = vd[156:]
    walk(u32(root, 2), u32(root, 10))
    return found


def iso_file(f, entries, name):
    start, length = entries[name]
    f.seek(start)
    data = f.read(length)
    if len(data) != length:
        raise ValueError("Incomplete disc entry " + name)
    return data


class Record:
    def __init__(self, ty, ver, children=(), tail=b""):
        self.ty = ty
        self.ver = ver
        self.children = list(children)
        self.tail = tail

    @classmethod
    def from_bytes(cls, buf, start):
        ty, ver, length, count = struct.unpack_from("<HhII", buf, start)
        p = start + 12
        end = p + length
        if end > len(buf):
            raise ValueError(f"Truncated ESF record at {start:x}")
        kids = []
        for _ in range(count):
            kid, p = cls.from_bytes(buf, p)
            kids.append(kid)
        return cls(ty, ver, kids, buf[p:end]), end

    def serialize(self):
        body = b"".join(k.serialize() for k in self.children) + self.tail
        return struct.pack("<HhII", self.ty, self.ver, len(body), len(self.children)) + body

    def each(self, ty=None):
        if ty is None or self.ty == ty:
            yield self
        for k in self.children:
            yield from k.each(ty)

    def child(self, ty):
        return next(x for x in self.children if x.ty == ty)


def find_sprites(raw, ids):
    buf = memoryview(raw)
    found = {}
    stack = [(struct.unpack_from("<q", buf, 16)[0], len(buf))]
    while stack and len(found) < len(ids):
        p, end = stack.pop()
        while p + 12 <= end:
            ty, _ver, size, n = struct.unpack_from("<HhII", buf, p)
            if not ty or p + 12 + size > end:
                break
            if ty == 0x2700 and n and u16(buf, p + 12) == 0x2710:
                ident = u32(buf, p + 24)
                if ident in ids:
                    found[ident] = Record.from_bytes(buf, p)[0]
            elif n:
                stack.append((p + 12, p + 12 + size))
            p += 12 + size
    if set(found) != set(ids):
        raise ValueError(f"Cannot find {set(ids) - set(found)} in CHAR.ESF")
    return found


def decode_surface(rec):
    buf = rec.tail
    _id, w, h, _depth, _n, colors = struct.unpack_from("<6I", buf)
    pal = np.frombuffer(buf, "u1", count=colors * 4, offset=24).reshape(colors, 4)
    at = 24 + 4 * colors
    row = u32(buf, at)
    px = np.frombuffer(buf, "u1", count=h * row, offset=at + 4).reshape(h, row)
    if row < w:
        idx = np.empty((h, row * 2), "u1")
        idx[:, 0::2] = px >> 4
        idx[:, 1::2] = px & 15
    else:
        idx = px
    return pal[idx[:, :w]].copy()


def donor_assets(disc, *, include_claw=False):
    with disc.open("rb") as stream:
        entries = iso_entries(stream)
        bodies = find_sprites(
            iso_file(stream, entries, "CHAR.ESF"), {0xD1300BD3, 0xDC3B3450, 0xDC3B344F, 0xD8C9F052}
        )
        items = iso_file(stream, entries, "ITEM.ESF")
    # Capture the donor textures before the new actor replaces its own palette.
    textures = {}
    for body in bodies.values():
        for surface in body.each(0x1000):
            ident = u32(surface.tail, 0)
            textures[ident] = decode_surface(surface)[:, :, :3].astype(float) / 255
    root, _ = Record.from_bytes(memoryview(items), struct.unpack_from("<q", items, 16)[0])
    sword = next((g for g in root.each(0x2C00) if u32(g.child(0x2C10).tail, 0) == 0x6EB7224D), None)
    if sword is None:
        raise ValueError("Frontiers sword 0x6EB7224D is missing from ITEM.ESF")
    axe = next(g for g in root.each(0x2C00) if u32(g.child(0x2C10).tail, 0) == 0x9A1DBA92)
    if not include_claw:
        return bodies, textures, sword, axe
    claw = next(g for g in root.each(0x2C00) if u32(g.child(0x2C10).tail, 0) == 0x039995A5)
    return bodies, textures, sword, axe, claw
