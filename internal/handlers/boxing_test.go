package handlers

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

func boxed(id uint32, account int, addr string, x float64) BoxedCharacter {
	return BoxedCharacter{Character: id, Account: account, Name: fmt.Sprint("C", id), addr: addr, X: x}
}

func boxGroups(gs [][]BoxedCharacter) string {
	var out []string
	for _, g := range gs {
		out = append(out, boxedNames(g))
	}
	return strings.Join(out, " | ")
}

// An account's characters are one player's, and accounts behind one address
// too, through each other; an unknown address joins no one, and an exempt
// account only itself.
func TestBoxPlayers(t *testing.T) {
	all := []BoxedCharacter{
		boxed(1, 10, "a", 0), boxed(2, 10, "b", 0), boxed(3, 11, "b", 0), // 11 by 10's other address
		boxed(4, 12, "", 0), boxed(5, 13, "", 0),
		boxed(6, 14, "c", 0), boxed(7, 15, "c", 0),
	}
	if got := boxGroups(boxPlayers(all, nil)); got != "C1, C2, C3 | C6, C7 | C4 | C5" {
		t.Errorf("groups: %s", got)
	}
	if got := boxGroups(boxPlayers(all, map[int]string{15: "a brother"})); got != "C1, C2, C3 | C4 | C5 | C6 | C7" {
		t.Errorf("one exempt: %s", got)
	}
}

func moves(ms []boxMove) string {
	var out []string
	for _, m := range ms {
		out = append(out, m.who.Name+" "+m.action)
	}
	return strings.Join(out, ", ")
}

// The last to come are over; told once, moved when their time is up, let be
// when they leave or the crowd does.
func TestBoxJudge(t *testing.T) {
	r := database.BoxRule{ID: 1, Name: "The camp", World: 0, Radius: 50, Most: 2, Crowd: 2, Grace: 60, Action: database.BoxHome, Enabled: true}
	j, start := newBoxJudge(), time.Unix(1797800000, 0)
	at := func(sec int, rule database.BoxRule, cs ...BoxedCharacter) string {
		return moves(j.judge(start.Add(time.Duration(sec)*time.Second), boxPlayers(cs, nil), []database.BoxRule{rule}))
	}
	c := func(id uint32, x float64) BoxedCharacter { return boxed(id, 10, "", x) }
	o1, o2 := boxed(91, 91, "", 0), boxed(92, 92, "", 0)

	if got := at(0, r, c(3, 0), c(2, 0), o1, o2); got != "" {
		t.Fatalf("two of two: %s", got)
	}
	// 1 comes last, though its id is the first
	if got := at(5, r, c(1, 0), c(2, 0), c(3, 0), o1); got != "" {
		t.Fatalf("with one other there, no crowd: %s", got)
	}
	if got := at(10, r, c(1, 0), c(2, 0), c(3, 0), o1, o2); got != "C1 warn" {
		t.Fatalf("over: %s", got)
	}
	if got := at(65, r, c(1, 0), c(2, 0), c(3, 0), o1, o2); got != "" {
		t.Fatalf("before its time is up: %s", got)
	}
	if got := at(70, r, c(1, 0), c(2, 0), c(3, 0), o1, o2); got != "C1 home" {
		t.Fatalf("its time up: %s", got)
	}
	if got := at(75, r, c(1, 500), c(2, 0), c(3, 0), o1, o2); got != "" {
		t.Fatalf("gone: %s", got)
	}
	if got := at(80, r, c(1, 0), c(2, 0), c(3, 0), o1, o2); got != "C1 warn" {
		t.Fatalf("back again, its time starts anew: %s", got)
	}
	if got := at(85, r, c(1, 0), c(2, 0), c(3, 0), o1); got != "" {
		t.Fatalf("the crowd gone: %s", got)
	}
	watch, off, warn := r, r, r
	watch.Action, off.Enabled, warn.Action = database.BoxWatch, false, database.BoxWarn
	for name, rule := range map[string]database.BoxRule{"watch": watch, "warn": warn} {
		j = newBoxJudge()
		if got := at(0, rule, c(1, 0), c(2, 0), c(3, 0), o1, o2) + "/" + at(900, rule, c(1, 0), c(2, 0), c(3, 0), o1, o2); got != "C3 warn/" {
			t.Errorf("%s did more than tell once: %s", name, got)
		}
	}
	if got := at(1000, off, c(1, 0), c(2, 0), c(3, 0), o1, o2); got != "" {
		t.Errorf("a rule turned off: %s", got)
	}
	everywhere := r
	everywhere.World, everywhere.Crowd, everywhere.Action = -1, 0, database.BoxRemove
	j = newBoxJudge()
	if got := at(0, everywhere, c(1, 0), c(2, 9000), c(3, -9000)); got != "C3 warn" {
		t.Errorf("everywhere: %s", got)
	}
}

