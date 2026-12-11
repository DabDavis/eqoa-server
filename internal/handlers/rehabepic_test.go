package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// The swap tests' records: a warrior's two epics share their ability menu.
const (
	eqGood, eqEvil, eqPaladin   = 8101, 8102, 8103
	esCry, esBellow, esPunt     = 8201, 8202, 8203
	esFire, esForeign           = 8204, 8206
	eiChest, eiSword, epicPrice = 8301, 8302, 5_000_000
)

// newEpicSwapFixture is the rehabilitators' fixture with the swap on and the
// warrior's good epic done: the Cry taken and known, the chest taken and held.
func newEpicSwapFixture(t *testing.T) *rehabFixture {
	t.Helper()
	SetEpicAbilitySwap(true)
	t.Cleanup(func() { SetEpicAbilitySwap(false) })
	f := newRehabFixture(t)
	for id, name := range map[int]string{esCry: "Rally Cry", esBellow: "Invigorating Bellow", esPunt: "Great Punt",
		esFire: "Merciless Inferno", esForeign: "Diamond Barrier"} {
		f.spell(id, name)
	}
	f.item(eiChest, "Epic Chestplate", 5, 4, 1)
	f.item(eiSword, "Epic Sword", 5, 12, 1)
	f.item(database.RoseOfRenewal, "rose of renewal", 759960290, -1, 1)
	abilities := choice(fmt.Sprintf("Rally Cry=%d:", esCry), fmt.Sprintf("Invigorating Bellow=%d:", esBellow),
		fmt.Sprintf("Great Punt=%d:", esPunt), fmt.Sprintf("Merciless Inferno=%d:", esFire))
	gear := choice(fmt.Sprintf("The Chestplate=:%d", eiChest), fmt.Sprintf("The Sword=:%d", eiSword))
	f.quest(eqGood, "60/good-tank/reward-warrior", "Ediopolus", abilities, gear)
	f.quest(eqEvil, "60/evil-tank/reward-warrior", "Ediopolus", abilities, gear)
	f.quest(eqPaladin, "60/good-tank/reward-paladin", "Ediopolus", choice(fmt.Sprintf("Diamond Barrier=%d:", esForeign),
		fmt.Sprintf("Great Punt=%d:", esPunt)))
	f.exec(`UPDATE queststeps SET choices=json_set(choices, '$.options[0].for', 'mixed', '$.options[1].for', 'mixed',
		'$.options[2].for', 'all', '$.options[3].for', 'mixed') WHERE questid IN (?,?) AND step=1`, eqGood, eqEvil)
	f.done(eqGood, "1:0, 2:0")
	f.know(esCry)
	f.own(eiChest, 1, -1, 0)
	f.reloadQuests()
	return f
}

func (f *rehabFixture) reloadQuests() {
	f.t.Helper()
	if msg := f.qe.ReloadQuests(); !strings.HasPrefix(msg, "at once") {
		f.t.Fatalf("reload: %s", msg)
	}
	f.qe.ReloadCharacter(f.sid)
}

// epic talks to Anja and answers to her level 60 epic ability: what was sent.
func (f *rehabFixture) epic() []string {
	f.t.Helper()
	m := f.talk()
	if _, a := asked(m); len(a) < 2 || a[1] != rehabEpicMenuAnswer {
		f.t.Fatalf("the menu: %q", m)
	}
	m = f.pick(1)
	// the answer says how many free swaps are left, as the rows have it
	var used, bonus, free int
	f.db.QueryRow(`SELECT used, bonus FROM charresets WHERE serverid = ? AND kind = 'epic'`, f.sid).Scan(&used, &bonus)
	f.db.QueryRow(`SELECT value FROM rehabsettings WHERE setting = 'free_epic'`).Scan(&free)
	left := fmt.Sprintf("%d free swaps left", free+bonus-used)
	if free+bonus-used == 1 {
		left = "1 free swap left"
	}
	if q, a := asked(m); q != rehabEpicAskKind || strings.Join(a, "|") != "A path|My level 60 epic ability ("+left+")" {
		f.t.Fatalf("which kind (%s): %q", left, m)
	}
	return f.pick(1)
}

