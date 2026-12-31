package handlers

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

func crapsShown(msgs [][]byte, kind byte) [][]byte {
	var out [][]byte
	for _, m := range msgs {
		if len(m) > 3 && protocol.GameOpcode(binary.LittleEndian.Uint16(m)) == protocol.OpcodeCrapsData && m[2] == kind {
			out = append(out, m)
		}
	}
	return out
}

// A client that draws the dice is told the tables and each roll, just as it
// was kept; the box waits for the dice to lie. One that does not is told as
// before, and sooner.
func TestCrapsTheDiceAreShown(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	h := NewCrapsShowHandler()
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCraps)
	msg.SetData([]byte{1})
	if crapsSuspense(f.tw.s, f.c.table("Sevens Marlowe")) != diceSuspense {
		t.Error("a client that draws no dice waits for them")
	}
	if err := h.HandleCraps(f.tw.s, msg); err != nil {
		t.Fatal(err)
	}
	tables := crapsShown(f.tw.taken(), 1)
	if len(tables) != 1 || tables[0][3] != 1 || string(tables[0][5:16]) != "Craps Table" || len(tables[0]) != 5+11+16 {
		t.Fatalf("% x", tables)
	}
	if crapsSuspense(f.tw.s, f.c.table("Sevens Marlowe")) != crapsShowTime {
		t.Error("the box does not wait for the dice")
	}
	box, answers := f.bet("250 tunar", "Pass line")
	f.hold = true
	f.dice = []int{2, 6}
	f.tw.pick(box, 0)
	_ = answers
	rolls := crapsShown(f.tw.taken(), 2)
	if len(rolls) != 1 {
		t.Fatalf("%d rolls shown", len(rolls))
	}
	b := rolls[0][3:]
	str := func() string { n := int(b[0]); s := string(b[1 : 1+n]); b = b[1+n:]; return s }
	u32 := func() uint32 { v := binary.LittleEndian.Uint32(b); b = b[4:]; return v }
	if name := str(); name != "Craps Table" {
		t.Errorf("the table %q", name)
	}
	b = b[1:]
	if x := math.Float32frombits(u32()); x != f.tw.p.X {
		t.Errorf("the shooter at %v", x)
	}
	u32()
	u32()
	if u32() != f.tw.p.CharServerID || str() != "Talker" || b[0] != 2 || b[1] != 6 {
		t.Errorf("the roll % x", b)
	}
	b = b[2:]
	u32() // the seed
	if bet := b[0]; bet != 0 {
		t.Errorf("bet %d", bet)
	}
	b = b[1:]
	if stake := u32(); stake != 250 || b[0] != 0 || b[1] != 8 {
		t.Errorf("stake %d, point % x", stake, b[:2])
	}
	b = b[2:]
	if pays := u32(); pays != 0 || b[0] != 0 || binary.LittleEndian.Uint16(b[1:]) != 2600 || len(b) != 3 {
		t.Errorf("pays %d, % x", pays, b)
	}
	f.held[0]()
	f.heard()
	// one that stopped is told nothing, nor one too far off
	msg.SetData([]byte{0})
	h.HandleCraps(f.tw.s, msg)
	f.hold = false
	_, box, _ = f.talkTo(f.dealer)
	f.tw.pick(box, 0)
	if n := len(crapsShown(f.tw.taken(), 2)); n != 0 {
		t.Errorf("%d rolls shown to one who stopped", n)
	}
	// a GM's change of the tables is told, and only a change
	msg.SetData([]byte{1})
	h.HandleCraps(f.tw.s, msg)
	f.tw.taken()
	f.c.Refresh()
	if n := len(crapsShown(f.tw.taken(), 1)); n != 0 {
		t.Errorf("told %d times of no change", n)
	}
	f.exec(`UPDATE crapstables SET table_npc = 'Other Table'`)
	f.c.Refresh()
	if n := len(crapsShown(f.tw.taken(), 1)); n != 1 {
		t.Errorf("told %d times of a change", n)
	}
}

