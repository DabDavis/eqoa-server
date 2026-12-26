package entity

import (
	"log"
	"strings"
	"time"
)

// werehunter.go — a werehunter sees through a were form (the owner, 2026-12-10,
// board 1627, of the live game; Live petitions 5987 and 5999: "Were hunters in
// Freeport don't seem to 'sniff' out my were status"): a werehunter that sees a
// player in any were form (wereownbody.go's IsWereForm, whatever body it shows)
// stops at its casting range from the player, casts a debuff on it that shows
// the form (Revealed: a were form kept off the body by its mastery shows the
// beast while it lasts), and says "I see who you really are <name>". Five
// seconds later it attacks, unless the player has dropped the form in that time
// (Remove Illusion, True Form, a click off): then it goes back to what it was
// doing. A werehunter does this at most once a minute, and keeps to its path or
// its post the rest of the time.
//
// Who is a werehunter: an NPC whose name has the word "werehunter", one of the
// werehunters' own people the were guides name (werehunterNames: the camp
// outside Freeport, Herman Forrestor by Kelinar), and any NPC whose faction
// (npcfaction, GM-editable and live) is a werehunters' one ("Werehunters of
// Tunaria", "Gypsy Werehunters"). One with the NPC bit (a quest giver: the
// Freeport camp's) loses it for its fight, so the player can fight back, and has
// it again once its fight is over (and it is home).
//
// Ours, not the era's: the notice radius (WereHuntNotice), the casting range
// (WereHuntRange, the common spell range), the cast's time and visual, the
// debuff's name, icon and time, and a werehunter's chase at a run.

const (
	// WereHuntNotice is how near a player in a were form must come for a
	// werehunter to see it.
	WereHuntNotice float32 = 60
	// WereHuntRange is the werehunter's casting range: it stops this far from
	// the player to cast.
	WereHuntRange float32 = 30
	// WereHuntCoachSafe is how near a coachman a player in a were form is
	// left alone: the coach is a safe spot (petition 7166: Elder Tchekof
	// stands 52 from where the Oasis coach sets a rider down).
	WereHuntCoachSafe float32 = 20
	// WereHuntWait is the time between the reveal and the attack, in which the
	// player may drop the form.
	WereHuntWait = 5 * time.Second
	// WereHuntEvery is the least time between two reveals of one werehunter.
	WereHuntEvery = time.Minute
	// wereHuntCast is the reveal's cast time; wereHuntGiveUp how long a
	// werehunter goes after a player before it lets it go.
	wereHuntCast   = time.Second
	wereHuntGiveUp = 20 * time.Second
	// wereHuntRetry is how soon one that lost its player before casting looks
	// again.
	wereHuntRetry = 10 * time.Second
	// WereRevealSpellID is the Revealed debuff's effect id (no spell has it).
	WereRevealSpellID = -1_990_100
	// wereRevealLasts is how long Revealed stays on.
	wereRevealLasts = 30 * time.Second
	// wereRevealIcon is the debuff's icon: Remove Illusion's (spell 1793).
	wereRevealIcon uint32 = 1507275072
	// wereRevealFX is the cast's visual: Remove Illusion's (its fxdict).
	wereRevealFX uint32 = 235077704
)

// werehunterNames are the werehunters' people the were guides name, in lower
// case (tools/quests/data/weres.json: the Werehunter line's givers, and Herman
// Forrestor, who hunts the lionweres by Kelinar).
var werehunterNames = map[string]bool{
	"djivan mertshak":   true,
	"delegate tenrathe": true,
	"elder tchekof":     true,
	"assistant jhevin":  true,
	"herman forrestor":  true,
}

// wereHuntStage is where a werehunter is in a hunt.
type wereHuntStage int

const (
	wereHuntApproach wereHuntStage = iota // going to its casting range
	wereHuntCasting                       // its reveal cast under way
	wereHuntWaiting                       // revealed: the five seconds
)

// wereHunt is one werehunter's hunt of one player.
type wereHunt struct {
	target          EntityID
	stage           wereHuntStage
	began, at, last time.Time // began the hunt; at: the stage's deadline; last: the last step
	fromX, fromY    float32
	fromZ           float32
}

