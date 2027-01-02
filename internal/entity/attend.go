package entity

import (
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/eqoa/server/internal/session"
)

// attend.go — who is at the keyboard, the experience earned by who is not, and
// their looting (jibrish, 2026-12-22: "we need a means to detect afk pet xp, and
// prevent macro in game from afk looting corpses so afk pet groups kill
// everything").
//
// A pet fights on with nobody there, and a macro that presses attack opens the
// corpses. That keeps a camp going: an emptied corpse goes at once and its
// creature is back a respawn later, where one left full holds its creature down
// for its ten minutes (corpsesolo.go).
//
// A player is unattended once it has gone world.afk_minutes with neither
//
//   - a walk more than attendMove from where it last was attended, in its own
//     client's reports (a server's move, a summon or a respawn, is none); nor
//   - a chat line unlike its last one.
//
// A cast, an attack, a target, a pet's command and a corpse opened are no sign:
// a macro or auto-cast makes each of them, and nothing in the message tells it
// from a press. A macro can push the stick too, so a shuffle on the spot is
// none either; a program that walks a real way still passes. This is not /afk's
// rule (afk.go), a tag the player puts up itself.
//
// Every kill that pays an unattended player is counted on its stretch
// (AFKStretch) with whether pets and mercs did at least half of its damage, and
// handlers/afkxp.go writes the stretches to table afkxp for the GM panel's
// afk_xp. With world.afk_loot_block an unattended player opens no corpse, nor
// does its merc for it; a walk or a chat line lets it at once. Nothing else is
// taken: the experience is only counted.
//
// An account a GM exempted (autoexempt's afk_loot, a player with a disability:
// handlers/automation.go) is never unattended here: neither counted nor refused.

const (
	// attendMove is how far a player walks to count as there: past a shuffle a
	// macro makes, short of the walk to a next corpse.
	attendMove = 10.0
	// DefaultAFKMinutes is world.afk_minutes unset.
	DefaultAFKMinutes = 10
	// AFKMinutesMost is the most it takes.
	AFKMinutesMost = 240
	// afkLootTellEvery is how often a player is told why no corpse opens.
	afkLootTellEvery = 30 * time.Second
)

const afkLootLine = "You seem to be away, so corpses stay closed. Walk a few steps or say something to loot again."

// AFKRule is world.afk_minutes (0: nobody is unattended) and world.afk_loot_block.
type AFKRule struct {
	Minutes   int
	BlockLoot bool
}

// CheckAFKMinutes is whether n is one world.afk_minutes takes.
func CheckAFKMinutes(n int) error {
	if n < 0 || n > AFKMinutesMost {
		return fmt.Errorf("afk_minutes is 0 to %d (0: off)", AFKMinutesMost)
	}
	return nil
}

// attendState is when a player was last seen attended, and where.
type attendState struct {
	since    time.Time
	at       [3]float32
	line     string    // its last chat line, against one a macro repeats
	told     time.Time // of a corpse refused
	refused  EntityID  // the last corpse refused, and its death: counted once
	refusedD time.Time
}

// AFKStretch is what one player earned over one time unattended.
type AFKStretch struct {
	Character uint32
	Account   int
	Name      string
	Class     int
	Level     int
	World     uint8
	X, Z      float32
	Since     time.Time // last attended
	Last      time.Time // the last kill or refusal counted
	Kills     int       // paid, from afk_minutes on
	PetKills  int       // of them, those pets and mercs did at least half the damage of
	XP, PetXP int64     // before a boon, a debt or a mastery's share
	Group     int       // the most characters a kill paid
	GroupAway int       // and the most of them unattended at once
	Refused   int       // corpses kept closed
}

// SetAFKRule puts the rule in force at once.
func (w *World) SetAFKRule(r AFKRule) error {
	if err := CheckAFKMinutes(r.Minutes); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.afkRule = r
	return nil
}

// AFKRuleNow is the rule in force.
func (w *World) AFKRuleNow() AFKRule {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.afkRule
}

// SetAFKExempt is the accounts never unattended.
func (w *World) SetAFKExempt(accounts map[int]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.afkExempt = accounts
}

func (p *Player) attended(now time.Time) {
	p.attend.since, p.attend.at, p.attend.told = now, [3]float32{p.X, p.Y, p.Z}, time.Time{}
}

// attendMovedLocked is a 0x40 report taken, before the place it moved p from.
// A place already far off before the report was the server's move, which takes
// the anchor with it (afkMovedLocked's way).
func (w *World) attendMovedLocked(p *Player, before [3]float32, now time.Time) {
	if p.attend.since.IsZero() {
		p.attended(now) // just come in
		return
	}
	if afkDist(before, p.attend.at) > attendMove {
		p.attend.at = before
	}
	if afkDist([3]float32{p.X, p.Y, p.Z}, p.attend.at) > attendMove {
		p.attended(now)
	}
}

// ChatAttends is a chat line from sess's player: a sign it is there, unless it
// is its last one again.
func (w *World) ChatAttends(sess *session.Session, line string, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.sessionPlayerLocked(sess); p != nil && line != p.attend.line {
		p.attend.line = line
		p.attended(now)
	}
}

// unattendedLocked reports p unattended for the rule's time.
func (w *World) unattendedLocked(p *Player, now time.Time) bool {
	return p != nil && w.afkRule.Minutes > 0 && w.awayForLocked(p, time.Duration(w.afkRule.Minutes)*time.Minute, now)
}

