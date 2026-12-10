# Dungeon cutscenes

Cutscene Studio authors the camera tour that plays when a character first enters a configured dungeon instance. Each scene is a JSON file. The dungeon recipe key selects it, so all copies of a dungeon share the choreography and each copy manages its own party.

## Author a scene

Open `cmd/cutscene/studio.html` in a browser and choose **Open scene**, or build a portable editor with the Tomb sequence already loaded. Run from the server repository root.

```sh
go run ./cmd/cutscene -scene tools/cutscenes/icetomb.json -ground /path/to/baked/ground -world 20 -out tomb-studio.html
```

Supplying baked ground adds a **Camera** view of the arena’s collision geometry. It previews the approach and the title at game scale while you edit. Omit the ground and world flags for the two path views alone. Geometry stays in the local editor file.

1. In the game client, frame the entrance. Use Freecam (F2) if you want to move the viewpoint independently. Type `/scenemark` and paste the coordinates in **Capture from game** for the selected mark. Repeat around the arena and at the boss.
2. Use **Add mark**, select its time, and adjust **Camera position** and **Look at**. A **Move** eases the camera and the look point into that mark. A **Cut** holds the previous view until the new mark. To hold a closing shot, add a later mark with the same coordinates.
3. Enter the fight title and the time it appears. Use **Play**, the time slider, **Plan** and **Elevation** to inspect the route and title cue. The first mark starts at zero. Scenes support 2–24 marks and run up to 60 seconds.
4. Choose **Export JSON** and save it at the path you will configure. Validate it against the baked world used by the instance. The optional ground check tests camera travel and sampled sightlines against terrain and placed collision.

```sh
go run ./cmd/cutscene -scene tools/cutscenes/icetomb.json -check -ground /path/to/baked/ground -world 20
```

### Render with the game client

Point the tool at the native game client. Set `EQOA_ISO` to your local disc and `EQOA_WORLDS_DIR` to the folder with the built ESF for a custom world. The default export is a 1280 × 720 animated PNG at 30 frames per second. It uses the game's Ultra preset for this capture, with the local profile's Dark Places, field of view and brightness. Use `EQOA_CONFIG` to select a profile and `EQOA_HOUR` to choose a time of day.

Ultra requires a GPU with ray tracing and traced light. On Windows the exporter selects Vulkan by default. The export log identifies the GPU, active lighting features and visible lamps. If you want to render with the graphics settings saved in the local profile, pass `-preset current`. These choices apply to the exporter. In the game, each player sees the camera through their own renderer, including encounter actors when the server spawns them.

```sh
go run ./cmd/cutscene -scene tools/cutscenes/icetomb.json -render /path/to/eqoa -arena WORLD20.ESF -zone 0 -out tomb-preview.png
```

To include a staged encounter NPC, supply `-actor path/to/placement.json`. The placement names the world file, actor name, world-space position, facing byte, size and the path to its native appearance package. The Icetomb example includes its wardrobe in `knight/appearance.json`. Put the native ESF beside the wardrobe or build it from the operator’s Frontiers disc with the command below. The native preview uses the body, attached equipment, idle animation and auras from that package. In play, the instance supplies its own fightable NPC.

Build the Ice Trim model with Python, NumPy 2.3.5 and Pillow 13.0.0. The builder checks the native model’s SHA-256 against the artist’s finished model before writing the output.

```sh
python tools/art/icetomb/build.py --iso /path/to/frontiers.iso --out tools/cutscenes/knight/Frostbound-Knight-Ice-Trim.esf
go run ./cmd/cutscene -scene tools/cutscenes/icetomb.json -actor tools/cutscenes/icetomb-king.json -render /path/to/eqoa -arena WORLD20.ESF -zone 0 -out tomb-preview.png
```

For a server offering this encounter, build the compressed version into its patch folder. The updated native and browser clients register the body and sword from that server’s `dungeon-art.csf` during game loading. Add the file at the next normal patch publication, before enabling the fight. Existing sessions need to reconnect once to receive the art.

```sh
python tools/art/icetomb/build.py --iso /path/to/frontiers.iso --out patches/serve/dungeon-art.csf
```

To distribute a single-file studio with a playable **Game render** view, encode the exported animation as MP4 and pair it with the scene when building the editor.

```sh
ffmpeg -ignore_loop 1 -i tomb-preview.png -r 30 -c:v libx264 -crf 18 -pix_fmt yuv420p -movflags +faststart tomb-preview.mp4
go run ./cmd/cutscene -scene tools/cutscenes/icetomb.json -footage tomb-preview.mp4 -ground /path/to/baked/ground -world 20 -out tomb-studio.html
```

Play and scrub the render to review the lighting and title. Editing a mark or the fight title switches to the editable views. Render the revised scene again to update the film.

## Bind a scene to an instance

Copy the exported JSON to the server, bind it under the existing dungeon configuration, and restart the updated server. Players need the updated client to see the camera tour. Relative scene paths resolve from the server working directory. Another dungeon or instanced raid can use its own recipe key and file. A missing or invalid file is logged and that dungeon opens normally.

```yaml
world:
  dungeons:
    intros:
      icetomb: tools/cutscenes/icetomb.json
```

Each capable player starts when their own destination and HUD are ready. The server holds hostile actions, aggro and encounter proximity triggers in that copy while an entrant is loading or watching. A skip releases just that viewer. The last viewer releases the party. Legacy clients share this protection and do not reserve a viewing slot. Completing or skipping is remembered for that character in that copy. A new copy can play the intro again.

Leaving releases the slot. A stuck load expires after two minutes. Once playback starts, its timeout is the authored duration plus 15 seconds. A first-time entrant arriving after a pull has begun waits outside until combat ends. Players can skip with Escape, Start, Triangle or the on-screen **Skip** control.

## The Named King

The 15.8-second tour moves from the upper entrance down the ramp and through the lower chamber, then returns to the three sarcophagi on the upper dais. The title appears at 11.2 seconds as the camera moves toward The Named King. His staged position is (8916.04, 57.0625, 4028.62), the copied Skaldi Runehoof spot, with facing 0 and NPC size 1.701.
