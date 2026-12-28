package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// quiver puts n pieces of ammunition of the kind in the pack.
func (f *switchFixture) quiver(kind, n int) {
	f.t.Helper()
	name := map[int]string{entity.AmmoArrows: "test arrow", entity.AmmoBolts: "test bolt"}[kind]
	id := f.weapon(name, -1, 0, 0, 0)
	if _, err := f.db.Exec(`UPDATE itempattern SET unk3 = ?, maxstack = 9999 WHERE patternid = ?`, kind, id); err != nil {
		f.t.Fatal(err)
	}
	f.own(id, -1)
	if _, err := f.db.Exec(`UPDATE charinventory SET stackleft = ? WHERE patternid = ?`, n, id); err != nil {
		f.t.Fatal(err)
	}
}

// An attack art shot from a bow wants arrows in the pack and from a crossbow
// bolts (jibrish, 2026-12-28): without them it is refused in words, no power
// spent. A thrown weapon's art and a buff that only wants the bow held need
// none, and the art leaves the stack as it was.
func TestABowArtNeedsAmmunition(t *testing.T) {
	const bow, crossbow, thrown = 7, 9, 10
	for _, c := range []struct {
		name         string
		attack, ammo int
		buff         bool
		line         string // the refusal, "" when the art goes
	}{
		{"a bow and no arrows", bow, 0, false, "You need arrows to use Test Shot."},
		{"a bow and bolts", bow, entity.AmmoBolts, false, "You need arrows to use Test Shot."},
		{"a bow and arrows", bow, entity.AmmoArrows, false, ""},
		{"a crossbow and arrows", crossbow, entity.AmmoArrows, false, "You need bolts to use Test Shot."},
		{"a crossbow and bolts", crossbow, entity.AmmoBolts, false, ""},
		{"a thrown weapon", thrown, 0, false, ""},
		{"a buff with a bow and no arrows", bow, 0, true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSwitchFixture(t, ClassRanger)
			f.own(f.weapon("Test Launcher", 16, c.attack, 100, 25), 18)
			if c.ammo != 0 {
				f.quiver(c.ammo, 5)
			}
			f.art(1830, "Test Shot", "Range")
			if c.buff {
				if _, err := f.db.Exec(`UPDATE spelleffect SET effects = ? WHERE spellid = 1830`,
					`{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":300,"req_equipment":"Range","effects":[{"kind":"stat","stat":"wis","amount":90}]}`); err != nil {
					t.Fatal(err)
				}
				if _, err := f.db.Exec(`UPDATE spellpattern SET scope = 0 WHERE spellid = 1830`); err != nil {
					t.Fatal(err)
				}
			}
			f.look()
			power := f.player.Power
			out := f.cast("Test Shot")
			if c.line != "" {
				if began(out) || !toldLine(out, c.line) || f.player.Power != power {
					t.Fatalf("%x, power %d of %d: want %q alone", out, f.player.Power, power, c.line)
				}
				return
			}
			if !began(out) || toldWeapon(out) {
				t.Fatalf("%x: want the cast", out)
			}
			if c.ammo != 0 {
				var left int
				if err := f.db.QueryRow(`SELECT c.stackleft FROM charinventory c JOIN itempattern p USING(patternid) WHERE p.unk3 = ?`, c.ammo).Scan(&left); err != nil || left != 5 {
					t.Errorf("%d left (%v), want the 5 it had", left, err)
				}
			}
		})
	}
}
