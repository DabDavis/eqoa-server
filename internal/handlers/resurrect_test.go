package handlers

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A login that replaces a session still in the world takes that session's
// chance of a rez with its debt (entity/resurrect.go): kept in charrez, then
// put back on the new player, the time left as it was. The control: a
// character with no chance kept logs in with none.
func TestALoginKeepsTheChanceOfARez(t *testing.T) {
	db, err := database.NewSQLite(t.TempDir() + "/rez.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := database.NewSQLiteCharacterStore(db)
	rec := &database.CharacterRecord{CharName: "Fallen", AccountID: 1, Level: 49, Debt: 6137969}
	plain := &database.CharacterRecord{CharName: "Plain", AccountID: 1, Level: 49}
	for _, r := range []*database.CharacterRecord{rec, plain} {
		if err := store.Create(r); err != nil {
			t.Fatal(err)
		}
	}
	w := entity.NewWorld()
	sm := session.NewManager()
	w.SessionManager = sm
	h := &CharacterHandler{store: store, sessionManager: sm, gameWorld: w}
	old := sm.CreateSession(testAddr(1), 1, 1, 1, 2, true)
	w.CreatePlayer(old, rec)
	// the old window's character died at 49 eleven minutes ago
	if !w.RestoreRez(old, database.RezRow{Debt: 6137969, LeftMS: (19 * time.Minute).Milliseconds()}, time.Now()) {
		t.Fatal("no chance on the old window's player")
	}

	enter := func(id uint32, n byte) *entity.Player {
		s := sm.CreateSession(testAddr(n), uint32(n), uint32(n), 2, 2, true)
		s.SetAccountID(1)
		msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeSelectedChar)
		msg.SetData(u32b(id))
		if err := h.HandleSelectedChar(s, msg); err != nil {
			t.Fatal(err)
		}
		return w.SessionPlayer(s)
	}
	np := enter(rec.ServerID, 2)
	if kept, err := store.LoadRez(rec.ServerID); err != nil || kept.Debt != 6137969 {
		t.Fatalf("charrez after the replacing login: %+v (%v)", kept, err)
	}
	debt, left, ok := w.RezOf(np.ServerID, time.Now())
	if !ok || debt != 6137969 || left > 19*time.Minute || left < 19*time.Minute-10*time.Second || np.Debt != 6137969 {
		t.Fatalf("the new player's chance %d, %v left (%v), debt %d; want 6137969, 19m", debt, left, ok, np.Debt)
	}

	pp := enter(plain.ServerID, 3)
	if debt, _, ok := w.RezOf(pp.ServerID, time.Now()); !ok || debt != 0 {
		t.Errorf("the control: a character with no chance kept has %d", debt)
	}
}