// wereHuntNPC is a werehunter's own: its hunt under way (nil none), when it may
// next reveal, and whether its NPC bit was taken for a fight (given back after).
type wereHuntNPC struct {
	hunt     *wereHunt
	next     time.Time
	tookBit  bool
	revealed int // how many reveals it has cast (for the tests and the log)
}

// isWerehunterLocked reports a werehunter (the file's doc). Must be called with
// the lock held.
func (w *World) isWerehunterLocked(npc *NPC) bool {
	name := strings.ToLower(strings.TrimSpace(npc.Name))
	if strings.Contains(name, "werehunter") || werehunterNames[name] {
		return true
	}
	return strings.Contains(strings.ToLower(w.npcFactionLocked(npc)), "werehunter")
}

// inWereForm reports a player with a were form on it.
func (p *Player) inWereForm() bool {
	for _, e := range p.Effects {
		if IsWereForm(e.Name) {
			return true
		}
	}
	return false
}

// wereRevealed reports Revealed on a player: its were form shows its body.
func (p *Player) wereRevealed() bool {
	for _, e := range p.Effects {
		if e.SpellID == WereRevealSpellID {
			return true
		}
	}
	return false
}

// freeHunterLocked reports a werehunter free to start a hunt: alive, its own,
// not fighting nor on its way home, not hidden or lulled. Must be called with the
// lock held.
func (w *World) freeHunterLocked(npc *NPC, now time.Time) bool {
	return !npc.Dead && npc.Owner == 0 && npc.Dummy == NotDummy && npc.CurrentEnemy == 0 &&
		!npc.chase.on && !npc.chase.returning && !npc.hiddenAt(now) && !npc.lulledAt(now)
}

// atCoachLocked reports p at a coach: within WereHuntCoachSafe of a coachman.
// Must be called with the lock held.
func (w *World) atCoachLocked(p *Player) bool {
	if w.SpatialIndex == nil {
		return false
	}
	for _, id := range w.SpatialIndex.QueryRadius(p.X, p.Z, WereHuntCoachSafe) {
		npc, ok := w.NPCs[id]
		if ok && !npc.Dead && npc.World == p.World && IsCoachman(npc.Name) && distXZ(npc.X, npc.Z, p.X, p.Z) <= WereHuntCoachSafe {
			return true
		}
	}
	return false
}

// huntableLocked reports a player a werehunter may hunt: in a were form, there
// to be taken, in its sight and reach, not a GM out of aggro, not in safe mode,
// not at a coach. Must be called with the lock held.
func (w *World) huntableLocked(npc *NPC, p *Player, reach float32) bool {
	if p == nil || !p.inWereForm() || p.World != npc.World || !w.npcSharesLocked(npc, p) ||
		!w.noticeableByLocked(npc, p) || w.safeLocked(p) {
		return false
	}
	if distXZ(npc.X, npc.Z, p.X, p.Z) > reach || w.atCoachLocked(p) {
		return false
	}
	return w.inSightLocked(npc.World, npc.X, npc.Y, npc.Z, p.X, p.Y, p.Z)
}

// werehunterSystem runs the werehunters: every aggroScanTicks it looks for
// players in a were form near a free werehunter, and every tick it moves each
// hunt on. Must be called with the lock held.
func (w *World) werehunterSystem(now time.Time) {
	if w.aggro.off {
		return
	}
	for _, npc := range w.wereHunters {
		w.wereHuntStepLocked(npc, now)
	}
	if w.TickCount%aggroScanTicks != aggroScanPhase || w.SpatialIndex == nil {
		return
	}
	for _, p := range w.Players {
		if !p.inWereForm() || !w.noticeableSeenLocked(p) || w.safeLocked(p) {
			continue
		}
		for _, id := range w.SpatialIndex.QueryRadius(p.X, p.Z, WereHuntNotice) {
			npc, ok := w.NPCs[id]
			if !ok || (npc.wereHunt != nil && (npc.wereHunt.hunt != nil || now.Before(npc.wereHunt.next))) {
				continue
			}
			if !w.freeHunterLocked(npc, now) || !w.isWerehunterLocked(npc) || !w.huntableLocked(npc, p, WereHuntNotice) {
				continue
			}
			w.startWereHuntLocked(npc, p, now)
		}
	}
}

