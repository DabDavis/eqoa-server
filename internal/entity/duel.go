package entity

import (
	"fmt"
	"log"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// Duels (the user, 2026-10-29: "lets add dueling, the corsten had it in
// memory i believe", then "dueling damage is reduce by half vs players").
//
// SOE's live build (eqoa-live-1500, resident in the retail save states) had
// them: a duel part in VIClient (+0x50DE8), the VIWndDuel window and two
// opcodes of their own, 0x1501 up and 0x1502 down (duelwire.go,
// claude-notes/duel-20261029.md). The Frontiers disc every client of ours
// follows has none of it, and its TargetInRange refuses a player against a
// player or a pet, so a duel reaches a disc client the way the reference server's must
// (claude-notes/f3-pass-20261026c.md): its opponent shown to it as a
// creature (duelViewLocked). A client that took the duel offer (0x7E09:
// vanilla with the live window ported) is told the live way instead and sees
// players as players, as the live client did (its own TargetInRange asks its
// duel part).
//
// One duel at a time a player: asked (an invitation for DuelInviteTime),
// counting down (DuelCountdown, said in chat as SOE's server said it: petition
// 1063) or on. Its two fight with melee, harmful spells and their pets, every hit at
// DuelDamageShare; nobody else can hurt them through it (a third player's
// harm is refused as before), and heals and buffs land as ever. Nothing dies
// of a duel: a hit the loser cannot take leaves it DuelLoserHP and ends the
// duel (no death, no XP, no debt, no faction, no loot), as does surrender,
// staying past the field duel's radius for duelRangeGrace, leaving the arena
// instance, changing worlds, logging out, or reaching DuelMaxTime (a draw).
// At the end both are players to each other again, their duel's spells come
// off each other, and those within DuelHeardWithin of it hear who won.

// The duel's numbers, one place.
const (
	// DuelDamageShare is what a duel's hits land at: the user's "reduce by
	// half vs players", for a duelist's or a pet's, melee or spell.
	DuelDamageShare = 0.5
	// DuelInviteTime is how long an invitation stands: the live client's
	// invitation record starts its timer at 20000 ms (0x1502 sub 2's handler,
	// live 0x012E4BA4) and its window counts the last ten seconds down.
	DuelInviteTime = 20 * time.Second
	// DuelCountdown is the time between the accept (both wagers' accepts in
	// the live window) and the fight, told to the two in chat as SOE's server
	// told it (petition 1063: "Duel starts in 15 seconds.", every
	// 5 seconds, then "3", "2", "1", "START"; the live client's words hold
	// none of it, so its server sent them): no hit of the duel lands before
	// it ends. Their dying, going or parting past duelSetupRange calls the
	// duel off, its stakes back, as in the wager window.
	DuelCountdown = 15 * time.Second
	// DuelStartRange is how near the two must stand to challenge and to begin
	// (ours: the live client checks no distance).
	DuelStartRange float32 = 30
	// duelSetupRange is the maximum separation before the fight starts.
	duelSetupRange float32 = 120
	// DuelArenaRadius is measured from the field duel's starting midpoint.
	// Freeport's well is about 96 units from its west gate.
	DuelArenaRadius float32 = 100
	// duelRangeGrace is how long a duelist can stay outside that radius.
	duelRangeGrace = 5 * time.Second
	// DuelLoserHP is what a hit the loser could not take leaves it.
	DuelLoserHP = 1
	// HardcoreDuelHP is what a Hardcore duelist is healed to at a duel's end
	// when it has less (petition 2401).
	HardcoreDuelHP = 50
	// DuelMaxTime ends a duel that long with no winner.
	DuelMaxTime = 10 * time.Minute
	// DuelAskAgain is how soon a player may challenge again (a box at a time).
	DuelAskAgain = 5 * time.Second
	// DuelHeardWithin is who hears a duel's end besides its two: the players
	// within it of the duel's centre (chat's say radius).
	DuelHeardWithin float32 = 200
	// duelSnare is a duel opponent's slow on the run speed (ours: no slow on
	// a player was ever recorded).
	duelSnare float32 = 0.5
	// DuelWagerTime is how long the live wager window may stay open before
	// the duel is called off (ours).
	DuelWagerTime = 2 * time.Minute
	// DuelMaxWager is the most a side may stake: the live deposit window's
	// eight digits (its cursor at 8, VIWndDeposit's m_digit[9]).
	DuelMaxWager = 99999999
)

// The live words (eqoa-live-1500's WORDS.TXT rows, the disc has none of them).
const (
	duelWordExpired     = "The duel invitation has expired."        // 1859
	duelWordDeclinedYou = "Your duel invitation has been declined." // 1860
	duelWordDeclinedBy  = "%s declined your duel invitation."       // 1861
	duelWordSelf        = "You cannot duel yourself."               // 1862
	duelWordInvalid     = "Invalid target."                         // 1863
	duelWordChallenges  = "%s challenges you to a duel."            // 1866
	duelWordCancel      = "Cancel duel?"                            // 1872
	duelWordInDuel      = "%s is in a duel."                        // 1883
	duelWordAccept      = "Accept"                                  // 1779
	duelWordDecline     = "Decline"                                 // 157
)

// The live client's colours for its duel lines (0x012D29F8's VIColor32F):
// orange for the duel's words, red for a refusal.
var (
	duelOrange = [3]byte{255, 163, 71} // (1.0, 0.64, 0.28)
	duelRed    = [3]byte{255, 64, 64}  // (1.0, 0.25, 0.25)
)

// duelPhase is where a duel stands.
type duelPhase byte

const (
	duelAsked     duelPhase = iota + 1 // an invitation, waiting for its answer
	duelWager                          // the live wager window, both sides staking (both have it)
	duelOn                             // the fight
	duelCountdown                      // accepted: the countdown to the fight (DuelCountdown)
)

// Duel is one duel between two players.
type Duel struct {
	ID      uint32     // the live client's duel and invitation id (never 0, never above duelIDMask)
	A, B    EntityID   // the challenger and the challenged
	who     [2]*Player // the two as they were asked: a new login under the same id is not them
	Phase   duelPhase
	Arena   bool      // the private Neriak match selected by the challenger
	Expires time.Time // an invitation's end
	Began   time.Time // the fight's start
	Starts  time.Time // the countdown's end, when the fight begins
	said    int       // the countdown's last second said (duelCountLocked)
	World   uint8
	// Stake is the tunar each side stakes, [0] the challenger's; Wager the
	// challenge's own (both stake it: a client without the live window sets
	// its wager in the challenge); held: the stakes are out of the purses,
	// paid to the winner at the end (duelpurse.go)
	Stake    [2]int
	Wager    int
	held     bool
	accept   [2]bool   // the wager window's accepts
	until    time.Time // the wager window's end
	windowed bool      // it went through the wager window
	X, Y, Z  float32   // the centre: halfway between the two as the fight began

	instance      uint32       // the instance where the fight began
	rangeDeadline [2]time.Time // one deadline per player, reset on returning within range

	// sent is the opponent's and its pet's object ids each side's live
	// window was last told (0x1502 sub 7), [0] the challenger's
	sent [2][2]uint32
	// pets: a side's pet fights in the duel; petOut: its pet was left at a
	// hit point and is out of it (that pet: a new one is in again,
	// duelNewPetLocked); petTarget: what it fights (the opponent
	// or the opponent's pet)
	pets      map[EntityID]bool
	petOut    map[EntityID]bool
	petTarget map[EntityID]EntityID
	// struck: the opponent hurt this side or its pet; petStruck: its pet
	// (the pets' stances: pet.go)
	struck    map[EntityID]bool
	petStruck map[EntityID]bool

	// pvp: not a duel but two flagged players' fight, made for the moment and
	// in no table (pvp.go): its hits are PvPDamageShare's and its end a death
	pvp bool
}

// tag is the fight in a log line.
func (d *Duel) tag() string {
	if d.pvp {
		return "PvP"
	}
	return fmt.Sprintf("Duel %d", d.ID)
}

// hit is what n of damage lands as in this fight, never under 1.
func (d *Duel) hit(n int) int {
	if d.pvp {
		return max(1, int(math.Round(float64(n)*PvPDamageShare)))
	}
	return duelHalf(n)
}

// other is the opponent of id in the duel.
func (d *Duel) other(id EntityID) EntityID {
	if id == d.A {
		return d.B
	}
	return d.A
}

// side is id's index in sent: 0 the challenger, 1 the challenged.
func (d *Duel) side(id EntityID) int {
	if id == d.A {
		return 0
	}
	return 1
}

// duelIDMask keeps an id within a box's low 24 bits (duelBoxMark).
const duelIDMask = 0x00FFFFFF

// duelTable is the world's duels.
type duelTable struct {
	byID      map[uint32]*Duel
	of        map[EntityID]*Duel
	next      uint32
	asked     map[EntityID]time.Time // each challenger's last challenge
	arenaMove func(*session.Session, GateSpot, float32)
}

func (t *duelTable) add(d *Duel) {
	if t.byID == nil {
		t.byID = make(map[uint32]*Duel)
		t.of = make(map[EntityID]*Duel)
	}
	t.byID[d.ID] = d
	t.of[d.A] = d
	t.of[d.B] = d
}

func (t *duelTable) remove(d *Duel) {
	delete(t.byID, d.ID)
	if t.of[d.A] == d {
		delete(t.of, d.A)
	}
	if t.of[d.B] == d {
		delete(t.of, d.B)
	}
}

// newID is the next duel id: never 0, never one in use.
func (t *duelTable) newID() uint32 {
	for {
		t.next = (t.next + 1) & duelIDMask
		if t.next == 0 {
			continue
		}
		if _, used := t.byID[t.next]; !used {
			return t.next
		}
	}
}

// DuelOf is the id of the duel p is in and whether it is on (the fight)
// rather than asked; 0 when none.
func (w *World) DuelOf(p *Player) (id uint32, on bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if d := w.duels.of[p.ServerID]; d != nil {
		return d.ID, d.Phase == duelOn
	}
	return 0, false
}

// Dueling reports p in a duel accepted: its countdown or its fight (an
// invitation not yet answered is none). /grpsummon leaves such a player where
// it is (handlers/grpsummon.go).
func (w *World) Dueling(p *Player) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.duelingLocked(p.ServerID)
}