// The whole of it over a world: a native and a browser window of two accounts
// behind one address, a stranger, staff; told, sent home, and in the log.
func TestBoxingHoldsARule(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "box.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, mgr := entity.NewWorld(), session.NewManager()
	w.SessionManager = mgr
	sessions := map[string]*session.Session{}
	put := func(n uint32, name string, account, level int, ip net.IP) {
		if _, err := db.Exec(`INSERT INTO accountinfo (accountid, username, acctlevel) VALUES (?, ?, ?)`, account, name, level); err != nil {
			t.Fatal(err)
		}
		s := mgr.CreateSession(&net.UDPAddr{IP: ip, Port: 7000 + int(n)}, n, n, uint16(n), 2, true)
		s.SetAccountID(account)
		p := &entity.Player{ServerID: entity.EntityID(1000 + n), CharServerID: n, AccountID: account, Name: name, X: 100, Z: 100, Level: 30, HP: 10}
		w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		sessions[name] = s
	}
	home, relay := net.IPv4(192, 0, 2, 7), net.IPv4(127, 0, 0, 1)
	put(1, "Native", 21, 0, home)
	put(2, "Browser", 22, 0, relay)
	put(3, "Stranger", 23, 0, net.IPv4(192, 0, 2, 99))
	put(4, "Unnamed", 24, 0, relay) // the relay cannot say whose
	put(5, "Staff", 25, 1, home)

	var sent []string
	b := NewBoxing(db, w, func(a *net.UDPAddr) net.IP {
		switch {
		case !a.IP.Equal(relay):
			return a.IP
		case a.Port == 7002:
			return home
		}
		return nil
	}, func(ip net.IP) bool { return ip.Equal(relay) }, func(g entity.GateTravel) { sent = append(sent, g.P.Name) })

	// the home page's count has everyone, staff too: Native, Browser and Staff
	// are one player behind one address, Stranger and Unnamed one each
	if n, err := b.Sizes(); err != nil || n != [5]int{2, 0, 1, 0, 0} {
		t.Fatalf("sizes %v %v", n, err)
	}

	ps, unknown, err := b.Now(2)
	if err != nil || len(ps) != 1 || boxedNames(ps[0].Characters) != "Native, Browser" || ps[0].Accounts != 2 || unknown != 1 ||
		ps[0].Characters[0].Browser || !ps[0].Characters[1].Browser {
		t.Fatalf("now: %+v, %d unknown, %v", ps, unknown, err)
	}

	start := time.Now()
	b.pass(start) // no rule: nothing
	id, err := db.SaveBoxRule(database.BoxRule{Name: "The camp", World: 0, X: 100, Z: 100, Radius: 50, Most: 1, Crowd: 1, Grace: 30, Action: database.BoxHome, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	b.pass(start.Add(5 * time.Second))
	if len(sent) != 0 {
		t.Fatalf("sent home at once: %v", sent)
	}
	b.pass(start.Add(40 * time.Second))
	if strings.Join(sent, ",") != "Browser" {
		t.Fatalf("sent home: %v", sent)
	}
	rows, err := db.BoxLog(10)
	if err != nil || len(rows) != 2 || rows[0].What != "Browser sent home" || rows[1].Characters != "Native, Browser" {
		t.Fatalf("the log: %+v %v", rows, err)
	}

	// a household: no longer one player
	if err := db.SetBoxExempt(22, true, "brothers", "a GM", start); err != nil {
		t.Fatal(err)
	}
	b.pass(start.Add(100 * time.Second))
	if len(sent) != 1 {
		t.Fatalf("an exempt account was held: %v", sent)
	}
	if ps, _, _ := b.Now(2); len(ps) != 0 {
		t.Fatalf("an exempt account is still counted: %+v", ps)
	}
	if err := db.DeleteBoxRule(id); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteBoxRule(id); err == nil {
		t.Fatal("deleted twice")
	}
	for name, r := range map[string]database.BoxRule{
		"no name":              {World: 0, Radius: 5, Most: 1, Action: "watch"},
		"no radius":            {Name: "x", World: 0, Most: 1, Action: "watch"},
		"none allowed":         {Name: "x", World: -1, Most: 0, Action: "watch"},
		"home from everywhere": {Name: "x", World: -1, Most: 4, Action: "home"},
		"no such action":       {Name: "x", World: -1, Most: 4, Action: "ban"},
	} {
		if _, err := db.SaveBoxRule(r); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}
