package handlers

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/polls"
	"github.com/eqoa/server/internal/session"
)

const pollBoxMark = 0x7D000000

type accountPolls struct {
	gw     *entity.World
	store  *polls.Store
	later  func(time.Duration, func())
	mu     sync.Mutex
	seq    uint32
	active map[*entity.Player]*pollDialog
}

type pollDialog struct {
	sess        *session.Session
	player      *entity.Player
	ballot      *polls.Ballot
	started     bool
	until, sent time.Time
	box         uint32
	retry       bool
}

func (h *InteractHandler) enablePolls(store *polls.Store, hc *HardcoreAsk) {
	a := &accountPolls{gw: h.gameWorld, store: store, active: make(map[*entity.Player]*pollDialog),
		later: func(d time.Duration, f func()) { time.AfterFunc(d, f) }}
	h.polls = a
	a.gw.OnPlayerLeaving(func(p *entity.Player) {
		a.mu.Lock()
		delete(a.active, p)
		a.mu.Unlock()
	})
	// Registered after the other login questions. Give their timers and
	// follow-ups priority without delaying every returning character.
	a.gw.OnPlayerEntered(func(s *session.Session, p *entity.Player) {
		if s.AccountID() <= 0 || s.AccountID() != p.AccountID {
			return
		}
		delay := 5 * time.Second
		if h.loginQuestions(s, p.CharServerID, hc) {
			delay = 40 * time.Second
		}
		d := &pollDialog{sess: s, player: p, until: time.Now().Add(welcomeGiveUp)}
		a.mu.Lock()
		a.active[p] = d
		a.mu.Unlock()
		a.later(delay, func() { a.show(d) })
	})
}

func (h *InteractHandler) loginQuestions(s *session.Session, char uint32, hc *HardcoreAsk) bool {
	if g := h.welcome; g != nil {
		g.mu.Lock()
		w := g.asked[char]
		g.mu.Unlock()
		if w != nil && w.sess == s {
			return true
		}
	}
	if c := h.intro; c != nil {
		c.mu.Lock()
		i := c.asked[char]
		c.mu.Unlock()
		if i != nil && i.sess == s {
			return true
		}
	}
	if hc != nil {
		hc.mu.Lock()
		b := hc.asked[char]
		hc.mu.Unlock()
		if b != nil && b.sess == s {
			return true
		}
	}
	return false
}

func (a *accountPolls) current(d *pollDialog) bool {
	p, s := d.player, d.sess
	return s.AccountID() == p.AccountID && a.gw.SessionPlayer(s) == p && a.gw.IsLivePlayer(p)
}

func (a *accountPolls) show(d *pollDialog) {
	p, s := d.player, d.sess
	a.mu.Lock()
	valid := a.active[p] == d && d.box == 0
	a.mu.Unlock()
	if !valid || !a.current(d) {
		return
	}
	free, gone := boxFree(a.gw, s, p.CharServerID)
	snap, ok := a.gw.PlayerSnapshot(p.ServerID)
	if gone || !ok {
		return
	}
	if !free || snap.Attacking() || time.Since(snap.LastCombatTime) < 10*time.Second {
		if time.Now().Before(d.until) {
			a.later(welcomeRetry, func() { a.show(d) })
		}
		return
	}
	if d.ballot == nil {
		b, err := a.store.Offer(p.AccountID)
		if err != nil {
			log.Printf("Poll offer: %v", err)
		}
		if b == nil {
			return
		}
		d.ballot = b
	}
	if !a.current(d) {
		return
	}
	b := d.ballot
	prompt := fmt.Sprintf("Account poll - %s (%d/%d). Only staff see results. Tickets may add weight.", b.Title, b.Next()+1, len(b.Questions))
	options := []string{"Do it now", "Later (next login)", "Never show this poll again"}
	if d.started {
		text, choices := b.Questions[b.Next()].Menu()
		prompt = fmt.Sprintf("%d/%d. %s", b.Next()+1, len(b.Questions), text)
		options = choices
	}
	a.mu.Lock()
	if a.active[p] != d {
		a.mu.Unlock()
		return
	}
	a.seq++
	d.box = pollBoxMark | (a.seq & 0xFFFFFF)
	d.sent = time.Now()
	d.retry = false
	box := d.box
	a.mu.Unlock()

	SendQuestPopupMulti(s, box, prompt, options)
}

func (a *accountPolls) answer(s *session.Session, p *entity.Player, box uint32, option byte) {
	a.mu.Lock()
	d := a.active[p]
	if d == nil || d.sess != s || d.box != box {
		a.mu.Unlock()
		return
	}
	// A busy client can decline immediately. As with the welcome guide,
	// keep the id valid for a real pick following the client's 255.
	if option == 255 {
		// A full box offers Close as the pause action, even on a quick press.
		closePauses := d.started && len(d.ballot.Questions[d.ballot.Next()].Choices) == maxDialogOptions
		again := !closePauses && !d.retry && time.Since(d.sent) < welcomeDeclined && time.Now().Before(d.until)
		d.retry = true
		a.mu.Unlock()
		if again {
			a.later(welcomeRetry, func() {
				a.mu.Lock()
				if a.active[p] != d || d.box != box {
					a.mu.Unlock()
					return
				}
				d.box = 0
				a.mu.Unlock()
				a.show(d)
			})
		}
		return
	}
	b := d.ballot
	choice := int(option)
	if !d.started {
		switch option {
		case 0:
			choice = polls.Start
		case 1:
			choice = polls.Later
		case 2:
			choice = polls.Never
		default:
			a.mu.Unlock()
			return
		}
	} else {
		n := len(b.Questions[b.Next()].Choices)
		if choice > n || choice >= maxDialogOptions {
			a.mu.Unlock()
			return
		}
		if choice == n {
			choice = polls.Later
		}
	}
	// Consume the id before touching storage. No database work under
	// either the world lock or the mutex shared by the login timers.
	d.box = 0
	a.mu.Unlock()
	if !a.current(d) {
		return
	}
	if _, gone := boxFree(a.gw, s, p.CharServerID); gone {
		return
	}
	if err := a.store.Save(b, choice); err != nil {
		if errors.Is(err, polls.ErrStale) {
			SendClientMessage(s, "This poll has closed or your account's answers changed.")
		} else {
			log.Printf("Poll save: %v", err)
			SendClientMessage(s, "Could not save your choice. Please try again next login.")
		}
		return
	}
	switch {
	case choice == polls.Never:
		SendClientMessage(s, "Your account will skip this poll. Future polls will still appear.")
		return
	case choice == polls.Later:
		SendClientMessage(s, "You can continue this poll next login.")
		return
	case b.Complete():
		SendClientMessage(s, "Thank you! Your answers have been recorded.")
		return
	}
	d.started = true
	d.until = time.Now().Add(welcomeGiveUp)
	a.show(d)
}
