package entity

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A creature's corpse and its return (F3 20261025-044229, the user's
// times):
//
//   - it lies where the creature fell for the corpse decay (world.corpse_decay,
//     3 minutes), unless it is emptied and closed first: a corpse whose loot
//     window is closed with nothing left on it, an empty one included, goes
//     at once (ClearCorpse, from handlers/loot.go);
//   - once it has gone it is in no one's view, and the creature comes back
//     on its spawn point its respawn time later (world.respawn_after, 60 s);
//   - a GM's /spawn leaves the world when its corpse goes;
//   - since 2026-11-14 (petition 5035) a lootable corpse still there at its
//     decay lies on to 20 minutes after the death as a copy left where it fell,
//     the creature going and coming back as above (corpselinger.go);
//   - since 2026-11-23 (a GM's Heirloom petition 2752) that is a raid's kill's
//     alone: outside a raid a lootable corpse lies 10 minutes as one corpse, its
//     creature down with it until it goes, an opening putting its 10 minutes back
//     at most ten times (corpsesolo.go).
//
// Until 2026-10-25 a corpse stayed in view 30 s and every creature came back
// 60 s after its death, looted or not.

// DefaultCorpseDecay is how long a corpse lies when nothing empties it, and
// DefaultRespawnAfter how long after it goes its creature comes back.
const (
	DefaultCorpseDecay  = 3 * time.Minute
	DefaultRespawnAfter = 60 * time.Second
)

// CorpseGoneFunc is told the creatures whose corpses decayed in a tick, with
// the world's lock let go (the loot windows open on them are closed).
type CorpseGoneFunc func(ids []EntityID)

// SetCorpseTimes sets the corpse decay and the respawn after it (a zero
// keeps the default), the respawn on every NPC already in the world too.
func (w *World) SetCorpseTimes(decay, respawnAfter time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if decay > 0 {
		w.corpseDecay = decay
	}
	if respawnAfter > 0 {
		w.respawnAfter = respawnAfter
	}
	for _, npc := range w.NPCs {
		npc.RespawnTime, npc.RespawnMax = w.respawnWindowLocked(npc.ServerID)
	}
}

// respawnTimeLocked is how long after its corpse goes the NPC comes back: the
// world's figure, or a GM's for its row (npcrespawn), the shortest of its window.
// Must be called with the lock held.
func (w *World) respawnTimeLocked(id EntityID) time.Duration {
	d, _ := w.respawnWindowLocked(id)
	return d
}

// respawnWindowLocked is respawnTimeLocked and the end of the GM's window for the
// row (npcrespawn.max_seconds; 0 none). Must be called with the lock held.
func (w *World) respawnWindowLocked(id EntityID) (time.Duration, time.Duration) {
	if r, ok := w.respawnRows[id]; ok {
		return r.Min, r.Max
	}
	return w.respawnAfter, 0
}

// LoadRespawnRules reads table npcrespawn into the world, at the start and at a
// change on the GM panel; it reports the rows read.
func (w *World) LoadRespawnRules(db *database.SQLiteDB) (int, error) {
	rows, err := db.NPCRespawnWindows()
	if err != nil {
		return 0, fmt.Errorf("npcrespawn: %w", err)
	}
	rules := make(map[EntityID]RespawnRule, len(rows))
	for id, r := range rows {
		rules[EntityID(id)] = RespawnRule{
			Min: time.Duration(r.Min * float64(time.Second)),
			Max: time.Duration(r.Max * float64(time.Second)),
		}
	}
	w.SetRespawnWindows(rules)
	return len(rules), nil
}

// SetRespawnRules puts a GM's fixed respawn times in force (SetRespawnWindows).
func (w *World) SetRespawnRules(rules map[EntityID]time.Duration) {
	ws := make(map[EntityID]RespawnRule, len(rules))
	for id, d := range rules {
		ws[id] = RespawnRule{Min: d}
	}
	w.SetRespawnWindows(ws)
}

