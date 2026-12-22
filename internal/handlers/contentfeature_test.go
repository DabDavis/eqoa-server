package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
)

// With the weres locked a bite gives nothing and says nothing, one that is
// carried already is as if it were not, and the campfire's advisor offers no
// cure; opened, the infection carried shows again and a cure is offered.
func TestALockedFeverIsNotCaughtOrSpokenOf(t *testing.T) {
	f := newWereFixture(t)
	lockContent(t, content.Lock{Kind: content.Feature, Ref: content.Were})
	if got := f.bite("wolfwere"); f.done(wolfFever) || len(got) != 0 {
		t.Fatalf("locked, a bite took (%v), sent %q", f.done(wolfFever), got)
	}
	content.Use(nil)
	f.bite("wolfwere")
	if !f.done(wolfFever) {
		t.Fatal("the control: no fever")
	}
	db, gw, sm := f.db, f.tw.w, f.tw.mgr
	was := content.Now()
	lockContent(t, content.Lock{Kind: content.Feature, Ref: content.Were})
	featuresChanged(db, gw, sm, was, 0)
	if line, _ := gw.Infection(f.tw.s); line != "" {
		t.Errorf("locked, it still carries the %s's", line)
	}
	f.qe.mu.Lock()
	line := f.qe.feverLineLocked(f.qe.charLocked(f.sid), time.Now())
	f.qe.mu.Unlock()
	if line != "" {
		t.Errorf("locked, its fever counts as the %s's", line)
	}
	if !f.done(wolfFever) {
		t.Error("the lock took the fever's marker")
	}
	questMsgs(f.tw.s)
	content.Use(nil)
	f.qe.InfectionLogin(f.tw.s, f.tw.p)
	if got := questMsgs(f.tw.s); !hasMsgPrefix(got, "chat:You carry the were-wolf infection") {
		t.Errorf("opened: sent %q", got)
	}
}

func hasMsgPrefix(msgs []string, p string) bool {
	for _, m := range msgs {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	return false
}

// With the vampires locked the bats' event makes nobody one: the control is
// TestTheBatsMakeAVampire.
func TestTheBatsMakeNoVampireWhileLocked(t *testing.T) {
	f := newQuestFixture(t)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (95, 'Razeal Has Won', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, events) VALUES (95, 1, 'kill', 'Desmodus bat', 1, 'Hunt desmodus bats.', '[{"on":"done","do":"vampire"}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (95, 2, 'talk', 'Grindal', 'Have Grindal look you over.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 95, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	lockContent(t, content.Lock{Kind: content.Feature, Ref: content.Vampire})
	f.killFor("Desmodus bat", 0)
	if v, _ := f.db.IsVampire(f.sid); v || f.tw.p.Vampire {
		t.Fatal("locked, and the bats made a vampire")
	}
}

// The list a client is sent has no ability of a locked feature.
func TestALockedFeaturesAbilitiesAreNotListed(t *testing.T) {
	book := []database.CharSpellEntry{{Pattern: database.SpellPatternRecord{SpellID: 55}}, {Pattern: database.SpellPatternRecord{SpellID: 1820}}}
	if got := openBook(7, book); len(got) != 2 {
		t.Fatalf("the control: %d", len(got))
	}
	s := content.Make([]content.Pack{{Name: "test", Locked: true}}, []content.Lock{{Pack: "test", Kind: content.Feature, Ref: content.Were}})
	s.Features(map[int64][]int64{content.Were: {1820}})
	content.Use(s)
	t.Cleanup(func() { content.Use(nil) })
	if got := openBook(7, book); len(got) != 1 || got[0].Pattern.SpellID != 55 {
		t.Fatalf("locked: %v", got)
	}
	if _, on := spellLockedFor(7, 1820); !on {
		t.Error("its ability can still be granted")
	}
}
