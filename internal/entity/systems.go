package entity

import (
	"log"
	"math"
	"time"

	"github.com/eqoa/server/internal/session"
)

// Swimming animation byte values from the client (C# AnimationState enum).
// The client sends these in position updates (byte 35) when the player is in water.
const (
	AnimSwimFast       = 0x0C
	AnimSwimSlow       = 0x0D
	AnimSwimRightPunch = 0x2C
)

// Tick runs one game tick: increments counter, then runs all systems.
// Called from the network tick goroutine. Acquires the world lock for the
// full duration so that handler goroutines are serialized against the tick;
// the players whose respawn came due are then handed to the respawn hook
// with the lock let go (respawn.go).
func (w *World) Tick(now time.Time) {
	var after afterLock
	w.tickLocked(now, &after)
	w.ticks.mark(tsAfterLock) // unlocking and returning from tickLocked
	w.runAfterLock(now, &after)
}

// tickLocked is the tick's systems under the world lock. Before it lets go it
// fills after (when not nil) with the work after the lock (afterlock.go): the
// players whose respawn came due, those a gate sends home, the creatures whose
// corpses decayed, and every other queue a hook hears with the lock let go.
func (w *World) tickLocked(now time.Time, after *afterLock) {
	asked := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	// each system a lap of the tick timer's (ticktime.go)
	t := &w.ticks
	t.start(asked)
	t.mark(tsLockWait)

	w.TickCount++

	w.aggroSystem(now)      // a creature's first move (aggro.go)
	w.questWaitSystem(now)  // the quests' attackers whose wait is over (questwait.go)
	w.werehunterSystem(now) // werehunters seeing through were forms (werehunter.go)
	t.mark(tsAggro)
	w.guardWatchSystem(now) // the town guards on creatures hitting players before them (guards.go)
	w.doorWardSystem(now)   // doors' wards up while their guardians live (doorwards.go)
	t.mark(tsGuards)
	w.critLandSystem(now) // the specials' hits, before the turns a hit may wait on (critswing.go)
	w.aiSystem(now)
	t.mark(tsAI)
	w.templateSystem(now) // templated NPCs' casts landing (classtemplate.go)
	w.kinHealSystem(now)  // healers' heals of their kin out of their own fights (kinheal.go)
	w.addsSystem(now)     // the adds creatures' summons called, to their fights (summon.go)
	t.mark(tsTemplates)
	w.homeSystem(now)
	t.mark(tsHome)
	w.attackSystem(now)
	t.mark(tsAttack)
	w.petSystem(now)
	w.sidePetSystem(now)      // the animals beside the pets (stackcharm.go)
	w.mercSystem(now)         // the mercenaries (merc.go)
	w.familiarSystem(now)     // the familiars (familiar.go)
	w.totemSystem(now)        // the totems (totem.go)
	w.monkeySystem(now)       // the Barrel of Monkeys' monkeys (monkeys.go)
	w.plushieSystem(now)      // the Pegasus Plushies' winged horses (plushie.go)
	w.gustSystem(now)         // the Gusts of the Binding an Elemental weapons (gust.go)
	w.snowLauncherSystem(now) // the Automatic Snowball Launchers (snowlauncher.go)
	w.snowBossSystem(now)     // the Giant Snowman (snowboss.go)
	w.uiToldSystem(now)       // the mercs and the group search's standing told (uitold.go)
	t.mark(tsPets)
	w.duelSystem(now)        // duels' invitations and ends (duel.go)
	w.genieSystem(now)       // the lamps' genies and their windows (genie.go)
	w.portalSystem(now)      // the Summoning Portals' time (summonportal.go)
	w.metalMoogieSystem(now) // Mr. Moogie's challenge (metalmoogie.go)
	w.reserveSystem(now)     // woken creatures kept for their parties (reserve.go)
	w.bufferSystem(now)      // Buffer's casts landing (buffer.go)
	w.ctfSystem(now)         // capture the flag's queue and match (ctf.go)
	w.dungeonsSystem(now)    // the dungeons: who may stand in each instance, the empty ones closed (dungeons.go)
	w.encounterSystem(now)   // the instances' scripted fights (mythicnagafen.go)
	w.homesSystem(now)       // the homes: who may stand in each, the yards' edges (homes.go)
	w.readySystem(now)       // the groups' ready checks' ends (readycheck.go)
	w.rareCycleSystem(now)   // the NPCs only sometimes there (npcrarecycle.go)
	w.npcTimeSystem(now)     // the NPCs only by day or by night (npctime.go)
	t.mark(tsDuels)
	gates := w.castSystem(now)
	t.mark(tsCasts)
	w.effectSystem(now)
	t.mark(tsEffects)
	w.consumableSystem(now)
	t.mark(tsConsumables)
	w.potionSystem(now)
	t.mark(tsPotions)
	gone := w.corpseSystem(now)
	gone = append(gone, w.takeRaidCorpsesLocked()...)
	w.creaturePetsSystem(now) // the pets creatures summon (creaturepets.go)
	t.mark(tsCorpses)
	w.roamSystem(now)
	t.mark(tsRoam)
	w.pathSystem(now)
	w.tourSystem(now) // the NPCs' tours (npctour.go)
	t.mark(tsPaths)
	// A player due to rise this tick is still dead for this regen pulse.
	w.regenSystem(now)
	t.mark(tsRegen)
	due := w.playerRespawnSystem(now)
	t.mark(tsRespawns)
	w.vampireSunSystem(now) // after the regen, as the reference server's (vampire.go)
	t.mark(tsVampires)
	w.weatherSystem(now) // the regional weather, once a second (weather.go)
	w.newYearSystem(now) // the countdown to a new year, as each hour begins (newyear.go)
	t.mark(tsWeather)
	w.npcRegenSystem(now) // creatures out of a fight (npcregen.go)
	t.mark(tsNPCRegen)
	w.breathSystem(now)
	w.hazardSystem(now)      // hazards.go
	w.placeTextSystem()      // placetexts.go
	w.lavaSystem(now)        // lava.go
	w.wearFlushSystem()      // worn items' wear written and told (durability.go)
	w.kickZoneSystem(now)    // kickzone.go
	w.groundCloudSystem(now) // groundcloud.go
	t.mark(tsBreath)
	w.silentAirSystem(now)                         // movecheck.go
	gates = append(gates, w.skyFallSystem(now)...) // a fall off the Plane of Sky's islands, home (skyfall.go)
	t.mark(tsSilentAir)
	w.stateSyncSystem()
	t.mark(tsStateSync)
	w.entityChannelSyncSystem()
	t.mark(tsEntityChannels)
	w.statChannelSyncSystem()
	t.mark(tsStatChannels)
	w.buffChannelSyncSystem()
	t.mark(tsBuffChannels)
	w.guildAnnounceSystem()
	t.mark(tsGuildAnnounce)
	// the view's records with the channels' pass's parts of the entities:
	// nothing since that pass changes an entity (chancache.go's "The view's
	// pass"); a system that does, put here, makes this nil
	w.visibilityPassLocked(&w.chanCache)
	w.capesSyncSystem()      // the capes on this tick's slots, to the clients that draw them (capes.go)
	w.petDyesSyncSystem()    // the dyed pets on this tick's slots, to the clients that draw them (petdyes.go)
	w.questHeadMarksSystem() // the quest marks over the NPCs on this tick's slots (questheadmarks.go)
	t.mark(tsVisibility)
	w.groupSyncSystem()
	w.autoGroupSystem(now) // the auto-group queue's invitations (autogroup.go)
	t.mark(tsGroupSync)
	w.powerSyncSystem()
	w.raidRosterSystem()
	w.raidStateSystem()     // the raid's state to the clients that show it, the claims swept (raidrules.go)
	w.petEffectsSystem(now) // the pet's effects, to the clients that draw them (peteffects.go)
	// the members' effects, to the clients that draw them (groupeffects.go)
	w.groupEffectsSystem(now)
	w.npcDebuffsSystem(now) // the player's effects on creatures, under their plates (npcdebuffs.go)
	w.buffWindowSystem(now) // the buff window's set, to the clients that draw it (buffwindow.go)
	w.dpsMeterSystem(now)   // the damage meters' fights, to the clients that draw them (dpsmeter.go)
	w.statFiguresSystem()   // the offence and defence figures, to the stat windows open (statfigures.go)
	w.factionTrackSystem()  // a followed faction's standing, to the clients that track one (factiontrack.go)
	t.mark(tsPowerSync)
	w.tickSeenLocked()
	if after != nil {
		after.due, after.gates, after.gone = due, gates, gone
		w.takeAfterLocked(now, after)
	}
}