// awayForLocked reports p with no sign of being there for d (the file's doc),
// an exempt account's never. Must be called with the lock held.
func (w *World) awayForLocked(p *Player, d time.Duration, now time.Time) bool {
	if w.afkExempt[p.AccountID] {
		return false
	}
	if p.attend.since.IsZero() {
		p.attended(now)
	}
	return now.Sub(p.attend.since) >= d
}

// afkStretchLocked is p's stretch, a new one when it was attended since the last.
func (w *World) afkStretchLocked(p *Player, now time.Time) *AFKStretch {
	s := w.afkStretches[p.CharServerID]
	if s == nil || !s.Since.Equal(p.attend.since) {
		if s != nil {
			w.afkEnded = append(w.afkEnded, *s)
		} else if w.afkStretches == nil {
			w.afkStretches = map[uint32]*AFKStretch{}
		}
		s = &AFKStretch{Character: p.CharServerID, Account: p.AccountID, Since: p.attend.since}
		w.afkStretches[p.CharServerID] = s
		log.Printf("Unattended: %s, since %s", p.Name, p.attend.since.UTC().Format(time.RFC3339))
	}
	s.Name, s.Class, s.Level = p.Name, p.Class, p.Level
	s.World, s.X, s.Z, s.Last = p.World, p.X, p.Z, now
	return s
}

// tallyPetDamageLocked is tallyDamageLocked for a pet's or a merc's hit.
func (w *World) tallyPetDamageLocked(npc *NPC, owner *Player, n int) {
	w.tallyDamageLocked(npc, owner, n)
	if npc != nil && owner != nil && n > 0 {
		w.noteFoughtLocked(npc, owner.ServerID) // fightshare.go
		npc.petDamage += int64(n)
	}
}

// petsKill reports whether pets and mercs did at least half of the players'
// damage on the creature.
func (n *NPC) petsKill() bool {
	var all int64
	for _, d := range n.damageBy {
		all += d
	}
	return n.petDamage > 0 && n.petDamage*2 >= all
}

// countAFKKillLocked counts a kill's experience on each unattended player it
// paid. paid is what each sharer got.
func (w *World) countAFKKillLocked(npc *NPC, paid map[*Player]int, now time.Time) {
	var away []*Player
	for p := range paid {
		if w.unattendedLocked(p, now) {
			away = append(away, p)
		}
	}
	pets := npc.petsKill()
	for _, p := range away {
		s := w.afkStretchLocked(p, now)
		s.Kills++
		s.XP += int64(paid[p])
		if pets {
			s.PetKills++
			s.PetXP += int64(paid[p])
		}
		s.Group, s.GroupAway = max(s.Group, len(paid)), max(s.GroupAway, len(away))
	}
}

// AFKLootHeld reports whether the player may open no corpse now, unattended.
func (w *World) AFKLootHeld(p *Player, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.afkRule.BlockLoot && w.unattendedLocked(p, now)
}

// AFKLootRefused is AFKLootHeld for a corpse the player tries: the corpse
// counted once, and the line to tell the player, "" when it was told lately (a
// macro tries many times a second).
func (w *World) AFKLootRefused(p *Player, id EntityID, died, now time.Time) (line string, refused bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.afkRule.BlockLoot || !w.unattendedLocked(p, now) {
		return "", false
	}
	if p.attend.refused != id || !p.attend.refusedD.Equal(died) {
		p.attend.refused, p.attend.refusedD = id, died
		w.afkStretchLocked(p, now).Refused++
	}
	if now.Sub(p.attend.told) < afkLootTellEvery {
		return "", true
	}
	p.attend.told = now
	return afkLootLine, true
}

// TakeAFKStretches is every stretch counted on since from, for table afkxp. One
// that ended is given once and let go.
func (w *World) TakeAFKStretches(from time.Time) []AFKStretch {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.afkEnded
	w.afkEnded = nil
	here := map[uint32]time.Time{}
	for _, p := range w.Players {
		here[p.CharServerID] = p.attend.since
	}
	for char, s := range w.afkStretches {
		since, in := here[char]
		ended := !in || !since.Equal(s.Since)
		if ended || !s.Last.Before(from) {
			out = append(out, *s)
		}
		if ended {
			delete(w.afkStretches, char)
		}
	}
	return out
}

// AFKPlayer is a player unattended now.
type AFKPlayer struct {
	Character uint32
	Account   int
	Name      string
	Class     int
	Level     int
	World     uint8
	X, Z      float32
	Group     uint32
	Pet       bool
	Since     time.Time
}

// AFKNow is the players unattended now, the longest first.
func (w *World) AFKNow(now time.Time) []AFKPlayer {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []AFKPlayer{}
	for _, p := range w.Players {
		if w.unattendedLocked(p, now) {
			out = append(out, AFKPlayer{Character: p.CharServerID, Account: p.AccountID, Name: p.Name, Class: p.Class, Level: p.Level,
				World: p.World, X: p.X, Z: p.Z, Group: p.GroupID, Pet: w.petOfLocked(p) != nil, Since: p.attend.since})
		}
	}
	slices.SortFunc(out, func(a, b AFKPlayer) int { return a.Since.Compare(b.Since) })
	return out
}