func (w *World) duelingLocked(id EntityID) bool {
	d := w.duels.of[id]
	return d != nil && (d.Phase == duelOn || d.Phase == duelCountdown)
}

// duelOnLocked is the duel p fights, or nil.
func (w *World) duelOnLocked(id EntityID) *Duel {
	if d := w.duels.of[id]; d != nil && d.Phase == duelOn {
		return d
	}
	return nil
}

// duelFoeLocked reports whether target, a player or a pet, is on the other
// side of p's duel: its opponent or its opponent's pet.
func (w *World) duelFoeLocked(p *Player, target EntityID) bool {
	d := w.duelOnLocked(p.ServerID)
	if d == nil {
		return false
	}
	foe := d.other(p.ServerID)
	if target == foe {
		return true
	}
	if pet := w.NPCs[target]; pet != nil && pet.Owner == foe && !d.petOut[foe] && !pet.isMerc() && !w.isSidePetLocked(pet) && !pet.isMercPet() { // a merc is no duel's (merc.go), nor its pet (mercpet.go)
		return true
	}
	return false
}

// duelistLocked is the duel's player id as it was asked, or nil: gone, or
// replaced by a new login of its character (CreatePlayer keeps the id).
func (w *World) duelistLocked(d *Duel, id EntityID) *Player {
	p := w.Players[id]
	if p == nil || p != d.who[d.side(id)] {
		return nil
	}
	return p
}

// duelSayLocked tells p a line in the duel's colour.
func (w *World) duelSayLocked(p *Player, text string, rgb [3]byte) {
	if p == nil {
		return
	}
	if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
		w.sendColoredLocked(sess, text, rgb)
	}
}

// DuelChallenge is a challenge from sess's player: to the player its client
// knows by objectID (its target), or, with name, to the player of that name.
// wager, when not 0, is the tunar each is to stake (a client without the live
// window names its wager here; two with it stake in the window instead).
func (w *World) DuelChallenge(sess *session.Session, objectID uint32, name string, wager int, now time.Time) {
	w.challengeDuel(sess, objectID, name, wager, false, now)
}

func (w *World) ArenaChallenge(sess *session.Session, objectID uint32, name string, now time.Time) {
	w.challengeDuel(sess, objectID, name, 0, true, now)
}

func (w *World) challengeDuel(sess *session.Session, objectID uint32, name string, wager int, arena bool, now time.Time) {
	defer w.runDuelPurse()
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || w.Players[p.ServerID] != p {
		return
	}
	var t *Player
	if name = PlainName(name); name != "" { // a drawn name's tags (ogtag.go)
		for _, q := range w.Players {
			if strings.EqualFold(q.Name, name) {
				t = q
				break
			}
		}
		if t == nil {
			w.duelSayLocked(p, fmt.Sprintf("%s is not connected.", name), duelRed)
			return
		}
	} else if objectID == 0 || objectID == 0xFFFFFFFF {
		w.duelSayLocked(p, duelWordInvalid, duelRed)
		return
	} else if objectID == sess.PlayerObjectID() {
		t = p
	} else if e, ok := w.findEntityByObjectIDLocked(sess, objectID); ok {
		t, _ = e.(*Player)
	}
	if t == nil {
		w.duelSayLocked(p, duelWordInvalid, duelRed)
		return
	}
	if t.ServerID == p.ServerID {
		w.duelSayLocked(p, duelWordSelf, duelRed)
		return
	}
	if msg := w.duelRefusalLocked(p, t, now); msg != "" {
		w.duelSayLocked(p, msg, duelRed)
		return
	}
	if p.DuelWindow && t.DuelWindow {
		wager = 0 // the window's: each sets its own there
	}
	if wager < 0 || wager > DuelMaxWager {
		w.duelSayLocked(p, fmt.Sprintf("A wager is 1 to %d tunar.", DuelMaxWager), duelRed)
		return
	}
	if wager > p.Tunar {
		w.duelSayLocked(p, fmt.Sprintf("You do not have %d tunar to wager.", wager), duelRed)
		return
	}
	if arena && !w.arenaPairReadyLocked(p, t) {
		w.duelSayLocked(p, arenaUnavailable, duelRed)
		return
	}
	d := &Duel{ID: w.duels.newID(), A: p.ServerID, B: t.ServerID, who: [2]*Player{p, t}, Phase: duelAsked, Expires: now.Add(DuelInviteTime), Wager: wager, Arena: arena}
	w.duels.add(d)
	if w.duels.asked == nil {
		w.duels.asked = make(map[EntityID]time.Time)
	}
	w.duels.asked[p.ServerID] = now
	log.Printf("Duel %d: %s challenges %s", d.ID, p.Name, t.Name)

	if p.DuelWindow {
		w.sendDuelIDLocked(sess, d.ID)
	}
	if arena {
		w.duelSayLocked(p, fmt.Sprintf("You challenge %s to an instanced duel in Neriak.", t.Name), duelOrange)
	} else if wager > 0 {
		w.duelSayLocked(p, fmt.Sprintf("You challenge %s to a duel for %d tunar.", t.Name, wager), duelOrange)
	} else {
		w.duelSayLocked(p, fmt.Sprintf("You challenge %s to a duel.", t.Name), duelOrange)
	}
	w.duelInviteLocked(d, p, t)
}

