package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/content"
)

// lockFeatures locks the features with those spells of theirs, for the test.
func lockFeatures(t *testing.T, spells map[int64][]int64, features ...int64) {
	t.Helper()
	var locks []content.Lock
	for _, f := range features {
		locks = append(locks, content.Lock{Pack: "test", Kind: content.Feature, Ref: f})
	}
	s := content.Make([]content.Pack{{Name: "test", Title: "The Test Pack", Locked: true}}, locks)
	s.Features(spells)
	content.Use(s)
	t.Cleanup(func() { content.Use(nil) })
}

// A were's crit with the weres locked is a plain crit: no cloud, no roll, no
// infection, and the ability is not spent; opened, the next one carries it.
func TestALockedWeresCritInfectsNobody(t *testing.T) {
	r := newWereRig(t)
	were := r.npc("wolfwere")
	p, sess := r.player("Hero", 30, were)
	r.roll = 0 // every roll infects
	lockFeatures(t, nil, content.Were)
	seen := r.fightFor(were, p.ServerID, sess, 0, 40*time.Second)
	if len(seen[WereInfectFX]) != 0 || r.rolls != 0 || len(r.heard) != 0 {
		t.Fatalf("locked: the cloud %d times, %d rolls, %d infections", len(seen[WereInfectFX]), r.rolls, len(r.heard))
	}
	if len(seen[redSwingFX]) == 0 {
		t.Fatal("locked: no plain crit either")
	}
	if w := wereWords(were, r.at(0)); w != "" {
		t.Errorf("#stats says %q", w)
	}
	content.Use(nil)
	seen = r.fightFor(were, p.ServerID, sess, 40*time.Second, 80*time.Second)
	if len(seen[WereInfectFX]) != 1 || len(r.heard) != 1 {
		t.Fatalf("opened: the cloud %d times, %d infections", len(seen[WereInfectFX]), len(r.heard))
	}
}

// A character that is a vampire is none while they are locked, and is again once
// they open; one whose GM set the locks aside stays one.
func TestALockedVampireIsNone(t *testing.T) {
	p := &Player{CharServerID: 7, Vampire: true}
	if !p.isVampire() {
		t.Fatal("the control: no vampire")
	}
	lockFeatures(t, nil, content.Vampire)
	if p.isVampire() {
		t.Fatal("a vampire while they are locked")
	}
	content.SetBypass(7, 1, true)
	if !p.isVampire() {
		t.Error("its locks set aside, and no vampire")
	}
	content.SetBypass(7, 1, false)
	content.Use(nil)
	if !p.isVampire() {
		t.Error("opened, and no vampire")
	}
}

// A locked feature's form is put on nobody, whatever would, and one worn comes
// off at the lock; another effect, the control, stays.
func TestALockedFormIsWornByNobody(t *testing.T) {
	w := NewWorld()
	p := &Player{ServerID: 1, CharServerID: 7, Name: "Hero", Level: 50, HP: 100, MaxHP: 100}
	w.Players[p.ServerID] = p
	now := time.Now()
	put := func(id int, name string) {
		w.mu.Lock()
		w.addEffectLocked(p, &ActiveEffect{SpellID: id, Name: name, Until: now.Add(time.Hour)}, now)
		w.mu.Unlock()
	}
	forms := map[int64][]int64{content.Were: {1820}, content.Vampire: {760002}}
	put(1820, "Ratwere")
	put(760002, "Vampire Form")
	put(55, "Endure Fire")
	put(InfectionEffectID("wolfwere"), "infection")
	if len(p.Effects) != 4 {
		t.Fatalf("the control: %d effects", len(p.Effects))
	}
	lockFeatures(t, forms, content.Were, content.Vampire)
	if n := w.ApplyFeatures(); n != 3 || len(p.Effects) != 1 || p.Effects[0].SpellID != 55 {
		t.Fatalf("locked: %d came off, %d left", n, len(p.Effects))
	}
	put(1820, "Ratwere")
	put(760002, "Vampire Form")
	put(InfectionEffectID("wolfwere"), "infection")
	if len(p.Effects) != 1 {
		t.Fatalf("locked, and %d effects", len(p.Effects))
	}
	content.Use(nil)
	put(1820, "Ratwere")
	if len(p.Effects) != 2 {
		t.Fatal("opened, and the form is not worn")
	}
}
