package database

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A character's saved teams of mercenaries (handlers/mercteam.go; the owner,
// 2026-11-28: "At the mercenary board, give the player 2 save slots ... this
// saves their currently mercenary loadout ... Allow them to name it up to 6
// characters long"):
//
//   - charmercteam, a row a saved team: whose it is, its number (1 to
//     MercTeamSlots), its name ('' its number's, "Team 1") and when it was
//     saved (RFC 3339, UTC);
//   - charmercteammerc, a row a merc of it: charmerc's own columns
//     (mercColDefs) as its hire's row had them when it was saved, its slot the
//     place it stood in, its rest and hire time left empty.
//
// A team keeps no item. What a merc holds is its place's (charmercitem's
// slot): a team called (SwapMercs) changes who stands in each place and leaves
// every record where it is, once, worn or carried as its place's new merc has
// it. No record is made, copied or deleted by it.

// MercTeamSlots is how many teams a character keeps saved.
const MercTeamSlots = 2

// MercTeamNameMax is the most characters a team's name has.
const MercTeamNameMax = 6

const charMercTeamSchema = `
	CREATE TABLE IF NOT EXISTS charmercteam (
		serverid INTEGER NOT NULL,
		team     INTEGER NOT NULL,
		name     TEXT NOT NULL DEFAULT '',
		saved    TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (serverid, team)
	);
	CREATE TABLE IF NOT EXISTS charmercteammerc (
		team        INTEGER NOT NULL,` + mercColDefs + `
		PRIMARY KEY (serverid, team, slot)
	);`

// ensureMercTeams makes the saved teams' tables (ensureMercs), with any
// column a merc has had since.
func (db *SQLiteDB) ensureMercTeams() error {
	if _, err := db.Exec(charMercTeamSchema); err != nil {
		return fmt.Errorf("charmercteam: %w", err)
	}
	return db.addMercCols("charmercteammerc")
}

// MercTeam is a saved team.
type MercTeam struct {
	Team  int
	Name  string    // '' its number's (Label)
	Mercs []MercRow // by slot, no rest and no hire time
	Saved time.Time
}

// Label is the team's name, or its number's when it has none.
func (t MercTeam) Label() string {
	if t.Name != "" {
		return t.Name
	}
	return MercTeamDefaultName(t.Team)
}

// MercTeamDefaultName is what a team with no name is called.
func MercTeamDefaultName(team int) string { return fmt.Sprintf("Team %d", team) }

