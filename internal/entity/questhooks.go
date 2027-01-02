package entity

import (
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// What the quests (handlers/quests.go) need of the World: every kill a player
// is credited with, its experience, its faction changes and where a player
// stands, each taking the World's lock itself.

// KillShareRange is how near a kill a group member must stand to share it.
const KillShareRange float32 = 200

// KillCredit is a creature's death a player is credited with (a melee kill, a
// spell's, a pet's, a GM's #kill): the creature, and the players it counts for,
// the killer first, then the members of its group in the same world within
// KillShareRange (alive or lying dead), and those of them who died in its fight
// wherever they are now (fallen.go).
type KillCredit struct {
	OriginalRow EntityID // template spawn row, including temporary encounter copies
	NPCName     string
	NPCSpawn    EntityID // its spawn row (npcs.id); 0 for a GM's #spawn copy (no row, its original's name)
	NPCID       EntityID // the creature itself, whose corpse a loot step's drop goes on
	Died        time.Time
	LootAfter   time.Time // hard deadline. LootPending also checks the actual release.
	rally       *icetombRally
	Level       int
	World       uint8
	// X and Z are where it died (an AnyCreature step's area: database.QuestStep.TakesKillAt)
	X, Z    float32
	Players []KillPlayer
	// Helpers are the others who helped bring down the Thanksgiving King, credited
	// with his quest step alone: no experience, faction, loot or anything else of the
	// kill (thanksgiving.go); nil for any other creature
	Helpers []KillPlayer
	// Group is the killer's group (Player.GroupID, a raid's too) at the death,
	// 0 for none: the loot's kill group (handlers/lootrights.go)
	Group uint32
	// Leader is that group's leader's character (characters.serverid) at the death, 0
	// for none: whose /prefarm choice holds for the group's kills (handlers/prefarm.go)
	Leader uint32
	// Raid is the killer's raid's loot rule and seats when it has one but free for
	// all (raidrules.go's RaidKill), nil otherwise
	Raid *RaidKill
	// Fought are the characters in the raid fight the creature was part of, the
	// only ones who may loot it; nil for any other creature (raidclose.go)
	Fought map[uint32]bool
	// BatCarrier: it was the carrier of a vampires' bat camp; BatCamps, that this world
	// has such camps, so no other bat's death infects (batcamp.go)
	BatCarrier, BatCamps bool
	// HeroicBoss identifies a credited clear with a mark catalog.
	HeroicBoss string
	// OpenAt is when the corpse is anyone's to loot, its kill group's or not: six
	// minutes after the death, a raid's too; zero never (corpseopen.go)
	OpenAt time.Time
	// Took is how many characters took part in the creature's fight, 0 where no one is known to have;
	// Buffers, how many more stood near with a buff of theirs from before it on one who did
	// (fightshare.go)
	Took, Buffers int
	// Hardcore: the killer is a Hardcore character (on a shard with
	// world.hardcore), its group all Hardcore; HCEarned, that the group earned
	// the kill alone (hcrules.go). A Hardcore character opens only a corpse of a
	// kill its group earned (handlers/lootrights.go)
	Hardcore, HCEarned bool
}

// KillPlayer is one player a kill counts for.
type KillPlayer struct {
	Session  *session.Session
	ServerID uint32 // the character's (characters.serverid)
	Name     string
}

// KillFunc hears a kill. It is called with the World's lock held, so it must
// not call back into the World, nor block.
type KillFunc func(KillCredit)

// OnKill adds a hearer of every credited kill.
func (w *World) OnKill(fn KillFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onKill = append(w.onKill, fn)
}

// LevelUpFunc hears a player's level rise (an award's: awardXP). It is
// called with the World's lock held, so it must not call back into the World,
// nor block (the heirlooms' refresh goes on its own goroutine:
// handlers/heirloom.go).
type LevelUpFunc func(sess *session.Session, p *Player)

// OnLevelUp adds a hearer of every level up.
func (w *World) OnLevelUp(fn LevelUpFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onLevelUp = append(w.onLevelUp, fn)
}

// creditKillLocked tells the kill's hearers. Must be called with the lock held.
func (w *World) creditKillLocked(sess *session.Session, p *Player, npc *NPC) {
	if p == nil || npc == nil {
		return
	}
	fallen := w.takeFallenLocked(npc) // the members who died in its fight (fallen.go)
	var rally *icetombRally
	if npc.IcetombVictory() {
		if in, ok := w.icetombBossLocked(npc); ok {
			fallen = w.icetombSharesLocked(in, p, fallen)
			w.beginIcetombFinaleLocked(in, npc, p)
			rally = in.icetomb.rally
		}
	}
	raid := w.raidKillLocked(p, npc, fallen) // the kicked members' claims taken either way (raidrules.go)
	if npc.challenge != nil || IsMetalMoogieName(npc.Name) {
		// a Metal Moogie's corpse is his challenger's alone (metalmoogie.go's
		// ChallengeLooter), never a raid's to roll (the owner, 2026-11-13: "moogie
		// tribute should only go to the player who summons metal moogie")
		raid = nil
	}
	if w.raidOfLocked(p) != nil {
		// a raid's kill (its killer in a raid, whatever its loot rule) keeps the raid's
		// corpse rule (corpsesolo.go)
		npc.soloDecay = 0
	}
	openAt := w.corpseOpenLocked(npc)
	lootAfter := w.icetombLootTimeLocked(npc)
	if !lootAfter.IsZero() && !openAt.IsZero() {
		openAt = openAt.Add(lootAfter.Sub(npc.DeathTime))
	}
	if len(w.onKill) == 0 {
		w.bestiaryKillLocked(npc, []uint32{p.CharServerID}, time.Now()) // the killer's, with no other hearer (bestiary.go)
		return
	}
	spawn := npc.ServerID
	if npc.Temporary {
		spawn = 0
	}
	c := KillCredit{NPCName: npc.Name, NPCSpawn: spawn, NPCID: npc.ServerID, Died: npc.DeathTime, Level: npc.Level, World: npc.World, X: npc.X, Z: npc.Z, Raid: raid,
		Group: p.GroupID, LootAfter: lootAfter, rally: rally, OpenAt: openAt, OriginalRow: npc.row(), Fought: w.raidFoughtLocked(npc),
		BatCarrier: npc.batCarrier, BatCamps: len(w.batCamps.chains) > 0}
	took := w.foughtLocked(npc)
	c.Took, c.Buffers = len(took), len(w.buffersLocked(npc, took))
	if l := w.leaderOfLocked(w.groups[p.GroupID]); p.GroupID != 0 && l != nil {
		c.Leader = l.CharServerID
	}
	// a Hardcore character helped gets no credit, no loot right (hcrules.go)
	c.Hardcore = p.HardcoreBound()
	c.HCEarned = c.Hardcore && !w.hcBarredLocked(npc, p)
	if !c.Hardcore || c.HCEarned {
		c.HeroicBoss = w.heroicMarkBossLocked(npc)
		c.Players = append(c.Players, KillPlayer{Session: sess, ServerID: p.CharServerID, Name: p.Name})
	}
	if g := w.groups[p.GroupID]; p.GroupID != 0 && g != nil {
		for _, id := range g.Members {
			m := w.Players[id]
			if m == nil || m == p || w.hcBarredLocked(npc, m) {
				continue
			}
			if !w.memberSharesKillLocked(fallen, g.ID, m, npc) {
				continue
			}
			c.Players = append(c.Players, KillPlayer{Session: w.sessionOfLocked(m), ServerID: m.CharServerID, Name: m.Name})
		}
	}
	c.Helpers = w.turkeyHelpersLocked(npc, fallen, c.Players) // thanksgiving.go
	// the bestiary's kill: each player credited, and the killer whatever the
	// Hardcore rules gave it (bestiary.go)
	chars := []uint32{p.CharServerID}
	for _, kp := range c.Players {
		chars = append(chars, kp.ServerID)
	}
	w.bestiaryKillLocked(npc, chars, time.Now())
	for _, fn := range w.onKill {
		fn(c)
	}
}

// memberSharesKillLocked reports whether m, a member of group g, shares npc's kill:
// one who died in the fight wherever it is (fallen.go); else one in the creature's
// world within KillShareRange, alive or lying dead. Must be called with the lock held.
func (w *World) memberSharesKillLocked(fallen map[EntityID]uint32, g uint32, m *Player, npc *NPC) bool {
	if npc.IcetombVictory() && !w.dungeons.insts[npc.Instance].icetombParticipant(m) {
		return false
	}
	if w.fellInFightLocked(fallen, g, m, npc) {
		return true
	}
	if m.World != npc.World {
		return false
	}
	dx, dz := m.X-npc.X, m.Z-npc.Z
	return dx*dx+dz*dz <= KillShareRange*KillShareRange
}

// AwardXP gives a player experience as a kill does: levels, the masteries'
// share, the lines and the client's 0x0020.
func (w *World) AwardXP(sess *session.Session, p *Player, xp int) {
	if sess == nil || p == nil || xp <= 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.awardXP(sess, p, xp)
}

// ApplyFactionHits moves a player's standings as a kill's hits do, each told in
// the reference server's line (factionLine) unless Faction Messages are off.
func (w *World) ApplyFactionHits(sess *session.Session, p *Player, hits []FactionHit) {
	if p == nil || len(hits) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	quiet := sess == nil || sess.FactionMessagesOff()
	for _, h := range hits {
		if h.Delta == 0 || h.Faction == "" {
			continue
		}
		old := w.ownStandingLocked(p, h.Faction) // the real one (racefaction.go)
		now := clampFaction(old + h.Delta)
		if now != old {
			if p.Factions == nil {
				p.Factions = make(map[string]int)
			}
			p.Factions[h.Faction] = now
		}
		log.Printf("Factions: %s %s %d -> %d (a quest)", p.Name, h.Faction, old, now)
		if !quiet {
			w.sendChatToSession(sess, factionLine(h.Faction, h.Delta, now))
		}
	}
}

// PlayerPlace is where a player stands now, and whether it is a live player
// in the world.
func (w *World) PlayerPlace(p *Player) (world uint8, x, y, z float32, ok bool) {
	if p == nil {
		return 0, 0, 0, 0, false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	cur, found := w.Players[p.ServerID]
	if !found || cur != p || p.IsDead() {
		return 0, 0, 0, 0, false
	}
	return p.World, p.X, p.Y, p.Z, true
}

// QuestSpawnAhead is how far in front of the player a quest's spawn stands.
const QuestSpawnAhead float32 = 4

// SpawnForQuest places a copy of the NPC named name (SpawnNPCCopy's pick) a
// few steps in front of the player, facing it: a quest step's spawn event.
// A hostile one may be attacked (the NPC bit 0x80 cleared) and attacks the
// player at once. It returns the copy's id and the name as the NPC spells it.
func (w *World) SpawnForQuest(name string, p *Player, hostile bool) (EntityID, string, bool) {
	return w.SpawnForQuestOf(name, p, hostile, 0, 1)
}

// questSpawnGap is the least room between two of a step's copies round the
// player's front, edge to edge (jib board #1592/#1602, jibrish 2026-12-10:
// "spread a step's spawns apart"; ours).
const questSpawnGap float32 = 1.5

// SpawnForQuestOf is SpawnForQuest's i-th copy of n (every spawn of a step's
// events at that moment, numbered across them: questevents.go's spawnSlots):
// one stands QuestSpawnAhead in front of the player as ever (a body bigger
// than a man's that much farther, so it does not stand on the player); several stand on
// an arc round its front, the middle one before it, each its body's edge
// (ModelRadius, a man's for a body not known) farther out, and far enough
// apart that their bodies keep questSpawnGap between them; an arc that would
// pass the player's sides is pushed out instead. They still all come at the
// player.
func (w *World) SpawnForQuestOf(name string, p *Player, hostile bool, i, n int) (EntityID, string, bool) {
	return w.SpawnForQuestAfter(name, p, hostile, i, n, 0)
}

// SpawnForQuestAfter is SpawnForQuestOf with a hostile copy standing for wait
// before it attacks the player (questwait.go).
func (w *World) SpawnForQuestAfter(name string, p *Player, hostile bool, i, n int, wait time.Duration) (EntityID, string, bool) {
	if p == nil {
		return 0, "", false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	x, y, z, world, facing := p.X, p.Y, p.Z, p.World, float64(p.Facing)
	t := w.npcByNameForLocked(name, world)
	if t == nil {
		return 0, "", false
	}
	edge := questSpawnEdge(t)
	ahead := QuestSpawnAhead + edge - humanRadius // a man's body as ever, a bigger one farther
	if n > 1 {
		ahead, facing = questSpawnArc(edge, i, n, facing)
	}
	sx, sy, sz := w.questSeenSpotLocked(world, x, y, z, ahead, edge, facing)
	c := w.spawnCopyLocked(t, sx, sy, sz, headingTo(x-sx, z-sz), world)
	c.QuestSpawn = true
	if hostile {
		c.NPCType &^= 0x80
		w.questAttacksLocked(c, p, wait)
	}
	return c.ServerID, t.Name, true
}

// questSpawnEdge is how far the body of a copy of t reaches from its middle:
// its body's edge at its size (reach.go), a man's for one not known.
func questSpawnEdge(t *NPC) float32 {
	r, ok := ModelRadius(uint32(t.ModelID))
	if !ok {
		return humanRadius
	}
	size := t.Size
	if size <= 0 {
		size = 1
	}
	return max(r*size, humanRadius)
}

// questSpawnArc is where copy i of n (n > 1) of a body of edge stands round a
// player facing facing: its distance and its direction. The copies stand
// QuestSpawnAhead past their edge, two edges and questSpawnGap apart in a
// straight line from one to the next, the arc at most half a circle (pushed
// out past that).
func questSpawnArc(edge float32, i, n int, facing float64) (float32, float64) {
	ahead := float64(QuestSpawnAhead + edge)
	step := float64(2*edge + questSpawnGap)
	ahead = max(ahead, step/(2*math.Sin(math.Pi/float64(2*(n-1)))))
	turn := 2 * math.Asin(step/(2*ahead)) // the angle whose chord is step
	return float32(ahead), facing + (float64(i)-float64(n-1)/2)*turn
}

// questSeenSpotLocked is where a quest's copy of a body of edge stands, meant
// for ahead of the player at (x, y, z) along facing: there when the player sees
// it (and the body's edge past it, so it does not stand half in a wall), else
// the first seen of the same distance turned round the player, then of half of
// it, else the player's own spot. A guard raised by talking to one who stands
// by a wall stood behind the wall, out of sight of every attack (Slagbreath
// petition 7310). It stands on the floor of its spot (questFloorLocked): at the
// player's own height, one raised before a tower's stairs stood in them, where
// it could neither move nor be hit (Slagbreath petition 7414). Must be called
// with the lock held.
func (w *World) questSeenSpotLocked(world uint8, x, y, z, ahead, edge float32, facing float64) (sx, sy, sz float32) {
	// where the ground files lack the floor the player stands on (or it swims, or
	// jumps), no floor of theirs says where a copy beside it would stand
	own, known := w.questFloorLocked(world, x, y, z)
	known = known && absf(own-y) <= eventStandReach
	turns := [...]float64{0, math.Pi / 4, -math.Pi / 4, math.Pi / 2, -math.Pi / 2, 3 * math.Pi / 4, -3 * math.Pi / 4, math.Pi}
	for _, d := range [...]float32{ahead, ahead / 2} {
		for _, turn := range turns {
			// the facing CLIENT reads: the direction (sin h, cos h) (npcmove.go)
			sin, cos := float32(math.Sin(facing+turn)), float32(math.Cos(facing+turn))
			sx, sy, sz = x+d*sin, y, z+d*cos
			if known {
				f, ok := w.questFloorLocked(world, sx, y, sz)
				if !ok {
					continue // a drop, or no room to stand
				}
				sy = f
			}
			if w.inSightLocked(world, x, y, z, x+(d+edge)*sin, sy, z+(d+edge)*cos) {
				return sx, sy, sz
			}
		}
	}
	return x, y, z
}

// questFloorReach is how far over or under its player a quest's copy may stand:
// a few stairs' steps, or a slope's rise to it.
const questFloorReach float32 = 3

// questFloorLocked is the floor a copy raised at (x, z) beside a player at
// height y stands on: the highest there within questFloorReach of y, with room
// for a body on it; false with none, or no ground. Must be called with the lock
// held.
func (w *World) questFloorLocked(world uint8, x, y, z float32) (float32, bool) {
	if w.ground == nil {
		return y, false
	}
	f, _, roofed, ok := w.standLocked(world, x, y+questFloorReach-floorStepUp, z)
	return f, ok && !roofed && y-f <= questFloorReach
}

// QuestSpawnPlace is where a quest step's spawn event puts its copies when it
// names a place (database.QuestEvent's X, Y, Z in its World), and what it
// makes of them: the Siliskor quest's (the owner, 2026-11-18, forumotion t177)
// Mirrored Soul at the dragon altar, Siliskor in his pit by the crooked
// elephant statue, and the dragon that watches from afar outside the cultists'
// cave.
type QuestSpawnPlace struct {
	World   uint8
	X, Y, Z float32
	// Hostile: attackable (the NPC bit cleared) and set at the player in its world;
	// Untouchable: the NPC bit set, attacking no one and hurt by no one (a
	// sight, not a fight). Neither: the copy as its original is.
	Hostile, Untouchable bool
	UnweakenedHPPercent  int
	// Wait: how long a hostile one stands before it attacks (questwait.go).
	Wait time.Duration
}

// questPlaceStep is how far apart the copies of a spawn of several at a place
// stand, round the place.
const questPlaceStep float32 = 3

// SpawnForQuestAt is a quest spawn event's i-th copy of n of the NPC called
// name at a place (QuestSpawnPlace), on the ground's floor there when one lies
// within triggerFloorReach of its height, facing the player. The original is
// the row of the name standing nearest the place in its world (so the
// Graveyard's Siliskor, not the Brog Fens' one of a lower row), "#n" that row;
// one of another world only when its own has none (npcByNameForLocked's pick).
// It returns the copy's id and the name as the NPC spells it.
func (w *World) SpawnForQuestAt(name string, p *Player, at QuestSpawnPlace, i, n int) (EntityID, string, bool) {
	if p == nil {
		return 0, "", false
	}
	x, z := at.X, at.Z
	if n > 1 {
		a := 2 * math.Pi * float64(i) / float64(n)
		x += questPlaceStep * float32(math.Sin(a))
		z += questPlaceStep * float32(math.Cos(a))
	}
	y := w.EventSpawnFloor(at.World, x, at.Y, z)
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.npcNearestNamedLocked(name, at.World, at.X, at.Z)
	if t == nil {
		return 0, "", false
	}
	facing := float32(0)
	if dx, dz := p.X-x, p.Z-z; p.World == at.World && (dx != 0 || dz != 0) {
		facing = headingTo(dx, dz)
	}
	c := w.spawnCopyLocked(t, x, y, z, facing, at.World)
	c.QuestSpawn = true
	c.questWeakened = false // a fresh encounter's potion is its own
	if at.UnweakenedHPPercent > 100 {
		c.questWeakenHP = c.MaxHP
		c.MaxHP = c.MaxHP * at.UnweakenedHPPercent / 100
		c.HP = c.MaxHP
	}
	switch {
	case at.Untouchable:
		c.NPCType |= 0x80
		c.EventAggro = false
	case at.Hostile:
		c.NPCType &^= 0x80
		w.questAttacksLocked(c, p, at.Wait)
	}
	return c.ServerID, t.Name, true
}

// QuestWeaken is what a carried quest potion did to a spawn (WeakenQuestSpawn).
type QuestWeaken int

const (
	// QuestWeakenNone: nothing (no spawn alive, none that waits for a potion,
	// or one fought before it was weakened).
	QuestWeakenNone QuestWeaken = iota
	// QuestWeakenNow: weakened now.
	QuestWeakenNow
	// QuestWeakenBefore: weakened already, by this carrier or another.
	QuestWeakenBefore
)

// WeakenQuestSpawn applies a carried quest potion once before anyone fights
// the spawn. Combat and weakening use the same world lock. Heirloom,
// 2026-12-07: a potion that took as the corpse rose, its popup behind the
// step's own, and a walk up to it afterwards that said nothing, looked to its
// player like a potion that did nothing; QuestWeakenBefore lets the quests
// say so.
func (w *World) WeakenQuestSpawn(id EntityID) QuestWeaken {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := w.NPCs[id]
	switch {
	case n == nil || n.Dead:
		return QuestWeakenNone
	case n.questWeakened:
		return QuestWeakenBefore
	case n.questWeakenHP == 0 || n.CurrentEnemy != 0 || len(n.Threats) != 0:
		return QuestWeakenNone
	}
	n.MaxHP = n.questWeakenHP
	n.HP = min(n.HP, n.MaxHP)
	n.questWeakenHP = 0
	n.questWeakened = true
	return QuestWeakenNow
}

// npcNearestNamedLocked is the original a quest's spawn at a place copies: "#n"
// that row; else of the rows named name (any case) in world, the nearest
// (x, z), a living one before a dead one; else npcByNameForLocked's pick. Must
// be called with the lock held.
func (w *World) npcNearestNamedLocked(name string, world uint8, x, z float32) *NPC {
	if _, ok := ParseRowKey(name); ok {
		return w.npcByNameForLocked(name, world)
	}
	var best *NPC
	var bestD float32
	w.eachNamedLocked(name, false, func(npc *NPC) { // npcfind.go
		if npc.Temporary || contentWants(npc) || npc.World != world || !strings.EqualFold(strings.TrimSpace(npc.Name), strings.TrimSpace(name)) {
			return
		}
		d := distXZ(npc.X, npc.Z, x, z)
		switch {
		case best == nil,
			best.Dead && !npc.Dead,
			best.Dead == npc.Dead && (d < bestD || d == bestD && npc.ServerID < best.ServerID):
			best, bestD = npc, d
		}
	})
	if best != nil {
		return best
	}
	return w.npcByNameForLocked(name, world)
}

// QuestAttackReach is how near the player an attack event's NPC stands: the
// one it has just talked to, or one in the same room.
const QuestAttackReach float32 = 30

// QuestAttack turns the NPC called name nearest the player (in its world,
// within QuestAttackReach, alive and in view) on the player, as a hostile
// quest spawn attacks (SpawnForQuest): a quest step's attack event, the man
// the player came to see refusing it. A pet, a charmed creature, a dummy and
// one with the NPC bit (a townsperson players could not hit back; a seed
// set's attackable list clears it) are left alone. It returns the NPC's id,
// and why it did not turn ("" when it did).
func (w *World) QuestAttack(name string, p *Player) (EntityID, string) {
	return w.QuestAttackAfter(name, p, 0)
}

// QuestAttackAfter is QuestAttack with the NPC standing for wait before it
// attacks (questwait.go).
func (w *World) QuestAttackAfter(name string, p *Player, wait time.Duration) (EntityID, string) {
	name = strings.TrimSpace(name)
	if p == nil || name == "" {
		return 0, "no NPC named"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if cur, ok := w.Players[p.ServerID]; !ok || cur != p || p.IsDead() {
		return 0, "the player is not in the world"
	}
	now := time.Now()
	var best *NPC
	bestD := QuestAttackReach * QuestAttackReach
	w.eachNamedLocked(name, true, func(n *NPC) { // npcfind.go
		if n.Dead || n.SpawnOnly || n.World != p.World || now.Before(n.HiddenUntil) ||
			!strings.EqualFold(strings.TrimSpace(n.Name), name) {
			return
		}
		dx, dz := n.X-p.X, n.Z-p.Z
		if d := dx*dx + dz*dz; d <= bestD {
			best, bestD = n, d
		}
	})
	switch {
	case best == nil:
		return 0, fmt.Sprintf("none within %.0f", QuestAttackReach)
	case best.Owner != 0 || best.Charm != nil:
		return best.ServerID, "a pet"
	case best.Dummy != NotDummy:
		return best.ServerID, "a training dummy"
	case best.NPCType&0x80 != 0:
		return best.ServerID, "it has the NPC bit: players could not hit it back"
	}
	w.questAttacksLocked(best, p, wait)
	return best.ServerID, ""
}

// PlayVisualOn plays a spell visual from sess's player onto itself, as
// PlayVisual does onto its target: a quest's visual event.
func (w *World) PlayVisualOn(sess *session.Session, fx uint32, castTime time.Duration) bool {
	castTime = max(0, min(castTime, MaxVisualCast))
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || !sess.CharacterInWorld() {
		return false
	}
	w.broadcastCastLocked(p, p.ServerID, castTime, fx)
	return true
}

// NPCFighting is whether the NPC of that id is alive and in a fight: someone on
// its hate list, or an enemy it is on (a trigger spawn's engage window, gmtriggers.go).
func (w *World) NPCFighting(id EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	n, ok := w.NPCs[id]
	return ok && !n.Dead && (len(n.Threats) > 0 || n.CurrentEnemy != 0)
}

// NPCAlive is whether the NPC of that id is in the world and not dead.
func (w *World) NPCAlive(id EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	n, ok := w.NPCs[id]
	return ok && !n.Dead
}

// FellBy reports p lying dead within r of the NPC of that id, which lives, in
// the same world and the same copy of it: a quest's fight that took it
// (handlers/questfall.go).
func (w *World) FellBy(p *Player, id EntityID, r float32) bool {
	if p == nil {
		return false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	n, ok := w.NPCs[id]
	if !ok || n.Dead || w.Players[p.ServerID] != p || !p.IsDead() || n.World != p.World || n.Instance != p.Instance {
		return false
	}
	dx, dz := p.X-n.X, p.Z-n.Z
	return dx*dx+dz*dz <= r*r
}
