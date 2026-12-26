package entity

import (
	"log"
	"regexp"
	"strings"
	"time"
)

// Town guards engage nearby wildlife and defend their town's guards and
// citizens. Both checks use the individual guard's normal aggro radius.
//
// Who is a town guard (townGuardLocked): an NPC whose npcsocial row is social
// and whose faction there (the row's, else the one its kill lowers most) is a
// town's guard faction (GuardTown): "Guards of <town>", or a guard's word in
// a faction DialogTown places in a town (The Freeport Militia, The Qeynos
// Guard, The Highpass Guard, Klick`Anon Watch). Those are exactly
// tools/seed_npc_social.py's rows: every town's guards, found off
// factionhits' "Citizens of" rows and a guard's word in the name (298 names
// on the production server). Not a guard by its name alone, which takes in the hostile
// camps' human-bodied spawns ("Jextalan guard", town-dialog-20261029.md), nor
// a camp a GM made social under a faction of its own; a GM makes another
// guard by its row.
//
// Every aggroScanTicks a free guard takes on the nearest eligible creature
// it sees within its normal aggro radius. No player or prior fight is needed.
// The guard leaves these alone (guardsPreyLocked):
//   - a player's pet or a charmed creature (Owner, Charm): a player's own;
//   - a town guard, or anything of a guard faction (its npcfaction or social
//     faction): guards do not fight guards, a town's or a camp's;
//   - anything of the guard's own faction, or of its town's people (npcfaction
//     placed in the guard's town): a town's own;
//   - a players' race body or none (townsfolk, merchants, quest givers,
//     bandits; model 0: aggro.go's rule for "no creature"), a sign post's or
//     an invisible blocker's body: people and things, not creatures; with no
//     race bodies known (an empty charactermodel) a creature cannot be told
//     from a townsperson, and no guard looks;
//   - anything with the NPC bit (0x80: no one may attack it), a training,
//     regular or sparring dummy, a quest's spawn (a player's own kill), one
//     kept out of the world (SpawnOnly) or hidden, the dead;
//   - anything a GM's npcaggro row makes peaceful (Aggressive false), but what
//     the guard's town hunts all the same (huntedByTown: Highpass's pickclaws);
//
// The fight (npcFoeLocked, npcFightNPCLocked) is a fight's: the chase and the
// way home (chase.go), with a guard's leash GuardLeash from where it began,
// its post, in a fight with a creature (a fight with a player keeps the
// NPC's own); its rounds as a creature's on a pet (npcHitOnPet, balanced for
// its level against the other's: npcHitLocked). Whom the creature fights is
// its threat as ever, so it turns on a guard that hurts it more than a player
// has.
//
// The kill is the guards': a creature a guard has engaged (guardHit, until
// its fight ends with it alive, or its respawn) gives no experience
// (awardKillXPLocked), no faction hits and no quest kill credit
// (factionKillLocked), and its corpse is not lootable (GuardsKill,
// handlers/loot.go), whoever lands the last blow. Faction hits and quest
// credit go with the experience, as one kill's credit does everywhere else
// here, so a kill the guards made earns a player nothing of a kill's.

// GuardLeash is how far from its post a town guard follows a creature before
// it gives the fight up and walks back (the user's, 2026-10-31).
const GuardLeash float32 = 100

// SignpostBody and BlockerBody are bodies of things, never creatures: every
// sign post and board's (CHAR.ESF 0x6A82352C, handlers/signs.go's SignBody),
// and the reference server's invisible blocker's (CHAR.ESF 0x6F412342, collision alone).
const (
	SignpostBody uint32 = 0x6A82352C
	BlockerBody  uint32 = 0x6F412342
)

// guardFactionWord names a guard faction by a whole word: the seed's
// FACTION_WORDS (tools/seed_npc_social.py).
var guardFactionWord = regexp.MustCompile(`(?i)\b(guard|guards|militia|watch|defenders|wardens|warden)\b`)

// namedGuardFactions are the town guard factions whose names carry no
// guard's word: Oggok's bouncers (Craknek Warriors, every row in Oggok) and
// Grobb's guards (Da Bashers; Prima's factions: "Grobb guard faction"). Left
// out, neither town's guards ever came to a player's help (Live petition
// 5810: "these guards watched as a helpless ogre SK ran by them dying from
// a pursuing crab", Oggok's bouncers).
var namedGuardFactions = map[string]string{
	"Craknek Warriors": "Oggok",
	"Da Bashers":       "Grobb",
}

