package database

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Raid stages: a shard's raids opened one at a time (the players' vote for a
// staggered launch; a GM, 2026-12-19: "Staggered, then intervals determined
// by community"). A closed stage's creatures are hidden (npchidden.go), and
// its quests and triggers are off. Their rows, and every tuning of them, stay
// as they are, and opening it puts back exactly what closing it took: what was
// hidden or off before stays so. Nothing opens by itself. A shard that never
// closes one is as it was.
//
// The order and what belongs to a stage are RaidStages'. A creature an
// ordinary quest or an ordinary hunt also needs is in none, though a raid's
// quest names it too. An ordinary quest that needs a stage's place, creatures
// or items is that stage's as well (a GM, 2026-12-21: "if the quests depend
// on a raid zone, they should be shut off as well and bundled in with the zone
// they need"), and one that needs several stays off until all are open.
// Vanilla launch's audit of it: every step, place, item, giver, trigger and
// earlier quest of every quest, against what holds it.

// RaidStage is what opens together.
type RaidStage struct {
	Name  string // the stage as an op names it
	Label string
	// Areas and Creatures are its npcs rows: every one in an area, and every
	// one of a name (a name may end in % for any ending) in worlds 0 to 3, or
	// for Anywhere in every world: a boss whose stage opens after the area it
	// stands in, and one a GM may have placed again elsewhere.
	Areas     []RaidArea
	Creatures []string
	Anywhere  []string
	Quests    []int
	Triggers  []int
	// Following are those of Quests that go where an NPC does: the stage
	// leaves them alone while his row stands outside its Areas (the vampires'
	// Sanctuary, moved out of a closed Plateau; jibrish, 2026-12-29).
	Following []RaidFollowing
	// After are the stages the way into this one needs: it does not open
	// while one of them is closed.
	After []string
}

// RaidFollowing is quests that need an NPC of the name where he stands.
type RaidFollowing struct {
	NPC    string
	Quests []int
}

// RaidArea is a world, or the part of it between two corners.
type RaidArea struct {
	World          int
	X1, Z1, X2, Z2 float64
}

