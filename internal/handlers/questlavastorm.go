package handlers

// The four Lavastorm epic paths share two sites. The reach payment and the
// next journal step commit together. Only that paid step may rebuild an
// interrupted fight. Killing its boss commits the loot objective before the
// corpse opens, so walking out, leadership changes or a lost corpse cannot
// turn a win into another gear roll. All state below is under QuestEngine.mu.
//
// Cryptic Souls, epic episode 1 (Jan 2008): the three ores raise progressively
// harder millipedes; the heart raises patrollers whose kills bring the imp.
// Two per wave, the timing and the 10% roll are local tuning choices (#3228).
import (
	"log"
	"math"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

const (
	lavaMega entity.EntityID = 122685
	lavaImp  entity.EntityID = 121433
)

type lavaSite struct {
	boss        entity.EntityID
	name        string
	reach, drop int
	x, z        float32
}

var lavaSites = [...]lavaSite{
	{lavaMega, "Megametamilipizon", 4, 701134, 7185, 4672},
	{lavaImp, "fire imp protector", 2, 701136, 7680, 4549},
}

func lavaRoute(id int) *lavaSite {
	switch id {
	case 101068, 101077:
		return &lavaSites[0]
	case 101058, 101087:
		return &lavaSites[1]
	}
	return nil
}

// Activation is per shard, with the data patch installed at a stopped server.
// Existing content (including other games using the same rows) is inert.
func (q *QuestEngine) lavaSiteLocked(id int) *lavaSite {
	a := lavaRoute(id)
	if a == nil || q.gw == nil || !q.gw.SpawnOnlyNamed(a.name) {
		return nil
	}
	return a
}

type lavaClaim struct {
	id   entity.EntityID
	died time.Time
}

type lavaRun struct {
	site               *lavaSite
	members            map[uint32]bool
	live               map[entity.EntityID]entity.EntityID // copy -> source
	missing            map[entity.EntityID]time.Time
	patrol             map[entity.EntityID]time.Time // replacements after an unsuccessful kill
	tier               int
	boss               entity.EntityID // the exact live copy, never its source
	next, until, empty time.Time
}

func (r *lavaRun) accepts(q *QuestEngine, p *entity.Player) bool {
	if r.members[p.CharServerID] {
		return true
	}
	if r.boss != 0 {
		return false
	} // no late purchases of a boss kill
	mates := q.mates
	if mates == nil {
		mates = q.gw.GroupMembers
	}
	for _, m := range mates(p) {
		if r.members[m.CharServerID] {
			return true
		}
	}
	return false
}

func (r *lavaRun) spawn(w *entity.World, source entity.EntityID, tier, seat int) bool {
	id, ok := w.SpawnLava(source, tier, seat, r.members)
	if !ok || id == 0 {
		return false
	}
	r.live[id] = source
	if tier == 0 && source == r.site.boss {
		r.boss = id
	}
	return true
}

func (r *lavaRun) wave(w *entity.World) bool {
	r.next = time.Time{}
	if r.site.boss == lavaImp {
		for source := entity.EntityID(121428); source <= 121432; source++ {
			if !r.spawn(w, source, 0, 0) {
				return false
			}
		}
		return true
	}
	r.tier++
	if r.tier > 3 {
		return r.spawn(w, lavaMega, 0, 0)
	}
	return r.spawn(w, lavaMega, r.tier, 0) && r.spawn(w, lavaMega, r.tier, 1)
}

func (r *lavaRun) clean(w *entity.World) {
	for id := range r.live {
		if w.NPCAlive(id) {
			w.DespawnNPC(id)
		}
		delete(r.live, id)
	}
}

func (q *QuestEngine) lavaEndLocked(r *lavaRun) {
	r.clean(q.gw)
	delete(q.lava, r.site.boss)
}

// All source rows must be available before a player pays. There is one
// reservation per site. Party members qualify individually, even on a
// different route. A busy site or a failed placement costs nothing.
func (q *QuestEngine) lavaJoinLocked(a *lavaSite, p *entity.Player, now time.Time) (*lavaRun, bool) {
	if r := q.lava[a.boss]; r != nil {
		return r, r.accepts(q, p)
	}
	if !q.gw.LavaReady(a.boss) {
		return nil, false
	}
	r := &lavaRun{site: a, members: map[uint32]bool{}, live: map[entity.EntityID]entity.EntityID{},
		missing: map[entity.EntityID]time.Time{}, patrol: map[entity.EntityID]time.Time{}, until: now.Add(30 * time.Minute)}
	if !r.wave(q.gw) {
		r.clean(q.gw)
		return nil, false
	}
	if q.lava == nil {
		q.lava = make(map[entity.EntityID]*lavaRun)
	}
	q.lava[a.boss] = r
	return r, true
}

func (q *QuestEngine) lavaPayLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, cq *database.CharQuest, st *database.QuestStep, a *lavaSite, now time.Time) {
	next := qu.Next(st.Step)
	if next == nil || next.Step != a.reach+1 || !strings.EqualFold(next.Target, a.name) {
		return
	}
	if pid, n, ok := next.LootItem(); !ok || pid != a.drop || n != 1 {
		return
	}
	want := []int{701135}
	if a.boss == lavaMega {
		want = []int{701131, 701132, 701133}
	}
	if len(st.Items) != len(want) {
		return
	}
	for i, it := range st.Items {
		if it.PatternID != want[i] || it.Count != 1 {
			return
		}
	}
	r, ok := q.lavaJoinLocked(a, p, now)
	if !ok {
		q.reachBusyLocked(sess, c, qu, "You cannot start this encounter yet. Your offering is safe.", now)
		return
	}
	give := *st
	give.Kind = database.StepGive
	after := q.progressAfterLocked(c, qu, cq, st, 0)
	given, err := q.takeTxLocked(sess, p, &give, &after)
	if err != nil {
		if len(r.members) == 0 {
			q.lavaEndLocked(r)
		}
		q.reachBusyLocked(sess, c, qu, "Your offering could not be placed.", now)
		return
	}
	r.members[c.serverID] = true
	q.completeStepLocked(sess, p, c, qu, cq, st, given, nil)
}

