package handlers

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// A quest's events and its loot steps (quests.go; tools/quests/FORMAT.md).
//
// Events are what a quest does when it is taken (accept) and finished
// (finish), and what a step does when it becomes the step to do (start) and
// when it is done (done), in the order written, after the engine's own words
// at that moment:
//
//   - popup: a window the player closes. CLIENT's only box a server opens
//     that waits for the player is Msg0034's question (VIDialogBox, queued
//     while another is up), so a popup is one with a single answer ("OK"
//     unless the event names one), the text before its last 127 characters
//     said in 0x0046 boxes first, as the quests' questions are.
//   - say: an NPC's words, a 0x0046 box a line, its name before each.
//   - give: items into the inventory, as a reward's.
//   - spawn: a copy of an NPC a few steps in front of the player for the step
//     (World.SpawnForQuest), hostile or not; it goes when the step is done, the
//     quest given up or reset, the player away, or after questSpawnLife. A
//     spawn on a step's done is the NEXT step's (moradhim's rogue L10: each
//     mine disabled sends a goblin at the player, to be fought on the way to
//     the next): it goes when that step is done, or with the quest. Of an
//     NPC that stands out of the world (entity/spawnonly.go: there only to be
//     copied, no other to fight), a kill or loot step's spawns lost (gone
//     with their life or the player's leaving, a corpse gone unlooted) are
//     made again as the step first made them when the player comes within
//     questRespawnReach of where that NPC stands, or, for a kill or loot step,
//     within questPlacedReach of the spot the spawn places it, or in the place
//     whose reaching raised it (respawnLost), or kills one more of the creature
//     whose hunt called it (questcallagain.go).
//   - attack: an NPC near the player (the event's npc, else the step's target)
//     turns on it, as a hostile spawn does (World.QuestAttack): the man
//     himself, not a copy, so a talk step's done is the one the player came to
//     see refusing it (Lady Furess's Packages: "Talk to Valraen, he will
//     attack you"), where a spawn is Jarek's creation, something the step
//     brings. One with the NPC bit is left alone (players could not hit it
//     back): the content clears it first (a seed set's attackable list).
//   - visual: a spell visual (a SPELLFX.CSF DictID) played from the player on
//     itself, as a cast's 0x00B1 begins one for everyone who sees it.
//   - teleport: the player warped as a travel NPC warps it (a world its
//     client cannot load is refused); to "mainland", to its race's spot on the
//     disc's worlds (its wire race's start row for its class: where it would
//     have started before its race had a homeland); with bind, bound where it
//     lands as a spiritmaster binds (a homeland's gatekeeper: Return Home and
//     a death take the player to its new city, not back to the homeland).
//   - vampire: the player made a vampire (database.QuestStore.MarkVampire, a
//     charvampire row of source quest, and in force where it stands:
//     entity/vampire.go): the vampire quest's bats, whose blood changes
//     whoever kills enough of them. Nothing is said: the guide's player
//     learns of it from the sun, or from Grindal.
//   - trigger: a GM trigger (gmtriggers.go, by its name) fired with the player as
//     its firer: the guides' raid encounters. A step that fires one of a lock
//     already held is not done, nothing handed in (triggerBusyLocked).
//   - dostep: the step just started tried at once: a repeatable hand-in at its
//     giver is done on the answer that takes it, with no second talk.
//   - near (a time, not an action: {"on":"near", ...}): a step's events run
//     while the player on it stands within a place, once each coming in, not
//     while a trigger among them is held by its lock (questnear.go; petition
//     3332, Tallon's fortress woken again by those past its reach step).
//   - playerdeath: the player dies as the quest's price (questdeath.go): no
//     debt, no tunar, never a Hardcore fall; the events after it wait for its
//     respawn at the bind point (Envaric Ascension, petition 3488).
//   - classquest: the player's own city class quests of the event's level
//     finished too (classQuestLocked): a homeland's starter quest stands for
//     its city's, so the guildmaster on the mainland goes on from there.
//
// A loot step (kind loot) is a kill step whose kills drop its item: each kill
// of its creature puts one on the corpse at the step's chance, once for the
// corpse and for whoever loots it, whether or not anyone of the kill is on the
// quest (questpreloot.go; the owner, 2026-11-21); the step counts what the
// player takes off corpses while it is the step to do (the character's quest
// count, as a kill step counts kills; what the pack holds when the step starts
// counts at once), and is done at its count.

// questSpawnLife is how long a quest's spawn stays at most.
const questSpawnLife = 10 * time.Minute

// questRespawnReach is how near where a spawn-only creature stands a player on
// a step must come for the step's lost spawns of it to be made again
// (respawnLost): an aggressive creature's own radius as it was, 21. It stays 21
// when the creatures' sight came down to 18 (entity.DefaultAggroRadius, Live
// petition 5726): a quest's reach is not a creature's sight.
const questRespawnReach = 21

// questPlacedReach is how near the spot a spawn event places its creature a
// player on a kill or loot step must come for it to be made again
// (byPlacedSpot).
const questPlacedReach = 40

// questFloorReach is how far over or under a player a creature may stand and
// still be one it can hunt from there (byReachedPlace): past that it is on
// another floor. Ours.
const questFloorReach = 25

// questPopupAnswer is a popup's answer when its event names none.
const questPopupAnswer = "OK"

// questSpawn is an NPC a step's spawn event placed.
type questSpawn struct {
	id          entity.EntityID
	quest, step int
	until       time.Time
	// npc is the event's NPC as written (a survive step's kept spawns are
	// counted by it: questsurvive.go)
	npc string
	// group: made by a group spawn event (database.QuestEvent.Group), one a
	// group mate on another quest that spawns the same NPC fights too
	group bool
	// fought is when it was last seen in a fight past its time (zero: not
	// seen so): a fight is never cut off (spawnFightGrace)
	fought time.Time
	// An expired copy that must be reported to an NPC remains in the
	// list with id zero until it is raised again.
	retryNPC   string
	retryDelay time.Duration
	retryAt    time.Time
}

// spawnFightGrace is how long a timed spawn past its time stays after its
// fight ends (Live ticket 5308, 2026-11-19: a quest's 900k "An Ancient Corpse"
// went at its 30 minutes with a fifth of its health left, mid-fight): it is
// never taken while it fights (someone on its hate list, or an enemy it is
// on: World.NPCFighting), and once out of one this long it goes. Ours.
const spawnFightGrace = 30 * time.Second

// timedSpawnHolds is whether a timed spawn whose time is up stays for now: in
// a fight (its fought clock set to now), or within spawnFightGrace of its last
// one. fought is the spawn's clock, moved here.
func timedSpawnHolds(fighting bool, fought *time.Time, now time.Time) bool {
	if fighting {
		*fought = now
		return true
	}
	return !fought.IsZero() && now.Sub(*fought) < spawnFightGrace
}

// questEventsLocked does a quest's own events of one time.
func (q *QuestEngine) questEventsLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, on string) {
	q.runEventsLocked(sess, p, c, qu, 0, 0, database.EventsOn(qu.Events, on))
}

// stepEventsLocked does a step's events of one time, a spawn among them
// spawnStep's (the step it lives for).
func (q *QuestEngine) stepEventsLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, st *database.QuestStep, on string, spawnStep int) {
	q.runEventsAfterLocked(sess, p, c, qu, st.Step, spawnStep, database.EventsOn(st.Events, on), talkWait(qu, st, on))
}

// questSpawnWait is how long the attackers a conversation brings stand before
// they attack (entity/questwait.go), the player's time to close the NPC's boxes
// and turn to them; so do the ones made again as he comes back for them.
// questRestartWait is theirs after a keep restart, as his client loads. Ours.
const (
	questSpawnWait   = 10 * time.Second
	questRestartWait = 20 * time.Second
)

// talkWait is how long a step's attackers stand at one of its times: a talk's
// (questSpawnWait) when the time comes of one, the step itself done at an NPC,
// or started by the step before's, or by the quest's taking, or a box of the
// quest's own opened as they are brought (Slagbreath ticket 8735: Goran's
// beasts came on as the window saying so covered the screen); none else (a
// kill, a place reached: no box is open).
func talkWait(qu *database.Quest, st *database.QuestStep, on string) time.Duration {
	by := st
	if on == database.EventStart {
		by = nil
		for i := range qu.Steps {
			if s := &qu.Steps[i]; s.Step < st.Step && (by == nil || s.Step > by.Step) {
				by = s
			}
		}
	}
	if by == nil || database.AtNPC(by.Kind) || opensBox(database.EventsOn(st.Events, on)) ||
		on == database.EventStart && opensBox(database.EventsOn(by.Events, database.EventDone)) {
		return questSpawnWait
	}
	return 0
}

// opensBox is whether any of the events opens a box on the player's screen.
func opensBox(evs []database.QuestEvent) bool {
	return slices.ContainsFunc(evs, func(e database.QuestEvent) bool {
		return e.Do == database.EventPopup || e.Do == database.EventSay
	})
}

// runEventsLocked does events in order for the quest (step its step, 0 the
// quest's own; a spawn is spawnStep's). Nothing is done for a character not in
// the world.
func (q *QuestEngine) runEventsLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, step, spawnStep int, evs []database.QuestEvent) {
	q.runEventsAfterLocked(sess, p, c, qu, step, spawnStep, evs, 0)
}

