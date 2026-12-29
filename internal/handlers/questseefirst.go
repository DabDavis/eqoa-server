package handlers

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// Someone met before whoever sends the player there (Live petitions 8163 and
// 8164: "trying to talk to Finnus Sodwin, it will not let me talk to him to
// receive quest", the errand to him being Crikston Gundlefop's to give; and
// Count Luvincius, whom Kellina sends her magicians to). Such an NPC said
// nothing, or a town's words. Now it says who is to be seen first, and the
// journal gets that quest's pointer (questpointers.go):
//
//	Finnus Sodwin: I talk to Crikston's people. Are you one? Take "The Runed Bronze Tablet" from Crikston Gundlefop near Highpass first.
//
// It is one that a quest for the player leads to: the quest's first step is at
// it (unreadyWords, if any, before the rest), or it is the giver. The
// quest is one the player may take now from its giver, or but for the quests
// it requires finished; then the nearest of those that is under way ("Finish
// ... first.") or may be taken now is named, however far back. Of several the
// highest in level. HandleInteract asks it last, before a town's words: an NPC
// with a step to do, a quest to offer, a shop, a route or a talk of its own
// has answered by then.

const (
	questTooSoon     = "You come to me too soon."
	questSeeFirst    = "Take %q from %s%s first."
	questFinishFirst = "Finish %q first."
)

// questLeadsOf is the enabled quests given by someone whose first step is at
// another NPC, by that NPC's folded name.
func questLeadsOf(all []*database.Quest) map[string][]*database.Quest {
	out := map[string][]*database.Quest{}
	for _, qu := range all {
		st := qu.First()
		if !qu.Enabled || strings.TrimSpace(qu.Giver) == "" || st == nil || !database.AtNPC(st.Kind) {
			continue
		}
		for _, name := range append([]string{st.Target}, st.Also...) {
			if k := foldName(name); k != "" && k != foldName(qu.Giver) {
				out[k] = append(out[k], qu)
			}
		}
	}
	return out
}

// SeeFirst is an NPC telling the player whom to see before it (the file's
// comment). It reports whether it spoke.
func (q *QuestEngine) SeeFirst(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if q == nil || p == nil || npc == nil || npc.Dead {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	lead, says := q.seeFirstLocked(q.lookAt(sess), p, c, npc)
	if lead == nil {
		return false
	}
	name := strings.TrimSpace(lead.Name)
	if cq := c.quests[lead.ID]; cq != nil && cq.Active() {
		says += " " + fmt.Sprintf(questFinishFirst, name)
	} else {
		where := q.pointerWhereLocked(p, c, lead)
		if where != "" {
			where = " " + where
		}
		says += " " + fmt.Sprintf(questSeeFirst, name, strings.TrimSpace(lead.Giver), where)
		q.pointToLocked(p, c, lead.ID)
	}
	c.box = nil
	q.tellLocked(c, sess, npc.Name, says)
	log.Printf("Quests: %s tells %s to see to %q (%s) first", npc.Name, p.Name, name, strings.TrimSpace(lead.Giver))
	return true
}

// seeFirstLocked is the quest the player is to see to before npc has anything
// for it, and what npc says before it names it; nil none.
func (q *QuestEngine) seeFirstLocked(look *factionLook, p *entity.Player, c *questChar, npc *entity.NPC) (lead *database.Quest, says string) {
	if q.pass == nil {
		defer q.beginPassLocked(p)()
	}
	here := foldName(npc.Name)
	var best *database.Quest
	try := func(qu *database.Quest, leads bool) {
		if (best != nil && qu.MinLevel <= best.MinLevel) || c.timesDone(qu.ID) > 0 {
			return
		}
		if leads && q.mayTakeLocked(look, p, c, qu) == "" {
			if q.standsLocked(qu.Giver) {
				if best, lead, says = qu, qu, unreadyWords(qu.First()); says == "" {
					says = questTooSoon
				}
			}
			return
		}
		if l := q.leadLocked(look, p, c, qu, map[int]bool{qu.ID: true}); l != nil && foldName(l.Giver) != here {
			best, lead, says = qu, l, questTooSoon
		}
	}
	for _, qu := range q.cat.leads[here] {
		if stepNPC(qu.First(), npc.Name, npc.ServerID) {
			try(qu, true)
		}
	}
	for _, qu := range q.cat.givers[here] {
		try(qu, false)
	}
	return lead, says
}

// leadLocked is what the player is to see to first for a quest that it may
// take but for the quests it requires finished: of those not finished one under
// way, else one to take now, else what one of them waits for in turn. nil when
// something else keeps the quest from the player, or nothing leads to it. seen
// is the quests looked at.
func (q *QuestEngine) leadLocked(look *factionLook, p *entity.Player, c *questChar, qu *database.Quest, seen map[int]bool) *database.Quest {
	g, unmet := database.UnmetRequire(qu.Required(), func(id int) bool { return q.requirementDoneLocked(p, c, id) })
	if !unmet {
		return nil
	}
	free := *qu
	free.Requires, free.RequireGroups = nil, nil
	if q.mayTakeLocked(look, p, c, &free) != "" {
		return nil
	}
	var back []*database.Quest
	for _, id := range g {
		r := q.cat.byID[id]
		if r == nil || seen[id] {
			continue
		}
		seen[id] = true
		if cq := c.quests[id]; cq != nil && cq.Active() {
			return r
		}
		back = append(back, r)
	}
	for _, r := range back {
		if q.mayTakeLocked(look, p, c, r) == "" && q.standsLocked(r.Giver) {
			return r
		}
	}
	for _, r := range back {
		if l := q.leadLocked(look, p, c, r, seen); l != nil {
			return l
		}
	}
	return nil
}

// standsLocked is whether a giver stands somewhere to be found.
func (q *QuestEngine) standsLocked(giver string) bool {
	return len(q.markSpotsLocked(time.Now())[foldName(giver)]) > 0
}

// pointToLocked has the journal point to a quest an NPC named to the player,
// though its giver is where the player was last (endsAtGiverLocked), and
// though the player had deleted its pointer.
func (q *QuestEngine) pointToLocked(p *entity.Player, c *questChar, id int) {
	q.undismissLocked(p, c, id)
	if !c.sentTo[id] {
		if c.sentTo == nil {
			c.sentTo = map[int]bool{}
		}
		c.sentTo[id] = true
		q.nudgeChar(c.serverID)
	}
}

// undismissLocked brings a deleted pointer back.
func (q *QuestEngine) undismissLocked(p *entity.Player, c *questChar, id int) {
	if !c.dismissed[id] {
		return
	}
	delete(c.dismissed, id)
	if err := q.store.RestorePointer(c.serverID, id); err != nil {
		log.Printf("Quests: %s's deleted pointer to %d: %v", p.Name, id, err)
	}
	q.nudgeChar(c.serverID)
}

// sentToLocked is the quests NPCs named to the player that it may still take,
// by id.
func (q *QuestEngine) sentToLocked(look *factionLook, p *entity.Player, c *questChar) []*database.Quest {
	var out []*database.Quest
	for id := range c.sentTo {
		if qu := q.cat.byID[id]; qu != nil && !c.dismissed[id] && c.timesDone(id) == 0 && q.mayTakeLocked(look, p, c, qu) == "" {
			out = append(out, qu)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