// duelRefusalLocked is why p may not challenge t now, or "".
func (w *World) duelRefusalLocked(p, t *Player, now time.Time) string {
	switch {
	case w.duels.of[p.ServerID] != nil:
		return "You are already in a duel."
	case w.duels.of[t.ServerID] != nil:
		return fmt.Sprintf(duelWordInDuel, t.Name)
	case p.IsDead() || p.respawnPending():
		return "You cannot duel now."
	case t.IsDead() || t.respawnPending():
		return fmt.Sprintf("%s cannot duel now.", t.Name)
	case p.ctf.match != 0 || t.ctf.match != 0 || w.ctfArenaLocked(p.World):
		return ctfLineNoDuel // the arena's fights are its match's (ctf.go)
	case !SamePlace(p, t) || p.arenaStay != nil || t.arenaStay != nil || dist3(p.X, p.Y, p.Z, t.X, t.Y, t.Z) > DuelStartRange:
		return fmt.Sprintf("%s is too far away to duel.", t.Name)
	case !w.duels.asked[p.ServerID].IsZero() && now.Sub(w.duels.asked[p.ServerID]) < DuelAskAgain:
		return "You must wait a moment before challenging again."
	}
	return ""
}

// duelInviteLocked shows t the invitation: the live window's (0x1502 sub 2)
// or a box with Accept and Decline, and a line either way.
func (w *World) duelInviteLocked(d *Duel, from, t *Player) {
	sess := w.findSessionByEntityIDLocked(t.ServerID)
	if sess == nil {
		return
	}
	question := fmt.Sprintf(duelWordChallenges, from.Name)
	if d.Arena {
		question = fmt.Sprintf("%s challenges you to an instanced duel in Neriak. Enter the arena?", from.Name)
		w.sendDuelBoxLocked(sess, DuelBoxID(d.ID), question, []string{duelWordAccept, duelWordDecline})
		return
	}
	if d.Wager > 0 {
		// the live words end in a stop: the wager goes before it
		question = fmt.Sprintf("%s challenges you to a duel for %d tunar.", from.Name, d.Wager)
	}
	if t.DuelWindow {
		title := w.masterClassLocked(from)
		w.sendDuelInviteLocked(sess, d.ID, from, title)
		if d.Wager > 0 {
			// the live invitation has no wager of its own: said beside it
			w.sendColoredLocked(sess, question, duelOrange)
		}
		return
	}
	w.sendColoredLocked(sess, question, duelOrange)
	w.sendDuelBoxLocked(sess, DuelBoxID(d.ID), question, []string{duelWordAccept, duelWordDecline})
}

// DuelAnswer is sess's player's answer to the invitation id (0: the one it
// was sent).
func (w *World) DuelAnswer(sess *session.Session, id uint32, accept bool, now time.Time) {
	defer w.runDuelPurse()
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return
	}
	if id == 0 {
		// /duel accept or decline: the invitation p was sent
		if d := w.duels.of[p.ServerID]; d != nil && d.Phase == duelAsked && d.B == p.ServerID {
			id = d.ID
		}
	}
	d := w.duels.byID[id]
	if d == nil || d.Phase != duelAsked || d.B != p.ServerID {
		if accept {
			w.duelSayLocked(p, duelWordExpired, duelOrange)
		}
		return
	}
	a := w.duelistLocked(d, d.A)
	if !accept {
		w.duelDeclineLocked(d, p, a)
		return
	}
	if a == nil {
		w.duels.remove(d)
		w.duelSayLocked(p, duelWordExpired, duelOrange)
		return
	}
	why := ""
	switch {
	case a.IsDead() || a.respawnPending():
		why = fmt.Sprintf("%s cannot duel now.", a.Name)
	case p.IsDead() || p.respawnPending():
		why = "You cannot duel now."
	case d.Arena && (now.After(d.Expires) || !w.arenaPairReadyLocked(a, p)):
		why = arenaUnavailable
	case !SamePlace(a, p) || dist3(a.X, a.Y, a.Z, p.X, p.Y, p.Z) > DuelStartRange:
		why = fmt.Sprintf("%s is too far away to duel.", a.Name)
	}
	if why != "" {
		w.duels.remove(d)
		w.duelSayLocked(p, why, duelRed)
		w.duelGoneToChallengerLocked(a, d)
		return
	}
	if d.Arena {
		w.enterArenaLocked(d, a, p, now)
		return
	}
	if a.DuelWindow && p.DuelWindow {
		w.openWagerLocked(d, a, p, now) // duelpurse.go
		return
	}
	d.Stake = [2]int{d.Wager, d.Wager}
	if why := w.holdStakesLocked(d, a, p, now); why != "" {
		w.duels.remove(d)
		w.duelSayLocked(p, why, duelRed)
		w.duelSayLocked(a, why, duelRed)
		return
	}
	w.countdownDuelLocked(d, a, p, now)
}

// duelDeclineLocked is the challenged b declining d, the challenger a told:
// the live window's sub 5 with b's name, else the live word.
func (w *World) duelDeclineLocked(d *Duel, b, a *Player) {
	w.duels.remove(d)
	log.Printf("Duel %d: %s declines", d.ID, b.Name)
	if a == nil {
		return
	}
	if as := w.findSessionByEntityIDLocked(a.ServerID); as != nil && a.DuelWindow {
		w.sendDuelDeclinedLocked(as, d.ID, b.Name)
		return
	}
	w.duelSayLocked(a, fmt.Sprintf(duelWordDeclinedBy, b.Name), duelOrange)
}

// duelGoneToChallengerLocked tells the challenger its invitation came to
// nothing (lapsed, or could not begin): the live window's anonymous decline
// (sub 4), else the live word for a lapse.
func (w *World) duelGoneToChallengerLocked(a *Player, d *Duel) {
	if a == nil {
		return
	}
	if as := w.findSessionByEntityIDLocked(a.ServerID); as != nil && a.DuelWindow {
		w.sendDuelNoNameLocked(as, d.ID)
		return
	}
	w.duelSayLocked(a, duelWordExpired, duelOrange)
}

