"""The class pieces of the level 37, 43 and 47 side quests, with class_sets_20261230.py's rules.

Eight quests, the Oasis's three at level 37 (100781-100783), two of the Eternal Desert's at 43 (100785, 100786) and Grimm
Brellhand's three at 47 (100790-100792), gave a class whose piece the import did not know another item of about the level.
This adds the 66 missing pieces, opens the Adamant Girdle 7051 to rogues, whose belt it is too, and has the eight quests
give each class its own. Clerics keep the Lifelight Gauntlets 1001634 of the December 26 reward audit for the gloves of
100791. Approved by the owner on December 30.

The figures are players' posts of 2003 and 2004 on the quests' pages at Allakhazam (13 pieces) and the spreadsheet players
kept, which agrees with those posts; where the two differ the post counts. The pictures are those of the same kind's other
pieces, in the spreadsheet's colors. Reports; --apply, --undo and what is left alone are class_sets_20261230.py's, logged in
class_sets_1231_log.

    python3 -E -s tools/class_sets_20261231.py --db eqoa.db [--apply | --undo]
"""
import json
from pathlib import Path

import class_sets_20261230 as sets

sets.DATA = json.loads(Path(__file__).with_suffix(".json").read_text(encoding="utf-8"))
sets.LOG = "class_sets_1231_log"
sets.DETAIL = "[basis:owner 2026-12-30] the level 37, 43 and 47 side quests' class pieces; tools/class_sets_20261231.py"

if __name__ == "__main__":
    sets.main()
