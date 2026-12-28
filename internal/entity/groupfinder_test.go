package entity

import (
	"encoding/binary"
	"encoding/hex"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
)

const (
	fTank   uint32 = 1<<0 | 1<<2 | 1<<3
	fHealer uint32 = 1<<7 | 1<<8 | 1<<9
	fNec    uint32 = 1 << 11
	fEnc    uint32 = 1 << 12
)

// finderRig is a raidRig whose clients all have the window; player i's class is who[i].
type finderRig struct{ *raidRig }

func newFinderRig(t *testing.T, who ...int) *finderRig {
	r := &finderRig{newRaidRig(t, len(who), 20)}
	for i, c := range who {
		r.p[i].Class = c
		r.sess[i].SetGroupFinder(true)
	}
	r.drainAll()
	return r
}

func (r *finderRig) list(i int, atOnce bool, seats ...uint32) {
	r.t.Helper()
	l := GroupListing{AtOnce: atOnce, Min: 10, Max: 30, Note: "Guk"}
	copy(l.Seats[:], seats)
	r.w.FinderList(r.sess[i], l)
}

func (r *finderRig) listed(i int) bool { return r.w.listings[r.p[i].ServerID] != nil }
func (r *finderRig) id(i int) uint32   { return uint32(r.p[i].ServerID) }
func (r *finderRig) with(a, b int) bool {
	return r.p[a].GroupID != 0 && r.p[a].GroupID == r.p[b].GroupID
}

func (r *finderRig) pass() {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.finderNext = time.Time{}
	r.w.groupFinderSystem(time.Now())
}

// The seats: each player its own, a choosier seat before a wider one, and none taken from a
// member it alone fits.
func TestFinderSeating(t *testing.T) {
	for _, c := range []struct {
		name    string
		seats   [FinderSeats]uint32
		classes []int
		at      []int
		misfits int
	}{
		{"the choosy seat first", [3]uint32{finderAllClasses, fNec, 0}, []int{11}, []int{1}, 0},
		{"moved over for another", [3]uint32{fNec | fEnc, fEnc | 1<<13, 0}, []int{12, 11}, []int{1, 0}, 0},
		{"two of one", [3]uint32{fHealer, fHealer, fTank}, []int{9, 7}, []int{0, 1}, 0},
		{"no seat for it: the closed one", [3]uint32{fHealer, 0, fTank}, []int{6}, []int{1}, 1},
		{"no seat, none closed: the widest", [3]uint32{fNec, fHealer, fNec}, []int{6}, []int{1}, 1},
		{"no one", [3]uint32{fNec, 0, 0}, nil, nil, 0},
	} {
		at, bad := finderSeating(c.seats, c.classes)
		if !slices.Equal(at, c.at) || bad != c.misfits {
			t.Errorf("%s: seats %v, %d misfits; want %v, %d", c.name, at, bad, c.at, c.misfits)
		}
	}
}

// Joining at once: the group is made, each client told it is in one before its roster, the
// listing off once it is full. The controls: a class no open seat wants, a level out of the
// range, and one in a group already do not join.
func TestFinderJoinsAtOnce(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7, 11, 12, 11)
	r.list(0, true, fHealer, fNec|fEnc)
	r.drainAll()
	r.w.FinderJoin(r.sess[1], r.id(0))
	if !r.with(0, 1) {
		t.Fatal("the cleric did not join")
	}
	for _, i := range []int{0, 1} {
		var ops []protocol.GameOpcode
		for _, m := range r.sess[i].Queue().PeekPending() {
			d := m.Data()
			if op := protocol.GameOpcode(binary.LittleEndian.Uint16(d)); op == protocol.OpcodeCreateGroup || op == protocol.OpcodeGroupFinderData && d[3] == 3 {
				ops = append(ops, op)
			}
		}
		if len(ops) < 2 || ops[0] != protocol.OpcodeGroupFinderData {
			t.Errorf("player %d was sent %v: its roster before it was in a group", i, ops)
		}
	}
	if !r.listed(0) {
		t.Fatal("off with a seat open")
	}
	r.w.FinderJoin(r.sess[2], r.id(0))
	if r.p[2].GroupID != 0 {
		t.Error("a second healer joined")
	}
	r.p[3].Level = 31
	r.w.FinderJoin(r.sess[3], r.id(0))
	if r.p[3].GroupID != 0 {
		t.Error("a level 31 joined 10-30")
	}
	r.p[3].Level = 20
	r.join(4, 5)
	r.w.FinderJoin(r.sess[4], r.id(0))
	if r.with(0, 4) {
		t.Error("one in another group joined")
	}
	r.w.FinderJoin(r.sess[3], r.id(0))
	if !r.with(0, 3) || r.listed(0) {
		t.Errorf("the necromancer in: %v; listed still: %v", r.with(0, 3), r.listed(0))
	}
}