// startWereHuntLocked sets npc after p: it leaves its path or post for it. Must
// be called with the lock held.
func (w *World) startWereHuntLocked(npc *NPC, p *Player, now time.Time) {
	if npc.wereHunt == nil {
		npc.wereHunt = &wereHuntNPC{}
	}
	npc.wereHunt.hunt = &wereHunt{target: p.ServerID, stage: wereHuntApproach, began: now, last: now,
		fromX: npc.X, fromY: npc.Y, fromZ: npc.Z}
	if !w.huntingHas(npc) {
		w.wereHunters = append(w.wereHunters, npc)
	}
	log.Printf("Werehunter: %s sees %s in a were form, %.1f away", npc.Name, p.Name, distXZ(npc.X, npc.Z, p.X, p.Z))
}

// huntingHas reports a werehunter already on the system's list.
func (w *World) huntingHas(npc *NPC) bool {
	for _, n := range w.wereHunters {
		if n == npc {
			return true
		}
	}
	return false
}

// wereHuntStepLocked moves one werehunter's hunt on, and gives its NPC bit back
// once its fight is over. Must be called with the lock held.
func (w *World) wereHuntStepLocked(npc *NPC, now time.Time) {
	wh := npc.wereHunt
	if wh == nil {
		return
	}
	if wh.hunt == nil {
		w.wereHuntBitBackLocked(npc)
		return
	}
	h := wh.hunt
	dt := float32(now.Sub(h.last).Seconds())
	h.last = now
	if dt > 0.5 {
		dt = 0.5
	}
	if w.NPCs[npc.ServerID] != npc || npc.Dead || npc.CurrentEnemy != 0 || npc.Owner != 0 {
		wh.hunt = nil // gone, dead, in a fight of its own or charmed: the hunt is over
		return
	}
	p := w.Players[h.target]
	switch h.stage {
	case wereHuntApproach:
		if !w.huntableLocked(npc, p, WereHuntNotice*2) || now.Sub(h.began) > wereHuntGiveUp {
			w.endWereHuntLocked(npc, now.Add(wereHuntRetry))
			return
		}
		d := distXZ(npc.X, npc.Z, p.X, p.Z)
		if d > WereHuntRange {
			if !npc.rooted(now) {
				w.stepNPCToward(npc, p.X, p.Z, npc.chaseSpeed()*npc.snareFactor(now), dt)
			}
			return
		}
		// at its casting range: it stops, turns to the player and casts
		npc.stopMoving()
		npc.Facing = headingTo(p.X-npc.X, p.Z-npc.Z)
		w.broadcastNPCCastLocked(npc, p.ServerID, uint32(wereHuntCast/time.Millisecond), wereRevealFX)
		h.stage, h.at = wereHuntCasting, now.Add(wereHuntCast)
		wh.next = now.Add(WereHuntEvery)
		wh.revealed++
	case wereHuntCasting:
		if p != nil {
			npc.Facing = headingTo(p.X-npc.X, p.Z-npc.Z)
		}
		if now.Before(h.at) {
			return
		}
		if p == nil || !w.presentLocked(p) || !p.inWereForm() || w.atCoachLocked(p) {
			w.endWereHuntLocked(npc, wh.next) // gone, the form dropped or at a coach as it cast
			return
		}
		w.addEffectLocked(p, &ActiveEffect{SpellID: WereRevealSpellID, Name: "Revealed", Icon: wereRevealIcon,
			Caster: npc.ServerID, Until: now.Add(wereRevealLasts)}, now)
		p.StatsDirty = true
		w.wereHuntSayLocked(npc, "I see who you really are "+p.Name, now)
		h.stage, h.at = wereHuntWaiting, now.Add(WereHuntWait)
		log.Printf("Werehunter: %s reveals %s", npc.Name, p.Name)
	case wereHuntWaiting:
		if p != nil {
			npc.Facing = headingTo(p.X-npc.X, p.Z-npc.Z)
		}
		if now.Before(h.at) {
			return
		}
		if p == nil || !w.presentLocked(p) || !p.inWereForm() || p.World != npc.World || w.atCoachLocked(p) {
			// Remove Illusion in time, gone or at a coach: nothing happens
			log.Printf("Werehunter: %s lets %s be", npc.Name, playerName(p))
			w.endWereHuntLocked(npc, wh.next)
			return
		}
		w.wereHuntAttackLocked(npc, p)
		wh.hunt = nil
	}
}