// runEventsAfterLocked is runEventsLocked with whoever its events set on the
// player standing for wait first (talkWait).
func (q *QuestEngine) runEventsAfterLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, step, spawnStep int, evs []database.QuestEvent, wait time.Duration) {
	if sess == nil || p == nil || len(evs) == 0 {
		return
	}
	slots := spawnSlots(evs, func(i int) int {
		if evs[i].Do != database.EventSpawn {
			return 0
		}
		return max(evs[i].Count, 1)
	})
	for i, e := range evs {
		switch e.Do {
		case database.EventPlayerDeath:
			if q.priceDeathLocked(sess, p, c, qu, step, spawnStep, evs[i+1:]) { // questdeath.go
				return // the rest after its respawn
			}
		case database.EventPopup:
			q.popupLocked(sess, c, e.Text, e.Answer)
		case database.EventSay:
			q.tellLocked(c, sess, e.NPC, sayLines(e.Text)...)
		case database.EventGive:
			items := database.ParseItemCounts(e.Items)
			if e.UnlessHeld {
				items = q.notHeldLocked(p, items)
			}
			q.tellLocked(c, sess, "", q.giveItemsLocked(sess, p, items)...)
		case database.EventTake:
			q.tellLocked(c, sess, "", q.takeBackLocked(sess, p, database.ParseItemCounts(e.Items))...)
		case database.EventSpawn:
			slots[i].wait = wait
			q.spawnLocked(p, c, qu, spawnStep, e, false, slots[i])
		case database.EventWeaken:
			q.weakenSpawnLocked(sess, p, c, qu.ID, step, e)
		case database.EventAttack:
			q.attackLocked(p, qu, step, e, wait)
		case database.EventVisual:
			fx, ok := database.ParseVisualID(e.FX)
			if !ok || q.gw == nil {
				log.Printf("Quests: %q step %d: visual %q is no DictID", qu.Name, step, e.FX)
				continue
			}
			q.gw.PlayVisualOn(sess, fx, time.Duration(e.Seconds*float64(time.Second)))
		case database.EventTeleport:
			q.teleportLocked(sess, p, c, qu, e)
		case database.EventVampire:
			q.vampireLocked(p, qu)
		case database.EventTrigger:
			if e.Hold {
				continue // fired at the step's NPC, before the step is done (holdLocked)
			}
			if res := q.takeReservedLocked(c.serverID, e.Trigger); res != nil {
				// a hand-in's run, reserved before it took anything (questatomic.go)
				if _, err := Triggers().Activate(res); err != nil {
					log.Printf("Quests: %q step %d starts its reserved %q: %v", qu.Name, step, e.Trigger, err)
				}
				continue
			}
			if Triggers().BusyNamed(e.Trigger) && q.mateRunsLocked(p, e.Trigger) && !q.mateRunKilledLocked(qu, step, e.Trigger) {
				log.Printf("Quests: %q step %d: %s joins the group's %q", qu.Name, step, p.Name, e.Trigger)
				continue
			}
			if _, err := Triggers().FireNamed(e.Trigger, TriggerFirer{Name: p.Name, Sess: sess, Player: p, Quiet: true}); err != nil {
				log.Printf("Quests: %q step %d fires %q: %v", qu.Name, step, e.Trigger, err)
			}
		case database.EventDoStep:
			if cq := c.quests[qu.ID]; cq != nil && cq.Active() {
				if open := openSteps(qu, cq); len(open) > 0 && database.AtNPC(open[0].Kind) {
					q.atNPCLocked(sess, p, c, qu, cq, open[0], false, -1)
				}
			}
		case database.EventClassQuest:
			q.classQuestLocked(p, c, qu, e.Level)
		case database.EventCast:
			q.castLocked(sess, p, qu, step, e.Spell)
		case database.EventHide:
			q.hideLocked(p, qu, step, e)
		case database.EventDie:
			q.dieLocked(p, qu, step, e)
		case database.EventClock:
			q.startClockLocked(c, qu, e, time.Now()) // questtrials.go
		case database.EventWard:
			// held while the step is the one to do (questtrials.go's checkWardsLocked)
		case database.EventFall:
			// held while the step is the one to do (questfall.go)
		case database.EventBack:
			q.backEventLocked(sess, p, c, qu, e) // questtrials.go
		default:
			log.Printf("Quests: %q step %d: no event %q", qu.Name, step, e.Do)
		}
	}
}

// classQuestLocked is a classquest event: every city class quest of the level
// (database.ClassQuestLevel: the import key 1-20/<city>/<class>/L<level>) that
// is in the game, takes the player's class and takes its race as the quests
// ask it (questRaceTakes: a race of the server's passes as one of the game's)
// is written finished for the character, once, with no reward and no word.
// The races' homelands (tools/quests/gen_homelands.py; the owner, 2026-11-10:
// "follow the same template as the other main race quests"): a homeland's
// starter quest of a level gives what the city's gives, so the city's is done
// with it, and the guildmaster on the mainland offers the next one (level 7
// after the homeland's five), not the tunic again. Every quest that matches:
// a race that passes as a human could take Freeport's and Qeynos's alike. One
// the character has a row in already (under way, or finished) is left as it
// is. A class its race's cities have no chain for (an Aviak druid: Halas
// trains none) finishes the class's quests of the level in every city
// (cityClassQuestsLocked): the homes' chain goes to level 20 (the owner,
// 2026-11-11), and the path quests of level 30 ask a city's level 20 done.
func (q *QuestEngine) classQuestLocked(p *entity.Player, c *questChar, by *database.Quest, level int) {
	if p == nil || c == nil || level < 1 {
		return
	}
	for _, qu := range q.cityClassQuestsLocked(p, level, by.ID) {
		if c.quests[qu.ID] != nil {
			continue
		}
		cq := &database.CharQuest{ServerID: c.serverID, QuestID: qu.ID, Done: 1}
		c.quests[qu.ID] = cq
		q.saveLocked(cq)
		log.Printf("Quests: %s's %q (%s) is finished with %q", p.Name, qu.Name, database.QuestImportKey(qu.Source), by.Name)
	}
}

// cityClassQuestsLocked are the city class quests of a level that stand for
// the player's (a classquest event's of that level, other than except): those
// in the game that take its class and its race as the quests ask it; when no
// city has a chain for its class and race, the class's of every city.
func (q *QuestEngine) cityClassQuestsLocked(p *entity.Player, level, except int) []*database.Quest {
	var byRace, byClass []*database.Quest
	for _, qu := range q.cat.all {
		if !qu.Enabled || qu.ID == except || database.ClassQuestLevel(qu.Source) != level {
			continue
		}
		// a city's class quest names its classes and its races: one that
		// names none is no class's own
		if !containsInt(qu.Classes, p.Class) || len(qu.Races) == 0 {
			continue
		}
		byClass = append(byClass, qu)
		if questRaceTakes(qu.Races, p.Race) {
			byRace = append(byRace, qu)
		}
	}
	if len(byRace) > 0 {
		return byRace
	}
	return byClass
}

// classQuestLevel is the level of the city class quests a quest's classquest
// event finishes (a homeland's quest), 0 when it has none.
func classQuestLevel(qu *database.Quest) int {
	for _, e := range database.EventsOn(qu.Events, database.EventFinish) {
		if e.Do == database.EventClassQuest && e.Level > 0 {
			return e.Level
		}
	}
	return 0
}

// standsFinishedLocked is whether a quest with a classquest event (a
// homeland's) stands finished for the player because a city class quest it
// stands for is: one who did its city's level 7 on the mainland (the
// gatekeeper's flight comes after the home's level 5, and the homes' coaches
// bring it back) is not offered the home's level 7 again, nor paid twice, and
// the home's level 10, which asks its level 7, is offered.
func (q *QuestEngine) standsFinishedLocked(p *entity.Player, c *questChar, qu *database.Quest) bool {
	if qu == nil || p == nil {
		return false
	}
	level := classQuestLevel(qu)
	if level == 0 {
		return false
	}
	for _, city := range q.cityClassQuestsLocked(p, level, qu.ID) {
		if c.hasFinished(city.ID) {
			return true
		}
	}
	return false
}

// triggerBusyLocked is what is said when a step's doing would fire a trigger whose
// lock is held (its event's text), "" when it may be done: nothing is handed in for
// a firing that would not happen.
func (q *QuestEngine) triggerBusyLocked(st *database.QuestStep) string {
	for _, e := range database.EventsOn(st.Events, database.EventDone) {
		if e.Do == database.EventTrigger && Triggers().BusyNamed(e.Trigger) {
			return orText(e.Text, "Others are there already. Come back when they are done.")
		}
	}
	return ""
}

// joinsMatesFightLocked is whether a step whose trigger's lock is held is done all
// the same: the run is one of p's group's (a raid's too), still on, and raises what
// the quest's next step hunts. One of a group starts the fight and the others, on the
// same step, go on to it beside them instead of being told to wait until it is over
// (Live petition 6146: Watcher Gabnu's attack, one shard short in a group of two). A
// talk or a reach alone, that takes nothing: what is handed in raises its own.
func (q *QuestEngine) joinsMatesFightLocked(p *entity.Player, qu *database.Quest, st *database.QuestStep) bool {
	if st.Kind != database.StepTalk && st.Kind != database.StepReach || len(st.Items) > 0 || st.Tunar > 0 {
		return false
	}
	next := qu.Next(st.Step)
	if next == nil || !database.Hunts(next.Kind) {
		return false
	}
	raised := false
	for _, e := range database.EventsOn(st.Events, database.EventDone) {
		if e.Do != database.EventTrigger || !Triggers().BusyNamed(e.Trigger) {
			continue
		}
		if !q.mateRunsLocked(p, e.Trigger) {
			return false // another's fight
		}
		if Triggers().RunKilled(e.Trigger, next.Target) {
			return false // its kill is down: nothing to join (Heirloom petition 4872)
		}
		raised = raised || Triggers().SpawnsNPC(e.Trigger, next.Target)
	}
	return raised
}

