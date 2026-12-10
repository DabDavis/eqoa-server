"""Unpack and rebind skinned triangle strips and identify connected plate faces."""

import struct
from dataclasses import dataclass

import numpy as np

VERT = np.dtype(
    [("pos", "<i2", 3), ("uv", "<i2", 2), ("n", "i1", 3), ("bones", "u1", 4), ("weight", "u1", 4)]
)


@dataclass
class Strip:
    mat: int
    pos: np.ndarray
    uv: np.ndarray
    n: np.ndarray
    bones: np.ndarray
    weight: np.ndarray

    def cut(self, ids):
        return Strip(
            self.mat, *(v[ids].copy() for v in (self.pos, self.uv, self.n, self.bones, self.weight))
        )

    def triangles(self):
        for k in range(len(self.pos) - 2):
            ids = [k, k + 1, k + 2] if k % 2 == 0 else [k + 1, k, k + 2]
            yield self.cut(ids)


def strips(rec):
    data = next(rec.each(0x1210)).tail
    _ref, kind, _nm, ns, _nv, p1, p2, _p3 = struct.unpack_from("<I7i", data, 0)
    assert kind == 5
    p = 32
    out = []
    for i in range(ns):
        n, mat = struct.unpack_from("<ii", data, p)
        p += 8
        v = np.frombuffer(data, dtype=VERT, count=n, offset=p)
        out.append(
            Strip(
                mat,
                v["pos"].astype(float) / (2**p1),
                v["uv"].astype(float) / (2**p2),
                v["n"].astype(float) / 127,
                v["bones"].copy(),
                v["weight"].copy(),
            )
        )
        p += n * VERT.itemsize
    assert p == len(data)
    return out


def encode_strips(pieces, material_count):
    p1, p2 = 12, 13
    data = bytearray(
        struct.pack(
            "<I7i", 0, 5, material_count, len(pieces), sum(len(s.pos) for s in pieces), p1, p2, 0
        )
    )
    for s in pieces:
        data += struct.pack("<ii", len(s.pos), s.mat)
        v = np.zeros(len(s.pos), dtype=VERT)
        for prop, vals, scale in [("pos", s.pos, 2**p1), ("uv", s.uv, 2**p2)]:
            numbers = np.rint(vals * scale)
            if np.any(abs(numbers) > 32767):
                raise ValueError(f"{prop} outside native packed range: {vals.min()} to {vals.max()}")
            v[prop] = numbers
        v["n"] = np.clip(np.rint(s.n * 127), -127, 127)
        v["bones"] = s.bones
        v["weight"] = s.weight
        data += v.tobytes()
    return bytes(data)


def materials(rec):
    return rec.child(0x1110).child(0x1101).children


def groups(ss):
    out = []
    parent = []
    vertex = {}

    def root(n):
        while parent[n] != n:
            parent[n] = parent[parent[n]]
            n = parent[n]
        return n

    for s in ss:
        for t in s.triangles():
            idx = len(out)
            out.append(t)
            parent.append(idx)
            for pt in t.pos:
                key = tuple(np.rint(pt * 4096).astype(int))
                if key in vertex:
                    parent[root(idx)] = root(vertex[key])
                else:
                    vertex[key] = idx
    cl = {}
    for i, t in enumerate(out):
        cl.setdefault(root(i), []).append(t)
    return list(cl.values())
