package main

import "strings"

// tables.go — which tables hold a Live character's play (cleared) and which
// are the world, the accounts and the history (kept), for the fresh start of
// the Live shard on the new server (the owner, 2026-12-21: "for live we will
// have only the char names from the old server everything else is like
// starting fresh", then "level 1 chars with same names, only player data
// resets"). Every table a column of which names a character, a player or an
// account (playerColumn) must be in one list or the other: a table added
// since, in neither, stops the reset until it is placed (unplaced).

// rebuilt are the tables the reset empties and fills again: each character
// anew (CreateNew, as the game's 0x002B makes one) and the look it chose
// (charlook, re-keyed to its new row).
var rebuilt = []string{"characters", "charlook"}

// cleared are the tables of a character's (or an account's) play: emptied.
var cleared = []string{
	// the account's own play: its shared bank, its holders, its rank and its own spells
	"accountbank", "accountbank_holders", "accountheirloom", "spellowners",
	// what was earned while away, duels, auctions and their notices, who was over a boxing rule
	"afkxp", "arena_duel_results", "boxlog", "duel_stakes", "auction_lots", "auction_bids", "auction_shares", "auction_notices",
	// the character's state, progress and belongings
	"charanon", "charaura", "charbestiary", "charbind", "charbonustp", "charbuddy", "charbuffs", "charbuyback", "charcms",
	"charcoaches", "charcraftskills", "chardiscoveries", "chardyes", "charfactions", "chargmnoaggro", "chargroupinvites",
	"charhiddenlooks", "charhidegmtag", "charhidemercs", "charhomeguests", "charhomes", "charhomestay", "charignore",
	"charinfection", "charinfection_migration", "charintro", "charinventory", "charlfgclosed", "charlockouts", "charlogout",
	"charlootlockout", "charmarks", "charmarks_log", "charmastery", "charmerc", "charmercitem", "charmercloot",
	"charmercsets", "charmercstock", "charmercteam", "charmercteammerc", "charplayed", "charplaytime", "charprefarm",
	"charquestpointers", "charquestresume", "charquests", "charquesttrials", "charrecipes", "charrecord",
	"charrelive", "charresets", "charrez", "charsafemode", "charvampire", "charvitals", "charwelcome", "charzoneclosed",
	"charslots", "cmtaken", "gearsets", "hotkeys", "quickslots", "weaponhotbar", "spells", "spells_were_removed",
	"potioncooldowns", "rehabtemplates", "seasongifts", "seasonplay", "icetomb_relic", "itemowner",
	// item copies' own state (every copy goes with the inventories)
	"norentclock", "instanceaura",
	// pets' names and dyes, guilds (and their list's entries and applications), mail, shops' purchases
	"petdyes", "petnames", "guilds", "guild_members", "guild_recruit", "guild_applications", "mail_grams", "mail_attachments",
	"heroes_purchases", "tokenshop_purchases",
	// what each character landed on the snowball boss (database/snowboss.go)
	"snowbosshits",
	// whom each character shared the New Year's party with (database/newyearpops.go)
	"newyearpops",
	// the chips of who sits at a poker table (database/pokertables.go)
	"pokerseats",
	// the dice table's pot (internal/handlers/dice.go): the stakes lost to it, and who won it last
	"dicepots",
	// the bets left on the craps tables (internal/handlers/craps.go)
	"crapsrounds", "crapsbanks",
	// the games of chess played, and the players' ratings (internal/handlers/chess.go)
	"chessgames", "chessratings",
	// deleted Hardcore characters still on the memorial (database/hcmemorial.go)
	"hcmemorial",
	// the economy's counts of the old characters' money
	"tunar_ledger", "tunar_ledger_chars", "tunar_wealth",
}

// spared are the rows of a cleared table that are the world's: the house's
// standing auction lots (database/auction_perpetual.go), no character's.
var spared = map[string]string{"auction_lots": "perpetual = 1"}

// kept are the tables that name a character, player or account but are the
// accounts, the GMs' tools or the record of what happened: left as they are.
// Petitions, transfers and camp reports stay as support history (their
// serverids are the old characters': livereset_map says which new one each
// became).
var kept = []string{
	"account_settings", "account_terms_acceptances", "account_terms_renewals", "accountinfo",
	"email_tokens", "login_tokens", "login_tokens_used", "loginfails", "loginunlocks", "pwresets", "chatmutes", "suspensions", "memoryboard", "wikicodes",
	"petitions", "petitionadopted", "chartransfers", "campfix_reports", "chatfilterhits", "petnamelog",
	"testersuggestions", "mapmark_suggestions", "spellfx_suggestions",
	"autoexempt", "boxexempt", "gmcamps", "gmmarks", "gmportals", "subgm_moves", "workboard", "workboard_overview",
	"og_char_migration", "og_char_migrated",
	// world tables a column of which only looks like a player's
	"balancelevel", "itemeffect", "npccharm", "npcpets", "npctours", "gmboard", "gmboard_read",
	"formula_mode_inbox", "formula_setting", "charactermodel", "livereset_map",
}

// keptPrefixes and keptSuffixes are history: logs, backups and one-off grants'
// records, each a record of what happened, kept as it is.
var (
	keptPrefixes = []string{"gm_", "bak_", "asc_spell_retired_", "sqlite_"}
	keptSuffixes = []string{"_log", "_log_seq", "_seq", "_meta"}
	keptContains = []string{"_give", "_bak", "_log_"}
)

// playerColumn reports whether a column names a character, a player or an
// account: such a table must be placed.
func playerColumn(col string) bool {
	c := strings.ToLower(col)
	switch c {
	case "serverid", "charid", "charname", "char_name", "accountid", "account_id", "player_id", "owner",
		"owner_id", "seller", "bidder", "holder", "leader_id", "winner", "loser", "characters":
		return true
	}
	return false
}

// place is a table's place: "rebuilt", "cleared", "kept", or "" when it names
// a player and is in no list (it stops the reset), or "world" when it names none.
func place(table string, cols []string) string {
	for _, t := range rebuilt {
		if t == table {
			return "rebuilt"
		}
	}
	for _, t := range cleared {
		if t == table {
			return "cleared"
		}
	}
	for _, t := range kept {
		if t == table {
			return "kept"
		}
	}
	for _, p := range keptPrefixes {
		if strings.HasPrefix(table, p) {
			return "kept"
		}
	}
	for _, s := range keptSuffixes {
		if strings.HasSuffix(table, s) {
			return "kept"
		}
	}
	for _, s := range keptContains {
		if strings.Contains(table, s) {
			return "kept"
		}
	}
	for _, c := range cols {
		if playerColumn(c) {
			return ""
		}
	}
	if strings.HasPrefix(table, "char") {
		return "" // a character's table by its name, whatever its columns
	}
	return "world"
}