// SetRespawnWindows puts a GM's respawn times in force, an NPC whose row lost its rule back
// on the world's figure. A corpse already gone waits the new time from when it went.
func (w *World) SetRespawnWindows(rules map[EntityID]RespawnRule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id := range w.respawnRows {
		if npc := w.NPCs[id]; npc != nil {
			npc.RespawnTime, npc.RespawnMax = w.respawnAfter, 0
		}
	}
	for id, r := range rules {
		if r.Max <= r.Min {
			r.Max = 0
			rules[id] = r
		}
	}
	w.respawnRows = rules
	for id, r := range rules {
		if npc := w.NPCs[id]; npc != nil {
			npc.RespawnTime, npc.RespawnMax = r.Min, r.Max
		}
	}
}

// CorpseTimes is the corpse decay and the respawn after it.
func (w *World) CorpseTimes() (decay, respawnAfter time.Duration) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.corpseDecay, w.respawnAfter
}

// OnCorpseGone sets the hook told which corpses decayed.
func (w *World) OnCorpseGone(fn CorpseGoneFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onCorpseGone = fn
}

// applyNPCSettingsLocked gives an NPC just made from its row the world's
// respawn time and wander radius, its balance, its class template,
// whether it stands out of the world and, one of the sea, its depth. Must be called with the lock held.
func (w *World) applyNPCSettingsLocked(npc *NPC) {
	npc.setHuntRhinoLevel(0)
	npc.RespawnTime, npc.RespawnMax = w.respawnWindowLocked(npc.ServerID)
	npc.RoamRadius = w.roamRadius
	w.applyBalanceLocked(npc)  // its hit points (balance.go)
	w.applyTemplateLocked(npc) // its name's class template (classtemplate.go)
	// out of the world, there for the spawns that copy it alone (spawnonly.go)
	npc.SpawnOnly = w.npcSpawnOnlyLocked(npc)
	npc.contentHeld = contentWants(npc)   // a locked pack's (contenthold.go)
	npc.Title = w.npcTitles[npc.ServerID] // a line over its name (npctitle.go)
	npc.TitleColor = w.npcTitleColors[npc.ServerID]
	npc.NoSelect = w.npcNoSelect[npc.ServerID]
	w.sinkLocked(npc) // a body of the sea, in it (seabody.go)
}

// corpseLies reports a dead NPC whose corpse is still where it fell at now:
// not emptied and closed, not decayed (its decay, the world's `decay` or its
// own, after its death).
func (n *NPC) corpseLies(now time.Time, decay time.Duration) bool {
	return n.Dead && !n.DeathTime.IsZero() && n.CorpseGone.IsZero() && now.Before(n.corpseEnds(decay))
}

// corpseEnds is when the NPC's corpse decays: its decay after its death, or later while
// its raid's loot holds it (HoldCorpse).
func (n *NPC) corpseEnds(decay time.Duration) time.Time {
	end := n.DeathTime.Add(n.decayOf(decay))
	if n.corpseHeld.After(end) {
		return n.corpseHeld
	}
	return end
}

// HoldCorpse keeps the corpse of the death died lying until at least until (a raid's
// rolls and its winners' five minutes, handlers/raidloot.go, then its decay as it would
// have from then): its creature comes back that much later. A corpse of another death, or
// gone already, is left alone; it reports whether it holds.
func (w *World) HoldCorpse(id EntityID, died, until time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	if !ok || !npc.DeathTime.Equal(died) || !npc.corpseLies(time.Now(), w.corpseDecay) {
		return false
	}
	if until.After(npc.corpseHeld) {
		npc.corpseHeld = until
	}
	return true
}

