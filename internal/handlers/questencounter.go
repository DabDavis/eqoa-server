package handlers

// questencounter.go — a quest is never left stuck when the encounter it waits on
// ends without the kill (the owner, 2026-11-13, after a player lost two Rallos Zek
// fights to server updates).
//
// The guides' raid quests fire a GM trigger (questevents.go's trigger event) and
// then wait on a kill of a creature that trigger spawns: The Mark of Rallos
// (101441) fires "Rallos Zek" at its step 1 (the Mark pressed to the signpost),
// takes the Mark at step 2 (the portal) and waits at step 3 on "Rallos Zek
// Unbound", the run's last spawn. When the run ends without that kill (its clock,
// the isle empty its ten minutes, a GM's stop, a protect failed, a cold start, a
// restart that could not carry it) nothing could ever do step 3, and step 1, the
// only way to fire the trigger again, was behind the character: it was stuck.
//
// So a quest is linked to its encounter (encounterLink, read at Reload): a step F
// whose done fires trigger T (or the quest's accept, F = 0), and a later kill or
// loot step K whose creature T spawns (a spawn or resummon step of it, as the
// triggers are now; a row key's spawn as its row's name), every kill or loot step
// between them one of T's creatures too (the encounter's own kills: the Snow
// chain's herb step, off any creature of the isles, Ryini's walk's gargoyles among
// them, is reached past the Whirlwind and the behemoths, and is not her walk's). A character whose quest stands after F and at or before K
// while no run of T lives, and no copy of K's creature stands (a living spawn of
// the name, a trigger's, a quest's or a GM's; for a loot step a corpse of one still
// lying too, since the run ends at its creature's death and the looting comes
// after: Jarek's Creation, the Enraged Phantasms), is on a kill that cannot come,
// and once it has been so
// strandGrace (a firing that is a moment from starting its run, a login, the
// sessions coming back from a restart) its quest is put back to step F (F = 0:
// forgotten, to be taken again): its journal line again, and what the steps from
// F on took handed back (each give or reach step's items and each give or show
// step's tunar: The Mark of Rallos comes back, and The Thulite Anvil's golem
// parts), so it can do F and fire the encounter again. One that got the kill
// is past K and is left alone; a run of T living (its own, or another raid's)
// leaves everyone as they are. The players looked at
// are those in the world, once a second: a character offline when its run ended is
// put back at its next login.
//
// A player who got the kill can be stuck a step further on (Live petition 8411):
// "Parathior" (100895) fires at step 2, kills at step 3 and hands its ice chunk in
// at step 4, and one who took no chunk off the body before it went could neither do
// step 4 nor call Parathior again. So the give or show step right after such a kill
// is linked too, by the items it wants that the creature leaves (its loot tables) and
// no step of the quest hands out (missedLoot): a character on it whose pack and bank
// lack one, with no run living and no body lying, is put back to step F as above.
// Another raid's run or body leaves it where it is: that one's chunk serves as well.

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// strandGrace is how long a character stands on an encounter's kill with no run of
// it before its quest is put back.
const strandGrace = 10 * time.Second

// encounterLink is a quest whose step from (0: its accept) fires trigger, and whose
// later kill or loot step kill waits on a creature (targets: its target and its
// others) the trigger may spawn.
type encounterLink struct {
	quest, from, kill int
	// putback: the earlier step the quest goes back to in place of from, nothing
	// handed back (database.QuestEvent.PutBack); 0 for from
	putback int
	trigger string
	targets []string
	loot    bool // the kill step is a loot step, or one a corpse's loot does too (turkeyKill): its corpses are looted after the kill
	// between is the creatures (targets) of each kill or loot step after from and before
	// kill: the link holds only while the trigger spawns every one of them too, so a kill
	// step reached past kills of the world's own standing creatures is not the encounter's
	// (the Snow chain's herb off any creature of the isles, the walk's gargoyles among
	// them, behind the Whirlwind, the behemoths and the drakes: not Ryini's walk's)
	between [][]string
	// wants is what the step kill, the give or show step after the creature's kill,
	// asks for of what the creature leaves (missedLoot): the link is for a character on
	// that step who lacks any of it. nil for a kill's or a loot step's own link
	wants []database.ItemCount
}

// encounterKey tells one link from another (a character's strandings are kept by it).
type encounterKey struct {
	quest, from, kill int
	trigger           string
}

func (l encounterLink) key() encounterKey {
	return encounterKey{quest: l.quest, from: l.from, kill: l.kill, trigger: l.trigger}
}

