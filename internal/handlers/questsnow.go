package handlers

import (
	"log"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

const (
	snowChainID    = 101307
	whirlwindSpawn = 119637
)

// ConfigureSnowChain enables the village's early kill credit and warning on Vanilla.
func (q *QuestEngine) ConfigureSnowChain(shard string) {
	q.vanillaSnow.Store(strings.EqualFold(strings.TrimSpace(shard), "live"))
}

// Step 5 is a single talk with no counter of its own. Use its saved count
// for one credited Whirlwind kill until Tamis sends that player to Guenzi.
// A step change, reset or abandonment clears it with the rest of the step.
// Only pass over the plain kill objective, never rewards or scripted events.
func snowVillageSteps(qu *database.Quest) bool {
	talk, kill, stew := qu.Step(5), qu.Step(6), qu.Step(7)
	return qu.Enabled && talk != nil && talk.Kind == database.StepTalk && talk.Target == "Tamis" &&
		!talk.AnyOrder && len(talk.Choices.Options) == 0 &&
		kill != nil && kill.Kind == database.StepKill && kill.Target == "Whirlwind" && kill.Count == 1 &&
		kill.XP == 0 && kill.RewardTunar == 0 && len(kill.RewardItems) == 0 && len(kill.Factions) == 0 &&
		len(kill.Spells) == 0 && len(kill.Events) == 0 && len(kill.ByClass) == 0 &&
		stew != nil && stew.Kind == database.StepTalk && stew.Target == "Guenzi"
}

// Called only for the characters in the world's kill credit list. Holding a
// key, looting the corpse or joining the group afterwards earns nothing.
func (q *QuestEngine) saveWhirlwindLocked(k entity.KillCredit, kp entity.KillPlayer, qu *database.Quest, cq *database.CharQuest) bool {
	if !q.vanillaSnow.Load() || cq.Step != 5 || k.World != 4 || k.NPCSpawn != whirlwindSpawn ||
		!snowVillageSteps(qu) || !stepKill(qu.Step(6), k) {
		return false
	}
	if cq.Count == 1 {
		return true
	}
	cq.Count = 1
	q.saveLocked(cq)
	if kp.Session != nil {
		SendClientMessage(kp.Session, "Whirlwind defeated. Speak with Tamis, then Guenzi, in the igloo village.")
	}
	log.Printf("Quests: %s earned Whirlwind credit before talking to Tamis", kp.Name)
	return true
}

// A single warning can be acknowledged by asking again. A new key holder or a
// newly arrived quester gets a fresh warning. It is never a travel lock.
type snowWarning struct {
	keyHolder uint32
	step      int
	until     time.Time
}

func snowErrand(cq *database.CharQuest) string {
	if cq == nil || !cq.Active() || cq.Done > 0 || cq.Step >= 8 {
		return ""
	}
	switch cq.Step {
	case 5:
		if cq.Count == 1 {
			return "Whirlwind is defeated. Speak with Tamis, then Guenzi, in the igloos."
		}
		return "Speak with Tamis, defeat Whirlwind, then speak with Guenzi."
	case 6:
		return "Defeat Whirlwind, then speak with Guenzi in the igloos."
	case 7:
		return "Speak with Guenzi in the igloos about the stew."
	default:
		return "Finish the earlier steps in your Chain of Snow journal."
	}
}

// warnSnowCrossing runs before any passage step or warp. Check the same
// nearby, living companions that moveGroup would bring along, even when
// the key holder has no unfinished business. Never take a world lock under q.mu.
func (h *InteractHandler) warnSnowCrossing(q *QuestEngine, sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	type traveler struct {
		id      uint32
		session *session.Session
		errand  string
	}
	group := []traveler{{id: p.CharServerID, session: sess}}
	gw := h.gameWorld
	if w, x, _, z, ok := gw.NPCSpot(npc.ServerID); ok {
		for _, m := range gw.GroupMembers(p) {
			if m.ServerID == p.ServerID {
				continue
			}
			mw, mx, _, mz, dead, here := gw.PlayerSpot(m)
			if !here || dead || mw != w || (mx-x)*(mx-x)+(mz-z)*(mz-z) > teleReach*teleReach {
				continue
			}
			ms := gw.FindSessionByEntityID(m.ServerID)
			if ms != nil && ms.CharacterInWorld() && !ms.PendingTermination() {
				group = append(group, traveler{id: m.CharServerID, session: ms})
			}
		}
	}

	now, warn := time.Now(), false
	q.mu.Lock()
	for i, t := range group {
		c := q.charLocked(t.id)
		cq := c.quests[snowChainID]
		group[i].errand = snowErrand(cq)
		if group[i].errand != "" {
			last := c.snowWarning
			if last.keyHolder != p.CharServerID || last.step != cq.Step || !now.Before(last.until) {
				warn = true
			}
		}
	}
	for _, t := range group {
		c := q.charLocked(t.id)
		c.snowWarning = snowWarning{}
		if warn && t.errand != "" {
			c.snowWarning = snowWarning{keyHolder: p.CharServerID, step: c.quests[snowChainID].Step, until: now.Add(30 * time.Second)}
		}
	}
	q.mu.Unlock()
	if !warn {
		return false
	}

	for _, t := range group[1:] {
		if t.errand != "" {
			SendClientMessage(t.session, "Before leaving Snow 2: "+t.errand+" Move away from the essence to stay here.")
		}
	}
	why := group[0].errand
	if why == "" {
		why = "Someone nearby in your group still has work to do in the igloo village."
	}
	forgetDialogs(p)
	h.sendDialogueBox(sess, why+" Crossing early leaves that task unfinished. Speak to the essence again within 30 seconds to travel anyway.")
	return true
}
