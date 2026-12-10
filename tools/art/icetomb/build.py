"""Build the Ice Trim knight from an operator's Frontiers (USA) disc."""

import argparse
import hashlib
import struct
import tempfile
import zlib
from pathlib import Path

from inlay import inlay
from knight import make
from records import donor_assets

MODEL_SHA256 = "93c39439824740b70d1b00937e554d155184f61845937290ed0b9767616e6949"


def compressed_art(records):
    chunks = [records[start : start + 262144] for start in range(0, len(records), 262144)]
    packed = [zlib.compress(chunk, 9) for chunk in chunks]
    lengths = [len(chunk) for chunk in packed]
    header = struct.pack(
        "<4sIQQQII", b"CESF", len(chunks), sum(lengths), len(records), 40, max(lengths), 0
    )
    return header + b"".join(
        struct.pack("<II", len(data), len(raw)) + data for raw, data in zip(chunks, packed)
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--iso", required=True, type=Path)
    parser.add_argument(
        "--out",
        required=True,
        type=Path,
        help="dungeon-art.csf for the patcher or an .esf for the studio",
    )
    args = parser.parse_args()
    suffix = args.out.suffix.lower()
    if suffix not in (".esf", ".csf"):
        parser.error("output must end in .csf or .esf")
    bodies, textures, blade = donor_assets(args.iso)
    actor, sword = make(bodies, textures, blade)
    inlay(actor, sword, textures)
    records = b"FJBO" + bytes(12) + struct.pack("<q", 24) + actor.serialize() + sword.serialize()
    digest = hashlib.sha256(records).hexdigest()
    if digest != MODEL_SHA256:
        raise ValueError(f"Ice Trim source record hash {digest}, expected {MODEL_SHA256}")
    payload = compressed_art(records) if suffix == ".csf" else records
    with tempfile.NamedTemporaryFile(dir=args.out.parent, delete=False) as file:
        staged = Path(file.name)
        try:
            file.write(payload)
            file.close()
            staged.replace(args.out)
        finally:
            staged.unlink(missing_ok=True)
    print(f"{args.out}: {len(payload)} bytes, model SHA-256 {digest}")


if __name__ == "__main__":
    main()
