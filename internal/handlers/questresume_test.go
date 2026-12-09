package handlers

import (
	"fmt"
	"testing"
)

// The player gives the quest up once Randarith, raised for it, is dead, and
// takes it again (after a login): it goes on from step 2 with Quil'Eyne raised,
// Randarith not raised again and his blood not given again, told so; the kept
// step is spent. Board 3039: before, it began again at step 1, Randarith and
// his loot each time round.
func TestAQuestGivenUpPastARaisedCreatureGoesOnFromThere(t *testing.T) {
	f, giver, blood, _ := greyvaxFixture(t)
	f.take(giver)
	r := f.liveRaised("Randarith")[0]
	r.Dead = true
	f.killBy("Randarith", r.ServerID, f.sid)
	if s, _ := f.progress(greyvaxQuest); s != 2 {
		t.Fatalf("Randarith dead, the quest is at step %d, want 2", s)
	}
	f.giveUp(greyvaxQuest)
	if s, _ := f.progress(greyvaxQuest); s != -1 {
		t.Fatalf("given up, the quest's row is at step %d", s)
	}
	if n := len(f.liveRaised("Quil'Eyne")); n != 0 {
		t.Fatalf("%d Quil'Eynes stand after the quest was given up", n)
	}
	f.relog()

	msgs := f.take(giver)
	if s, _ := f.progress(greyvaxQuest); s != 2 {
		t.Fatalf("taken again, the quest is at step %d, want 2", s)
	}
	f.want(msgs, "box:"+fmt.Sprintf(questResumeLine, "The Vampires of Greyvax"), "add:Kill Quil'Eyne.")
	if n := len(f.liveRaised("Randarith")); n != 0 {
		t.Fatalf("%d Randariths raised on taking it again, want none", n)
	}
	if n := len(f.liveRaised("Quil'Eyne")); n != 1 {
		t.Fatalf("%d Quil'Eynes raised on taking it again, want one", n)
	}
	if n := f.held(blood); n != 1 {
		t.Fatalf("%d of Randarith's blood held, want the one his kill gave", n)
	}
	var kept int
	f.db.QueryRow(`SELECT COUNT(*) FROM charquestresume WHERE serverid = ?`, f.sid).Scan(&kept)
	if kept != 0 {
		t.Fatalf("%d kept steps after taking it again, want none", kept)
	}
}

// The controls: a quest given up before any raised creature is dead begins
// again at its first step, as ever, and keeps nothing; one a GM resets after
// the player gave it up past Randarith begins again at its first step too.
func TestAQuestGivenUpBeforeARaisedKillOrResetStartsOver(t *testing.T) {
	t.Run("given up at the first step", func(t *testing.T) {
		f, giver, _, _ := greyvaxFixture(t)
		f.take(giver)
		f.giveUp(greyvaxQuest)
		var kept int
		f.db.QueryRow(`SELECT COUNT(*) FROM charquestresume WHERE serverid = ?`, f.sid).Scan(&kept)
		if kept != 0 {
			t.Fatalf("%d kept steps for a quest given up at its first step", kept)
		}
		msgs := f.take(giver)
		if s, _ := f.progress(greyvaxQuest); s != 1 {
			t.Fatalf("taken again, the quest is at step %d, want 1", s)
		}
		f.not(msgs, "box:"+fmt.Sprintf(questResumeLine, "The Vampires of Greyvax"))
		if n := len(f.liveRaised("Randarith")); n != 1 {
			t.Fatalf("%d Randariths raised, want one", n)
		}
	})
	t.Run("reset by a GM", func(t *testing.T) {
		f, giver, _, _ := greyvaxFixture(t)
		f.take(giver)
		r := f.liveRaised("Randarith")[0]
		r.Dead = true
		f.killBy("Randarith", r.ServerID, f.sid)
		f.giveUp(greyvaxQuest)
		msg, err := f.qe.SetCharacterQuest(f.sid, greyvaxQuest, QuestReset, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(msg)
		f.take(giver)
		if s, _ := f.progress(greyvaxQuest); s != 1 {
			t.Fatalf("reset by a GM and taken again, the quest is at step %d, want 1", s)
		}
	})
}
