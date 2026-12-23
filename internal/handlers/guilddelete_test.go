package handlers

import (
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Deleting a character (0x002D) takes it off its guild, in the running world
// and in the database, and the members online are told (petition 6637): here
// the guild's master is deleted while a member plays, so the member gets the
// removal, its own new record and the word that its rank changed.
func TestADeleteTakesTheCharacterOffItsGuild(t *testing.T) {
	db, err := database.NewSQLite(t.TempDir() + "/guilddel.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := database.NewSQLiteCharacterStore(db)
	mk := func(name string) *database.CharacterRecord {
		rec := &database.CharacterRecord{CharName: name, AccountID: 1, Level: 1}
		if err := store.Create(rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	stays, goes := mk("Stays"), mk("Goes")
	if err := db.SaveGuild(database.GuildRow{ID: 7, Name: "Zion", Leader: goes.ServerID, Members: []database.GuildMemberRow{
		{ID: stays.ServerID}, {ID: goes.ServerID, Rank: entity.GuildRankLeader}}}); err != nil {
		t.Fatal(err)
	}
	rows, err := db.LoadGuilds()
	if err != nil {
		t.Fatal(err)
	}
	w := entity.NewWorld()
	sm := session.NewManager()
	w.SessionManager = sm
	w.SetGuildStore(db)
	w.LoadGuilds(rows)
	h := &CharacterHandler{store: store, sessionManager: sm, gameWorld: w}

	win1 := sm.CreateSession(testAddr(1), 1, 1, 1, 2, true)
	win1.SetAccountID(1)
	p := w.CreatePlayer(win1, stays)
	win1.SetCharacterServerID(stays.ServerID)
	win1.SetInGame(true)
	win1.SetCharacterInWorld(true)
	win2 := sm.CreateSession(testAddr(3), 3, 3, 3, 2, true)
	win2.SetAccountID(1)
	win1.Queue().GetPending()

	b := make([]byte, 16)
	wr := buffer.NewWriter(b)
	wr.Write7BitEncodedInt64(int64(goes.ServerID))
	if err := h.HandleDelCharacter(win2, incoming(protocol.OpcodeDelCharacter, b[:wr.Position()])); err != nil {
		t.Fatal(err)
	}

	roster := w.GuildRoster(w.GuildByID(7))
	if len(roster) != 1 || roster[0].Name != "Stays" || roster[0].Rank != entity.GuildRankLeader || p.GuildRank != entity.GuildRankLeader {
		t.Errorf("the roster after the delete: %+v (player rank %d)", roster, p.GuildRank)
	}
	var sent [][]byte
	for _, m := range win1.Queue().GetPending() {
		sent = append(sent, append([]byte(nil), m.Data()...))
	}
	if subs := subsOf(sent); len(subs) != 3 || subs[0] != 4 || subs[1] != 3 || subs[2] != entity.GuildWordRank {
		t.Errorf("the member online was sent %v, want 4 (removed), 3 (its record), %d (rank)", subs, entity.GuildWordRank)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM guild_members`).Scan(&n); err != nil || n != 1 {
		t.Errorf("guild_members rows %d (%v), want 1", n, err)
	}
}
