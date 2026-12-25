package entity

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// The snowball boss (snowboss.go; the owner, 2026-12-25: a giant snowman that doesnt attack, aoes snowballs,
// is hurt only by snowballs and dies after 4 million of them).

// snowSaved is what the boss's writer was given last.
type snowSaved struct {
	mu                   sync.Mutex
	taken, round, writes int
	melted               int64
	hits                 map[uint32]int
}

// snowman stands a snowball boss of the count needed, dx from the rig's owner, pelting every `every`.
func (r *mercRig) snowman(needed int, dx float32, every time.Duration) (*NPC, *snowBoss, *snowSaved) {
	n := r.creature("Giant Snowman", 60, dx)
	n.NPCType |= 0x80
	b := &snowBoss{id: n.ServerID, needed: needed, round: 1, radius: 45, every: every, linger: 10 * time.Second,
		season: "Giant Snowman", hits: map[uint32]*snowThrower{}, peltedAt: map[EntityID]time.Time{}}
	saved := &snowSaved{hits: map[uint32]int{}}
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.snow = map[EntityID]*snowBoss{n.ServerID: b}
	r.w.snowSave = func(_ int64, taken, round int, melted int64, hits []database.SnowBossHit) error {
		saved.mu.Lock()
		defer saved.mu.Unlock()
		saved.taken, saved.round, saved.melted = taken, round, melted
		saved.writes++
		for _, h := range hits {
			saved.hits[h.ServerID] = h.Hits
		}
		return nil
	}
	return n, b, saved
}

// bossTick runs the launcher and the boss at d, as the tick does.
func (r *mercRig) bossTick(d time.Duration) {
	r.launcherTick(d)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.snowBossSystem(r.at(d))
}

