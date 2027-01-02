package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// A quest's new spell goes onto the first free slot of the two bars every
// client shows, and into the book alone when each of the ten has one (jib,
// Slagbreath tickets 9053 and 9054).
func TestAQuestSpellGoesOntoTheBar(t *testing.T) {
	for _, c := range []struct {
		name  string
		taken []int // bar slots that have a spell
		on    int
		where int
	}{
		{"an empty bar", nil, 1, 0},
		{"the first free slot", []int{0, 1, 3}, 1, 2},
		{"the two bars full", []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, 0, -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newQuestFixture(t)
			f.tw.p.HP = 100
			f.exec(`UPDATE quests SET enabled = 0 WHERE questid = 10010`)
			pattern := func(id int) {
				f.exec(fmt.Sprintf(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
					VALUES (%d, 1, 0, 0, 16880, 2, 21, 1, 2, 1, 3, -1, 'Spell %d', '')`, id, id))
			}
			pattern(650)
			for i, slot := range c.taken {
				pattern(660 + i)
				f.exec(fmt.Sprintf(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) VALUES (%d, %d, %d, 1, %d, 0, -1)`,
					f.sid, 660+i, i, slot))
			}
			brin := f.tw.add(1, &entity.NPC{ServerID: 731, Name: "Brin", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
			f.exec(`INSERT INTO quests (questid, name, enabled, giver, offer) VALUES (70, 'Proving', 1, 'Brin', 'Prove yourself.')`)
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, spells)
				VALUES (70, 1, 'talk', 'Kellina', 'See Kellina.', '650')`)
			if err := f.qe.Reload(); err != nil {
				t.Fatal(err)
			}
			kellina := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
			f.tw.talk(brin)
			f.msgs()
			f.tw.talk(kellina)
			f.want(f.msgs(), "box:You have learned Spell 650.")
			var on, where int
			if err := f.db.QueryRow(`SELECT onHotBar, whereonBar FROM spells WHERE serverid = ? AND spellid = 650`, f.sid).Scan(&on, &where); err != nil {
				t.Fatal(err)
			}
			if on != c.on || where != c.where {
				t.Errorf("on the bar %d at %d, want %d at %d", on, where, c.on, c.where)
			}
		})
	}
}