// mateRunKilledLocked is whether the run of the trigger called name that a step's
// doing would join has already lost what the quest's next step hunts (RunKilled):
// it is not joined; the firing then goes as any other (a fresh run, or none while
// the lock is held).
func (q *QuestEngine) mateRunKilledLocked(qu *database.Quest, step int, name string) bool {
	if qu == nil {
		return false
	}
	next := qu.Next(step)
	return next != nil && database.Hunts(next.Kind) && Triggers().RunKilled(name, next.Target)
}

// mateRunsLocked is whether a group mate of p (a raid's too) fired the run of the
// trigger called name that is on.
func (q *QuestEngine) mateRunsLocked(p *entity.Player, name string) bool {
	if q.gw == nil || p == nil {
		return false
	}
	by := Triggers().RunBy(name)
	if by == 0 {
		return false
	}
	members := q.gw.GroupMembers
	if q.mates != nil {
		members = q.mates
	}
	for _, m := range members(p) {
		if m != nil && m != p && m.CharServerID == by {
			return true
		}
	}
	return false
}

// vampireLocked is a vampire event: the player's character made a vampire,
// kept and in force where it stands.
func (q *QuestEngine) vampireLocked(p *entity.Player, qu *database.Quest) {
	if q.store == nil || content.FeatureLocked(p.CharServerID, content.Vampire) {
		return
	}
	newly, err := q.store.MarkVampire(p.CharServerID, qu.Name)
	if err != nil {
		log.Printf("Quests: %q made %s a vampire, not kept: %v", qu.Name, p.Name, err)
	}
	if q.gw != nil {
		q.gw.SetVampire(p.CharServerID, true)
	}
	if newly {
		log.Printf("Quests: %q made %s a vampire", qu.Name, p.Name)
	}
}

// popupLocked opens a window the player closes: text (its lines, each cut
// to boxes) in 0x0046 boxes, its last part the question of a 0x0034 with one
// answer, which changes nothing.
func (q *QuestEngine) popupLocked(sess *session.Session, c *questChar, text, answer string) {
	var parts []string
	for _, l := range sayLines(c.say(text)) {
		parts = append(parts, splitSay(l, questAskChars)...)
	}
	if len(parts) == 0 {
		return
	}
	q.tellLocked(c, sess, "", parts[:len(parts)-1]...)
	q.askLocked(sess, c, "", parts[len(parts)-1], questAskStep,
		[]questChoice{{kind: choiceNothing, label: orText(answer, questPopupAnswer)}})
}

// giveItemsLocked gives items as a reward does and returns the lines that say so.
func (q *QuestEngine) giveItemsLocked(sess *session.Session, p *entity.Player, items []database.ItemCount) []string {
	var lines []string
	for _, it := range items {
		pat, err := q.items.GetItemPattern(it.PatternID)
		if err != nil || pat == nil {
			log.Printf("Quests: item %d: %v", it.PatternID, err)
			continue
		}
		n, err := GiveItemNow(sess, q.gw, q.inv, *pat, it.Count)
		if err != nil {
			log.Printf("Quests: giving %s %q: %v", p.Name, pat.ItemName, err)
		}
		if n > 0 {
			lines = append(lines, "You have received "+countOf(n, pat.ItemName)+".")
		}
		if n < it.Count {
			lines = append(lines, fmt.Sprintf("Your inventory is full: %s could not be given.", countOf(it.Count-n, pat.ItemName)))
		}
	}
	return lines
}

// notHeldLocked is items less what the player's inventory and bank hold of each (a give event's
// unless_held): the tradeskill tutorials give their kit each time they are taken, and giving one
// up to take it again left one character 4 hammers and 4 recipes (board #204), while a used
// emblem, sold by no merchant, must still come back.
func (q *QuestEngine) notHeldLocked(p *entity.Player, items []database.ItemCount) []database.ItemCount {
	have := map[int]int{}
	for _, r := range q.heldItems(p) {
		have[r.Pattern.PatternID] += r.StackLeft
	}
	if q.inv != nil && len(items) > 0 {
		// what is put away in the bank is held too
		banked, err := q.inv.GetBankItems(p.CharServerID)
		if err != nil {
			log.Printf("Quests: %s's bank: %v", p.Name, err)
		}
		for _, r := range banked {
			have[r.Pattern.PatternID] += r.StackLeft
		}
	}
	var out []database.ItemCount
	for _, it := range items {
		if n := it.Count - have[it.PatternID]; n > 0 {
			it.Count = n
			out = append(out, it)
		}
	}
	return out
}

// spawnLocked places a step's spawn and remembers it.
func (q *QuestEngine) spawnLocked(p *entity.Player, c *questChar, qu *database.Quest, step int, e database.QuestEvent, afterRestart bool, slot spawnSlot) {
	if q.gw == nil || step == 0 {
		return
	}
	n := max(e.Count, 1)
	if slot.of < slot.at+n {
		slot = spawnSlot{of: n, wait: slot.wait} // the event's own copies alone
	}
	if e.Group {
		if mate := q.mateSpawnStandsLocked(p, c, qu.ID, step, strings.TrimSpace(e.NPC)); mate != "" {
			log.Printf("Quests: %q step %d: %s fights %s's spawns of the step (group)", qu.Name, step, p.Name, mate)
			return
		}
	}
	if q.holdSpawnLocked(p, c, qu, step, e) {
		return
	}
	owner, index, retry := q.spawnRetryLocked(p, c.serverID, qu.ID, step, []database.QuestEvent{e})
	if retry && !q.spawnRetryReadyLocked(owner, index) {
		return
	}
	from := len(q.spawns[c.serverID])
	q.spawnSomeLocked(p, c, qu, step, e, 0, n, slot, afterRestart)
	q.finishSpawnRetryLocked(owner, index, retry, c.serverID, from)
}

// mateSpawnStandsLocked is the name of a group mate of p (a raid's too) other
// than p whose spawns of the quest's step stand (alive, or a corpse lying), or
// whose group spawn of an NPC of one of npcs' names does (another quest's: the
// good casters' and the evil melees' epics raise the same Boldunder, the owner's
// Evil Melee epic, 2026-11-18), "" for none: a group spawn event's
// (database.QuestEvent.Group) one set for the group. Must be called with q.mu
// held.
func (q *QuestEngine) mateSpawnStandsLocked(p *entity.Player, c *questChar, quest, step int, npcs ...string) string {
	if q.gw == nil || p == nil {
		return ""
	}
	members := q.gw.GroupMembers
	if q.mates != nil {
		members = q.mates
	}
	for _, m := range members(p) {
		if m == nil || m == p || c != nil && m.CharServerID == c.serverID {
			continue
		}
		if q.spawnStandsLocked(m.CharServerID, quest, step) || q.groupSpawnOfStandsLocked(m.CharServerID, npcs) {
			return m.Name
		}
	}
	return ""
}

// groupSpawnOfStandsLocked is whether a character's group spawn of an NPC of
// one of the names (any quest's, any step's) stands: alive, or a corpse lying.
// Must be called with q.mu held.
func (q *QuestEngine) groupSpawnOfStandsLocked(serverID uint32, npcs []string) bool {
	for _, s := range q.spawns[serverID] {
		if !s.group || !slices.ContainsFunc(npcs, func(n string) bool { return n != "" && strings.EqualFold(n, s.npc) }) {
			continue
		}
		if q.gw.NPCAlive(s.id) {
			return true
		}
		if _, lies := q.gw.CorpseLies(s.id); lies {
			return true
		}
	}
	return false
}

// questWeakenedAlready is said to a potion's carrier who comes near its spawn
// once another (or the same) carrier has weakened it: the spawn's name.
const questWeakenedAlready = "%s is already weakened."

// weakenSpawnLocked recognizes either epic route's copy when the players are
// grouped. A potion never affects a copy summoned by a different party.
// Its text is a popup and a chat line both, and a carrier who comes near a
// copy weakened already is told so (Heirloom, 2026-12-07: a corpse weakened
// as it rose, its popup lost behind the step's own, and the walk up to it
// after that silent, looked like a potion that did nothing).
func (q *QuestEngine) weakenSpawnLocked(sess *session.Session, p *entity.Player, c *questChar, quest, step int, e database.QuestEvent) {
	if q.gw == nil || e.RequiredItem <= 0 {
		return
	}
	legacy := false
	if cq := c.quests[quest]; cq != nil && e.LegacyHandInStep > 0 && e.LegacyHandInStep < cq.Step {
		_, chose := database.ParsePicks(cq.Picks)[e.LegacyHandInStep]
		legacy = !chose
	}
	if !legacy && len(q.notHeldLocked(p, []database.ItemCount{{PatternID: e.RequiredItem, Count: 1}})) > 0 {
		return
	}
	apply := func(owner uint32, eligible func(questSpawn) bool) bool {
		for _, s := range q.spawns[owner] {
			if !eligible(s) || !strings.EqualFold(s.npc, e.NPC) {
				continue
			}
			switch q.gw.WeakenQuestSpawn(s.id) {
			case entity.QuestWeakenNow:
				q.popupLocked(sess, c, e.Text, e.Answer)
				if sess != nil {
					for _, l := range sayLines(c.say(e.Text)) {
						SendClientMessage(sess, l)
					}
				}
				return true
			case entity.QuestWeakenBefore:
				if sess != nil {
					SendClientMessage(sess, fmt.Sprintf(questWeakenedAlready, s.npc))
				}
				return true
			}
		}
		return false
	}
	if apply(c.serverID, func(s questSpawn) bool { return s.quest == quest && s.step == step }) {
		return
	}
	members := q.gw.GroupMembers
	if q.mates != nil {
		members = q.mates
	}
	for _, mate := range members(p) {
		if mate != nil && mate.CharServerID != c.serverID && apply(mate.CharServerID, func(s questSpawn) bool { return s.group }) {
			return
		}
	}
}

// eventNPCs is the NPCs spawn events name.
func eventNPCs(evs []database.QuestEvent) []string {
	out := make([]string, 0, len(evs))
	for _, e := range evs {
		out = append(out, strings.TrimSpace(e.NPC))
	}
	return out
}

