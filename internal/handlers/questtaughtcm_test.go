package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A quest does not teach a spell again that a mastery rank the player owns
// replaced (The Enraged Wolf put Pain Touch back beside Infernal Hatred 1's
// Pain Touch +), and a rank whose takes are kept gives it back at its removal.
// The controls: a spell no rank replaced, a player without the rank, and a
// wizard's familiar are taught as before.
func TestAQuestDoesNotTeachASpellARankReplaced(t *testing.T) {
	for _, c := range []struct {
		name           string
		spell          string
		owned, tracked bool
		removes        int
		taught         bool
	}{
		{"replaced", "Test Touch", true, true, 650, false},
		{"replaced, bought before takes were kept", "Test Touch", true, false, 650, false},
		{"the rank not owned", "Test Touch", false, false, 650, true},
		{"the rank replaces another", "Test Touch", true, true, 652, true},
		{"a familiar", "Test Familiar", true, true, 650, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newQuestFixture(t)
			f.tw.p.HP = 100
			f.exec(`UPDATE quests SET enabled = 0 WHERE questid = 10010`)
			for id, name := range map[int]string{650: c.spell, 651: c.spell + " +", 652: "Test Other"} {
				f.exec(fmt.Sprintf(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
					VALUES (%d, 3, 0, 0, 16880, 2, 21, 1, 2, 1, 3, -1, '%s', '')`, id, name))
			}
			f.exec(fmt.Sprintf(`INSERT INTO cmcatalog (id, classes, mastery, rank, name, adds, add_spells, removes, remove_spells)
				VALUES (9001, 32767, 'Test Hatred', 1, 'Test Hatred 1', '%s +@3', '651', '%s@3', '%d')`, c.spell, c.spell, c.removes))
			store := database.NewSQLiteCharacterStore(f.db)
			if c.owned {
				f.exec(fmt.Sprintf(`INSERT INTO charcms (serverid, cmid) VALUES (%d, 9001)`, f.sid))
				if err := f.qe.spells.AddSpell(f.sid, 651, 0); err != nil {
					t.Fatal(err)
				}
			}
			if c.tracked {
				if err := store.NoteCMTaken(f.sid, 9001, nil); err != nil {
					t.Fatal(err)
				}
			}
			brin := f.tw.add(1, &entity.NPC{ServerID: 731, Name: "Brin", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
			f.exec(`INSERT INTO quests (questid, name, enabled, giver, offer) VALUES (70, 'Proving', 1, 'Brin', 'Prove yourself.')`)
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, rewardtunar, byclass)
				VALUES (70, 1, 'talk', 'Kellina', 'See Kellina.', 5, '{"10": {"spells": "650"}}')`)
			if err := f.qe.Reload(); err != nil {
				t.Fatal(err)
			}
			kellina := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
			f.tw.p.Class = 10
			f.tw.talk(brin)
			f.msgs()
			f.tw.talk(kellina)
			m := f.msgs()
			f.want(m, "box:You have received 5 tunar.") // the rest of the reward either way
			if c.taught {
				f.want(m, "box:You have learned "+c.spell+".")
			} else {
				f.not(m, "box:You have learned "+c.spell+".")
			}
			var n int
			f.db.QueryRow(`SELECT COUNT(*) FROM spells WHERE serverid = ? AND spellid = 650`, f.sid).Scan(&n)
			if (n == 1) != c.taught {
				t.Errorf("the spell is in the book %d times, taught %v", n, c.taught)
			}
			got, err := store.CMTaken(f.sid, []int{9001})
			if err != nil {
				t.Fatal(err)
			}
			if kept := got[9001][650]; kept != (c.tracked && !c.taught) {
				t.Errorf("kept for the rank's removal: %v", kept)
			}
			if _, tracked := got[9001]; tracked != c.tracked {
				t.Errorf("the rank tracked: %v, want %v", tracked, c.tracked)
			}
		})
	}
}
