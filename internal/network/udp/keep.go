package udp

// keep.go — a restart of the server that keeps the players in the world
// (claude-notes/session-keep-restart-20261106.md; the user, 2026-11-06: "is
// there a way to keep folks in world and not boot with a restart", "lets
// implement").
//
// Why a restart booted everyone: while the process was down the game port was
// closed, so each client's next datagram was answered "port unreachable", and
// CLIENT's DRDP library ends the route on that at once (drdp.cpp 3709,
// drdp_route_terminate). The new process then knew none of the connections.
//
// So the process re-execs itself in place (the same PID: systemd sees no
// restart) with the game's UDP socket open across the exec, and nothing answers
// unreachable: datagrams wait in the socket. Before the exec it stops reading
// and ticking (Pause), saves everyone as a shutdown does (SaveAll), writes each
// session down (Snapshot: the connection's numbers and unacknowledged messages,
// the character's extras, the client's entity slots, the groups), and stops
// sending (frozen). The new process takes the socket (InheritedConn), loads
// the world as always, and before it handles actions gives the creatures what
// was kept of them (entity/keepnpc.go: their places, hit points and deaths) and
// puts each session back (ResumeKept): the character built from its row as a
// login builds it, the slots and groups as they were. Once a client has
// reported where it stands it is sent a MemoryDump there (ResumeDump), as a respawn is, which brings its
// copy of the character in line. CLIENT waits about 30 s for a silent server
// (connection_set_failure(m_conn, 1000, 30000, 60000), viclient.cpp 1707); a
// code-only restart takes ~5 s. Anything that cannot be put back is told the
// server went down (0x07C0) and goes to its login, as before.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/handlers"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/weather"
)

// KeepVersion is the snapshot's format: a process reads only its own.
const KeepVersion = 1

// KeepMaxAge is the oldest snapshot a process resumes from: past it the
// clients have given up (CLIENT's 30 s).
const KeepMaxAge = 60 * time.Second

// The environment a process passes its next image: the socket's descriptor
// and the snapshot's file.
const (
	KeepFDEnv   = "EQOA_KEEP_FD"
	KeepFileEnv = "EQOA_KEEP_FILE"
)

const (
	// resumeReportWait is how long after a resumed client's first report
	// its dump goes: the reports it sent while the server was away come in
	// together, the newest last.
	resumeReportWait = 300 * time.Millisecond
	// With no report, make the dump eligible after resumeDumpMax.
	resumeDumpMax = 2 * time.Second
	// Don't start another expensive refresh once we've used half a normal
	// 100 ms tick. A single dump is indivisible. Do at least one if due.
	resumeDumpBudget = 50 * time.Millisecond
	// resumeLoadMax is the longest a resumed client's dump waits for a world
	// load under way (a teleport taken as it came back) to end: a client
	// that never arrives gets it then.
	resumeLoadMax = 90 * time.Second
)

