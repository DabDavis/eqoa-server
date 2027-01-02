package entity

import "slices"

// fightshare.go: who took part in a creature's fight, for the drop rules (handlers/droprules.go):
// a drop's chance may go by how many characters brought the creature down (jibrish, 2027-01-02:
// "anyone whose on the agro list that contributed to the fight via heal agro, damage, or buffs.
// Basic proximity agro though, for example if someone runs by, shouldn't impact this").
//
// A character took part when, in this fight of the creature:
//
//   - it hit the creature, or landed a harmful spell or a taunt on it, resisted or not (a lull and a
//     pickpocket are none);
//   - its pet or its mercenary did (an owner away from the keyboard too; an owner and all it brought
//     are one);
//   - what it did not choose to do (a damage shield, a proc of its armour) made a tenth or more of the
//     players' damage, so one running past with a shield on is not of the fight, and one
//     holding the creature with nothing but a shield is;
//   - it healed, gave power to, or put a buff on, another who took part, or that one's pet (however far along: a healer's healer).
//     Healing oneself is no part in a fight.
//
// Being on its hate list is not enough, nor is being in the killer's group. The record ends with the
// kill's damage count (resetKillCreditLocked). Characters are kept by characters.serverid, so one who
// logs out and in again is still one.

// shieldSharePct is the percent of the players' damage from which a character that made it by
// shields and procs alone took part.
const shieldSharePct = 10

// fightKey is p in a creature's fight record: its character's id, which outlives its session.
func fightKey(p *Player) uint32 {
	if p.CharServerID != 0 {
		return p.CharServerID
	}
	return uint32(p.ServerID)
}

// fighterLocked is the player id acts for: itself, or the owner of a pet or a mercenary (or of a
// mercenary's pet); nil for any other. Must be called with the lock held.
func (w *World) fighterLocked(id EntityID) *Player {
	if p := w.Players[id]; p != nil {
		return p
	}
	n := w.NPCs[id]
	if n == nil || n.isFamiliar() {
		return nil
	}
	if n.mercPet != nil {
		if n = n.mercPet.npc; n == nil {
			return nil
		}
	}
	return w.Players[n.Owner]
}

// noteFoughtLocked keeps that id (a player, or its pet or mercenary) acted against npc. Must be called
// with the lock held.
func (w *World) noteFoughtLocked(npc *NPC, id EntityID) {
	if npc == nil || npc.Dead || npc.Owner != 0 || npc.Dummy != NotDummy {
		return
	}
	p := w.fighterLocked(id)
	if p == nil {
		return
	}
	if npc.fought == nil {
		npc.fought = map[uint32]bool{}
	}
	npc.fought[fightKey(p)] = true
}

// noteHelpedLocked keeps that helper (or its owner) healed or buffed target (or its owner) while npc
// fought it. Must be called with the lock held.
func (w *World) noteHelpedLocked(npc *NPC, helper, target EntityID) {
	h, t := w.fighterLocked(helper), w.fighterLocked(target)
	if h == nil || t == nil || h == t || npc.Dead || npc.Owner != 0 {
		return
	}
	if npc.helped == nil {
		npc.helped = map[uint32]map[uint32]bool{}
	}
	k := fightKey(h)
	if npc.helped[k] == nil {
		npc.helped[k] = map[uint32]bool{}
	}
	npc.helped[k][fightKey(t)] = true
}

// noteBuffedLocked is noteHelpedLocked for a buff caster put on target, in every fight target is in.
// Must be called with the lock held.
func (w *World) noteBuffedLocked(caster, target EntityID) {
	if caster == target {
		return
	}
	w.syncNPCSetsLocked()
	for _, npc := range w.sets.ai.m {
		if npc.Dead || npc.CurrentEnemy == 0 || npc.chase.returning || npc.Dummy != NotDummy {
			continue
		}
		if _, fighting := npc.Threats[target]; fighting && !w.foeGoneLocked(npc, caster) {
			w.noteHelpedLocked(npc, caster, target)
		}
	}
}

// foughtLocked is the characters that took part in npc's fight (the file's doc), in order. Must be
// called with the lock held.
func (w *World) foughtLocked(npc *NPC) []uint32 {
	in := make(map[uint32]bool, len(npc.fought))
	for k := range npc.fought {
		in[k] = true
	}
	var all int64
	for _, n := range npc.damageBy {
		all += n
	}
	for id, n := range npc.damageBy {
		if p := w.Players[id]; p != nil && n > 0 && n*100 >= all*shieldSharePct {
			in[fightKey(p)] = true
		}
	}
	for more := true; more; { // a helper of one who took part did too, and so on
		more = false
		for h, ts := range npc.helped {
			if in[h] {
				continue
			}
			for t := range ts {
				if in[t] {
					in[h], more = true, true
					break
				}
			}
		}
	}
	out := make([]uint32, 0, len(in))
	for k := range in {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// buffersLocked is the characters near npc's death who took no part in its fight, but whose buff from
// before it is still on a player who did, or on that one's pet. Must be called with the lock held.
func (w *World) buffersLocked(npc *NPC, fought []uint32) []uint32 {
	var out []uint32
	look := func(effects []*ActiveEffect) {
		for _, ae := range effects {
			c := w.Players[ae.Caster]
			if c == nil || c.World != npc.World || distXZ(c.X, c.Z, npc.X, npc.Z) > healHateReach {
				continue
			}
			if k := fightKey(c); !slices.Contains(fought, k) && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	for _, p := range w.Players {
		if p.World == npc.World && slices.Contains(fought, fightKey(p)) {
			look(p.Effects)
			if ps := w.pets[p.ServerID]; ps != nil && ps.npc != nil {
				look(ps.npc.Effects)
			}
		}
	}
	return out
}
