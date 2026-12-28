package database

import "testing"

func TestRaidZoneAt(t *testing.T) {
	for _, c := range []struct {
		world int
		x, z  float64
		want  string
	}{
		{3, 4841, 4369, RaidZoneSolusek}, // Lord Nagafen
		{3, 5808, 5268, ""},              // Lavastorm, before its gate
		{0, 4861, 4396, RaidZoneVox},     // Lady Vox
		{0, 4869, 4900, ""},              // Permafrost's snow
		{0, 25421, 3095, "isle"},
		{4, 4812, 5575, "sky"},
		{5, 4842, 2750, "disease"},
		{5, 4455, 6545, "plateau"},
		{0, 25000, 15000, ""},
	} {
		if got := RaidZoneAt(c.world, c.x, c.z); got != c.want {
			t.Errorf("RaidZoneAt(%d, %.0f, %.0f) = %q, want %q", c.world, c.x, c.z, got, c.want)
		}
	}
}

func TestRaidStageCreature(t *testing.T) {
	for name, want := range map[string]bool{"Lord Pickclaw": true, "KHAL Templar": true, "Archon Aereth": true,
		"adept pickclaw brawler": false, "gnoll scout": false, "": false} {
		if got := RaidStageCreature(name); got != want {
			t.Errorf("RaidStageCreature(%q) = %v", name, got)
		}
	}
}
