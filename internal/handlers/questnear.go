package handlers

import (
	"log"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// A player may already be in the near place when a fresh encounter rises.
// Reopen the potion approach for that new copy, including for the other route.
func (q *QuestEngine) refreshWeakenNearLocked(p *entity.Player, c *questChar, ev database.QuestEvent) {
	reopen := func(c *questChar) {
		if c == nil || len(c.nearAt) == 0 {
			return
		}
		for key := range c.nearAt {
			if cq := c.quests[key.quest]; cq != nil {
				if qu := q.cat.byID[cq.QuestID]; qu != nil && qu.Step(cq.Step) != nil {
					for _, e := range database.EventsOn(qu.Step(cq.Step).Events, database.EventNear) {
						if e.Do == database.EventWeaken && strings.EqualFold(e.NPC, ev.NPC) {
							delete(c.nearAt, key)
						}
					}
				}
			}
		}
	}
	reopen(c)
	if !ev.Group {
		return
	}
	members := q.gw.GroupMembers
	if q.mates != nil {
		members = q.mates
	}
	for _, mate := range members(p) {
		if mate != nil && mate.CharServerID != c.serverID {
			reopen(q.chars[mate.CharServerID])
		}
	}
}

// questnear.go — a step's events while the player on it stands within a
// place (database.EventNear: {"on":"near", ...}). Heirloom petition 3332
// (Lonewulf, 2026-11-27): "Tallon Zek" (101327, repeatable) wakes its raid at
// step 4, a reach step at the fortress whose done fires the GM triggers
// "Tallon's Fortress" (its lock, a two-hour clock, the guardians, the
// sentry, the golems, Tallon himself) and "Fortress Post". A player already
// past step 4 when a run ended (on step 5, the Zek sentry, or step 6, Tallon
// Zek) could never wake the fortress again: nothing fired the trigger for it,
// and the encounter's put-back (questencounter.go) does not hold, the sentry
// being a creature of the world, not the run's. A GM fired trigger 130 by hand
// at 02:30 UTC that night. The owner, 2026-11-27: "yes build the fortress
// restart fix".
//
//   - A near event is a step's, with a place: its own world, x, z and radius,
//     or the step's (its radius and height) when its x and z are 0
//     (database.NearPlace). The near events of the step the player is on whose
//     place is one run together, in order (two triggers at the fortress, as
//     step 4 fires them), with runEventsLocked as any time's events.
//   - Once a second (checkNear, beside checkReach), for each character in the
//     world and alive, standing within one: once each time it comes in. It
//     steps out (nearLeave past the edge) and in again to have them again; a
//     login starts afresh (a restart too). Coming in is into the place, not the step: a quest moved on
//     to a step of the same near place while the player stands in it (step 5's
//     sentry killed in the fortress, step 6 waking nothing more) has not come
//     in again.
//   - Not while a trigger among them is kept from firing by its lock (a run of
//     it in progress: triggerBusyLocked's rule, as step 4's reach waits): the
//     trigger event's text is said ("The fortress is awake already: another
//     raid is inside."), once that coming in, and the events run the second the
//     lock is free while the player is still there. In a run of the player's own,
//     or of its group's, what it raised is named instead (nearBusyLocked).
//   - One creature a player hunts, raised where it lives (a trigger of one spawn,
//     the step's target): it rises again for whoever stays in the place and still
//     hunts it, nearAgainAfter past its body gone and the lock free, nearAgainMost
//     times a coming in (nearAgainLocked). A group whose members each need its one
//     item stood waiting for it (the owner, 2026-12-29: the first to loot took what
//     another's coming in had raised, and nothing rose for the one still standing
//     there). A fortress of many spawns wakes by a coming in alone, as above.
//
// Nothing else of the step is done here: a kill step stays a kill step.

// nearKey is a character's coming into a quest's near place.
type nearKey struct {
	quest int
	place database.QuestPlace
}

// A coming in's state: told the lock is held (its events to run when it is
// free), or its events run.
const (
	nearWaiting = 1
	nearDone    = 2
)

// A creature hunted where it is raised comes again for whoever stays: this long
// after its body is gone and its trigger's lock free, and at most so many times a
// coming in (a player asleep in the place is not to fight it for ever).
const (
	nearAgainAfter = 15 * time.Second
	nearAgainMost  = 5
	// the player is told it will be back this long after its body is gone: who
	// looted it has done the step by then
	nearAgainTold = 3 * time.Second
)

// One who has come into a near place has left it only this far past its edge
// (its radius and its height): a player standing on the edge went out and in at
// every small step and was told the same line each time (petition 8721).
const nearLeave = 10

// nearVisit is a coming in: its state, how often what it raised rose again, since
// when its body is gone (zero: one stands or lies) and since when its trigger's
// lock is free besides (zero: held), and whether the player was told that it is to
// be back.
type nearVisit struct {
	state int
	again int
	gone  time.Time
	free  time.Time
	told  bool
}

// nearGroup is the near events of a step at one place, in order.
type nearGroup struct {
	place database.QuestPlace
	evs   []database.QuestEvent
}

// nearGroupsOf is a step's near events by place, in the order of each place's
// first event; an event with no place (neither its own nor its step's) is in
// none.
func nearGroupsOf(st *database.QuestStep) []nearGroup {
	var out []nearGroup
	for _, e := range database.EventsOn(st.Events, database.EventNear) {
		pl, ok := database.NearPlace(st, e)
		if !ok {
			continue
		}
		i := 0
		for i < len(out) && out[i].place != pl {
			i++
		}
		if i == len(out) {
			out = append(out, nearGroup{place: pl})
		}
		out[i].evs = append(out[i].evs, e)
	}
	return out
}

// nearQuestsOf is the quests with a near event on a step, by id.
func nearQuestsOf(all []*database.Quest) map[int]bool {
	out := map[int]bool{}
	for _, qu := range all {
		for i := range qu.Steps {
			if len(database.EventsOn(qu.Steps[i].Events, database.EventNear)) > 0 {
				out[qu.ID] = true
				break
			}
		}
	}
	return out
}

// nearBusyLocked is what p is told, on step st, when a trigger among a near
// place's events is kept from firing by its lock, "" when they may run: its
// event's text, or, while the run is p's own or one of its group's, how that
// run stands (nearOwnRun). Live petition 7703: Rauntet had risen for a player
// in the pit below; they stepped out of the place and in again and were told
// that others were there, to come back when they are done.
func (q *QuestEngine) nearBusyLocked(p *entity.Player, st *database.QuestStep, evs []database.QuestEvent) string {
	for _, e := range evs {
		if e.Do != database.EventTrigger || !Triggers().BusyNamed(e.Trigger) {
			continue
		}
		if Triggers().RunBy(e.Trigger) == p.CharServerID || q.mateRunsLocked(p, e.Trigger) {
			return nearOwnRun(e.Trigger, st)
		}
		return orText(e.Text, "Others are there already. Come back when they are done.")
	}
	return ""
}

// nearOwnRun is what a player on step st is told of a run of trigger that is
// their own or their group's and holds its lock: what it raised is here, or has
// fallen and comes again. Whoever stays in the place needs do nothing more
// (checkNear: nearWaiting), so the words say to stay. Live petition 7738: a
// group's Tomb Keeper had just been killed, its lock was held a minute longer,
// and a mate who came in then was told that others were there.
func nearOwnRun(trigger string, st *database.QuestStep) string {
	target := strings.TrimSpace(st.Target)
	if up := Triggers().RunStanding(trigger); len(up) > 0 {
		who := up[0]
		for _, n := range up {
			if strings.EqualFold(n, target) {
				who = n // what the step hunts, among all that rose
			}
		}
		return who + " is here already. Have a look around."
	}
	if target != "" && Triggers().RunKilled(trigger, target) {
		return target + " has only just fallen. Stay close, and it will be back for you soon."
	}
	return "It isn't over here yet. Stay close."
}

// nearAgainLocked is the events to run once more for a player who stays in the
// place its step st's creature was raised in and still hunts it, nil for none now:
// the place's triggers when each raises one creature alone and st's target is among
// them, once none of that name stands or lies (its body looted or decayed) and no
// lock is held, nearAgainAfter past that. While the lock is held past the creature's
// death, a run of the player's own or its group's, the player is told once that it
// will be back (nearOwnRun).
func (q *QuestEngine) nearAgainLocked(p *entity.Player, sess *session.Session, c *questChar, st *database.QuestStep, evs []database.QuestEvent, v *nearVisit, now time.Time) []database.QuestEvent {
	target := strings.TrimSpace(st.Target)
	if !database.Hunts(st.Kind) || target == "" || v.again >= nearAgainMost {
		return nil
	}
	var out []database.QuestEvent
	raised, busy := false, ""
	for _, e := range evs {
		if e.Do != database.EventTrigger {
			continue // a line or a potion's approach: said once a coming in
		}
		name, alone := Triggers().RaisesAlone(e.Trigger)
		if !alone {
			return nil // a fortress, waves: not woken by standing in it
		}
		if strings.EqualFold(name, target) {
			raised = true
		}
		if Triggers().BusyNamed(e.Trigger) {
			busy = e.Trigger
		}
		out = append(out, e)
	}
	if !raised || q.gw == nil || q.gw.CopyStands([]string{target}, true) {
		v.gone, v.free = time.Time{}, time.Time{}
		return nil
	}
	if v.gone.IsZero() {
		v.gone = now
	}
	if busy != "" {
		v.free = time.Time{}
		if !v.told && now.Sub(v.gone) >= nearAgainTold && Triggers().RunKilled(busy, target) && (Triggers().RunBy(busy) == p.CharServerID || q.mateRunsLocked(p, busy)) {
			v.told = true
			q.tellLocked(c, sess, "", nearOwnRun(busy, st))
		}
		return nil
	}
	if v.free.IsZero() {
		v.free = now
	}
	if now.Sub(v.free) < nearAgainAfter {
		return nil
	}
	v.again++
	v.gone, v.free, v.told = time.Time{}, time.Time{}, false
	return out
}

// checkNear runs the near events of the characters standing in their steps'
// near places, once each coming in, and again what one hunts there
// (nearAgainLocked). Once a second, off the engine's own goroutine.
func (q *QuestEngine) checkNear(now time.Time) {
	if q.sessionOf == nil || q.playerOf == nil || q.gw == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.cat.nears) == 0 {
		for _, c := range q.chars {
			c.nearAt = nil
		}
		return
	}
	for id, c := range q.chars {
		sess := q.sessionOf(id)
		if sess == nil {
			c.nearAt = nil // out of the world: its next coming in is one
			continue
		}
		p := q.playerOf(sess)
		if p == nil {
			continue
		}
		world, x, y, z, ok := q.gw.PlayerPlace(p)
		if !ok {
			continue // dead or loading: where it stood stands until it is seen again
		}
		var here map[nearKey]bool
		for _, cq := range c.active() {
			if !q.cat.nears[cq.QuestID] {
				continue
			}
			qu := q.cat.byID[cq.QuestID]
			if qu == nil {
				continue
			}
			st := qu.Step(cq.Step)
			if st == nil {
				continue
			}
			for _, g := range nearGroupsOf(st) {
				k := nearKey{quest: qu.ID, place: g.place}
				in := g.place.Within(int(world), x, y, z)
				if !in {
					// still here for one who came in and has not gone nearLeave past
					edge := g.place
					edge.Radius += nearLeave
					if edge.Height > 0 {
						edge.Height += nearLeave
					}
					if c.nearAt[k] == nil || !edge.Within(int(world), x, y, z) {
						continue
					}
				}
				if here == nil {
					here = map[nearKey]bool{}
				}
				here[k] = true
				if !in {
					continue // nothing is said or raised from past the edge
				}
				v := c.nearAt[k]
				if v == nil {
					v = &nearVisit{}
				}
				if v.state == nearDone {
					if evs := q.nearAgainLocked(p, sess, c, st, g.evs, v, now); len(evs) > 0 {
						log.Printf("Quests: %s stays near step %d of %q (world %d, %.1f, %.1f): %s rises again (%d)", p.Name, st.Step, qu.Name, world, x, z, st.Target, v.again)
						q.runEventsLocked(sess, p, c, qu, st.Step, st.Step, evs)
					}
					continue
				}
				if c.nearAt == nil {
					c.nearAt = map[nearKey]*nearVisit{}
				}
				c.nearAt[k] = v
				if line := q.nearBusyLocked(p, st, g.evs); line != "" {
					if v.state == 0 {
						v.state = nearWaiting
						log.Printf("Quests: %s near step %d of %q (world %d, %.1f, %.1f): a trigger's lock is held", p.Name, st.Step, qu.Name, world, x, z)
						q.tellLocked(c, sess, "", line)
					}
					continue
				}
				v.state = nearDone
				log.Printf("Quests: %s near step %d of %q (world %d, %.1f, %.1f): its events run", p.Name, st.Step, qu.Name, world, x, z)
				q.runEventsLocked(sess, p, c, qu, st.Step, st.Step, g.evs)
			}
		}
		for k := range c.nearAt {
			if !here[k] {
				delete(c.nearAt, k) // stepped out (or the step's place is no more): the next coming in is one
			}
		}
	}
}
