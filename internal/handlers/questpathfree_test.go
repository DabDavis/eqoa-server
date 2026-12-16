package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// Heirloom petition 4749: a wizard whose basic grant held the plain
// Vylinnuza's Merciless Blizzard was refused every epic ability, as if one
// were chosen already. The control: the epic's own ability still refuses a
// second one, and so does a path's at 49, which no free list excuses.
func TestALevelsOwnSpellClaimsNoEpicAbility(t *testing.T) {
	f := newPathRig(t, 60)
	const qEpic, plain, burn, storm = 990100, 990001, 990002, 990003
	f.spell(plain, "Cold Front", 60, "")
	f.spell(burn, "Ascended Power Burn", 60, "")
	f.spell(storm, "Ascended Cold Front", 60, "")
	f.quest(qEpic, "60/evil-caster/reward-enchanter", choice("Power Burn=990002:0", "Cold Front=990003:0"))
	for id, source := range map[int]string{plain: "vendor", burn: "eqoa-data epic", storm: "eqoa-data epic", spPowerJet: "eqoa-data"} {
		if _, err := f.db.Exec(`INSERT OR REPLACE INTO classspells (class, spellid, source) VALUES (?, ?, ?)`, classEnc, id, source); err != nil {
			t.Fatal(err)
		}
	}
	f.qe.ReloadQuests()
	book := func() []database.CharSpellEntry {
		t.Helper()
		b, err := f.spells.GetCharacterSpells(f.p.CharServerID)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	policy := func(tier int) pathBookPolicy { return f.qe.pathBookChoices(f.p, tier) }
	if !policy(60).names["cold front"] || !policy(60).names["power burn"] {
		t.Fatalf("the rig's epic names: %v", policy(60).names)
	}
	f.know(plain, 2, -1)
	if policy(60).hasOtherAbility(60, "power burn", book()) {
		t.Error("the level's own Cold Front refused the epic's Power Burn")
	}
	f.know(storm, 3, -1)
	if !policy(60).hasOtherAbility(60, "power burn", book()) {
		t.Error("the epic's own Cold Front let a second epic ability in")
	}
	f.know(spPowerJet, 4, -1)
	if !policy(30).hasOtherAbility(30, "expansive mind", book()) {
		t.Error("a level 30 path ability let a second one in")
	}
}