// RefreshCorpse is a corpse of the death died opened by a looter. Under the rule outside a
// raid (corpsesolo.go: a GM's Heirloom petition 2752) its decay goes back to its full 10
// minutes from now, at most world.corpse_checks_max times a death (false once they are
// spent). A raid's kill's corpse lies at least the corpse decay (world.corpse_decay, 3
// minutes) from now, as a corpse checked did on Live (Heirloom petition 2590: "checking
// body doesnt refresh timer like it should"): a corpse opened near its end (one lingering
// to 20 minutes, corpselinger.go, or an instance's, which goes at 3) is not taken from
// under its looter. A hold (HoldCorpse) carried to the copy a lingering corpse leaves,
// and over a keep restart; it reports whether it holds.
func (w *World) RefreshCorpse(id EntityID, died time.Time) bool {
	w.mu.Lock()
	d := w.corpseDecay
	if npc := w.NPCs[id]; npc != nil && npc.soloDecay > 0 && npc.DeathTime.Equal(died) &&
		npc.corpseLies(time.Now(), d) {
		if npc.corpseChecks >= w.corpseChecksMax {
			w.mu.Unlock()
			return false // its resets spent: it decays as it stands
		}
		npc.corpseChecks++
		d = npc.soloDecay
		log.Printf("Corpse: '%s' (entity ID=%d) opened: decays in %v (reset %d of %d)", npc.Name, npc.ServerID, d,
			npc.corpseChecks, w.corpseChecksMax)
	}
	w.mu.Unlock()
	return w.HoldCorpse(id, died, time.Now().Add(d))
}

// decayOf is how long the NPC's corpse lies: its own CorpseDecay (a pet's,
// pet.go), else the world's; a creature's pet's at most petCorpseTime.
func (n *NPC) decayOf(world time.Duration) time.Duration {
	if n.withMaster {
		return petDismissedLies // died with its master: its death played, then gone (masterdeath.go)
	}
	d := n.lootDecayOf(world)
	if n.petBody() && d > petCorpseTime {
		return petCorpseTime
	}
	return d
}

// petBody reports a creature's pet's corpse, or a summon's add's: one of nothing (CorpseOfNothing), which went
// as late as a lootable one did while no one could loot it (Heirloom petition 4347, 2026-12-10: "when you kill
// the pet of an NPC its corpse doesnt rot for several minutes and you are unable to loot it ... they should
// really just despawn when they die"; the kobold augurs' Primal Spirits lay three minutes). Its body goes as a
// player's pet's does; when it comes back is as it was (respawnFrom).
func (n *NPC) petBody() bool {
	return n.masterPet || n.add != nil
}

// respawnFrom is when the NPC's time to come back counts from: its corpse's going, but a pet's body cut short
// (petBody) counts from when its corpse would have gone before, so it comes back no sooner.
func (n *NPC) respawnFrom(world time.Duration) time.Time {
	from := n.CorpseGone
	if from.IsZero() {
		from = n.corpseEnds(world)
	}
	if n.petBody() && !n.withMaster && !n.DeathTime.IsZero() {
		was := n.DeathTime.Add(n.lootDecayOf(world))
		if n.corpseHeld.After(was) {
			was = n.corpseHeld
		}
		if was.After(from) {
			from = was
		}
	}
	return from
}

// lootDecayOf is how long a corpse lies that may be looted: its own CorpseDecay, the solo rule's, else the
// world's.
func (n *NPC) lootDecayOf(world time.Duration) time.Duration {
	if n.CorpseDecay > 0 {
		return n.CorpseDecay
	}
	if n.soloDecay > 0 {
		return n.soloDecay // the rule outside a raid (corpsesolo.go)
	}
	return world
}

// CorpseLies reports whether the NPC's corpse is there to loot now, and the
// death it is the corpse of.
func (w *World) CorpseLies(id EntityID) (died time.Time, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc, found := w.NPCs[id]
	if !found || npc.corpseLeft || !npc.corpseLies(time.Now(), w.corpseDecay) {
		return time.Time{}, false // a corpse just left is the loot's once it has moved (corpselinger.go)
	}
	return npc.DeathTime, true
}

