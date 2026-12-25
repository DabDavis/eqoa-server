package handlers

import (
	"log"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A step's runes (database.EventBind; entity/port.go): Graal the Leviathan's
// Rune of Earth and Rune of Tide, as the live game's players used them. The
// guides: the quester who raised him "inch[es] up to the mob just out of aggro
// range" before anyone pulls him, and a line in white says he is held; anyone
// else's rune, or one used once the fight is on, is taken at the fight's start
// and he is not rooted.
//
// Once a second (checkRunes) every player on a step with bind events is looked
// at against its group's spawns of each event's NPC: its own spawn of the step
// (it raised it) and a group mate's group spawn of that NPC (a raid's too: one
// set for the group, questevents.go). Coming within the first such event's
// radius (database.BindReach unless it names one) of one alive and not bound,
// the player holding one of the step's bind events' items (the first event in
// order whose item it holds) uses one: by its raiser, with nobody fighting it,
// it is bound on the event's side (World.BindNPC: put there first when it
// stands on the other, rooted, no port for the rest of its life) and the line
// is said to the player and its group mates; else the item is taken for
// nothing, and the player told. Once each coming within: it steps out and in
// again to use another. A spawn bound already takes nothing. Never two copies
// of one item: one comes off the stack (0x003C), as a give step's hand-in.

// runeSpawn is a group's spawn of a bind event's NPC near a player on the step.
type runeSpawn struct {
	id     entity.EntityID
	raised bool // the player's own (it raised it)
}

// checkRunes is the bind events of the steps under way (the file's doc), once
// a second.
func (q *QuestEngine) checkRunes() {
	if q.sessionOf == nil || q.playerOf == nil || q.gw == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, c := range q.chars {
		var cur map[entity.EntityID]bool
		if sess := q.sessionOf(id); sess != nil {
			if p := q.playerOf(sess); p != nil {
				cur = q.runesLocked(sess, p, c, q.runeIn[id])
			}
		}
		if len(cur) == 0 {
			delete(q.runeIn, id)
			continue
		}
		if q.runeIn == nil {
			q.runeIn = map[uint32]map[entity.EntityID]bool{}
		}
		q.runeIn[id] = cur
	}
	for id := range q.runeIn {
		if q.chars[id] == nil {
			delete(q.runeIn, id)
		}
	}
}

// runesLocked is checkRunes for one player: the spawns it stands within reach of
// now, each used on as it comes within (was: those it stood within at the last
// look). Must be called with q.mu held.
func (q *QuestEngine) runesLocked(sess *session.Session, p *entity.Player, c *questChar, was map[entity.EntityID]bool) map[entity.EntityID]bool {
	var cur map[entity.EntityID]bool
	placed := false
	var world uint8
	var x, z float32
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil {
			continue
		}
		st := qu.Step(cq.Step)
		if st == nil {
			continue
		}
		evs := bindEvents(st)
		if len(evs) == 0 {
			continue
		}
		if !placed {
			var alive bool
			if world, x, _, z, alive = q.gw.PlayerPlace(p); !alive {
				return nil
			}
			placed = true
		}
		for _, name := range bindNPCs(evs) {
			of := eventsOfNPC(evs, name)
			reach := of[0].Radius
			if reach <= 0 {
				reach = database.BindReach
			}
			for _, sp := range q.runeSpawnsLocked(p, c, qu.ID, st.Step, name) {
				w, nx, _, nz, ok := q.gw.NPCSpot(sp.id)
				if !ok || w != world {
					continue
				}
				if dx, dz := nx-x, nz-z; dx*dx+dz*dz > reach*reach {
					continue
				}
				if cur == nil {
					cur = map[entity.EntityID]bool{}
				}
				cur[sp.id] = true
				if !was[sp.id] {
					q.useRuneLocked(sess, p, c, qu, st, of, sp)
				}
			}
		}
	}
	return cur
}

// bindEvents is a step's bind events (on its start), in order.
func bindEvents(st *database.QuestStep) []database.QuestEvent {
	var out []database.QuestEvent
	for _, e := range database.EventsOn(st.Events, database.EventStart) {
		if e.Do == database.EventBind && strings.TrimSpace(e.NPC) != "" {
			out = append(out, e)
		}
	}
	return out
}

// bindNPCs is the NPCs bind events name, each once, in order (any case).
func bindNPCs(evs []database.QuestEvent) []string {
	var out []string
	for _, e := range evs {
		n := strings.TrimSpace(e.NPC)
		dup := false
		for _, o := range out {
			dup = dup || strings.EqualFold(o, n)
		}
		if !dup {
			out = append(out, n)
		}
	}
	return out
}