// aiSystem runs every aggro'd NPC's melee in rounds, as the reference server's
// (rounds.go): its swing at its current enemy when a round begins, then the
// round's hits. Out of its reach it runs at its enemy, and past its leash it
// gives up and goes home (chase.go); it drops an enemy that is gone or dead,
// and its round goes on at a new enemy. Every tick, over the NPCs of the fights'
// set (npcsets.go); must be called with the lock held.
func (w *World) aiSystem(now time.Time) {
	type fight struct {
		npc   *NPC
		enemy *Player
	}
	var fights []fight
	var dummies []*NPC
	var petFights [][2]*NPC // a creature and the pet it fights (pet.go)
	var npcFights [][2]*NPC // a guard and its creature, either way (guards.go)
	var phased []*NPC       // templated NPCs in a fight: their summons and enrage (summon.go)

	// only the NPCs with a fight, or a fight's end, to see to: a pet fights in
	// petSystem (pet.go), and every other NPC has nothing (npcsets.go)
	w.syncNPCSetsLocked()
	if npcSetsCheck {
		w.checkNPCSetLocked("fight", &w.sets.ai, aiQuiet)
	}
	for id, npc := range w.sets.ai.m {
		if npc = w.setMember(w.sets.ai.m, id, npc); npc == nil {
			continue
		}
		if npc.CopyOf == gukAssassinRow && npc.CurrentEnemy != 0 {
			if f := w.assassinFightLocked(npc, now); f != nil && !f.reveal.IsZero() {
				continue
			}
		}
		if npc.CopyOf == chareekRow && npc.CurrentEnemy != 0 && w.isChareekLocked(npc) {
			w.stepChareekLocked(npc)
		}
		if npc.CopyOf == hoptorRow && npc.CurrentEnemy != 0 && w.isHoptorLocked(npc) && npc.fight().hoptor == nil {
			w.openHoptorLocked(npc)
		}
		if npc.tfight != nil && npc.tfight.hoptor != nil && w.hoptorWaitLocked(npc) {
			continue
		}
		if aiQuiet(npc) {
			delete(w.sets.ai.m, id) // nothing to do for it until its next fight
			continue
		}
		if npc.Dummy != NotDummy {
			if npc.DummyTarget != 0 {
				dummies = append(dummies, npc) // its own target and hits (dummy.go)
			}
			continue
		}
		if npc.CurrentEnemy == 0 || npc.Dead {
			if !npc.RoundStart.IsZero() {
				npc.endRound()
			}
			if !npc.Dead {
				npc.guardHit = false // its fight is over: the next is no one's yet (guards.go)
			}
			npc.endTemplateFight() // its next fight starts its template's clocks (classtemplate.go)
			if npc.chase.on && !npc.Dead {
				w.goHomeLocked(npc) // its fight is over: back where it began (chase.go)
			}
			continue
		}
		if npc.shutakiMist || npc.gukPaused(now) || npc.heldNow(now) || w.icetombHoldsLocked(npc, now) {
			// held at 1 hit point: frozen where it stands, nothing of its own done (deathhold.go)
			npc.stopMoving()
			npc.loseDueHits(now)
			continue
		}
		if npc.mythic != nil && w.mythicHoldsLocked(npc, now) || npc.skyTwinsHolds() {
			// a scripted fight's boss shielded at a gate, or round his breath's impact; a Sky Twin gone
			// home at 75% (skytwinssides.go): no swing, his hate kept (mythicnagafen.go)
			npc.stopMoving()
			npc.loseDueHits(now)
			continue
		}
		if npc.tmpl != nil && (len(npc.tmpl.summons) > 0 || npc.tmpl.enrage != nil || npc.tmpl.lastStand != nil || npc.tmpl.ward != nil ||
			len(npc.tmpl.selfBuffs) > 0 || len(npc.tmpl.moments) > 0 || len(npc.tmpl.thresholdHeals) > 0) {
			phased = append(phased, npc)
		}

		// Validate enemy is still a living player in world
		enemy, ok := w.Players[npc.CurrentEnemy]
		if !ok {
			if pet := w.petEnemyLocked(npc); pet != nil {
				petFights = append(petFights, [2]*NPC{npc, pet})
				continue
			}
			if foe := w.npcFoeLocked(npc); foe != nil {
				npcFights = append(npcFights, [2]*NPC{npc, foe})
				continue
			}
			npc.Threats = nil
			npc.CurrentEnemy = 0
			npc.endRound()
			continue
		}

		// Drop aggro on a corpse. Without this the NPC keeps "killing" a
		// player who is already at 0 HP: every pass re-sent CastingCombat +
		// DamageIndication + CharacterDied, forever, all of them reliable.
		// Observed on the PS2 as ~40 reliable messages/second that the client
		// could not drain — it stopped acking and the game appeared to freeze.
		if enemy.IsDead() {
			npc.Threats = nil
			npc.CurrentEnemy = 0
			npc.endRound()
			continue
		}

		// Out of its reach it runs at its enemy; past its leash, or with
		// its enemy far off or in another world, it gives up and goes home
		// (chase.go). Until 2026-10-25 an enemy more than 10 off was dropped
		// at once and the NPC never moved (F3 20261025-165533).
		npc.chase.forRoute(enemy.ServerID)
		var in, giveUp bool
		if w.skyTwinsFallenLocked(npc, enemy) {
			in, giveUp = w.skyTwinsChaseFallLocked(npc, enemy, now) // never off its isle (skytwinsfall.go)
		} else {
			in, giveUp = w.chaseLocked(npc, enemy.X, enemy.Y, enemy.Z, enemy.VelX, enemy.VelZ, now)
		}
		if giveUp || !w.npcSharesLocked(npc, enemy) {
			w.giveUpLocked(npc)
			continue
		}
		in = in && !flownOutOfReach(npc, enemy) // its reach is across the ground (fly.go)

		w.turnRoundLocked(npc, enemy.ServerID) // its round goes on at a new enemy (rounds.go)
		if !in {
			npc.loseDueHits(now) // closing in: no hit lands from out of reach
			if npc.tmpl != nil {
				w.templateFarTurnLocked(npc, enemy.ServerID, now) // its casts from afar (classtemplate.go)
			}
			continue
		}
		fights = append(fights, fight{npc: npc, enemy: enemy})
	}
	w.sets.ai.tidy()

	// a summon's adds and an enrage after the checks, so a fight dropped this
	// turn calls none, and before the rounds, which the adds join
	for _, npc := range phased {
		if !npc.Dead && npc.CurrentEnemy != 0 {
			w.templatePhasesLocked(npc, now)
		}
	}

	// The rounds after the checks: a player one NPC kills is off every
	// NPC's list (playerDiedLocked) before the next one swings.
	for _, f := range fights {
		npc, enemy := f.npc, f.enemy
		if enemy.IsDead() || npc.CurrentEnemy != enemy.ServerID {
			continue
		}
		if npc.tmpl != nil {
			w.templateTurnLocked(npc, enemy.ServerID, now) // its casts; its rounds go on beside one (classtemplate.go)
		}
		w.npcRoundLocked(npc, enemy, now, func() bool {
			w.npcAttackPlayer(npc, enemy.ServerID, now)
			return enemy.IsDead() || npc.CurrentEnemy != enemy.ServerID
		})
		if npc.tmpl != nil && !enemy.IsDead() && npc.CurrentEnemy == enemy.ServerID {
			w.templateSpecialLocked(npc, enemy.ServerID, now) // its kick (classtemplate.go)
		}
	}
	for _, f := range petFights {
		if npc, pet := f[0], f[1]; !npc.Dead && !pet.Dead && npc.CurrentEnemy == pet.ServerID {
			w.npcFightPetLocked(npc, pet, now)
		}
	}
	for _, f := range npcFights {
		if npc, foe := f[0], f[1]; !npc.Dead && !foe.Dead && npc.CurrentEnemy == foe.ServerID {
			w.npcFightNPCLocked(npc, foe, now)
		}
	}
	for _, npc := range dummies {
		w.dummyFightLocked(npc, now)
	}
}