// duelGoneToChallengedLocked tells the challenged its invitation is gone
// (lapsed or withdrawn): the live window's sub 3 (which says the live word
// and closes it), else a line.
func (w *World) duelGoneToChallengedLocked(b *Player, d *Duel, line string) {
	if b == nil {
		return
	}
	if bs := w.findSessionByEntityIDLocked(b.ServerID); bs != nil && b.DuelWindow {
		w.sendDuelGoneLocked(bs, d.ID)
		return
	}
	w.duelSayLocked(b, line, duelOrange)
}

// countdownDuelLocked begins the countdown to the fight between the
// challenger a and b (DuelCountdown): a challenger with the live window told
// its invitation was taken at once (its client declines its own queue; one
// that went through the wager window was told at its opening), both told the
// first line. duelSystem says the rest and begins the fight.
func (w *World) countdownDuelLocked(d *Duel, a, b *Player, now time.Time) {
	d.Phase = duelCountdown
	w.endMerchantFoodLocked(a)
	w.endMerchantFoodLocked(b)
	duration := DuelCountdown
	if d.Arena {
		duration = time.Minute
	}
	d.Starts = now.Add(duration)
	d.said = int(duration / time.Second)
	log.Printf("Duel %d: %s and %s count down from %d", d.ID, a.Name, b.Name, d.said)
	if as := w.findSessionByEntityIDLocked(a.ServerID); as != nil && a.DuelWindow && !d.windowed {
		w.sendDuelAcceptedLocked(as, d.ID) // the live client declines its own queue
	}
	w.duelCountLocked(d, d.said)
}

// duelCountMarks are the countdown's lines after its first, by the seconds
// left: every 5 seconds, then the last three.
var duelCountMarks = []int{55, 50, 45, 40, 35, 30, 25, 20, 15, 10, 5, 3, 2, 1}

// duelCountLocked tells the two the countdown's line for n seconds left: "Duel
// starts in n seconds." from 5 up, the bare number below it, "START" at 0.
func (w *World) duelCountLocked(d *Duel, n int) {
	line := "START"
	if d.Arena {
		line = "FIGHT"
	}
	switch {
	case n >= 5:
		line = fmt.Sprintf("Duel starts in %d seconds.", n)
	case n > 0:
		line = strconv.Itoa(n)
	}
	for _, id := range []EntityID{d.A, d.B} {
		w.duelSayLocked(w.duelistLocked(d, id), line, duelOrange)
	}
}

// countDownLocked is a counting duel's turn of duelSystem: the next mark's
// line once its second comes (only the latest of marks a stalled tick passed),
// and at the end "START" and the fight.
func (w *World) countDownLocked(d *Duel, a, b *Player, now time.Time) {
	if d.Arena && d.said > 1 && !now.Before(d.Starts.Add(-time.Second)) {
		for _, p := range []*Player{a, b} {
			p.HP, p.Power, p.StatsDirty = p.MaxHPNow(), p.MaxPowerNow(), true
		}
		d.said = 1
		w.duelCountLocked(d, 1)
		// Even a delayed world tick gives both clients their final second.
		d.Starts = now.Add(time.Second)
		return
	}
	if !now.Before(d.Starts) {
		w.duelCountLocked(d, 0)
		w.startDuelLocked(d, a, b, now)
		return
	}
	left := int(math.Ceil(d.Starts.Sub(now).Seconds()))
	say := 0
	for _, m := range duelCountMarks {
		if m < d.said && left <= m {
			say = m
		}
	}
	if say != 0 {
		d.said = say
		w.duelCountLocked(d, say)
	}
}

// callOffDuelLocked calls a duel off in its countdown: a live window's duel
// state ended (as a wager window's call-off ends it), both told line, and the
// stakes held at the accept given back, each its own.
func (w *World) callOffDuelLocked(d *Duel, line string) {
	w.duels.remove(d)
	log.Printf("Duel %d: off in its countdown (%s)", d.ID, line)
	for _, id := range []EntityID{d.A, d.B} {
		p := w.duelistLocked(d, id)
		if p == nil {
			continue
		}
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
			if p.DuelWindow {
				w.sendDuelEndLocked(sess, d)
			}
			w.sendColoredLocked(sess, line, duelOrange)
		}
	}
	w.settleStakesLocked(d, 0) // duelpurse.go: each its own stake back
	w.closeArenaLocked(d)
}

// startDuelLocked begins the fight between the challenger a and b.
func (w *World) startDuelLocked(d *Duel, a, b *Player, now time.Time) {
	d.Phase = duelOn
	d.Began = now
	d.World = a.World
	d.instance = a.InstanceKey()
	d.X, d.Y, d.Z = (a.X+b.X)/2, (a.Y+b.Y)/2, (a.Z+b.Z)/2
	if d.Arena {
		d.X, d.Y, d.Z = arenaX, arenaFloor, arenaZ
	}
	d.pets = make(map[EntityID]bool)
	d.petOut = make(map[EntityID]bool)
	d.petTarget = make(map[EntityID]EntityID)
	d.struck = make(map[EntityID]bool)
	d.petStruck = make(map[EntityID]bool)
	d.sent = [2][2]uint32{}
	log.Printf("Duel %d: %s and %s begin at (%.1f, %.1f, %.1f) world %d", d.ID, a.Name, b.Name, d.X, d.Y, d.Z, d.World)
	for _, p := range []*Player{a, b} {
		foe := w.Players[d.other(p.ServerID)]
		sess := w.findSessionByEntityIDLocked(p.ServerID)
		if sess == nil {
			continue
		}
		if p.DuelWindow {
			w.sendDuelStateLocked(sess, d, p)
			w.sendDuelPlaceLocked(sess, d)
		}
		if !d.Arena {
			w.sendColoredLocked(sess, fmt.Sprintf("The duel with %s has begun.", foe.Name), duelOrange)
		}
	}
}

// DuelCancel is sess's player's withdrawal or surrender: an invitation it
// made is withdrawn, one it was sent declined, a wager window's duel or a
// countdown called off, and its fight forfeit.
func (w *World) DuelCancel(sess *session.Session, now time.Time) {
	defer w.runDuelPurse()
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return
	}
	d := w.duels.of[p.ServerID]
	if d == nil {
		w.duelSayLocked(p, "You are not in a duel.", duelRed)
		return
	}
	if d.Phase == duelOn {
		w.endDuelLocked(d, p.ServerID, duelSurrendered, now)
		return
	}
	if d.Phase == duelWager {
		w.closeWagerLocked(d, fmt.Sprintf("%s has called off the duel.", p.Name))
		return
	}
	if d.Phase == duelCountdown {
		w.callOffDuelLocked(d, fmt.Sprintf("%s has called off the duel.", p.Name))
		return
	}
	if d.B == p.ServerID {
		w.duelDeclineLocked(d, p, w.duelistLocked(d, d.A))
		return
	}
	w.duels.remove(d)
	log.Printf("Duel %d: %s withdraws", d.ID, p.Name)
	w.duelSayLocked(p, "You withdraw your duel challenge.", duelOrange)
	w.duelGoneToChallengedLocked(w.duelistLocked(d, d.B), d, fmt.Sprintf("%s has withdrawn the duel challenge.", p.Name))
}