// huntedByTown are the creatures a town's guards take on though a GM's row
// makes them peaceful to players: the pickclaw goblins coming up the hill to
// Highpass stay harmless to players (npcaggro, the owner 2026-11-14), and its
// guards kill any that comes within their radius (the owner, 2026-12-25). Lord
// Pickclaw, who is spoken to before his fight, is not one.
var huntedByTown = map[string]*regexp.Regexp{
	"Highpass": regexp.MustCompile(`(?i)^(adept )?pickclaw `),
}

// GuardTown is the town a faction is the guards of: "Guards of X" is X's, a
// guard's word in a faction DialogTown places is that town's, and
// namedGuardFactions'; "" none.
func GuardTown(faction string) string {
	faction = strings.TrimSpace(faction)
	if t, ok := strings.CutPrefix(faction, "Guards of "); ok {
		return strings.TrimSpace(t)
	}
	if t, ok := namedGuardFactions[faction]; ok {
		return t
	}
	if !guardFactionWord.MatchString(faction) {
		return ""
	}
	return DialogTown(faction)
}

// guardFaction reports a guard faction of any kind: a town's (GuardTown), or
// any faction with a guard's word (a camp's "Jextalan Guards").
func guardFaction(faction string) bool {
	faction = strings.TrimSpace(faction)
	_, named := namedGuardFactions[faction]
	return faction != "" && (strings.HasPrefix(faction, "Guards of ") || named || guardFactionWord.MatchString(faction))
}

// townGuardLocked reports a town's guard (the file's doc), kept on the NPC
// until the GMs' social rules change. Must be called with the lock held.
func (w *World) townGuardLocked(npc *NPC) bool {
	if w.npcSocial.gen == 0 {
		return false
	}
	if npc.guardGen != w.npcSocial.gen {
		npc.guardGen = w.npcSocial.gen
		npc.townGuard = false
		if r, ok := w.npcSocial.ruleFor(npc.Name); ok && r.Social {
			npc.townGuard = GuardTown(w.socialFactionLocked(npc)) != ""
		}
	}
	return npc.townGuard
}

// guardFreeLocked reports a town guard free to take a creature on (the
// file's doc). Must be called with the lock held.
func (w *World) guardFreeLocked(g *NPC, now time.Time) bool {
	return !g.Dead && g.Owner == 0 && g.Dummy == NotDummy && g.NPCType&0x80 == 0 && !g.SpawnOnly &&
		g.CurrentEnemy == 0 && !g.chase.returning && !g.hiddenAt(now) && !g.lulledAt(now) && g.challenge == nil && w.townGuardLocked(g)
}

// guardsPreyLocked reports a creature guard g takes on when it comes near:
// a generic creature, none of the file's doc's exclusions. Must be called
// with the lock held.
func (w *World) guardsPreyLocked(g, c *NPC, now time.Time) bool {
	if c == g || c.Dead || c.Owner != 0 || c.Charm != nil || c.Dummy != NotDummy || c.NPCType&0x80 != 0 ||
		!w.npcsShareLocked(g, c) || c.SpawnOnly || c.contentHeld || c.QuestSpawn || c.challenge != nil || c.siege != nil ||
		c.reserve != nil || c.gukProtected || c.hiddenAt(now) {
		return false
	}
	body := uint32(c.ModelID)
	if len(w.playerModels) == 0 || body == 0 || body == SignpostBody || body == BlockerBody || w.playerModels[body] {
		return false // people and things, not creatures
	}
	if r, ruled := w.aggroRuleLocked(c); ruled && !r.Aggressive && !w.townHuntsLocked(g, c) {
		return false // a GM's peaceful
	}
	if w.townGuardLocked(c) {
		return false
	}
	own := w.npcFactionLocked(c)
	if guardFaction(own) || guardFaction(w.socialFactionLocked(c)) {
		return false
	}
	return !w.guardAllyLocked(c, w.socialFactionLocked(g), own)
}

// townHuntsLocked reports a creature guard g's town hunts whatever its aggro
// rule says (huntedByTown). Must be called with the lock held.
func (w *World) townHuntsLocked(g, c *NPC) bool {
	re := huntedByTown[GuardTown(w.socialFactionLocked(g))]
	return re != nil && re.MatchString(strings.TrimSpace(c.Name))
}

// A guard protects its faction and its town's people. An area-specific
// penalty for killing a citizen counts as membership even without an
// npcfaction row. A gain for killing a town enemy never does.
func (w *World) guardAllyLocked(n *NPC, faction, own string) bool {
	if own == faction || w.ofFactionLocked(n, faction) {
		return true
	}
	town := GuardTown(faction)
	if town == "" {
		return false
	}
	if DialogTown(own) == town || GuardTown(own) == town || w.ofFactionLocked(n, "Citizens of "+town) {
		return true
	}
	return DialogTown(w.socialFactionLocked(n)) == town
}