// npcAttackPlayer is one of an NPC's hits on a player (a round's swing is
// npcRoundLocked's): the damage, its 0x00DB to the player, and a death.
// Must be called with lock held.
func (w *World) npcAttackPlayer(npc *NPC, playerID EntityID, now time.Time) {
	player, ok := w.Players[playerID]
	if !ok {
		return
	}
	w.npcMeleeOnPlayerLocked(npc, player, 100, false, now)
}

// damagePlayerFromNPCLocked applies the final damage after mitigation and
// records the HP actually lost, including a hit on a secondary target.
func (w *World) damagePlayerFromNPCLocked(npc *NPC, player *Player, damage int) {
	before := player.HP
	player.HP = max(before-damage, 0)
	w.notePetDamageLocked(player, npc, before-player.HP)
}

// npcMeleeOnPlayerLocked is one melee hit of the NPC's on the player (npcAttackPlayer's), at pct
// percent of its figure (100: as it is); ramp marks an area rampage's hit (arearampage.go), which
// rampages no further (an enrage's share on the second of its list is its round's alone). Must be
// called with the lock held.
func (w *World) npcMeleeOnPlayerLocked(npc *NPC, player *Player, pct int, ramp bool, now time.Time) {
	playerID := player.ServerID
	// Never attack a corpse — see the aggro guard in aiSystem. Repeated here
	// so any future caller inherits it rather than re-opening the loop.
	if player.IsDead() {
		return
	}
	if w.npcHitApartLocked(npc, player.World, player.X, player.Y, player.Z) {
		return // across the water's edge (water.go)
	}

	// The reference server's roll on the player's AC, AGI and archetype (defence.go),
	// as its class template makes it (classtemplate.go), then the balance's
	// (balance.go: its level's, its con's and the player's class's); an add's
	// as its creature's at its share (summon.go)
	src := npc.figures()
	sn := w.formulaSnap() // one file and mode for the whole hit
	roll := npcMeleeRollOn(src, player)
	vary := 0 // the variance left for the end (meleevary.go)
	if sn.live(srcNPC, dkMelee) && npc.meleeFixed() == 0 {
		vary, roll.VaryPct = roll.VaryPct, 0
	}
	raw := npcMeleeOf(roll, src, player, meleeIntn)
	damage := npc.shared(w.npcHitPlayerLocked(src, player, raw))
	// a template's fixed melee with a least hit (melee_min) is the figure the
	// formula and the mitigation start from; with none it is put in after them
	fixed, least := npc.meleeFixed(), npc.meleeMin()
	if fixed > 0 && least > 0 {
		damage = fixed
	}
	// the operator's formula (dmgformula.go: npc_melee) stands before the
	// mitigation: live, its figure takes the built-in's place and the
	// mitigation is taken off it, once; in shadow the built-in goes on and
	// the formula's figure is put through the mitigation as it stood before
	// this hit, as a preview that spends nothing (formulaFinish)
	pre := damage
	damage, rec := w.formulaBeginOn(sn, damage, &dmgIn{src: srcNPC, kind: dkMelee, an: npc, dp: player, raw: raw,
		noAC: src.k1000Melee(), stage: dmgStage{on: true, formulaBefore: true, pre: pre}})
	// the player's AC and level under K1000 (k1000.go), once, on whichever
	// figure stands: the roll and the formula had none
	share := k1000Share(src, npc, player)
	damage = k1000Out(damage, share*variance(vary, damage, meleeIntn)) // rounded once
	rec.scale(share)
	damage, mit := w.mitigateSnapLocked(player, damage, now) // workbook.go: a mitigation's share off
	w.formulaFinish(rec, damage, mit)
	if fixed > 0 && least == 0 {
		damage = fixed // its template's fixed melee (melee_fixed): that figure, through any armour, not rolled
	}
	damage = max(damage, least) // its template's least hit (melee_min), whatever the formula and the mitigation left
	damage = w.icetombStackedLocked(npc, w.skyTwinsMeleeLocked(npc, damage))
	damage = w.gukMeleeLocked(npc, damage, now)
	damage = rampagePct(damage, pct) // an area rampage's share (arearampage.go)
	// an enrage's rampage goes by the hit before this player's incoming
	// mitigation (workbook.go): its second foe's own is taken off its hit
	whole := damage
	damage = w.mitigateIncomingLocked(player, damage, now)
	w.damagePlayerFromNPCLocked(npc, player, damage)
	w.wearArmourLocked(player, damage)  // its worn items wear (durability.go)
	w.contactPlayerLocked(player)       // what ends at a hit (workbook.go)
	w.breakInvisLocked(player, "a hit") // invis.go: every invisibility, whatever gave it
	player.LastCombatTime = now
	npc.meleeLanded(damage, now) // unreached.go
	if !ramp {
		w.rampageLocked(npc, playerID, whole, now) // an enraged creature's share on the second of its list (enrage.go)
	}

	// Find player session to send feedback
	sess := w.findSessionByEntityIDLocked(playerID)
	if sess == nil {
		return
	}

	// The hit's figure on the player (source=NPC, target=player); the
	// round's swing (0x00B1) went out at its start, to everyone near
	npcObjectID := w.objectIDForEntityLocked(sess, npc.ServerID)
	w.sendDamageIndication(sess, npcObjectID, -damage, sess.PlayerObjectID(), 0) // the creature's on the player: untagged

	log.Printf("Combat: NPC '%s' hit player %s for %d damage (HP: %d/%d) %.2f off, reach %.2f",
		npc.Name, sess.RemoteAddr(), damage, player.HP, player.MaxHP,
		dist3(npc.X, npc.Y, npc.Z, player.X, player.Y, player.Z), npcReach(npc))

	// Check for player death; a GM's #testmode keeps it standing at 1 HP, and
	// the hit's proc and shields go on as for any hit (petition 1274: Lord
	// Nagafen's proc never rolled on a GM held at 1 HP)
	if player.HP <= 0 {
		w.playerDiedLocked(sess, player, now)
		if player.IsDead() {
			log.Printf("Combat: player %s has died!", sess.RemoteAddr())
			w.killSaidLocked(npc, player.Name) // its line at the kill (selfbuff.go)
			return
		}
	}
	if w.creatureProcLocked(sess, player, npc, now) { // a template's melee proc (creatureshield.go)
		return
	}
	if w.playerShieldsLocked(sess, player, npc, now) { // its damage shield and defensive procs (dshield.go)
		return
	}
	w.defenceProcsLocked(sess, player, npc, now)
}

