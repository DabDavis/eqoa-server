package database

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// npcdialog: what an NPC says when it is talked to and nothing else answers
// (no quest, shop, route, bind or sign post's words): the user, 2026-10-29,
// "add dialog to all town NPCs and Guards throughout Norrath, but not
// wildlife of course", "we can improvise our own in eqoa flavor if needed",
// "feel free to vary dialog to make the world interesting". No record of the
// live game's lines for them exists here, and the reference server "guessed on theres":
// these are ours (tools/seed_town_dialog.py writes them, source "ours"), a
// GM's to change in the panel. entity/dialog.go chooses who speaks and which
// line.
//
// A row is one line and who says it to whom; an empty selector is any:
//   - town: the speaker's town, as its faction names it ("Freeport",
//     "Klick`Anon"; entity.DialogTown);
//   - role: guard, trader, priest, scholar, worker, noble or citizen, by the
//     speaker's name (entity.NPCRole);
//   - name: one NPC, by name;
//   - mood: "" (neutral, friendly or warm), else a comma list of neutral,
//     friendly, warm, wary and hostile, the listener's standing with the
//     speaker's faction (entity.DialogMood);
//   - race: the listener's race, -1 any;
//   - sex: the speaker's, "male" or "female" by its body (charactermodel),
//     "" any: a line of a husband or a wife is said by the one it fits (the
//     user, 2026-10-29: "most of the city folk are men so would be nice if we
//     had Male/Female lines");
//   - speaker_race: the speaker's race by its body (charactermodel), -1 any:
//     a race's own voice, so a guest talks as its people do (the user,
//     2026-11-01: "Bouncer Frada has Dark Elf dialogue, he is a guest only
//     there, should still talk like Ogre", "look throughout whole database
//     for the races to have their own dialogue");
//   - away: 1 for a race's line said only away from its own towns (a guest
//     homesick, or of the town it is in: "%t");
//   - use: what the line is for: "" a talk's, "ambient" said aloud unprompted
//     to the players near (entity/ambient.go), "shop" the greeting atop the
//     speaker's merchant window (handlers/merchant.go); a GM's ask of
//     2026-11-11, live footage's lines; "mortal" all the NPC of that name
//     says to a player who is no vampire, "nofood" the refusal of the merchant
//     of that name to sell a vampire food or drink (both handlers/mortalsnub.go);
//   - class: the listener's class, -1 any;
//   - not_race: a listener of this race never hears it, -1 none (the user,
//     2026-11-17: Qeynos's welcome to the monks of other races than the
//     humans, "flavor text towards the other races monks in a welcoming
//     manner": class 4, not_race 0; tools/monk_start.py);
//   - weight: how often against the other lines that fit.
//
// In a line, %p is the listener's name, %r its race, %c its class, %b
// "brother" or "sister" by its sex, %t the town and %n the speaker's name.
const npcDialogSchema = `
CREATE TABLE IF NOT EXISTS npcdialog (
	id     INTEGER PRIMARY KEY AUTOINCREMENT,
	town   TEXT NOT NULL DEFAULT '',
	role   TEXT NOT NULL DEFAULT '',
	name   TEXT NOT NULL DEFAULT '',
	mood   TEXT NOT NULL DEFAULT '',
	race   INTEGER NOT NULL DEFAULT -1,
	sex    TEXT NOT NULL DEFAULT '',
	line   TEXT NOT NULL,
	weight INTEGER NOT NULL DEFAULT 1,
	source TEXT NOT NULL DEFAULT 'gm',
	speaker_race INTEGER NOT NULL DEFAULT -1,
	away   INTEGER NOT NULL DEFAULT 0,
	class  INTEGER NOT NULL DEFAULT -1,
	not_race INTEGER NOT NULL DEFAULT -1,
	use    TEXT NOT NULL DEFAULT ''
);`

func (db *SQLiteDB) ensureNPCDialog() error {
	if _, err := db.Exec(npcDialogSchema); err != nil {
		return fmt.Errorf("npcdialog: %w", err)
	}
	// columns an older table lacks
	for _, c := range []struct{ name, def string }{
		{"sex", "TEXT NOT NULL DEFAULT ''"},
		{"speaker_race", "INTEGER NOT NULL DEFAULT -1"},
		{"away", "INTEGER NOT NULL DEFAULT 0"},
		{"class", "INTEGER NOT NULL DEFAULT -1"},
		{"not_race", "INTEGER NOT NULL DEFAULT -1"},
		{"use", "TEXT NOT NULL DEFAULT ''"},
	} {
		has, err := hasColumn(db.DB, "npcdialog", c.name)
		if err != nil {
			return fmt.Errorf("npcdialog: %w", err)
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE npcdialog ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
				return fmt.Errorf("npcdialog: %w", err)
			}
		}
	}
	return nil
}

