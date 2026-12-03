package entity

import (
	"bytes"
	"testing"
)

// A familiar at the Pet Groomer (petdyes.go's groomedOfLocked; jibrish,
// 2026-12-02: a familiar "that works with the pet groomer for color change").

// With no pet out, the Groomer's look and the picker's preview are the
// familiar's, and a client that draws pet dyes is sent its dyes by the id it
// knows it by. The controls: with a pet out, the Groomer dyes the pet and the
// familiar keeps drawing in its own body's dyes; dismissed, there is nothing
// to dye and nothing sent.
func TestTheGroomerDyesAFamiliar(t *testing.T) {
	r := newMercRig(t)
	if _, ok := r.w.PetLookOf(r.sess); ok {
		t.Fatal("a look with neither pet nor familiar out")
	}
	fs := r.callFamiliar(0)
	const body = 0xFBABEB00 // Healbot's
	look, ok := r.w.PetLookOf(r.sess)
	if !ok || look.Name != "Healbot" || look.Look != body {
		t.Fatalf("the familiar's look: %+v %v, want Healbot's body %#x", look, ok, uint32(body))
	}

	vs := GetOrCreateVisibility(r.sess)
	for i, e := range vs.ChannelEntity {
		if e == fs.npc.ServerID {
			vs.ChannelEntity[i] = 0 // the rig's own slot for it, if any: the test's below
		}
	}
	vs.ChannelEntity[3], vs.ChannelObjectID[3] = fs.npc.ServerID, 100007
	r.p.PetDyes = map[uint32]PetDye{body: {0xD10000FF, 0}}
	if id, lk, dye, _, _, ok := r.w.PetDyePreview(r.sess); !ok || id != 100007 || lk != body || dye[0] != 0xD10000FF {
		t.Fatalf("the picker's preview: id %d body %#x dye %x %v, want the familiar's slot 100007 in red", id, lk, dye, ok)
	}
	r.sess.SetPetDyes(true)
	r.sess.Queue().GetPending()
	r.w.mu.Lock()
	r.w.petDyesSyncSystem()
	r.w.mu.Unlock()
	red := petDyesBody(petDyed{id: 100007, look: body, dye: PetDye{0xD10000FF, 0}})
	if got := petDyeSets(r.sess); len(got) != 1 || !bytes.Equal(got[0], red) {
		t.Fatalf("the familiar's dyes sent: %x, want %x", got, red)
	}

	pet := &NPC{ServerID: 2300, Name: "Construct", ModelID: jarekLook, Owner: r.p.ServerID, HP: 10, MaxHP: 10}
	r.w.NPCs[pet.ServerID] = pet
	if r.w.pets == nil {
		r.w.pets = make(map[EntityID]*petState)
	}
	r.w.pets[r.p.ServerID] = &petState{owner: r.p, npc: pet}
	if look, ok := r.w.PetLookOf(r.sess); !ok || look.Look != jarekLook {
		t.Fatalf("with a pet out: %+v %v, want the pet's body", look, ok)
	}
	r.w.mu.Lock()
	r.w.petDyesSyncSystem()
	r.w.mu.Unlock()
	if got := petDyeSets(r.sess); len(got) != 0 {
		t.Fatalf("a pet out changed what the familiar is drawn in: %x", got)
	}
	delete(r.w.pets, r.p.ServerID)
	delete(r.w.NPCs, pet.ServerID)

	if _, ok := r.w.DismissFamiliar(r.sess); !ok {
		t.Fatal("the familiar was not dismissed")
	}
	if _, ok := r.w.PetLookOf(r.sess); ok {
		t.Fatal("a look after the familiar went")
	}
	r.w.mu.Lock()
	r.w.petDyesSyncSystem()
	r.w.mu.Unlock()
	if got := petDyeSets(r.sess); len(got) != 1 || !bytes.Equal(got[0], []byte{0}) {
		t.Fatalf("after the familiar went: %x, want the empty set", got)
	}
}