// Claim the fight without changing threat. guardHit is the existing
// per-fight flag shared by kill credit, corpse access and saved corpses.
func (w *World) guardClaimLocked(g, mob *NPC) {
	if mob.guardHit || mob.Dead || g.Dead || g.Owner != 0 || mob.Owner != 0 || !w.townGuardLocked(g) {
		return
	}
	mob.guardHit = true
	w.wakeNPCLocked(mob)
}

// Give idle wildlife a foe so its fight stays active during the approach.
// Leave an existing fight's threat order alone until the guard hits.
func (w *World) guardEngageLocked(g, mob *NPC) {
	w.addThreatLocked(g, mob.ServerID, 1)
	if g.CurrentEnemy == mob.ServerID && mob.CurrentEnemy == 0 && mob.HP > 0 {
		w.addThreatLocked(mob, g.ServerID, 1)
	}
}

// guardWatchSystem runs under the world lock.
func (w *World) guardWatchSystem(now time.Time) {
	if w.TickCount%aggroScanTicks != aggroScanPhase || w.npcSocial.gen == 0 || len(w.playerModels) == 0 || w.SpatialIndex == nil {
		return
	}
	w.syncGuardsLocked()
	if npcSetsCheck {
		w.checkGuardSetLocked()
	}
	var nearby []EntityID
	for id, g := range w.sets.guard.m {
		if g = w.setMember(w.sets.guard.m, id, g); g == nil {
			continue
		}
		if !w.guardFreeLocked(g, now) {
			continue
		}
		r := w.aggroRadiusLocked(g)
		var prey *NPC
		var near float32
		// The spatial index has half-open bounds. Pad the candidate
		// search only, then enforce the exact inclusive 3D radius.
		nearby = w.SpatialIndex.appendRadius(nearby[:0], g.X, g.Z, r+1)
		for _, id := range nearby {
			c := w.NPCs[id]
			if c == nil || c == g {
				continue
			}
			d := dist3(g.X, g.Y, g.Z, c.X, c.Y, c.Z)
			if d <= r && (prey == nil || d < near) && w.guardsPreyLocked(g, c, now) &&
				w.inSightLocked(g.World, g.X, g.Y, g.Z, c.X, c.Y, c.Z) {
				prey, near = c, d
			}
		}
		if prey != nil {
			w.guardEngageLocked(g, prey)
			if g.CurrentEnemy != prey.ServerID {
				continue
			}
			log.Printf("Guards: %s takes on %s, %.1f from it", g.Name, prey.Name, near)
		}
	}
}

// guardLeashLocked is the leash of npc's fight now: GuardLeash for a town
// guard fighting a creature, else 0 (its own). Must be called with the lock
// held.
func (w *World) guardLeashLocked(npc *NPC) float32 {
	if w.townGuardLocked(npc) && w.npcFoeLocked(npc) != nil {
		return GuardLeash
	}
	return 0
}

// npcFoeLocked is the NPC npc fights when it is no player and no pet: a
// guard's creature, or the guard a creature fights (the file's doc), alive
// and in its world; nil otherwise. Must be called with the lock held.
func (w *World) npcFoeLocked(npc *NPC) *NPC {
	foe := w.NPCs[npc.CurrentEnemy]
	if foe == nil || foe == npc || foe.Owner != 0 || foe.Dead || foe.Dummy != NotDummy || foe.World != npc.World {
		return nil
	}
	return foe
}

