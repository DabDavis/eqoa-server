package tcp

import (
	"cmp"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/database"
)

// LoginWatchEvery is how often a service looks for a GM's unlocks and writes
// down its failed logins.
const LoginWatchEvery = 3 * time.Second

// loginWatch carries one process's login limit to and from the database, for
// the GM panel, which may be another process (database/loginlimits.go).
type loginWatch struct {
	db      *database.SQLiteDB
	l       *auth.Limiter
	service string
	unlock  int64 // the newest unlock taken
	wrote   []auth.Tries
	fresh   bool // wrote is what the table holds
}

func newLoginWatch(db *database.SQLiteDB, l *auth.Limiter, service string) (*loginWatch, error) {
	last, err := db.LastLoginUnlock()
	if err != nil {
		return nil, err
	}
	return &loginWatch{db: db, l: l, service: service, unlock: last}, nil
}

// pass takes the unlocks made since the last one, then writes the failed
// logins down if they changed (at the first, always: a process that ended left
// its own there).
func (w *loginWatch) pass() error {
	names, last, err := w.db.LoginUnlocksAfter(w.unlock)
	if err != nil {
		return err
	}
	for _, n := range names {
		w.l.Unlock(n)
		log.Printf("Auth: '%s' unlocked by a GM: its failed logins are forgotten", n)
	}
	w.unlock = last
	tries := w.l.Tries()
	slices.SortFunc(tries, func(a, b auth.Tries) int { return cmp.Compare(a.Name, b.Name) })
	if w.fresh && slices.Equal(tries, w.wrote) {
		return nil
	}
	if err := w.db.SetLoginFails(w.service, tries); err != nil {
		return err
	}
	w.wrote, w.fresh = tries, true
	return nil
}

// WatchLogins runs the watch until stop is called. service names this process's
// rows: no two on one database may share one.
func WatchLogins(db *database.SQLiteDB, l *auth.Limiter, service string) (stop func()) {
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		t := time.NewTicker(LoginWatchEvery)
		defer t.Stop()
		var w *loginWatch
		said := false
		for {
			var err error
			if w == nil {
				w, err = newLoginWatch(db, l, service)
			}
			if err == nil {
				err = w.pass()
			}
			if err != nil && !said {
				log.Printf("Auth: failed logins for the GM panel: %v (tried again every %v)", err, LoginWatchEvery)
			}
			said = err != nil
			select {
			case <-done:
				return
			case <-t.C:
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done); <-ended }) }
}
