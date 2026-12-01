package handlers

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// twoMemories is newMemoryWorld on each server, joined: the same accounts, with characters of the same ids. Accounts
// 1's and 2's are named otherwise on Vanilla; account 9 has a Talker on both.
func twoMemories(t *testing.T) (sandbox, vanilla *memoryWorld, cut, join func()) {
	t.Helper()
	here, there := newPosts(t)
	sandbox, vanilla = newMemoryWorld(t), newMemoryWorld(t)
	if _, err := vanilla.db.Exec(`UPDATE characters SET charName = charName || 'van' WHERE accountid < 9`); err != nil {
		t.Fatal(err)
	}
	sandbox.mail.Share(here)
	sandbox.m.Share(sandbox.db, here)
	vanilla.mail.Share(there)
	vanilla.m.Share(vanilla.db, there)
	var apart func()
	join = func() { apart = joinPosts(t, here, there) }
	join()
	return sandbox, vanilla, func() { apart() }, join
}

// listed is the board's list as w's player is sent it, each row without its id: "name:server:here", "*" before its own.
func (w *memoryWorld) listed() string {
	w.t.Helper()
	w.m.changed()
	w.s.Queue().GetPending()
	if err := w.m.HandleAsk(w.s, incoming(protocol.OpcodeMemoryBoardData, []byte{memoryAskList})); err != nil {
		w.t.Fatal(err)
	}
	parts, raw := memoryParts(w.t, w.s)
	if strings.Contains(string(raw), "secret") {
		w.t.Error("an account's name was sent")
	}
	var out []string
	for _, p := range parts {
		for _, r := range p.rows {
			f := strings.Split(r, ":")
			own := ""
			if f[2] == "1" {
				own = "*"
			}
			out = append(out, own+f[4]+":"+f[6]+":"+f[7])
		}
	}
	return strings.Join(out, " ")
}

// rows are the rows of w's own table.
func (w *memoryWorld) table() int {
	w.t.Helper()
	rows, err := w.db.Memories()
	if err != nil {
		w.t.Fatal(err)
	}
	return len(rows)
}

// The board is one, kept by Sandbox: what is registered, changed or taken off on either is so on both, a player's rows
// are its own on both, and neither its 20 nor a row of its own twice can be had by going to the other. No one changes
// another account's.
func TestMemoryBoardIsOneOnBothServers(t *testing.T) {
	sandbox, vanilla, _, _ := twoMemories(t)
	both := func(what, want string) {
		t.Helper()
		if a, b := sandbox.listed(), vanilla.listed(); a != want || b != want {
			t.Errorf("%s: Sandbox %q, Vanilla %q, want %q", what, a, b, want)
		}
	}
	if got, _, _ := vanilla.memoryFill(0, "xanadu", "marrs fist", "Old Guard"); got != "answer " {
		t.Fatalf("registered on Vanilla: %q", got)
	}
	both("registered on Vanilla", "*Xanadu:Marr's Fist:")
	if sandbox.table() != 1 || vanilla.table() != 0 {
		t.Fatalf("%d rows on Sandbox, %d on Vanilla", sandbox.table(), vanilla.table())
	}
	if got, _, _ := sandbox.memoryFill(0, "Solo", "Hodstock", ""); got != "answer " {
		t.Fatalf("registered on Sandbox: %q", got)
	}
	sandbox.row(1, 0, "Friend", "Hodstock", "")
	both("on both", "*Xanadu:Marr's Fist: *Solo:Hodstock: Friend:Hodstock:")
	for _, w := range []*memoryWorld{sandbox, vanilla} {
		if got, _, _ := w.memoryFill(0, "XANADU", "Marr's Fist", ""); got != "answer "+fmt.Sprintf(memoryTwice, "Xanadu", "Marr's Fist") {
			t.Errorf("twice: %q", got)
		}
	}

	if got, _, _ := vanilla.memoryFill(1, "Xanalt", "Marr's Fist", ""); got != "answer " {
		t.Fatalf("an alt on Vanilla: %q", got)
	}
	if err := vanilla.m.db.SetMemoryGuild(9, 1, "New Guard"); err != nil {
		t.Fatal(err)
	}
	rows, err := sandbox.db.Memories()
	if err != nil || len(rows) != 4 || rows[0].Guild != "New Guard" || rows[3].Main != 1 || rows[3].AccountID != 9 {
		t.Fatalf("changed on Vanilla: %+v, %v", rows, err)
	}
	for what, err := range map[string]error{
		"guild":       vanilla.m.db.SetMemoryGuild(9, 3, "Mine"),
		"hidden":      vanilla.m.db.ShowMemory(9, 3, 0),
		"shown":       vanilla.m.db.ShowMemory(9, 3, 1009),
		"removed":     vanilla.m.db.RemoveMemory(9, 3),
		"not its own": vanilla.m.db.ShowMemory(9, 1, 201),
	} {
		if !errors.Is(err, database.ErrMemoryGone) {
			t.Errorf("another account's, %s: %v", what, err)
		}
	}
	if err := vanilla.m.db.RemoveMemory(9, 1); err != nil {
		t.Fatal(err)
	}
	both("taken off on Vanilla, its alt with it", "*Solo:Hodstock: Friend:Hodstock:")

	for i := sandbox.table(); i <= database.MemoryMost; i++ {
		sandbox.row(9, 0, "Row"+string(rune('a'+i)), "Hodstock", "")
	}
	if got, _, _ := vanilla.memoryFill(0, "Another", "Hodstock", ""); got != "answer "+memoryFullUp {
		t.Errorf("a twenty-first, on Vanilla: %q", got)
	}
}