func playerName(p *Player) string {
	if p == nil {
		return "(gone)"
	}
	return p.Name
}

// wereHuntAttackLocked starts the werehunter's fight with p, from where its hunt
// began (its leash and its way home): its NPC bit taken for the fight. Must be
// called with the lock held.
func (w *World) wereHuntAttackLocked(npc *NPC, p *Player) {
	h := npc.wereHunt.hunt
	if npc.NPCType&0x80 != 0 {
		npc.NPCType &^= 0x80
		npc.wereHunt.tookBit = true
	}
	npc.chase = chaseState{on: true, fromX: h.fromX, fromY: h.fromY, fromZ: h.fromZ}
	w.addThreatLocked(npc, p.ServerID, 1)
	if npc.CurrentEnemy == 0 {
		// refused (a guarded fight's rules): back where it was
		w.goHomeLocked(npc)
		return
	}
	log.Printf("Werehunter: %s attacks %s", npc.Name, p.Name)
}

// endWereHuntLocked ends a hunt that came to nothing: the werehunter goes back
// where the hunt began, and looks again no sooner than next. Must be called
// with the lock held.
func (w *World) endWereHuntLocked(npc *NPC, next time.Time) {
	h := npc.wereHunt.hunt
	npc.wereHunt.hunt = nil
	if next.After(npc.wereHunt.next) {
		npc.wereHunt.next = next
	}
	npc.stopMoving()
	if distXZ(npc.X, npc.Z, h.fromX, h.fromZ) >= 0.5 {
		npc.chase = chaseState{on: true, fromX: h.fromX, fromY: h.fromY, fromZ: h.fromZ}
		w.goHomeLocked(npc)
	}
}

// wereHuntBitBackLocked gives a werehunter its NPC bit back once its fight is
// over and it is home (or dead and back), and takes it off the system's list
// once nothing is left to do. Must be called with the lock held.
func (w *World) wereHuntBitBackLocked(npc *NPC) {
	wh := npc.wereHunt
	if w.NPCs[npc.ServerID] != npc {
		w.dropHunterLocked(npc)
		return
	}
	if wh.tookBit {
		if npc.Dead || npc.CurrentEnemy != 0 || npc.chase.on || npc.chase.returning {
			return
		}
		npc.NPCType |= 0x80
		wh.tookBit = false
		log.Printf("Werehunter: %s's fight is over: an NPC again", npc.Name)
	}
	w.dropHunterLocked(npc)
}

// dropHunterLocked takes npc off the system's list.
func (w *World) dropHunterLocked(npc *NPC) {
	for i, n := range w.wereHunters {
		if n == npc {
			w.wereHunters = append(w.wereHunters[:i], w.wereHunters[i+1:]...)
			return
		}
	}
}

// wereHuntSayLocked is the werehunter's /say, heard by every player within a
// say's reach of it in its world. Must be called with the lock held.
func (w *World) wereHuntSayLocked(npc *NPC, text string, now time.Time) {
	speaker := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(npc.Name), "$"))
	for _, p := range w.Players {
		if p.World != npc.World || distXZ(p.X, p.Z, npc.X, npc.Z) > MetalSayHeard || !w.npcSharesLocked(npc, p) {
			continue
		}
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
			w.sendChatToSession(sess, speaker+": "+text)
		}
	}
}

// wereHunting reports a werehunter on a hunt: its path and its wander wait.
func (n *NPC) wereHunting() bool {
	return n.wereHunt != nil && n.wereHunt.hunt != nil
}