// npcFightNPCLocked is npc's fight with foe this tick, as with a player
// (aiSystem): the chase and the leash (chase.go), then its rounds
// (rounds.go): its swing to everyone who sees it, then its hits. A scripted
// fight's two (scriptedFoes: a trigger's spawn set on foe with casts by
// SetNPCOn, and since petition 1437 the NPC it was set on fighting it back, and
// either's summoned adds) fight by their whole class templates: their casts
// held as with a player, their out-of-reach casts while closing in, their
// specials after their rounds and their melee procs on their hits
// (classtemplate.go, creatureproc.go); any other two NPCs (a town's guard and a
// creature) by their melee alone.
func (w *World) npcFightNPCLocked(npc, foe *NPC, now time.Time) {
	w.guardClaimLocked(npc, foe)
	in, giveUp := w.chaseLocked(npc, foe.X, foe.Y, foe.Z, foe.VelX, foe.VelZ, now)
	if giveUp {
		w.giveUpLocked(npc)
		return
	}
	w.turnRoundLocked(npc, foe.ServerID) // its round goes on at a new enemy (rounds.go)
	byTemplate := npc.tmpl != nil && scriptedFoes(npc, foe)
	if !in {
		npc.loseDueHits(now) // closing in: no hit lands from out of reach
		if byTemplate {
			w.templateFarTurnLocked(npc, foe.ServerID, now) // its casts from afar (classtemplate.go)
		}
		return
	}
	if byTemplate {
		w.templateTurnLocked(npc, foe.ServerID, now) // its casts; its rounds go on beside one (classtemplate.go)
	}
	defer func() {
		if byTemplate && !npc.Dead && !foe.Dead && npc.CurrentEnemy == foe.ServerID {
			w.templateSpecialLocked(npc, foe.ServerID, now) // its special (classtemplate.go)
		}
	}()
	length, delay, fx, hits := npcRound(npc)
	if npc.RoundStart.IsZero() || !now.Before(npc.RoundStart.Add(length)) {
		next := npc.RoundStart.Add(length)
		if npc.RoundStart.IsZero() || npc.roundTurned || now.Sub(next) >= length {
			next = now
		}
		npc.RoundStart, npc.RoundHits, npc.roundTurned = next, 0, false
		w.npcSwingLocked(npc, foe.ServerID, uint32(delay/time.Millisecond), fx, now) // none while it casts
	}
	for npc.RoundHits < len(hits) && !now.Before(npc.RoundStart.Add(hits[npc.RoundHits])) {
		npc.RoundHits++
		if w.npcHitNPCLocked(npc, foe, now) {
			return
		}
		if byTemplate {
			w.cazicTouchOnSwingLocked(npc, foe.ServerID, now)
		}
	}
}

// npcHitNPCLocked is one of npc's hits on foe: a creature's roll on a
// creature (npcHitOnPet), its class template's, balanced for its level
// against foe's (npcHitLocked), an add's as its creature's at its share
// (summon.go), as foe's template takes it; foe's hate for npc, a guard's mark
// on it (guardHit), an enraged one's rampage (enrage.go), foe's heal at a hit
// (hitheal.go), a scripted fight's melee procs (creatureproc.go), and its
// death. It reports a kill.
func (w *World) npcHitNPCLocked(npc, foe *NPC, now time.Time) bool {
	src := npc.figures()
	n := npc.shared(w.npcHitLocked(src, foe.Level, src.meleeOut(npcHitOnPet(src, foe, meleeIntn))))
	if w.icetombQueenLocked(foe) != nil && npc.meleeFixed() > 0 {
		n = npc.meleeFixed()
	}
	n = w.icetombStackedLocked(npc, w.skyTwinsMeleeLocked(npc, foe.meleeTaken(n)))
	n = w.npcTakesAsLocked(foe, n, now, hitMelee) // nothing while held at 1 (deathhold.go)
	foe.HP = max(foe.HP-n, 0)
	npc.LastCombat = now
	w.guardClaimLocked(npc, foe)
	w.addThreatLocked(foe, npc.ServerID, n)
	if !w.townGuardLocked(npc) && foe.challenge == nil && foe.siege == nil {
		w.socialAssistLocked(foe, npc.ServerID)
	}
	log.Printf("Combat: %s hit %s for %d (HP %d/%d)", npc.Name, foe.Name, n, foe.HP, foe.MaxHP)
	npc.meleeLanded(n, now) // unreached.go
	w.rampageLocked(npc, foe.ServerID, n, now)
	if foe.HP > 0 {
		w.hitLandedLocked(foe, n, nil, npc.ServerID) // its heal at every hit, its ward's answer (hitheal.go, ward.go)
		return npc.tmpl != nil && scriptedFoes(npc, foe) && w.creatureProcOnNPCLocked(npc, foe, n, now)
	}
	foe.Effects = nil
	w.killNPC(foe)
	w.dropAggroLocked(foe.ServerID)
	log.Printf("Combat: %s killed by %s", foe.Name, npc.Name)
	w.killSaidLocked(npc, foe.Name) // its line at the kill (selfbuff.go)
	return true
}

// guardsKillLocked reports a kill that is the guards' (the file's doc).
func guardsKillLocked(npc *NPC) bool {
	return npc != nil && npc.guardHit
}

// GuardsKill reports whether the NPC's corpse, or its fight, is the guards'
// (the file's doc): a guard has engaged it since its fight began.
func (w *World) GuardsKill(id EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return guardsKillLocked(w.NPCs[id])
}
