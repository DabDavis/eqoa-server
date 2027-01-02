package entity

import (
	"fmt"
	"log"
	"math"
	"time"
)

// Creatures heal fast once a fight is over (F3 20261025-215107, a GM: "When
// mobs leash / deagro they should begin regenerating HP rapidly"). Until then
// a creature never healed: one a fight left at a sliver (its enemy dead, gone
// or past its leash) stayed at a sliver until something killed it.
//
// Each creature keeps its own clock (the owner's rule of 2026-11-30, which
// replaced two calm ticks of the regen's shared six-second clock and 5% a
// tick): out of a fight it heals nothing for npcCalmFirst (10 s), then its
// level's regen_pct of its maximum (Balance by level; npcCalmHealPct with no
// rows), rounded up, and the same every npcCalmEvery (6 s) after, until it
// is whole. From empty that is heals at 10, 16, 22, 28 and 34 s at 20%.
//
// Out of a fight (npcInFightLocked) is all of: nothing on its hate list, no
// enemy, no chase (its way home after one is out of a fight), no damage over
// time on it, and no hit taken since its clock began. Any of them stops its
// healing and resets its clock (a hit: npcTakesLocked; threat:
// addThreatLocked), so the whole wait starts again once it is out again; what
// it healed it keeps. How the fight ended does not matter. Not a dummy
// (dummy.go), a siege's piece (siege.go), a corpse (its clock goes with its
// life: killNPC, respawnNPCLocked) or one barred from healing (metalv5.go).
// A restart that keeps the creatures (keepnpc.go) starts each clock anew:
// never an early heal.
//
// The user, 2026-10-29: "pets will have HoT, PoT per tick when charmed or a
// summoned pet". So a pet, summoned or charmed, heals and gains power every
// one of the regen's shared ticks (regen.go's RegenInterval), in a fight or
// out of one, as a player does (regen.go): a 50 of its maximum hit points
// (power), at least 1 (petRegen); its power is 28 a level (CalculateMaxPower
// with no stats: the pet has none), given at its summoning or charming
// (petPowerLocked). No pet spends power yet (the necromancer pet's tap is on
// its own clock, pettap.go); its seed hit points from level 15 are seven
// tenths of the first tuning's so the pet classes win by the con as before
// (database/balanceseed.go). A charmed creature let go is a creature again:
// its own clock starts out of its fight. A template's healing in a fight
// (fight_regen) stays on the shared tick too.

// npcCalmFirst is how long a creature waits out of a fight before its first
// heal; npcCalmEvery how long between its heals after that.
const (
	npcCalmFirst = 10 * time.Second
	npcCalmEvery = 6 * time.Second
)

// npcCalmHealPct is the share of its maximum hit points a creature out of a
// fight heals at each of its heals with no balance rows (the rows' regen_pct
// otherwise).
const npcCalmHealPct = 20

// npcInFightLocked reports a creature in a fight for its healing (the file's
// doc): an enemy, hate on its list, a chase toward one, or damage over time
// on it at now. A hit is the reset npcTakesLocked makes (npcRegenResetLocked). Must be called with
// the lock held.
func npcInFightLocked(npc *NPC, now time.Time) bool {
	if npc.CurrentEnemy != 0 || npc.chase.on {
		return true
	}
	for _, t := range npc.Threats {
		if t > 0 {
			return true
		}
	}
	for _, ae := range npc.Effects {
		if ae.HPTick < 0 && !ae.NextTick.IsZero() && now.Before(ae.Until) {
			return true // damage over time is being attacked
		}
	}
	return false
}

// forgetWonFightLocked starts the kill's damage count anew for a creature
// that ended its fight already whole (its own heal, say), which no heal out of
// a fight would see. Must be called with the lock held.
func forgetWonFightLocked(npc *NPC) {
	if npc.damageBy == nil && npc.fought == nil && npc.helped == nil || npc.Dead || npc.Dummy != NotDummy || npc.siege != nil || npc.Owner != 0 ||
		npc.CurrentEnemy != 0 || npc.HP < npc.MaxHP {
		return
	}
	for _, t := range npc.Threats {
		if t > 0 {
			return
		}
	}
	npc.resetKillCreditLocked()
}

// npcRegenResetLocked is a hit landing on a creature (npcTakesLocked): its healing
// out of a fight stops and its clock starts again once it is out of one, a
// hit that made it no hate too. Must be called with the lock held.
func (w *World) npcRegenResetLocked(npc *NPC) {
	npc.regenAt, npc.healing = time.Time{}, false
	if npc.Owner == 0 && npc.Dummy == NotDummy && !npc.Dead {
		w.sets.regen.add(npc) // short of its hit points: the regeneration's (npcsets.go)
	}
}