// defenceProcsLocked is what a creature's melee hit on a player sets off of
// the player's own besides its shields: its defensive proc heals (Spirit
// Shield's, Crusader's Aura's: workbook.go) and spell procs (workbookmore.go).
// Every melee hit on a player runs it (petition 1048: a dummy's hits and a
// class template's specials ran the shields alone, so Spirit Shield never
// healed against them). Must be called with the lock held.
func (w *World) defenceProcsLocked(sess *session.Session, p *Player, npc *NPC, now time.Time) {
	if p.IsDead() {
		return // a worn item's price took its last (wornMartyrLocked)
	}
	w.procHealsLocked(p, p.Effects, npc, true, now)
	w.procSpellsLocked(p, sess, p.Effects, npc, true, now)
}

// regenTickDue follows the world's 100 ms ticks.
func (w *World) regenTickDue() bool {
	return w.TickCount%uint64(RegenInterval/(100*time.Millisecond)) == 0
}

// regenSystem gives every player its HoT in hit points and its PoT in power
// every RegenInterval (6 s), in a fight or out of one (regen.go: the live
// game's rule and the reference server's capture). Must be called with lock held.
func (w *World) regenSystem(now time.Time) {
	if !w.regenTickDue() {
		return
	}
	w.regenAt = now

	var dead []*Player
	for _, p := range w.Players {
		// A corpse does not heal: the respawn restores it (respawn.go)
		if p.respawnPending() {
			continue
		}

		// Skip regen while underwater (drowning should kill, not be out-healed),
		// but for those who breathe there (the sea folk, an enduring breath)
		if p.Underwater && !p.holdsBreath() {
			continue
		}

		// HoT and PoT, in a fight or out of one (regen.go); a spell's price
		// over time may take the last hit point (the Lich form's)
		hp, power := p.HP, p.Power
		effects, held := w.playerStatHoTEffectsLocked(p)
		foodHeld := w.foodHeldLocked(p, now)
		if foodHeld {
			held += p.foodHoT()
		}
		if p.regenTickWithHeldHoT(held) {
			log.Printf("Regen: %s's price over time (HoT %d) takes its last hit point", p.Name, p.HoTNow()-held)
			dead = append(dead, p)
			continue
		}
		// a spell's HoT stat, its part alone (hotfigures.go), counted on the
		// meter as far as the tick restored; its PoT stat's power the same
		// (dpsheal.go)
		w.statHoTHateLocked(p.ServerID, effects)
		w.dpsWorthLocked(p.HP-hp, func() { w.tellPlayerStatHoTLocked(p, effects) })
		w.dpsStatPoTLocked(p.Effects, p.ServerID, p.Power-power)
		if !foodHeld {
			w.healHateLocked(p.ServerID, p.ServerID, mealHoT(p.Effects))
		}
		w.tellPlayerMealHoTLocked(p) // a meal's and a drink's (hotfigures.go, petition 2688)
	}
	for _, p := range dead {
		w.playerDiedLocked(w.findSessionByEntityIDLocked(p.ServerID), p, now)
	}
}

