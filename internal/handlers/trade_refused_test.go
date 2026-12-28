package handlers

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A trade one side can't take in says whose fault it is (Live petition 7830: "when
// trying to trade another player an item that is lore and they have another of already
// it says "Player does not have enough inventory space""): the side that holds the Lore
// item is sent the client's own line for it (22, word 735), the side with a full pack
// its own (17, word 733), and the other side a line that names it. Nothing moves, and
// the trade stays open. The control: the same Lore item to somebody without one goes over.
func TestATradeRefusedSaysWhoseFaultItIs(t *testing.T) {
	const ring, rock = 900110, 900111
	type sent struct {
		subs  []int
		lines []string
	}
	run := func(t *testing.T, takerHolds bool, takerRocks int) (giver, taker sent, given, took int) {
		db, err := database.NewSQLite(t.TempDir() + "/trade.db")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		inv, patterns := database.NewInventoryStore(db), database.NewItemPatternStore(db)
		for _, p := range []*database.ItemPatternRecord{
			{PatternID: ring, ItemName: "band of one", EquipSlot: 8, MaxHP: 100, MaxStack: 1, ClassUse: 32767, RaceUse: 32767, Rent: 1, Lore: 1},
			{PatternID: rock, ItemName: "rock", EquipSlot: -1, MaxStack: 1, Rent: 1},
		} {
			if err := patterns.UpsertItemPattern(p); err != nil {
				t.Fatal(err)
			}
		}
		add := func(sid uint32, pattern, n int) {
			for i := 0; i < n; i++ {
				if _, err := inv.AddCharItem(sid, pattern, 1, 100, 0, 0); err != nil {
					t.Fatal(err)
				}
			}
		}
		add(11, ring, 1)
		if takerHolds {
			add(12, ring, 1)
		}
		add(12, rock, takerRocks)
		w, sm := entity.NewWorld(), session.NewManager()
		w.SessionManager = sm
		join := func(port int, sid uint32, name string, x float32) *session.Session {
			s := sm.CreateSession(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 21), Port: port}, uint32(port), uint32(port), uint16(port), 2, true)
			s.SetAccountID(int(sid))
			s.SetInGame(true)
			s.SetCharacterInWorld(true)
			s.UpdateActivity()
			w.CreatePlayer(s, &database.CharacterRecord{ServerID: sid, CharName: name, AccountID: int(sid), Level: 10, X: x, Y: 54, Z: 100})
			rows, err := inv.GetCharacterItems(sid)
			if err != nil {
				t.Fatal(err)
			}
			s.SetInventoryList(newInvList(rows))
			return s
		}
		aSess, bSess := join(7111, 11, "Giver", 100), join(7112, 12, "Taker", 102)
		h := NewTradeHandler(sm, &NPCWindowHandler{inv: inv})
		h.SetGameWorld(w)
		ui := func(s *session.Session, sub byte, fill func(w *buffer.Writer)) {
			t.Helper()
			b := make([]byte, 64)
			wr := buffer.NewWriter(b)
			wr.WriteByte(sub)
			wr.WriteUint32(0)
			if fill != nil {
				fill(wr)
			}
			if err := h.HandleTradeUI(s, incoming(protocol.OpcodeTradeUI, b[:wr.Position()])); err != nil {
				t.Fatal(err)
			}
		}
		if err := h.HandleTradeRequest(aSess, incoming(protocol.OpcodeTradeRequest, u32b(0x7F000000|uint32(w.SessionPlayer(bSess).ServerID)))); err != nil {
			t.Fatal(err)
		}
		ui(bSess, 2, nil)
		ui(aSess, 3, func(w *buffer.Writer) { w.WriteUint32(0); w.Write7BitEncodedInt64(1) }) // the ring
		before := map[*session.Session]int{aSess: len(queued(aSess, protocol.OpcodeTradeUI)), bSess: len(queued(bSess, protocol.OpcodeTradeUI))}
		ui(aSess, 6, nil)
		ui(bSess, 6, nil)
		said := func(s *session.Session) (out sent) {
			for _, d := range queued(s, protocol.OpcodeTradeUI)[before[s]:] {
				if d[2] != 6 { // the other's accept
					out.subs = append(out.subs, int(d[2]))
				}
			}
			for _, d := range queued(s, protocol.OpcodeColoredChat) {
				out.lines = append(out.lines, wideText(d))
			}
			return out
		}
		mine, _ := inv.GetCharacterItems(11)
		theirs, _ := inv.GetCharacterItems(12)
		return said(aSess), said(bSess), len(mine), len(theirs)
	}
	want := func(t *testing.T, who string, got sent, sub int, line string) {
		t.Helper()
		if fmt.Sprint(got.subs) != fmt.Sprint([]int{sub}) {
			t.Errorf("%s was sent the trade messages %v, want only %d", who, got.subs, sub)
		}
		if line == "" && len(got.lines) != 0 || line != "" && (len(got.lines) != 1 || !strings.Contains(got.lines[0], line)) {
			t.Errorf("%s was told %q, want %q", who, got.lines, line)
		}
	}
	t.Run("lore", func(t *testing.T) {
		giver, taker, mine, theirs := run(t, true, 0)
		want(t, "the taker", taker, 22, "")
		want(t, "the giver", giver, 7, "Trade invalid: Taker already has an offered lore item.")
		if mine != 1 || theirs != 1 {
			t.Errorf("after the refusal the giver holds %d, the taker %d", mine, theirs)
		}
	})
	t.Run("full", func(t *testing.T) {
		giver, taker, mine, theirs := run(t, false, 40)
		want(t, "the taker", taker, 17, "")
		want(t, "the giver", giver, 7, "Trade invalid: Taker doesn't have enough inventory space for that many items.")
		if mine != 1 || theirs != 40 {
			t.Errorf("after the refusal the giver holds %d, the taker %d", mine, theirs)
		}
	})
	t.Run("control", func(t *testing.T) {
		giver, taker, mine, theirs := run(t, false, 0)
		want(t, "the taker", taker, 16, "")
		want(t, "the giver", giver, 16, "")
		if mine != 0 || theirs != 1 {
			t.Errorf("after the trade the giver holds %d, the taker %d", mine, theirs)
		}
	})
}
