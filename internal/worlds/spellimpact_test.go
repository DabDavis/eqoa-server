package worlds

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestTargetSpellImpactArt(t *testing.T) {
	const source uint32 = 0xabcde123
	create := [11]uint32{3, 1, 0x1234, 0x00310001}
	begin := [11]uint32{1, 2}
	action := [11]uint32{2, 39}
	release := [11]uint32{1, 3, 1, 5000}
	impact := [11]uint32{3, 3, 0x1235, 0x0020ffff}
	sound := [11]uint32{11, 2, 0x1236, 0x0004ffff}
	anchored := [11]uint32{3, 4, 0x1237, 0x0002ffff}
	end := [11]uint32{4, 1}
	caster := [][11]uint32{create, begin, action, release, impact, sound, anchored, end}
	eventLists := func(lists ...[][11]uint32) []byte {
		var data []byte
		for _, list := range lists {
			data = binary.LittleEndian.AppendUint32(data, uint32(len(list)))
			for _, event := range list {
				for _, value := range event {
					data = binary.LittleEndian.AppendUint32(data, value)
				}
			}
		}
		return data
	}
	original := eventLists(caster, nil, nil)
	stock := &node{ty: spellEffectRecord, version: 2, kids: []*node{
		{ty: spellEffectID, tail: binary.LittleEndian.AppendUint32(nil, source)},
		{ty: spellEffectEvents, tail: original},
	}}
	resident := []Resident{{Name: "SPELLFX.CSF", Art: newArt([]*node{stock}, nil)}}
	base := objf()
	patched, built, err := AddArt(nil, base, ArtRecipe{TargetSpellImpacts: true}, resident)
	if err != nil || built.Objects != 1 {
		t.Fatalf("build: %v, objects = %d", err, built.Objects)
	}
	aliases, err := TargetSpellImpacts(patched)
	if err != nil || len(aliases) != 1 || aliases[source] != source^spellImpactXOR {
		t.Fatalf("aliases = %x, %v", aliases, err)
	}
	data, err := inflateCSF(patched)
	if err != nil {
		t.Fatal(err)
	}
	read, err := parseForest(data, 32)
	if err != nil || len(read) != 1 {
		t.Fatalf("read variants: %d, %v", len(read), err)
	}
	caster[4][3], caster[5][3] = 0x0022ffff, 0x0006ffff
	if !bytes.Equal(read[0].child(spellEffectEvents).tail, eventLists(caster, nil, nil)) {
		t.Fatal("release particles and sound must move, preserving every other event")
	}
	caster[4], caster[5] = impact, sound
	if !bytes.Equal(original, eventLists(caster, nil, nil)) {
		t.Fatal("the stock effect changed")
	}
	if got, err := retargetSpellRelease(eventLists(caster, [][11]uint32{impact}, nil)); err != nil || got != nil {
		t.Fatal("an effect with an authored target list must keep its placement")
	}
	caster = append(caster, [11]uint32{8, 1})
	if got, err := retargetSpellRelease(eventLists(caster, nil, nil)); err != nil || got != nil {
		t.Fatal("projectile effects must keep their placement")
	}
	if _, _, err := AddArt(nil, patched, ArtRecipe{TargetSpellImpacts: true}, resident); err != nil {
		t.Fatalf("rebuilding the same release art: %v", err)
	}
}
