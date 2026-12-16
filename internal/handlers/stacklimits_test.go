package handlers

import (
	"math"
	"net"
	"sync"
	"testing"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The limiter is asked about one session's packets from several goroutines;
// its counts stay exact.
func TestTheLimiterCountsOneSessionsBurstExactly(t *testing.T) {
	sm := NewSecurityMiddleware()
	sess := session.NewSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 40), Port: 7040}, 40, 1, 1, 2, true)
	sess.SetCharacterInWorld(true)
	op := protocol.OpcodeHotkeySet // a per-minute cap and no least interval
	limit := sm.policies[op].MaxPerMin
	if limit <= 0 || sm.policies[op].MinInterval != 0 {
		t.Fatalf("0x%04X's policy %+v; the test wants a cap alone", uint16(op), *sm.policies[op])
	}

	const goroutines, each = 32, 200
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allowed int
	)
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := 0
			for range each {
				if sm.Check(sess, op) {
					n++
				}
			}
			mu.Lock()
			allowed += n
			mu.Unlock()
		}()
	}
	wg.Wait()
	if allowed != limit {
		t.Errorf("%d of %d at once let through; want the cap, %d", allowed, goroutines*each, limit)
	}
	if v := sm.GetViolations(sess.InstanceID()); v != goroutines*each-limit {
		t.Errorf("%d violations counted; want %d", v, goroutines*each-limit)
	}
}

// zigzag7 is the client's zigzag 7-bit count (Read7BitEncodedInt64).
func zigzag7(v int64) []byte {
	u := uint64(v<<1) ^ uint64(v>>63)
	var b []byte
	for u >= 0x80 {
		b = append(b, byte(u)|0x80)
		u >>= 7
	}
	return append(b, byte(u))
}

// A buy takes at most one stack, whatever the count.
func TestAHugeBuyCountBuysOneStackAtMost(t *testing.T) {
	f := newArchivistFixture(t, nil)
	arrows := f.item("Bundle of Arrows", false, 0, 32767, 1023, 1)
	if _, err := f.db.Exec(`UPDATE itempattern SET maxstack = 20 WHERE patternid = ?`, arrows); err != nil {
		t.Fatal(err)
	}
	f.shop("baga fletcher", 0x81, 779, arrows)
	f.stand("baga fletcher", 779, 0x81, 200003)
	f.open(200003)

	buy := func(count int64) {
		t.Helper()
		f.sess.Queue().GetPending()
		data := append(append(zigzag7(0), zigzag7(count)...), u32b(200003)...)
		if err := f.windows.HandleMerchantBuy(f.sess, incoming(protocol.OpcodeMerchantBuy, data)); err != nil {
			t.Fatal(err)
		}
	}
	held := func() int {
		l := sessionInvList(f.sess)
		l.mu.Lock()
		defer l.mu.Unlock()
		n := 0
		for _, r := range l.recs {
			if r.patternID == arrows {
				n += r.qty
			}
		}
		return n
	}

	buy(3) // the control: a stack of 3 for its price
	if got := held(); got != 3 {
		t.Fatalf("a buy of 3 holds %d", got)
	}
	paid := 1000 - f.p.Tunar
	if paid <= 0 {
		t.Fatalf("a buy of 3 paid %d", paid)
	}
	each := paid / 3

	for _, count := range []int64{math.MaxInt64, math.MaxInt64 - 1, math.MaxInt64 - 2, 3 << 61, 1 << 62} {
		before := f.p.Tunar
		buy(count)
		got := held()
		if got < 3 || got > 20 {
			t.Fatalf("a buy of %d: holds %d; want at most the stack's 20", count, got)
		}
		if f.p.Tunar > before {
			t.Fatalf("a buy of %d: the purse went from %d to %d", count, before, f.p.Tunar)
		}
		if spent := before - f.p.Tunar; spent > 20*each && each > 0 {
			t.Fatalf("a buy of %d: paid %d for at most 17 more", count, spent)
		}
	}
	if got := held(); got != 20 {
		t.Errorf("after the huge counts: holds %d; want a full stack of 20", got)
	}
}

// A stack takes no more than its room, whatever the count.
func TestAStackTakesNoMoreThanItsRoomWhateverTheCount(t *testing.T) {
	l := newInvList(nil)
	if _, took := l.add(1, 500, 5, 20); took != 5 {
		t.Fatalf("a first 5 took %d", took)
	}
	if room := l.wouldAdd(500, math.MaxInt, 20); room != 15 {
		t.Errorf("room for MaxInt onto 5 of 20: %d; want 15", room)
	}
	if _, took := l.add(2, 500, math.MaxInt, 20); took != 15 {
		t.Errorf("MaxInt onto 5 of 20 took %d; want 15", took)
	}
	if room := l.wouldAdd(500, 1, 20); room != 0 {
		t.Errorf("room on a full stack: %d", room)
	}
	// a stack held from before a smaller maxstack takes nothing, and is not
	// cut down to it
	if _, took := l.add(3, 500, 4, 10); took != 0 {
		t.Errorf("onto 20 under a maxstack of 10 took %d; want 0", took)
	}
	if r, _ := l.at(0); r.qty != 20 {
		t.Errorf("the over-full stack is now %d; want it left at 20", r.qty)
	}
}
