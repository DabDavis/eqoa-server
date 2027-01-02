package handlers

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// batcarrier.go — the infection of the vampires' quest where the world has bat
// camps (entity/batcamp.go): a kill step whose doing makes the player a vampire is
// done by the carrier's death alone, at once, whatever the step's count, and by no
// other bat's. The step is the flag the quest's giver gives: a group mate not on it
// is not infected, and one on it is without being hit, whatever the bat's level to
// it (the kill's own reach: entity.KillShareRange). Where no camps are, the step
// counts its kills as any other's does.

// infectsVampire is a kill step whose doing makes the player a vampire.
func infectsVampire(st *database.QuestStep) bool {
	if st == nil || st.Kind != database.StepKill {
		return false
	}
	for _, e := range st.Events {
		if e.Do == database.EventVampire {
			return true
		}
	}
	return false
}

// carrierHunt is a step only a camp's carrier does.
func (q *QuestEngine) carrierHunt(st *database.QuestStep) bool {
	return infectsVampire(st) && q.gw != nil && q.gw.BatCampsRun()
}

// batCampLine and batCampNote are what the map says of each place of the bats:
// they go round, and this is one place they may be at, not where they are now.
const batCampLine = "ROTATION: the bats move from place to place. This is only one possible spawn, and it may be empty now."

func batCampNote(n int) string {
	if n == 1 {
		return "The only possible spawn"
	}
	return fmt.Sprintf("1 of %d possible spawns", n)
}

// batCampSpots is every place the bats of the step may be at (jibrish, 2027-01-02:
// a mark at each, saying it is a rotation), the player's world first and nearest
// first. It never says which are up: a camp is still to be looked for.
func (q *QuestEngine) batCampSpots(st *database.QuestStep, world uint8, x, z float32) []entity.NPCSpot {
	var out []entity.NPCSpot
	for _, c := range q.gw.BatCampPlaces() {
		for _, t := range st.Targets() {
			if foldName(t) == foldName(c.NPC) {
				out = append(out, entity.NPCSpot{World: c.World, X: c.X, Z: c.Z, Name: c.NPC + " (ROTATION)"})
				break
			}
		}
	}
	nearestFirst(out, world, x, z)
	return out
}

// batKillLocked is whether kill k counts on c's kill step st: a step that infects,
// where there are camps, only the carrier's, which does it whole. One who has turned
// into a werebeast or taken the werehunters' brand since the giver sent it is not
// infected (the giver takes only the clean). Must be called with q.mu held.
func (q *QuestEngine) batKillLocked(k entity.KillCredit, kp entity.KillPlayer, c *questChar, cq *database.CharQuest, st *database.QuestStep) bool {
	if !k.BatCamps || !infectsVampire(st) {
		return true
	}
	if !k.BatCarrier {
		return false
	}
	w := q.wereQuestsLocked()
	if w.turnedOf(c) != "" || w.brand != 0 && c.hasFinished(w.brand) {
		log.Printf("Quests: %s killed the bats' carrier, not infected: a werebeast or a werehunter", kp.Name)
		if kp.Session != nil {
			SendClientMessage(kp.Session, "The bat's blood does not take hold in you.")
		}
		return false
	}
	cq.Count = max(st.Count, 1) - 1
	return true
}

// batCampUsage is #batcamp's line in #help.
const batCampUsage = "#batcamp [start|end|carrier <n>]"

// batCampCommand is #batcamp: the camp up in each chain, its place, bats and carrier,
// and the chain's next; start, the camp of that number brought up now for its whole
// time; end, it is taken away; carrier, one of its bats made the carrier.
func (h *ChatHandler) batCampCommand(sess *session.Session, args []string) {
	now := time.Now()
	if len(args) == 0 {
		st, hunted := h.gameWorld.BatCamps(now)
		for _, l := range batCampLines(st, hunted, now) {
			h.gmReply(sess, l)
		}
		return
	}
	n, err := 0, error(nil)
	if len(args) == 2 {
		n, err = strconv.Atoi(args[1])
	}
	if len(args) != 2 || err != nil {
		h.gmReply(sess, "Usage: "+batCampUsage)
		return
	}
	switch strings.ToLower(args[0]) {
	case "start":
		c, ok := h.gameWorld.StartBatCamp(n, now)
		if !ok {
			h.gmReply(sess, fmt.Sprintf("#batcamp: no camp %d", n))
			return
		}
		h.gmReply(sess, "#batcamp: up now: "+batCampPlace(c))
	case "end":
		if !h.gameWorld.EndBatCamp(n) {
			h.gmReply(sess, fmt.Sprintf("#batcamp: camp %d is not up", n))
			return
		}
		h.gmReply(sess, fmt.Sprintf("#batcamp: camp %d is gone until its chain's next turn", n))
	case "carrier":
		id := h.gameWorld.MakeBatCarrier(n)
		if id == 0 {
			h.gmReply(sess, fmt.Sprintf("#batcamp: camp %d is not up", n))
			return
		}
		h.gmReply(sess, fmt.Sprintf("#batcamp: bat %d is the carrier", id))
	default:
		h.gmReply(sess, "Usage: "+batCampUsage)
	}
}

func batCampPlace(c database.BatCamp) string {
	return fmt.Sprintf("%d %s, world %d at %.0f, %.0f, %.0f", c.Ord, c.Name, c.World, c.X, c.Y, c.Z)
}

// batCampLines is #batcamp's answer.
func batCampLines(st []entity.BatCampStatus, hunted float64, now time.Time) []string {
	if len(st) == 0 {
		return []string{"#batcamp: no bat camps here (table batcamps)"}
	}
	out := []string{fmt.Sprintf("#batcamp: %.0f minutes hunted since the last carrier", hunted)}
	for _, s := range st {
		up := "none up"
		switch {
		case s.Up && s.Over:
			up = batCampPlace(s.Camp) + ": over"
		case s.Up:
			who := "no carrier yet"
			if s.Carrier != 0 {
				who = fmt.Sprintf("carrier %d", s.Carrier)
			}
			up = fmt.Sprintf("%s: %d bats, %s, %v left", batCampPlace(s.Camp), s.Bats, who, s.Until.Sub(now).Round(time.Second))
		}
		out = append(out, up, fmt.Sprintf("  next: %s, in %v", batCampPlace(s.Next), s.NextAt.Sub(now).Round(time.Second)))
	}
	return out
}
