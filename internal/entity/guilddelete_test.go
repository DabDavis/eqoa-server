package entity

import (
	"reflect"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// A deleted character leaves its guild at once (petition 6637: "can get
// multiple of the same name toons in the guild"): a master's lead passes on
// and is kept, the last member out ends the guild, and a character in no
// guild writes nothing.
func TestADeletedCharacterLeavesItsGuild(t *testing.T) {
	w := NewWorld()
	store := &guildStoreLog{}
	w.SetGuildStore(store)
	w.LoadGuilds([]database.GuildRow{{ID: 5, Name: "Zion", Members: []database.GuildMemberRow{
		{ID: 101, Rank: GuildRankLeader, Name: "Ann"}, {ID: 102, Rank: 1, Name: "Bob"}, {ID: 103, Name: "Cam"},
	}}})

	w.ForgetGuildMember(999)
	if len(store.saved) != 0 || len(store.deleted) != 0 {
		t.Fatalf("a character in no guild wrote %+v %v", store.saved, store.deleted)
	}
	w.ForgetGuildMember(101)
	want := database.GuildRow{ID: 5, Name: "Zion", Leader: 102,
		Members: []database.GuildMemberRow{{ID: 102, Rank: GuildRankLeader}, {ID: 103}}}
	if len(store.saved) != 1 || !reflect.DeepEqual(store.saved[0], want) {
		t.Fatalf("after the master was deleted: %+v, want %+v", store.saved, want)
	}
	w.ForgetGuildMember(103)
	w.ForgetGuildMember(102)
	if !reflect.DeepEqual(store.deleted, []uint32{5}) || w.GuildByID(5) != nil {
		t.Fatalf("the last member deleted: ended %v, guild %v", store.deleted, w.GuildByID(5))
	}
}
