# Icetomb relic phases

## Playable King

The Icetomb recipe creates one hostile **The Named King** per fresh Test Heroic Raids instance. His Frostbound body is `0xE7FA3401`, holding the Glowing Ice Axe `0xE7FA3491`, with NPC size `1.701`. He stands at `(8916.04, 57.0625, 4028.62)` in world 20, facing 0. The base fight uses level 52, shadow knight melee, and 249,950 HP as its staging combat baseline. The generated boss awards no loot, experience, faction or quest credit. The fightable spawn needs the native art available to clients.

The base recipe comes up with both rooms accessible and the King vulnerable throughout. A wipe restores his health, and closing an instance retires its copy. A server keep restart restores a living King's position, HP and ongoing combat state. A defeated King stays defeated in that instance.

## Relic phases

The 70% gate opens the west room. The 35% gate opens the east room. At each gate the boss returns to its throne, freezes, becomes immune to HP damage, and begins the configured frost pulse. Only the current room's chest grants a sword. Each shield takes eight relic strikes in quad rounds, six in double rounds, or four in single-swing rounds. The first sword is retired when its shield breaks. A lost bearer can be replaced through the same chest without losing shield damage. A wipe restores the boss and both seals.

Enable the phases by adding verified values to the existing `icetomb` object in `tools/worlds/icetomb.json`.

- `chests` names two non-attackable interactable templates inside world 20, west then east. Use the walkable approaches at `(8818.5, 62.906, 4030.5)` and `(9014.5, 62.906, 4030.5)` near the original chest models.
- `relic` is the confirmed item pattern ID. Use a one-handed sword with positive weapon damage, stack size one, `rent = 0`, `trade = 1`, and class, race and level masks suitable for all participants. The encounter applies its shield proc.
- `pulse_percent` and `pulse_seconds` set the damage and cadence. `seal_model`, `shatter_fx`, and `shield_fx` carry the world-visible ice art. The panel's origin is the floor at the center of each opening and its faces should span roughly eight units across the corridor. Solid blockers enforce the seal independently.

Build world 20 and verify the public raid menu stays separate from **Test Heroic Raids**. During a relic test, verify both chest interactions, the visual effects, pulse tuning, replacement of a dead bearer, retirement of the first sword before the second claim, and restoration of the original hand slots.