// answer answers the last question by its words.
func (f *rehabFixture) answer(label string) []string {
	f.t.Helper()
	_, a := asked(f.last)
	for i, l := range a {
		if l == label {
			return f.pick(byte(i))
		}
	}
	f.t.Fatalf("no answer %q in %q", label, f.last)
	return nil
}

// epicState is everything a swap may change, as one string.
func (f *rehabFixture) epicState() string {
	f.t.Helper()
	var book []string
	for _, id := range []int{esCry, esBellow, esPunt, esFire, esForeign} {
		if f.knows(id) {
			book = append(book, fmt.Sprint(id))
		}
	}
	mem := ""
	f.qe.mu.Lock()
	for _, id := range []int{eqGood, eqEvil} {
		if cq := f.qe.charLocked(f.sid).quests[id]; cq != nil {
			mem += "[" + cq.Picks + "]"
		}
	}
	f.qe.mu.Unlock()
	used, paid := f.counts(database.ResetEpic)
	return fmt.Sprintf("book %s good %q evil %q memory %s used %d paid %d purse %d roses %d chest %d sword %d",
		strings.Join(book, ","), f.picks(eqGood), f.picks(eqEvil), mem, used, paid, f.purseNow(), f.held(database.RoseOfRenewal),
		f.held(eiChest), f.held(eiSword))
}

func (f *rehabFixture) wantState(what, want string) {
	f.t.Helper()
	if got := f.epicState(); got != want {
		f.t.Fatalf("%s:\n got %s\nwant %s", what, got, want)
	}
}

// useFree marks the two free swaps used.
func (f *rehabFixture) useFree() {
	f.t.Helper()
	f.exec(`INSERT INTO charresets (serverid, kind, used) VALUES (?, 'epic', 2)`, f.sid)
}

// With the switch off nothing is offered: the menu says as it did and its
// path answer asks the paths at once.
func TestRehabEpicOffAsBefore(t *testing.T) {
	f := newEpicSwapFixture(t)
	SetEpicAbilitySwap(false)
	if _, a := asked(f.talk()); a[1] != "Choose a path again" {
		t.Fatalf("the menu: %q", a)
	}
	if m := f.pick(1); !rehabSays(m, rehabNoPath) || boxID(m) != 0 {
		t.Fatalf("the path answer: %q", m)
	}
}

// A character with no level 60 epic's ability, or with only another class's,
// sees the menu as it was, the switch on.
func TestRehabEpicOnlyForItsTaker(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.exec(`DELETE FROM charquests WHERE serverid = ?`, f.sid)
	f.done(eqPaladin, "1:0")
	f.know(esForeign)
	f.qe.ReloadCharacter(f.sid)
	if _, a := asked(f.talk()); a[1] != "Choose a path again" {
		t.Fatalf("another class's epic: %q", a)
	}
	// its own, the ability not taken yet (step 1 to do)
	f.exec(`INSERT INTO charquests (serverid, questid, step) VALUES (?, ?, 1)`, f.sid, eqGood)
	f.qe.ReloadCharacter(f.sid)
	if _, a := asked(f.talk()); a[1] != "Choose a path again" {
		t.Fatalf("an ability not taken yet: %q", a)
	}
	// the control: taken, the weapon still to choose
	f.exec(`UPDATE charquests SET step = 2, picks = '1:0' WHERE questid = ?`, eqGood)
	f.qe.ReloadCharacter(f.sid)
	if _, a := asked(f.talk()); a[1] != rehabEpicMenuAnswer {
		t.Fatalf("the control: %q", a)
	}
}