// Asking: the leader lets one in or turns it down; the one turned down may not ask again at
// once, one let in is off every other list, and what is taken back is gone.
func TestFinderAsks(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7, 6, 3)
	r.list(0, false, finderAllClasses, finderAllClasses, finderAllClasses)
	r.list(4, false, finderAllClasses)
	ask := func(i, leader int) { r.w.FinderJoin(r.sess[i], r.id(leader)) }
	asking := func(leader int) []EntityID { return r.w.listings[r.p[leader].ServerID].asking }
	ask(1, 0)
	ask(1, 0)
	ask(1, 4)
	ask(2, 0)
	ask(3, 0)
	if n := len(asking(0)); n != 3 || r.p[1].GroupID != 0 {
		t.Fatalf("%d asking, grouped %v", n, r.p[1].GroupID != 0)
	}
	r.w.FinderAnswer(r.sess[2], r.id(1), true) // not the leader's word
	if r.p[1].GroupID != 0 {
		t.Fatal("another let it in")
	}
	r.w.FinderAnswer(r.sess[0], r.id(1), true)
	if !r.with(0, 1) || len(asking(4)) != 0 {
		t.Errorf("let in: %v; still asking the other: %v", r.with(0, 1), asking(4))
	}
	r.w.FinderAnswer(r.sess[0], r.id(2), false)
	ask(2, 0)
	if slices.Contains(asking(0), r.p[2].ServerID) {
		t.Error("one turned down asked again at once")
	}
	r.w.FinderTakeBack(r.sess[3], r.id(0))
	r.w.FinderAnswer(r.sess[0], r.id(3), true)
	if len(asking(0)) != 0 || r.p[3].GroupID != 0 {
		t.Error("let in after it took its asking back")
	}
}

// What takes a listing off, and what does not: a member leaving opens its seat again.
func TestFinderListingEnds(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7, 6)
	any3 := []uint32{finderAllClasses, finderAllClasses, finderAllClasses}
	r.list(1, true) // no seat wanted
	if r.listed(1) {
		t.Error("listed with every seat closed")
	}
	r.list(0, true, any3...)
	r.w.FinderJoin(r.sess[1], r.id(0))
	r.list(1, true, any3...)
	if r.listed(1) {
		t.Error("a member who does not lead listed the group")
	}
	r.w.GroupLeave(r.sess[1])
	r.pass()
	if !r.listed(0) || r.w.finderOpenLocked(r.p[0], r.w.listings[r.p[0].ServerID]) != 3 {
		t.Error("its member left: the listing should stand, three seats open")
	}
	r.w.FinderJoin(r.sess[1], r.id(0))
	r.w.GroupLeave(r.sess[0])
	if r.listed(0) {
		t.Error("listed after leaving its group")
	}
	r.list(0, true, any3...)
	r.join(2, 0)
	r.pass()
	if r.listed(0) {
		t.Error("listed as a member of another's group")
	}
	r.list(3, true, any3...)
	r.w.FinderUnlist(r.sess[3])
	if r.listed(3) {
		t.Error("listed after taking it off")
	}
	r.list(3, true, any3...)
	r.w.RemovePlayerBySession(r.sess[3])
	if len(r.w.listings) != 0 {
		t.Error("listed after logging out")
	}
}

