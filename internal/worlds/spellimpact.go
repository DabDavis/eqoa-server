package worlds

import (
	"encoding/binary"
	"fmt"
)

const (
	spellEffectRecord = 0xc200
	spellEffectID     = 0xc210
	spellEffectEvents = 0xc220
	spellEventSize    = 44

	// The retail and Rust loaders read the first word of the ID record and
	// skip the rest. Tag the alias there so the game server can read its
	// mapping from the same art file that the patch server serves.
	spellImpactTag = 0x31584654 // TFX1
	spellImpactXOR = 0x7b456d92
)

// spellImpactArt adds target-anchored variants of stock effects that have a
// caster-only release. Their referenced resources are already loaded from
// SPELLFX.CSF. Each original ID continues to refer to the stock effect.
func spellImpactArt(resident []Resident) ([]*node, error) {
	for _, file := range resident {
		if file.Name != "SPELLFX.CSF" {
			continue
		}
		var variants []*node
		for _, effect := range file.Art.roots {
			id := effect.child(spellEffectID)
			events := effect.child(spellEffectEvents)
			if effect.ty != spellEffectRecord || id == nil || len(id.tail) != 4 || events == nil {
				continue
			}
			original := word(id.tail, 0)
			if original == 0 || file.Art.dict[original] != effect {
				continue
			}
			retargeted, err := retargetSpellRelease(events.tail)
			if err != nil {
				return nil, fmt.Errorf("spell effect %08x: %w", original, err)
			}
			if retargeted == nil {
				continue
			}
			alias := original ^ spellImpactXOR
			if alias == 0 {
				return nil, fmt.Errorf("spell effect %08x has a zero alias", original)
			}
			var header []byte
			for _, v := range []uint32{alias, spellImpactTag, original} {
				header = binary.LittleEndian.AppendUint32(header, v)
			}
			variants = append(variants, &node{ty: spellEffectRecord, version: effect.version, kids: []*node{
				{ty: spellEffectID, version: id.version, tail: header},
				{ty: spellEffectEvents, version: events.version, tail: retargeted},
			}})
		}
		return variants, nil
	}
	return nil, fmt.Errorf("targeted spell effects require the resident SPELLFX.CSF")
}

func retargetSpellRelease(data []byte) ([]byte, error) {
	var lists [3][]byte
	rest := data
	for i := range lists {
		if len(rest) < 4 || uint64(word(rest, 0))*spellEventSize > uint64(len(rest)-4) {
			return nil, fmt.Errorf("invalid event list %d", i)
		}
		end := 4 + int(word(rest, 0))*spellEventSize
		lists[i], rest = rest[4:end], rest[end:]
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("trailing spell event data")
	}
	// Authored target/area lists and projectile or lightning travel already
	// have their own placement. Re-anchor only the caster-only effects.
	if len(lists[1]) != 0 || len(lists[2]) != 0 {
		return nil, nil
	}
	caster := lists[0]
	release, castEnd := -1, 0
	hasAction := false
	for i := 0; i < len(caster); i += spellEventSize {
		e := caster[i:]
		switch word(e, 0) {
		case 1:
			if word(e, 4) == 2 {
				castEnd = i + spellEventSize // wait for the cast timer
			}
			if release == -1 && word(e, 4) == 3 && word(e, 8) == 1 {
				release = i + spellEventSize // wait for the release animation's trigger
			}
		case 2, 15:
			hasAction = true
		case 7, 8, 13:
			return nil, nil
		}
	}
	if release == -1 {
		if hasAction {
			return nil, nil // no way to separate a body animation from its wind-up
		}
		release = castEnd // a stationary effect with no casting action
	}
	var variant []byte
	for i := release; i < len(caster); i += spellEventSize {
		e := caster[i:]
		switch word(e, 0) {
		case 3, 9, 11: // create a particle emitter, sprite or positional sound
			flags := word(e, 12)
			if word(e, 8) == 0 || word(e, 8) == ^uint32(0) || flags&0x30000 != 0 {
				continue // no resource, or an explicitly authored actor
			}
			if variant == nil {
				variant = append([]byte(nil), data...)
			}
			binary.LittleEndian.PutUint32(variant[4+i+12:], flags|0x20000) // use the primary target
		}
	}
	return variant, nil
}

// TargetSpellImpacts reads source-to-alias IDs from a built patch art file.
func TargetSpellImpacts(csf []byte) (map[uint32]uint32, error) {
	data, err := inflateCSF(csf)
	if err != nil {
		return nil, err
	}
	if len(data) < 32 || string(data[:4]) != "FJBO" {
		return nil, fmt.Errorf("patch art is not an OBJF file")
	}
	start := binary.LittleEndian.Uint64(data[16:])
	if start < 32 || start > uint64(len(data)) {
		return nil, fmt.Errorf("invalid patch art record offset %d", start)
	}
	roots, err := parseForest(data, int64(start))
	if err != nil {
		return nil, err
	}
	impacts := make(map[uint32]uint32)
	for _, root := range roots {
		id := root.child(spellEffectID)
		if root.ty != spellEffectRecord || id == nil || len(id.tail) != 12 || word(id.tail, 4) != spellImpactTag {
			continue
		}
		alias, original := word(id.tail, 0), word(id.tail, 8)
		if alias == 0 || original == 0 || alias != original^spellImpactXOR || impacts[original] != 0 || root.child(spellEffectEvents) == nil {
			return nil, fmt.Errorf("invalid targeted spell effect %08x for %08x", alias, original)
		}
		impacts[original] = alias
	}
	return impacts, nil
}
