package entity

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
)

// werecrit.go — the weres' critical hit and its infection (work 1461, the GM
// a GM's of 2026-11-14 after checking the live game's rates).
//
// Every hostile were of the five lines (WereLine: wolfwere or werewolf, bearwere
// or werebear, wererat or ratwere, lionwere or werelion, gatorwere or weregator,
// any rank, never a pet) fights by a copy of its template of its own
// (wereTemplateLocked): its template's class, hit points, melee, abilities and
// all as they are, its Critical Hit on a clock of 30 s with no opening delay and
// no jitter; one with no template (Heirloom's 34 level 50-60 weres, 2026-11-15)
// by a template of nothing but that crit, its own class, hit points and melee;
// one whose template has no timed crit gets one at its special's damage a level,
// else the roamer's 7.4 (round(its level x 7.4), the normal special's figure).
// The roamer's row itself, which the other creatures share, is not changed. So a
// were's crit is a round of its own (critround.go, work 1340): its first attack
// of every fight, then every 30 s at its next round's start.
//
// Its crit, the infection's and the plain one, hits an area as a rampage does (the
// owner, 2026-12-27): the one it fights, and every player, pet and mercenary a
// rampage at it would reach (wereReachLocked: within a rampage's default radius of
// the one it fights, in front of the were and in its sight), each for the crit's
// whole damage.
//
// Its infection ability rides its crit: ready at its spawn, spent by its first
// crit that lands on anything (a player, a pet), whatever the roll, and ready
// again WereInfectCooldown later, on the creature, not its fight: a fight left,
// a leash, another target, a player zoning or logging out leave it; only a death
// and a new spawn (respawnNPCLocked) make it ready again at once. A restart
// that keeps the sessions carries it with the creature (keepnpc.go). The crit it
// rides plays Disease Cloud's visual (spell 875's, the reference server's recorded cast,
// 0x052EF90F: a green cloud) in place of the special's, roll or none. One roll in ten
// thousand against wereInfectPer10000 is made before it hits, for all of it: a roll
// that infects infects every player it then hits, one it kills too, and any other
// roll none of them. Each is told to the hearers with the roll's key;
// every later crit while the ability waits is the plain crit. Nothing else of a
// were's (its quads, a kick, a proc) rolls. A player the were is green to is hit and
// never infected; a crit at a player that reaches no player it is light blue or
// higher to is the plain one: no cloud, no roll, and the ability stays ready. One at a
// pet with no such player in reach is spent with no roll.

// WereInfectCooldown is the infection ability's wait after its use.
const WereInfectCooldown = 24 * time.Hour

// WereCritEvery is a were's crit's clock, seconds; WereCritDamage its damage a
// level when its template gives none (the roamer's).
const (
	WereCritEvery  = 30
	WereCritDamage = 7.4
)

// WereInfectFX is the infection's visual on its crit: Disease Cloud's.
const WereInfectFX uint32 = 0x052EF90F

// wereTemplateName names a were's template made of none.
const wereTemplateName = "were"

// wereTemplateLocked is a were's copy of t (nil: of none), made once a template.
// Must be called with the lock held.
func (w *World) wereTemplateLocked(t *ClassTemplate) *ClassTemplate {
	if d := w.templates.weres[t]; d != nil {
		return d
	}
	d := wereTemplateOf(t)
	if w.templates.weres == nil {
		w.templates.weres = map[*ClassTemplate]*ClassTemplate{}
	}
	w.templates.weres[t] = d
	return d
}

// wereTemplateOf is a were's copy of t (the file's doc).
func wereTemplateOf(t *ClassTemplate) *ClassTemplate {
	var d ClassTemplate
	if t != nil {
		d = *t
	} else {
		d.ClassTemplate = database.ClassTemplate{Name: wereTemplateName, Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 100}
	}
	if !hasSpecial(&d) {
		d.SpecialDamage = WereCritDamage
	}
	if d.Special == "" {
		d.Special = "Critical Hit"
	}
	d.SpecialEvery, d.SpecialFirst, d.SpecialJitter, d.SpecialFrom = WereCritEvery, 0, 0, 0
	d.were = true
	return &d
}

// wereAbilityReady reports a were whose infection ability its next crit carries.
func (n *NPC) wereAbilityReady(now time.Time) bool {
	return n.tmpl != nil && n.tmpl.were && n.Owner == 0 && !now.Before(n.wereReady)
}

// wereReachLocked is who a special of npc's at target lands on, target first: target
// alone, and for a were every player, pet and mercenary a rampage at it reaches
// (rampageReachLocked), in id order. Must be called with the lock held.
func (w *World) wereReachLocked(npc *NPC, target EntityID, now time.Time) []EntityID {
	ids := []EntityID{target}
	if npc.tmpl == nil || !npc.tmpl.were || npc.Owner != 0 || w.castFoeLocked(npc, target) != nil {
		return ids
	}
	ps, pets := w.rampageReachLocked(npc, target, (&database.TemplateAbility{}).RadiusOr(), true, now)
	for _, p := range ps {
		if p.ServerID != target {
			ids = append(ids, p.ServerID)
		}
	}
	for _, n := range pets {
		if n.ServerID != target {
			ids = append(ids, n.ServerID)
		}
	}
	return ids
}