// A character shown on one server is named on the other as a tell there names it, and is checked on its own: renamed
// or another account's, it is hidden on both, and a character of the same id and name on the other is never shown for
// it. A row shows one, the last chosen, and either server hides it. A hidden one is nowhere in the list.
func TestMemoryBoardShowsACharacterOfEitherServer(t *testing.T) {
	sandbox, vanilla, cut, join := twoMemories(t)
	mine := sandbox.row(9, 0, "Mine", "Hodstock", "")
	sandbox.row(9, mine, "Minealt", "Hodstock", "")
	theirs := sandbox.row(2, 0, "Theirs", "Hodstock", "")
	list := func(what, here, there string) {
		t.Helper()
		if a, b := sandbox.listed(), vanilla.listed(); a != here || b != there {
			t.Errorf("%s:\nSandbox %q, want %q\nVanilla %q, want %q", what, a, here, b, there)
		}
	}
	show := func(w *memoryWorld, account int, id int64, character uint32) {
		t.Helper()
		if err := w.m.db.ShowMemory(account, id, character); err != nil {
			t.Fatal(err)
		}
	}
	sql := func(w *memoryWorld, q string) {
		t.Helper()
		if _, err := w.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	hidden := "*Mine:Hodstock: *Minealt:Hodstock: Theirs:Hodstock:"
	list("hidden", hidden, hidden)
	show(vanilla, 9, mine, 1009)
	show(sandbox, 2, theirs, 201)
	seenHere := "*Mine:Hodstock:v.Talker *Minealt:Hodstock:v.Talker Theirs:Hodstock:Bob"
	seenThere := "*Mine:Hodstock:Talker *Minealt:Hodstock:Talker Theirs:Hodstock:s.Bob"
	list("shown", seenHere, seenThere)

	sql(vanilla, `UPDATE characters SET charName = 'Renamed' WHERE serverid = 1009`)
	list("renamed there", "*Mine:Hodstock: *Minealt:Hodstock: Theirs:Hodstock:Bob", "*Mine:Hodstock: *Minealt:Hodstock: Theirs:Hodstock:s.Bob")
	sql(vanilla, `UPDATE characters SET charName = 'Talker', accountid = 3 WHERE serverid = 1009`)
	list("another account's there", "*Mine:Hodstock: *Minealt:Hodstock: Theirs:Hodstock:Bob", "*Mine:Hodstock: *Minealt:Hodstock: Theirs:Hodstock:s.Bob")
	sql(vanilla, `UPDATE characters SET accountid = 9 WHERE serverid = 1009`)
	sql(sandbox, `UPDATE characters SET charName = 'Bobby' WHERE serverid = 201`)
	list("renamed here", "*Mine:Hodstock:v.Talker *Minealt:Hodstock:v.Talker Theirs:Hodstock:", "*Mine:Hodstock:Talker *Minealt:Hodstock:Talker Theirs:Hodstock:")
	sql(sandbox, `UPDATE characters SET charName = 'Bob' WHERE serverid = 201`)
	list("as they were", seenHere, seenThere)

	// Vanilla away: its character cannot be checked, so it is hidden; Vanilla's own board is closed, not empty
	cut()
	vanilla.row(1, 0, "Stray", "Hodstock", "")
	if got := sandbox.listed(); got != "*Mine:Hodstock: *Minealt:Hodstock: Theirs:Hodstock:Bob" {
		t.Errorf("away, Sandbox: %q", got)
	}
	vanilla.m.changed()
	vanilla.talk(vanilla.board)
	if got := strings.Join(questMsgs(vanilla.s), "|"); got != "box:"+memoryClosed {
		t.Errorf("away, Vanilla: %q", got)
	}
	if got, _, _ := vanilla.memoryFill(0, "Lost", "Hodstock", ""); got != "answer "+memoryClosed || vanilla.table() != 1 {
		t.Errorf("away, registered on Vanilla: %q, %d rows", got, vanilla.table())
	}
	join()
	list("back", seenHere, seenThere)

	show(sandbox, 9, mine, 1009)
	list("Sandbox's instead", strings.ReplaceAll(seenHere, "v.Talker", "Talker"), strings.ReplaceAll(seenThere, ":Talker", ":s.Talker"))
	show(vanilla, 9, mine, 0)
	show(vanilla, 2, theirs, 0)
	list("hidden again, from Vanilla", hidden, hidden)
}

// A letter from either server goes to every character of the row's account on both, once each, those Hardcore left
// out, from the sender as each server's players write it, and each copy for its own character alone. Its sender is
// told the same whichever server the account has characters on. What may be sent is one count over both. While the
// other server does not answer no one has it, its sender is told the same whoever it is for, and it is not counted.
func TestMemoryBoardLettersGoToBothServers(t *testing.T) {
	sandbox, vanilla, cut, join := twoMemories(t)
	if _, err := vanilla.db.Exec(`INSERT INTO characters (serverid, charName, accountid, modelid, tclass, race, humType, level, haircolor,
		hairlength, hairstyle, faceoption, sex) VALUES (301, 'Cyvan', 3, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	ann := sandbox.row(1, 0, "Xanadu", "Hodstock", "")
	cy := sandbox.row(3, 0, "Cyold", "Hodstock", "")
	sandbox.db.Exec(`INSERT INTO accountinfo (accountid, username) VALUES (4, 'secretfour')`)
	nowhere := sandbox.row(4, 0, "Nowhere", "Hodstock", "")
	expect := func(what string, w *memoryWorld, id int64, want string, status byte) {
		t.Helper()
		w.m.changed()
		if said, got := w.memorySend(id, "Hi", "hello"); said != want || got != status {
			t.Errorf("%s: %q, %d; want %q, %d", what, said, got, want, status)
		}
	}
	on := func(name string) string { return "Your letter is on its way to " + name + "." }
	expect("from Sandbox", sandbox, ann, on("Xanadu"), gramSent)
	for _, c := range []struct {
		w          *memoryWorld
		name, from string
	}{{sandbox, "Ann", "Talker"}, {sandbox, "Annalt", "Talker"}, {vanilla, "Annvan", "s.Talker"}, {vanilla, "Annaltvan", "s.Talker"}} {
		want := fmt.Sprintf("%s>%s|Hi|hello\n\n(To Xanadu of Hodstock, from the Board of Memories.)", c.from, c.name)
		if got := c.w.grams(c.name); len(got) != 1 || got[0] != want {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
	}
	for _, w := range []*memoryWorld{sandbox, vanilla} {
		if n := len(w.mail.boxes); n != 2 {
			t.Errorf("%d boxes have a letter", n)
		}
	}
	expect("to one on Vanilla alone, from Sandbox", sandbox, cy, on("Cyold"), gramSent)
	expect("from Vanilla", vanilla, cy, on("Cyold"), gramSent)
	if got := vanilla.grams("Cyvan"); len(got) != 2 || !strings.HasPrefix(got[0], "s.Talker>Cyvan|") || !strings.HasPrefix(got[1], "Talker>Cyvan|") {
		t.Errorf("Cyvan: %q", got)
	}
	expect("no characters on either", sandbox, nowhere, memoryMailNot, 12)

	cut()
	for _, id := range []int64{ann, cy, nowhere} {
		for range memoryLettersRow + 1 {
			expect("away", sandbox, id, memoryMailAway, 12)
		}
	}
	if len(sandbox.mail.boxes["ann"]) != 1 {
		t.Errorf("away: Ann has %d", len(sandbox.mail.boxes["ann"]))
	}
	join()
	// 1 of 3 so far, and none of those that did not go
	expect("the second, from Vanilla", vanilla, ann, on("Xanadu"), gramSent)
	expect("the third", sandbox, ann, on("Xanadu"), gramSent)
	expect("a fourth, from Vanilla", vanilla, ann, memoryMailMany, 12)
	expect("a fourth", sandbox, ann, memoryMailMany, 12)
	if a, b := len(sandbox.mail.boxes["ann"]), len(vanilla.mail.boxes["annvan"]); a != 3 || b != 3 {
		t.Errorf("Ann has %d, and %d on Vanilla", a, b)
	}

	// what comes is held to what a player could send
	for what, l := range map[string]memoryLetterAsk{
		"no sender":  {To: 1, Row: 9, From: "Bob", Subject: "s", Text: "t"},
		"no one":     {Sender: 2, Row: 9, From: "Bob", Subject: "s", Text: "t"},
		"its own":    {Sender: 1, To: 1, Row: 9, From: "Bob", Subject: "s", Text: "t"},
		"no name":    {Sender: 2, To: 1, Row: 9, Subject: "s", Text: "t"},
		"a marked":   {Sender: 2, To: 1, Row: 9, From: "s.Bob", Subject: "s", Text: "t"},
		"empty text": {Sender: 2, To: 1, Row: 9, From: "Bob", Subject: "s"},
	} {
		if a := vanilla.m.takeLetter(l); a.Copies != 0 || a.Many {
			t.Errorf("%s: %+v", what, a)
		}
	}
}

// Rows Vanilla's own table was given before the board was one are moved to Sandbox's, each main with its alts and the
// character it shows. One registered there already is left as it is there, and what cannot be moved stays here: none
// is lost. With Sandbox away nothing is moved; with none left there is nothing more to do.
func TestMemoryBoardMovesVanillasRows(t *testing.T) {
	here, there := newPosts(t)
	sandbox, vanilla := newMemoryWorld(t), newMemoryWorld(t)
	local := func(account int, main int64, name string, shown uint32) int64 {
		t.Helper()
		id := vanilla.row(account, main, name, "Hodstock", "Guild")
		if shown != 0 {
			if err := vanilla.db.ShowMemory(account, id, shown); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	sandbox.row(3, 0, "Other", "Hodstock", "")
	main := local(9, 0, "Mine", 1009)
	local(9, main, "Minealt", 0)
	local(9, 0, "Twice", 1009)
	local(1, 0, "Nomore", 0)
	was := sandbox.row(9, 0, "Twice", "hodstock", "Theirs")
	for i := range database.MemoryMost {
		sandbox.row(1, 0, "Full"+string(rune('a'+i)), "Hodstock", "")
	}
	sandbox.mail.Share(here)
	sandbox.m.Share(sandbox.db, here)
	vanilla.mail.Share(there)
	vanilla.m.Share(vanilla.db, there)
	share := vanilla.m.db.(*memoryShare)
	if share.adopt() || vanilla.table() != 4 {
		t.Fatalf("with Sandbox away: %d rows left", vanilla.table())
	}
	joinPosts(t, here, there)
	if !share.adopt() || vanilla.table() != 1 {
		t.Fatalf("%d rows left, want the one there is no room for", vanilla.table())
	}
	rows, err := sandbox.db.Memories()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]database.Memory{}
	for _, r := range rows {
		if r.AccountID == 9 {
			got[r.Name] = r
		}
	}
	if m := got["Mine"]; len(got) != 3 || m.Guild != "Guild" || m.ShownOn != "v" || m.ShownID != 1009 || m.ShownName != "Talker" ||
		got["Minealt"].Main != m.ID || got["Twice"].ID != was || got["Twice"].Guild != "Theirs" {
		t.Errorf("moved: %+v", got)
	}
	if err := vanilla.db.RemoveMemory(1, 4); err != nil {
		t.Fatal(err)
	}
	if !share.adopt() {
		t.Error("none left, and more to do")
	}
	done := make(chan struct{})
	go func() { vanilla.m.AdoptRows(); sandbox.m.AdoptRows(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("it goes on with none left")
	}
}
