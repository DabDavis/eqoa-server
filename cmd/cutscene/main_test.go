package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableEditorEmbedsTheSceneAndRenderer(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "studio.html")
	video := []byte("\x00\x00\x00\x14ftypisom")
	footage := filepath.Join(dir, "review.mp4")
	if err := os.WriteFile(footage, video, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run("../../tools/cutscenes/icetomb.json", out, false, "", -1, movieOptions{footage: footage}); err != nil {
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
	if !found || !closed || json.Unmarshal(seed, &scene) != nil || scene.Title != "The Named King" || len(scene.Frames) != 8 {
		t.Fatal("portable editor did not open with its authored scene")
	}
	if !bytes.Contains(page, []byte(`id="footage">`+base64.StdEncoding.EncodeToString(video)+`</script>`)) {
		t.Fatal("portable editor is missing its game render")
	}
	if bytes.Contains(page, []byte(`src="arena.js"`)) || !bytes.Contains(page, []byte("function arenaPreview(")) {
		t.Fatal("portable editor still depends on an external renderer script")
	}
}
