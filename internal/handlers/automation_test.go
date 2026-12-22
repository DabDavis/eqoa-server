package handlers

import (
	"bytes"
	"encoding/binary"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Two characters of one account and a stranger: each vanilla is told its
// limits and its spells' kinds, a PS2 nothing; an exemption is one
// character's, the last to come, and reaches it in the world.
func TestAutomationLimits(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "auto.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		 VALUES (650, 3, 0, 0, 16880, 2, 21, 1, 2, 1, 3, -1, 'Burst', ''), (651, 3, 0, 0, 16880, 2, 21, 1, 2, 0, 3, -1, 'Strength', ''),
		 (652, 3, 0, 0, 16880, 2, 21, 1, 2, 1, 3, -1, 'Empathy', '')`,
		`INSERT INTO spelleffect (spellid, line, fxdict, source) VALUES (650, 'Target, Decrease Hitpoints by 26', 1, 'test'),
		 (651, 'Self, Increase STR by 26, 10min', 1, 'test'), (652, 'Target, Increase STR by 26, 10min', 1, 'test')`,
		`INSERT INTO spellarea (spellid, centre, radius) VALUES (652, 2, 10)`,
		`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) VALUES (1, 650, 0, 1, 0, 0, -1), (1, 651, 1, 1, 1, 0, -1), (1, 652, 2, 1, 2, 0, -1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	w, mgr := entity.NewWorld(), session.NewManager()
	w.SessionManager = mgr
	put := func(n uint32, account int, ours bool) *session.Session {
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(192, 0, 2, byte(n)), Port: 7000}, n, n, uint16(n), 2, true)
		s.SetAccountID(account)
		p := &entity.Player{ServerID: entity.EntityID(1000 + n), CharServerID: n, AccountID: account, Name: "P", Level: 30, HP: 10}
		w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		s.SetBugReports(ours)
		return s
	}
	first, stranger, ps2 := put(1, 21, true), put(2, 22, true), put(3, 23, false)

	// unset, nothing is sent and the auto-cast bit is not set
	SendVanillaUI(first)
	if n := len(queuedOps(first)); n != 0 {
		t.Fatalf("limits unset: %d messages", n)
	}
	a := SetAutomationLimits(db, w)
	t.Cleanup(func() { SetAutomationLimits(nil, nil) })
	last := func(s *session.Session) (off uint32, n int) {
		q := queued(s, protocol.OpcodeAutomation)
		if len(q) == 0 {
			return 0, 0
		}
		return binary.LittleEndian.Uint32(q[len(q)-1][4:]), len(q)
	}

	SendVanillaUI(first)
	SendVanillaUI(ps2)
	want := []byte{0xA4, 0x7E, 1, protocol.AutomationFirst | protocol.AutomationSplits, 0xFF, 0, 0, 0, 3, 0,
		0x8A, 2, 0, 0, byte(entity.AutoAttack), 0x8B, 2, 0, 0, byte(entity.AutoSelf), 0x8C, 2, 0, 0, byte(entity.AutoGroup)}
	if q := queued(first, protocol.OpcodeAutomation); len(q) != 1 || !bytes.Equal(q[0], want) {
		t.Fatalf("told % x, not % x", q, want)
	}
	if q := queued(first, protocol.OpcodeVanillaUI); len(q) != 1 || binary.LittleEndian.Uint32(q[0][3:]) != QoLAutoCast {
		t.Fatalf("a client from before the message: % x", q)
	}
	if n := len(queuedOps(ps2)); n != 0 {
		t.Fatalf("a PS2 was sent %d", n)
	}
	if _, n := last(stranger); n != 1 {
		t.Fatalf("the stranger was told %d times", n)
	}
	a.pass(nil)
	if _, n := last(first); n != 1 {
		t.Fatal("told again with nothing changed")
	}

	// a GM allows its heals and its loot
	if err := db.SetAutomationExempt(21, []string{"heals", "auto_loot"}, true, "petition 1", "a GM", time.Now()); err != nil {
		t.Fatal(err)
	}
	a.pass(nil)
	exempt := automationAll &^ (AutomationHeals | AutomationLoot)
	if off, _ := last(first); off != exempt {
		t.Fatalf("exempt: %#x", off)
	}
	if off, n := last(stranger); off != automationAll || n != 1 {
		t.Fatalf("the stranger: %#x, %d", off, n)
	}

	// a second of its characters comes in: the exemption is that one's alone
	second := put(4, 21, true)
	SendVanillaUI(second)
	if off, _ := last(second); off != exempt {
		t.Fatalf("the second: %#x", off)
	}
	if off, _ := last(first); off != automationAll {
		t.Fatalf("the first keeps it beside the second: %#x", off)
	}
	SendVanillaUI(first) // a zone line takes it back from no one
	if off, _ := last(first); off != automationAll {
		t.Fatalf("the first after a zone line: %#x", off)
	}
	second.SetCharacterInWorld(false)
	a.pass(nil)
	if off, _ := last(first); off != exempt {
		t.Fatalf("the second left: %#x", off)
	}

	// a spell learned goes alone, the list kept
	automationLearned(first, &database.CharSpellEntry{Pattern: database.SpellPatternRecord{SpellID: 651}})
	q := queued(first, protocol.OpcodeAutomation)
	if m := q[len(q)-1]; m[3] != protocol.AutomationSplits || m[8] != 1 || m[14] != byte(entity.AutoSelf) {
		t.Fatalf("learned: % x", m)
	}
	// taken back
	if err := db.SetAutomationExempt(21, []string{"heals", "auto_loot"}, false, "", "a GM", time.Now()); err != nil {
		t.Fatal(err)
	}
	a.pass(nil)
	if off, _ := last(first); off != automationAll {
		t.Fatalf("taken back: %#x", off)
	}
}