// DuelAskCancel shows sess's player the live game's "Cancel duel?" (a box
// with Yes and No: DuelCancelBox), when it is in a duel.
func (w *World) DuelAskCancel(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return
	}
	if w.duels.of[p.ServerID] == nil {
		w.duelSayLocked(p, "You are not in a duel.", duelRed)
		return
	}
	w.sendDuelBoxLocked(sess, DuelCancelBox, duelWordCancel, []string{"Yes", "No"})
}

// DuelBoxAnswer is a 0x0035 to a duel's box (IsDuelBox): option 0 the first
// answer (Accept, Yes), 1 the second; 255, a box closed, is no answer (the
// PS2 sends it before the real pick when two boxes are open).
func (w *World) DuelBoxAnswer(sess *session.Session, box uint32, option byte, now time.Time) {
	if option == 255 {
		return
	}
	if box == DuelCancelBox {
		if option == 0 {
			w.DuelCancel(sess, now)
		}
		return
	}
	w.DuelAnswer(sess, box&duelIDMask, option == 0, now)
}

// The ways a duel ends.
type duelEnd byte

const (
	duelDefeated    duelEnd = iota + 1 // the loser could not take a hit
	duelSurrendered                    // the loser gave up
	duelFled                           // the loser left the arena or its world
	duelLeft                           // the loser left the world (a logout)
	duelFell                           // the loser died of something else
	duelDraw                           // time ran out or both players forfeited together
)

// endDuelLocked ends the fight, loser losing it (0: a draw): both players to
// each other again, their melee on each other let go, the duel's spells off
// them, each live window told, and the result said to both and to those near.
func (w *World) endDuelLocked(d *Duel, loser EntityID, how duelEnd, now time.Time) {
	w.duels.remove(d)
	a, b := w.duelistLocked(d, d.A), w.duelistLocked(d, d.B)
	for _, p := range []*Player{a, b} {
		if p == nil {
			continue
		}
		foe := d.other(p.ServerID)
		if p.AttackTarget == foe {
			p.disengage()
		} else if pet := w.NPCs[p.AttackTarget]; pet != nil && pet.Owner == foe {
			p.disengage()
		}
		w.clearDuelEffectsLocked(p, foe)
		if ps := w.pets[p.ServerID]; ps != nil && d.pets[p.ServerID] {
			ps.npc.endRound()
			ps.npc.stopMoving()
		}
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil && p.DuelWindow {
			w.sendDuelEndLocked(sess, d)
		}
		// a Hardcore duelist leaves the fight at HardcoreDuelHP at the least, so
		// the 1 HP a duel leaves can't be finished by a stray point of damage
		// (petition 2401, 2026-11-19: "snowballs that deal one damage")
		if p.HardcoreBound() && p.HP > 0 && p.HP < HardcoreDuelHP {
			p.HP = min(HardcoreDuelHP, p.MaxHPNow())
			p.StatsDirty = true
			log.Printf("Duel %d: Hardcore %s healed to %d at the duel's end", d.ID, p.Name, p.HP)
		}
	}
	// the names as they were asked: a player that left is named all the same
	nameA, nameB := d.who[0].Name, d.who[1].Name
	winner, lost := nameA, nameB
	if loser == d.A {
		winner, lost = nameB, nameA
	}
	var line string
	switch how {
	case duelDraw:
		line = fmt.Sprintf("The duel between %s and %s ends in a draw.", nameA, nameB)
	case duelDefeated:
		line = fmt.Sprintf("%s has defeated %s in a duel.", winner, lost)
	default:
		line = fmt.Sprintf("%s forfeits the duel to %s.", lost, winner)
	}
	log.Printf("Duel %d: %s (%d s)", d.ID, line, int(now.Sub(d.Began).Seconds()))
	w.duelAnnounceLocked(d, line)
	w.recordDuelLocked(d, loser, how, now) // combatrecord.go: before the stakes are paid
	w.settleStakesLocked(d, loser)         // duelpurse.go
	w.closeArenaLocked(d)
}

// duelAnnounceLocked says a duel's end to its two and to every player in its
// world within DuelHeardWithin of its centre.
func (w *World) duelAnnounceLocked(d *Duel, line string) {
	told := map[EntityID]bool{}
	for _, id := range []EntityID{d.A, d.B} {
		if p := w.Players[id]; p != nil {
			w.duelSayLocked(p, line, duelOrange)
			told[id] = true
		}
	}
	for _, p := range w.Players {
		if told[p.ServerID] || p.World != d.World || (d.Arena && p.InstanceKey() != d.ID) || dist3(p.X, p.Y, p.Z, d.X, d.Y, d.Z) > DuelHeardWithin {
			continue
		}
		w.duelSayLocked(p, line, duelOrange)
	}
}

// clearDuelEffectsLocked takes the duel's spells off p: what foe put on it.
func (w *World) clearDuelEffectsLocked(p *Player, foe EntityID) {
	for _, e := range append([]*ActiveEffect(nil), p.Effects...) {
		if e.duelFoe == foe {
			w.removeEffectLocked(p, e.SpellID)
		}
	}
}

// duelLeavingLocked is p leaving the world (a logout, a new login): its
// invitation lapses, its countdown is called off and its fight is forfeit.
func (w *World) duelLeavingLocked(p *Player) {
	d := w.duels.of[p.ServerID]
	if d == nil {
		return
	}
	now := time.Now()
	if d.Phase == duelOn {
		w.endDuelLocked(d, p.ServerID, duelLeft, now)
		return
	}
	if d.Phase == duelWager {
		w.closeWagerLocked(d, fmt.Sprintf("%s has called off the duel.", p.Name))
		return
	}
	if d.Phase == duelCountdown {
		w.callOffDuelLocked(d, fmt.Sprintf("%s has called off the duel.", p.Name))
		return
	}
	w.duels.remove(d)
	if d.A == p.ServerID {
		w.duelGoneToChallengedLocked(w.duelistLocked(d, d.B), d, fmt.Sprintf("%s has withdrawn the duel challenge.", p.Name))
	} else {
		w.duelGoneToChallengerLocked(w.duelistLocked(d, d.A), d)
	}
}