// Players kept apart see no listing of the other's and cannot join it: one ignoring the
// other, and Hardcore with not. The control is the same join without.
func TestFinderKeepsApart(t *testing.T) {
	r := newFinderRig(t, 0, 9)
	r.list(0, true, finderAllClasses)
	rows := func() int {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		return int(r.w.finderListPartsLocked(r.p[1], r.w.finderRowsLocked([]EntityID{r.p[0].ServerID}))[0][3])
	}
	if rows() != 1 {
		t.Fatal("the control: not on the list")
	}
	r.w.social.deaf = map[uint32]map[string]bool{r.p[0].CharServerID: {ignoreKey(r.p[1].Name): true}}
	r.w.FinderJoin(r.sess[1], r.id(0))
	if rows() != 0 || r.p[1].GroupID != 0 {
		t.Error("one it ignores saw or joined it")
	}
	r.w.social.deaf = nil
	r.w.FinderJoin(r.sess[1], r.id(0))
	if !r.with(0, 1) {
		t.Error("the control: did not join")
	}
}

// What the clients are told: only one with the window, the list only while it is open, each
// only when it changed; a long list in parts no longer than a message may be.
func TestFinderTells(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7)
	r.sess[2].SetGroupFinder(false)
	kinds := func(i int) (out []byte) {
		for _, m := range r.sess[i].Queue().GetPending() {
			if d := m.Data(); protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeGroupFinderData {
				out = append(out, d[3])
			}
		}
		return
	}
	r.sess[1].SetFinderOpen(true)
	r.pass()
	if a, b, c := kinds(0), kinds(1), kinds(2); string(a) != "\x01" || string(b) != "\x01\x02\x04" || len(c) != 0 {
		t.Fatalf("told %v, %v, %v", a, b, c)
	}
	r.pass()
	if a, b := kinds(0), kinds(1); len(a)+len(b) != 0 {
		t.Errorf("told again of nothing new: %v, %v", a, b)
	}
	r.list(0, false, finderAllClasses)
	r.pass()
	if a, b := kinds(0), kinds(1); string(a) != "\x01" || string(b) != "\x02\x04" {
		t.Errorf("told of the listing: %v, %v", a, b)
	}
	r.p[0].X += 3
	r.pass()
	if b := kinds(1); len(b) != 0 {
		t.Errorf("a step is a new list: %v", b)
	}
	// 40 listings with long notes
	r = &finderRig{newRaidRig(t, 12, 20)}
	var ids []EntityID
	for i := 1; i < 12; i++ {
		r.list(i, true, finderAllClasses, fTank, fHealer)
		r.w.listings[r.p[i].ServerID].Note = "Fifty letters, as long as a note may be, every one"
		ids = append(ids, r.p[i].ServerID)
	}
	ids = append(ids, append(slices.Clone(ids), ids...)...)
	parts := r.w.finderListPartsLocked(r.p[0], r.w.finderRowsLocked(ids))
	n := 0
	for i, b := range parts {
		n += int(b[3])
		if want := map[bool]byte{true: 1}[i == 0] | map[bool]byte{true: 2}[i == len(parts)-1]; b[2] != want || len(b) > finderPartBytes {
			t.Errorf("part %d of %d: flags %d, %d bytes", i, len(parts), b[2], len(b))
		}
	}
	if n != len(ids) || len(parts) < 2 {
		t.Errorf("%d rows of %d in %d parts", n, len(ids), len(parts))
	}
}

// A keep restart keeps the listing.
func TestFinderKept(t *testing.T) {
	r := newFinderRig(t, 0)
	r.list(0, true, fHealer)
	r.w.listings[r.p[0].ServerID].since = time.UnixMilli(1_700_000_000_000)
	k, ok := r.w.KeepPlayer(r.sess[0], time.Now())
	if !ok || k.Listing == nil {
		t.Fatal("not kept")
	}
	r2 := newFinderRig(t, 0)
	r2.w.RestoreKeptPlayer(r2.sess[0], k, time.Now())
	if l := r2.w.listings[r2.p[0].ServerID]; l == nil || l.GroupListing != r.w.listings[r.p[0].ServerID].GroupListing || l.since.UnixMilli() != 1_700_000_000_000 {
		t.Errorf("put back: %+v", l)
	}
}

