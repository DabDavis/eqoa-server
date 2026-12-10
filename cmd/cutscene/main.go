// Command cutscene opens a scene in a portable, offline camera editor or checks
// its camera path against the operator's baked world collision.
package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"

	"github.com/eqoa/server/internal/cutscene"
	"github.com/eqoa/server/internal/ground"
)

//go:embed studio.html
var editor []byte

//go:embed arena.js
var arenaRenderer []byte

func main() {
	scene := flag.String("scene", "", "scene JSON to edit or check")
	out := flag.String("out", "cutscene-studio.html", "write an offline editor with this scene loaded")
	check := flag.Bool("check", false, "validate without writing the editor")
	dir := flag.String("ground", "", "also check sightlines and camera travel against this baked ground directory")
	world := flag.Int("world", -1, "world slot in the baked ground")
	client := flag.String("render", "", "render an animated PNG with this native eqoa client")
	arena := flag.String("arena", "", "client world file for rendering, such as WORLD20.ESF")
	zone := flag.Int("zone", 0, "index of the arena zone in the client world file")
	actor := flag.String("actor", "", "native preview NPC placement or cast JSON")
	preset := flag.String("preset", "ultra", "native renderer graphics profile: ultra or current")
	footage := flag.String("footage", "", "embed this scene's rendered MP4 as the studio's playback view")
	flag.Parse()
	if err := run(*scene, *out, *check, *dir, *world, movieOptions{client: *client, arena: *arena, zone: *zone, preset: *preset, footage: *footage, actor: *actor}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path, out string, check bool, dir string, world int, movie movieOptions) error {
	if movie.actor != "" && movie.client == "" {
		return fmt.Errorf("-actor is used with -render")
	}
	if movie.footage != "" && (path == "" || check || movie.client != "") {
		return fmt.Errorf("-footage needs a scene and an editor output")
	}
	var mesh string
	var scene *cutscene.Scene
	var err error
	if path != "" {
		if scene, err = cutscene.Load(path); err != nil {
			return err
		}
	} else if check || dir != "" || movie.client != "" {
		return fmt.Errorf("-scene is required for validation")
	}
	if dir != "" {
		if world < 0 || world > 255 {
			return fmt.Errorf("-world must be a slot from 0 to 255")
		}
		g, err := ground.Open(dir)
		if err != nil {
			return err
		}
		defer g.Close()
		if err := checkGround(g, uint8(world), scene); err != nil {
			return err
		}
		if !check && movie.client == "" {
			mesh, err = previewMesh(g, uint8(world), scene)
			if err != nil {
				return err
			}
		}
	}
	if movie.client != "" {
		if check {
			return fmt.Errorf("choose either -check or -render")
		}
		return movie.render(scene, out)
	}
	if check {
		fmt.Printf("%s: %d marks, %.2fs, title at %.2fs\n", scene.Title, len(scene.Frames), float64(scene.Duration())/1000, float64(scene.TitleAt)/1000)
		return nil
	}
	b, err := json.Marshal(scene)
	if err != nil {
		return err
	}
	page, err := embedData(editor, "initial", b)
	if err != nil {
		return err
	}
	page = bytes.Replace(page, []byte(`<script src="arena.js"></script>`), append(append([]byte("<script>\n"), arenaRenderer...), []byte("\n</script>")...), 1)
	page, err = embedData(page, "geometry", []byte(mesh))
	if err != nil {
		return err
	}
	if movie.footage != "" {
		video, err := os.ReadFile(movie.footage)
		if err != nil {
			return err
		}
		if len(video) < 12 || string(video[4:8]) != "ftyp" {
			return fmt.Errorf("-footage must be an MP4 file")
		}
		page, err = embedData(page, "footage", []byte(base64.StdEncoding.EncodeToString(video)))
		if err != nil {
			return err
		}
	}
	if err := os.WriteFile(out, page, 0644); err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

// Keep the template usable as an unseeded editor and tolerate formatting of its script bodies.
func embedData(page []byte, id string, data []byte) ([]byte, error) {
	tag := []byte(`id="` + id + `">`)
	before, body, found := bytes.Cut(page, tag)
	end := []byte("</script>")
	_, after, closed := bytes.Cut(body, end)
	if !found || !closed {
		return nil, fmt.Errorf("editor template is missing %s data", id)
	}
	return bytes.Join([][]byte{before, tag, data, end, after}, nil), nil
}

func checkGround(g *ground.Ground, world uint8, scene *cutscene.Scene) error {
	crosses := func(a, b cutscene.Point) ground.Crossing {
		return g.Crosses(world, a[0], a[1], a[2], b[0], b[1], b[2])
	}
	for i, f := range scene.Frames {
		if len(g.Surfaces(world, f.Eye[0], f.Eye[2], -65536, f.Eye[1])) == 0 {
			return fmt.Errorf("mark %d has no baked ground beneath it in world %d", i+1, world)
		}
		if i > 0 && !f.Cut {
			a, b := scene.Frames[i-1].Eye, f.Eye
			if hit := crosses(a, b); hit != ground.CrossNone {
				return fmt.Errorf("camera to mark %d crosses %s", i+1, hit)
			}
			if hit := crosses(b, a); hit != ground.CrossNone {
				return fmt.Errorf("camera to mark %d passes the back of %s", i+1, hit)
			}
		}
		// A cut jumps to its mark. A travelling shot uses the same smoothstep
		// on eye and look, so a linear parameter samples the same sightlines.
		start := f
		if i > 0 && !f.Cut {
			start = scene.Frames[i-1]
		}
		distance := func(a, b cutscene.Point) float64 {
			return math.Hypot(math.Hypot(float64(a[0]-b[0]), float64(a[1]-b[1])), float64(a[2]-b[2]))
		}
		n := max(1, int(math.Ceil(2*max(distance(start.Eye, f.Eye), distance(start.Look, f.Look)))))
		for j := 0; j <= n; j++ {
			t := float32(j) / float32(n)
			var eye, look cutscene.Point
			for k := range eye {
				eye[k] = start.Eye[k] + t*(f.Eye[k]-start.Eye[k])
				look[k] = start.Look[k] + t*(f.Look[k]-start.Look[k])
			}
			if hit := crosses(eye, look); hit != ground.CrossNone {
				return fmt.Errorf("view to mark %d at %.0f%% meets %s", i+1, 100*t, hit)
			}
		}
	}
	return nil
}