// npcRegenSystem is the creatures' healing out of a fight (the file's doc).
// Every tick, over the regeneration's set (npcsets.go): the NPCs with
// something to do now (a pet, one in a fight, one whose clock is yet to
// begin), and the creatures whose clock is due (the regeneration's wheel,
// npcRegenWheel): a creature waiting on its clock is out of the set, so a
// tick never visits the many waiting ones. A pet's heal and a template's
// fight_regen are on the regen's shared six-second ticks alone. Must be
// called with the lock held.
func (w *World) npcRegenSystem(now time.Time) {
	shared := w.TickCount%uint64(RegenInterval/(100*time.Millisecond)) == 0
	w.syncNPCSetsLocked()
	if npcSetsCheck && shared {
		w.checkNPCSetLocked("regeneration", &w.sets.regen, regenAwayQuiet)
	}
	for id, npc := range w.sets.regen.m {
		if npc = w.setMember(w.sets.regen.m, id, npc); npc == nil {
			continue
		}
		if npc.sceneDown {
			npc.regenAt = time.Time{} // held for its scene: no clock runs
			continue
		}
		if regenQuiet(npc) {
			forgetWonFightLocked(npc)
			npc.regenAt = time.Time{}
			delete(w.sets.regen.m, id) // a corpse, a dummy, or whole and calm
			continue
		}
		if npc.Owner != 0 {
			npc.regenAt = time.Time{} // a pet's is the shared tick; let go, its clock starts anew
			if !shared {
				continue
			}
			hp, power := npc.HP, npc.Power
			npc.petRegen() // a pet, as a player (the file's doc)
			// a spell's HoT stat, its part alone (hotfigures.go), counted on
			// the meter as far as the tick restored; its PoT stat's power the
			// same (dpsheal.go)
			w.statHoTHateLocked(npc.ServerID, npc.Effects)
			w.dpsWorthLocked(npc.HP-hp, func() { w.tellPetStatHoTLocked(npc) })
			w.dpsStatPoTLocked(npc.Effects, npc.ServerID, npc.Power-power)
			continue
		}
		if npcInFightLocked(npc, now) {
			npc.regenAt, npc.healing = time.Time{}, false
			// its template's healing in a fight (fight_regen), a shared tick at a time
			if t := npc.tmpl; shared && npc.CurrentEnemy != 0 && t != nil && t.FightRegen > 0 && npc.HP > 0 && npc.HP < npc.MaxHP && !npc.heldNow(now) && !npc.healBarred() {
				npc.HP = min(npc.HP+npc.shared(t.FightRegen), npc.MaxHP) // an add's at its share (summon.go)
			}
			continue
		}
		if npc.HP >= npc.MaxHP || npc.healBarred() || npc.turkeyKeepsHurt() {
			npc.regenAt = time.Time{}
			continue // nothing heals it (metalv5.go), or the King keeps his hurt (thanksgiving.go)
		}
		if npc.regenAt.IsZero() {
			w.npcRegenAtLocked(npc, now.Add(npcCalmFirst)) // out of its fight: its clock begins
		}
		delete(w.sets.regen.m, id) // its clock runs: the wheel's until it is due
	}
	w.sets.regen.tidy()
	for _, npc := range w.sets.regenWheel.due(now) {
		w.npcRegenDueLocked(npc, now)
	}
}

// npcRegenAtLocked sets npc's clock to at and puts it on the wheel. Must be
// called with the lock held.
func (w *World) npcRegenAtLocked(npc *NPC, at time.Time) {
	npc.regenAt = at
	w.sets.regenWheel.put(npc, at)
}

// npcRegenDueLocked is a creature whose clock came due: a heal, unless it is
// in a fight again (its clock reset, back in the set) or anything else of the
// set's is its now. Must be called with the lock held.
func (w *World) npcRegenDueLocked(npc *NPC, now time.Time) {
	if w.NPCs[npc.ServerID] != npc || npc.regenAt.IsZero() || now.Before(npc.regenAt) {
		return // gone, or its clock reset (and maybe begun again: its own entry)
	}
	if fight := npcInFightLocked(npc, now); fight || npc.sceneDown || regenQuiet(npc) || npc.Owner != 0 || npc.healBarred() || npc.turkeyKeepsHurt() {
		npc.regenAt = time.Time{}
		npc.healing = npc.healing && !fight
		w.sets.regen.add(npc) // the set's to see to
		return
	}
	next := npc.regenAt.Add(npcCalmEvery)
	if !next.After(now) {
		next = now.Add(npcCalmEvery) // a stall: never two heals at once
	}
	was := npc.HP
	hp := min(was+npcCalmHeal(npc.MaxHP, w.balance.RegenPct(npc.Level)), npc.MaxHP)
	if w.icetombRecoveryLocked(npc, hp) {
		// While a shield or the Queen holds him, start a fresh clock.
		w.npcRegenResetLocked(npc)
		return
	}
	npc.HP = hp
	if !npc.healing { // its first heal since its fight: one line, and one when whole
		log.Printf("Regen: %s heals out of its fight (%d -> %d of %d)", npc.Name, was, npc.HP, npc.MaxHP)
	}
	npc.healing = npc.HP < npc.MaxHP
	if !npc.healing {
		npc.regenAt = time.Time{}
		npc.resetKillCreditLocked() // healed: the old fight's damage counts no more (killcredit.go)
		log.Printf("Regen: %s is whole again", npc.Name)
		return
	}
	w.npcRegenAtLocked(npc, next)
}