// stateSyncSystem serializes player state into session state channel 0 buffers.
// Runs every tick to keep the client's view of the player state up-to-date.
// The XOR delta encoding in the RDP layer handles efficient network transmission.
// Must be called with lock held.
func (w *World) stateSyncSystem() {
	if w.SessionManager == nil {
		return
	}

	// what is not one session's own first, on one thread
	var mortal []string // the Wisps in a mortal form (wispform.go)
	var fighting map[uint32][]*NPC
	w.SessionManager.ForEach(func(sess *session.Session) bool {
		if !sess.CharacterInWorld() {
			return true
		}

		player := w.sessionPlayerLocked(sess)
		if player == nil {
			return true
		}
		if player.wispMortal() {
			mortal = append(mortal, player.Name)
		}
		if player.RaidWindows && w.raidLocationChangedLocked(player) {
			if fighting == nil {
				fighting = w.groupsInCombatLocked()
			}
			w.sendRaidStateLocked(sess, player, fighting, false)
		}
		return true
	})
	// then each session's own channel 0, on the tick's workers (tickpar.go)
	w.sessionsSplitLocked(func(sess *session.Session) {
		if !sess.CharacterInWorld() {
			return
		}
		player := w.sessionPlayerLocked(sess)
		if player == nil {
			return
		}
		objectID := sess.PlayerObjectID()
		if objectID == 0 {
			return
		}

		// in the client's look: the disc's, or the live game's (livelook.go)
		stateData := ForViewerAuras(sess, SerializePlayerUpdate(objectID, player), player.LookDyes(), w.PieceAurasOf(player))

		if conn := sess.Connection(); conn != nil {
			SetEntityState(conn.GetServerObject(0), stateData)
		}
	})
	w.noteWispFormsLocked(mortal)
	w.noteWispMercsLocked() // a Wisp merc's look of its own (wispform.go)
}