// wereInfects reports a player a were's infection may take: one it is not green to,
// the weres not locked to it.
func wereInfects(npc *NPC, p *Player) bool {
	return p != nil && !greenTo(npc, p) && !content.FeatureLocked(p.CharServerID, content.Were)
}

// wereCritLocked lands a were's crit with its infection when the ability is
// ready, the ability spent first (whatever it lands on and whatever the roll) and
// the one roll made before any hit; false when it is not ready or the crit is at a
// player and reaches none it may infect (the plain crit is the caller's, the ability
// not spent). Must be called with the lock held.
func (w *World) wereCritLocked(npc *NPC, target EntityID, now time.Time) bool {
	if !npc.wereAbilityReady(now) {
		return false
	}
	line := WereLine(npc.Name)
	if line == "" {
		return false
	}
	reach := w.wereReachLocked(npc, target, now)
	may := 0
	for _, id := range reach {
		if wereInfects(npc, w.Players[id]) {
			may++
		}
	}
	if may == 0 && (w.Players[target] != nil || content.FeatureLocked(0, content.Were)) {
		return false // green to all it reaches, or a locked pack's: the plain crit, no cloud and no roll
	}
	npc.wereReady = now.Add(WereInfectCooldown)
	again := npc.wereReady.UTC().Format(time.RFC3339)
	if !w.templateStrikesLocked(npc, target) {
		log.Printf("Weres: %s's infection spent on %s (out of its reach); ready again %s", npc.Name, w.strikeNameLocked(target), again)
		return true
	}
	took := false
	if may == 0 {
		log.Printf("Weres: %s's infection spent on %s (no player to roll for); ready again %s", npc.Name, w.strikeNameLocked(target), again)
	} else {
		roll := infectIntn(10000)
		took = roll < wereInfectPer10000
		log.Printf("Weres: %s's infection at %s, %d it may take of %d in reach: rolled %d against %d in 10000, %v; ready again %s", npc.Name,
			w.strikeNameLocked(target), may, len(reach), roll, wereInfectPer10000, map[bool]string{true: "infects", false: "no infection"}[took], again)
	}
	t := npc.tmpl
	damage := npc.shared(creatureSpecialFigure(t, npc.figureLevel()))
	key := fmt.Sprintf("%d/%d/%d", npc.ServerID, npc.spawnGen, now.UnixMilli())
	w.broadcastNPCSwingLocked(npc, target, 0, WereInfectFX, reach[1:]...)
	for _, id := range reach {
		if npc.Dead {
			break // a damage shield's answer killed it: the rest are not hit
		}
		if !w.templateStrikesLocked(npc, id) {
			continue
		}
		p := w.Players[id]
		infects := took && wereInfects(npc, p) // as it stands before the hit
		w.templateStrikeLandLocked(npc, id, now, damage, specialName(t))
		if !infects {
			continue
		}
		sess := w.findSessionByEntityIDLocked(id)
		if sess == nil {
			continue
		}
		log.Printf("Weres: %s's infection takes %s (con %s)", npc.Name, p.Name, conWords(ConColor(p.Level, npc.Level)))
		h := InfectionHit{Session: sess, ServerID: p.CharServerID, Name: p.Name, Line: line, NPCName: npc.Name,
			NPCID: uint32(npc.ServerID), Gen: npc.spawnGen, At: now, Key: key}
		for _, fn := range w.onInfection {
			fn(h)
		}
	}
	return true
}

// strikeNameLocked is what a crit struck, for a log line.
func (w *World) strikeNameLocked(id EntityID) string {
	if p := w.Players[id]; p != nil {
		return p.Name
	}
	if n := w.NPCs[id]; n != nil {
		return fmt.Sprintf("%q", n.Name)
	}
	return fmt.Sprint(id)
}

// conWords is a con colour in a word, for the log.
func conWords(con byte) string {
	switch con {
	case ConRed:
		return "red"
	case ConYellow:
		return "yellow"
	case ConWhite:
		return "white"
	case ConDarkBlue:
		return "dark blue"
	case ConLightBlue:
		return "light blue"
	case ConGreen:
		return "green"
	}
	return fmt.Sprint(con)
}

// wereWords is a were's infection for #stats; "" for no were.
func wereWords(npc *NPC, now time.Time) string {
	if npc.tmpl == nil || !npc.tmpl.were || content.FeatureLocked(0, content.Were) {
		return ""
	}
	if npc.wereAbilityReady(now) {
		return fmt.Sprintf("were infection (%s) ready on its next crit: 1%%, everyone it hits or no one, never a player it is green to", InfectionName(WereLine(npc.Name)))
	}
	return fmt.Sprintf("were infection (%s) spent, ready again in %v", InfectionName(WereLine(npc.Name)),
		npc.wereReady.Sub(now).Round(time.Second))
}