// regenAwayQuiet is regenQuiet for the set's check: a creature on the wheel
// (its clock running) is out of the set by design.
func regenAwayQuiet(npc *NPC) bool { return regenQuiet(npc) || !npc.regenAt.IsZero() }

// npcRegenWheel is the creatures waiting on their clocks out of a fight, by
// the 100 ms tick each is due in: a tick takes the ones due and no others.
// An entry whose creature's clock was reset (or set again) since is passed by.
type npcRegenWheel struct {
	slots map[int64][]*NPC
	at    int64 // the last slot taken
}

// regenSlot is the slot of a time: the first 100 ms tick at or after it.
func regenSlot(t time.Time) int64 {
	const d = int64(100 * time.Millisecond)
	n := t.UnixNano()
	if n%d == 0 {
		return n / d
	}
	return n/d + 1
}

func (r *npcRegenWheel) put(npc *NPC, at time.Time) {
	if r.slots == nil {
		r.slots = make(map[int64][]*NPC)
	}
	k := regenSlot(at)
	r.slots[k] = append(r.slots[k], npc)
}

// due takes every entry due at now (its slot at or before now's tick) off the
// wheel: an entry each, its creature's clock still to be checked against it.
func (r *npcRegenWheel) due(now time.Time) []*NPC {
	k := now.UnixNano() / int64(100*time.Millisecond)
	defer func() { r.at = k }()
	if len(r.slots) == 0 {
		return nil
	}
	var out []*NPC
	if r.at == 0 || k-r.at > int64(len(r.slots)) || k < r.at {
		// the first turn, a long gap or a clock set back: every slot looked at
		for s, l := range r.slots {
			if s <= k {
				out = append(out, l...)
				delete(r.slots, s)
			}
		}
		return out
	}
	for s := r.at + 1; s <= k; s++ {
		if l, ok := r.slots[s]; ok {
			out = append(out, l...)
			delete(r.slots, s)
		}
	}
	return out
}

// npcCalmHeal is one heal out of a fight of a creature of maxHP at pct: the
// share rounded up, at least 1, so five heals of 20% fill any maximum from
// nothing (an uneven 997 too: 200 a heal, not 199).
func npcCalmHeal(maxHP int, pct float64) int {
	return max(1, int(math.Ceil(float64(maxHP)*pct/100-1e-9)))
}

// petRegen is a pet's tick: its HoT and PoT as a player's base (regen.go),
// a 50 of each maximum, at least 1, plus what its effects add to each (an
// enchanter's Clarity or Power Flow on a charmed creature: charm.go), within
// the maximum.
func (n *NPC) petRegen() {
	if n.isMerc() {
		n.mercRegen() // a player's HoT and PoT (merc.go)
		return
	}
	if n.sheet != nil {
		n.petSheetRegen() // a workbook pet's HoT and PoT (petstats.go)
		return
	}
	m := n.effectMods()
	full := n.MaxHP + n.heldMaxHP // a ceiling takes nothing off its regeneration (pet.go)
	if n.HP > 0 && n.HP < n.MaxHP {
		n.HP = min(n.HP+max(1, full/50)+max(m.HoT, 0), n.MaxHP)
	}
	if n.MaxPower > 0 && n.Power < n.MaxPower {
		n.Power = min(n.Power+max(1, n.MaxPower/50)+max(m.PoT, 0), n.MaxPower)
	}
}

// petPowerLocked gives a new pet (summoned or charmed) its power, full: 28 a
// level (the file's doc).
func petPowerLocked(pet *NPC) {
	pet.MaxPower = CalculateMaxPower(pet.Level, classWarrior, 0, 0, 0, 0, 0, 0, 0)
	if pet.sheet != nil && pet.sheet.Power > 0 {
		pet.MaxPower = pet.sheet.Power // a workbook pet's (petstats.go)
	}
	pet.Power = pet.MaxPower
}

// NPCRegenSummary is a line for the server's start: the rate of a creature
// of level 1 and of 60 (the balance's regen_pct, by level).
func (w *World) NPCRegenSummary() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return fmt.Sprintf("out of a fight a creature heals %.3g%% (level %d) to %.3g%% (%d) of its hit points %v after its fight, then every %v until whole; "+
		"a pet heals and gains power every %v as a player does", w.balance.RegenPct(1), 1, w.balance.RegenPct(60), 60, npcCalmFirst, npcCalmEvery, RegenInterval)
}
