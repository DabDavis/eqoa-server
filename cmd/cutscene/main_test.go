package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableEditorEmbedsTheSceneAndRenderer(t *testing.T) {
	out := filepath.Join(t.TempDir(), "studio.html")
	if err := run("../../tools/cutscenes/icetomb.json", out, false, "", -1, movieOptions{}); err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	_, body, found := bytes.Cut(page, []byte(`id="initial">`))
	seed, _, closed := bytes.Cut(body, []byte("</script>"))
	var scene struct {
		Title  string
		Frames []json.RawMessage
	}
	if !found || !closed || json.Unmarshal(seed, &scene) != nil || scene.Title != "Tomb of the Unknown King" || len(scene.Frames) != 8 {
		t.Fatal("portable editor did not open with its authored scene")
	}
	if bytes.Contains(page, []byte(`src="arena.js"`)) || !bytes.Contains(page, []byte("function arenaPreview(")) {
		t.Fatal("portable editor still depends on an external renderer script")
	}
}