// ClearCorpse takes the corpse of the death died away now (its loot window
// closed with nothing left on it): it leaves every view at the next
// visibility round, and the creature's respawn time runs from now. A corpse
// of another death, or one gone already, is left alone. It reports whether
// the corpse went.
func (w *World) ClearCorpse(id EntityID, died time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	now := time.Now()
	if !ok || !npc.DeathTime.Equal(died) || !npc.corpseLies(now, w.corpseDecay) {
		return false
	}
	npc.CorpseGone = now
	log.Printf("Corpse: '%s' (entity ID=%d) emptied and closed; back in %v", npc.Name, npc.ServerID, npc.respawnDue())
	return true
}

// corpseSystem is the corpses' decay and the creatures' return: a corpse
// whose decay is up goes (its time noted, the hook told after the tick), a
// GM's spawn with it, and a creature whose corpse went its respawn time ago
// comes back on its spawn point. Every tick, over the dead (the corpses' set,
// npcsets.go); must be called with the lock held.
func (w *World) corpseSystem(now time.Time) []EntityID {
	w.syncNPCSetsLocked()
	if npcSetsCheck {
		w.checkNPCSetLocked("corpse", &w.sets.corpse, corpseQuiet)
	}
	var gone []EntityID
	for id, npc := range w.sets.corpse.m {
		if npc = w.setMember(w.sets.corpse.m, id, npc); npc == nil {
			continue
		}
		if !npc.Dead {
			delete(w.sets.corpse.m, id) // alive again
			continue
		}
		if npc.DeathTime.IsZero() {
			continue
		}
		if npc.CorpseGone.IsZero() {
			if npc.corpseLies(now, w.corpseDecay) {
				continue
			}
			// a lootable corpse lies on to its linger (corpselinger.go): a copy's in
			// place, a row's creature's as a copy left where it fell, the creature
			// going as its corpse would have gone and coming back as it would have
			if w.lingersLocked(npc) {
				if npc.Temporary {
					npc.CorpseDecay = w.corpseLinger
					continue
				}
				w.leaveCorpseLocked(npc)
				npc.CorpseGone = npc.corpseEnds(w.corpseDecay)
			} else {
				npc.CorpseGone = npc.corpseEnds(w.corpseDecay)
				gone = append(gone, npc.ServerID)
			}
		}
		// A GM's /spawn leaves once its corpse is gone (devspawn.go).
		if npc.Temporary {
			w.removeNPCLocked(npc)
			log.Printf("CorpseSystem: removed spawned NPC '%s' (entity ID=%d)", npc.Name, npc.ServerID)
			continue
		}
		if now.Sub(npc.respawnFrom(w.corpseDecay)) < npc.respawnDue() || npc.GMHeld || now.Before(npc.returnHeld) {
			continue // a GM's Kill Spawner holds it (gmchannel.go), or a trigger's hide (HoldDeadNPCsIn)
		}
		if w.companionAwaitsOwnerLocked(npc) {
			continue // a creature's own pet comes back with its owner, not before it (companion.go)
		}
		w.respawnNPCLocked(npc)
		if w.offHoursLocked(npc, now) {
			npc.offHours = true // back outside its time of day: held until it (npctime.go)
		}
		log.Printf("CorpseSystem: respawned NPC '%s' (entity ID=%d)", npc.Name, npc.ServerID)
	}
	w.sets.corpse.tidy()
	return gone
}

