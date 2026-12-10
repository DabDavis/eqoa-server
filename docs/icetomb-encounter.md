# The Named King in Icetomb

The party enters world 20 through **Test Heroic Raids**. The recipe keeps the Glowing Ice Axe King and the Crimson Hand actor in their approved places. The lower actor is now The Red Queen. The camera, party pull gate and arena music use their existing paths.

## Encounter flow

- At 70% and 30% the damage path stops the King at the gate and makes him immune. He runs to his altar, encases himself in the 2.0-scale Frontiers spike, opens the next room, and calls four sacrifices. Each walker that reaches the altar adds 5% outgoing damage and 5% damage reduction for the pull, with up to eight stacks.
- Players claim the relic from the original chest and equip it through their inventory. Each sword needs 60 seconds of active, in-reach swings. The west sword carries through to the second gate, where a different bearer claims the east sword. Replacement keeps each sword's earned time. A keep restart preserves each gate's earned time and opens the chest for a new claim.
- Four guards charge in from separate corners at 60%, 50% and 40%. Below 50%, cold marks turn into pools on two living non-tanks. The Queen phase keeps that target count and remembers the prior player tank. The final phase selects up to four.
- After the east shield breaks, the King walks to the ramp, strikes the seal and reaches the Queen. The client draws her timed dialogue over the HUD independently of chat. She accepts direct and periodic healing from participants in her copy. Her three-second healing window precedes sixty seconds of incoming attacks.
- On survival the King returns to the raid's threat order at 30%. Every 20 seconds he points and holds a fixed heading for two seconds before Frost Breath lands along the outlined area.

## Local setup

The editable encounter, art references and tuning are in `tools/worlds/icetomb.json`. Run `cmd/worldbuild` against the operator's Frontiers disc and bake the resulting world 20 with `cmd/groundbake`. The production-shape world retains geometry CRC `efa6f333`. The separate screenshot world places the ice temporarily for inspection.

Use `python tools/art/icetomb/build.py --iso <frontiers.iso> --out <local-patch-folder>/dungeon-art.csf --relic` for the reviewed cast plus the old Ice Trim sword, `0xE7FA3481`. Use `python tools/icetomb_relic.py --db <local-copy.db>` to check the named relic pattern. Add `--apply` to install it, and `--undo` to remove an unchanged pattern after every issued relic is returned. A database with GM auditing also needs `--actor-account <gm-account-id>` for writes. The King loads the existing cold combat template by name. Local tests can use the public combat fixture.

The current native and browser client builds negotiate the announcement and keyed ice-outline payloads on top of the existing camera and Cinder Brand channels. Earlier clients get the Queen's dialogue in chat and the stock ice spell effects.

## Local verification and calibration

| Check | Result |
| --- | --- |
| World and arena collision | World build CRC `efa6f333`. Both chest approaches are in interaction range. The side seals stop movement, and the ramp blocker stops center and shoulder approaches. Four water routes took 36.3, 33.1, 34.5 and 37.4 seconds at 2.35 units per second. The King reached melee range of the Queen in 17.0 seconds. |
| Focused server tests | Thresholds, guard waves, sacrifice credit/cleanup, sword uptime, distinct claims, manual inventory cleanup, keep restoration, Queen healing/timing/threat, mark selection, and final direction and timing exercised in focused local tests. The full phase fixture ends in a clean victory, and the normal item Equip opcode puts the issued sword in hand. |
| Native and browser builds | Native cutscene, announcement, keyed hazard, and patch-art tests passed. The browser WebAssembly target built and generated JavaScript bindings. An offline native frame shows the Queen announcement rendered with chat absent. Native offscreen renders also show the spike, ramp seal, original chests, Queen and attached Ice Trim sword. The stock cold effects were inspected separately in the native FX viewer. |
| Corner guards | Public balance model averaged 520 damage per hit against the 4,000 AC / 400 AGI tank fixture. Guards have 20,000 HP, quad rounds and 1,100 crits on a 20-second combat clock. |
| Final breath | Public cold-resist model gave 3,000 damage per second at 315 CR and zero stacks. The hit area and client outline share the same reach, width and locked heading. |

## Player-only tuning

Use the same encounter values for all three roster sizes. The Test Heroic Raids entry admitted 10, 8 and 6 players in the local fixtures. Each sacrifice has 25,000 HP. The measured routes leave about 34 seconds to deal 100,000 damage after allowing three seconds for the bank crossing and first target pickup. This is the minimum effective DPS budget. Switching targets, overkill and moving out of rime can increase it.

| Roster | Target difficulty | DPS per available player at 70% | DPS per available player at 30% |
| --- | --- | ---: | ---: |
| 10 | Challenging with room for a casual raid | 323 | 363 |
| 8 | Hard | 415 | 484 |
| 6 | For highly geared players who know the encounter | 581 | 727 |

The Queen has 4,050 HP, takes 37% of the King's physical hits and is immune to cold. In the public local model, she fell after nine seconds at zero stacks and seven seconds at eight stacks, in the second round in both cases. The final breath rises from 3,000 DPS to 4,200 DPS at 315 CR when eight sacrifices reach the altar. One player healing kept her alive at zero stacks in the timed, power-supplied fixture. At eight stacks the same schedule fell short. A second player using the tested support schedule carried her through with 532 HP at the low point.

Queen death resets the pull. The damaging breath lasts two seconds. The damage calibration uses zero stacks. These three decisions remain provisional. Measure actual sacrifice throughput and Queen healing in player-only Heirloom pulls, starting with ten players. Check browser presentation and the chest-click and manual-equip flow during a board pull.