func span(from, to int) []int {
	var out []int
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

func joinInts(parts ...[]int) []int {
	var out []int
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

const farEdge = 1e6

// RaidStages are the stages in the order they opened in the live game, as far
// as that is known (Sky before Lord Nagafen is the one guess).
var RaidStages = []RaidStage{
	{Name: "isle", Label: "Isle of Dread", Areas: []RaidArea{{0, 24000, 2000, 26200, 3800}}, Creatures: []string{"Norach"}, Anywhere: []string{"Megaladon"},
		Quests: joinInts([]int{101026, 101029, 101311, 101312, 102448, 110182}, []int{101023}, span(101309, 101310)), Triggers: []int{229}},
	{Name: "sky", Label: "Plane of Sky", Areas: []RaidArea{{4, -farEdge, -farEdge, farEdge, farEdge}},
		Quests:   joinInts([]int{101120, 101121, 101122, 101123, 101129}, []int{101028, 101031, 101063, 101092}, span(101298, 101308), span(101427, 101439), span(101446, 101469), []int{102903}),
		Triggers: joinInts(span(101, 107), []int{160}, span(201, 224), []int{239, 242, 270})},
	{Name: "solusek", Label: "Solusek's Eye and Lord Nagafen", Areas: []RaidArea{{3, -farEdge, -farEdge, 5750, 5600}}, Anywhere: []string{"Lord Nagafen"},
		Quests: joinInts([]int{101028, 101031, 101325, 101326, 101442, 101443}, []int{101025, 101237}, span(101319, 101320)), Triggers: []int{259}},
	{Name: "disease", Label: "Plane of Disease", Areas: []RaidArea{{5, -farEdge, -farEdge, farEdge, 5000}},
		Anywhere: []string{"Bertoxxulous", "Noroxus", "Poxathixius", "Uzrathixius"},
		Quests:   joinInts(span(101287, 101297), []int{101137, 101470, 101510, 101511, 102458, 102459, 109808}),
		Triggers: []int{122, 225, 226, 233, 235, 243, 247, 248, 254, 255, 261}},
	{Name: "citadel", Label: "Sarek the Betrayer and the citadel", Creatures: []string{"Sarek the Betrayer", "Sarek's keeper", "Minion of Sarek", "Anvil of Sarek",
		"Archon Aereth", "Archon Vetash", "Earth Primeval%", "Fire Primeval%", "Portal to Archon %", "Portal down from %"},
		Quests: []int{110180, 101029, 101321}, Triggers: span(310, 314)},
	{Name: "trials", After: []string{"isle"}, Label: "The Trials of Cazic-Thule", Anywhere: []string{"CazicThule"}, Quests: []int{101311, 101312, 102448, 110182},
		Triggers: []int{232, 237, 240, 250, 251}},
	{Name: "unkempt", Label: "Unkempt War", Creatures: []string{"Alpha Reaper Hanz", "Night Reaper %", "Supreme Ward Boreg", "Ward of Dawn M%"}, Quests: []int{101281}},
	{Name: "drake", Label: "The Undead Drake Lord", Creatures: []string{"undead drake lord", "Magifent", "Bloodstone drake gem keeper"}, Quests: span(101259, 101263)},
	{Name: "valkanith", Label: "Lord Valkanith", Creatures: []string{"Lord Valkanith", "Tal'thex %", "Prophet of Envar"},
		Quests: []int{101269}, Triggers: []int{265, 451}},
	{Name: "epics", Label: "The level 60 epic quests", Creatures: []string{"Aktana the Flamekissed", "An Ancient Corpse", "ancient soul", "Avatar of Hate%",
		"Avatar of Love%", "Biddleby", "Boldunder", "Calidux", "Cyrcalis", "Derelict Mummy's Soul", "Elder Froglok Guk %", "Froglok Bloodletter",
		"Graal the Leviathan", "Megametamilipizon", "plagued forest drake", "plagued kobold hunter", "Quil'Eyne", "Raldarith", "Randarith",
		"ravenous bear", "red derelict mummy", "Sothimus the Brigand", "Spectre's soul", "spirit of Syndar", "Syndar %", "Synder of the Indigo",
		"Teledic", "Vylinnuza of the Tide", "wandering spectre"},
		Quests:   joinInts(span(101032, 101136), span(109800, 109807), []int{110181}),
		Triggers: []int{161, 236, 238, 345, 347, 4320, 4321, 4322, 4323, 4324, 4325}},
	{Name: "dynmath", Label: "Dynmath the Tyrant", Creatures: []string{"Dynmath the Tyrant"}, Quests: span(101257, 101258),
		Triggers: []int{315}},
	{Name: "pickclaw", Label: "Lord Pickclaw", Creatures: []string{"Lord Pickclaw"}, Quests: []int{101315, 101318, 101324, 101325, 101326, 101442, 101443, 101264}, Triggers: []int{4349, 4350}},
	{Name: "plateau", After: []string{"pickclaw"}, Label: "Zaoran Plateau", Areas: []RaidArea{{5, -farEdge, 5000, farEdge, farEdge}},
		Quests:    joinInts([]int{101327, 101441, 103746, 110161, 110162, 110163}, span(101313, 101318), span(101324, 101326), span(101394, 101397), []int{101440, 101442, 101443}, span(101471, 101509), span(109960, 109969)),
		Triggers:  []int{110, 112, 120, 121, 136, 137, 138, 139},
		Following: []RaidFollowing{{"Sanctuary coffin", span(101394, 101397)}}},
	{Name: "khal", After: []string{"plateau"}, Label: "Khal", Creatures: []string{"Khal %", "Gnadriin%", "Assassin of Khal", "Armis", "The Keeper", "Freeport Khal Portal", "Highpass Khal Portal", "Qeynos Khal Portal"},
		Quests:   joinInts(span(101278, 101280), []int{103746}, span(110161, 110163)),
		Triggers: joinInts(span(300, 309), span(4310, 4315))},
	{Name: "zek", After: []string{"plateau"}, Label: "The return of the Zeks", Creatures: []string{"Zek troop", "Zek Sergeant", "Zek Scout", "Portal of Tallon", "Portal of Zek"},
		Anywhere: []string{"Rallos Zek%", "Tallon Zek", "Tallon's Rage", "Vallon Zek"}, Quests: []int{101327, 101328, 101441},
		Triggers: joinInts([]int{111, 113, 114, 115}, span(130, 133), []int{228, 246, 262}, span(290, 292))},
}

// RaidStageSchema is table raidstages: the rows a stage's closing took, and
// one of kind "closed" that says it is.
const RaidStageSchema = `CREATE TABLE IF NOT EXISTS raidstages (
	stage  TEXT NOT NULL,
	kind   TEXT NOT NULL,
	target INTEGER NOT NULL,
	at     TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (stage, kind, target)
)`

func (db *SQLiteDB) ensureRaidStages() error {
	if _, err := db.Exec(RaidStageSchema); err != nil {
		return fmt.Errorf("raidstages: %w", err)
	}
	return nil
}

// RaidStageState is a stage as it stands.
type RaidStageState struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Open      bool   `json:"open"`
	Creatures int    `json:"creatures_held"`
	Quests    int    `json:"quests_held"`
	Triggers  int    `json:"triggers_held"`
}

// RaidStageStates is every stage in order.
func (db *SQLiteDB) RaidStageStates() ([]RaidStageState, error) {
	var out []RaidStageState
	for _, s := range RaidStages {
		st := RaidStageState{Name: s.Name, Label: s.Label}
		var closed int
		if err := db.QueryRow(`SELECT COUNT(*) FILTER (WHERE kind = 'closed'), COUNT(*) FILTER (WHERE kind = 'npc'),
			COUNT(*) FILTER (WHERE kind = 'quest'), COUNT(*) FILTER (WHERE kind = 'trigger') FROM raidstages WHERE stage = ?`, s.Name).
			Scan(&closed, &st.Creatures, &st.Quests, &st.Triggers); err != nil {
			return nil, err
		}
		st.Open = closed == 0
		out = append(out, st)
	}
	return out, nil
}

// SetRaidStage opens or closes the stage, or every one for "all", in one
// transaction. Closing a closed one again takes in rows added since. The
// caller has the running world read its rows again.
func (db *SQLiteDB) SetRaidStage(name string, open bool, by string, now time.Time) error {
	var which []RaidStage
	for _, s := range RaidStages {
		if name == s.Name || name == "all" {
			which = append(which, s)
		}
	}
	if len(which) == 0 {
		return fmt.Errorf("no raid stage %q", name)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if open && name != "all" {
		for _, before := range which[0].After {
			var closed int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM raidstages WHERE stage = ? AND kind = 'closed'`, before).Scan(&closed); err != nil {
				return err
			}
			if closed > 0 {
				return fmt.Errorf("%s needs %s, which is closed: open that first", name, before)
			}
		}
	}
	at := now.UTC().Format(time.RFC3339)
	freed := []int{} // the creatures an opening lets go
	for _, s := range which {
		if !open {
			err = closeRaidStage(tx, s, by, at, nil)
		} else {
			var npcs []int
			npcs, err = openRaidStage(tx, s)
			freed = append(freed, npcs...)
		}
		if err != nil {
			return fmt.Errorf("raid stage %s: %w", s.Name, err)
		}
	}
	if open {
		// what a stage still closed needs too stays held, now by it: looked for
		// among the creatures just let go. A look through every creature for each
		// closed stage held the database, and the running game with it, for seconds.
		for _, s := range RaidStages {
			var closed int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM raidstages WHERE stage = ? AND kind = 'closed'`, s.Name).Scan(&closed); err != nil {
				return err
			}
			if closed == 0 {
				continue
			}
			if err := closeRaidStage(tx, s, by, at, freed); err != nil {
				return fmt.Errorf("raid stage %s: %w", s.Name, err)
			}
		}
	}
	return tx.Commit()
}

func raidStageNote(s RaidStage) string { return "raid stage " + s.Name }

// closeRaidStage takes the stage's creatures, those among alone unless it is
// nil, and its quests and triggers.
func closeRaidStage(tx *sql.Tx, s RaidStage, by, at string, among []int) error {
	if _, err := tx.Exec(`INSERT OR IGNORE INTO raidstages (stage, kind, target, at) VALUES (?, 'closed', 0, ?)`, s.Name, at); err != nil {
		return err
	}
	var conds []string
	var args []any
	for _, a := range s.Areas {
		conds = append(conds, `(COALESCE(world, 0) = ? AND x_coord >= ? AND x_coord < ? AND z_coord >= ? AND z_coord < ?)`)
		args = append(args, a.World, a.X1, a.X2, a.Z1, a.Z2)
	}
	for _, c := range s.Creatures {
		conds = append(conds, `(COALESCE(world, 0) < 4 AND npc_name LIKE ?)`)
		args = append(args, c)
	}
	for _, c := range s.Anywhere {
		conds = append(conds, `npc_name LIKE ?`)
		args = append(args, c)
	}
	if len(conds) > 0 {
		const free = ` AND NOT EXISTS (SELECT 1 FROM npchidden h WHERE h.npc_row = npcs.id)`
		where := `(` + strings.Join(conds, ` OR `) + `)` + free
		if among != nil {
			ids, err := json.Marshal(among)
			if err != nil {
				return err
			}
			where += ` AND id IN (SELECT value FROM json_each(?))`
			args = append(args, string(ids))
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO raidstages (stage, kind, target, at) SELECT ?, 'npc', id, ? FROM npcs WHERE `+where,
			append([]any{s.Name, at}, args...)...); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO npchidden (npc_row, by, at, note) SELECT id, ?, ?, ? FROM npcs WHERE `+where,
			append([]any{by, at, raidStageNote(s)}, args...)...); err != nil {
			return err
		}
	}
	gone, err := s.questsGone(tx)
	if err != nil {
		return err
	}
	for _, k := range []struct {
		kind, table, id string
		ids             []int
	}{{"quest", "quests", "questid", s.Quests}, {"trigger", "gmtriggers", "slot", s.Triggers}} {
		for _, id := range k.ids {
			if k.kind == "quest" && gone[id] {
				continue
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO raidstages (stage, kind, target, at)
				SELECT ?, ?, `+k.id+`, ? FROM `+k.table+` WHERE `+k.id+` = ? AND enabled <> 0`, s.Name, k.kind, at, id); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE `+k.table+` SET enabled = 0 WHERE `+k.id+` = ? AND enabled <> 0`, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// questsGone is the stage's quests that followed their NPC out of its areas.
func (s RaidStage) questsGone(tx *sql.Tx) (map[int]bool, error) {
	gone := map[int]bool{}
	for _, f := range s.Following {
		rows, err := tx.Query(`SELECT COALESCE(world, 0), x_coord, z_coord FROM npcs WHERE npc_name = ? COLLATE NOCASE`, f.NPC)
		if err != nil {
			return nil, err
		}
		stands, within := false, false
		for rows.Next() {
			var world int
			var x, z float64
			if err := rows.Scan(&world, &x, &z); err != nil {
				rows.Close()
				return nil, err
			}
			stands = true
			for _, a := range s.Areas {
				within = within || a.holds(world, x, z)
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		if stands && !within {
			for _, id := range f.Quests {
				gone[id] = true
			}
		}
	}
	return gone, nil
}

// ClosedRaidAreas is the areas of the stages closed now.
func (s *NPCStore) ClosedRaidAreas() (ClosedAreas, error) {
	st, err := s.db.RaidStageStates()
	if err != nil {
		return nil, err
	}
	var out ClosedAreas
	for i, r := range RaidStages {
		if !st[i].Open {
			out = append(out, r.Areas...)
		}
	}
	return out, nil
}

// ClosedAreas are places no trip should end in.
type ClosedAreas []RaidArea

// Holds reports whether a place is in one of them.
func (c ClosedAreas) Holds(world int, x, z float64) bool {
	for _, a := range c {
		if a.holds(world, x, z) {
			return true
		}
	}
	return false
}

// openRaidStage puts back what the stage's closing took, and returns the
// creatures it held.
func openRaidStage(tx *sql.Tx, s RaidStage) ([]int, error) {
	var npcs []int
	rows, err := tx.Query(`SELECT target FROM raidstages WHERE stage = ? AND kind = 'npc'`, s.Name)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		npcs = append(npcs, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, q := range []string{
		`DELETE FROM npchidden WHERE note = '` + raidStageNote(s) + `' AND npc_row IN (SELECT target FROM raidstages WHERE stage = ? AND kind = 'npc')`,
		`UPDATE quests SET enabled = 1 WHERE questid IN (SELECT target FROM raidstages WHERE stage = ? AND kind = 'quest')`,
		`UPDATE gmtriggers SET enabled = 1 WHERE slot IN (SELECT target FROM raidstages WHERE stage = ? AND kind = 'trigger')`,
		`DELETE FROM raidstages WHERE stage = ?`,
	} {
		if _, err := tx.Exec(q, s.Name); err != nil {
			return nil, err
		}
	}
	return npcs, nil
}