// respawnNPCLocked brings an NPC back alive on its spawn point, at full
// health, out of any fight, standing. Must be called with the lock held.
func (w *World) respawnNPCLocked(npc *NPC) {
	oldX, oldZ := npc.X, npc.Z
	// one that died as a charmed pet comes back itself, in its own world
	// (charm.go)
	npc.World = w.unCharmLocked(npc)
	if npc.charmDied { // it died charmed: let go at its death, it comes back in its own world (charm.go)
		npc.World, npc.charmDied = npc.charmHome, false
	}
	if npc.Dead {
		// a new spawn: a were's infection ready again (werecrit.go)
		npc.wereReady, npc.spawnGen = time.Time{}, npc.spawnGen+1
		npc.lootSeed = 0           // a new spawn's loot (spawnloot.go)
		npc.pickedAt = time.Time{} // a new spawn's pockets full again (workbookmore.go; petition 2447)
		// a camp's spawn back from a death pops one of its kinds (campspawn.go)
		w.campRekindLocked(npc, time.Now())
		// a placeholder pops its rare, or is itself again (npcrare.go)
		w.rareRekindLocked(npc, time.Now())
		if npc.setHuntRhinoLevel(0) {
			w.applyBalanceLocked(npc)
		}
		w.rollLevelLocked(npc) // a camp's creature draws its level for this life (levelroll.go)
		// and what it carries of its row's weapons and shield this life (heldgear.go),
		// and over that what its spawn's loot holds, out of view until it is rolled
		// (spawnlook.go)
		if rolled := w.armSpawnLocked(npc); rolled || w.heldOpenLocked(npc) != 0 {
			w.askSpawnLootLocked(npc, true)
		}
	}
	npc.X = npc.SpawnX
	npc.Y = npc.SpawnY
	npc.Z = npc.SpawnZ
	npc.Facing = npc.SpawnFacing
	npc.Effects = nil
	npc.dropEffectMaxHP() // a released charm's raise gone with its effects (pet.go)
	npc.HP = npc.MaxHP
	npc.Dead = false
	if npc.contentHeld = contentWants(npc); npc.contentHeld {
		delete(w.contentPending, npc.ServerID) // its pack locked while it lay dead (contenthold.go)
	}
	npc.DeathTime = time.Time{}
	npc.CorpseGone = time.Time{}
	npc.returnHeld = time.Time{}
	npc.corpseHeld = time.Time{}
	npc.soloDecay, npc.corpseChecks = 0, 0 // a new life (corpsesolo.go)
	// a new life's clock out of a fight (npcregen.go)
	npc.regenAt, npc.healing = time.Time{}, false
	npc.Threats = nil
	npc.resetKillCreditLocked()
	forgetHate(npc) // and its hate's holders (hcrules.go)
	npc.CurrentEnemy = 0
	npc.guardHit = false   // a new life (guards.go)
	npc.portBound = false  // and free of a bind (port.go)
	npc.withMaster = false // and its own (masterdeath.go)
	npc.masterPet = false  // read again at its next death (masterdeath.go)
	npc.swimming = false   // on its spawn (water.go)
	npc.stopMoving()
	npc.roam = roamState{}
	npc.path = pathState{}
	// and no chase: a creature killed in a fight kept its chase (its start,
	// on), so once back it was sent "home" to where that fight began and
	// stood there, and its next fight's leash and way home were that place's
	// again (Heirloom petition 2555, Matonxxsk: "charmed a raging rhino on
	// merc enc , RR broke free n was killed now RR runs back to where died
	// and stands there")
	npc.chase = chaseState{}
	w.SpatialIndex.Update(npc.ServerID, oldX, oldZ, npc.SpawnX, npc.SpawnZ)
	w.wakeNPCLocked(npc)        // a new life: its last fight put away, its calm counted (npcsets.go)
	w.companionsBackLocked(npc) // the pets that went with it, back with it (companion.go)
	// and the pets it summons, made for its new life (creaturepets.go)
	w.creaturePetsForLocked(npc, time.Now())
}

// runCorpsesGone tells the hooks which corpses were left as copies (corpselinger.go)
// and which decayed, the lock let go.
func (w *World) runCorpsesGone(gone []EntityID) {
	w.runCorpsesLeft()
	if len(gone) == 0 {
		return
	}
	w.mu.RLock()
	fn := w.onCorpseGone
	w.mu.RUnlock()
	if fn != nil {
		fn(gone)
	}
}