// eventsOfNPC is the events naming name (any case), in order.
func eventsOfNPC(evs []database.QuestEvent, name string) []database.QuestEvent {
	var out []database.QuestEvent
	for _, e := range evs {
		if strings.EqualFold(strings.TrimSpace(e.NPC), name) {
			out = append(out, e)
		}
	}
	return out
}

// runeSpawnsLocked is p's group's spawns of name alive in the world (the file's
// doc): its own of the quest's step, raised, then its group mates' group spawns
// of that name. Must be called with q.mu held.
func (q *QuestEngine) runeSpawnsLocked(p *entity.Player, c *questChar, quest, step int, name string) []runeSpawn {
	var out []runeSpawn
	seen := map[entity.EntityID]bool{}
	add := func(id entity.EntityID, raised bool) {
		if !seen[id] && q.gw.NPCAlive(id) {
			seen[id] = true
			out = append(out, runeSpawn{id: id, raised: raised})
		}
	}
	for _, s := range q.spawns[c.serverID] {
		if s.quest == quest && s.step == step && strings.EqualFold(s.npc, name) {
			add(s.id, true)
		}
	}
	members := q.gw.GroupMembers
	if q.mates != nil {
		members = q.mates
	}
	for _, m := range members(p) {
		if m == nil || m == p || m.CharServerID == c.serverID {
			continue
		}
		for _, s := range q.spawns[m.CharServerID] {
			if s.group && strings.EqualFold(s.npc, name) {
				add(s.id, false)
			}
		}
	}
	return out
}

// useRuneLocked is p coming within reach of sp, one of its group's spawns of
// the NPC evs name (the file's doc). Must be called with q.mu held.
func (q *QuestEngine) useRuneLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, st *database.QuestStep,
	evs []database.QuestEvent, sp runeSpawn) {
	name, alive, bound, fighting := q.gw.NPCBindState(sp.id)
	if !alive || bound {
		return
	}
	row, e, ok := q.runeHeldLocked(p, evs)
	if !ok {
		return
	}
	item := row.Pattern.ItemName
	if sp.raised && !fighting {
		away := strings.EqualFold(strings.TrimSpace(e.To), database.BindToPort)
		switch q.gw.BindNPC(sp.id, away, p.Name) {
		case entity.BindDone:
			if !q.takeOneLocked(sess, p, row) {
				log.Printf("Quests: %s bound %q (%d) at %q step %d, but its %s could not be taken", p.Name, name, sp.id, qu.Name, st.Step, item)
			}
			line := runeLine(orText(e.Text, database.BindDoneLine), p.Name, name, item)
			SendClientMessage(sess, line)
			q.tellMatesLocked(p, c, line)
			log.Printf("Quests: %q step %d: %s's %s binds %q (%d)", qu.Name, st.Step, p.Name, item, name, sp.id)
			return
		case entity.BindAlready, entity.BindGone:
			return
		}
		// entity.BindFighting: its fight began since it was looked at
	}
	if !q.takeOneLocked(sess, p, row) {
		return
	}
	SendClientMessage(sess, runeLine(orText(e.Says, database.BindFailLine), p.Name, name, item))
	why := "its fight is on"
	if !sp.raised {
		why = "another raised it"
	}
	log.Printf("Quests: %q step %d: %s's %s used on %q (%d) for nothing: %s", qu.Name, st.Step, p.Name, item, name, sp.id, why)
}

// runeHeldLocked is the first of evs (in order) one of whose items p holds,
// with the row holding it. Must be called with q.mu held.
func (q *QuestEngine) runeHeldLocked(p *entity.Player, evs []database.QuestEvent) (database.CharInventoryEntry, database.QuestEvent, bool) {
	held := q.heldItems(p)
	for _, e := range evs {
		for _, it := range database.ParseItemCounts(e.Items) {
			for _, r := range held {
				if r.Pattern.PatternID == it.PatternID && r.StackLeft > 0 {
					return r, e, true
				}
			}
		}
	}
	return database.CharInventoryEntry{}, database.QuestEvent{}, false
}

// runeLine is a bind event's line with its player's (%p), its NPC's (%n) and
// its item's (%i) names put in.
func runeLine(text, player, npc, item string) string {
	return strings.NewReplacer("%p", player, "%n", npc, "%i", item).Replace(text)
}

// tellMatesLocked says a line to p's group mates in the world (a raid's too).
// Must be called with q.mu held.
func (q *QuestEngine) tellMatesLocked(p *entity.Player, c *questChar, line string) {
	members := q.gw.GroupMembers
	if q.mates != nil {
		members = q.mates
	}
	for _, m := range members(p) {
		if m == nil || m == p || m.CharServerID == c.serverID {
			continue
		}
		if s := q.sessionOf(m.CharServerID); s != nil {
			SendClientMessage(s, line)
		}
	}
}

