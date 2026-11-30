package tauntadd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// server is one server's switch on its own world, database and config file.
type server struct {
	c     *Control
	w     *entity.World
	db    *database.SQLiteDB
	path  string
	lines []string
}

func newServer(t *testing.T, name string) *server {
	t.Helper()
	dir := t.TempDir()
	db, err := database.NewSQLite(filepath.Join(dir, "game.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.Exec(`INSERT OR IGNORE INTO accountinfo (accountid, username) VALUES (1, 'testadmin')`)
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("world:\n  start_level: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadOrDefault(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{w: entity.NewWorld(), db: db, path: path}
	if s.c, err = New(s.w, db, cfg, path, name); err != nil {
		t.Fatal(err)
	}
	s.c.SetTell(func(line string) { s.lines = append(s.lines, line) })
	return s
}

// restart is the server started again from its config file.
func (s *server) restart(t *testing.T) *entity.World {
	t.Helper()
	cfg, err := config.Load(s.path)
	if err != nil {
		t.Fatal(err)
	}
	w := entity.NewWorld()
	if _, err := New(w, nil, cfg, s.path, "again"); err != nil {
		t.Fatal(err)
	}
	return w
}

func (s *server) audits(t *testing.T) []string {
	t.Helper()
	rows, err := s.db.Query(`SELECT detail FROM gm_audit ORDER BY id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		rows.Scan(&d)
		out = append(out, d)
	}
	return out
}

// Unset is 0; a change applies at once, is written to the config (a restart keeps it), audited and
// told to the GMs with the server's name; anything out of range is refused with nothing changed;
// one server's change leaves another's value alone; 0 sets it back.
func TestTauntAddSwitch(t *testing.T) {
	a, b := newServer(t, "Alpha"), newServer(t, "Beta")
	if a.c.Get() != 0 || b.c.Get() != 0 {
		t.Fatalf("unset: %d, %d; want 0", a.c.Get(), b.c.Get())
	}
	who := database.GMEdit{AccountID: 1, Via: "game"}
	line, err := a.c.Set(150, who)
	if err != nil {
		t.Fatal(err)
	}
	if a.w.PlayerTauntAddPct() != 150 || !strings.Contains(line, "Alpha") || !strings.Contains(line, "testadmin") {
		t.Errorf("after the change: %d, line %q", a.w.PlayerTauntAddPct(), line)
	}
	if len(a.lines) != 1 || !strings.Contains(a.lines[0], "[Taunt]") || !strings.Contains(a.lines[0], "Alpha") {
		t.Errorf("told the GMs %v", a.lines)
	}
	if au := a.audits(t); len(au) != 1 || !strings.Contains(au[0], "player_taunt_add_pct on Alpha set from 0 to 150") {
		t.Errorf("audit %v", au)
	}
	if got := a.restart(t).PlayerTauntAddPct(); got != 150 {
		t.Errorf("after a restart: %d, want 150", got)
	}
	if b.w.PlayerTauntAddPct() != 0 || b.restart(t).PlayerTauntAddPct() != 0 || len(b.lines) != 0 || len(b.audits(t)) != 0 {
		t.Errorf("the other server changed: %d", b.w.PlayerTauntAddPct())
	}

	before, _ := os.ReadFile(a.path)
	for _, bad := range []int{-1, 1, 99, 301} {
		if _, err := a.c.Set(bad, who); err == nil {
			t.Errorf("%d taken", bad)
		}
	}
	after, _ := os.ReadFile(a.path)
	if a.w.PlayerTauntAddPct() != 150 || string(before) != string(after) || len(a.audits(t)) != 1 {
		t.Errorf("a refusal changed something: %d", a.w.PlayerTauntAddPct())
	}

	if _, err := a.c.Set(0, who); err != nil || a.w.PlayerTauntAddPct() != 0 || a.restart(t).PlayerTauntAddPct() != 0 {
		t.Errorf("back to 0: %v, %d", err, a.w.PlayerTauntAddPct())
	}
}

// A config value out of range starts the server at 0, with an error to log.
func TestTauntAddBadConfigIsZero(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.World.PlayerTauntAddPct = 99
	w := entity.NewWorld()
	if _, err := New(w, nil, cfg, "", "Alpha"); err == nil || w.PlayerTauntAddPct() != 0 {
		t.Errorf("99 in the config: %v, %d", err, w.PlayerTauntAddPct())
	}
}

// The panel's path (it writes the file and audits itself): applied and told.
func TestTauntAddApplied(t *testing.T) {
	a := newServer(t, "Alpha")
	if _, err := a.c.Applied(200, "testadmin", "panel"); err != nil || a.w.PlayerTauntAddPct() != 200 || len(a.lines) != 1 {
		t.Errorf("applied: %v, %d, %v", err, a.w.PlayerTauntAddPct(), a.lines)
	}
	if _, err := a.c.Applied(301, "testadmin", "panel"); err == nil || a.w.PlayerTauntAddPct() != 200 {
		t.Errorf("301 applied: %v", err)
	}
}
