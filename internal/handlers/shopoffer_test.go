package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
)

// A shop's window asks about its quest again (Live petition 8086: a cleric closed
// Spellsmith Ulla's question unanswered, and she only sold until the next login). The
// controls: the shop opens at the next request after every question, and stays a shop
// until the time is up.
func TestAShopAsksAboutItsQuestAgain(t *testing.T) {
	f := newQuestFixture(t)
	for _, id := range []int{72, 73} {
		f.exec(`INSERT INTO quests (questid, name, enabled, giver, offer, accept, decline, declined)
			VALUES (?, 'Trolls', 1, 'Ulla', 'Trolls?', 'Yes.', 'No.', 'As you like.')`, id)
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (?, 1, 'talk', 'Nungzsh', 'See him.')`, id)
	}
	f.exec(`UPDATE quests SET enabled = 0 WHERE questid = 73`)
	f.qe.Reload()
	shop := &entity.NPC{Name: "Ulla", ServerID: 902, NPCType: 0x81}
	var said []string
	ask := func(what string, want bool) {
		t.Helper()
		got := f.qe.AtWindow(f.tw.s, f.tw.p, shop)
		said = f.msgs()
		if got != want {
			t.Fatalf("%s: asked %v, want %v (%v)", what, got, want, said)
		}
	}
	no := func() {
		f.qe.Answer(f.tw.s, f.tw.p, boxID(said), 1)
		f.msgs()
	}
	later := func(d time.Duration) {
		for _, o := range f.qe.chars[f.sid].windowOffered {
			o.at = o.at.Add(-d)
		}
	}

	ask("the first request", true)
	// closed without an answer, and nothing asked for a while: the shop first
	later(time.Hour)
	ask("after the closed question", false)
	ask("the shop open, the time up", true)
	// each one more closed: twice as long, to 32 minutes
	for _, wait := range []time.Duration{2, 4, 8, 16, 32, 32} {
		ask("after a closed question", false)
		later(wait*time.Minute - time.Second)
		ask("the time not up", false)
		later(time.Second)
		ask("the time up", true)
	}

	f.qe.LoggedIn(f.sid)
	ask("a new login", true)
	no()
	ask("after a no", false)
	later(shopRefusedAgain - time.Second)
	ask("the time after a no not up", false)
	later(time.Second)
	ask("five minutes after a no", true)
	no()
	ask("after a second no", false)
	later(24 * time.Hour)
	ask("a day after the second no", false)
	f.qe.LoggedIn(f.sid)
	ask("the next login", true)

	// two quests at one shop: each asked, then the shop, and both again
	f.exec(`UPDATE quests SET enabled = 1 WHERE questid = 73`)
	f.qe.Reload()
	f.qe.LoggedIn(f.sid)
	for _, round := range []string{"at first", "a minute on"} {
		ask("the first of two "+round, true)
		ask("the second of two "+round, true)
		ask("the shop after both "+round, false)
		ask("the shop again "+round, false)
		later(shopOfferAgain)
	}
}