// Snapshot is what a restart that keeps the sessions writes down.
type Snapshot struct {
	Version  int                `json:"version"`
	PID      int                `json:"pid"`
	Written  time.Time          `json:"written"`
	Sessions []KeptSession      `json:"sessions"`
	Groups   []entity.KeptGroup `json:"groups,omitempty"`
	// NPCs are the creatures that differ from what their rows make of them, and
	// Corpses what the opened corpses among them hold. A file with neither (one
	// from a binary before them: the format did not change, so it and a binary
	// rolled back to read each other's) leaves every NPC as its row makes it.
	NPCs    []entity.KeptNPC      `json:"npcs,omitempty"`
	Corpses []handlers.KeptCorpse `json:"corpses,omitempty"`
	// LootSalt and SpawnGens make each spawn's loot the same over a restart
	// (entity/spawnloot.go: loot determined at the spawn): the world's salt and every
	// row's spawn generation past 0. A file without them (a binary's before
	// 2026-11-18) draws a new salt: an unopened corpse rolls anew.
	LootSalt  uint64            `json:"loot_salt,omitempty"`
	SpawnGens map[uint32]uint32 `json:"spawn_gens,omitempty"`
	// Copies are the corpses of copies (a quest's, a trigger's, a GM's spawn: no
	// row makes them again) that lie (entity/keepcopy.go); a file without them
	// (a binary's before 2026-11-12) leaves them gone, as every restart did.
	Copies []entity.KeptCopy `json:"copies,omitempty"`
	// GMSpawns are the GMs' living spawns (#spawn, the panel's spawn_npc) and the
	// companions they brought (entity/keepgmspawn.go); a file without them (a
	// binary's before 2026-11-18) leaves them gone, as every restart did.
	GMSpawns []entity.KeptGMSpawn `json:"gm_spawns,omitempty"`
	// Bats are the vampires' bat camps' time hunted and the camps over
	// (entity/batcamp.go); a file without them starts both again.
	Bats *entity.KeptBats `json:"bats,omitempty"`
	// Dungeons are the dungeons' open instances, their creatures (alive and
	// corpses that lie) and who stands in them (entity/keepdungeon.go); a file
	// without them (a binary's before 2026-11-13) leaves every instance closed.
	Dungeons *entity.KeptDungeons `json:"dungeons,omitempty"`
	// Triggers are the GM triggers' runs under way (a raid encounter's step,
	// lock, clock and waits) and their living spawns (handlers/gmtriggerkeep.go);
	// a file without them (a binary's before 2026-11-14) ends every run, as before.
	Triggers *handlers.KeptTriggers `json:"triggers,omitempty"`
	// ItemLinks are the links in players' chat lines (handlers/itemlinks.go),
	// so each still opens after the restart. A file without them leaves the
	// links empty.
	ItemLinks []handlers.KeptItemLink `json:"item_links,omitempty"`
	// Weather are the GMs' weathers (weather/keep.go), each with the time it
	// had left and its own id; a file without them (a binary's before
	// 2026-11-16) leaves none, as every restart did.
	Weather []weather.KeptOverride `json:"weather,omitempty"`

	// Linked are the sessions reached through the machine this server moved
	// from (link.go); none on a server that never moved.
	Linked []string `json:"linked,omitempty"`
	// LinkedBy names the forwarder of each of Linked, in its order: a server
	// moved twice has two. A file without it means the only one.
	LinkedBy []string `json:"linked_by,omitempty"`

	// live are the sessions written, in Sessions' order: the old image beats
	// them through the hold (keepbeat.go).
	live []*session.Session
	// beat is the new image's beat over the sessions while it loads
	// (StartSnapshotBeat), stopped by ResumeKept as it puts them back
	beat *SnapshotBeat
}

// KeptSession is one session in a Snapshot: its connection, and with a
// character the World's and the handlers' parts of it.
type KeptSession struct {
	Session session.Kept         `json:"session"`
	Player  *entity.KeptPlayer   `json:"player,omitempty"`
	View    *entity.KeptView     `json:"view,omitempty"`
	Extras  *handlers.KeptExtras `json:"extras,omitempty"`
}

// pauseState is one Pause: the read loop closes parked when it stops.
type pauseState struct {
	once   sync.Once
	parked chan struct{}
}

var pauses sync.Map // *Listener -> *pauseState

// Pause stops the listener reading and ticking without closing its socket,
// and returns once the read loop has stopped, every packet it read has been
// handled, no tick is running and the work the ticks handed on is done; or an
// error past wait.
func (l *Listener) Pause(wait time.Duration) error {
	ps := &pauseState{parked: make(chan struct{})}
	pauses.Store(l, ps)
	l.paused.Store(true)
	until := time.Now().Add(wait)
	deadline := time.After(wait)
	if l.reading.Load() {
		select {
		case <-ps.parked:
		case <-deadline:
			return errors.New("the read loop did not stop")
		}
	}
	done := make(chan struct{})
	go func() { l.packets.Wait(); close(done) }()
	select {
	case <-done:
	case <-deadline:
		return errors.New("packets still being handled")
	}
	l.tickMu.Lock() // a tick running finishes; the next sees paused
	l.tickMu.Unlock()
	// and what the last ticks handed on beside them (entity/beside.go): each respawn
	// under way placed and told, nothing of them written past here
	if l.gameWorld != nil && !l.gameWorld.WaitBesideTick(time.Until(until)) {
		return errors.New("respawns or saves still under way")
	}
	return nil
}