// Two free swaps, each said and counted, taking no tunar and no rose the
// character has; then each costs a rose or 5,000,000 tunar, as it picks. The
// gear and its pick never move.
func TestRehabEpicTwoFreeThenPaid(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.purse(epicPrice + 7)
	f.own(database.RoseOfRenewal, 1, -1, 0)

	m := f.epic()
	if !rehabSays(m, "You have 2 free swaps left for your epic ability. After that, each costs a rose of renewal or 5,000,000 tunar.") {
		t.Fatalf("the first's words: %q", m)
	}
	if q, a := asked(m); q != "What will you take instead of Rally Cry?" ||
		strings.Join(a, "|") != "Invigorating Bellow|Great Punt|Merciless Inferno" {
		t.Fatalf("the others: %q %q", q, a)
	}
	m = f.answer("Invigorating Bellow")
	if !rehabSays(m, "Rally Cry will leave your book, and Invigorating Bellow will enter it.") {
		t.Fatalf("what changes: %q", m)
	}
	if q, a := asked(m); q != "Shall I make the change? It uses 1 free swap, and you have 2 free swaps left." || strings.Join(a, "|") != "Yes, change it.|Not now." {
		t.Fatalf("the question: %q %q", q, a)
	}
	before := f.epicState()
	f.answer("Not now.") // the control
	f.wantState("Not now.", before)

	f.epic()
	f.answer("Invigorating Bellow")
	m = f.answer("Yes, change it.")
	f.wantState("the first", fmt.Sprintf(`book %d good "1:1, 2:0" evil "" memory [1:1, 2:0] used 1 paid 0 purse 5000007 roses 1 chest 1 sword 0`, esBellow))
	if !rehabSays(m, "It is done. Your epic ability is Invigorating Bellow now. That used 1 free swap. You have 1 free swap left.") {
		t.Errorf("the first's end: %q", m)
	}
	if countOp(m, uint16(protocol.OpcodeAbilityRemove)) != 1 || countOp(m, 0x00B3) != 1 {
		t.Errorf("the client was told %q", m)
	}

	if m = f.epic(); !rehabSays(m, "You have 1 free swap left") {
		t.Fatalf("the second's words: %q", m)
	}
	m = f.answer("Merciless Inferno")
	if q, _ := asked(m); q != "Shall I make the change? It uses 1 free swap, and you have 1 free swap left." {
		t.Fatalf("the second's question: %q", q)
	}
	m = f.answer("Yes, change it.")
	f.wantState("the second", fmt.Sprintf(`book %d good "1:3, 2:0" evil "" memory [1:3, 2:0] used 2 paid 0 purse 5000007 roses 1 chest 1 sword 0`, esFire))
	if countOp(m, 0x00B3) != 1 || !rehabSays(m, "That used 1 free swap. You have 0 free swaps left.") {
		t.Errorf("the second's end: %q", m)
	}

	// the third costs: both ways offered, the rose picked, the tunar kept
	if m = f.epic(); !rehabSays(m, "You have 0 free swaps left for your epic ability. Each swap now costs a rose of renewal or 5,000,000 tunar.") {
		t.Fatalf("the third's words: %q", m)
	}
	m = f.answer("Great Punt")
	if q, a := asked(m); q != "How will you pay for the change? You have 0 free swaps left." ||
		strings.Join(a, "|") != "Give a rose of renewal|Pay 5,000,000 tunar|Not now." {
		t.Fatalf("how to pay: %q %q", q, a)
	}
	m = f.answer("Give a rose of renewal")
	f.wantState("the third", fmt.Sprintf(`book %d good "1:2, 2:0" evil "" memory [1:2, 2:0] used 2 paid 1 purse 5000007 roses 0 chest 1 sword 0`, esPunt))
	if !rehabSays(m, "You gave up a rose of renewal. You have 0 free swaps left.") || !hasMsg(m, "take:1*1") {
		t.Errorf("the rose: %q", m)
	}
	if countOp(m, uint16(protocol.OpcodeAbilityRemove)) != 1 {
		t.Errorf("the old spell leaves the client's book: %q", m)
	}

	// the fourth: only the tunar left to pay with
	f.epic()
	m = f.answer("Rally Cry")
	if _, a := asked(m); strings.Join(a, "|") != "Pay 5,000,000 tunar|Not now." {
		t.Fatalf("only tunar: %q", a)
	}
	m = f.answer("Pay 5,000,000 tunar")
	f.wantState("the fourth", fmt.Sprintf(`book %d good "1:0, 2:0" evil "" memory [1:0, 2:0] used 2 paid 2 purse 7 roses 0 chest 1 sword 0`, esCry))
	if !rehabSays(m, "You paid 5,000,000 tunar. You have 0 free swaps left.") {
		t.Errorf("the tunar: %q", m)
	}

	// the fifth: neither
	m = f.epic()
	if !rehabSays(m, "Carry one or the other, then ask me again.") || boxID(m) != 0 {
		t.Fatalf("neither way to pay: %q", m)
	}
}

