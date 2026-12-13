# The Named King in Icetomb

The party enters world 20 through **Test Heroic Raids**. The recipe keeps the Glowing Ice Axe King and the Crimson Hand actor in their approved places. The lower actor is now The Red Queen. The camera, party pull gate and arena music use their existing paths.

## Current shield and sacrifice rules

- As each player finishes or skips the intro, the Red Queen tells that player, "Help me heroes, he's got me locked in here". Other players hear her when their own intro ends.
- The King starts with 2,000,000 HP. At 1,400,000 HP (70%) and 600,000 HP (30%) he becomes immune and runs to his altar. He becomes unselectable inside the 2.0-scale Ice Block and opens the next room. A sacrifice spawns immediately and every five seconds while the block stands. Each takes 26 seconds to reach the altar.
- Every arrival adds 5% outgoing damage and 5% damage reduction for the pull, up to 15 stacks across both shields. At the cap he deals 175% and takes 25% of normal damage. Shattering the block preserves the count. A wipe resets it.
- When the King has stacks, everyone targeting him on an updated client sees the Sacrifice icon and count. The dungeon HUD sends each viewer the King's own on-screen object ID, independently of personal debuffs. Check that a late arrival sees the current count, another target has no icon and a wipe clears it.
- The King runs 10% faster while chasing the raid and resists roots and snares. His throne retreats, reset, walk to the Queen and fight against her keep their original speeds.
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

Use `python tools/art/icetomb/build.py --iso <frontiers.iso> --out <local-patch-folder>/dungeon-art.csf --relic` for the reviewed cast plus the old Ice Trim sword, `0xE7FA3481`. Use `python tools/icetomb_relic.py --db <local-copy.db>` to check the named relic pattern. Add `--apply` to install it, and `--undo` to remove an unchanged pattern after every issued relic is returned. A database with GM auditing also needs `--actor-account <gm-account-id>` for writes. For an existing Icetomb Relic Sword pattern, set its `equipslot` to 15 with an audited row edit once all issued relics have been returned. Apply the row edit with the matching server build, which expects the two-handed slot when issuing relics. The King loads the existing cold combat template by name. Local tests can use the public combat fixture.

The current native and browser client builds negotiate the announcement and keyed ice-outline payloads on top of the existing camera and Cinder Brand channels. Earlier clients get the Queen's dialogue in chat and the stock ice spell effects.

## Local verification and calibration

| Check | Result |
| --- | --- |
| World and arena collision | World build CRC `efa6f333`. Both chest approaches are in interaction range. The side seals stop movement, and the ramp blocker stops center and shoulder approaches. Six sacrifices followed the four water routes, arriving at 26, 31, 36, 41, 46 and 51 seconds. The King reached melee range of the Queen in 17.0 seconds. |
| Focused server tests | Thresholds, guard waves, staggered sacrifice spawns and altar credit, normal auto-attack and shared shield damage, distinct claims, two-handed equip, inventory cleanup, keep restoration, Queen healing and threat, mark selection, and final breath direction and timing. The full phase fixture ends in a clean victory. |
| Native and browser builds | Native cutscene, announcement, keyed hazard, and patch-art tests passed. The browser WebAssembly target built and generated JavaScript bindings. An offline native frame shows the Queen announcement rendered with chat absent. Native offscreen renders also show the spike, ramp seal, original chests, Queen and attached Ice Trim sword. The stock cold effects were inspected separately in the native FX viewer. |
| Corner guards | Each guard has 20,000 HP and swings four times per six seconds. Melee is 40.5% of the recipe value after the latest 10% cut. The fixed critical hit deals 446 HP on engagement and every 20 seconds in combat. |
| Final breath | Public cold-resist model gave 3,000 damage per second at 315 CR and zero stacks. The hit area and client outline share the same reach, width and locked heading. |

## Player-only tuning

The Test Heroic Raids entry admitted 10, 8 and 6 players in the local fixtures. Each sacrifice spawns with 21,000 HP (70% of the recipe's 30,000) and has 26 seconds to reach the altar. Shattering the ice ends the wave.

The Queen has 4,050 HP, takes 37% of the King's physical hits and is immune to cold. The local tests use the King's reduced melee and critical hits. At zero, eight and fifteen stacks, median unhealed survival was 12, 8 and 7 seconds respectively. At 315 CR, the final breath dealt 3,000, 4,200 and 5,250 damage per second in the same model.

In the timed fixture with power supplied, one healer kept the Queen alive at zero stacks. At eight stacks she needed the backup schedule. At fifteen the same pair lost her about 54 seconds in. A second Light from the backup at 51 seconds carried her through with a low of 804 HP. These are local test results. Raid timing and actual healing still need an in-game check.

Queen death resets the pull. The damaging breath lasts two seconds. The damage calibration uses zero stacks. These three decisions remain provisional. Measure actual sacrifice throughput and Queen healing in player-only Heirloom pulls, starting with ten players. Check browser presentation and the chest-click and manual-equip flow during a board pull.
