"""Rebuild the two reviewed Icetomb actors from an operator's Frontiers (USA) disc."""

import argparse
import hashlib
import json
import struct
import tempfile
import zlib
from pathlib import Path

from axe import make_axe
from fittings import fit_actor
from inlay import inlay
from knight import MARR, SPECTRAL, make
from mesh import strips
from records import donor_assets
from robe import make_robe

KING_SHA256 = "3787f3f19c1a08c1d03e261905ebd039fa31047575405bbb16b5aaf9f9cb73b2"
LADY_SHA256 = "2407ee118d8a6b64ac98499a909d83cfee70a28cc91215af0c4635787333df65"
ROBE_RECIPE = Path(__file__).resolve().parents[2] / "cutscenes/lady/recipe.json"


def compressed_art(records):
    chunks = [
        records[start : start + 262144] for start in range(0, len(records), 262144)
    ]
    packed = [zlib.compress(chunk, 9) for chunk in chunks]
    lengths = [len(chunk) for chunk in packed]
    header = struct.pack(
        "<4sIQQQII",
        b"CESF",
        len(chunks),
        sum(lengths),
        len(records),
        40,
        max(lengths),
        0,
    )
    return header + b"".join(
        struct.pack("<II", len(data), len(raw)) + data
        for raw, data in zip(chunks, packed)
    )


def write_asset(path, payload):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as stream:
        staged = Path(stream.name)
        try:
            stream.write(payload)
            stream.close()
            staged.replace(path)
        finally:
            staged.unlink(missing_ok=True)
    print(
        f"{path}: {len(payload)} bytes, SHA-256 {hashlib.sha256(payload).hexdigest()}"
    )


def verify(label, payload, expected):
    digest = hashlib.sha256(payload).hexdigest()
    if digest != expected:
        raise ValueError(f"{label}: generated SHA-256 {digest}, expected {expected}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--iso", required=True, type=Path)
    parser.add_argument(
        "--out",
        required=True,
        type=Path,
        help="combined client patch (.csf) or the King with his axe (.esf)",
    )
    parser.add_argument(
        "--lady-out",
        type=Path,
        help="also export Tunare's native .esf for Cutscene Studio",
    )
    parser.add_argument(
        "--relic", action="store_true", help="include the Ice Trim sword in the combined CSF"
    )
    parser.add_argument(
        "--regalia", action="store_true", help="include the Ice Trim sword and the permanent raid set"
    )
    args = parser.parse_args()
    suffix = args.out.suffix.lower()
    if suffix not in (".csf", ".esf"):
        parser.error("--out must end in .csf or .esf")
    if (args.relic or args.regalia) and suffix != ".csf":
        parser.error("--relic and --regalia need a .csf output")
    if args.lady_out and (
        args.lady_out.suffix.lower() != ".esf"
        or args.lady_out.resolve() == args.out.resolve()
    ):
        parser.error("--lady-out must be a separate .esf")
    bodies, textures, blade, stock_axe, *extra = donor_assets(args.iso, include_claw=args.regalia)
    original_marr, spectral = strips(bodies[MARR]), strips(bodies[SPECTRAL])
    actor, sword = make(bodies, textures, blade)
    inlay(actor, sword, textures)
    fit_actor(actor, original_marr, spectral, textures[0x1A845C4B])
    axe = make_axe(stock_axe, sword)
    king = (
        b"FJBO"
        + bytes(12)
        + struct.pack("<q", 24)
        + actor.serialize()
        + axe.serialize()
    )
    verify("Glowing Ice Axe King", king, KING_SHA256)
    if suffix == ".csf" or args.lady_out:
        lady = make_robe(args.iso, ROBE_RECIPE)
        verify("Tunare", lady, LADY_SHA256)
        if args.lady_out:
            write_asset(args.lady_out, lady)
    if suffix == ".csf":
        items = sword.serialize() if args.relic or args.regalia else b""
        if args.regalia:
            from regalia import regalia, tier_models
            (claw,) = extra
            gear = regalia(sword, claw)
            items += b"".join(record.serialize() for record in gear)
            here = Path(__file__).resolve().parent
            loot = json.loads((here.parents[1] / "icetomb_loot.json").read_text())
            items += b"".join(record.serialize() for record in tier_models((axe, sword, *gear), loot))
            # Art only. This does not place a second Queen in any world.
            blue = json.loads((here / "blue-queen.json").read_text())
            items += make_robe(args.iso, ROBE_RECIPE, blue)[24:]
        write_asset(args.out, compressed_art(lady + king[24:] + items))
    else:
        write_asset(args.out, king)


if __name__ == "__main__":
    main()
