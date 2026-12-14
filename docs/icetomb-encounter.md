# The Named King in Icetomb

On Heirloom, choose **Icetomb Raid Arena** at **Heroic Raids** to enter world 20. The recipe keeps the Glowing Ice Axe King and the Crimson Hand actor in their approved places. The lower actor is now The Red Queen. The camera, party pull gate and arena music use their existing paths.

## Current shield and sacrifice rules

- As each player finishes or skips the intro, the Red Queen tells that player, "Help me heroes, he's got me locked in here". Other players hear her when their own intro ends.
- The King starts with 2,000,000 HP. At 1,400,000 HP (70%) and 600,000 HP (30%) he becomes immune and runs to his altar. He becomes unselectable inside the 2.0-scale Ice Block and opens the next room. A sacrifice spawns immediately and every five seconds while the block stands. Each takes 26 seconds to reach the altar.
- Every arrival adds 5% outgoing damage and 5% damage reduction for the pull, up to 15 stacks across both shields. At the cap he deals 175% and takes 25% of normal damage. Shattering the block preserves the count. A wipe resets it.
- When the King has stacks, everyone targeting him on an updated client sees the Sacrifice icon and count. The dungeon HUD sends each viewer the King's own on-screen object ID, independently of personal debuffs. Check that a late arrival sees the current count, another target has no icon and a wipe clears it.
- The King defaults to 12 units per second, about 4.5% faster than Spirit of the Wolf. A positive `run_speed` on his template overrides that pace. He uses the same speed for pursuit, throne returns, resets and the run to the ramp seal and the Red Queen. He resists roots and snares. The Queen's three-second healing window starts when he reaches her.
- If the King chases the same player outside melee reach for more than five continuous seconds, he summons that player to his side. The summon has a five-second cooldown. Returning to melee, changing targets, or stopping for a shield, Frost Breath or the Queen resets the chase timer.
- Claim the west relic and attack the 1,925 HP Ice Block. Keep the sword for the 7,625 HP east block, where both bearers can attack together. Stop the sacrifices throughout both shields.

<details>
<summary>Earlier eight-stack test for comparison. The current cap is 15. Relic damage and restart behavior are unchanged.</summary>

## Encounter flow

- At 70% and 30% the damage path stops the King at the gate and makes him immune. He runs to his altar, becomes unselectable inside the 2.0-scale Ice Block, and opens the next room. Mini Snowgrin sacrifices spawn five seconds apart and take 26 seconds each to reach the altar. Each arrival adds 5% outgoing damage and 5% damage reduction for the pull, with up to eight stacks.
- The Red Queen tells players to claim the relic and stop the sacrifices. Each chest equips its two-handed No Rent sword on the first player to claim it successfully. Only that player can reclaim it during the same attempt. Leaving the instance removes the issued sword and restores the player's previous hand equipment. Each in-range melee swing deals mind damage to the King's Ice Block, tuned to 50 damage per second per bearer at their class's attack cadence. A one-hit round (a priest's, caster's, bard's or rogue's two-handed swing) lands twice, splitting the same round damage, so every bearer dual hits like the warriors and knights. The west block has 1,925 HP and takes about 37 seconds of attacking. Both swords can damage the second block's shared 7,625 HP, which takes about 75 seconds with both bearers attacking together.
- A keep restart preserves the damage and the sacrifices' remaining spawn and march times and opens the chest for a new claim.

</details>

### Guard waves and the Queen

