"""Swaps what the level 37, 43 and 47 side quests gave in place of a class's own piece, with class_sets_swap_20261230.py's
rules: one for one, for those who still hold it, a tell-gram each, logged in class_sets_swap_1231_log.

Run it after class_sets_20261231.py --apply, just before a start of the server.

    python3 -E -s tools/class_sets_swap_20261231.py --db eqoa.db [--earlier] [--apply | --undo [--char NAME]]
"""
import json
from pathlib import Path

import class_sets_swap_20261230 as swap

swap.REWARDS = {int(q): r for q, r in json.loads(Path(__file__).with_name("class_sets_20261231.json").read_text(encoding="utf-8"))["rewards"].items()}
swap.LOG = "class_sets_swap_1231_log"
swap.DETAIL = "[basis:owner 2026-12-30] a side quest gave this character another item; its own piece for it; tools/class_sets_swap_20261231.py"
swap.INTRO = ("Some side quests of level 37, 43 and 47 gave your class the wrong piece. We have swapped it for the right one, "
              "which may be another kind of piece: a belt where you wore a chestpiece, say. You now have: ")
swap.SUBJECT = "Your quest rewards"

if __name__ == "__main__":
    swap.main()
