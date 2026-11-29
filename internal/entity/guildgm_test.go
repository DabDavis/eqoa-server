package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// #makeguild on a guild of several masters (petition 2976 lets a master make another): an offline member
// becomes the one master, every other master an Elder, kept in the guild; the row kept names it the leader.
// The control: an empty name is refused and nothing written.
func TestGMMakeGuildLeaderSetsEveryOtherMasterDown(t *testing.T) {
	w := NewWorld()
	store := &guildStoreLog{}
	w.LoadGuilds([]database.GuildRow{
		{ID: 7, Name: "Four Horsemen", Leader: 10, Members: []database.GuildMemberRow{
			{ID: 10, Rank: GuildRankLeader, Name: "A"}, {ID: 11, Rank: GuildRankLeader, Name: "B"},
			{ID: 12, Rank: 1, Name: "C"}, {ID: 13, Rank: 0, Name: "D"}}},
	})
	w.SetGuildStore(store)
	if _, err := w.GMMakeGuildLeader("  ", GuildMember{ID: 13}); err != ErrGuildName || len(store.saved) != 0 {
		t.Fatalf("an empty name: %v, %d written", err, len(store.saved))
	}
	res, err := w.GMMakeGuildLeader("four horsemen", GuildMember{ID: 13, Name: "D", Level: 30})
	if err != nil || res.Created || res.WasRank != 0 || res.Old != nil {
		t.Fatalf("%+v %v", res, err)
	}
	if len(res.Demoted) != 2 || res.Demoted[0].ID != 10 || res.Demoted[1].ID != 11 || res.Demoted[0].Rank != GuildRankElder {
		t.Fatalf("demoted %+v", res.Demoted)
	}
	g := w.GuildByID(7)
	if len(g.Members) != 4 || g.Members[13].Rank != GuildRankLeader || g.Members[12].Rank != 1 {
		t.Fatalf("members %+v", g.Members)
	}
	if n := len(store.saved); n != 1 || store.saved[0].Leader != 13 {
		t.Fatalf("kept %+v", store.saved)
	}
}