- Four guards charge in from separate corners at 60%, 50% and 40%, and again at 20%, 10% and 3% after the Queen. Each guard hates the whole raid (the nearest player most), so it fights on until everyone is dead instead of returning to its corner. Below 50%, cold marks turn into 9-yard pools (10% smaller than Nagafen's) on two living non-tanks. The Queen phase keeps that target count and remembers the prior player tank. The final phase selects up to four.
- After the east shield breaks, the King walks to the ramp, strikes the seal and reaches the Queen. The client draws her timed dialogue over the HUD independently of chat. She accepts direct and periodic healing from participants in her copy. Her three-second healing window precedes sixty seconds of incoming attacks.
- If she survives, the Queen raises her blue ward and says "He's too much for me... I must rest. It's all up to you now, heroes!" The King returns to the raid's threat order at 30%. Every 20 seconds he points and holds a fixed heading for two seconds before Frost Breath lands inside the red ground outline.
- When the King dies, the raid sees his last words once. "At last, I'll tell the world my name! It... it... it's...." He dies before revealing his name.

## Local setup

The editable encounter, art references and tuning are in `tools/worlds/icetomb.json`. Run `cmd/worldbuild` against the operator's Frontiers disc and bake the resulting world 20 with `cmd/groundbake`. The production-shape world retains geometry CRC `efa6f333`. The separate screenshot world places the ice temporarily for inspection.

For the board move, release the updated server with the rebuilt world 20 metadata. The previous metadata still routes the fight to **Test Heroic Raids**. Verify that only the regular board offers Icetomb and that a nearby party enters the same instance. To roll back, restore the previous metadata before reverting the server.

Use `python tools/art/icetomb/build.py --iso <frontiers.iso> --out <local-patch-folder>/dungeon-art.csf --relic` for the reviewed cast plus the old Ice Trim sword, `0xE7FA3481`. Use `python tools/icetomb_relic.py --db <local-copy.db>` to check the named relic pattern. Add `--apply` to install it, and `--undo` to remove an unchanged pattern after every issued relic is returned. A database with GM auditing also needs `--actor-account <gm-account-id>` for writes. For an existing Icetomb Relic Sword pattern, set its `equipslot` to 15 with an audited row edit once all issued relics have been returned. Apply the row edit with the matching server build, which expects the two-handed slot when issuing relics. The King loads the existing cold combat template by name. Local tests can use the public combat fixture.

The current native and browser client builds negotiate the announcement and keyed ice-outline payloads on top of the existing camera and Cinder Brand channels. Earlier clients get the Queen's dialogue in chat and the stock ice spell effects.

## Permanent Heirloom loot

When a player finishes the level 52 King's final phase, the raid gets two independent rolls for Rusty equipment and five individual Icetomb Orbs on Heirloom. The original installer seeds four orbs. Each of the six Rusty pieces has a 1 in 6 chance on each roll. Both rolls can produce the same piece. The pull roster determines eligibility and resets after a wipe. Only the instance boss uses the `icetomb: the named king` binding. The map preview, open-world quest King, Queens, guards and relic chests stay outside it.

All equipment is level 60, Lore, No Trade and permanent. The [loot recipe](../tools/icetomb_loot.json) uses the same class and slot rules at every tier. Winter's Verdict is the two-handed tank axe. Equipping it takes off the primary and any off-hand item. Warriors can instead pair a Khal primary with Oath in Ice. The sword keeps the full-size two-handed relic model and uses Secondary slashing rules. The healer staff and monk claws also use Secondary. The game puts these weapons in the off hand when a primary is equipped and in the primary hand when it is empty. Rimeward is a caster shield. The permanent sword has a separate pattern and inventory row from the encounter relic. Cleanup targets only the issued relic.

| Piece | Classes | Uncharged | Ascended |
| --- | --- | ---: | ---: |
| Winter's Verdict, two-handed axe | WAR PAL SK | 807 damage | 1,210 damage |
| Oath in Ice, Secondary sword | WAR RNG BRD ROG | 675 damage | 1,012 damage |
| Rimeward, shield | MAG NEC ENC WIZ ALC | 202 AC | 303 AC |
| Queen's Vigil, one-handed staff | DRU SHM CLR | 572 damage | 858 damage |
| Rimetalons, claws | MNK | 675 damage | 1,012 damage |
| Frostvein Gloves | ALC | 107 AC | 160 AC |

Rusty equipment has its original silhouette with rust and no blue, bonuses, AC or damage. Two orbs restore the piece to Uncharged with dull blue trim. Each benefit is two thirds of its final value, rounded to the nearest integer. Six more orbs restore the bright Ascended finish and full stats. The twelve recipes in `icetomb_infusion` link the exact patterns. The exchange validates the character's pack, Lore holdings, recipe, range and price before spending orbs. It preserves the item's identity and durability.

The [Blue Queen](../tools/art/icetomb/blue-queen.json) shares the Red Queen's rig and mesh with blue cloth and effects. Her dialogue accepts an unequipped piece and orbs from the pack. This build supplies her art and interaction only. It leaves her unplaced, so players cannot yet spend orbs. Neither the Red Queen nor the raid board offers infusion.

For the full set use the following local checks with the operator's disc and an offline Heirloom database that already contains the temporary relic.

```sh
python tools/art/icetomb/build.py --iso frontiers.iso --out regalia.csf --regalia
go run ./cmd/icetombart -iso frontiers.iso -base regalia.csf -out dungeon-art.csf
python tools/icetomb_loot_test.py
python tools/icetomb_loot.py --heirloom-db rehearsal.db
```

The first command builds the cast, relic, loot and Blue Queen. The second appends the existing Permafrost ramp cover. Publish only the resulting `dungeon-art.csf` to both Heirloom clients. Keep the existing world 20 geometry and metadata. Leave the Blue Queen unspawned. The older `--relic` option alone lacks the complete set.

The database check rolls back the recipe table and all 54 inserts. The installer expects an offline Heirloom database without a previous regalia installation. For an approved installation, back it up first, use the matching server and serve the new art before enabling drops. Append `--apply --actor-account <gm-id>` to the database command and retain the receipt. Expect 25 patterns including the orb and six base patterns, six Ascended mappings, two glove auras, twelve infusion steps, seven weighted entries and two bindings. Verify the level 52 rolls and recipes after restart. Before reopening, restore the backup and matching build and art if verification fails. After players receive items, preserve inventories and disable both bindings before repairs.

### Two additional rare drops on Heirloom

Each victory rolls once at 2% (1 in 50) for Rimefang and separately at 5% (1 in 20) for Frostvein Treads. Both can drop. Both are finished level 60 Lore, No Trade items. The [rare recipe](../tools/icetomb_rares.json) sets their final stats directly, outside infusion and Ascended copy scaling.

* Rimefang is a piercing dagger for Rangers, Monks, Bards and Rogues in either hand. Only hits landed by that hand roll to restore 25 power to the wielder. The chance starts at 45% and gains one percentage point per 20 effective DEX, reaching its 75% cap at 600.
* Frostvein Treads use the finished gloves' armor set, dye and trim on the feet. Clerics, Druids and Shamans gain 3% of base run speed on top of other bonuses, including Spirit of the Wolf and Loping Stride. Normal slows and roots still apply.

For an existing five-orb Heirloom installation, build the server and run these checks against its current complete art pack and an offline database copy. Keep the output in a new file.

```sh
python tools/art/icetomb/rimefang.py dungeon-art.csf with-rares.csf
python tools/icetomb_loot_test.py
python tools/icetomb_loot.py --heirloom-db rehearsal.db --rares-only
```

The art step appends one held model after the ramp. Repeat it after a full rebuild of the original pack. Keep the prior art and a database backup. Serve the updated pack as `dungeon-art.csf` to both Heirloom clients before enabling the drops. During the approved swap hold, run the last command once on the offline Heirloom database with `--apply --actor-account <gm-id>` added. Keep `--rares-only` and save the receipt. Expect eight audited inserts across two patterns, two loot choices, two bindings, one speed and one aura. Start the matching build and check both single-item tables, the original two rolls and five orbs. Leave world data, the Queen and Live unchanged.

Before reopening, restore the matching backups on failure. After anyone receives gear, disable only the two new bindings first and preserve issued items, their art and effects during repair.

## Local verification and calibration

| Check | Result |
| --- | --- |
| World and arena collision | World build CRC `efa6f333`. Both chest approaches are in interaction range. The side seals stop movement, and the ramp blocker stops center and shoulder approaches. Six sacrifices followed the four water routes, arriving at 26, 31, 36, 41, 46 and 51 seconds. The King reached melee range of the Queen in 17.0 seconds. |
| Focused server tests | Thresholds, guard waves, staggered sacrifice spawns and altar credit, normal auto-attack and shared shield damage, distinct claims, two-handed equip, inventory cleanup, keep restoration, Queen healing and threat, mark selection, and final breath direction and timing. The full phase fixture ends in a clean victory. |
| Native and browser builds | Native cutscene, announcement, keyed hazard, and patch-art tests passed. The browser WebAssembly target built and generated JavaScript bindings. An offline native frame shows the Queen announcement rendered with chat absent. Native offscreen renders also show the spike, ramp seal, original chests, Queen and attached Ice Trim sword. The stock cold effects were inspected separately in the native FX viewer. |
| Corner guards | Each guard has 20,000 HP and swings four times per six seconds. The 5% reduction applies only to those swings, bringing the melee scale from 1,296% to 1,231%. The fixed critical hit deals 446 HP on engagement and every 20 seconds in combat. |
| Final breath | Public cold-resist model gave 3,000 damage per second at 315 CR and zero stacks. The hit area and client outline share the same reach, width and locked heading. |

## Player-only tuning

The original test board admitted 10, 8 and 6 players in the local fixtures. Each sacrifice spawns with 21,000 HP (70% of the recipe's 30,000) and has 26 seconds to reach the altar. Shattering the ice ends the wave.

The Queen has 4,050 HP, takes 37% of the King's physical hits and is immune to cold. The local tests use the King's reduced melee and critical hits. At zero, eight and fifteen stacks, median unhealed survival was 12, 8 and 7 seconds respectively. At 315 CR, the final breath dealt 3,000, 4,200 and 5,250 damage per second in the same model.

In the timed fixture with power supplied, one healer kept the Queen alive at zero stacks. At eight stacks she needed the backup schedule. At fifteen the same pair lost her about 54 seconds in. A second Light from the backup at 51 seconds carried her through with a low of 804 HP. These are local test results. Raid timing and actual healing still need an in-game check.

Queen death resets the pull. The damaging breath lasts two seconds. The damage calibration uses zero stacks. These three decisions remain provisional. Measure actual sacrifice throughput and Queen healing in player-only Heirloom pulls, starting with ten players. Check browser presentation and the chest-click and manual-equip flow during a board pull.
