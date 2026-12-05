package entity

import (
	"testing"
	"time"
)

func TestShiimeaRohDrainsPowerAndBlocksDrinkingUntilItEnds(t *testing.T) {
	c := newCaster(t)
	c.p.Class = classAlchemist
	c.p.Power = 300
	spell := wbSpell(918016, 55, 0, "Shiimea'Roh", `{
		"v":1,"scope":"self","duration_s":12,"effects":[
			{"kind":"power","amount":0,"absolute":true},
			{"kind":"invulnerable","mitigation":{"pct":100,"incoming":true,"block_drink":true}}
		]
	}`)
	c.castOn(t, spell, 0)
	if c.p.Power != 0 {
		t.Fatalf("power after using Shiimea'Roh = %d, want 0", c.p.Power)
	}
	if got := c.w.mitigateIncomingLocked(c.p, 100, c.at(5*time.Second)); got != 0 {
		t.Fatalf("damage while the effect lasts = %d, want 0", got)
	}
	if got := c.use(t, sublimation(0), 0, 5*time.Second); got != "You are too weak to drink." {
		t.Fatalf("drinking while the effect lasts: %q", got)
	}
	if got := c.use(t, sublimation(0), 0, 15*time.Second); got != "" {
		t.Fatalf("drinking after the effect expired: %q", got)
	}
}
