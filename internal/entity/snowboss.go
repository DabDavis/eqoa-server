package entity

import (
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// snowboss.go — a snowball boss: the Giant Snowman of Freeport (the owner, 2026-12-25: "lets make a fake raid
// boss for freeport a giant snowman that doesnt attack but aoes snowballs and the boss takes damage only from
// snowballs and dies after 4 million snowballs", "make it a trigger for gms").
//
// An npcs row named in table snowboss (database/snowboss.go) is one. It is unattackable (npc_type's 0x80), so no
// weapon, spell, pet or area reaches it, and it harms nothing: only snowballs count against it, the Automatic
// Snowball Launcher's (snowlauncher.go) and a thrown Snowball's (moogieitems.go), each 1 of its `needed`
// (4,000,000), from `radius` of it. Its health shows what is left. Every `every` seconds it pelts at most
// snowBossTargets of the players within `radius` it can see, picked at random, each 1 hit point (never below 1,
// none off a Hardcore character), a Snowball's harm. What it has taken is kept in the table over restarts and
// its season going off and on. At `needed` it melts: everyone told, with its three best throwers; `linger`
// seconds later its season goes off (OnSnowBossMelted: the trigger's season step), and the next time it comes
// out it is whole again, the next round.
//
// It stands by its season (table npcseason: seasons.go), which the GMs' trigger "Giant Snowman" turns.

const (
	// snowBossTargets is the most players one volley pelts (two casts of eight, all a cast holds: area.go).
	snowBossTargets = 16
	// snowBossShown is how many of the launchers' shots at it a second everyone sees; past that a shot is
	// shown to its thrower alone (a crowd's would be hundreds a second to every client near).
	snowBossShown = 8
	// snowBossPeltGap is the least time between two "pelts you" lines to a player.
	snowBossPeltGap = 30 * time.Second
	// snowBossOwnEvery: a thrower is told their own count each so many of theirs.
	snowBossOwnEvery = 250
	// snowBossSaveEvery is the least time between two writes of its count.
	snowBossSaveEvery = 2 * time.Second
	// snowBossNoRespawn keeps its melted corpse from getting up before its season goes off.
	snowBossNoRespawn = 1000 * time.Hour
)

// snowBossRGB is the colour of its lines to everyone (the GMs' yellow).
var snowBossRGB = [3]byte{0xFF, 0xE0, 0x40}

// snowThrower is what one character has landed on a boss this round.
type snowThrower struct {
	name    string
	hits    int
	changed bool // to be written
}

// snowBoss is one snowball boss (its row of table snowboss, and what is kept of it in play).
type snowBoss struct {
	id                   EntityID
	needed, taken, round int
	radius               float32
	every, linger        time.Duration
	melted               time.Time // zero while it stands
	season               string

	hits     map[uint32]*snowThrower // by character
	next     time.Time               // its next volley
	peltedAt map[EntityID]time.Time  // a player's last "pelts you" line
	shownAt  time.Time               // the second the shown shots are counted in
	shown    int
	offAsked bool // its season's going off asked for

	dirty, saving bool
	savedAt       time.Time
}

// snowBossSaveFunc writes a boss's count (database.SaveSnowBoss).
type snowBossSaveFunc func(npc int64, taken, round int, melted int64, hits []database.SnowBossHit) error

// LoadSnowBosses reads tables snowboss and snowbosshits (the server's start). It reports how many there are.
func (w *World) LoadSnowBosses(db *database.SQLiteDB) (int, error) {
	rows, err := db.SnowBosses()
	if err != nil {
		return 0, fmt.Errorf("snowboss: %w", err)
	}
	bosses := make(map[EntityID]*snowBoss, len(rows))
	for _, r := range rows {
		b := &snowBoss{id: EntityID(r.NPCID), needed: max(r.Needed, 1), taken: max(r.Taken, 0), round: max(r.Round, 1),
			radius: float32(r.Radius), every: time.Duration(r.Every * float64(time.Second)),
			linger: time.Duration(r.Linger * float64(time.Second)), season: r.Season,
			hits: map[uint32]*snowThrower{}, peltedAt: map[EntityID]time.Time{}}
		if b.radius <= 0 {
			b.radius = SnowballRange
		}
		if b.every <= 0 {
			b.every = 3 * time.Second
		}
		if r.Melted > 0 {
			b.melted = time.Unix(r.Melted, 0)
		}
		hits, err := db.SnowBossHits(r.NPCID, b.round)
		if err != nil {
			return 0, fmt.Errorf("snowbosshits: %w", err)
		}
		for _, h := range hits {
			b.hits[h.ServerID] = &snowThrower{name: h.Name, hits: h.Hits}
		}
		bosses[b.id] = b
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.snow, w.snowSave = bosses, db.SaveSnowBoss
	return len(bosses), nil
}

// OnSnowBossMelted sets the hook that turns a melted boss's season off.
func (w *World) OnSnowBossMelted(fn func(season string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.snowMelted = fn
}

// TargetsSnowBoss is whether the object the session names is a snowball boss standing (a Snowball's mark:
// handlers/potion.go).
func (w *World) TargetsSnowBoss(sess *session.Session, objectID uint32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	n, ok := w.entitySeenByLocked(sess, objectID).(*NPC)
	return ok && n != nil && w.snowBossStandingLocked(n, time.Now()) != nil
}

// snowBossStandingLocked is the boss n is, standing: in the world, not melted. nil else. Must be called with the
// lock held.
func (w *World) snowBossStandingLocked(n *NPC, now time.Time) *snowBoss {
	b := w.snow[n.ServerID]
	if b == nil || n.Dead || !b.melted.IsZero() || n.hiddenAt(now) {
		return nil
	}
	return b
}

// snowReachLocked is how far from n a snowball may be thrown at it: a boss's radius, else SnowballRange. Must
// be called with the lock held.
func (w *World) snowReachLocked(n *NPC) float32 {
	if b := w.snow[n.ServerID]; b != nil {
		return b.radius
	}
	return SnowballRange
}

// snowBossHitLocked counts one snowball of p's on the boss n is: false where n is no boss standing. Must be
// called with the lock held.
func (w *World) snowBossHitLocked(sess *session.Session, p *Player, n *NPC, now time.Time) bool {
	b := w.snowBossStandingLocked(n, now)
	if b == nil {
		return false
	}
	b.taken++
	t := b.hits[p.CharServerID]
	if t == nil {
		t = &snowThrower{}
		b.hits[p.CharServerID] = t
	}
	t.name = p.Name
	t.hits++
	t.changed, b.dirty = true, true
	n.HP = max(1, b.needed-b.taken)
	if sess != nil {
		if tid := w.objectIDSeenByLocked(sess, n.ServerID); tid != 0 {
			w.sendDamageIndication(sess, sess.PlayerObjectID(), -1, tid, 0)
		}
		if t.hits%snowBossOwnEvery == 0 {
			w.sendChatToSession(sess, fmt.Sprintf("You have hit the %s with %s snowballs.", n.Name, commas(t.hits)))
		}
	}
	switch step := max(b.needed/16, 1); {
	case b.taken >= b.needed:
		w.snowBossMeltLocked(b, n, now)
	case b.taken%step == 0:
		w.snowBossTellAllLocked(fmt.Sprintf("The %s has been hit by %s snowballs! %s to go.",
			n.Name, commas(b.taken), commas(b.needed-b.taken)))
		log.Printf("Snowboss: %q has taken %d of %d", n.Name, b.taken, b.needed)
	}
	return true
}

// snowBossShowLocked shows a shot at the boss: to everyone while fewer than snowBossShown have been this second,
// else to its thrower alone. Must be called with the lock held.
func (w *World) snowBossShowLocked(sess *session.Session, p *Player, n *NPC, b *snowBoss, fx uint32, now time.Time) {
	if now.Sub(b.shownAt) >= time.Second {
		b.shownAt, b.shown = now, 0
	}
	if b.shown < snowBossShown {
		b.shown++
		w.broadcastCastLocked(p, n.ServerID, 0, fx)
		return
	}
	if sess != nil {
		if tid := w.objectIDSeenByLocked(sess, n.ServerID); tid != 0 {
			w.sendCastingCombat(sess, sess.PlayerObjectID(), tid, 0, fx)
		}
	}
}

// snowBossMeltLocked is its death: everyone told, with its best throwers. Must be called with the lock held.
func (w *World) snowBossMeltLocked(b *snowBoss, n *NPC, now time.Time) {
	b.melted, b.dirty, b.savedAt = now, true, time.Time{}
	n.HP = 0
	w.killNPC(n)
	n.RespawnTime, n.RespawnMax = snowBossNoRespawn, 0
	w.snowBossTellAllLocked(fmt.Sprintf("The %s melts under %s snowballs!", n.Name, commas(b.taken)))
	if top := b.best(3); top != "" {
		w.snowBossTellAllLocked("Its best throwers: " + top + ".")
	}
	log.Printf("Snowboss: %q melted, round %d, %d snowballs; best: %s", n.Name, b.round, b.taken, b.best(10))
}

// best is the n characters who landed the most this round, "Name (count)", comma separated.
func (b *snowBoss) best(n int) string {
	all := make([]*snowThrower, 0, len(b.hits))
	for _, t := range b.hits {
		all = append(all, t)
	}
	slices.SortFunc(all, func(x, y *snowThrower) int {
		if x.hits != y.hits {
			return y.hits - x.hits
		}
		return strings.Compare(x.name, y.name)
	})
	var out []string
	for _, t := range all[:min(n, len(all))] {
		out = append(out, fmt.Sprintf("%s (%s)", t.name, commas(t.hits)))
	}
	return strings.Join(out, ", ")
}

// snowBossTellAllLocked says a line to everyone in the game. Must be called with the lock held.
func (w *World) snowBossTellAllLocked(line string) {
	if w.SessionManager == nil {
		return
	}
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if s.CharacterInWorld() {
			w.sendColoredLocked(s, line, snowBossRGB)
		}
		return true
	})
}

// snowBossSystem keeps the snowball bosses: their health from their counts, their volleys, their melting and the
// writing of their counts. Every tick; must be called with the lock held.
func (w *World) snowBossSystem(now time.Time) {
	for id, b := range w.snow {
		n := w.NPCs[id]
		if n == nil {
			continue
		}
		if n.hiddenAt(now) { // its season off
			if !b.melted.IsZero() {
				w.snowBossRenewLocked(b, n)
			}
			continue
		}
		n.RoamRadius = 0
		if !b.melted.IsZero() {
			if !n.Dead { // a restart made it anew
				n.HP = 0
				w.killNPC(n)
			}
			n.RespawnTime, n.RespawnMax = snowBossNoRespawn, 0
			if !b.offAsked && now.Sub(b.melted) >= b.linger && b.season != "" && w.snowMelted != nil {
				b.offAsked = true
				go w.snowMelted(b.season)
			}
			continue
		}
		if n.Dead { // a GM's kill: it stands on
			w.respawnNPCLocked(n)
		}
		n.MaxHP, n.HP = b.needed, max(1, b.needed-b.taken)
		if !now.Before(b.next) {
			b.next = now.Add(b.every)
			w.snowBossVolleyLocked(b, n, now)
		}
	}
	w.snowBossSaveLocked(now)
}

// snowBossRenewLocked makes a melted boss whole for its next round. Must be called with the lock held.
func (w *World) snowBossRenewLocked(b *snowBoss, n *NPC) {
	if n.Dead {
		w.respawnNPCLocked(n)
	}
	n.RespawnTime, n.RespawnMax = w.respawnWindowLocked(n.ServerID)
	b.melted, b.taken, b.offAsked = time.Time{}, 0, false
	b.round++
	b.hits, b.dirty, b.savedAt = map[uint32]*snowThrower{}, true, time.Time{}
	log.Printf("Snowboss: %q is whole again, round %d", n.Name, b.round)
}

// snowBossVolleyLocked pelts at most snowBossTargets of the players near the boss it can see. Must be called with
// the lock held.
func (w *World) snowBossVolleyLocked(b *snowBoss, n *NPC, now time.Time) {
	var near []*Player
	for _, p := range w.Players {
		if p.World != n.World || p.GMHidden || p.Invisible() || !w.npcSharesLocked(n, p) || !w.noticeableSeenLocked(p) {
			continue
		}
		if dist3(n.X, n.Y, n.Z, p.X, p.Y, p.Z) > b.radius || !w.inSightLocked(n.World, n.X, n.Y, n.Z, p.X, p.Y, p.Z) {
			continue
		}
		near = append(near, p)
	}
	if len(near) == 0 {
		return
	}
	rand.Shuffle(len(near), func(i, j int) { near[i], near[j] = near[j], near[i] })
	near = near[:min(len(near), snowBossTargets)]
	for chunk := range slices.Chunk(near, areaShown+1) {
		var others []EntityID
		for _, p := range chunk[1:] {
			others = append(others, p.ServerID)
		}
		w.broadcastNPCCastLocked(n, chunk[0].ServerID, 0, SnowballFX, others...)
	}
	for _, p := range near {
		took := 0
		if p.HP > 1 && !p.HardcoreBound() {
			took = 1
			p.HP--
			p.StatsDirty = true
		}
		s := w.findSessionByEntityIDLocked(p.ServerID)
		if s == nil {
			continue
		}
		if cid := w.objectIDSeenByLocked(s, n.ServerID); cid != 0 {
			w.sendDamageIndication(s, cid, -took, s.PlayerObjectID(), 0)
		}
		if now.Sub(b.peltedAt[p.ServerID]) >= snowBossPeltGap {
			b.peltedAt[p.ServerID] = now
			w.sendChatToSession(s, fmt.Sprintf("The %s pelts you with snowballs!", n.Name))
		}
	}
}

// snowBossSaveLocked writes the counts that changed, off the lock, one write a boss at a time. Must be called
// with the lock held.
func (w *World) snowBossSaveLocked(now time.Time) {
	for _, b := range w.snow {
		if w.snowSave == nil || !b.dirty || b.saving || now.Sub(b.savedAt) < snowBossSaveEvery {
			continue
		}
		var hits []database.SnowBossHit
		var changed []*snowThrower
		for char, t := range b.hits {
			if t.changed {
				t.changed = false
				changed = append(changed, t)
				hits = append(hits, database.SnowBossHit{ServerID: char, Name: t.name, Hits: t.hits})
			}
		}
		var melted int64
		if !b.melted.IsZero() {
			melted = b.melted.Unix()
		}
		b.dirty, b.saving, b.savedAt = false, true, now
		save, id, taken, round := w.snowSave, int64(b.id), b.taken, b.round
		go func() {
			err := save(id, taken, round, melted, hits)
			w.mu.Lock()
			defer w.mu.Unlock()
			b.saving = false
			if err != nil { // written again at the next turn
				log.Printf("Snowboss: saving its count: %v", err)
				b.dirty = true
				for _, t := range changed {
					t.changed = true
				}
			}
		}()
	}
}

// commas is n with its thousands marked.
func commas(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
