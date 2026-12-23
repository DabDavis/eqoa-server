package entity

import (
	"bytes"
	"testing"
)

// A guildmate's level gained reaches the roster and the members online
// (petition 6589): the record was as old as the member's login.
func TestAGuildLevelGainedReachesTheMembers(t *testing.T) {
	w, a, b := socialPair(t)
	a.SetCharacterInWorld(true)
	b.SetCharacterInWorld(true)
	pa, pb := w.sessionPlayerLocked(a), w.sessionPlayerLocked(b)
	g, err := w.CreateGuild("Test", pa)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.JoinGuild(g, pb); err != nil {
		t.Fatal(err)
	}
	w.TickCount = 5
	w.guildAnnounceSystem() // both told their guild
	if len(sent(a)) == 0 || len(sent(b)) == 0 {
		t.Fatal("the rig: not told their guild")
	}

	pb.Level = 12
	w.TickCount = 15
	w.guildAnnounceSystem()
	want := BuildGuildMember(*g.Members[GuildMemberID(pb)], true)
	for _, s := range [][][]byte{sent(a), sent(b)} {
		if len(s) != 1 || !bytes.HasSuffix(s[0], want) {
			t.Errorf("told %x, want the record %x", s, want)
		}
	}
	for _, r := range w.GuildRoster(g) {
		if r.ID == GuildMemberID(pb) && r.Level != 12 {
			t.Errorf("the roster says %d", r.Level)
		}
	}
	w.TickCount = 25
	w.guildAnnounceSystem()
	if n := len(sent(a)) + len(sent(b)); n != 0 {
		t.Errorf("%d messages with nothing changed", n)
	}
}
