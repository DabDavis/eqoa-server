package database

import (
	"fmt"
	"time"
)

// guildfinder.go: the guild list players browse and apply to (petition 7153).
// A guild's recruiting message and whether it takes applications
// (guild_recruit), and the applications waiting on its officers
// (guild_applications). A guild with no row takes applications and says
// nothing.

// GuildRecruit is what a guild says on the guild list.
type GuildRecruit struct {
	Message string
	Closed  bool // takes no applications and is off the list
}

// GuildApplication is one character's waiting application, with what the
// officers are shown of it.
type GuildApplication struct {
	GuildID            uint32
	PlayerID           uint32
	Name               string
	Class, Race, Level int
	At                 time.Time
}

// GuildRecruits is every guild's recruiting row, by guild id.
func (db *SQLiteDB) GuildRecruits() (map[uint32]GuildRecruit, error) {
	rows, err := db.Query(`SELECT guild_id, message, closed FROM guild_recruit`)
	if err != nil {
		return nil, fmt.Errorf("guild recruiting: %w", err)
	}
	defer rows.Close()
	out := map[uint32]GuildRecruit{}
	for rows.Next() {
		var id uint32
		var r GuildRecruit
		if err := rows.Scan(&id, &r.Message, &r.Closed); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// SetGuildRecruit writes guild id's recruiting row.
func (db *SQLiteDB) SetGuildRecruit(id uint32, r GuildRecruit) error {
	_, err := db.Exec(`INSERT INTO guild_recruit (guild_id, message, closed) VALUES (?, ?, ?)
		ON CONFLICT(guild_id) DO UPDATE SET message = excluded.message, closed = excluded.closed`, id, r.Message, r.Closed)
	return err
}

// AddGuildApplication keeps character player's application to guild id; it
// reports false when one is already waiting.
func (db *SQLiteDB) AddGuildApplication(id, player uint32) (bool, error) {
	res, err := db.Exec(`INSERT OR IGNORE INTO guild_applications (guild_id, player_id) VALUES (?, ?)`, id, player)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// GuildApplications is guild id's waiting applications, oldest first; those of
// characters that no longer exist are left out.
func (db *SQLiteDB) GuildApplications(id uint32) ([]GuildApplication, error) {
	return db.guildApplications(`a.guild_id = ?`, id)
}

// CharacterApplications is character player's waiting applications, oldest
// first.
func (db *SQLiteDB) CharacterApplications(player uint32) ([]GuildApplication, error) {
	return db.guildApplications(`a.player_id = ?`, player)
}

func (db *SQLiteDB) guildApplications(where string, arg uint32) ([]GuildApplication, error) {
	rows, err := db.Query(`SELECT a.guild_id, a.player_id, c.charName, c.tclass, c.race, c.level, a.applied_at
		FROM guild_applications a JOIN characters c ON c.serverid = a.player_id
		WHERE `+where+` ORDER BY a.applied_at, a.player_id`, arg)
	if err != nil {
		return nil, fmt.Errorf("guild applications: %w", err)
	}
	defer rows.Close()
	var out []GuildApplication
	for rows.Next() {
		var a GuildApplication
		if err := rows.Scan(&a.GuildID, &a.PlayerID, &a.Name, &a.Class, &a.Race, &a.Level, &a.At); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GuildApplicationCounts is how many applications wait on each guild.
func (db *SQLiteDB) GuildApplicationCounts() (map[uint32]int, error) {
	rows, err := db.Query(`SELECT a.guild_id, COUNT(*) FROM guild_applications a
		JOIN characters c ON c.serverid = a.player_id GROUP BY a.guild_id`)
	if err != nil {
		return nil, fmt.Errorf("guild application counts: %w", err)
	}
	defer rows.Close()
	out := map[uint32]int{}
	for rows.Next() {
		var id uint32
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// RemoveGuildApplication takes player's application to guild id away,
// reporting whether there was one.
func (db *SQLiteDB) RemoveGuildApplication(id, player uint32) (bool, error) {
	res, err := db.Exec(`DELETE FROM guild_applications WHERE guild_id = ? AND player_id = ?`, id, player)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RemoveCharacterApplications takes every application of player away (it
// joined a guild, or was deleted).
func (db *SQLiteDB) RemoveCharacterApplications(player uint32) error {
	_, err := db.Exec(`DELETE FROM guild_applications WHERE player_id = ?`, player)
	return err
}
