package entity

import (
	"fmt"
	"testing"
)

// jibrish 2026-12-07, board jib #1254 item 44 (Live petition 5872): a necromancer's tap lands on one creature of a
// pack and calls none of its own to its help ("these can be used to single pull mobs out of a pack"): a spell with
// "no_social" in its record. The control: the same tap without it calls the guard beside its target.
func TestANoSocialTapPullsOneOutOfAPack(t *testing.T) {
	const tap = `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,%s"duration_s":600,"stack":0,"level":4,` +
		`"min_level":1,"req_equipment":"Any","sheet_type":"Drain","effects":[{"id":"0729","type":"Drain","kind":"drain",` +
		`"stat":"str","amount":-20,"resist":"mind"}]}`
	for _, c := range []struct {
		quiet string
		came  bool
	}{{`"no_social":true,`, false}, {``, true}} {
		f := newSocialFix(t)
		victim := f.npc(100, "Guard Alinon", 30, humanBody, 1000, 1000)
		near := f.npc(101, "Guard Brenna", 30, humanBody, 1008, 1000)
		d, err := ParseSpellJSON("Tap Strength", "", fmt.Sprintf(tap, c.quiet))
		if err != nil {
			t.Fatal(err)
		}
		if d.NoSocial == c.came {
			t.Fatalf("NoSocial %v read from %q", d.NoSocial, c.quiet)
		}
		cs := &castState{spell: CastSpell{SpellID: 1424, Name: "Tap Strength", Level: 4, Scope: 1, Def: d}, caster: f.p.ServerID,
			targets: []EntityID{victim.ServerID}}
		f.w.mu.Lock()
		f.w.landOnNPCLocked(cs, f.p, f.sess, victim, f.now)
		quiet := f.w.socialQuiet
		f.w.mu.Unlock()
		if !f.attacks(victim) {
			t.Errorf("%q: the tapped guard does not fight: enemy %d", c.quiet, victim.CurrentEnemy)
		}
		if f.attacks(near) != c.came {
			t.Errorf("%q: the guard beside it came %v, want %v", c.quiet, f.attacks(near), c.came)
		}
		if quiet {
			t.Errorf("socialQuiet left set after the landing")
		}
	}
}