// groupSpawns reports whether a step's spawns are a group's (every one of
// them a group spawn event): what respawnLost asks before making them again.
func groupSpawns(evs []database.QuestEvent) bool {
	for _, e := range evs {
		if !e.Group {
			return false
		}
	}
	return len(evs) > 0
}

// spawnSlot is where a spawn event's copies stand among all its step's that
// come at once at the same place: its copy i is number at+i of of.
// A hostile one stands for wait before it attacks (entity/questwait.go).
type spawnSlot struct {
	at, of int
	wait   time.Duration
}

// spawnSlots numbers the spawns of evs at once across the events (jib board
// #1592/#1602, jibrish 2026-12-10: "spread a step's spawns apart, indexed
// across the step's events"; two events of one copy each stood on one spot):
// event i brings count(i) copies (0: none), numbered on from the copies of the
// events before it that stand at the same place (the player's front, or the
// event's own place, SpawnForQuestAt's).
func spawnSlots(evs []database.QuestEvent, count func(i int) int) []spawnSlot {
	type place struct {
		world int
		x, z  float32
	}
	at := func(e database.QuestEvent) place {
		if e.X == 0 && e.Z == 0 {
			return place{world: -1} // the player's front
		}
		return place{e.World, e.X, e.Z}
	}
	out := make([]spawnSlot, len(evs))
	next := map[place]int{}
	for i, e := range evs {
		if n := count(i); n > 0 {
			out[i].at = next[at(e)]
			next[at(e)] += n
		}
	}
	for i, e := range evs {
		if count(i) > 0 {
			out[i].of = next[at(e)]
		}
	}
	return out
}

// spawnSomeLocked places and remembers copies from..upto-1 of a spawn event's,
// copy i number slot.at+i of slot.of round its place.
// Restart recovery honors a fixed location even if the player has since left its world.
func (q *QuestEngine) spawnSomeLocked(p *entity.Player, c *questChar, qu *database.Quest, step int, e database.QuestEvent, from, upto int, slot spawnSlot, afterRestart bool) {
	life := questSpawnLife
	if e.Minutes > 0 {
		life = time.Duration(e.Minutes * float64(time.Minute))
	}
	world, _, _, _, inWorld := q.gw.PlayerPlace(p)
	placed := (e.X != 0 || e.Z != 0) && (afterRestart || inWorld && int(world) == e.World)
	if !placed && e.UnweakenedHPPercent > 0 {
		return // this encounter has no fallback at the player's current place
	}
	for i := from; i < upto; i++ {
		var id entity.EntityID
		var name string
		var ok bool
		if placed {
			id, name, ok = q.gw.SpawnForQuestAt(strings.TrimSpace(e.NPC), p, entity.QuestSpawnPlace{World: uint8(e.World),
				X: e.X, Y: e.Y, Z: e.Z, Hostile: e.Hostile, Untouchable: e.Untouchable,
				UnweakenedHPPercent: e.UnweakenedHPPercent, Wait: slot.wait}, slot.at+i, slot.of)
		} else {
			id, name, ok = q.gw.SpawnForQuestAfter(strings.TrimSpace(e.NPC), p, e.Hostile && !e.Untouchable, slot.at+i, slot.of, slot.wait)
			if ok && e.Untouchable {
				q.gw.MarkSpawn(id, true, false)
			}
		}
		if !ok {
			log.Printf("Quests: %q step %d: no NPC %q to spawn", qu.Name, step, e.NPC)
			return
		}
		if lv, _ := database.SpawnLevel(e.Con, p.Level); lv > 0 {
			q.gw.LevelSpawn(id, lv) // its con the same to whoever raises it (QuestEvent.Con)
		}
		if q.spawns == nil {
			q.spawns = map[uint32][]questSpawn{}
		}
		q.spawns[c.serverID] = append(q.spawns[c.serverID], questSpawn{id: id, quest: qu.ID, step: step,
			until: time.Now().Add(life), npc: strings.TrimSpace(e.NPC), group: e.Group,
			retryNPC: e.RetryNPC, retryDelay: time.Duration(e.RetryMinutes * float64(time.Minute))})
		if e.UnweakenedHPPercent > 0 {
			q.refreshWeakenNearLocked(p, c, e)
		}
		log.Printf("Quests: %q step %d spawned %q (%d) for %s", qu.Name, step, name, id, p.Name)
	}
}

// hideLocked is a hide event of the quest's step: the NPCs of its name near the
// player out of every view for its minutes (database.EventHide), as the human
// a spawn beside it stands for is. Must be called with q.mu held.
func (q *QuestEngine) hideLocked(p *entity.Player, qu *database.Quest, step int, e database.QuestEvent) {
	if q.gw == nil || step == 0 {
		return
	}
	world, x, _, z, ok := q.gw.PlayerPlace(p)
	if !ok {
		return
	}
	life := questSpawnLife
	if e.Minutes > 0 {
		life = time.Duration(e.Minutes * float64(time.Minute))
	}
	n := q.gw.HideNPCs(strings.TrimSpace(e.NPC), world, x, z, database.HideReach, time.Now().Add(life))
	log.Printf("Quests: %q step %d hid %d %q near %s for %s", qu.Name, step, n, e.NPC, p.Name, life)
}

// lastWords is how long an NPC that dies as a step is done stands for each box
// of what it says there, so the words are read before it falls (Live petition
// 8140: "the character dies before the dialog completes"): the client says
// nothing of a box closed. Ours.
const lastWords = 4 * time.Second

// afterWords runs f once d is over; a test has its own clock.
var afterWords = func(d time.Duration, f func()) { time.AfterFunc(d, f) }

// dieLocked is a die event of the quest's step: the NPC it names, else the
// step's target, nearest the player within HideReach dies where it stands
// (entity.World.DieNear: its death played, no loot, no credit; back on its
// respawn). Live petition 5638: Delwin Stitchfinger at the poisoned chocolates.
// The step's own target, dying as the step is done, has its last words first
// (lastWords). Must be called with q.mu held.
func (q *QuestEngine) dieLocked(p *entity.Player, qu *database.Quest, step int, e database.QuestEvent) {
	if q.gw == nil || step == 0 {
		return
	}
	name, wait := strings.TrimSpace(e.NPC), time.Duration(0)
	if st := qu.Step(step); st != nil {
		target := strings.TrimSpace(st.Target)
		if name == "" {
			name = target
		}
		if e.On == database.EventDone && strings.EqualFold(name, target) {
			for _, l := range sayLines(st.Says) {
				wait += time.Duration(len(splitSay(target+": "+l, questBoxChars))) * lastWords
			}
		}
	}
	world, x, _, z, ok := q.gw.PlayerPlace(p)
	if !ok || name == "" {
		return
	}
	die := func(gw *entity.World, quest, player string) {
		id, ok := gw.DieNear(name, world, x, z, database.HideReach)
		if !ok {
			log.Printf("Quests: %q step %d: no %q alive near %s to die", quest, step, name, player)
			return
		}
		log.Printf("Quests: %q step %d: %q (%d) dies before %s", quest, step, name, id, player)
	}
	if wait == 0 {
		die(q.gw, qu.Name, p.Name)
		return
	}
	gw, quest, player := q.gw, qu.Name, p.Name
	afterWords(wait, func() { die(gw, quest, player) })
}

// attackLocked is an attack event of the quest's step: the NPC it names, else
// the step's target, nearest the player turns on it.
func (q *QuestEngine) attackLocked(p *entity.Player, qu *database.Quest, step int, e database.QuestEvent, wait time.Duration) {
	if q.gw == nil || step == 0 {
		return
	}
	name := strings.TrimSpace(e.NPC)
	if st := qu.Step(step); name == "" && st != nil {
		name = strings.TrimSpace(st.Target)
	}
	id, why := q.gw.QuestAttackAfter(name, p, wait)
	if why != "" {
		log.Printf("Quests: %q step %d: %q does not attack %s: %s", qu.Name, step, name, p.Name, why)
		return
	}
	log.Printf("Quests: %q step %d: %q (%d) attacks %s", qu.Name, step, name, id, p.Name)
}

// clearSpawnsLocked takes away a character's spawns of the quest (step 0:
// every step's). A spawn that died is left to its corpse.
func (q *QuestEngine) clearSpawnsLocked(serverID uint32, quest, step int) {
	q.releaseHeldLocked(serverID, quest, step)
	keep := q.spawns[serverID][:0]
	for _, s := range q.spawns[serverID] {
		if s.quest == quest && (step == 0 || s.step == step) {
			q.despawn(s)
			continue
		}
		keep = append(keep, s)
	}
	if len(keep) == 0 {
		delete(q.spawns, serverID)
	} else {
		q.spawns[serverID] = keep
	}
}

// despawn takes a live spawn out of the world.
func (q *QuestEngine) despawn(s questSpawn) {
	if q.gw != nil && q.gw.NPCAlive(s.id) {
		q.gw.DespawnNPC(s.id)
	}
}

