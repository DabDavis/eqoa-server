package entity

import (
	"fmt"
	"log"
)

// dungeonvisit.go — a GM's visit to a Heroic Raid (a GM's request, 2026-11-29: "allow gm's, and only gm's to enter
// player capped instances such as heroic nagafen, with the gotoplayer command"). raidEntryRefusalLocked refuses
// anyone new past the cap, in a pull or once the boss is dead, and #gotoplayer had no way past it.
//
//   - Only a GM's #gotoplayer goes past that. A sub GM's is refused as before, and so is anyone brought by a GM's
//     #summon or #grpsummon, another GM too.
//   - A GM who is not in the raid's party, or whom the raid would refuse, comes in as a visitor. A visitor takes no
//     seat, so it keeps no raider out. It is on no pull's roster, so it gets no loot. The fight's own moves neither
//     pick nor hurt it, and its standing there holds off neither a wipe nor a won raid's close. The boss's ordinary
//     attacks can still hit it: Safe Mode is for those.
//   - A GM in the party comes in as any raider does when there is room, as before.
//   - A visitor stays one until it leaves, whether or not it joins the party. To fight, it leaves and goes in at the
//     board. A restart that keeps the sessions keeps it a visitor (keepdungeon.go).
//
// Other dungeons are unchanged: their caps limit /addinstance alone, which #gotoplayer never went through.

// dungeonLineVisit is what a GM who comes in as a visitor is told (ours).
const dungeonLineVisit = "You are visiting %s: you take no raid spot and get no loot. To join the fight, leave and enter with the raid."

// visitsRaid is whether p is the raid instance's visitor.
func (p *Player) visitsRaid(inst uint32) bool { return inst != 0 && p.raidVisit == inst }

// VisitInstanceOf is JoinInstanceOf for a GM's #gotoplayer, which a Heroic Raid's cap and locks do not stop (the
// file's doc). It reports why not (false), or a line for a GM who comes in as a visitor. One who is no GM is joined
// as JoinInstanceOf does.
func (w *World) VisitInstanceOf(gm, via EntityID) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, v := w.Players[gm], w.Players[via]
	in, _ := w.dungeonJoinInstLocked(v)
	switch {
	case p == nil || !p.GM || in == nil || !w.dungeons.defs[in.def].heroicRaid(),
		w.inDungeonsLocked(p) && p.Instance == in.id, // in it already, a visitor or not
		w.dungeonAllowsLocked(in, p) && w.raidEntryRefusalLocked(in, p.CharServerID) == "":
		return w.joinInstanceLocked(p, v, true)
	}
	w.dungeonArriveLocked(p, in, w.dungeonNowLocked())
	p.raidVisit = in.id
	name := w.dungeons.defs[in.def].Name
	log.Printf("Dungeons: %s visits %s (instance %d, %s's) by %s", p.Name, name, in.id, in.ownerName, v.Name)
	return fmt.Sprintf(dungeonLineVisit, name), true
}