// entityChannelSyncSystem re-serializes all occupied entity channels every tick.
// This mirrors stateSyncSystem (which handles channel 0 for the player) but for NPCs
// and other players. Without this, entity channels are only written once during
// visibility assignment and never update — so position/HP/animation changes are never sent.
// Must be called with lock held.
func (w *World) entityChannelSyncSystem() {
	if w.SessionManager == nil {
		return
	}

	// each entity's own part made once this pass, every viewer's laid over
	// it (chancache.go: the owner 2026-11-26, "cache the other items like
	// mercs"; pprof: entity channel sync 13% of a shard's CPU)
	cache := &w.chanCache
	cache.reset()
	if w.entityChannelsSplitLocked(cache) { // on the tick's workers (tickpar_passes.go)
		return
	}
	w.SessionManager.ForEach(func(sess *session.Session) bool {
		if !sess.CharacterInWorld() {
			return true
		}

		conn := sess.Connection()
		if conn == nil {
			return true
		}

		vis := GetOrCreateVisibility(sess)

		for i, id := range vis.ChannelEntity {
			if id == 0 {
				continue
			}
			objectID := vis.ChannelObjectID[i]

			// made in the pass's buffers, copied onto the channel
			stateData := w.serializeEntityChannelCached(cache, &w.chanScratch, sess, id, objectID)
			if stateData != nil {
				SetEntityState(conn.GetServerObject(i+1), stateData)
			}
		}

		return true
	})
}