// expireSpawns takes away the spawns past their life and those of
// characters no longer in the world (once a second); one past its time is
// never taken mid-fight (timedSpawnHolds: it goes spawnFightGrace after its
// fight ends), but its character's leaving takes it at once, as before.
func (q *QuestEngine) expireSpawns() {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	for id, list := range q.spawns {
		away := q.sessionOf == nil || q.sessionOf(id) == nil
		keep := list[:0]
		var gone [][2]int // the quest and step of those whose time is up
		for _, s := range list {
			if s.id == 0 {
				keep = append(keep, s)
				continue
			}
			// its character gone, it goes (its fight was theirs); its time up
			// with them here, never mid-fight
			if away || (now.After(s.until) && !timedSpawnHolds(q.gw != nil && q.gw.NPCFighting(s.id), &s.fought, now)) {
				missed := s.retryNPC != "" && q.gw != nil && q.gw.NPCAlive(s.id)
				q.despawn(s)
				if missed {
					s.id = 0
					keep = append(keep, s)
				} else if key := [2]int{s.quest, s.step}; !away && q.gw != nil && !slices.Contains(gone, key) {
					if _, lies := q.gw.CorpseLies(s.id); !lies { // its corpse may hold what the step wants yet
						gone = append(gone, key)
					}
				}
				continue
			}
			keep = append(keep, s)
		}
		if len(keep) == 0 {
			delete(q.spawns, id)
		} else {
			q.spawns[id] = keep
		}
		for _, g := range gone {
			q.sayCallAgainLocked(id, g[0], g[1]) // questcallagain.go
		}
	}
}

