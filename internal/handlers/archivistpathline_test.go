package handlers

import (
	"fmt"
	"strings"
	"testing"
)

// pathLineRig is newPathRig at the level with fortyNine1366's 49 (Infinite Mind
// the self power line's own, Boundless Mind the mixed one's), a level 20 class
// quest, and every 20, 30 and 40 option tagged with its path as the real
// quests' are (Expansive Mind, Power Jet).
func pathLineRig(t *testing.T, level int) *pathRig {
	t.Helper()
	const spSpacious, spBoon = 700215, 700207
	f := newPathRig(t, level)
	f.fortyNine1366()
	f.spell(spSpacious, "Spacious Mind", 20, "Self, Increase Maximum Power by 160, Power by 110, 20min")
	f.spell(spBoon, "Power Boon", 20, "Target, Increase Power by 100")
	spacious, boon := f.scroll("Spacious Mind", 1<<classEnc, 20), f.scroll("Power Boon", 1<<classEnc, 20)
	f.quest(100100, "1-20/qeynos/enchanter/L20", choice(fmt.Sprintf("Spacious Mind=:%d", spacious), fmt.Sprintf("Power Boon=:%d", boon)))
	rows, err := f.db.Query(`SELECT questid, step, choices FROM queststeps WHERE questid IN (?, ?, ?, ?, ?) AND choices <> ''`,
		100100, qEnc30, qEnc40, qEnc30Evil, qEnc40Evil)
	if err != nil {
		t.Fatal(err)
	}
	type up struct {
		q, st int
		c     string
	}
	var ups []up
	for rows.Next() {
		var u up
		if err := rows.Scan(&u.q, &u.st, &u.c); err != nil {
			t.Fatal(err)
		}
		for _, pair := range [][2]string{{`"answer":"Spacious Mind`, "Expansive Mind"}, {`"answer":"Expansive Mind`, "Expansive Mind"},
			{`"answer":"Limitless Mind`, "Expansive Mind"}, {`"answer":"Power Boon`, "Power Jet"}, {`"answer":"Power Jet`, "Power Jet"},
			{`"answer":"Power Surge`, "Power Jet"}} {
			u.c = strings.ReplaceAll(u.c, pair[0], fmt.Sprintf(`"path":%q,%s`, pair[1], pair[0]))
		}
		ups = append(ups, u)
	}
	rows.Close()
	for _, u := range ups {
		if _, err := f.db.Exec(`UPDATE queststeps SET choices = ? WHERE questid = ? AND step = ?`, u.c, u.q, u.st); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	return f
}

// jib board #2463, Heirloom petition 5019 (the owner, 2026-12-20): a path the
// Spell Archivist writes is one line. With no path quest done, his path of
// Expansive Mind at 60 is written to its 49 with the line's own (Infinite
// Mind), not the mixed one's (Boundless Mind), and the quests then read the
// book as that line (the 49's and the epic's menus: pathBookChoices). A book he
// wrote the mixed 49 into before has it taken out for the line's own on the
// same path, asked first. The control: a character whose path quests'
// recorded picks mix the lines is mixed still, its 49 the mixed one.
func TestTheArchivistsPathIsOneLine(t *testing.T) {
	f := pathLineRig(t, 60)
	_, box := f.paths(encAnswers...)
	f.wantMsgs("self power at 60", f.pick(box, 0), "add:700215@2 flag 0", "add:700328@3 flag 0", "add:700462@4 flag 0",
		"add:700618@5 flag 0", "box:*The path of Expansive Mind is yours.")
	pol := f.qe.pathBookChoices(f.p, 49)
	if !pol.eligible["infinite mind"] || pol.eligible["boundless mind"] {
		t.Errorf("the 49 read off the written book: eligible %v", pol.eligible)
	}

	// a book written the mixed 49 before (Laflare's): out for the line's own
	g := pathLineRig(t, 60)
	g.know(700215, 2, -1)
	g.know(spExpansive, 3, -1)
	g.know(spLimitless, 4, -1)
	g.know(spBoundless, 5, -1)
	_, box = g.paths(encAnswers...)
	g.wantMsgs("the old mixed 49, asked", g.pick(box, 0),
		"box:Spell Archivist: For the path of Expansive Mind, Boundless Mind leaves your book, and Infinite Mind enters it.", swapAsked)
	g.pick(boxID(g.lastAsk()), 0)
	g.wantBook("the old mixed 49 swapped", "1623@0/0", "6101@1/1", bookRow(700215, 2), bookRow(spExpansive, 3), bookRow(spLimitless, 4),
		bookRow(spInfinite, 5))

	// the control: quest picks that mix the lines (Spacious Mind, Power Jet, Limitless Mind)
	m := pathLineRig(t, 60)
	m.done(100100, "1:0")
	m.done(qEnc30, "1:2")
	m.done(qEnc40, "1:0")
	_, box = m.paths(encAnswers...)
	got := m.pick(box, 0)
	if len(got) == 0 || !strings.Contains(strings.Join(got, " "), "add:700575@") || strings.Contains(strings.Join(got, " "), "add:700618@") {
		t.Errorf("mixed by the quests: %q, want the mixed 49 (Boundless Mind)", got)
	}
}