// Unpause lets a paused listener read, tick and send again.
func (l *Listener) Unpause() {
	l.frozen.Store(false)
	l.paused.Store(false)
}

// park is the read loop's stop while paused.
func (l *Listener) park() {
	for l.paused.Load() {
		// each Pause's own word: one may follow a failed one's Unpause before this
		// loop has seen it
		if v, ok := pauses.Load(l); ok {
			ps := v.(*pauseState)
			ps.once.Do(func() { close(ps.parked) })
		}
		select {
		case <-l.ctx.Done():
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Snapshot writes down every session worth keeping: one with an account,
// not on its way out (replaced, terminating, or link-dead after a quit). The
// listener is paused.
func (l *Listener) Snapshot(now time.Time) *Snapshot {
	return l.snapshot(now, now)
}

func (l *Listener) snapshot(now, dungeonPause time.Time) *Snapshot {
	snap := &Snapshot{Version: KeepVersion, PID: os.Getpid(), Written: now}
	seen := map[*session.Session]bool{}
	l.sessionManager.ForEach(func(sess *session.Session) bool {
		if seen[sess] {
			return true // filed under two keys (GetOrCreateSession's routing)
		}
		seen[sess] = true
		if _, replaced := sess.ReplacedFor(); replaced || sess.PendingTermination() || sess.AccountID() == 0 {
			return true
		}
		if _, quit := sess.QuittingSince(); quit {
			return true
		}
		ks := KeptSession{Session: sess.Keep()}
		live := sess
		if sess.InGame() && l.gameWorld != nil {
			kp, ok := l.gameWorld.KeepPlayer(sess, now)
			if !ok {
				return true // in the game with no character: nothing to put back
			}
			ks.Player = &kp
			ex := handlers.KeepExtras(sess, l.gameWorld.SessionPlayer(sess))
			ks.Extras = &ex
			if sess.CharacterInWorld() {
				v := l.gameWorld.KeepView(sess)
				ks.View = &v
			}
		}
		snap.Sessions = append(snap.Sessions, ks)
		snap.live = append(snap.live, live)
		return true
	})
	if l.gameWorld != nil {
		snap.Groups = l.gameWorld.KeepGroups()
		snap.NPCs = l.gameWorld.KeepNPCs()
		snap.LootSalt, snap.SpawnGens = l.gameWorld.LootSeeds()
		snap.Copies = l.gameWorld.KeepCopies()
		snap.GMSpawns = l.gameWorld.KeepGMSpawns(now)
		snap.Bats = l.gameWorld.KeepBats()
		snap.Dungeons = l.gameWorld.KeepDungeons(dungeonPause)
		snap.Triggers = handlers.KeepTriggers(now)
		snap.Corpses = handlers.KeepCorpses()
		if l.gameWorld.Weather != nil {
			snap.Weather = l.gameWorld.Weather.Keep(now)
		}
	}
	snap.ItemLinks = handlers.KeepItemLinks()
	return snap
}

// Write puts the snapshot in path, whole or not at all, readable by its owner
// alone (it holds addresses and account ids).
func (s *Snapshot) Write(path string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadSnapshot is the snapshot at path when this process's last image wrote
// it (its PID: an exec keeps it), in this format, and under KeepMaxAge old; the
// file is removed either way, so it is read once.
func ReadSnapshot(path string, now time.Time) (*Snapshot, error) {
	return readSnapshot(path, now, os.Getpid())
}

// ReadMovedSnapshot is a snapshot another machine's process wrote, for a
// server that claims its sessions (ClaimSessions).
func ReadMovedSnapshot(path string, now time.Time) (*Snapshot, error) {
	return readSnapshot(path, now, 0)
}

// PeekSnapshot is ReadSnapshot leaving the file for a later image.
func PeekSnapshot(path string, now time.Time) (*Snapshot, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseSnapshot(path, b, now, os.Getpid())
}

// readSnapshot takes any process's snapshot for pid 0.
func readSnapshot(path string, now time.Time, pid int) (*Snapshot, error) {
	b, err := os.ReadFile(path)
	os.Remove(path)
	if err != nil {
		return nil, err
	}
	return parseSnapshot(path, b, now, pid)
}

func parseSnapshot(path string, b []byte, now time.Time, pid int) (*Snapshot, error) {
	var s Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	switch {
	case s.Version != KeepVersion:
		return nil, fmt.Errorf("%s: format %d, this server reads %d", path, s.Version, KeepVersion)
	case pid != 0 && s.PID != pid:
		return nil, fmt.Errorf("%s: written by process %d, this is %d", path, s.PID, pid)
	case now.Sub(s.Written) > KeepMaxAge:
		return nil, fmt.Errorf("%s: written %v ago", path, now.Sub(s.Written).Round(time.Second))
	}
	return &s, nil
}

// KeepOptions is how a restart that keeps the sessions goes.
type KeepOptions struct {
	File string // the snapshot
	// Notice is said to every player in the world before it starts.
	Notice string
	// Hold and Saved are the swap's handshake (tools/swap_keep.sh): with Hold
	// there, Saved is written once everyone is saved and written down, and
	// the exec waits (at most HoldMax) until Hold is gone, while the swap
	// runs its data step and puts the new binary in place.
	Hold, Saved string
	HoldMax     time.Duration
	// Exec becomes the next image (syscall.Exec; a test's own).
	Exe  string
	Args []string
	Env  []string
	Exec func(exe string, args, env []string) error
}

// KeepRestart restarts the process keeping its sessions: the notice, the
// pause, everyone saved, the sessions written down, sending stopped, the
// socket made to survive the exec, and the exec. It returns only when it
// failed, the listener going on as it was (its sessions untouched: what was
// saved is saved).
func (l *Listener) KeepRestart(o KeepOptions) error {
	start := time.Now()
	if l.conn == nil {
		return errors.New("no game socket")
	}
	if o.Exec == nil || o.File == "" {
		return errors.New("no exec or no snapshot file")
	}
	f, fd, err := inheritable(rawConn(l.conn))
	if err != nil {
		return fmt.Errorf("the game socket: %w", err)
	}
	if o.Notice != "" {
		log.Printf("Keep: %q told to %d players", o.Notice, l.tellInWorld(o.Notice))
	}
	if err := l.Pause(5 * time.Second); err != nil {
		l.Unpause()
		f.Close()
		return err
	}
	dungeonPause := time.Now()
	undo := func(err error) error {
		l.Unpause()
		f.Close()
		return err
	}
	l.standCreatures()
	l.SaveAll()
	snap := l.snapshot(time.Now(), dungeonPause)
	snap.Linked, snap.LinkedBy = linkedOf(l.conn, snap.Sessions)
	l.frozen.Store(true)
	// from here no send goes but the beats (keepbeat.go): the clients hear
	// from the server through the save, the swap's step and the exec
	beat := startKeepBeat(l.conn, snap.live)
	undo = func(err error) error {
		beat.Stop()
		l.Unpause()
		f.Close()
		return err
	}
	if err := snap.Write(o.File); err != nil {
		return undo(fmt.Errorf("the snapshot: %w", err))
	}
	in := 0
	for _, s := range snap.Sessions {
		if s.Session.CharacterInWorld {
			in++
		}
	}
	size := int64(0)
	if fi, err := os.Stat(o.File); err == nil {
		size = fi.Size()
	}
	log.Printf("Keep: %d sessions (%d in the world, %d groups), %d NPCs off their rows' state, %d copies' corpses, %d corpses' contents or kill groups, %d GM weathers and %d item links written to %s (%d KB), %v after the signal",
		len(snap.Sessions), in, len(snap.Groups), len(snap.NPCs), len(snap.Copies), len(snap.Corpses), len(snap.Weather), len(snap.ItemLinks), o.File, size/1024, time.Since(start).Round(time.Millisecond))
	if o.Hold != "" {
		if _, err := os.Stat(o.Hold); err == nil {
			if o.Saved != "" {
				os.WriteFile(o.Saved, []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"), 0o644)
			}
			holdUntil := time.Now().Add(o.HoldMax)
			for time.Now().Before(holdUntil) {
				if _, err := os.Stat(o.Hold); err != nil {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if _, err := os.Stat(o.Hold); err == nil {
				log.Printf("Keep: %s still there after %v: going on", o.Hold, o.HoldMax)
			}
		}
	}
	beats := beat.Stop()
	env := []string{KeepFDEnv + "=" + strconv.Itoa(fd), KeepFileEnv + "=" + o.File, KeepBeatsEnv + "=" + strconv.Itoa(beats)}
	for _, e := range o.Env {
		if !strings.HasPrefix(e, KeepFDEnv+"=") && !strings.HasPrefix(e, KeepFileEnv+"=") && !strings.HasPrefix(e, KeepBeatsEnv+"=") {
			env = append(env, e)
		}
	}
	log.Printf("Keep: becoming %s, the game socket as descriptor %d, %v after the signal (%d beats in the hold)", o.Exe, fd, time.Since(start).Round(time.Millisecond), beats)
	err = o.Exec(o.Exe, o.Args, env)
	os.Remove(o.File)
	return undo(fmt.Errorf("exec %s: %w", o.Exe, err))
}

// standCreatures tells every client in the world, as the restart freezes it, that
// the creatures stand where they stand (World.StandNPCs); two more rounds than one, as
// a tick sends each client only so many channels and the others next tick (TickSession).
func (l *Listener) standCreatures() {
	if l.gameWorld == nil {
		return
	}
	stood := l.gameWorld.StandNPCs()
	rdp := NewRDPHandler(l)
	told := 0
	l.sessionManager.ForEach(func(sess *session.Session) bool {
		if sess.CharacterInWorld() && !sess.PendingTermination() {
			for i := 0; i < 3; i++ {
				rdp.TickSession(sess)
			}
			told++
		}
		return true
	})
	log.Printf("Keep: %d NPCs were moving: %d clients told they stand", stood, told)
}

// WarnKeepRestart says text to every player in the world, a restart's warning
// (tools/swap_keep.sh's SIGUSR1), and reports how many it told.
func (l *Listener) WarnKeepRestart(text string) int {
	return l.tellInWorld(text)
}

// tellInWorld says text, a line about the server's update, to every player in
// the world and sends it at once.
func (l *Listener) tellInWorld(text string) int {
	var told []*session.Session
	l.sessionManager.ForEach(func(sess *session.Session) bool {
		if sess.CharacterInWorld() {
			told = append(told, sess)
		}
		return true
	})
	for _, sess := range told {
		handlers.SendUpdateLine(sess, text)
		l.flushSession(sess)
	}
	return len(told)
}

// KeepOpen is a descriptor of c that survives an exec (InheritedConn).
func KeepOpen(c *net.UDPConn) (int, error) {
	f, fd, err := inheritable(c)
	if err == nil {
		keptOpen = f
	}
	return fd, err
}

// keptOpen holds KeepOpen's copy from the collector until the exec.
var keptOpen *os.File

// InheritedConn is the game socket the last image of this process handed over
// (KeepFDEnv), nil when there is none; the variable is cleared so no later
// image takes a descriptor it does not hold.
func InheritedConn() (*net.UDPConn, error) {
	v := os.Getenv(KeepFDEnv)
	os.Unsetenv(KeepFDEnv)
	if v == "" {
		return nil, nil
	}
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 0 {
		return nil, fmt.Errorf("%s=%q", KeepFDEnv, v)
	}
	f := os.NewFile(uintptr(fd), "eqoa-game-udp")
	if f == nil {
		return nil, fmt.Errorf("%s=%d: no such descriptor", KeepFDEnv, fd)
	}
	defer f.Close()
	pc, err := net.FilePacketConn(f)
	if err != nil {
		return nil, fmt.Errorf("%s=%d: %w", KeepFDEnv, fd, err)
	}
	c, ok := pc.(*net.UDPConn)
	if !ok {
		pc.Close()
		return nil, fmt.Errorf("%s=%d is not a UDP socket", KeepFDEnv, fd)
	}
	giveRoom(c)
	return c, nil
}

// Adopt makes c the listener's socket: Start reads it rather than binding
// one (a restart's, InheritedConn).
func (l *Listener) Adopt(c gameConn) {
	l.conn, l.direct = c, nil
	if u, ok := c.(*net.UDPConn); ok {
		l.direct = directOf(u)
	}
}

// ResumeKept gives the creatures what was kept of them and puts the snapshot's
// sessions back, before the normal listener starts or ticks: each session
// under its key with its connection as it was; each character built from its
// row and given what was kept; then the groups, each client's entity slots, and
// its dump due once it reports (at once for one that was dead: it respawns). A
// session whose character cannot be built is told the server went down (0x07C0)
// and goes once that is sent.
// It returns how many sessions were put back and how many were told.
func (l *Listener) ResumeKept(snap *Snapshot, now time.Time) (resumed, told int) {
	type back struct {
		sess *session.Session
		ks   KeptSession
	}
	var in []back
	if l.gameWorld != nil {
		l.gameWorld.RestoreBats(snap.Bats)
	}
	// the creatures first: each client's slots go on describing them (RestoreView)
	if l.gameWorld != nil && (len(snap.NPCs) > 0 || snap.LootSalt != 0 || len(snap.Corpses) > 0 || len(snap.Copies) > 0 || len(snap.GMSpawns) > 0 || snap.Dungeons != nil || snap.Triggers != nil) {
		start := time.Now()
		r := l.gameWorld.RestoreNPCs(snap.NPCs)
		if n := l.gameWorld.RestoreLootSeeds(snap.LootSalt, snap.SpawnGens); n > 0 || snap.LootSalt != 0 {
			log.Printf("Keep: loot seeds back: the salt and %d spawns' generations", n)
		}
		// the copies' corpses before anything else takes an id (a pet, a merc)
		ids, lost := l.gameWorld.RestoreCopies(snap.Copies)
		copies := len(ids)
		// the GMs' living spawns, as early: their ids too
		gids, glost := l.gameWorld.RestoreGMSpawns(snap.GMSpawns)
		for from, to := range gids {
			ids[from] = to
		}
		// the dungeons' instances and their creatures, before the players who stand in them
		dids, dr := l.gameWorld.RestoreDungeons(snap.Dungeons)
		for from, to := range dids {
			ids[from] = to
		}
		// the GM triggers' runs and their living spawns, their dead ones' corpses found by ids
		tids, tr := handlers.RestoreTriggers(snap.Triggers, ids, now)
		for from, to := range tids {
			ids[from] = to
		}
		corpses := handlers.RestoreCorpsesAs(snap.Corpses, ids)
		log.Printf("Keep: of %d NPCs written, %s; %d of %d copies' corpses made again (%d not); %d of %d GMs' spawns alive again (%d not); dungeons: %d instances made again (%d not), %d creatures alive and %d corpses (%d not made), %d characters to put back in them; triggers: %d runs made again (%d not), %d spawns alive and %d lying dead (%d not made); %d of %d corpses' contents and kill groups as they were; in %v",
			len(snap.NPCs), r, copies, len(snap.Copies), lost, len(gids), len(snap.GMSpawns), glost, dr.Insts, dr.InstsLost, dr.Alive, dr.Dead, dr.NPCsLost, dr.Players,
			tr.Runs, tr.RunsLost, tr.Alive, tr.Corpses, tr.Lost, corpses, len(snap.Corpses), time.Since(start).Round(time.Millisecond))
	}
	// the GMs' weathers, before any client is sent its weather
	if l.gameWorld != nil && l.gameWorld.Weather != nil && len(snap.Weather) > 0 {
		n, bad := l.gameWorld.Weather.Restore(snap.Weather, now)
		for _, err := range bad {
			log.Printf("Keep: %v", err)
		}
		log.Printf("Keep: %d of %d GM weathers as they were", n, len(snap.Weather))
	}
	// the links in players' chat lines, which still open
	if len(snap.ItemLinks) > 0 {
		log.Printf("Keep: %d of %d item links as they were", handlers.RestoreItemLinks(snap.ItemLinks), len(snap.ItemLinks))
	}
	// every connection back first, and beaten while the characters are built
	// (keepbeat.go): building them takes a while each, one after another
	var conns []back
	var beaten []*session.Session
	input := &keepInput{}
	if snap.beat != nil {
		snap.beat.Stop() // the copies' numbers into the snapshot, before it is read
		input = snap.beat.input
	}
	snap.beat = nil
	for _, ks := range snap.Sessions {
		allowed := l.PlayerTermsAllowed == nil || l.PlayerTermsAllowed(ks.Session.AccountID)
		refusal := protocol.OpcodeBadLoginPassword
		if allowed && l.GMOnly != nil && !l.GMOnly(ks.Session.AccountID) {
			allowed, refusal = false, handlers.GMOnlyRefusal
		}
		if !allowed {
			ks.Session.Unacked = nil
			ks.Session.Pending = nil
		}
		sess, err := l.sessionManager.Resume(ks.Session)
		if err != nil {
			log.Printf("Keep: %v", err)
			continue
		}
		addr := sess.RemoteAddr()
		sess.SetSendFunc(func(data []byte) error { return l.SendTo(data, addr) })
		if !allowed {
			handlers.SendDisconnect(sess, refusal)
			if l.conn != nil {
				l.flushSession(sess)
			}
			// ResumeKept runs before the listener starts. Leave no authenticated
			// session for the incoming game traffic waiting on the socket.
			l.sessionManager.RemoveSession(sess)
			told++
			continue
		}
		conns = append(conns, back{sess, ks})
		beaten = append(beaten, sess)
	}
	stopInput := input.start(l.conn, beaten)
	defer stopInput()
	if l.conn != nil && len(beaten) > 0 {
		beat := startKeepBeat(l.conn, beaten)
		defer beat.Stop()
	}
	endResume := handlers.BeginResume() // what the characters share, once for all (handlers/keepbatch.go)
	defer endResume()
	for _, c := range conns {
		sess, ks := c.sess, c.ks
		if testResumeEach != nil {
			testResumeEach(sess) // a character's building, as long as a test makes it
		}
		if ks.Session.InGame && ks.Player != nil {
			ex := handlers.KeptExtras{}
			if ks.Extras != nil {
				ex = *ks.Extras
			}
			if _, err := handlers.ResumeCharacter(sess, ex, *ks.Player, now); err != nil {
				log.Printf("Keep: %s ('%s'): %v; told the server went down", ks.Session.Addr, ks.Player.Name, err)
				handlers.SendDisconnect(sess, protocol.OpcodeServerUpdatingDC)
				sess.MarkReplaced() // kept only to deliver it (ReplacedGrace)
				told++
				continue
			}
		}
		in = append(in, back{sess, ks})
		resumed++
	}
	endResume()
	if l.gameWorld != nil && len(snap.Groups) > 0 {
		n, err := l.gameWorld.RestoreGroups(snap.Groups)
		if err != nil {
			log.Printf("Keep: groups: %v", err)
		}
		log.Printf("Keep: %d of %d groups formed again", n, len(snap.Groups))
	}
	if l.gameWorld != nil {
		// the instances' groups are theirs again: those in the dungeons get a mover's grace (entity/keepdungeon.go)
		if n := l.gameWorld.DungeonsResumed(time.Now()); n > 0 {
			log.Printf("Keep: %d players back in their dungeon instances", n)
		}
	}
	for _, b := range in {
		if l.gameWorld != nil && b.ks.View != nil && b.ks.Session.CharacterInWorld {
			kept, gone := l.gameWorld.RestoreView(b.sess, *b.ks.View)
			log.Printf("Keep: %s ('%s'): %d entities kept in view, %d taken away", b.ks.Session.Addr, b.ks.Player.Name, kept, gone)
		}
		if b.ks.Session.CharacterInWorld && b.ks.Player != nil {
			wait := resumeDumpMax
			if b.ks.Player.Dead {
				wait = 0
			}
			b.sess.SetResumeDump(now.Add(wait), b.ks.Player.Dead)
			l.refresh.expected++
		}
	}
	stopInput()
	l.held = input.other
	received, accepted := 0, 0
	for _, b := range in {
		if n := input.deliver(l, b.sess); n > 0 {
			received++
			accepted += n
		}
	}
	log.Printf("Keep: %d reliable messages held for %d sessions, %d packets deferred, %d inputs over capacity", accepted, received, len(l.held), input.overflow)
	if l.refresh.expected > 0 {
		l.refresh.deadline = time.Now().Add(30 * time.Second)
	}
	return resumed, told
}

// testResumeEach, when set, runs as each session's character is built.
var testResumeEach func(*session.Session)

// Leave a deferred refresh pending, including its moved/dead flags. Every
// session still gets its normal packet and timeout processing on this tick.
func takeResumeWithinBudget(sess *session.Session, now time.Time, spent time.Duration) (bool, bool) {
	if spent >= resumeDumpBudget || sess.WorldLoadUnderway(now, resumeLoadMax) {
		return false, false
	}
	return sess.TakeResumeDue(now)
}

// resumeDump queues a resumed session's dump (handlers.ResumeDump).
func (l *Listener) resumeDump(sess *session.Session, dead bool) {
	if !handlers.ResumeDump(sess, dead) {
		log.Printf("Keep: %s has no character for its dump", sess.RemoteAddr())
		return
	}
	what := "where it stands"
	if dead {
		what = "respawned home (it was dead)"
	}
	log.Printf("Keep: %s's dump queued, %s", sess.RemoteAddr(), what)
	l.refresh.queued(sess)
}

// ResumeKept counts reconstructed sessions before normal traffic starts.
// Report separately how many clients acknowledged the reliable line queued
// after their dump, including every preceding fragment. Tick goroutine only.
type keepRefresh struct {
	expected int
	deadline time.Time
	targets  map[*session.Session]uint16
}

func (r *keepRefresh) queued(s *session.Session) {
	if r.expected == 0 {
		return
	}
	if r.targets == nil {
		r.targets = make(map[*session.Session]uint16)
	}
	r.targets[s] = s.Connection().CurrentMessageSeq()
}

func (r *keepRefresh) confirmed() int {
	n := 0
	for s, target := range r.targets {
		ack := s.Connection().ClientLastReceivedMessage()
		if ack == target || session.SeqAfter(ack, target) {
			n++
		}
	}
	return n
}

func (r *keepRefresh) check(now time.Time) {
	if r.expected == 0 || now.Before(r.deadline) {
		return
	}
	log.Printf("Keep: after 30s, %d of %d in-world clients acknowledged their refresh (%d queued)", r.confirmed(), r.expected, len(r.targets))
	*r = keepRefresh{}
}