// takeOneLocked takes one of row's stack from the player: in the database, the
// session's list and the client's (0x003C), as a give step's hand-in takes it
// (a worn one taken off first). False (nothing taken) when the database
// refused. Must be called with q.mu held.
func (q *QuestEngine) takeOneLocked(sess *session.Session, p *entity.Player, row database.CharInventoryEntry) bool {
	if q.inv == nil {
		return false
	}
	if row.EquipLoc >= 0 && !q.takeOffLocked(sess, p, row) {
		return false
	}
	if err := q.inv.HandIn(p.CharServerID, []database.HandInTake{{ItemID: row.ItemID, Left: row.StackLeft, N: 1}}, -1, nil, q.handInFault); err != nil {
		log.Printf("Quests: taking %s's %s (item %d): %v", p.Name, row.Pattern.ItemName, row.ItemID, err)
		return false
	}
	if l := sessionInvList(sess); l != nil {
		if idx := l.indexOfItem(row.ItemID); idx >= 0 && l.took(idx, 1) {
			queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
		}
	}
	return true
}

// takeBackLocked takes up to each item's count from what the player carries or
// wears (a take event), one at a time as takeOneLocked does, a carried copy
// before a worn one; what is not held is passed over. The lines it returns say
// what went. Must be called with q.mu held.
func (q *QuestEngine) takeBackLocked(sess *session.Session, p *entity.Player, items []database.ItemCount) []string {
	var lines []string
	for _, it := range items {
		taken, name := 0, ""
		for _, row := range q.heldItems(p) {
			if row.Pattern.PatternID != it.PatternID {
				continue
			}
			for n := max(row.StackLeft, 1); n > 0 && taken < it.Count; n-- {
				if !q.takeOneLocked(sess, p, row) {
					break
				}
				taken, name = taken+1, row.Pattern.ItemName
				row.StackLeft, row.EquipLoc = row.StackLeft-1, -1
			}
		}
		if taken > 0 {
			lines = append(lines, "You have given away "+countOf(taken, name)+".")
		}
	}
	return lines
}

// KeptQuestPort is what a restart that keeps the sessions carries of a quest
// spawn with a port (entity/port.go) for the one made again in its place
// (respawnLost): on its port's place, and bound.
type KeptQuestPort struct {
	Quest int  `json:"quest"`
	Step  int  `json:"step"`
	Away  bool `json:"away,omitempty"`
	Bound bool `json:"bound,omitempty"`
}

// standingPorts is the character's standing spawns' ports that a fresh spawn
// would not have (on its port's place, or bound), one a [quest, step], for a
// keep restart to carry (keep.go).
func (q *QuestEngine) standingPorts(serverID uint32) []KeptQuestPort {
	if q.gw == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	seen := map[[2]int]bool{}
	var out []KeptQuestPort
	for _, s := range q.spawns[serverID] {
		k := [2]int{s.quest, s.step}
		if seen[k] {
			continue
		}
		away, bound, ok := q.gw.PortState(s.id)
		if !ok || !away && !bound {
			continue
		}
		seen[k] = true
		out = append(out, KeptQuestPort{Quest: s.quest, Step: s.step, Away: away, Bound: bound})
	}
	return out
}

// owePorts marks the ports a keep restart carried for the character's owed
// spawns (oweSpawns): respawnLost puts the ones it makes again back as they
// were (restorePortsLocked).
func (q *QuestEngine) owePorts(serverID uint32, ports []KeptQuestPort) {
	if len(ports) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.owedPorts == nil {
		q.owedPorts = map[uint32]map[[2]int]KeptQuestPort{}
	}
	m := map[[2]int]KeptQuestPort{}
	for _, k := range ports {
		m[[2]int{k.Quest, k.Step}] = k
	}
	q.owedPorts[serverID] = m
}

// restorePortsLocked puts the character's spawns of a step made again after a
// keep restart back as the restart found them (owePorts): the spawns from
// index from of its list on. Must be called with q.mu held.
func (q *QuestEngine) restorePortsLocked(serverID uint32, quest, step, from int) {
	k, ok := q.owedPorts[serverID][[2]int{quest, step}]
	if !ok {
		return
	}
	delete(q.owedPorts[serverID], [2]int{quest, step})
	if len(q.owedPorts[serverID]) == 0 {
		delete(q.owedPorts, serverID)
	}
	list := q.spawns[serverID]
	for i := from; i < len(list); i++ {
		if s := list[i]; s.quest == quest && s.step == step {
			q.gw.RestorePort(s.id, k.Away, k.Bound)
		}
	}
}
