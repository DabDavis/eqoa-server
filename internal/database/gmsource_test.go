package database

import (
	"strings"
	"testing"
	"time"
)

func TestGMSourceVariants(t *testing.T) {
	for _, text := range []string{
		"the EQOAEmu project's item table", "Sandstorm's data", "EQOA Emu",
		"e.Q_O-A\nemu", "sanD\u200bstorm", "https://example.org/SAND-STORM/repo",
		"100% sure, https://example.org/%45qoa%45mu", "S&#97;ndstorm",
		"ＥＱＯＡＥｍｕ", "see EQOA_Master.sql",
	} {
		if err := CheckGMText(text); err == nil || strings.Contains(err.Error(), text) {
			t.Errorf("expected a non-echoing refusal for %q, got %v", text, err)
		}
	}
	for _, text := range []string{"", "EQOA", "Thanks! We checked the item.", "Storm clouds over the desert."} {
		if err := CheckGMText(text); err != nil {
			t.Errorf("rejected %q: %v", text, err)
		}
	}
}

func TestGMSourceOnlyChecksNewAnswer(t *testing.T) {
	db := petitionDB(t)
	now := time.Now()
	p, err := db.FilePetition(Petition{ServerID: 1, CharName: "Ann", Text: "Is this from Sandstorm?"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.AnswerPetition(p.ID, "EQOA", "Emu", workJib, now); err == nil {
		t.Fatal("source split across signature and message accepted")
	}
	if lines := workAuditLines(t, db, "petitions", p.ID); len(lines) != 0 {
		t.Fatal("rejected reply was audited as a change")
	}
	got, _, err := db.AnswerPetition(p.ID, "", "We're checking.", workJib, now)
	if err != nil || got.Text != p.Text+"\n\nGM: We're checking." {
		t.Fatalf("reply or history wrong: %q, %v", got.Text, err)
	}
}

func TestGMSourcePosts(t *testing.T) {
	db := newWorkDB(t)
	const bad = "See Sand-Storm"
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "blocked source") {
			t.Errorf("wanted source refusal, got %v", err)
		}
	}
	_, _, err := db.PostBoardMessage(BoardPost{Board: "test", Text: bad}, workJib)
	check(err)
	_, err = db.SetLoginAnnounceAudited(bad, workJib, "set")
	check(err)
	_, _, err = db.SetWorkOverview(bad, 1, workJib)
	check(err)
	for _, post := range []WorkPost{{Title: workStr(bad)}, {Note: bad}, {Result: workStr(bad)}, {BasisRef: workStr(bad)}} {
		_, _, err := db.PostWork(post, workJib)
		check(err)
	}
}