// duelSystem lapses invitations past their time or whose players went, and
// ends fights whose players went, died, fled or ran out of time; it tells a
// live window of a new id for its opponent. Every tick; must be called with
// the lock held.
func (w *World) duelSystem(now time.Time) {
	if len(w.duels.byID) == 0 {
		return
	}
	for _, d := range w.duels.byID {
		a, b := w.duelistLocked(d, d.A), w.duelistLocked(d, d.B)
		if d.Phase == duelAsked {
			if a == nil || b == nil || now.After(d.Expires) {
				w.duels.remove(d)
				log.Printf("Duel %d: the invitation lapses", d.ID)
				w.duelGoneToChallengedLocked(b, d, duelWordExpired)
				w.duelGoneToChallengerLocked(a, d)
			}
			continue
		}
		if d.Phase == duelWager {
			switch {
			case a == nil || b == nil:
				w.closeWagerLocked(d, "The duel is off: your opponent has gone.")
			case now.After(d.until):
				w.closeWagerLocked(d, "The duel is off: the wager took too long.")
			case a.IsDead() || b.IsDead() || a.World != b.World || dist3(a.X, a.Y, a.Z, b.X, b.Y, b.Z) > duelSetupRange:
				w.closeWagerLocked(d, "The duel is off.")
			}
			continue
		}
		if d.Phase == duelCountdown {
			switch {
			case a == nil || b == nil:
				w.callOffDuelLocked(d, "The duel is off: your opponent has gone.")
			case a.IsDead() || a.respawnPending() || b.IsDead() || b.respawnPending() ||
				!SamePlace(a, b) || (d.Arena && (d.leftArea(a) || d.leftArea(b))) || (!d.Arena && dist3(a.X, a.Y, a.Z, b.X, b.Y, b.Z) > duelSetupRange):
				w.callOffDuelLocked(d, "The duel is off.")
			default:
				if d.Arena && d.Starts.IsZero() {
					if a.arenaStay.ready && b.arenaStay.ready {
						w.countdownDuelLocked(d, a, b, now)
					} else if !now.Before(d.Expires) {
						w.callOffDuelLocked(d, "The arena could not be loaded in time.")
					}
				} else {
					w.countDownLocked(d, a, b, now)
				}
			}
			continue
		}
		switch {
		case a == nil || b == nil:
			gone := d.A
			if a != nil {
				gone = d.B
			}
			w.endDuelLocked(d, gone, duelLeft, now)
		case a.IsDead() || a.respawnPending():
			w.endDuelLocked(d, d.A, duelFell, now)
		case b.IsDead() || b.respawnPending():
			w.endDuelLocked(d, d.B, duelFell, now)
		case d.leftArea(a):
			w.endDuelLocked(d, d.A, duelFled, now)
		case d.leftArea(b):
			w.endDuelLocked(d, d.B, duelFled, now)
		case now.Sub(d.Began) >= DuelMaxTime:
			w.endDuelLocked(d, 0, duelDraw, now)
		default:
			if !d.Arena && w.duelRangeEndedLocked(d, a, b, now) {
				continue
			}
			for _, p := range []*Player{a, b} {
				if p.DuelWindow {
					if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
						w.refreshDuelStateLocked(sess, d, p)
					}
				}
			}
		}
	}
}

// leftArea checks for leaving the duel's world, instance, or private arena.
func (d *Duel) leftArea(p *Player) bool {
	if d.Arena {
		return p.World != DuelArenaWorld || p.arenaStay == nil || p.InstanceKey() != d.ID || !arenaContains(p.X, p.Y, p.Z)
	}
	return p.World != d.World || p.InstanceKey() != d.instance
}

// duelRangeEndedLocked checks both players against the same fixed midpoint.
// If both deadlines pass in one tick, the earlier deadline decides the loss.
func (w *World) duelRangeEndedLocked(d *Duel, a, b *Player, now time.Time) bool {
	players := [2]*Player{a, b}
	var warn [2]bool
	var firstExpired time.Time
	var loser EntityID
	for i, p := range players {
		deadline := d.rangeDeadline[i]
		switch {
		case dist3(p.X, p.Y, p.Z, d.X, d.Y, d.Z) <= DuelArenaRadius:
			d.rangeDeadline[i] = time.Time{}
		case deadline.IsZero():
			d.rangeDeadline[i] = now.Add(duelRangeGrace)
			warn[i] = true
		case now.Before(deadline):
			continue
		case firstExpired.IsZero() || deadline.Before(firstExpired):
			firstExpired, loser = deadline, p.ServerID
		case deadline.Equal(firstExpired):
			loser = 0
		}
	}
	if !firstExpired.IsZero() {
		how := duelFled
		if loser == 0 {
			how = duelDraw
		}
		w.endDuelLocked(d, loser, how, now)
		return true
	}
	for i, shouldWarn := range warn {
		if shouldWarn {
			line := fmt.Sprintf("You are out of duel range. Return within %d seconds or you will forfeit.", int(duelRangeGrace/time.Second))
			w.duelSayLocked(players[i], line, duelOrange)
		}
	}
	return false
}

// duelViewLocked shows a duelist its opponent as a creature: channel byte
// 142 (CLIENT's m_p256) 0 in place of a player's 2, which is all the disc's
// TargetInRange (and vanilla's, line for line) asks before a swing, and what
// the reference server must send. id is the player on the channel. A client with the
// live window goes by 0x1502 sub 7 and keeps seeing players. Must be called
// with the lock held.
func (w *World) duelViewLocked(sess *session.Session, id EntityID, buf []byte) {
	if len(w.duels.of) == 0 || len(buf) <= 142 {
		return
	}
	viewer := w.sessionPlayerLocked(sess)
	if viewer == nil || viewer.DuelWindow {
		return
	}
	if d := w.duelOnLocked(viewer.ServerID); d != nil && d.other(viewer.ServerID) == id {
		buf[142] = 0
	}
}

// duelViewPetLocked is duelViewLocked for a pet's channel: its byte 142 a
// creature's (0, not a pet's 3) to its owner's opponent while it is in the
// duel, and to that opponent, live window or not, its npc flags' 0x80 (byte
// 146: a charmed creature's) cleared, as pvpViewPetLocked does: the disc's
// ToggleAutoAttack and vanilla's attack_press refuse a target with it and
// send no 0x000F (Heirloom petition 4578: an enchanter's charmed Graumord
// citizen fought the duel, but its opponent could not auto-attack it).
func (w *World) duelViewPetLocked(sess *session.Session, pet *NPC, buf []byte) {
	if pet.Owner == 0 || len(w.duels.of) == 0 || pet.isMerc() || pet.isMercPet() || w.isSidePetLocked(pet) { // a merc is no duel's (merc.go)
		return
	}
	d := w.duelOnLocked(pet.Owner)
	if d == nil || d.petOut[pet.Owner] {
		return
	}
	if viewer := w.sessionPlayerLocked(sess); viewer != nil && len(buf) > 146 &&
		viewer.ServerID != pet.Owner && (viewer.ServerID == d.A || viewer.ServerID == d.B) {
		buf[146] &^= 0x80
	}
	w.duelViewLocked(sess, pet.Owner, buf)
}

// duelHalf is a hit at DuelDamageShare, never under 1.
func duelHalf(n int) int {
	return max(1, int(math.Round(float64(n)*DuelDamageShare)))
}

// duelHurtLocked lands n of attacker's duel damage (before the halving) on
// t: from the attacker itself, or from src, its pet. Told to both (0x00DB:
// the attacker's own figure as its own, as a pet's hits are its owner's, told
// as kind, what made it, its pet's bit set by the caller: numbertags.go; t's
// a figure another made on it); a hit t cannot take leaves it DuelLoserHP and
// ends the duel. It reports the end.
func (w *World) duelHurtLocked(d *Duel, attacker *Player, src EntityID, t *Player, n int, now time.Time, kind numberKind) bool {
	return w.duelHurtAtLocked(d, attacker, src, t, d.hit(n), n, now, kind)
}

// share is the fight's share of a hit: DuelDamageShare, or a PvP fight's.
func (d *Duel) share() float64 {
	if d.pvp {
		return PvPDamageShare
	}
	return DuelDamageShare
}