// MercTeams is the character's saved teams by number. One with no merc, or
// past MercTeamSlots, is not in the map, nor is a merc past MercSlots.
func (db *SQLiteDB) MercTeams(serverID uint32) (map[int]MercTeam, error) {
	rows, err := db.Query(`SELECT team, name, saved FROM charmercteam WHERE serverid = ? AND team BETWEEN 1 AND ?`, serverID, MercTeamSlots)
	if err != nil {
		return nil, err
	}
	out := map[int]MercTeam{}
	for rows.Next() {
		var t MercTeam
		var saved string
		if err := rows.Scan(&t.Team, &t.Name, &saved); err != nil {
			rows.Close()
			return nil, err
		}
		t.Saved, _ = time.Parse(time.RFC3339, saved)
		out[t.Team] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for team, t := range out {
		if t.Mercs, err = db.mercTeamRows(serverID, team); err != nil {
			return nil, err
		}
		if len(t.Mercs) == 0 {
			delete(out, team)
			continue
		}
		out[team] = t
	}
	return out, nil
}

// mercTeamRows is the team's mercs by slot.
func (db *SQLiteDB) mercTeamRows(serverID uint32, team int) ([]MercRow, error) {
	rows, err := db.Query(`SELECT `+mercCols+` FROM charmercteammerc WHERE serverid = ? AND team = ? AND slot BETWEEN 1 AND ?
		ORDER BY slot`, serverID, team, MercSlots)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MercRow
	for rows.Next() {
		r, err := scanMerc(rows)
		if err != nil {
			return nil, err
		}
		r.DeadUntil, r.Hired = time.Time{}, time.Time{}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveMercTeam keeps the mercs as the character's team, in place of those it
// kept; a name the team has stays its own.
func (db *SQLiteDB) SaveMercTeam(serverID uint32, team int, mercs []MercRow, at time.Time) error {
	if team < 1 || team > MercTeamSlots {
		return fmt.Errorf("charmercteam: team %d is none of 1..%d", team, MercTeamSlots)
	}
	if len(mercs) == 0 || len(mercs) > MercSlots {
		return fmt.Errorf("charmercteam: a team of %d", len(mercs))
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM charmercteammerc WHERE serverid = ? AND team = ?`, serverID, team); err != nil {
		return err
	}
	for _, r := range mercs {
		r.ServerID, r.DeadUntil, r.Hired = serverID, time.Time{}, time.Time{}
		if _, err := tx.Exec(`INSERT INTO charmercteammerc (team, `+mercCols+`) VALUES (?, `+mercMarks+`)`,
			append([]any{team}, mercArgs(r)...)...); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO charmercteam (serverid, team, saved) VALUES (?, ?, ?)
		ON CONFLICT (serverid, team) DO UPDATE SET saved = excluded.saved`, serverID, team, at.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}

// SetMercTeamName names the character's saved team.
func (db *SQLiteDB) SetMercTeamName(serverID uint32, team int, name string) error {
	res, err := db.Exec(`UPDATE charmercteam SET name = ? WHERE serverid = ? AND team = ?`, name, serverID, team)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("character %d has no saved team %d", serverID, team)
	}
	return nil
}

// MercItemFit is a record as its place's next merc has it: where it is worn
// (-1 carried), and what each class last did with it.
type MercItemFit struct {
	ID, Slot, EquipLoc int
	Wore               map[int]int
}

// ErrMercsChanged refuses a swap planned over hires or items that are no
// longer as they were read.
var ErrMercsChanged = errors.New("the mercenaries changed meanwhile")

// SwapMercs puts the mercs next in place of the character's hires was (as
// read: refused with ErrMercsChanged when they are not now), in one
// transaction, all or nothing:
//
//   - in a place with a merc before and after, every record stays, each worn
//     only where fits puts it, the rest carried. A carried record used up
//     since fits was planned is passed over; a record to be worn that is not
//     in its place refuses the swap;
//   - in a place with no merc before, or none after, what the records hold
//     goes to the keeping, as at a dismissal (DeleteMerc) or a hire over
//     another's (KeepMercItems);
//   - the hires' rows are next's.
//
// Only a record's place, where it is worn and its wore change: none is made,
// deleted, or its item, stack, condition or charges touched.
func (db *SQLiteDB) SwapMercs(serverID uint32, was, next []MercRow, fits []MercItemFit) error {
	if len(next) == 0 || len(next) > MercSlots {
		return fmt.Errorf("charmerc: a team of %d", len(next))
	}
	before, after := map[int]bool{}, map[int]bool{}
	for _, r := range was {
		before[r.Slot] = true
	}
	for _, r := range next {
		if r.ServerID != serverID || r.Slot < 1 || r.Slot > MercSlots || after[r.Slot] {
			return fmt.Errorf("charmerc: character %d's place %d is no place of %d's team, or taken", r.ServerID, r.Slot, serverID)
		}
		after[r.Slot] = true
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if same, err := mercsAre(tx, serverID, was); err != nil {
		return err
	} else if !same {
		return ErrMercsChanged
	}
	for slot := 1; slot <= MercSlots; slot++ {
		to := slot
		if !before[slot] || !after[slot] {
			to = MercKeeping
		}
		if _, err := tx.Exec(`UPDATE charmercitem SET slot = ?, equiploc = -1 WHERE serverid = ? AND slot = ?`, to, serverID, slot); err != nil {
			return err
		}
	}
	for _, f := range fits {
		if !before[f.Slot] || !after[f.Slot] {
			return fmt.Errorf("merc record %d's place %d is not kept", f.ID, f.Slot)
		}
		res, err := tx.Exec(`UPDATE charmercitem SET equiploc = ?, wore = ? WHERE id = ? AND serverid = ? AND slot = ?`,
			f.EquipLoc, formatMercWore(f.Wore), f.ID, serverID, f.Slot)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 && f.EquipLoc >= 0 {
			return ErrMercsChanged
		}
	}
	if _, err := tx.Exec(`DELETE FROM charmerc WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	for _, r := range next {
		if _, err := tx.Exec(`INSERT INTO charmerc (`+mercCols+`) VALUES (`+mercMarks+`)`, mercArgs(r)...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// mercsAre reports the character's hires the rows was, by their places,
// classes and names.
func mercsAre(tx *sql.Tx, serverID uint32, was []MercRow) (bool, error) {
	rows, err := tx.Query(`SELECT slot, class, name FROM charmerc WHERE serverid = ?`, serverID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	type hire struct {
		slot, class int
		name        string
	}
	now := map[hire]bool{}
	for rows.Next() {
		var h hire
		if err := rows.Scan(&h.slot, &h.class, &h.name); err != nil {
			return false, err
		}
		now[h] = true
	}
	if err := rows.Err(); err != nil || len(now) != len(was) {
		return false, err
	}
	for _, r := range was {
		if !now[hire{r.Slot, r.Class, r.Name}] {
			return false, nil
		}
	}
	return true, nil
}

// parseMercWore reads charmercitem.wore, an entry that is no "class:equiploc"
// passed over.
func parseMercWore(s string) map[int]int {
	out := map[int]int{}
	for _, f := range strings.Split(s, ",") {
		class, loc, ok := strings.Cut(f, ":")
		c, e1 := strconv.Atoi(strings.TrimSpace(class))
		l, e2 := strconv.Atoi(strings.TrimSpace(loc))
		if ok && e1 == nil && e2 == nil {
			out[c] = max(l, -1)
		}
	}
	return out
}

// formatMercWore writes charmercitem.wore, by class.
func formatMercWore(wore map[int]int) string {
	parts := make([]string, 0, len(wore))
	for _, c := range sortedKeys(wore) {
		parts = append(parts, fmt.Sprintf("%d:%d", c, wore[c]))
	}
	return strings.Join(parts, ",")
}

func sortedKeys(m map[int]int) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}