// isSwimAnimation returns true if the animation byte indicates swimming.
func isSwimAnimation(anim byte) bool {
	return anim == AnimSwimFast || anim == AnimSwimSlow || anim == AnimSwimRightPunch
}

// drowningShare is the share of the player's maximum health a drowning step
// takes (a GM's "about 10% of max hp per tick").
const drowningShare = 0.10

// drowningDamage is one drowning step on the player: a tenth of its maximum
// health now, at least 1, so ten steps (a minute) drown anyone at full.
func drowningDamage(p *Player) int {
	return max(1, int(math.Round(float64(p.MaxHPNow())*drowningShare)))
}

// breathSystem handles breath depletion underwater and drowning damage.
// Runs every 6 ticks (0.6s). Breath is 0-255, 255 full, the byte the client's
// breath gauge draws (the dump's and stat channel 0x42's byte 232): under
// liquid it loses BreathStep every 6 s, as the reference server's did in
// pcaps/breath_capture.pcap (in the water at 34.6 s, 0xDF at 35.9 s, 0 at
// 78.3 s); once it is gone, a tenth of the player's maximum health every 6 s
// until it is dead (a GM, F3 20261026-020342: "about 10% of max hp per tick,
// until dead"; the reference server's one recorded drowning, a level 1, took 2 a step),
// with DamageIndication (0x00DB) and the drowning action (0x0775, action 34),
// as the reference server does.
// Underwater is the client's own IsUnderLiquid, out of the walker flags in
// its 0x40 (UnderLiquid): in a liquid and not at its surface, which is when
// the client draws the breath gauge. The swim animation alone said nothing
// about the surface, so a player swimming along the top drowned (F3
// 20261020-205003). A client that has sent no flags yet falls back to it.
// Must be called with lock held.
func (w *World) breathSystem(now time.Time) {
	if w.TickCount%6 != 0 {
		return
	}

	for _, p := range w.Players {
		if p.HP <= 0 || p.respawnPending() {
			continue
		}

		if under, known := w.underLiquidLocked(p); known && MoveCheck() == MoveCheckEnforce {
			// the server's own water at the player's place, not the
			// client's word for it (movecheck.go): a client that always
			// says it is at the surface never drowned
			p.Underwater = under
		} else if p.HasWalkFlags {
			p.Underwater = UnderLiquid(p.WalkFlags)
			if known && under != p.Underwater && (MoveCheck() == MoveCheckLog || MoveCheck() == MoveCheckSpeed) && !p.Flying && w.TickCount-p.mv.breathLogged > 600 {
				p.mv.breathLogged = w.TickCount
				log.Printf("MOVECHECK breath: %s at (%.1f, %.1f, %.1f) world %d says under a liquid: %v; the water there says %v (flags %#x)",
					p.Name, p.X, p.Y, p.Z, p.World, p.Underwater, under, p.WalkFlags)
			}
		} else {
			p.Underwater = isSwimAnimation(p.Animation)
		}

		if p.Underwater && p.holdsBreath() {
			// an enduring breath (workbook.go): no breath lost
			p.DrowningCounter = 0
		} else if p.Underwater {
			// Every 6 s under liquid: 32 of the 255 breath, then once it is
			// gone the HP (pcaps/breath_capture.pcap, the reference server: 0xFF to 0
			// in eight steps, 48 s of air). The breath reaches the client on
			// the stat channel (byte 232, statChannelSyncSystem).
			p.DrowningCounter += 6 // 6 ticks per breathSystem call
			// a breath step every 6 s, later by the Hold Breath ranks owned
			// (cmbuy.go: "Breath:N", N% longer a step)
			step := 60 * (100 + max(p.CMBreathPct, 0)) / 100
			if p.DrowningCounter >= step && p.Breath > 0 {
				p.DrowningCounter = 0
				p.Breath = max(0, p.Breath-BreathStep)
			} else if p.Breath <= 0 {
				// Out of breath: drowning damage every 6 s
				if p.DrowningCounter >= 60 {
					p.DrowningCounter = 0
					damage := drowningDamage(p)
					p.HP = max(p.HP-damage, 0)
					p.StatsDirty = true

					sess := w.findSessionByEntityIDLocked(p.ServerID)
					if sess == nil {
						if p.HP <= 0 {
							p.setDeathCause(CauseDrowning, "drowning") // hardcore.go
							w.playerDiedLocked(nil, p, now)
						}
						continue
					}

					playerObjectID := sess.PlayerObjectID()
					w.sendDamageIndication(sess, playerObjectID, -damage, playerObjectID, 0) // drowning: on the player, untagged
					w.sendEntityAction(sess, playerObjectID, actionDrowning)

					log.Printf("Drowning: %s took %d drowning damage (HP: %d/%d, breath: %d)",
						p.Name, damage, p.HP, p.MaxHPNow(), p.Breath)

					if p.HP <= 0 {
						p.setDeathCause(CauseDrowning, "drowning") // hardcore.go
						w.playerDiedLocked(sess, p, now)
						log.Printf("Drowning: %s has drowned!", p.Name)
					}
				}
			}
		} else {
			// Above water: breath is full again at once (Live petition 5809,
			// Gwarsham: "when you return to the surface, your breath should
			// immediately refill"; the capture never surfaced, and the 4 every
			// 0.6 s it replaced was ours)
			if p.Breath != BreathFull {
				p.Breath = BreathFull
				p.StatsDirty = true
			}
			p.DrowningCounter = 0
		}
	}
}

