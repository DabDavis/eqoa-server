package entity

import (
	"testing"
	"time"
)

// A bard's power dance also of the songs' stack type (also_stack) is one power
// buff with a song and, as before, with an enchanter's Empathic; a song is
// still none with an Empathic (Live petition 6940, dab 2026-12-25).
func TestADanceIsOnePowerBuffWithASong(t *testing.T) {
	mk := func(id, level int, name, effects string) CastSpell {
		return CastSpell{SpellID: id, DisplayIndex: id % 40, Level: level, Scope: 2, Name: name, Icon: uint32(id),
			CastTime: time.Second, PowerCost: 10, Range: 30, Def: SpellDefFrom(name, "", "", effects)}
	}
	pot := func(stack, level, amount int, secs, more string) string {
		return `{"v":1,"scope":"group","stack":` + itoa(stack) + `,` + more + `"level":` + itoa(level) + `,"duration_s":` + secs +
			`,"effects":[{"type":"Statistic Change","kind":"stat","stat":"pot","amount":` + itoa(amount) + `}]}`
	}
	dance := mk(164, 20, "Power Dance", pot(3, 20, 51, "24", `"also_stack":171,`))
	song := mk(700714, 55, "Harmony", pot(171, 55, 30, "150", ""))
	empathic := mk(700861, 12, "Empathic Breeze", pot(3, 12, 2, "1800", ""))

	d, s, e := BuffLine(&dance), BuffLine(&song), BuffLine(&empathic)
	if !sameLine(d, s) {
		t.Errorf("the dance and the song are not one line: %q %q", d, s)
	}
	if !sameLine(d, e) {
		t.Errorf("the dance and the Empathic are no longer one line: %q %q", d, e)
	}
	if sameLine(s, e) {
		t.Errorf("the song and the Empathic are one line: %q %q", s, e)
	}
	plain := mk(164, 20, "Power Dance", pot(3, 20, 51, "24", ""))
	if sameLine(BuffLine(&plain), s) {
		t.Errorf("control: without also_stack the dance and the song are one line")
	}

	c := newCaster(t)
	c.castOn(t, song, 0)
	c.castOn(t, dance, 10*time.Second) // the stronger takes effect, the longer song waits under it
	if got := c.working(); len(got) != 1 || got[0] != "Power Dance" {
		t.Fatalf("a dance over a song: working %v, on %v", got, c.effectNames())
	}
	c = newCaster(t)
	c.castOn(t, dance, 0)
	c.castOn(t, song, 5*time.Second) // the weaker, longer song waits for the dance to end
	if got := c.working(); len(got) != 1 || got[0] != "Power Dance" {
		t.Fatalf("a song over a dance: working %v, on %v", got, c.effectNames())
	}
}
