package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// A master class's ability takes no class share of the balance (the master
// class audit, 2026-12-16: a 2009 film shows a level 60 Slayer's Infernal Bond
// landing its plain figures, where the shadow knight's dealt_pct 130 made it
// 30% more here): a spell a master class gets by its classspells row or by a
// master class's rank lands the con's share alone, a hit and a tick alike;
// a class spell keeps its class's share.
func TestAMasterClassAbilityTakesNoClassShare(t *testing.T) {
	const (
		classSpell = 501    // an ordinary class spell
		byRow      = 701248 // a master class's by its classspells row
		byRank     = 901849 // a racial master class's, its row plain "eqoa-data", by its rank
	)
	b := SeedBalance().WithClassLevels([]database.BalanceClassLevel{{Class: 3, Level: 41, MeleeTakenPct: 100, DealtPct: 130}})
	hit := func(fi *dmgIn) int {
		c := newCaster(t)
		c.w.balance = b
		c.w.spellRanks = map[int]database.SpellRank{byRow: {Master: true, Level: 60}}
		c.w.cms = &cmCatalog{byID: map[int]*CMRank{}}
		c.w.cms.note(&CMRank{ID: 77, Category: CMCategoryMaster, Adds: []CMAbility{{SpellID: byRank}}})
		c.w.cms.note(&CMRank{ID: 78, Category: 1, Adds: []CMAbility{{SpellID: classSpell}}}) // a class mastery's
		c.p.Class, c.p.Level = 3, 60
		npc := &NPC{ServerID: 2003, Name: "a test orc", Level: 60, HP: 50000, MaxHP: 50000, X: 101, Y: 10, Z: 100}
		c.w.NPCs[npc.ServerID] = npc
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		c.w.spellHitHateLocked(c.p, c.sess, npc, 1000, 0, numberSpell, fi)
		return 50000 - npc.HP
	}
	for _, tc := range []struct {
		name string
		fi   *dmgIn
		want int
	}{
		{"a class spell", &dmgIn{spell: &CastSpell{SpellID: classSpell}}, 1300},
		{"no spell named (a proc)", nil, 1300},
		{"a master class's by its row", &dmgIn{spell: &CastSpell{SpellID: byRow}}, 1000},
		{"its tick", &dmgIn{spellID: byRow}, 1000},
		{"a master class's by its rank", &dmgIn{spell: &CastSpell{SpellID: byRank}}, 1000},
	} {
		if got := hit(tc.fi); got != tc.want {
			t.Errorf("%s: 1000 landed %d, want %d", tc.name, got, tc.want)
		}
	}
}
