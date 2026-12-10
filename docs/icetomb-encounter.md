# Icetomb relic phases

The 70% gate opens the west room. The 35% gate opens the east room. At each gate the boss returns to its throne, freezes, becomes immune to HP damage, and begins the configured frost pulse. Only the current room's chest grants a sword. Each shield takes eight relic strikes in quad rounds, six in double rounds, or four in single-swing rounds. The first sword is retired when its shield breaks. A lost bearer can be replaced through the same chest without losing shield damage. A wipe restores the boss and both seals.

## Test content setup

Add an `icetomb` object to the `icetomb` dungeon definition in `tools/worlds/icetomb.json`. For example, a local fixture can use the following values. Replace the item pattern ID and NPC names with the actual test data. Pulse values here are test settings.

```json
"icetomb": {
  "boss": "The Named King",
  "chests": ["West Relic Chest", "East Relic Chest"],
  "relic": 999,
  "pulse_percent": 20,
  "pulse_seconds": 6
}
```

- Add the boss and the two non-attackable interactable chest templates to world 20, inside the arena bounds. The Named King's throne is `(8916.04, 57.0625, 4028.62)`, facing 0. Stage the Ice Trim appearance at NPC size `1.26`. Its native model is about 1.59 times as tall as a male barbarian at default scale. Register the native art before enabling the NPC. Keep the chest order west then east. The existing model placements are at `(8815.358, 62.891, 4030.389)` and `(9016.981, 62.889, 4030.255)`. The reachable interaction positions near them are `(8818.5, 62.906, 4030.5)` and `(9014.5, 62.906, 4030.5)`.
- Use a one-handed relic sword with positive weapon damage, stack size one, `rent = 0`, `trade = 1`, and class, race and level masks suitable for all participants. The fight owns the shield proc. An ordinary item damage proc is unnecessary.
- The seals enforce collision with the stock blocker. Configure optional `seal_model` for a visible panel and `shatter_fx` for its release. The panel's origin is the floor at the center of each opening and its faces should span roughly eight units across the corridor. Configure `shield_fx` for the boss's blue shield. Leave the encounter unset on a recipe without the required boss and chest templates.
- Build the recipe and bake world 20 before testing via **Test Heroic Raids**. Verify both chest interactions, the visual effects, pulse tuning, replacement of a dead bearer, retirement of the first sword during the second shield, and restoration of the original hand slots.