// A tunar short is refused; a rose in the bank, and a Rose of Rehabilitation,
// do not pay. The control is a rose in the pack, with an empty purse.
func TestRehabEpicWhatPays(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.useFree()
	f.purse(epicPrice - 1)
	f.own(database.RoseOfRehabilitation, 1, -1, 0)
	f.own(database.RoseOfRenewal, 1, -1, 1)
	if m := f.epic(); !rehabSays(m, rehabEpicCannotPay) || boxID(m) != 0 {
		t.Fatalf("a tunar short, the rose banked: %q", m)
	}
	f.purse(0)
	f.exec(`UPDATE charinventory SET location = 0, listnumber = 9 WHERE serverid = ? AND patternid = ?`, f.sid, database.RoseOfRenewal)
	f.lists()
	f.epic()
	m := f.answer("Great Punt")
	if _, a := asked(m); strings.Join(a, "|") != "Give a rose of renewal|Not now." {
		t.Fatalf("the control: %q", a)
	}
	f.answer("Give a rose of renewal")
	if f.held(database.RoseOfRenewal) != 0 || f.held(database.RoseOfRehabilitation) != 1 || !f.knows(esPunt) {
		t.Error("the control's rose was not what paid")
	}
}

// A database that refuses any part of the swap takes nothing, however it is
// paid for: the book, the pick (in the row and in memory), the count, the
// purse and the rose are as they were. The control: with the fault gone, the
// same swap is done.
func TestRehabEpicFailureTakesNothing(t *testing.T) {
	faults := map[string]string{
		"spell out": `BEFORE DELETE ON spells`,
		"spell in":  `BEFORE INSERT ON spells`,
		"pick":      `BEFORE UPDATE ON charquests`,
		"count":     `BEFORE INSERT ON charresets`,
		"rose":      `BEFORE DELETE ON charinventory`,
		"purse":     `BEFORE UPDATE OF tunar ON characters`,
	}
	for _, way := range []string{"Yes, change it.", "Give a rose of renewal", "Pay 5,000,000 tunar"} {
		for name, when := range faults {
			if (name == "rose" && way != "Give a rose of renewal") || name == "purse" {
				continue // not written; the purse's fault is below
			}
			t.Run(way+" "+name, func(t *testing.T) {
				f := newEpicSwapFixture(t)
				f.purse(epicPrice)
				f.own(database.RoseOfRenewal, 1, -1, 0)
				if way != "Yes, change it." {
					f.useFree()
				}
				before := f.epicState()
				f.exec(`CREATE TRIGGER fault ` + when + ` BEGIN SELECT RAISE(ABORT, 'fault'); END`)
				f.epic()
				f.answer("Great Punt")
				m := f.answer(way)
				if !rehabSays(m, rehabTrouble) || countOp(m, 0x00B3) != 0 || countOp(m, uint16(protocol.OpcodeAbilityRemove)) != 0 {
					t.Fatalf("the client was told: %q", m)
				}
				f.wantState("after the fault", before)
				f.exec(`DROP TRIGGER fault`)
				f.epic()
				f.answer("Great Punt")
				f.answer(way)
				if f.knows(esCry) || !f.knows(esPunt) || f.epicState() == before {
					t.Fatalf("the control: %s", f.epicState())
				}
			})
		}
	}
	t.Run("the purse's row", func(t *testing.T) {
		f := newEpicSwapFixture(t)
		f.purse(epicPrice)
		f.useFree()
		before := f.epicState()
		f.exec(`CREATE TRIGGER fault ` + faults["purse"] + ` WHEN NEW.tunar < OLD.tunar BEGIN SELECT RAISE(ABORT, 'fault'); END`)
		f.epic()
		f.answer("Great Punt")
		f.answer("Pay 5,000,000 tunar")
		f.wantState("after the fault", before)
	})
}