// wrote waits for the boss's write in flight and reports what was written.
func (r *mercRig) wrote(b *snowBoss, s *snowSaved) (taken, round int, melted int64) {
	for i := 0; i < 1000; i++ {
		r.w.mu.Lock()
		busy := b.saving
		r.w.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.taken, s.round, s.melted
}

// sees gives a session the sight of the entities.
func sees(sess *session.Session, ids ...EntityID) {
	vs := GetOrCreateVisibility(sess)
	for i, id := range ids {
		vs.ChannelEntity[i+1], vs.ChannelObjectID[i+1] = id, 0x01010000+uint32(id)
	}
}

// Only snowballs count: the launcher's, one each LauncherEvery, show on its health; at needed it melts, everyone
// told with the best thrower; linger later its season goes off once; hidden, it is made whole for its next round.
func TestSnowBossMeltsUnderSnowballsAndComesBackWhole(t *testing.T) {
	r := newMercRig(t)
	zsess, z := r.player("Zed", 0, 0)
	n, b, saved := r.snowman(5, 10, time.Hour)
	var off []string
	var offMu sync.Mutex
	r.w.OnSnowBossMelted(func(season string) {
		offMu.Lock()
		defer offMu.Unlock()
		off = append(off, season)
	})
	r.target(n.ServerID)
	sees(zsess, n.ServerID, z.ServerID)
	r.bossTick(0)
	if n.HP != 5 || n.MaxHP != 5 {
		t.Fatalf("its health is not its count: %d/%d", n.HP, n.MaxHP)
	}
	r.w.ToggleSnowLauncher(r.sess, r.at(0))
	r.sess.Queue().Clear()
	for d := 100 * time.Millisecond; d <= 4600*time.Millisecond; d += 100 * time.Millisecond {
		r.bossTick(d)
	}
	if b.taken != 4 || n.HP != 1 || n.Dead {
		t.Fatalf("after 4 shots: taken %d, HP %d, dead %v", b.taken, n.HP, n.Dead)
	}
	for d := 4700 * time.Millisecond; d <= 6100*time.Millisecond; d += 100 * time.Millisecond {
		r.bossTick(d)
	}
	if b.taken != 5 || !n.Dead || n.HP != 0 || b.melted.IsZero() {
		t.Fatalf("after 5: taken %d, dead %v, HP %d, melted %v", b.taken, n.Dead, n.HP, b.melted)
	}
	if lines := linesOf(drain(zsess)); !hasLine(lines, "The Giant Snowman melts under 5 snowballs!") ||
		!hasLine(lines, "Its best throwers: Owner (5).") {
		t.Errorf("the melt was not told to everyone: %q", lines)
	}
	r.wrote(b, saved) // the write in flight, then the melt's
	r.bossTick(6200 * time.Millisecond)
	if taken, round, melted := r.wrote(b, saved); taken != 5 || round != 1 || melted == 0 {
		t.Errorf("written %d, round %d, melted %d", taken, round, melted)
	}
	// its corpse lies; linger later its season is asked off, once
	for d := 7 * time.Second; d <= 30*time.Second; d += 500 * time.Millisecond {
		r.bossTick(d)
	}
	for i := 0; i < 200; i++ {
		offMu.Lock()
		got := len(off)
		offMu.Unlock()
		if got > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	offMu.Lock()
	if len(off) != 1 || off[0] != "Giant Snowman" {
		t.Errorf("season off asked: %v", off)
	}
	offMu.Unlock()
	if !n.Dead || n.RespawnTime < 100*time.Hour {
		t.Errorf("the corpse got up: dead %v, respawn %v", n.Dead, n.RespawnTime)
	}
	// its season off: whole again, the next round
	n.SpawnOnly = true
	r.bossTick(31 * time.Second)
	if n.Dead || b.taken != 0 || !b.melted.IsZero() || b.round != 2 {
		t.Errorf("not whole: dead %v, taken %d, melted %v, round %d", n.Dead, b.taken, b.melted, b.round)
	}
	r.bossTick(34 * time.Second)
	if taken, round, melted := r.wrote(b, saved); taken != 0 || round != 2 || melted != 0 {
		t.Errorf("written %d, round %d, melted %d", taken, round, melted)
	}
	// hidden, a shot counts nothing
	r.w.mu.Lock()
	counted := r.w.snowBossHitLocked(r.sess, r.p, n, r.at(35*time.Second))
	r.w.mu.Unlock()
	if counted {
		t.Error("a hidden boss counted a snowball")
	}
}

// Its volley: each player near it it can see loses 1 HP (never below 1) and is told once a gap; a GM hidden and
// one past its radius are left alone.
func TestSnowBossPelts(t *testing.T) {
	r := newMercRig(t)
	zsess, z := r.player("Zed", 0, 0)
	_, far := r.player("Yara", 0, 0)
	_, gm := r.player("Gus", 0, 0)
	n, _, _ := r.snowman(100, 10, 3*time.Second)
	sees(zsess, n.ServerID)
	far.X += 200
	gm.GMHidden = true
	z.HP, far.HP, gm.HP, r.p.HP = 3, 50, 50, 50
	zsess.Queue().Clear()
	r.bossTick(0)
	if z.HP != 2 || r.p.HP != 49 {
		t.Errorf("the near: Zed %d, Owner %d", z.HP, r.p.HP)
	}
	if far.HP != 50 || gm.HP != 50 {
		t.Errorf("left alone: far %d, hidden GM %d", far.HP, gm.HP)
	}
	if !saidTo(zsess, "The Giant Snowman pelts you with snowballs!") {
		t.Error("not told")
	}
	zsess.Queue().Clear()
	for d := 100 * time.Millisecond; d <= 9*time.Second; d += 100 * time.Millisecond {
		r.bossTick(d)
	}
	if z.HP != 1 || z.IsDead() {
		t.Errorf("never below 1: %d", z.HP)
	}
	if saidTo(zsess, "The Giant Snowman pelts you with snowballs!") {
		t.Error("told again inside the gap")
	}
	if n.HP != 100 || n.Dead {
		t.Errorf("its own volleys: HP %d", n.HP)
	}
}

// A thrown Snowball counts on it, and it is a mark for one; any other creature refuses it.
func TestSnowBossTakesAThrownSnowball(t *testing.T) {
	r := newMercRig(t)
	n, b, _ := r.snowman(100, 10, time.Hour)
	crab := r.creature("Desert Crab", 28, 5)
	pe := NewPotionEffect(9901, "Snowball", "Target, Snowball 0x15C66F59", "", 0, "", 0, 0)
	r.w.NotePotionEffect(pe)
	r.seeRig(n.ServerID, crab.ServerID)
	id := func(e EntityID) uint32 { return 0x01010000 + uint32(e) }
	if !r.w.TargetsSnowBoss(r.sess, id(n.ServerID)) || r.w.TargetsSnowBoss(r.sess, id(crab.ServerID)) {
		t.Fatal("its mark")
	}
	r.w.mu.Lock()
	got := r.w.throwSnowballLocked(r.sess, r.p, &pe, id(n.ServerID), r.at(0))
	refused := r.w.throwSnowballLocked(r.sess, r.p, &pe, id(crab.ServerID), r.at(time.Minute))
	r.w.mu.Unlock()
	if got != "" || b.taken != 1 {
		t.Errorf("at the snowman: %q, taken %d", got, b.taken)
	}
	if refused != SnowballRefusal || b.taken != 1 {
		t.Errorf("at the crab: %q, taken %d", refused, b.taken)
	}
}

// The snowman is out only while a GM has its season on: held out at the start, after a restart and once it has
// melted, pelting no one, and no snowball counts on it (the owner, 2026-12-25: "the snowman dont spawn unless
// triggered by gm").
func TestSnowBossStandsOnlyWhileItsSeasonIsOn(t *testing.T) {
	r := newMercRig(t)
	n, b, saved := r.snowman(5, 3, time.Second)
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "eqoa.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO npcseason (name, season) VALUES ('Giant Snowman', 'Giant Snowman')`); err != nil {
		t.Fatal(err)
	}
	load := func() {
		t.Helper()
		if _, _, err := r.w.LoadSpawnOnly(db); err != nil {
			t.Fatal(err)
		}
	}
	turn := func(on bool) {
		t.Helper()
		if _, err := db.SetSeason("Giant Snowman", on, "a GM"); err != nil {
			t.Fatal(err)
		}
		load()
	}
	out := func() bool {
		r.w.mu.RLock()
		defer r.w.mu.RUnlock()
		return r.w.snowBossStandingLocked(n, r.at(0)) != nil
	}
	load() // the server's start, the season never turned
	for d := time.Duration(0); d < 10*time.Second; d += 500 * time.Millisecond {
		r.bossTick(d)
	}
	if out() || !n.SpawnOnly {
		t.Fatal("it stands with no GM's word")
	}
	r.w.mu.Lock()
	volley := b.next
	r.w.mu.Unlock()
	if !volley.IsZero() {
		t.Error("it pelted while held out")
	}
	turn(true)
	if !out() {
		t.Fatal("the season on, it does not stand")
	}
	turn(false)
	if out() {
		t.Fatal("the season off, it still stands")
	}
	// melted, its season left on: once off it is made whole, and stays out until a GM's word
	turn(true)
	r.w.mu.Lock()
	b.taken = b.needed
	r.w.snowBossMeltLocked(b, n, r.at(20*time.Second))
	r.w.mu.Unlock()
	turn(false)
	r.bossTick(30 * time.Second)
	r.wrote(b, saved)
	load() // and a restart
	r.bossTick(31 * time.Second)
	if out() || n.Dead || b.round != 2 || b.taken != 0 {
		t.Fatalf("after the melt: out %v, dead %v, round %d, taken %d; want held out, whole, round 2", out(), n.Dead, b.round, b.taken)
	}
}
