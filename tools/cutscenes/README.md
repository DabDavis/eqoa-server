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

The example uses the `icetomb` entrance on the upper floor, cuts to the ramp, then rounds a lower-floor obstruction and settles on the intended king position. The full sequence runs 15.8 seconds and the title appears at 11.2 seconds. The final look point is based on the original king location. Check it against the encounter actor when placed. Camera coordinates are independent of the boss spawn and the dungeon recipe.