func (a *lavaSite) near(w *entity.World, p *entity.Player) bool {
	world, x, _, z, ok := w.PlayerPlace(p)
	if !ok || world != 3 {
		return false
	}
	if math.Hypot(float64(x-a.x), float64(z-a.z)) <= 100 {
		return true
	}
	// The gate is a hike south of the patrol. Allow time in the corridor.
	return a.boss == lavaImp && x >= 7560 && x <= 7800 && z >= 4490 && z <= 4830
}

func (q *QuestEngine) lavaTickLocked(now time.Time) {
	for _, r := range q.lava {
		here := false
		for id := range r.members {
			if sess := q.sessionOf(id); sess != nil && r.site.near(q.gw, q.playerOf(sess)) {
				here = true
				break
			}
		}
		if here {
			r.empty = time.Time{}
		} else if r.empty.IsZero() {
			r.empty = now
		}
		expired := !now.Before(r.until) || !here && now.Sub(r.empty) >= time.Minute
		// Never treat expiry, a GM removal, a leash or a delayed kill callback
		// as progress. Leave the corpse to its normal owner and decay system.
		for id := range r.live {
			exists, dead := q.gw.LavaState(id)
			if exists && !dead {
				continue
			}
			if r.missing[id].IsZero() {
				r.missing[id] = now
			}
			if now.Sub(r.missing[id]) >= 10*time.Second {
				expired = true
			}
		}
		if expired {
			q.lavaEndLocked(r)
			continue
		}
		if !r.next.IsZero() && !now.Before(r.next) && !r.wave(q.gw) {
			q.lavaEndLocked(r)
			continue
		}
		for src, due := range r.patrol {
			if now.Before(due) {
				continue
			}
			delete(r.patrol, src)
			if !r.spawn(q.gw, src, 0, 0) {
				q.lavaEndLocked(r)
				break
			}
		}
	}
}

// A server restart drops temporary creatures, not the paid journal step.
// Returning to the site can resume without a second hand-in.
func (q *QuestEngine) lavaReturnLocked(c *questChar, cq *database.CharQuest, a *lavaSite, now time.Time) {
	if cq.Count != 0 || q.heldLocked(cq.QuestID) {
		return
	}
	if r := q.lava[a.boss]; r != nil && r.members[c.serverID] {
		return
	}
	sess := q.sessionOf(c.serverID)
	if sess == nil {
		return
	}
	p := q.playerOf(sess)
	if !a.near(q.gw, p) {
		return
	}
	if r, ok := q.lavaJoinLocked(a, p, now); ok {
		r.members[c.serverID] = true
	}
}

func (q *QuestEngine) lavaMemberLocked(a *lavaSite, id uint32) bool {
	r := q.lava[a.boss]
	return r != nil && r.members[id]
}

