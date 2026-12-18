package entity

import (
	"testing"
	"time"
)

// A player who dies in a form (a were form, an illusion) lies in that body
// until it rises: the death clears its spells, the form among them, but the
// corpse must not stand up in its own body (Live petition 6212). At the
// respawn, or a rez, its own body is back.
func TestACorpseKeepsTheFormItFellIn(t *testing.T) {
	const own, wolf = 0x70D898C6, 0x0E030048
	for _, rise := range []string{"respawn", "rez"} {
		f := newDeathFixture(t)
		f.p.ModelID, f.p.Size = own, 1
		now := time.Unix(1_800_000_000, 0)
		f.w.mu.Lock()
		f.w.addEffectLocked(f.p, &ActiveEffect{SpellID: 700667, Name: "Wolfwere", Icon: 0x4444,
			Until: now.Add(time.Hour), Form: wolf, FormSize: 1.2}, now)
		if m, s := f.p.Body(); m != wolf || s != 1.2 {
			f.w.mu.Unlock()
			t.Fatalf("in the form: body %#x at %v, want %#x at 1.2", m, s, wolf)
		}
		f.w.playerDiedLocked(f.sess, f.p, now)
		for _, e := range f.p.Effects {
			if e.Form != 0 {
				t.Errorf("%s: the form outlived the death (%s); this test means the corpse's body", rise, e.Name)
			}
		}
		if m, s := f.p.Body(); m != wolf || s != 1.2 {
			t.Errorf("%s: the corpse shows %#x at %v, want the form it fell in %#x at 1.2", rise, m, s, wolf)
		}
		if rise == "respawn" {
			f.w.playerRespawnSystem(now.Add(PlayerRespawnDelay + time.Second))
		} else {
			f.w.riseLocked(f.p)
		}
		if m, _ := f.p.Body(); m != own {
			t.Errorf("%s: risen in %#x, want its own body %#x", rise, m, own)
		}
		f.w.mu.Unlock()
	}
}

// A corpse with no form shows its own body, and a second death does not show
// the first death's form.
func TestACorpseWithNoFormShowsItsOwnBody(t *testing.T) {
	const own, wolf = 0x70D898C6, 0x0E030048
	f := newDeathFixture(t)
	f.p.ModelID, f.p.Size = own, 1
	now := time.Unix(1_800_000_000, 0)
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	f.w.addEffectLocked(f.p, &ActiveEffect{SpellID: 700667, Name: "Wolfwere", Until: now.Add(time.Hour), Form: wolf}, now)
	f.w.playerDiedLocked(f.sess, f.p, now)
	f.w.riseLocked(f.p)
	f.p.HP = 5
	f.w.playerDiedLocked(f.sess, f.p, now.Add(time.Minute))
	if m, _ := f.p.Body(); m != own {
		t.Errorf("a second death with no form: corpse %#x, want its own %#x", m, own)
	}
}