// What moved since the question charges nothing: a free swap gone or a price
// changed is asked again on its new terms, a rose gone, the tunar spent and
// the old ability gone are refused.
func TestRehabEpicMovedSinceAsked(t *testing.T) {
	t.Run("the free ones gone", func(t *testing.T) {
		f := newEpicSwapFixture(t)
		f.purse(epicPrice)
		f.epic()
		f.answer("Great Punt")
		f.useFree()
		before := f.epicState()
		m := f.answer("Yes, change it.")
		if q, a := asked(m); q != rehabEpicAskPay || a[0] != "Pay 5,000,000 tunar" {
			t.Fatalf("not asked again: %q", m)
		}
		f.wantState("asked again", before)
	})
	t.Run("the price changed", func(t *testing.T) {
		f := newEpicSwapFixture(t)
		f.purse(epicPrice)
		f.useFree()
		f.epic()
		f.answer("Great Punt")
		f.exec(`UPDATE rehabsettings SET value = 3000000 WHERE setting = 'price_epic'`)
		before := f.epicState()
		m := f.answer("Pay 5,000,000 tunar")
		if _, a := asked(m); len(a) == 0 || a[0] != "Pay 3,000,000 tunar" {
			t.Fatalf("not asked again: %q", m)
		}
		f.wantState("asked again", before)
		f.answer("Pay 3,000,000 tunar") // the control
		if f.purseNow() != 2_000_000 || !f.knows(esPunt) {
			t.Errorf("the new price: %s", f.epicState())
		}
	})
	t.Run("the rose gone", func(t *testing.T) {
		f := newEpicSwapFixture(t)
		f.useFree()
		f.own(database.RoseOfRenewal, 1, -1, 0)
		f.epic()
		f.answer("Great Punt")
		f.exec(`DELETE FROM charinventory WHERE patternid = ?`, database.RoseOfRenewal)
		before := f.epicState()
		if m := f.answer("Give a rose of renewal"); !rehabSays(m, rehabEpicNoRose) {
			t.Fatalf("%q", m)
		}
		f.wantState("refused", before)
	})
	t.Run("the tunar spent", func(t *testing.T) {
		f := newEpicSwapFixture(t)
		f.useFree()
		f.purse(epicPrice)
		f.epic()
		f.answer("Great Punt")
		f.purse(epicPrice - 1)
		before := f.epicState()
		if m := f.answer("Pay 5,000,000 tunar"); !rehabSays(m, "That costs 5,000,000 tunar, and you carry 4,999,999 tunar.") {
			t.Fatalf("%q", m)
		}
		f.wantState("refused", before)
	})
	t.Run("an old box", func(t *testing.T) {
		f := newEpicSwapFixture(t)
		f.epic()
		m := f.answer("Great Punt")
		id := boxID(m)
		f.answer("Yes, change it.")
		after := f.epicState()
		f.tw.pick(id, 0) // the same yes twice
		if m := questMsgs(f.tw.s); len(m) != 0 {
			t.Errorf("the second yes: %q", m)
		}
		f.wantState("the second yes", after)
	})
}

// An ability the book no longer holds cannot be swapped, so a swap never
// teaches one to a character whose epic's is not there. The control is
// TestRehabEpicTwoFreeThenPaid's, which holds it.
func TestRehabEpicNeedsTheOldAbility(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.exec(`DELETE FROM spells WHERE serverid = ?`, f.sid)
	before := f.epicState()
	m := f.epic()
	if !rehabSays(m, "Your book does not hold Rally Cry, so I cannot change it. Ask a guide.") || boxID(m) != 0 {
		t.Fatalf("%q", m)
	}
	f.wantState("refused", before)
}

// Two epics done: which ability is asked, and one the other epic gave is not
// offered, so a swap never ends with fewer.
func TestRehabEpicTwoEpics(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.done(eqEvil, "1:1, 2:1")
	f.know(esBellow)
	f.qe.ReloadCharacter(f.sid)
	m := f.epic()
	if q, a := asked(m); q != rehabEpicAskWhich || strings.Join(a, "|") != "Rally Cry|Invigorating Bellow" {
		t.Fatalf("which ability: %q %q", q, a)
	}
	m = f.answer("Invigorating Bellow")
	if _, a := asked(m); strings.Join(a, "|") != "Great Punt|Merciless Inferno" {
		t.Fatalf("the others, less the one known: %q", a)
	}
	f.answer("Great Punt")
	f.answer("Yes, change it.")
	f.wantState("the evil epic's", fmt.Sprintf(`book %d,%d good "1:0, 2:0" evil "1:2, 2:1" memory [1:0, 2:0][1:2, 2:1] used 1 paid 0 purse 0 roses 0 chest 1 sword 0`,
		esCry, esPunt))
}