// A crowd doing anything at all: no group past four, no one asking who is grouped or gone,
// no listing without a seat open or by one who does not lead.
func TestFinderCrowd(t *testing.T) {
	for seed := int64(0); seed < 40; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		who := make([]int, 12)
		for i := range who {
			who[i] = rnd.Intn(15)
		}
		r := newFinderRig(t, who...)
		r.sess[11].SetFinderOpen(true)
		masks := []uint32{0, finderAllClasses, fTank, fHealer, fNec | fEnc}
		for step := 0; step < 250; step++ {
			a, b := rnd.Intn(12), rnd.Intn(12)
			switch rnd.Intn(8) {
			case 0:
				r.list(a, rnd.Intn(2) == 0, masks[rnd.Intn(5)], masks[rnd.Intn(5)], masks[rnd.Intn(5)])
			case 1, 2, 3:
				r.w.FinderJoin(r.sess[a], r.id(b))
			case 4:
				r.w.FinderAnswer(r.sess[a], r.id(b), rnd.Intn(3) > 0)
			case 5:
				r.w.GroupLeave(r.sess[a])
			case 6:
				r.w.GroupInvite(r.sess[a], r.w.IDSeenBy(r.sess[a], r.p[b]))
				r.w.GroupAccept(r.sess[b], r.w.IDSeenBy(r.sess[b], r.p[a]))
			case 7:
				r.w.GroupDisband(r.sess[a])
			}
			r.pass()
			for id, l := range r.w.listings {
				p := r.w.Players[id]
				if !r.w.autoLeadsLocked(p) || r.w.finderOpenLocked(p, l) == 0 {
					t.Fatalf("seed %d step %d: %s's listing stands", seed, step, p.Name)
				}
				for _, c := range l.asking {
					if r.w.Players[c].GroupID != 0 {
						t.Fatalf("seed %d step %d: %s asks, grouped", seed, step, r.w.Players[c].Name)
					}
				}
			}
			for _, g := range r.w.groups {
				if len(g.Members) > GroupWindowSize {
					t.Fatalf("seed %d step %d: %d in a group", seed, step, len(g.Members))
				}
			}
			for _, p := range r.p {
				if g := r.w.groups[p.GroupID]; p.GroupID != 0 && (g == nil || !slices.Contains(g.Members, p.ServerID)) {
					t.Fatalf("seed %d step %d: %s's group does not hold it", seed, step, p.Name)
				}
			}
			r.drainAll()
		}
	}
}

// The bytes of a standing and of a list, as the client's own test reads them
// (eqoa-rust-client-vanilla, groupfinder.rs: the_servers_own_bytes): a change to either is
// one to both.
func TestFinderWire(t *testing.T) {
	const (
		standing = "0101050a1e8003000000180000000000000300000047756b0103000000426f6209140001d30700000300000043616c0b14"
		list     = "01020301d107000003000000416e6e0a1e060300000047756b"
	)
	r := newFinderRig(t, 0, 9, 11)
	r.list(0, false, fHealer, fNec|fEnc)
	r.w.FinderJoin(r.sess[1], r.id(0))
	r.w.FinderAnswer(r.sess[0], r.id(1), true)
	r.w.FinderJoin(r.sess[2], r.id(0))
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if got := hex.EncodeToString(r.w.finderStandingLocked(r.p[0])); got != standing {
		t.Errorf("standing %s", got)
	}
	if got := hex.EncodeToString(r.w.finderListPartsLocked(r.p[2], r.w.finderRowsLocked([]EntityID{r.p[0].ServerID}))[0]); got != list {
		t.Errorf("list %s", got)
	}
}