// missedLoot is what st, a give or show step, wants that before, the quest's kill
// step right before it, left on its creature's body (leaves) and no step of the
// quest hands out: gone with the body for a player who did not take it.
func missedLoot(qu *database.Quest, before, st *database.QuestStep, leaves func(creatures []string, item int) bool) []database.ItemCount {
	if before == nil || before.Kind != database.StepKill || st.Kind != database.StepGive && st.Kind != database.StepShow ||
		before.AnyOrder || st.AnyOrder || leaves == nil {
		return nil
	}
	handed := map[int]bool{}
	hands := func(evs []database.QuestEvent) {
		for _, e := range evs {
			if e.Do == database.EventGive {
				for _, it := range database.ParseItemCounts(e.Items) {
					handed[it.PatternID] = true
				}
			}
		}
	}
	hands(qu.Events)
	for i := range qu.Steps {
		s := &qu.Steps[i]
		hands(s.Events)
		for _, it := range s.RewardItems {
			handed[it.PatternID] = true
		}
		for _, rw := range s.ByClass {
			for _, it := range rw.Items {
				handed[it.PatternID] = true
			}
		}
	}
	var out []database.ItemCount
	for _, it := range st.Items {
		if it.Count > 0 && !handed[it.PatternID] && leaves(append([]string{before.Target}, before.Also...), it.PatternID) {
			out = append(out, it)
		}
	}
	return out
}

// leavesItem is whether any of the creatures named leaves an item on its body
// (missedLoot); no on an error, which is logged: no link is made of it.
func (q *QuestEngine) leavesItem(creatures []string, item int) bool {
	for _, n := range creatures {
		ok, err := q.store.Leaves(n, item)
		if err != nil {
			log.Printf("Quests: what %s leaves: %v", n, err)
		}
		if ok {
			return true
		}
	}
	return false
}

// encounterLinks are the quests' links to the triggers their kills wait on, as the
// quests are written (whether the trigger spawns the creature is asked of the
// triggers as they are, at each look). leaves is whether any of the creatures named
// leaves an item on its body.
func encounterLinks(all []*database.Quest, leaves func(creatures []string, item int) bool) []encounterLink {
	var out []encounterLink
	for _, qu := range all {
		fires := func(from int, evs []database.QuestEvent) {
			for _, e := range evs {
				if e.Do != database.EventTrigger || strings.TrimSpace(e.Trigger) == "" {
					continue
				}
				var between [][]string
				var before *database.QuestStep // the step after from, or a later one, done before st
				pb := 0
				if e.PutBack > 0 && e.PutBack < from {
					pb = e.PutBack
				}
				for _, st := range stepsInOrder(qu) {
					if st.Step <= from {
						continue
					}
					if wants := missedLoot(qu, before, st, leaves); len(wants) > 0 {
						out = append(out, encounterLink{quest: qu.ID, from: from, kill: st.Step, putback: pb, trigger: e.Trigger,
							targets: append([]string{before.Target}, before.Also...), loot: true, between: append([][]string(nil), between...), wants: wants})
					}
					before = st
					if st.Kind != database.StepKill && st.Kind != database.StepLoot {
						continue
					}
					targets := append([]string{st.Target}, st.Also...)
					out = append(out, encounterLink{quest: qu.ID, from: from, kill: st.Step, putback: pb, trigger: e.Trigger, targets: targets,
						loot: st.Kind == database.StepLoot || turkeyKill(qu, st), between: append([][]string(nil), between...)})
					between = append(between, targets)
				}
			}
		}
		fires(0, database.EventsOn(qu.Events, database.EventAccept))
		for i := range qu.Steps {
			fires(qu.Steps[i].Step, database.EventsOn(qu.Steps[i].Events, database.EventDone))
		}
	}
	return out
}

// checkStranded puts back the quests of the characters in the world standing on an
// encounter's kill with no run of it (the file's doc), once a second.
func (q *QuestEngine) checkStranded(now time.Time) {
	e := Triggers()
	if e == nil || q.sessionOf == nil || q.playerOf == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.cat.encounters) == 0 {
		return
	}
	for id, c := range q.chars {
		for _, l := range q.cat.encounters {
			key := l.key()
			cq := c.quests[l.quest]
			onKill := cq != nil && cq.Active() && cq.Step > l.from && cq.Step <= l.kill
			if l.wants != nil {
				onKill = onKill && cq.Step == l.kill // past the kill, on the step that wants what it left
			}
			if !onKill || !e.spawnsAny(l.trigger, l.targets) || !e.spawnsEach(l.trigger, l.between) || e.RunningNamed(l.trigger) ||
				q.gw != nil && q.gw.CopyStands(l.targets, l.loot) {
				delete(c.stranded, key)
				continue
			}
			sess := q.sessionOf(id)
			if sess == nil {
				continue
			}
			p := q.playerOf(sess)
			if p == nil {
				continue
			}
			if c.stranded == nil {
				c.stranded = map[encounterKey]time.Time{}
			}
			first, seen := c.stranded[key]
			if !seen {
				c.stranded[key] = now
				continue
			}
			if now.Sub(first) < strandGrace {
				continue
			}
			var lost []database.ItemCount
			if l.wants != nil {
				if lost = q.lacksLocked(p, l.wants); len(lost) == 0 {
					c.stranded[key] = now // it has it: its pack and bank read again a grace from now
					continue
				}
			}
			delete(c.stranded, key)
			q.putBackLocked(sess, p, c, cq, l, lost)
		}
	}
}