// /move of the dealer or of his table takes both, each as it stood to the
// other; one /move undo puts both back; and where they cannot stand nothing
// moves. A bet on its point is played on at the new place.
func TestCrapsAGMMovesTheTable(t *testing.T) {
	c, db, _, gs, gp, _ := campWorld(t)
	const dealer, table, other = 7001, 7002, 7003
	for _, r := range []struct {
		id   int64
		name string
		x, z float64
		f    int
	}{{dealer, "Sevens Marlowe", 25300, 15502.35, 128}, {table, "Craps Table", 25300, 15500, 128}, {other, "A Bystander", 25400, 15600, 0}} {
		if _, err := db.Exec(`INSERT INTO npcs (id, npc_name, world, x_coord, y_coord, z_coord, facing, modelid, size, npc_level, npc_type, race, zone)
			VALUES (?, ?, 0, ?, 50, ?, ?, ?, 1.0, 20, 128, '0', 7)`, r.id, r.name, r.x, r.z, r.f, campCreature); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO crapstables (npc) VALUES ('Sevens Marlowe')`); err != nil {
		t.Fatal(err)
	}
	c.gw.LoadNPCs(database.NewNPCStore(db))
	NewCraps(db, c.gw).Start()
	t.Cleanup(func() { crapsGames.Store(nil) })
	at := func(id int64) [4]float64 {
		r := npcRowMap(t, db, id)
		return [4]float64{math.Round(r["x_coord"].(float64)*100) / 100, r["y_coord"].(float64), math.Round(r["z_coord"].(float64)*100) / 100, float64(r["facing"].(int64))}
	}
	was := [2][4]float64{at(dealer), at(table)}
	if _, err := db.Exec(`INSERT INTO crapsrounds (serverid, npc, bet, stake, point) VALUES (77, 'sevens marlowe', 'pass', 50, 6)`); err != nil {
		t.Fatal(err)
	}
	for _, target := range []int64{table, dealer} {
		// a quarter turn, to another place
		targetAs(gp, entity.EntityID(target), 100300, gs)
		stand(c, gp, 25500, 51, 15500, 3*math.Pi/2)
		c.say(gs, "/move")
		if l := gmReplies(t, gs); !hasLine(l, "here together.") || !hasLine(l, "/move undo puts both back") {
			t.Fatalf("%q", l)
		}
		d, tb := at(dealer), at(table)
		if target == table && (tb != [4]float64{25500, 51, 15500, 192} || d != [4]float64{25502.35, 51, 15500, 192}) ||
			target == dealer && (d != [4]float64{25500, 51, 15500, 192} || tb != [4]float64{25497.65, 51, 15500, 192}) {
			t.Errorf("moved by %d: dealer %v, table %v", target, d, tb)
		}
		for _, id := range []int64{dealer, table} {
			if st, ok := c.gw.NPCStateOf(entity.EntityID(id)); !ok || math.Abs(float64(st.X)-at(id)[0]) > 0.01 {
				t.Errorf("%d in the world: %+v", id, st)
			}
		}
		if r, _ := db.CrapsRoundOf(77); r == nil || r.Point != 6 {
			t.Errorf("the bet on the table: %+v", r)
		}
		c.say(gs, "/move undo")
		if l := gmReplies(t, gs); !hasLine(l, "back where it stood") || !hasLine(l, "too.") {
			t.Errorf("%q", l)
		}
		if at(dealer) != was[0] || at(table) != was[1] {
			t.Errorf("put back: dealer %v, table %v", at(dealer), at(table))
		}
		c.say(gs, "/move undo")
		if l := gmReplies(t, gs); !hasLine(l, "You have moved nothing") {
			t.Errorf("a second undo: %q", l)
		}
	}
	refused := func(why string) {
		t.Helper()
		c.say(gs, "/move")
		if l := gmReplies(t, gs); !hasLine(l, why) || at(dealer) != was[0] || at(table) != was[1] {
			t.Errorf("want %q: %q, dealer %v", why, l, at(dealer))
		}
	}
	targetAs(gp, table, 100300, gs)
	stand(c, gp, 25400.5, 50, 15600, 0)
	refused("A Bystander stands there: nothing moved.")
	gp.Flying = true
	refused("land first")
	gp.Flying = false
	c.say(gs, "/move roamer")
	if l := gmReplies(t, gs); !hasLine(l, "do not wander") {
		t.Errorf("%q", l)
	}
	// one of them moved by hand since: nothing is half put back
	stand(c, gp, 25500, 51, 15500, 0)
	c.say(gs, "/move")
	gmReplies(t, gs)
	db.Exec(`UPDATE npcs SET x_coord = 1 WHERE id = ?`, dealer)
	tb := at(table)
	c.say(gs, "/move undo")
	if l := gmReplies(t, gs); !hasLine(l, "is moved or changed since") || at(table) != tb {
		t.Errorf("%q, table %v", l, at(table))
	}
	// the dealer far from his table: each is any NPC again
	c.say(gs, "/move")
	if l := gmReplies(t, gs); !hasLine(l, "Moved Craps Table (row 7002) here") {
		t.Errorf("%q", strings.Join(l, "|"))
	}
}