// stepSpawns is what brings a kill or loot step's creatures: the spawn events
// of its start and of the step before's done (a done's spawn is the next
// step's), all of them, when one names one of the step's creatures; and the
// creatures they name. Nothing for a step no spawn brings.
func stepSpawns(qu *database.Quest, st *database.QuestStep) (evs []database.QuestEvent, names []string) {
	if !database.Hunts(st.Kind) {
		return nil, nil
	}
	for _, e := range database.EventsOn(st.Events, database.EventStart) {
		if e.Do == database.EventSpawn {
			evs = append(evs, e)
		}
	}
	var prev *database.QuestStep
	for i := range qu.Steps {
		if s := &qu.Steps[i]; s.Step < st.Step && (prev == nil || s.Step > prev.Step) {
			prev = s
		}
	}
	if prev != nil {
		for _, e := range database.EventsOn(prev.Events, database.EventDone) {
			if e.Do == database.EventSpawn {
				evs = append(evs, e)
			}
		}
	}
	for _, t := range st.Targets() {
		for _, e := range evs {
			if strings.EqualFold(e.Creature(), t) {
				names = append(names, t)
				break
			}
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	return evs, names
}

// stepNPCCopies is a hunt step's start spawns of the step before's own NPC
// turned hostile when they are not the step's target (Heirloom petitions
// 4104/4105: Gnadriin's step 8 loots Gnadriin, who comes of the four weary
// adventurers it spawns by a GM trigger; the adventurer talked to at step 7
// stands by the campfire): what respawnLost makes again by that NPC, its
// names the spawns'. Nothing else reads them as the step's: a kill of one is
// no wave of the step's (nextWaveLocked).
func stepNPCCopies(qu *database.Quest, st *database.QuestStep) (evs []database.QuestEvent, names []string) {
	if !database.Hunts(st.Kind) {
		return nil, nil
	}
	var prev *database.QuestStep
	for i := range qu.Steps {
		if s := &qu.Steps[i]; s.Step < st.Step && (prev == nil || s.Step > prev.Step) {
			prev = s
		}
	}
	if prev == nil || !database.AtNPC(prev.Kind) || strings.TrimSpace(prev.Target) == "" {
		return nil, nil
	}
	for _, e := range database.EventsOn(st.Events, database.EventStart) {
		if e.Do == database.EventSpawn && e.Hostile && strings.EqualFold(strings.TrimSpace(e.NPC), strings.TrimSpace(prev.Target)) {
			evs = append(evs, e)
			if len(names) == 0 {
				names = append(names, strings.TrimSpace(e.NPC))
			}
		}
	}
	return evs, names
}

// atNPCSpawns is stepSpawns for a talk, show or give step at an NPC its own
// spawns bring (Heirloom petition 3049, the second isle of rain: "Sterie
// Glitterlight ... will not spawn unless someone logs the quest"; quest 101302's
// step 1 spawns her, walking her round by the maze's far side, and is done by
// talking to her): the spawn events of its start and of the step before's done
// that name its target, and the target. respawnLost makes them again only when
// the target stands out of the world (the player within questRespawnReach of the
// original), as a hunt step's: before, a talk step's spawn lost (its life up, the
// player away, a keep restart) left the step undoable but by giving the quest up.
func atNPCSpawns(qu *database.Quest, st *database.QuestStep) (evs []database.QuestEvent, names []string) {
	if st == nil || !database.AtNPC(st.Kind) {
		return nil, nil
	}
	target := strings.TrimSpace(st.Target)
	if target == "" {
		return nil, nil
	}
	of := func(list []database.QuestEvent) {
		for _, e := range list {
			if e.Do == database.EventSpawn && strings.EqualFold(strings.TrimSpace(e.NPC), target) {
				evs = append(evs, e)
			}
		}
	}
	of(database.EventsOn(st.Events, database.EventStart))
	var prev *database.QuestStep
	for i := range qu.Steps {
		if s := &qu.Steps[i]; s.Step < st.Step && (prev == nil || s.Step > prev.Step) {
			prev = s
		}
	}
	if prev != nil {
		of(database.EventsOn(prev.Events, database.EventDone))
	}
	if len(evs) == 0 {
		return nil, nil
	}
	return evs, []string{target}
}

// spawnStandsLocked reports a spawn of the character's step still in the
// world, alive or its corpse lying. Must be called with q.mu held.
func (q *QuestEngine) spawnStandsLocked(serverID uint32, quest, step int) bool {
	for _, s := range q.spawns[serverID] {
		if s.quest != quest || s.step != step {
			continue
		}
		if q.gw.NPCAlive(s.id) {
			return true
		}
		if _, lies := q.gw.CorpseLies(s.id); lies {
			return true
		}
	}
	return false
}

// standingSpawns is each [quest, step] of the character's whose spawns stand
// (spawnStandsLocked), for a keep restart to carry (keep.go).
func (q *QuestEngine) standingSpawns(serverID uint32) [][2]int {
	q.mu.Lock()
	defer q.mu.Unlock()
	seen := map[[2]int]bool{}
	var out [][2]int
	for _, s := range q.spawns[serverID] {
		k := [2]int{s.quest, s.step}
		if !seen[k] && q.spawnStandsLocked(serverID, s.quest, s.step) {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// oweSpawns marks the steps whose spawns a keep restart took from the character
// (keep.go's QuestSpawns): respawnLost makes them again at its next turn if the
// character is still on that step.
func (q *QuestEngine) oweSpawns(serverID uint32, steps [][2]int) {
	if len(steps) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.owed == nil {
		q.owed = map[uint32]map[[2]int]bool{}
	}
	m := map[[2]int]bool{}
	for _, k := range steps {
		m[k] = true
	}
	q.owed[serverID] = m
}

// respawnLost makes a kill or loot step's spawns again for a player who lost
// them (once a second): when the creature a spawn of the step brings stands
// out of the world (entity/spawnonly.go: there is no other to kill), none of
// the step's spawns for the player is alive or lies dead any more (their life
// up, the player away and back, a corpse gone unlooted), and the player, alive
// in the world, comes within questRespawnReach of where that creature stands
// (the quest marks lead there), or for a kill or loot step within
// questPlacedReach of the spot a spawn places it (byPlacedSpot) or in the place
// whose reaching raised it (byReachedPlace), the step's
// spawns are made before the player as the step first made them. Until then a
// lost spawn of such a step left it undoable.
func (q *QuestEngine) respawnLost() {
	if q.sessionOf == nil || q.playerOf == nil || q.gw == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, c := range q.chars {
		var p *entity.Player
		owed := q.owed[id]
		if owed != nil {
			// owed spawns wait for the player in the world; the rest of the
			// owed (a step since moved on) is dropped with them
			sess := q.sessionOf(id)
			if sess == nil || !sess.CharacterInWorld() {
				continue
			}
			if p = q.playerOf(sess); p == nil {
				continue
			}
			delete(q.owed, id)
		}
		for _, cq := range c.active() {
			qu := q.cat.byID[cq.QuestID]
			if qu == nil {
				continue
			}
			st := qu.Step(cq.Step)
			if st == nil {
				continue
			}
			evs, names := stepSpawns(qu, st)
			atNPC := false
			if len(evs) == 0 {
				evs, names = atNPCSpawns(qu, st)
				atNPC = len(evs) > 0
			}
			if len(evs) == 0 {
				evs, names = stepNPCCopies(qu, st)
			}
			spot, held := q.away[id][[2]int{qu.ID, st.Step}]
			standing := q.spawnStandsLocked(id, qu.ID, st.Step)
			if len(evs) == 0 || standing && !held {
				continue
			}
			if p == nil {
				sess := q.sessionOf(id)
				if sess == nil {
					break
				}
				if p = q.playerOf(sess); p == nil {
					break
				}
			}
			if groupSpawns(evs) && q.mateSpawnStandsLocked(p, c, qu.ID, st.Step, eventNPCs(evs)...) != "" {
				continue // its group's stand: the group fights those
			}
			owner, index, retry := q.spawnRetryLocked(p, c.serverID, qu.ID, st.Step, evs)
			if retry && !q.spawnRetryReadyLocked(owner, index) {
				continue
			}
			world, x, y, z, ok := q.gw.PlayerPlace(p)
			if !ok {
				continue
			}
			afterRestart := owed[[2]int{qu.ID, st.Step}]
			// held spawns come once it is back, alive, and none of the step's
			// lives (the last wave's corpses may lie yet)
			back := held && spot.near(world, x, z) && !p.IsDead() && !q.spawnAliveLocked(id, qu.ID, st.Step)
			if !back && standing {
				continue
			}
			if back {
				log.Printf("Quests: %q step %d: %s is back at the fight: %s come", qu.Name, st.Step, p.Name, strings.Join(names, ", "))
			} else if afterRestart && !held {
				log.Printf("Quests: %q step %d: %s's spawns (%s) made again after a keep restart", qu.Name, st.Step, p.Name, strings.Join(names, ", "))
			} else if !q.gw.SpawnOnlyNear(world, x, z, questRespawnReach, names) &&
				(atNPC || !q.byStepNPC(qu, st, evs, names, world, x, z) && !q.byPlacedSpot(evs, names, world, x, z) &&
					!q.byReachedPlace(qu, st, evs, names, world, x, y, z)) {
				continue
			} else {
				log.Printf("Quests: %q step %d: %s came back for %s", qu.Name, st.Step, p.Name, strings.Join(names, ", "))
			}
			if held {
				q.releaseHeldLocked(id, qu.ID, st.Step)
			}
			left := waveUnbounded
			if st.Kind == database.StepKill {
				if left = max(st.Count, 1) - cq.Count; left <= 0 {
					continue // no kill wanted: no hunt wave (entry 1290)
				}
			}
			from := len(q.spawns[id])
			wait := questSpawnWait
			if afterRestart {
				wait = questRestartWait
			}
			q.spawnWaveLocked(p, c, qu, st.Step, evs, names, left, afterRestart, wait)
			if afterRestart {
				q.restorePortsLocked(id, qu.ID, st.Step, from) // as the restart found them (questrune.go)
			}
			q.finishSpawnRetryLocked(owner, index, retry, c.serverID, from)
		}
		if owed != nil {
			delete(q.owedPorts, id) // the rest dropped with the owed spawns
		}
	}
}

// waveUnbounded is a wave's budget where the step counts no kills (a loot step's items are not creatures).
const waveUnbounded = int(^uint(0) >> 1)

// waveCounts is how many creatures each of a hunt step's spawn events (stepSpawns' evs, in order) makes in a wave
// when left kills of the step's targets (names) are still wanted (board entry 1290): the target events share
// that budget in their order, each its Count (unset: 1) cut to what is left, and none once it is spent; an event of
// a creature the step does not count (a companion, an add) keeps its own Count and comes only with a wave that
// brings at least one target. Before, the cap counted events, not creatures: one left and a target event of
// Count 3 made 3, and the lost-spawn recovery made every count again.
func waveCounts(evs []database.QuestEvent, names []string, left int) []int {
	out := make([]int, len(evs))
	if left <= 0 {
		return out
	}
	isTarget := func(e database.QuestEvent) bool {
		for _, n := range names {
			if strings.EqualFold(e.Creature(), n) {
				return true
			}
		}
		return false
	}
	targets := 0
	for i, e := range evs {
		if !isTarget(e) {
			continue
		}
		n := min(max(e.Count, 1), left)
		out[i] = n
		left -= n
		targets += n
	}
	if targets == 0 {
		return make([]int, len(evs))
	}
	for i, e := range evs {
		if !isTarget(e) {
			out[i] = max(e.Count, 1)
		}
	}
	return out
}

// spawnWaveLocked makes a hunt step's spawns (stepSpawns' evs and names) as waveCounts allows with left kills
// still wanted, the hostile ones standing for wait first. Must be called with q.mu held.
func (q *QuestEngine) spawnWaveLocked(p *entity.Player, c *questChar, qu *database.Quest, step int, evs []database.QuestEvent, names []string, left int, afterRestart bool, wait time.Duration) {
	counts := waveCounts(evs, names, left)
	slots := spawnSlots(evs, func(i int) int { return max(counts[i], 0) })
	for i, n := range counts {
		if n <= 0 {
			continue
		}
		e := evs[i]
		e.Count = n
		slots[i].wait = wait
		q.spawnLocked(p, c, qu, step, e, afterRestart, slots[i])
	}
}

// byStepNPC reports the player within questRespawnReach of the NPC of the
// step before a kill step (a talk, show or give at it) when every creature the
// step's spawns bring stands out of the world: where those spawns first came
// (petition 1539: Pages of Pardon's bloodletters come at the High Shaman, the
// spawn-only one standing 380 off in another of Guk's halls), so they come
// again there too.
func (q *QuestEngine) byStepNPC(qu *database.Quest, st *database.QuestStep, evs []database.QuestEvent, names []string, world uint8, x, z float32) bool {
	var prev *database.QuestStep
	for i := range qu.Steps {
		if s := &qu.Steps[i]; s.Step < st.Step && (prev == nil || s.Step > prev.Step) {
			prev = s
		}
	}
	if prev == nil || !database.AtNPC(prev.Kind) || strings.TrimSpace(prev.Target) == "" {
		return false
	}
	for _, n := range names {
		// the step before's own NPC turned hostile counts as out of the
		// world: its friendly original is no creature to kill (Heirloom
		// petition 4104: Gnadriin's weary adventurer talked to at step 7,
		// four of him hostile at step 8; a death lost them for good)
		// so does one the quest picks by its npcs row ("#n"): others of its name
		// stand in the world, but the one that comes is the quest's own
		// (Heirloom petition 4743: "#168608" of the five Bloodletters)
		if byRow(evs, n) {
			continue
		}
		if !q.gw.SpawnOnlyNamed(n) && !strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(prev.Target)) {
			return false
		}
	}
	_, _, _, _, _, ok := q.gw.SpawnOfNPCNear(prev.Target, world, x, z, questRespawnReach)
	return ok
}

// byPlacedSpot reports the player within questPlacedReach of a spot a spawn of
// the step is placed at, every creature its spawns bring standing out of the
// world: where it first rose, which may be far from the spawn-only creature it
// is made from. Clockwork Invasion's Klockizar Riddik stands 633 from his hill,
// so once one of a group had looted him nothing brought him back for the rest
// (board entry 3700).
func (q *QuestEngine) byPlacedSpot(evs []database.QuestEvent, names []string, world uint8, x, z float32) bool {
	for _, n := range names {
		if !byRow(evs, n) && !q.gw.SpawnOnlyNamed(n) {
			return false
		}
	}
	for _, e := range evs {
		if (e.X == 0 && e.Z == 0) || e.World != int(world) {
			continue
		}
		if dx, dz := x-e.X, z-e.Z; dx*dx+dz*dz <= questPlacedReach*questPlacedReach {
			return true
		}
	}
	return false
}

// byReachedPlace reports the player in the place of the reach step before a kill
// or loot step whose creatures rise before the player as it is reached (that
// step's done, or this one's start), none of their kind standing there to be
// hunted: where they first rose, anywhere in that place. The place may be far
// wider than questRespawnReach, and the spawn-only original may stand anywhere:
// once they were gone (killed by a passer-by, their life up, the player dead and
// back), walking the same place again brought none (Slagbreath petition 7417).
//
// Of their kind there: one that stands in the world within the place and on the
// player's floor (questFloorReach). One elsewhere counted too at first, so
// Tarlin's three thugs, who come at the foot of his floating tower, never came
// again for the player they killed: a guard of that name stands up in the tower,
// 53 over the ground (Slagbreath petition 7456).
func (q *QuestEngine) byReachedPlace(qu *database.Quest, st *database.QuestStep, evs []database.QuestEvent, names []string, world uint8, x, y, z float32) bool {
	var prev *database.QuestStep
	for i := range qu.Steps {
		if s := &qu.Steps[i]; s.Step < st.Step && (prev == nil || s.Step > prev.Step) {
			prev = s
		}
	}
	if prev == nil || prev.Kind != database.StepReach {
		return false
	}
	at := prev.ReachedAt(int(world), x, y, z)
	if at == nil {
		return false
	}
	raised := false // before the player: one placed comes again by its own spot
	for _, e := range evs {
		raised = raised || e.X == 0 && e.Z == 0
	}
	if !raised {
		return false
	}
	for _, n := range names {
		if !byRow(evs, n) && q.gw.KindStandsNear(n, world, at.X, y, at.Z, at.Radius, questFloorReach) {
			return false
		}
	}
	return true
}

// byRow reports a spawn of the creature named name that picks its npcs row.
func byRow(evs []database.QuestEvent, name string) bool {
	for _, e := range evs {
		if e.RowName != "" && strings.EqualFold(e.Creature(), strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

// nextWaveLocked is a kill on a kill step whose spawns are its creatures
// (stepSpawns), the step still short of its count: when the creature killed was
// one of the character's spawns of the step and none of them is left alive, the
// step's spawns come again before the player, as the step first made them, no
// more of its target creatures than the kills still wanted (waveCounts) (petition 1539: "2 bloodletters
// spawn, killed them and no more spawn": Pages of Pardon's six bloodletters, the
// guide's waves, came two and never again). Must be called with q.mu held.
func (q *QuestEngine) nextWaveLocked(p *entity.Player, c *questChar, qu *database.Quest, st *database.QuestStep, killed entity.EntityID, left int) {
	if q.gw == nil || p == nil || left <= 0 {
		return
	}
	evs, names := stepSpawns(qu, st)
	if len(evs) == 0 {
		return
	}
	mine := false
	for _, s := range q.spawns[c.serverID] {
		if s.quest != qu.ID || s.step != st.Step {
			continue
		}
		if s.id == killed {
			mine = true
		} else if q.gw.NPCAlive(s.id) {
			return // the wave is not over
		}
	}
	if !mine {
		return
	}
	log.Printf("Quests: %q step %d: the next wave for %s (%d kills to go)", qu.Name, st.Step, p.Name, left)
	// creatures, not events, held to the kills left (entry 1290); at once, in the fight's own time
	q.spawnWaveLocked(p, c, qu, st.Step, evs, names, left, false, 0)
}

// teleportLocked warps the player as a travel NPC does. One whose game cannot
// load the world is told so by the quest's giver (a PS2 at a trip into a
// server's world: Blackvein Deep's ways down, from the camp and the quarry),
// rather than left standing with the trip done and nothing said.
func (q *QuestEngine) teleportLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, e database.QuestEvent) {
	if strings.EqualFold(strings.TrimSpace(e.To), database.TeleportMainland) {
		at := &database.CharacterRecord{Race: p.Race, TClass: p.Class, HumType: p.HumType}
		if q.places == nil || !q.places.MainlandPlace(at) {
			log.Printf("Quests: %q: %s (race %d, class %d) has no spot on the disc's worlds", qu.Name, p.Name, p.Race, p.Class)
			return
		}
		e.World, e.X, e.Y, e.Z = at.World, at.X, at.Y, at.Z
	} else if e.X == 0 && e.Z == 0 {
		// no place at all (a to this server does not know, a row cut short):
		// the world's corner is no place to stand, nor to bind
		log.Printf("Quests: %q: a teleport to 0, 0 (to %q) refused", qu.Name, e.To)
		return
	}
	if q.gw == nil || e.World < 0 || e.World > 255 {
		return
	}
	world := byte(e.World)
	// a group's (Group): the mates standing with the player before it goes are taken too
	var party []*entity.Player
	if e.Group {
		party = q.teleportPartyLocked(p)
	}
	if !CanLoadWorld(sess, world) {
		log.Printf("Quests: %q: %s's client cannot load world %d", qu.Name, p.Name, world)
		q.tellLocked(c, sess, qu.Giver, TeleportClosed(world))
		return
	}
	if _, err := ValidateTeleport(e.X, e.Y, e.Z, world); err != nil {
		log.Printf("Quests: %q: teleport refused: %v", qu.Name, err)
		return
	}
	facing, counter, changed, ok := q.gw.BeginWarp(p.ServerID, world)
	if !ok {
		return
	}
	if e.Facing != 0 {
		facing = e.Facing // its landing's heading (a waysender's trip's: iodRaft)
	}
	// beside whoever stands there, never on their head (entity/openspot.go); a
	// bind point is the place itself
	x, y, z := q.gw.OpenLanding(p.ServerID, world, e.X, e.Y, e.Z)
	sendTeleportWarp(sess, world, x, y, z, facing, counter)
	beginWorldLoad(sess, changed)
	q.gw.UpdatePosition(p.ServerID, x, y, z, facing)
	log.Printf("Quests: %q teleported %s to (%.1f, %.1f, %.1f) world=%d", qu.Name, p.Name, x, y, z, world)
	for _, m := range party {
		q.teleportMateLocked(m, qu, world, e.X, e.Y, e.Z, e.Facing)
	}
	if e.Bind {
		by := e.NPC
		if by == "" {
			by = qu.Giver
		}
		b := entity.Bind{Set: true, World: world, X: e.X, Y: e.Y, Z: e.Z, Facing: facing, By: by}
		q.gw.SetBind(p.ServerID, b)
		if q.binds != nil {
			if err := q.binds.SaveBind(p.CharServerID, rowOfBind(b)); err != nil {
				log.Printf("Quests: %q: saving %s's bind point: %v", qu.Name, p.Name, err)
			}
		}
		log.Printf("Quests: %q bound %s there (by %s)", qu.Name, p.Name, by)
	}
}

// How near the player a group mate stands to go with its group's teleport, and
// how far above or below (the floating tower's top is not its foot).
const (
	teleportPartyReach  = 40
	teleportPartyHeight = 25
)

// teleportPartyLocked is the group mates standing with p, in its world, alive and
// not loading: those a group's teleport takes along (QuestEvent.Group).
func (q *QuestEngine) teleportPartyLocked(p *entity.Player) []*entity.Player {
	if q.gw == nil {
		return nil
	}
	world, x, y, z, ok := q.gw.PlayerPlace(p)
	if !ok {
		return nil
	}
	members := q.gw.GroupMembers
	if q.mates != nil {
		members = q.mates
	}
	var out []*entity.Player
	for _, m := range members(p) {
		if m == nil || m == p || m.CharServerID == p.CharServerID {
			continue
		}
		mw, mx, my, mz, ok := q.gw.PlayerPlace(m)
		if !ok || mw != world {
			continue
		}
		dx, dz, dy := mx-x, mz-z, my-y
		if dx*dx+dz*dz > teleportPartyReach*teleportPartyReach || dy > teleportPartyHeight || dy < -teleportPartyHeight {
			continue
		}
		out = append(out, m)
	}
	return out
}

// teleportMateLocked takes group mate m along to (x, y, z) in world: the warp
// alone, no bind and no word from the quest's giver.
func (q *QuestEngine) teleportMateLocked(m *entity.Player, qu *database.Quest, world byte, x, y, z, facing float32) {
	if q.sessionOf == nil {
		return
	}
	sess := q.sessionOf(m.CharServerID)
	if sess == nil || !CanLoadWorld(sess, world) {
		return
	}
	own, counter, changed, ok := q.gw.BeginWarp(m.ServerID, world)
	if !ok {
		return
	}
	if facing != 0 {
		own = facing
	}
	lx, ly, lz := q.gw.OpenLanding(m.ServerID, world, x, y, z)
	sendTeleportWarp(sess, world, lx, ly, lz, own, counter)
	beginWorldLoad(sess, changed)
	q.gw.UpdatePosition(m.ServerID, lx, ly, lz, own)
	log.Printf("Quests: %q took %s along with the group to (%.1f, %.1f, %.1f) world=%d", qu.Name, m.Name, lx, ly, lz, world)
}

// stepStartedLocked is a step become the step to do: its start events.
func (q *QuestEngine) stepStartedLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, cq *database.CharQuest, st *database.QuestStep) {
	q.stepEventsLocked(sess, p, c, qu, st, database.EventStart, st.Step)
	q.lootStepHeldLocked(sess, p, c, qu, cq, st) // a loot step's items held already (questpreloot.go)
}

// lootKillLocked is a kill on a loot step for a player on it: the item lies on the corpse for
// whoever loots it (questpreloot.go's corpseDropsLocked: dropped), and the step counts it as it
// is taken (Looted). A drop no player of the kill on its step could ever take is counted for the
// first of them at once, and goes on no corpse: its record of the item is a full stack, and CLIENT's
// VIItemList::AddItem (0x00BBD130) puts a stackable item on the FIRST record of it and keeps
// nothing past its stack, opening no second record (0x003B and a corpse's 0x0019/0x001A
// alike), so a player who held a full stack from before the step (a quest given up and taken
// again: a GM's quest walk of 2026-10-30, "Wands and Branches" and its two wands) could never
// take one and never finish. What it holds is the step's item.
func (q *QuestEngine) lootKillLocked(k entity.KillCredit, kp entity.KillPlayer, c *questChar, qu *database.Quest, cq *database.CharQuest, st *database.QuestStep, dropped map[int]*questDrop) {
	pid, need, ok := st.LootItem()
	d := dropped[pid]
	if !ok || d == nil || d.takable || cq.Count >= need || kp.Session == nil || q.playerOf == nil {
		return
	}
	pat, err := q.items.GetItemPattern(pid)
	if err != nil || pat == nil || !fullStack(sessionInvList(kp.Session), pat) {
		return
	}
	if p := q.playerOf(kp.Session); p != nil {
		SendClientMessage(kp.Session, fmt.Sprintf("You can carry no more %s: this one counts.", pat.ItemName))
		log.Printf("Quests: %q dropped %q, and %s's stack of it is full: counted (step %d of %q)",
			k.NPCName, pat.ItemName, kp.Name, st.Step, qu.Name)
		delete(dropped, pid) // counted: it goes on no corpse
		q.countLootLocked(kp.Session, p, c, qu, cq, st, 1)
	}
}

// fullStack is whether a list's record of a stackable item is full: CLIENT
// keeps no more of it (VIItemList::AddItem joins the first record of an item
// and opens none past it). False for an item that does not stack, or none held.
func fullStack(l *invList, pat *database.ItemPatternRecord) bool {
	if l == nil || pat == nil || pat.MaxStack < 2 {
		return false
	}
	i := l.stackOnto(pat.PatternID, pat.MaxStack)
	if i < 0 {
		return false
	}
	r, ok := l.at(i)
	return ok && r.qty >= pat.MaxStack
}

// Looted is n of an item a player took off a corpse: counted on a loot step
// of that item, which is done at its count, else the count is said.
func (q *QuestEngine) Looted(sess *session.Session, p *entity.Player, pattern, n int) {
	if q == nil || p == nil || n < 1 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil {
			continue
		}
		st := qu.Step(cq.Step)
		if pattern == stuffing && turkeyKill(qu, st) { // the Turkey King's kill step (thanksgiving.go)
			q.stuffingLootedLocked(sess, p, c, qu, cq, st)
			continue
		}
		if st == nil || st.Kind != database.StepLoot {
			continue
		}
		pid, _, ok := st.LootItem()
		if !ok || (pid != pattern && (st.ExactBase || !ascendedFor(pattern, pid))) { // its Ascended record counts for it, but on an exactbase step (questascended.go)
			continue
		}
		q.countLootLocked(sess, p, c, qu, cq, st, n)
	}
}

// Received is items a player took in other than off a corpse (a trade): each
// loot step under way counts what the pack now holds of its item, as a step
// become the step to do counts it (lootStepHeldLocked), and is done when they
// are enough. Live petition 5248: a snake fang handed over in a
// trade left the step where it was, and the player had to hunt their own.
func (q *QuestEngine) Received(sess *session.Session, p *entity.Player) {
	if q == nil || sess == nil || p == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil {
			continue
		}
		if st := qu.Step(cq.Step); st != nil && st.Kind == database.StepLoot {
			q.lootStepHeldLocked(sess, p, c, qu, cq, st)
		}
	}
}

// countLootLocked counts n of a loot step's item taken: the step done at its
// count (once the pack has room for what doing it gives), else the count said.
func (q *QuestEngine) countLootLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, cq *database.CharQuest, st *database.QuestStep, n int) {
	pid, need, _ := st.LootItem()
	cq.Count += n
	if cq.Count < need {
		q.saveLocked(cq)
		if sess != nil {
			name := fmt.Sprintf("item %d", pid)
			if pat, err := q.items.GetItemPattern(pid); err == nil && pat != nil {
				name = pat.ItemName
			}
			SendClientMessage(sess, fmt.Sprintf("%s: %d of %d.", name, cq.Count, need))
		}
		return
	}
	if q.waitsForRoomLocked(sess, p, c, qu, cq, st) {
		return
	}
	q.completeStepLocked(sess, p, c, qu, cq, st, nil, nil)
}

// AtWindow is a merchant's, banker's or blacksmith's window asked for: CLIENT
// never talks to such an NPC (InteractWithTarget asks for its window
// instead), so a talk, show or give step to do at it is done here, first, when
// it can be done now (a show or give step's items and tunar held); else the
// window opens as ever. A quest it gives is offered first too, as a talk offers
// one (the user's "have shop NPCs offer the quest first"): declined or left
// unanswered, the next request opens the window, and the offer comes again
// later (shopOffer: it was once a session, and a box closed by mistake kept the
// quest from the player until a new login, Live petition 8086). Its "not yet"
// for a quest the player is too low for is said once a session
// (quests_notyet.go). A new login (LoggedIn) and the quest given up forget the
// offer, so it is made again (it was remembered for the server's whole run: a
// GM's quest walk of 2026-10-30, Spellsmith Ulla's "The Orb of Parathior"
// offered once and never again until a restart). It reports whether the quests
// answered (the window is not opened then).
func (q *QuestEngine) AtWindow(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if q == nil || p == nil || npc == nil || npc.Dead {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	if q.atWindowLocked(sess, p, c, npc) {
		return true
	}
	for _, qu := range q.cat.givers[foldName(npc.Name)] {
		if o := c.windowOffered[qu.ID]; o != nil {
			o.opened = true
		}
	}
	return false
}

// shopOffer is a quest's offer at a shop NPC's window this session: when it was
// last made or refused, how often each, and whether the window has opened since.
type shopOffer struct {
	at         time.Time
	made, noes int
	opened     bool
}

const (
	// shopOfferAgain is how long after an offer the window makes it again,
	// once it has opened in between, and twice as long after each one more:
	// who sells there all day and closes it is asked ever less
	shopOfferAgain   = time.Minute
	shopOfferDoubles = 5
	// shopRefusedAgain is how long after the first refusal at the least; the
	// second holds for the session
	shopRefusedAgain = 5 * time.Minute
)

// rests reports that the window does not make the offer at now.
func (o *shopOffer) rests(now time.Time) bool {
	wait := shopOfferAgain << min(max(o.made-1, 0), shopOfferDoubles)
	if o.noes > 0 {
		wait = max(wait, shopRefusedAgain)
	}
	return o.noes > 1 || !o.opened || now.Sub(o.at) < wait
}

// offersResting is the quests no shop's window offers the character at now.
func (c *questChar) offersResting(now time.Time) map[int]bool {
	out := make(map[int]bool, len(c.windowOffered))
	for id, o := range c.windowOffered {
		if o.rests(now) {
			out[id] = true
		}
	}
	return out
}

// atWindowLocked is AtWindow with the lock held.
func (q *QuestEngine) atWindowLocked(sess *session.Session, p *entity.Player, c *questChar, npc *entity.NPC) bool {
	look := q.lookAt(sess)
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil {
			continue
		}
		// its step, or any of its group's not yet done (questanyorder.go): a
		// merchant of a group done in any order answered its step at its
		// window too, not only when it was the group's first (petitions 2262,
		// 2275: Bowyer Koll opened his shop after Tailor Bariston's visit)
		for _, st := range openSteps(qu, cq) {
			if !database.AtNPC(st.Kind) || !stepNPC(st, npc.Name, npc.ServerID) {
				continue
			}
			if (st.Kind == database.StepGive || st.Kind == database.StepShow) && q.lackingLocked(p, st) != "" {
				continue
			}
			// a giver the player's standing keeps from its steps: as items that
			// lack, the window opens as ever
			if giverWontDeal(look, qu, st) != "" {
				continue
			}
			c.box = nil
			q.atNPCLocked(sess, p, c, qu, cq, st, false, -1)
			log.Printf("Quests: %s's window answered for %q step %d", npc.Name, qu.Name, st.Step)
			return true
		}
	}
	now := time.Now()
	if qu := q.nextOfferLocked(look, p, c, npc.Name, c.offersResting(now)); qu != nil {
		if c.windowOffered == nil {
			c.windowOffered = make(map[int]*shopOffer)
		}
		o := c.windowOffered[qu.ID]
		if o == nil {
			o = &shopOffer{}
			c.windowOffered[qu.ID] = o
		}
		o.at, o.made, o.opened = now, o.made+1, false
		c.box = nil
		q.offerLocked(sess, p, c, qu)
		log.Printf("Quests: %s's window offered %q first", npc.Name, qu.Name)
		return true
	}
	// a quest it gives that waits on the player's level alone: its city's
	// "not yet" first, once a session a quest (quests_notyet.go)
	if qu := q.notYetLocked(look, p, c, npc); qu != nil && !c.windowNotYet[qu.ID] {
		if c.windowNotYet == nil {
			c.windowNotYet = make(map[int]bool)
		}
		c.windowNotYet[qu.ID] = true
		c.box = nil
		q.sayNotYetLocked(sess, p, c, npc, qu)
		return true
	}
	return q.windowShortLocked(sess, p, c, look, npc)
}

// windowShortLocked says, once a session a step, the reminder of a give or show
// step at npc's window that is short of tunar and nothing else, in place of the
// window: an NPC whose window sells nothing said nothing at all (a warrior short
// of Thuldreksh's 600 tunar, petition 7223). The next request opens the window;
// a step short of items opens it as ever.
func (q *QuestEngine) windowShortLocked(sess *session.Session, p *entity.Player, c *questChar, look *factionLook, npc *entity.NPC) bool {
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil {
			continue
		}
		for _, st := range openSteps(qu, cq) {
			key := [2]int{qu.ID, st.Step}
			if st.Kind != database.StepGive && st.Kind != database.StepShow || st.Tunar <= 0 || p.Tunar >= st.Tunar ||
				!stepNPC(st, npc.Name, npc.ServerID) || c.windowShort[key] || giverWontDeal(look, qu, st) != "" {
				continue
			}
			if len(q.planHandInLocked(p, st).lackIDs) > 0 {
				continue // short of items too
			}
			if c.windowShort == nil {
				c.windowShort = make(map[[2]int]bool)
			}
			c.windowShort[key] = true
			c.box = nil
			q.atNPCLocked(sess, p, c, qu, cq, st, false, -1)
			log.Printf("Quests: %s's window said %q step %d is short of tunar", npc.Name, qu.Name, st.Step)
			return true
		}
	}
	return false
}

// forgetOffer forgets that a shop's window offered the quest (and said "not
// yet" for it) this session: offered again at the next request.
func (c *questChar) forgetOffer(questID int) {
	delete(c.windowOffered, questID)
	delete(c.windowNotYet, questID)
	for key := range c.windowShort {
		if key[0] == questID {
			delete(c.windowShort, key)
		}
	}
}

// LoggedIn starts a character's session: what the shops' windows offered
// (and said "not yet" for) in its last one is forgotten. The MemoryDump of a
// login calls it (SendMemoryDump), not a respawn's.
func (q *QuestEngine) LoggedIn(serverID uint32) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if c := q.chars[serverID]; c != nil {
		// the pointers it deleted stay deleted (Heirloom petition 3467)
		c.windowShort = nil
		c.windowOffered, c.windowNotYet, c.declined = nil, nil, nil
		c.atPlace, c.placeBox, c.placeQuest = nil, 0, 0 // a login at a quest's place is a coming in (questplaceoffer.go)
		c.nearAt = nil                                  // so is one at a step's near place (questnear.go)
	} else if q.store != nil {
		// read at once, so the World learns its walls in its first second
		// (questwalls.go)
		q.charLocked(serverID)
	}
}