// A second epic that gave the same ability keeps it in the book; one whose
// pick was not kept, and which the book says nothing of, does not (else the
// swap would add an ability and take none).
func TestRehabEpicSecondEpicKeepsOnlyItsPick(t *testing.T) {
	t.Run("the same pick", func(t *testing.T) {
		f := newEpicSwapFixture(t)
		f.done(eqEvil, "1:0, 2:1")
		f.qe.ReloadCharacter(f.sid)
		f.epic()
		f.pick(0)
		m := f.answer("Great Punt")
		if !rehabSays(m, "Great Punt will enter your book.") || rehabSays(m, "will leave") {
			t.Fatalf("what changes: %q", m)
		}
		f.answer("Yes, change it.")
		if !f.knows(esCry) || !f.knows(esPunt) {
			t.Error("two epics' worth of abilities, yet one")
		}
	})
	t.Run("no pick kept", func(t *testing.T) {
		f := newEpicSwapFixture(t)
		f.done(eqEvil, "")
		f.qe.ReloadCharacter(f.sid)
		f.epic()
		f.answer("Great Punt")
		f.answer("Yes, change it.")
		if f.knows(esCry) || !f.knows(esPunt) {
			t.Error("the old ability stayed for an epic that kept no pick")
		}
	})
}

// A pick that was not kept is read off the book, and kept from the swap on.
func TestRehabEpicInferredPick(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.exec(`UPDATE charquests SET picks = '' WHERE questid = ?`, eqGood)
	f.qe.ReloadCharacter(f.sid)
	if q, _ := asked(f.epic()); q != "What will you take instead of Rally Cry?" {
		t.Fatalf("the pick read off the book: %q", q)
	}
	f.answer("Great Punt")
	f.answer("Yes, change it.")
	if f.knows(esCry) || !f.knows(esPunt) || f.picks(eqGood) != "1:2" {
		t.Error(f.epicState())
	}
}

// The GMs' settings and what they give a character count at once.
func TestRehabEpicGMsSettings(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.exec(`INSERT INTO charresets (serverid, kind, used, bonus) VALUES (?, 'epic', 2, 1)`, f.sid)
	if m := f.epic(); !rehabSays(m, "You have 1 free swap left") {
		t.Fatalf("a free swap given: %q", m)
	}
	f.exec(`UPDATE rehabsettings SET value = 4 WHERE setting = 'free_epic'`)
	if m := f.epic(); !rehabSays(m, "You have 3 free swaps left") {
		t.Fatalf("four free: %q", m)
	}
}

// The paths stay free behind the new question, and count apart from the
// swaps.
func TestRehabEpicPathsStillFree(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.useFree()
	f.spell(spRoar, "Roar")
	f.spell(spStrength, "Pillar of Strength")
	f.quest(qL30, "30,40,49/group-5-evil/L30-warrior", "Warlord Honan", choice(fmt.Sprintf("Roar=%d:", spRoar), fmt.Sprintf("Pillar of Strength=%d:", spStrength)))
	f.done(qL30, "1:0")
	f.know(spRoar)
	f.reloadQuests()
	f.talk()
	f.pick(1)
	m := f.answer("A path")
	if q, a := asked(m); q != rehabAskPath || strings.Join(a, "|") != "Level 30: Roar" {
		t.Fatalf("the paths: %q %q", q, a)
	}
	f.pick(0)
	f.pick(0)
	f.pick(0)
	if f.knows(spRoar) || !f.knows(spStrength) {
		t.Error("the path was not changed")
	}
	if u, p := f.counts(database.ResetEpic); u != 2 || p != 0 {
		t.Errorf("a path's change counted as a swap: used %d paid %d", u, p)
	}
	if u, p := f.counts(database.ResetPath); u != 1 || p != 0 {
		t.Errorf("the path: used %d paid %d", u, p)
	}
}

