package auth

import (
	"fmt"
	"testing"
	"time"
)

func TestTheLimiterCountsByAddressAndByName(t *testing.T) {
	l := NewLimiter()
	for i := 0; i < FailsPerName; i++ {
		if w := l.Begin("198.51.100.1", "Victim"); w != 0 {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	// the name is spent, from any address, in any case
	if w := l.Begin("203.0.113.9", "victim"); w <= 0 || w > FailWindow {
		t.Fatalf("the %dth guess at a name from elsewhere: wait %v", FailsPerName+1, w)
	}
	// the address is spent, whatever the name
	l2 := NewLimiter()
	for i := 0; i < FailsPerAddr; i++ {
		l2.Begin("198.51.100.1", fmt.Sprintf("name%d", i))
	}
	if w := l2.Begin("198.51.100.1", "another"); w <= 0 {
		t.Fatal("an address past its limit was let try another name")
	}
	if w := l2.Begin("", "another"); w != 0 {
		t.Fatal("an attempt with no address was refused by another address's count")
	}
}

func TestARightPasswordTakesItsAttemptBackButARegistrationDoesNot(t *testing.T) {
	l := NewLimiter()
	for i := 0; i < FailsPerName-1; i++ {
		l.Begin("198.51.100.1", "player")
	}
	l.Begin("198.51.100.1", "player")
	l.Succeed("198.51.100.1", "player")
	if w := l.Begin("198.51.100.1", "player"); w != 0 {
		t.Fatal("a right password did not clear the name")
	}
	addrs := func() int {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.byAddr[LimitKey("198.51.100.2")])
	}
	l.Begin("198.51.100.2", "new1")
	l.Succeed("", "new1") // registered: the address keeps it
	l.Begin("198.51.100.2", "known")
	l.Succeed("198.51.100.2", "known") // signed in: the address gets it back
	if n := addrs(); n != 1 {
		t.Fatalf("the address holds %d attempts, want 1 (the registration)", n)
	}
}

func TestTheLimiterIsBounded(t *testing.T) {
	l := NewLimiter()
	for i := 0; i < limiterKeys+500; i++ {
		l.Begin(fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255), fmt.Sprintf("name%d", i))
	}
	if a, n := l.Sizes(); a > limiterKeys || n > limiterKeys {
		t.Fatalf("limiter maps: %d addresses, %d names", a, n)
	}
	// a name too long for any account is never kept under itself
	long := make([]byte, MaxNameLen+1)
	for i := range long {
		long[i] = 'a'
	}
	l2 := NewLimiter()
	l2.Begin("198.51.100.1", string(long))
	if _, n := l2.Sizes(); n != 0 {
		t.Fatal("an overlong name was kept")
	}
	// one machine's IPv6 addresses are one address
	if LimitKey("2001:db8:1:2::5") != LimitKey("2001:db8:1:2:aaaa::9") || LimitKey("2001:db8:1:3::5") == LimitKey("2001:db8:1:2::5") {
		t.Fatal("IPv6 addresses are not limited by their /64")
	}
}

func TestPasswordChecksRunAFewAtATime(t *testing.T) {
	l := NewLimiter()
	var held []func()
	for i := 0; i < passwordSlots; i++ {
		release, ok := l.Slot(time.Second)
		if !ok {
			t.Fatalf("slot %d not given", i+1)
		}
		held = append(held, release)
	}
	if _, ok := l.Slot(20 * time.Millisecond); ok {
		t.Fatal("a slot beyond the limit was given")
	}
	held[0]()
	if release, ok := l.Slot(time.Second); !ok {
		t.Fatal("a freed slot was not given again")
	} else {
		release()
	}
	if RetryMinutes(30*time.Second) != 1 || RetryMinutes(14*time.Minute+time.Second) != 15 {
		t.Fatal("RetryMinutes rounds wrong")
	}
}

// A GM's unlock lets a name try again, whether its own attempts or its
// address's refuse it, and Tries says which; the controls: another name's and
// another address's counts stay.
func TestAnUnlockForgetsANameAndItsAddress(t *testing.T) {
	const here, there = "198.51.100.1", "203.0.113.9"
	of := func(l *Limiter, name string) (Tries, bool) {
		for _, x := range l.Tries() {
			if x.Name == name {
				return x, true
			}
		}
		return Tries{}, false
	}
	l := NewLimiter()
	for i := 0; i < FailsPerName; i++ {
		l.Begin(here, "Player")
		l.Begin(there, "other")
	}
	if l.Begin(here, "player") == 0 {
		t.Fatal("setup: the name is not locked")
	}
	x, ok := of(l, "player")
	if !ok || x.Fails != FailsPerName || x.ByAddress || !x.Until.After(time.Now()) {
		t.Fatalf("a locked name's tries: %+v %v", x, ok)
	}
	l.Unlock(" PLAYER ")
	if _, ok := of(l, "player"); ok {
		t.Fatal("an unlocked name still has tries")
	}
	if w := l.Begin(here, "player"); w != 0 {
		t.Fatalf("after its unlock the name waits %v", w)
	}
	if l.Begin(there, "other") == 0 {
		t.Fatal("the unlock let another name in")
	}

	// an address spent on other names refuses a name with no attempt of its own
	l = NewLimiter()
	for i := 0; i < FailsPerAddr; i++ {
		l.Begin(here, fmt.Sprintf("name%d", i))
		l.Begin(there, fmt.Sprintf("name%d", i))
	}
	if l.Begin(here, "second") == 0 {
		t.Fatal("setup: the address is not spent")
	}
	if x, ok := of(l, "second"); !ok || x.Fails != 0 || !x.ByAddress || x.Until.IsZero() {
		t.Fatalf("a name its address refuses: %+v %v", x, ok)
	}
	l.Unlock("second")
	if w := l.Begin(here, "second"); w != 0 {
		t.Fatalf("after its unlock the name waits %v for its address", w)
	}
	if l.Begin(there, "third") == 0 {
		t.Fatal("the unlock cleared another address")
	}

	// a right password leaves nothing to show
	l = NewLimiter()
	l.Begin(here, "player")
	l.Succeed(here, "player")
	if n := len(l.Tries()); n != 0 {
		t.Fatalf("%d tries after a right password", n)
	}
	for i := 0; i < limiterKeys+500; i++ {
		l.Begin("", fmt.Sprintf("name%d", i))
	}
	if n := len(l.tried); n > limiterKeys {
		t.Fatalf("%d names kept", n)
	}
}
