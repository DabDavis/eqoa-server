"""Append the rare dagger to a complete Heirloom art pack, preserving the ramp."""

import argparse
from pathlib import Path
import struct

from build import compressed_art, write_asset
from records import u32
from regalia import Mesh, GRIP, IRON, STEEL, DARK, ICE, LIGHT, SILVER, NIGHT, AQUA
from robe import forest, unpack_csf

RIMEFANG = 0xE7FA34D1
RELIC = 0xE7FA3481
RAMP = 0xE7FA3601


def dagger():
    mesh = Mesh()
    # Origin at the middle of the wrapped grip. Thin metal collars and a
    # faceted pommel leave clearance between the knuckles and the guard.
    mesh.lathe([
        (-.177, .010, IRON), (-.158, .033, STEEL), (-.149, .035, ICE),
        (-.135, .027, IRON), (-.126, .022, SILVER), (-.116, .020, DARK),
        *[(z + dz, radius, mat) for z in (-.112, -.076, -.040, -.004, .032)
          for dz, radius, mat in [(0, .020, GRIP), (.025, .022, GRIP), (.030, .022, IRON)]],
        (.079, .023, GRIP), (.086, .030, SILVER), (.095, .031, ICE), (.112, .036, IRON),
    ], 8)
    # A short leaf blade. Closed facets on both faces carry the King's
    # white glint, blue edge and a pair of narrow channels alongside the spine.
    stations = [(.112, .044, .019), (.188, .044, .017), (.237, .059, .016),
                (.322, .053, .014), (.435, .037, .011), (.535, .016, .006)]
    for face in (-1, 1):
        for hand in (-1, 1):
            rows = [[(hand * w * x, face * depth * y, z) for z, w, depth in stations]
                    for x, y in [(0, 1), (.14, .83), (.23, .60), (.32, .63),
                                 (.73, .44), (.86, .31), (.967, .08), (1, 0)]]
            for a, b, mat in zip(rows, rows[1:], (SILVER, AQUA, NIGHT, STEEL, IRON, ICE, LIGHT)):
                mesh.band(a, b, mat, face, False)
                mesh.face(mat, a[-1], b[-1], (0, 0, .615), (0, face, 0))
            # Twin swept quillons, each rising into two tips.
            mesh.spire([(.101, .011, .044), (.135, .025, .111),
                        (.168, .084, .133), (.209, .153, .155)], face, hand, 0, .022)
            mesh.spire([(.120, .010, .048), (.157, .051, .083),
                        (.211, .093, .095)], face, hand, 0, .015)
        mesh.panel([(0, .109), (.032, .043), (.066, .006), (.030, -.022),
                    (0, -.070), (-.030, -.022), (-.066, .006), (-.032, .043)],
                   [(1, 0, DARK), (.91, .024, SILVER), (.76, .030, IRON),
                    (.68, .033, ICE), (.53, .037, NIGHT)], (0, .141), DARK, face)
        mesh.crystal(0, .046, .147, .022, .046, .012, face)
        mesh.crystal(0, .034, -.151, .014, .019, .006, face)
    return mesh


def append_rare(raw):
    groups = {}
    ramp = False
    for root in forest(raw):
        if root.ty == 0x2C00:
            groups[u32(root.child(0x2C10).tail, 0)] = root
        if root.ty == 0x2000 and u32(root.child(0x2001).tail, 0) == RAMP:
            ramp = True
    if not ramp or not {RELIC, 0xE7FA34C1, 0xE7FA3891} <= groups.keys():
        raise ValueError("expected the complete Icetomb raid set and Permafrost ramp")
    for k in (0, 1, 2, 3, 8, 9, 10, 11):
        if struct.pack("<I", RIMEFANG + k) in raw:
            raise ValueError("Rimefang already installed or asset id in use")
    item = dagger().group(groups[RELIC], RIMEFANG)
    return raw + item.serialize()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("current", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    if args.output.exists() or args.current.resolve() == args.output.resolve():
        parser.error("choose a new file for the result")
    raw = unpack_csf(args.current.read_bytes())
    updated = append_rare(raw)
    packed = compressed_art(updated)
    if unpack_csf(packed) != updated:
        raise ValueError("compressed art failed verification")
    write_asset(args.output, packed)


if __name__ == "__main__":
    main()
