package entity

import "log"

// bossform.go — a boss keeps its own body (the owner, 2026-12-19: "for bosses the rat
// potions should apply the debuffs but not the form, bosses cannot lose form", and "put a
// rat icon over the boss' head").
//
// A harmful spell with an illusion that lands on a creature gives it its body (illusion.go
// landNPCIllusionLocked: the Transmutive Potion's albino rat, thrown by a player). On a
// boss every other part of it lands as before (its debuffs, its damage, its time), but
// not the body: the effect carries instead the rat's icon (Overhead), which a client that
// asks draws over the boss's head while the effect lasts (npcoverhead.go). A merc's thrown
// potion (merccast.go), which gives no body to anything, marks a boss the same way.
//
// A boss is either of the server's two rules: the raid bosses' combat rule
// (raidBossCombat: the curated #raidboss list, the Icetomb King, the mythic and sky-twin
// encounters, a trigger raid's boss tier) and the raid loot's (raidBossLocked: a class
// template of RaidBossHPPct or more hit points, or a name the Testing Heroes count as a
// boss).

// bossOverheadRat is the icon over a boss that kept its body: the Mechanical Rat Tail's
// (ITEMICON.ESF 0xA85AE101). The disc has no picture of a rat itself; its tail is the
// nearest.
const bossOverheadRat uint32 = 0xA85AE101

// bossKeepsFormLocked is whether npc is a boss (the file's doc). Must be called with the
// lock held (a read lock will do).
func (w *World) bossKeepsFormLocked(npc *NPC) bool {
	if npc == nil || npc.Owner != 0 || npc.petOf != 0 {
		return false
	}
	return npc.raidBossCombat() || w.raidBossLocked(npc)
}

// bossKeepsFormMarkLocked marks what lasts of an illusion on a boss: the rat's icon over
// its head, no body. Must be called with the lock held.
func (w *World) bossKeepsFormMarkLocked(spell string, npc *NPC, ae *ActiveEffect) {
	ae.Form, ae.FormSize = 0, 0
	ae.Overhead = bossOverheadRat
	log.Printf("Cast: %q on %s: a boss keeps its body; the rat's mark over its head", spell, npc.Name)
}