// spawnsEach reports the trigger called name spawns one of each list of npcs.
func (e *TriggerEngine) spawnsEach(name string, each [][]string) bool {
	for _, npcs := range each {
		if !e.spawnsAny(name, npcs) {
			return false
		}
	}
	return true
}

// stepsInOrder is a quest's steps by their numbers.
func stepsInOrder(qu *database.Quest) []*database.QuestStep {
	out := make([]*database.QuestStep, 0, len(qu.Steps))
	for i := range qu.Steps {
		out = append(out, &qu.Steps[i])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Step < out[j].Step })
	return out
}

// spawnsAny reports the trigger called name spawns any of npcs.
func (e *TriggerEngine) spawnsAny(name string, npcs []string) bool {
	for _, n := range npcs {
		if strings.TrimSpace(n) != "" && e.SpawnsNPC(name, n) {
			return true
		}
	}
	return false
}

// putBackLocked is a stranded character's quest put back to its encounter's firing
// step (forgotten for one its accept fires), what the steps from there took handed
// back. lost is what it did not take off the creature it did kill (missedLoot), nil
// for a kill that did not come. Must be called with q.mu held.
func (q *QuestEngine) putBackLocked(sess *session.Session, p *entity.Player, c *questChar, cq *database.CharQuest, l encounterLink, lost []database.ItemCount) {
	qu := q.cat.byID[l.quest]
	if qu == nil {
		return
	}
	at := cq.Step
	to := l.from
	if l.putback > 0 {
		to = l.putback // back further, nothing handed back: the steps give it again
	}
	// what the steps from the firing one on took: a give step's items, a reach step's (set down there:
	// The Thulite Anvil's golem parts, the primal stew; petition 2446), a give or show step's tunar
	var back database.ClassReward
	for i := range qu.Steps {
		st := &qu.Steps[i]
		if l.putback > 0 || st.Step < max(l.from, 1) || st.Step >= at {
			continue
		}
		if st.Kind == database.StepGive || st.Kind == database.StepReach {
			back.Items = append(back.Items, st.Items...)
		}
		if st.Kind == database.StepGive || st.Kind == database.StepShow {
			back.Tunar += st.Tunar
		}
	}
	q.clearSpawnsLocked(c.serverID, qu.ID, 0)
	idx := c.index(qu.ID)
	why, did := fmt.Sprintf("the encounter ended before %s fell", l.targets[0]), fmt.Sprintf("%s did not fall", l.targets[0])
	if len(lost) > 0 {
		item := fmt.Sprintf("item %d", lost[0].PatternID)
		if q.items != nil {
			if pat, err := q.items.GetItemPattern(lost[0].PatternID); err == nil && pat != nil {
				item = pat.ItemName
			}
		}
		why, did = fmt.Sprintf("%s is gone and you have no %s", l.targets[0], item), fmt.Sprintf("its %s was not taken", item)
	}
	var said string
	if l.from == 0 {
		q.giveUpLocked(cq)
		q.dropLineLocked(sess, c, idx)
		said = fmt.Sprintf("%s: %s. The quest is yours to take again.", qu.Name, why)
	} else {
		old := q.lineLocked(cq)
		cq.Step, cq.Count = to, 0
		if text := q.lineLocked(cq); text != old || idx < 0 {
			q.dropLineLocked(sess, c, idx)
			cq.Slot = c.nextSlot()
			q.addLineLocked(sess, c, text)
		}
		q.saveLocked(cq)
		said = fmt.Sprintf("%s: %s. Its step is yours to do again.", qu.Name, why)
		if l.putback > 0 {
			said = fmt.Sprintf("%s: %s. You must begin again from an earlier step.", qu.Name, why)
		}
	}
	lines := append([]string{said}, q.rewardLocked(sess, p, back, economy.QuestRefund)...)
	q.tellLocked(c, sess, "", lines...)
	log.Printf("Quests: %s's %q put back from step %d to step %d: no run of %q lives and %s (handed back: %d items, %d tunar)",
		p.Name, qu.Name, at, to, l.trigger, did, len(back.Items), back.Tunar)
}