// statChannelSyncSystem serializes stat data into session stat channel (0x42) buffers.
// Runs every 20 ticks (2 seconds) to keep HP/Power bars in sync with regen,
// and on the tick after a player's stats changed (StatsDirty: a cast's cost
// goes out with its start, as on the reference server). Must be called with lock held.
func (w *World) statChannelSyncSystem() {
	if w.SessionManager == nil {
		return
	}

	round := w.TickCount%20 == 0

	w.SessionManager.ForEach(func(sess *session.Session) bool {
		if !sess.CharacterInWorld() {
			return true
		}

		player := w.sessionPlayerLocked(sess)
		if player == nil || !(round || player.StatsDirty) {
			return true
		}

		statData := SerializeStatUpdate(player)

		conn := sess.Connection()
		if conn != nil {
			statChannel := conn.GetClientStatUpdate()
			if statChannel != nil {
				statChannel.SetData(statData)
			}
		}

		return true
	})
}

// buffChannelSyncSystem serializes each player's active effects into its
// session's effects channel (0x43), at the value's own length (SetSizedData).
// Runs every 20 ticks (2 seconds), matching stat channel sync rate, and on
// a StatsDirty tick, which it ends (it runs after statChannelSyncSystem); a
// value that has not changed sends nothing. Must be called with lock held.
func (w *World) buffChannelSyncSystem() {
	if w.SessionManager == nil {
		return
	}

	round := w.TickCount%20 == 0

	w.SessionManager.ForEach(func(sess *session.Session) bool {
		if !sess.CharacterInWorld() {
			return true
		}

		player := w.sessionPlayerLocked(sess)
		if player == nil || !(round || player.StatsDirty) {
			return true
		}
		player.StatsDirty = false

		// the player's own effects alone: its pet's are not on it, and a
		// client that draws them under the pet's bar has them by 0x7E33
		// (peteffects.go)
		buffData := SerializeBuffUpdate(player)

		conn := sess.Connection()
		if conn != nil {
			buffChannel := conn.GetClientBuffUpdate()
			if buffChannel != nil {
				buffChannel.SetSizedData(buffData)
			}
		}

		return true
	})
}