// No swap while a cast is on its way (it would land after and put back what
// the swap ended). Once it has landed the swap is done, and the ability cast,
// swapped away and back, is still within its recast: a swap and back readies
// nothing.
func TestRehabEpicWaitsForACastAndKeepsItsRecast(t *testing.T) {
	f := newEpicSwapFixture(t)
	f.exec(`UPDATE spellpattern SET recast = 600, scope = 0, casttime = 1 WHERE spellid = ?`, esCry)
	cast := func() bool {
		t.Helper()
		book, err := f.book.GetCharacterSpells(f.sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range book {
			if e.Pattern.SpellID == esCry {
				spell := entity.SpellOf(&e.Pattern, e.AddedOrder, "Self, Increase STR by 5, 30min", 0)
				return f.tw.w.StartCast(f.tw.s, spell, 0xFFFFFFFF, time.Now())
			}
		}
		t.Fatal("the book holds no Rally Cry")
		return false
	}
	f.tw.p.Power, f.tw.p.MaxPower = 1000, 1000
	if !cast() {
		t.Fatal("Rally Cry was not cast")
	}
	questMsgs(f.tw.s)
	f.epic()
	f.answer("Great Punt")
	before := f.epicState()
	if m := f.answer("Yes, change it."); !rehabSays(m, rehabEpicCasting) {
		t.Fatalf("casting: %q", m)
	}
	f.wantState("casting", before)

	f.tw.p.Casting = nil // landed
	f.epic()
	f.answer("Great Punt")
	f.answer("Yes, change it.")
	f.epic()
	f.answer("Rally Cry")
	f.answer("Yes, change it.")
	if !f.knows(esCry) || f.knows(esPunt) {
		t.Fatalf("there and back: %s", f.epicState())
	}
	if cast() {
		t.Error("Rally Cry given back was cast within its recast")
	}
	// the control: its recast over, it is cast
	f.tw.p.Lockouts = nil
	if !cast() {
		t.Error("the control: Rally Cry was not cast once its recast was over")
	}
}

// A full book accepts an eligible replacement in the freed display slot.
func TestRehabEpicBookRoom(t *testing.T) {
	f := newEpicSwapFixture(t)
	for id := 20000; id < 20251; id++ { // 252 in all, the Cry first
		f.spell(id, fmt.Sprintf("Filler %d", id))
		f.know(id)
	}
	// the Cry at the last index, so that its place is the one freed
	f.exec(`UPDATE spells SET addedorder = addedorder - 1 WHERE serverid = ?`, f.sid)
	f.exec(`UPDATE spells SET addedorder = 251 WHERE serverid = ? AND spellid = ?`, f.sid, esCry)
	m := f.epic()
	if _, a := asked(m); strings.Join(a, "|") != "Invigorating Bellow|Great Punt|Merciless Inferno" {
		t.Fatalf("the ones with room: %q", m)
	}
	f.answer("Great Punt")
	f.answer("Yes, change it.")
	if f.knows(esCry) || !f.knows(esPunt) {
		t.Error("one out and one in did not fit")
	}
}

// Every word of the swap fits CLIENT's boxes.
func TestRehabEpicWordsFit(t *testing.T) {
	for _, q := range []string{rehabEpicAskKind, rehabEpicAskWhich, rehabEpicAskPay,
		fmt.Sprintf(rehabEpicAskFree, swapsText(database.MaxRehabValue))} {
		if len(q) > questAskChars {
			t.Errorf("%q is %d characters: a question shows %d", q, len(q), questAskChars)
		}
	}
	for _, a := range []string{rehabEpicMenuAnswer, rehabEpicPathAnswer, rehabEpicPayRose,
		fmt.Sprintf(rehabEpicAnswerLeft, swapsText(database.MaxRehabValue)),
		fmt.Sprintf(rehabEpicPayTunar, tunarText(database.MaxRehabValue))} {
		if len(a) > questAnswerChars {
			t.Errorf("%q is %d characters: an answer shows %d", a, len(a), questAnswerChars)
		}
	}
}