// questsAtWindow is AtWindow on the running engine, the client's pending
// request cleared first (0x00D7) so its boxes show: true when the quests
// answered and the window is not to open.
func questsAtWindow(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	q := Quests()
	if q == nil || !q.AtWindow(sess, p, npc) {
		return false
	}
	refuse(sess)
	return true
}

// castLocked is a cast event: the spell of the id landed on the player as a gift
// (entity.World.LandOnSelf, as a board's or Bruce Buffer's): its record and its
// effects row read at each cast, nothing landed (and said in the log) when
// either is missing or the player is dead.
func (q *QuestEngine) castLocked(sess *session.Session, p *entity.Player, qu *database.Quest, step, spellID int) {
	if q.spells == nil || q.gw == nil {
		return
	}
	sp, err := q.spells.SpellPattern(spellID)
	if err != nil || sp == nil {
		log.Printf("Quests: %q step %d: cast %d: no spell record (%v)", qu.Name, step, spellID, err)
		return
	}
	row, found, err := q.spells.SpellEffectRow(spellID)
	if err != nil || !found || strings.TrimSpace(row.Effects) == "" {
		log.Printf("Quests: %q step %d: cast %d (%s): no effects (%v)", qu.Name, step, spellID, sp.SpellName, err)
		return
	}
	if !q.gw.LandOnSelf(sess, entity.SpellOfRow(sp, 0, row.Line, row.Effects, row.FX), time.Now()) {
		log.Printf("Quests: %q step %d: cast %q on %s: nothing landed (dead or gone)", qu.Name, step, sp.SpellName, p.Name)
		return
	}
	log.Printf("Quests: %q step %d cast %q on %s", qu.Name, step, sp.SpellName, p.Name)
}