// duelHurtAtLocked is duelHurtLocked with the fight's share already taken: dmg
// what lands of n (an elemental hit resolved with its share once:
// elemental.go, duelfight.go).
func (w *World) duelHurtAtLocked(d *Duel, attacker *Player, src EntityID, t *Player, dmg, n int, now time.Time, kind numberKind) bool {
	stage := dmgStage{on: true, pre: dmg} // the steps after the share, for the shadow log (dmgshadow.go)
	if kind&^(numberByPet|numberByMerc) == numberMelee {
		// a melee hit, the foe's or its pet's, less t's mitigations, as a creature's is
		// (workbook.go: Stoneskin's share, its most spent as it goes, breaking at it)
		dmg, stage.mit = w.mitigateSnapLocked(t, dmg, now)
	}
	if d.pvp {
		stage.ctfPct = w.ctfHurtPctLocked(t)
		dmg = ctfWounded(dmg, stage.ctfPct) // ctfflag.go: a carrier held too long takes more
	}
	// the operator's formula for the hit's kind (dmgformula.go: pvp_melee,
	// pvp_spell, ...), base what lands after the duel's share
	fi := &dmgIn{src: srcPvP, kind: dmgKindOf(kind), ap: attacker, dp: t, raw: n, duel: !d.pvp,
		ranged: kind == numberMelee && src == attacker.ServerID && rangedSwing(attacker), stage: stage,
		mitigated: stage.pre - stage.mit.take(stage.pre)}
	if src != attacker.ServerID {
		fi.byPet, fi.ap, fi.an, fi.owner = true, nil, w.NPCs[src], attacker
	}
	dmg = w.formulaDamage(dmg, *fi)
	dmg = w.mitigateIncomingLocked(t, dmg, now) // workbook.go: off what would land, of any kind
	attacker.LastCombatTime, t.LastCombatTime = now, now
	if d.pvp {
		pvpAttackedLocked(attacker, t, now) // pvp.go: both flags held from now
		w.contactPlayerLocked(t)            // workbook.go: what ends at a hit, as a creature's
	}
	w.duelTellAttackerLocked(attacker, t.ServerID, dmg, kind)
	if ts := w.findSessionByEntityIDLocked(t.ServerID); ts != nil {
		if sid := w.objectIDSeenByLocked(ts, src); sid != 0 {
			w.sendDamageIndication(ts, sid, -dmg, ts.PlayerObjectID(), 0)
		}
	}
	d.struck[t.ServerID] = true
	w.breakInvisLocked(t, "a hit") // invis.go: every invisibility, whatever gave it
	t.StatsDirty = true
	if dmg < t.HP {
		t.HP -= dmg
		log.Printf("%s: %s hits %s for %d (%d before the halving; HP %d/%d)", d.tag(), w.duelHitterLocked(attacker, src), t.Name, dmg, n, t.HP, t.MaxHPNow())
		return false
	}
	if d.pvp {
		w.pvpDeathLocked(attacker, t, now) // pvp.go: a real death, at no cost
		return true
	}
	t.HP = min(t.HP, DuelLoserHP)
	log.Printf("Duel %d: %s's %d leaves %s at %d", d.ID, w.duelHitterLocked(attacker, src), dmg, t.Name, t.HP)
	w.endDuelLocked(d, t.ServerID, duelDefeated, now)
	return true
}

// duelTellAttackerLocked tells attacker its dmg on target (a player or a
// pet) as kind, when its client holds target; when it does not, the meter
// counts it all the same (dpsUntoldLocked). Must be called with the lock held.
func (w *World) duelTellAttackerLocked(attacker *Player, target EntityID, dmg int, kind numberKind) {
	if as := w.findSessionByEntityIDLocked(attacker.ServerID); as != nil {
		if tid := w.objectIDSeenByLocked(as, target); tid != 0 {
			w.sendDamageIndication(as, as.PlayerObjectID(), -dmg, tid, kind)
			return
		}
	}
	w.dpsUntoldLocked(attacker, target, -dmg, kind)
}

// duelHitterLocked is who struck, for the log: the attacker, or its pet ("a player's pet "Haunting
// Death""), as a pet's hits went to the log as its owner's (2026-11-13: a player's "pet didnt
// swing?" could not be read from them).
func (w *World) duelHitterLocked(attacker *Player, src EntityID) string {
	if src != attacker.ServerID {
		if pet := w.NPCs[src]; pet != nil {
			return fmt.Sprintf("%s's pet %q", attacker.Name, pet.Name)
		}
	}
	return attacker.Name
}

// duelHurtPetLocked lands n of attacker's duel damage (before the halving)
// on the opponent's pet: told to the attacker as kind (numbertags.go); a hit
// it cannot take kills it (pvpPetDeathLocked), out of the duel (its owner
// told): a duel's players yield, its pets die (petition 3193). In a PvP fight
// it is a foe's pet (pvp.go): both flags held.
func (w *World) duelHurtPetLocked(d *Duel, attacker *Player, pet *NPC, n int, now time.Time, kind numberKind) {
	w.duelHurtPetAtLocked(d, attacker, pet, d.hit(n), n, now, kind)
}

// duelHurtPetAtLocked applies damage after resistance and the fight's share.
func (w *World) duelHurtPetAtLocked(d *Duel, attacker *Player, pet *NPC, dmg, n int, now time.Time, kind numberKind) {
	attacker.LastCombatTime = now
	w.duelTellAttackerLocked(attacker, pet.ServerID, dmg, kind)
	d.struck[pet.Owner] = true
	d.petStruck[pet.Owner] = true
	if d.pvp {
		pet.LastCombatTime = now
		pvpPetStruckLocked(attacker, w.Players[pet.Owner], now) // pvp.go: both flags held from now
	}
	if dmg < pet.HP {
		pet.HP = w.dpsTakeHPLocked(pet, dmg)
		if d.pvp {
			log.Printf("%s: %s hits %s's %q for %d (%d before the share; HP %d/%d)", d.tag(), attacker.Name, w.nameOfLocked(pet.Owner), pet.Name, dmg, n, pet.HP, pet.MaxHP)
		}
		return
	}
	d.petOut[pet.Owner] = true
	d.pets[pet.Owner] = false
	// A duel's pet dies of it as a PvP fight's does (petition 3193, 2026-11-26: "in a duel the
	// necro pet should die if it is killed"): its owner told by petSystem ("Your pet has died."),
	// free to summon another, which joins the duel fresh (duelNewPetLocked); the players
	// themselves still yield at a hit point (duelHurtLocked). Until then it yielded at a hit
	// point, out of the duel.
	if !d.pvp {
		log.Printf("%s: %s's pet %q is slain", d.tag(), w.nameOfLocked(pet.Owner), pet.Name)
	}
	w.pvpPetDeathLocked(attacker, pet, now) // pvp.go: a pet's death, in a duel or a PvP fight
}

