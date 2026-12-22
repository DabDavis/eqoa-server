package entity

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/eqoa/pkg/pkg/esf"
	"github.com/eqoa/server/internal/worlds"
)

type gukDiscData struct {
	dir string
	t   *testing.T
}

func (d gukDiscData) Open(name string) (io.ReaderAt, int64, error) {
	f, err := os.Open(filepath.Join(d.dir, "DATA", name))
	if err != nil {
		return nil, 0, err
	}
	d.t.Cleanup(func() { f.Close() })
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	return f, info.Size(), nil
}

// Test against the original Frontiers files, without a patch file or
// server database. Check the record type as well as the dictionary ID.
func TestGukDiscAssets(t *testing.T) {
	dir := os.Getenv("EQOA_DISC_DIR")
	if dir == "" {
		t.Skip("set EQOA_DISC_DIR to the disc root containing DATA and DATA2")
	}
	ids := func(f *esf.ObjFile, kind, header uint16) map[uint32]bool {
		t.Helper()
		defer f.Close()
		if _, err := f.Root(); err != nil {
			t.Fatal(err)
		}
		found := make(map[uint32]bool)
		for _, o := range f.AllObjects() {
			if o.Type == kind {
				if h := o.Child(header); h != nil && h.Size >= 4 {
					found[uint32(f.ReadInt32At(h.Offset))] = true
				}
			}
		}
		return found
	}
	chars, err := esf.Open(filepath.Join(dir, "DATA", "CHAR.ESF"))
	if err != nil {
		t.Fatal(err)
	}
	bodies := ids(chars, esf.TypeCSprite, esf.TypeCSpriteHeader)
	for body, id := range gukDiscBodies {
		if body == gukMushroom {
			_, err := worlds.ArtBox(gukDiscData{dir, t}, worlds.Extra{From: "TUNARIA.ESF", Zone: 157, Sprite: worlds.DictID(id)})
			if err != nil {
				t.Error(err)
			}
		} else if !bodies[uint32(id)] {
			t.Errorf("%s (%08X) missing from CHAR.ESF", body, id)
		}
	}
	data, err := esf.DecompressCSF(filepath.Join(dir, "DATA2", "SPELLFX.CSF"))
	if err != nil {
		t.Fatal(err)
	}
	spells, err := esf.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	fx := ids(spells, esf.TypeSpellEffect, esf.TypeSpellEffectHeader)
	for _, id := range []uint32{gukLightningFX, gukPoisonFX, gukTauntFX, gukRallyFX} {
		if !fx[id] {
			t.Errorf("effect %08X missing from SPELLFX.CSF", id)
		}
	}
}