// Only a positive kill event for one of our live copies can advance the site.
// Remove the ID before acting. A repeated callback can never count twice.
// The kill's normal roster already reflects range, group, raid and Hardcore.
func (q *QuestEngine) lavaDeathLocked(k *entity.KillCredit, now time.Time) (won *lavaRun, handled bool) {
	if k.World != 3 || q.gw == nil {
		return nil, false
	}
	for _, r := range q.lava {
		source, ok := r.live[k.NPCID]
		if !ok || k.OriginalRow != source || k.NPCSpawn != 0 {
			continue
		}
		a := r.site
		if exists, dead := q.gw.LavaState(k.NPCID); exists && !dead {
			return nil, true
		}
		delete(r.live, k.NPCID)
		delete(r.missing, k.NPCID)
		var eligible []entity.KillPlayer
		for _, kp := range k.Players {
			if !r.members[kp.ServerID] {
				continue
			}
			c := q.charLocked(kp.ServerID)
			for _, cq := range c.active() {
				if lavaRoute(cq.QuestID) == a && cq.Step == a.reach+1 && cq.Count == 0 && !q.heldLocked(cq.QuestID) {
					eligible = append(eligible, kp)
					break
				}
			}
		}
		if len(eligible) == 0 {
			q.lavaEndLocked(r)
			return nil, true
		}
		if k.NPCID == r.boss {
			q.lavaEndLocked(r)
			if !strings.EqualFold(k.NPCName, a.name) {
				return nil, true
			}
			k.Players = eligible
			return r, false
		}
		if a.boss == lavaMega {
			if len(r.live) == 0 {
				r.next = now.Add(5 * time.Second)
			}
		} else if q.roll() < 0.10 {
			// Once the protector is drawn, the remaining patrol and any replacement
			// timers go away. A queued death of a removed guard cannot draw again.
			r.clean(q.gw)
			clear(r.patrol)
			if !r.spawn(q.gw, lavaImp, 0, 0) {
				q.lavaEndLocked(r)
			}
		} else {
			r.patrol[source] = now.Add(time.Minute)
		}
		return nil, true
	}
	// An unrelated copy with the same name is not the paid quest's boss.
	for _, a := range lavaSites {
		if strings.EqualFold(k.NPCName, a.name) && q.gw.SpawnOnlyNamed(a.name) {
			return nil, true
		}
	}
	return nil, false
}

// Record one earned objective on the existing item step. Do this after
// rolling the ordinary personal corpse drops but before exposing them. A
// normal pickup still advances the step via Looted. Count survives a restart.
func (q *QuestEngine) lavaWonLocked(r *lavaRun, k entity.KillCredit) {
	for _, kp := range k.Players {
		for _, cq := range q.charLocked(kp.ServerID).active() {
			if lavaRoute(cq.QuestID) != r.site || cq.Step != r.site.reach+1 || cq.Count != 0 {
				continue
			}
			if q.lavaClaims == nil {
				q.lavaClaims = make(map[[2]uint32]lavaClaim)
			}
			q.lavaClaims[[2]uint32{kp.ServerID, uint32(cq.QuestID)}] = lavaClaim{k.NPCID, k.Died}
			cq.Count = 1
			q.saveLocked(cq)
		}
	}
}

// Defeat is final even if the pack was full or a connection was lost.
// During corpse access the player must loot it normally. After decay, or
// a restart without the corpse, recover only the quest
// piece, once, and never the corpse gear. A held piece satisfies the claim.
func (q *QuestEngine) lavaCollectedLocked(sess *session.Session, p *entity.Player, cq *database.CharQuest, st *database.QuestStep) bool {
	a := q.lavaSiteLocked(cq.QuestID)
	if a == nil || cq.Step != a.reach+1 || st.Kind != database.StepLoot {
		return true
	}
	if pid, need, ok := st.LootItem(); !ok || pid != a.drop || need != 1 {
		return false
	}
	key := [2]uint32{cq.ServerID, uint32(cq.QuestID)}
	if sessionInvList(sess).heldForStep(st, a.drop) > 0 {
		return true
	}
	if claim, ok := q.lavaClaims[key]; ok {
		if died, lies := q.gw.CorpseLies(claim.id); lies && died.Equal(claim.died) {
			return false
		}
	} else if q.gw.LavaCorpse(a.boss) {
		return false
	}
	if q.packShortLocked(sess, nil, st.Items) != "" {
		return false
	}
	pat, err := q.items.GetItemPattern(a.drop)
	if err != nil || pat == nil {
		return false
	}
	n, err := GiveItemNow(sess, q.gw, q.inv, *pat, 1)
	if err != nil || n != 1 {
		log.Printf("Lavastorm: restoring quest %d objective for %d: gave %d, %v", cq.QuestID, cq.ServerID, n, err)
		return false
	}
	SendClientMessage(sess, "You recover "+pat.ItemName+" from your victory.")
	return true
}