// duelNewPetLocked is a new pet of owner's (a summoning, a charm, the animal
// beside it made its pet) while its duel is on: the yield was its old pet's,
// so the new one is a fresh pet of the duel, joining by its stance as the
// first did (duelPetLocked). Until 2026-11-18 the yield was kept by the owner,
// so every pet it summoned after was out of the duel for the rest of it: it
// would not join, an attack command at the opponent was refused ("Your pet
// cannot attack that.") and the opponent could not fight it (the owner, on
// Heirloom: "pets if killed in a duel cant be resummoned": a player's
// Construct yielded to a GM at 03:15:25 and the two he summoned after stood
// by until he forfeited). Must be called with the lock held.
func (w *World) duelNewPetLocked(owner EntityID) {
	d := w.duelOnLocked(owner)
	if d == nil || !d.petOut[owner] {
		return
	}
	delete(d.petOut, owner)
	delete(d.petTarget, owner)
	d.pets[owner] = false
	d.petStruck[owner] = false
	name := ""
	if ps := w.pets[owner]; ps != nil {
		name = ps.npc.Name
	}
	log.Printf("%s: %s's new pet %q is the duel's", d.tag(), w.nameOfLocked(owner), name)
}

// nameOfLocked is a player's name, or "".
func (w *World) nameOfLocked(id EntityID) string {
	if p := w.Players[id]; p != nil {
		return p.Name
	}
	return ""
}

// duelStandIn is a creature of the target's level: the line a hit on a
// duelist or its pet is rolled on ("as on a creature").
func duelStandIn(level int) *NPC {
	return &NPC{Level: level, duelist: true}
}

// duelEngageLocked is EngageAttack's duel half: a 0x000F at p's duel
// opponent or its pet engages it as a creature is engaged. It reports
// whether it took the press.
func (w *World) duelEngageLocked(p *Player, ent Entity, objectID uint32, swing Swing, now time.Time) bool {
	if ent == nil || !w.duelFoeLocked(p, ent.GetEntityID()) {
		return w.pvpEngageLocked(p, ent, objectID, swing, now) // two flagged players (pvp.go)
	}
	id := ent.GetEntityID()
	p.Swing, p.swingNew = swing, false
	w.afkActiveLocked(p, "an attack") // afk.go
	if p.AttackTarget == id && p.AttackObjectID == objectID {
		p.pressed(now) // a press with the client's timer run out (attack.go)
		return true
	}
	p.AttackTarget = id
	p.AttackObjectID = objectID
	p.pressed(now) // no invisibility ends at a press: the first swing that reaches ends it (Live petition 5719)
	log.Printf("Duel: %s engages %s (swing %d, %v, reach %.1f)", p.Name, entityNameLocked(ent), swing.Kind, swing.Delay, swing.Reach)
	return true
}

func entityNameLocked(e Entity) string {
	switch t := e.(type) {
	case *Player:
		return t.Name
	case *NPC:
		return t.Name
	}
	return "?"
}

// duelRoundLocked is attackSystem's duel half: p's melee on its duel
// opponent or the opponent's pet, in rounds as on a creature (attack.go), each
// hit duel damage. It reports whether p's fight was a duel's (handled here);
// a fight on a player whose duel is over is let go.
func (w *World) duelRoundLocked(p *Player, now time.Time) bool {
	target := p.AttackTarget
	t := w.Players[target]
	pet := w.NPCs[target]
	if t == nil && (pet == nil || pet.Owner == 0) {
		return false // a creature's fight: attack.go's
	}
	d := w.duelOnLocked(p.ServerID)
	if d == nil || !w.duelFoeLocked(p, target) {
		d = nil
		if t != nil {
			d = w.pvpFightLocked(p, t) // two flagged players (pvp.go)
		} else if o := w.pvpFoePetLocked(p, pet); o != nil {
			d = w.pvpFightLocked(p, o) // a foe's pet (pvp.go)
		}
	}
	if d == nil || p.IsDead() || (pet != nil && pet.Dead) {
		p.disengage()
		return true
	}
	reach := func() bool {
		if p.Swing.Never {
			return false
		}
		if t != nil {
			return dist3(p.X, p.Y, p.Z, t.X, t.Y, t.Z) <= p.Swing.Reach
		}
		r := p.Swing.Reach + npcReachExtra(pet)
		dx, dy, dz := p.X-pet.X, p.Y-pet.Y, p.Z-pet.Z
		return dx*dx+dy*dy+dz*dz <= r*r
	}
	hit := func() bool {
		if !reach() {
			return false
		}
		if t != nil {
			if p.Swing.Potion != 0 { // a worn thrown potion: its own harm, not the melee's (potion.go)
				return w.thrownPotionAtFoeLocked(p, t, now)
			}
			if !w.shotPowerLocked(w.findSessionByEntityIDLocked(p.ServerID), p) {
				return true // a bow's shot without the power: the fight let go (rangedpower.go)
			}
			// a bow's shot as on a creature, its arrows and their share
			// (attack.go playerShotHit; "ranger bow only hitting for 90 in
			// pvp mode on": it was a melee roll on the bow)
			n := playerShotHit(p, duelStandIn(t.Level), rand.Intn)
			return w.duelHurtLocked(d, p, p.ServerID, t, n, now, numberMelee) ||
				w.duelAnswerLocked(d, t, duelMark{t: p}, now) || // duelprocs.go
				w.duelProcsLocked(d, p, duelMark{t: t}, now)
		}
		if !w.shotPowerLocked(w.findSessionByEntityIDLocked(p.ServerID), p) {
			return true // as at a foe
		}
		n := playerShotHit(p, duelStandIn(pet.Level), rand.Intn)
		w.duelHurtPetLocked(d, p, pet, n, now, numberMelee)
		if p.AttackTarget != 0 && !d.petOut[pet.Owner] {
			w.duelProcsLocked(d, p, duelMark{pet: pet}, now)
		}
		return p.AttackTarget == 0
	}
	land := func() bool {
		hits := swingHits(p.Swing.Kind)
		for p.RoundHits < len(hits) && !now.Before(p.RoundStart.Add(hits[p.RoundHits])) {
			p.RoundHits++
			if p.RoundHits == 1 {
				if reach() {
					w.breakInvisLocked(p, "a swing") // a swing that reaches (Live petition 5719)
				}
				if d.pvp {
					p.pvp.hold = now.Add(PvPHoldTime)    // a swing given, landed or not (pvp.go)
					w.ownHitLocked(p, "a swing")         // workbook.go: a run speed
				}
			}
			if p.RoundHits == 1 && d.pvp && reach() {
				w.breakBoardWolfLocked(p, "a swing") // boardwolf.go: a swing that reaches (petition 3253)
			}
			if hit() {
				p.disengage()
				return true
			}
		}
		return false
	}
	if !p.RoundStart.IsZero() && land() {
		return true
	}
	// on the client's beat, as on a creature (attack.go roundStart)
	start, ok := p.roundStart(now)
	if !ok {
		return true
	}
	p.newRound() // the hands it holds now (attack.go HandsChanged)
	if w.heldRoundLocked(p, now) {
		return true
	}
	p.RoundStart, p.RoundHits = start, 0
	p.NextSwing = p.RoundStart.Add(p.Swing.Delay)
	p.swingTimer = p.NextSwing
	w.broadcastPlayerSwingLocked(p, target) // attack.go
	land()
	return true
}

// SetDuelWindow makes the client's answer to the duel offer (0x7E09) its
// player's: on, the live window's messages and players seen as players. It
// reports false when the session has no player in the world.
func (w *World) SetDuelWindow(sess *session.Session, on bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	p.DuelWindow = on
	return true
}