// The answer on the wire (0x00D4) to a rez's offer here beside its caster
// (jibrish, 2026-12-07): its No sends no dump, keeps the debt and the chance,
// and says the chance stays open; a Yes to the next offer takes the share
// (0x00D9 with the new debt) and brings Fumble back to life over Sloth where
// Sloth stands now (a step from where it cast), 2 over its feet, by a dump.
func TestARezAnswerTakesItsShareAndItsTripOnItsYes(t *testing.T) {
	f := newRespawnFixture(t, 3, 4768, 100, 4500)
	caster := &entity.Player{ServerID: 9002, CharServerID: 43, Name: "Sloth", Level: 50, HP: 900, MaxHP: 900, World: 3, X: 4791, Y: 104, Z: 4511}
	f.w.Players[caster.ServerID] = caster
	now := time.Now()
	f.p.Debt = 10000
	f.p.Rez = entity.RezChance{Debt: 10000, Until: now.Add(10 * time.Minute), Placed: true, World: 3, X: 4768, Y: 100, Z: 4500}
	offer := entity.RezReturn{Kind: entity.RezHere, World: 3, X: 4790, Y: 104, Z: 4510, Until: now.Add(time.Minute), Caster: "Sloth",
		CasterID: caster.ServerID, Spell: "Revive", Pct: 20, At: now}
	answer := func(b byte) [][]byte {
		before := len(f.sent())
		m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeSummonAnswer)
		m.SetData([]byte{b})
		if err := f.h.handleRezAnswer(f.sess, m); err != nil {
			t.Fatal(err)
		}
		return f.sent()[before:]
	}

	f.p.RezReturn = offer
	sent := answer(0)
	if lastDump(sent) >= 0 || f.p.Debt != 10000 || f.p.Rez.Debt != 10000 || !f.p.Rez.Placed {
		t.Fatalf("the No: dump at %d, debt %d, chance %+v", lastDump(sent), f.p.Debt, f.p.Rez)
	}
	told := false
	for _, d := range sent {
		if opcode(d) == protocol.OpcodeClientMessage && wideText(d[2:]) == "You decline Sloth's resurrection. Your chance of one stays open for 10 more minutes." {
			told = true
		}
	}
	if !told {
		t.Error("the No did not say the chance stays open")
	}

	f.p.RezReturn = offer
	sent = answer(1)
	var debts []uint32
	for _, d := range sent {
		if opcode(d) == protocol.OpcodeExpDebt && len(d) >= 6 {
			debts = append(debts, binary.LittleEndian.Uint32(d[2:]))
		}
	}
	if len(debts) != 1 || debts[0] != 8000 || f.p.Debt != 8000 || f.p.Rez != (entity.RezChance{}) {
		t.Fatalf("the Yes: 0x00D9 %v, debt %d, chance %+v; want 8000 and the chance spent", debts, f.p.Debt, f.p.Rez)
	}
	at := lastDump(sent)
	if at < 0 {
		t.Fatal("the Yes sent no dump")
	}
	if _, world, pos, _ := dumpPlace(t, sent[at]); world != 3 || pos != [3]float32{4791, 106, 4511} {
		t.Errorf("the Yes's dump: world %d at %v, want world 3 over Sloth at (4791, 106, 4511)", world, pos)
	}
	if f.p.HP != 9 || f.p.Power != 88 || f.p.DiedAt != (time.Time{}) {
		t.Errorf("after rez: HP %d, power %d, died %v", f.p.HP, f.p.Power, f.p.DiedAt)
	}
}

// A self rez's question box answered on the wire (0x0035; jibrish, 2026-12-07:
// "Offer way back OR stay, paladins choice"): "Go back to where I died" (0)
// takes the share and travels the paladin to the body, as a town board's way
// back does; "Stay here" (1) takes the share and moves no one; its player
// closing it (255) keeps the debt and the chance. An answer to a box no
// longer waiting does nothing.
func TestASelfRezBoxAnsweredOnTheWire(t *testing.T) {
	for _, c := range []struct {
		option byte
		moved  bool
		debt   int
	}{{0, true, 800}, {1, false, 800}, {255, false, 1000}} {
		tw := newTalkWorld(t, 25403, 15725)
		now := time.Now()
		const box = 0x67000005
		tw.p.Debt = 1000
		tw.p.Rez = entity.RezChance{Debt: 1000, Until: now.Add(10 * time.Minute), Placed: true, X: 1000, Y: 60, Z: 2000}
		tw.p.RezReturn = entity.RezReturn{Kind: entity.RezBack, X: 1000, Y: 60, Z: 2000, Until: now.Add(time.Minute), Caster: "Talker",
			CasterID: tw.p.ServerID, Spell: "Faith's Revival", Pct: 20, At: now, Choice: true, Box: box, Asked: now.Add(-5 * time.Second)}
		tw.pick(box, c.option)
		moved := tw.p.X == 1000 && tw.p.Y == 60 && tw.p.Z == 2000
		if moved != c.moved || tw.p.Debt != c.debt || tw.p.RezReturn.Choice {
			t.Errorf("answer %d: moved %v (want %v) to (%.0f, %.0f, %.0f), debt %d (want %d), offer %+v",
				c.option, moved, c.moved, tw.p.X, tw.p.Y, tw.p.Z, tw.p.Debt, c.debt, tw.p.RezReturn)
		}
		if kept := tw.p.Rez.Debt == 1000 && tw.p.Rez.Placed; kept != (c.option == 255) {
			t.Errorf("answer %d: chance %+v", c.option, tw.p.Rez)
		}
		tw.p.X, tw.p.Y, tw.p.Z = 25403, 54, 15725
		tw.pick(box, 0)
		if tw.p.X == 1000 || tw.p.Debt != c.debt {
			t.Errorf("answer %d: a second answer to the same box did something: at %.0f, debt %d", c.option, tw.p.X, tw.p.Debt)
		}
	}
}
