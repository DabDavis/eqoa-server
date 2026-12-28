package handlers

import (
	"bytes"
	"encoding/binary"
	"log"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// listAsk is a client's ask to list its group.
func listAsk(note string, seat uint32) []byte {
	b := []byte{groupFinderList, 1, 10, 30}
	for _, s := range []uint32{seat, 0, 0} {
		b = binary.LittleEndian.AppendUint32(b, s)
	}
	return append(b, wide(note, 0)[:4+2*len(note)]...)
}

// A note a player may write is taken; a refused word is not, however it is spelled round,
// nor one past 50 characters or a muted player's.
func TestGroupFinderNotes(t *testing.T) {
	c := newChatWorld(t)
	s, p := c.join(1, "Alice", 1000, 2000, 0)
	p.Level = 20
	shut := false
	h := NewGroupFinderHandler(c.gw, func(*session.Session, *entity.Player, string, string) bool { return !shut })
	send := func(op protocol.GameOpcode, body []byte) {
		t.Helper()
		var err error
		if op == protocol.OpcodeGroupFinder {
			err = h.HandleAnswer(s, groupMsg(op, body))
		} else {
			err = h.HandleAsk(s, groupMsg(op, body))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	lists := func(note string) bool {
		t.Helper()
		send(protocol.OpcodeGroupFinderData, []byte{groupFinderUnlist})
		s.Queue().GetPending()
		send(protocol.OpcodeGroupFinderData, listAsk(note, 1))
		return heardText(t, s, "listed in the group finder")
	}
	if lists("Guk") {
		t.Fatal("a client that never answered the offer listed")
	}
	send(protocol.OpcodeGroupFinder, []byte{1, 0, 0, 0})
	for _, note := range []string{"", "Guk, need a healer!", "LFM Najena 25+ / bring pots", "XP at Highpass (need 2 dps)", "class quest: help us pls",
		"Assist the tank, pass on loot", "Hodstock farm - be chill", "Lvl 45-50 PoSky, 1 shaman or cleric", "need tank/healer ASAP!!", "45s only, no 55+", "1 tank 2 dps 45-55", "Lvl 45 - 55 camp at 5 pm", strings.Repeat("ab ", 16) + "ab"} {
		if !lists(note) {
			t.Errorf("not taken: %q", note)
		}
	}
	for _, note := range []string{"fuck this", "f u c k", "f.u.c.k off", "sh!t group", "$hit", "FUUUCK", "a55hole tank", "5 h 1 t", "a$$hole tank", "f\u00fcck", strings.Repeat("a", 51)} {
		if lists(note) {
			t.Errorf("taken: %q", note)
		}
	}
	// refused, its client is told what stands again
	sent := func() bool { return s.TakeFinderStanding("as it was") }
	sent()
	if sent() {
		t.Fatal("the control: the same standing sent twice")
	}
	if lists("fuck this") || !sent() {
		t.Error("a refused note's client is not told what stands")
	}
	shut = true
	if lists("Guk") {
		t.Error("a muted player's note taken")
	}
	// cut short anywhere: nothing, and no panic
	whole := listAsk("Guk", 1)
	shut = false
	send(protocol.OpcodeGroupFinderData, []byte{groupFinderUnlist})
	s.Queue().GetPending()
	for n := range whole {
		send(protocol.OpcodeGroupFinderData, whole[:n])
	}
	if heardText(t, s, "listed in") {
		t.Error("an ask cut short listed")
	}
}

// The window's asks to look for a group reach the world, cut short they do nothing, and the
// player is told in chat.
func TestGroupFinderLookAsks(t *testing.T) {
	c := newChatWorld(t)
	s, _ := c.join(1, "Alice", 1000, 2000, 0)
	h := NewGroupFinderHandler(c.gw, nil)
	send := func(op protocol.GameOpcode, body ...byte) {
		t.Helper()
		handle := h.HandleAsk
		if op == protocol.OpcodeGroupFinder {
			handle = h.HandleAnswer
		}
		if err := handle(s, groupMsg(op, body)); err != nil {
			t.Fatal(err)
		}
	}
	const data = protocol.OpcodeGroupFinderData
	send(protocol.OpcodeGroupFinder, 1, 0, 0, 0)
	send(data, groupFinderLook)
	if heardText(t, s, "looking for group list") {
		t.Error("cut short, it was taken")
	}
	send(data, groupFinderLook, 0)
	if !heardText(t, s, "You are on the looking for group list") {
		t.Error("not told it is on the list")
	}
	send(data, groupFinderLook, 1)
	if !heardText(t, s, "Auto join is on") {
		t.Error("not told auto join is on")
	}
	send(data, groupFinderInvite, 9, 9, 9, 9)
	if !heardText(t, s, "no longer looking") {
		t.Error("an invitation of no one was not refused")
	}
	send(data, groupFinderLookOff)
	if !heardText(t, s, "You are off the looking for group list") {
		t.Error("not told it is off")
	}
}

// Anything at all sent as an ask, by several players at once, faults nothing.
func TestGroupFinderTakesAnything(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	c := newChatWorld(t)
	h := NewGroupFinderHandler(c.gw, nil)
	var all []*session.Session
	var ids []uint32
	for i, name := range []string{"Alice", "Bob", "Carol", "Dave"} {
		s, p := c.join(i+1, name, 1000, 2000, 0)
		p.Level, p.Class = 20, 3*i
		if err := h.HandleAnswer(s, groupMsg(protocol.OpcodeGroupFinder, []byte{1, 0, 0, 0})); err != nil {
			t.Fatal(err)
		}
		all, ids = append(all, s), append(ids, uint32(p.ServerID))
	}
	rnd := rand.New(rand.NewSource(1))
	for range 20000 {
		body := make([]byte, 1+rnd.Intn(40))
		rnd.Read(body)
		body[0] = byte(rnd.Intn(12))
		if len(body) >= 5 && rnd.Intn(2) == 0 { // a player there is, half the time
			binary.LittleEndian.PutUint32(body[1:], ids[rnd.Intn(4)])
		}
		s := all[rnd.Intn(4)]
		if err := h.HandleAsk(s, groupMsg(protocol.OpcodeGroupFinderData, body)); err != nil {
			t.Fatalf("%x: %v", body, err)
		}
		s.Queue().GetPending()
	}
	if strings.Contains(out.String(), "FAULT") {
		i := strings.Index(out.String(), "FAULT")
		t.Error(out.String()[i:min(i+900, out.Len())])
	}
}

// One the group finder puts in a group loots nothing it killed before: not the corpse, nor
// as a Hardcore character, nor told it is its own; what dies after is its as any member's.
// The controls: one who was at the kill, one who came by an invitation, a corpse anyone's,
// and the same over a restart.
func TestFinderJoinerLootsNoEarlierKill(t *testing.T) {
	c := newChatWorld(t)
	f := NewGroupFinderHandler(c.gw, nil)
	h := NewNPCWindowHandler(nil, nil)
	h.groupIDOf, h.finderJoined = c.gw.GroupIDOf, c.gw.FinderJoinedAt
	var s []*session.Session
	var p []*entity.Player
	for i, name := range []string{"Alice", "Bob", "Carol"} {
		si, pi := c.join(i+1, name, 1000, 2000, 0)
		pi.Level = 20
		if err := f.HandleAnswer(si, groupMsg(protocol.OpcodeGroupFinder, []byte{1, 0, 0, 0})); err != nil {
			t.Fatal(err)
		}
		s, p = append(s, si), append(p, pi)
	}
	seat := func(i int) {
		t.Helper()
		list := listAsk("", 1<<15-1)
		list[1] = 1 // who fits joins at once
		f.HandleAsk(s[0], groupMsg(protocol.OpcodeGroupFinderData, list))
		f.HandleAsk(s[i], groupMsg(protocol.OpcodeGroupFinderData, binary.LittleEndian.AppendUint32([]byte{groupFinderJoin}, uint32(p[0].ServerID))))
		if p[i].GroupID == 0 || p[i].GroupID != p[0].GroupID {
			t.Fatalf("%s not put in the group", p[i].Name)
		}
	}
	kill := func(id entity.EntityID, died time.Time, who ...*entity.Player) {
		k := entity.KillCredit{NPCID: id, Died: died, Group: p[0].GroupID, HCEarned: true, OpenAt: died.Add(6 * time.Minute)}
		for _, w := range who {
			k.Players = append(k.Players, entity.KillPlayer{ServerID: w.CharServerID, Name: w.Name})
		}
		h.heardKillRight(k)
	}
	seat(1)
	before, after := c.gw.FinderJoinedAt(p[1]).Add(-time.Second), c.gw.FinderJoinedAt(p[1]).Add(time.Second)
	kill(1, before, p[0])
	kill(2, after, p[0])
	kill(3, before, p[0], p[1])
	for id, want := range map[entity.EntityID]bool{1: false, 2: true, 3: true} {
		died := after
		if id != 2 {
			died = before
		}
		if got := h.mayLoot(p[1], id, died); got != want {
			t.Errorf("kill %d: the joiner may loot %v, want %v", id, got, want)
		}
		v, ok := h.killRights.Load(id)
		if got := h.hardcoreMayLoot(p[1], v, ok, died); got != want {
			t.Errorf("kill %d, Hardcore: %v, want %v", id, got, want)
		}
		if !h.mayLoot(p[0], id, died) {
			t.Errorf("kill %d: not its killer's", id)
		}
	}
	h.lootNow = func() time.Time { return before.Add(7 * time.Minute) }
	if !h.mayLoot(p[1], 1, before) {
		t.Error("not the joiner's once it is anyone's")
	}
	h.lootNow = nil

	// over a restart
	k, ok := c.gw.KeepPlayer(s[1], time.Now())
	if !ok || k.FinderJoined != c.gw.FinderJoinedAt(p[1]).UnixNano() {
		t.Errorf("kept %d", k.FinderJoined)
	}

	// invited, as ever
	c.gw.GroupInvite(s[0], c.gw.IDSeenBy(s[0], p[2]))
	c.gw.GroupAccept(s[2], c.gw.IDSeenBy(s[2], p[0]))
	if p[2].GroupID != p[0].GroupID {
		t.Fatal("the invited one is not in")
	}
	if !h.mayLoot(p[2], 1, before) {
		t.Error("an invited member may not open its group's earlier kill")
	}
}