// NPCDialogLine is one row of npcdialog.
type NPCDialogLine struct {
	ID                     int
	Town, Role, Name, Mood string
	Race                   int
	Sex                    string // "male", "female" or "" (any)
	Line                   string
	Weight                 int
	Voiced                 bool   // a race's own voice: said only by a speaker of SpeakerRace (speaker_race >= 0)
	SpeakerRace            int    // that race, by the speaker's body (speaker_race; -1 any)
	Away                   bool   // a race's line said only away from its own towns (a guest's)
	ForClass               bool   // said only to a listener of Class (class >= 0)
	Class                  int    // that class (class; -1 any)
	Unheard                bool   // never said to a listener of NotRace (not_race >= 0)
	NotRace                int    // that race (not_race; -1 none)
	Use                    string // what the line is for: "" a talk's (DialogUseTalk), "ambient", "shop", "mortal" or "nofood"
}

// What a line of npcdialog is for (npcdialog.use): a talk picks only its own
// (DialogUseTalk) rows, so a line meant for two uses is two rows.
const (
	DialogUseTalk    = ""        // said when talked to and nothing else answers (entity.World.TownLine)
	DialogUseAmbient = "ambient" // said aloud, unprompted, to the players near (entity/ambient.go)
	DialogUseShop    = "shop"    // the greeting atop a merchant's window (handlers/merchant.go)
	DialogUseMortal  = "mortal"  // all its named speaker says to a player who is no vampire (handlers/mortalsnub.go)
	DialogUseNoFood  = "nofood"  // its named merchant sells a vampire no food or drink, and says so (handlers/mortalsnub.go)
)

// DialogUseValid reports whether u is one of npcdialog.use's values.
func DialogUseValid(u string) bool {
	return u == DialogUseTalk || u == DialogUseAmbient || u == DialogUseShop || u == DialogUseMortal || u == DialogUseNoFood
}

// npcDialogFor is how long a read of npcdialog is kept: a row a tool writes
// is said within it, a GM's edit at once (InvalidateNPCDialog).
const npcDialogFor = 30 * time.Second

var npcDialogCache struct {
	sync.Mutex
	lines []NPCDialogLine
	at    time.Time
	db    *SQLiteDB
}

// InvalidateNPCDialog makes the next NPCDialog read the table again.
func InvalidateNPCDialog() {
	npcDialogCache.Lock()
	npcDialogCache.at = time.Time{}
	npcDialogCache.Unlock()
}

// NPCDialog is every line of npcdialog, read at most every npcDialogFor.
// Never call it holding the World's lock or another query's rows: it may
// query (the database has one connection).
func (db *SQLiteDB) NPCDialog() ([]NPCDialogLine, error) {
	npcDialogCache.Lock()
	defer npcDialogCache.Unlock()
	if npcDialogCache.db == db && time.Since(npcDialogCache.at) < npcDialogFor {
		return npcDialogCache.lines, nil
	}
	rows, err := db.Query(`SELECT id, town, role, name, mood, race, sex, line, weight, speaker_race, away, class, not_race, use, source FROM npcdialog ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NPCDialogLine
	for rows.Next() {
		var l NPCDialogLine
		var source string
		if err := rows.Scan(&l.ID, &l.Town, &l.Role, &l.Name, &l.Mood, &l.Race, &l.Sex, &l.Line, &l.Weight, &l.SpeakerRace, &l.Away, &l.Class, &l.NotRace, &l.Use, &source); err != nil {
			return nil, err
		}
		if strings.HasPrefix(source, "christmas") && SeasonClosed("christmas") {
			continue // a locked pack's (seasons.go)
		}
		l.Voiced = l.SpeakerRace >= 0
		l.ForClass, l.Unheard = l.Class >= 0, l.NotRace >= 0
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	npcDialogCache.lines, npcDialogCache.at, npcDialogCache.db = out, time.Now(), db
	return out, nil
}
