package entity

import (
	"fmt"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

const HeroicRaidBoardName = "Heroic Raids"

// HeroicRaidTestBoardName is the board of the raids still in testing, out of
// players' reach (the owner, 2026-12-01). Each board has only its own raids
// and marks.
const HeroicRaidTestBoardName = "Test Heroic Raids"

const heroicRaidCap = 10

// HeroicRaidBoard is the raid board an NPC of this name is, "" for none.
func HeroicRaidBoard(name string) string {
	for _, board := range []string{HeroicRaidBoardName, HeroicRaidTestBoardName} {
		if strings.EqualFold(strings.TrimSpace(name), board) {
			return board
		}
	}
	return ""
}

// raidEntryHold is how long a reserved seat waits for its player to arrive.
const raidEntryHold = 10 * time.Second

func (d *DungeonDef) heroicRaid() bool {
	return d.Encounter != "" || HeroicRaidBoard(d.Via) != ""
}

// Only the full Named King raid excludes mercenaries. Use the instance's
// definition even during a restart, before the fight itself is restored.
func (d *DungeonDef) mercsWaitOutside() bool {
	return d != nil && d.Icetomb != nil && d.Icetomb.Raid != nil
}

// A duel and a dungeon can have the same instance number. Match the world
// too. While a player on a dedicated dungeon map has no valid instance
// (e.g. during ejection), a hire with instance zero could reach every copy.
func (w *World) mercDungeonLocked(world uint8, instance uint32) *DungeonDef {
	if !w.dungeonWorldLocked(world) {
		return nil
	}
	if in := w.dungeons.insts[instance]; in != nil {
		if d := &w.dungeons.defs[in.def]; d.World == world {
			return d
		}
	}
	var only *DungeonDef
	for i := range w.dungeons.defs {
		if d := &w.dungeons.defs[i]; d.World == world {
			if only != nil {
				return nil // shared map, no unambiguous destination
			}
			only = d
		}
	}
	return only
}

func (w *World) mercsWaitOutsideLocked(p *Player) bool {
	// A trip to the duel arena keeps the raid as its return address.
	// Don't recall standby slots or admit new hires during the trip.
	if s := p.arenaStay; s != nil && w.mercDungeonLocked(s.from.World, s.instance).mercsWaitOutside() {
		return true
	}
	if p.raidEntry != 0 && p.raidEntry == p.Instance {
		if in := w.dungeons.insts[p.raidEntry]; in != nil && w.dungeons.defs[in.def].mercsWaitOutside() {
			return true
		}
	}
	return w.mercDungeonLocked(p.World, p.Instance).mercsWaitOutside()
}

func (w *World) benchRaidMercsLocked(p *Player, d *DungeonDef, now time.Time) {
	if d.mercsWaitOutside() {
		for _, ms := range w.mercsOfLocked(p) {
			w.benchMercLocked(ms, mercStandbyIcetombLine, "", now)
		}
	}
}

// raidOccupantsLocked counts characters already inside and arrivals queued by
// the door. A dead player still on the island occupies their seat; a visiting
// GM takes none (dungeonvisit.go).
func (w *World) raidOccupantsLocked(in *dungeonInst) map[uint32]bool {
	world := w.dungeons.defs[in.def].World
	chars := make(map[uint32]bool)
	for _, p := range w.Players {
		if p.Instance == in.id && (p.World == world || p.raidEntry == in.id) && !p.visitsRaid(in.id) {
			chars[p.CharServerID] = true
		}
	}
	return chars
}

func (w *World) raidPullActiveLocked(in *dungeonInst) bool {
	if f := in.icetomb; f != nil && f.raid != nil {
		// Match stepIcetombRaidLocked. The King drops his target during
		// scripted phases, but the pull lasts until a reset or victory.
		boss := w.NPCs[f.boss]
		return !f.done && boss != nil && !boss.Dead && (f.started || boss.CurrentEnemy != 0)
	}
	if twins := in.skyTwins; twins != nil {
		return twins.active && !twins.completed
	}
	f := in.enc
	if f == nil || f.completed {
		return false
	}
	boss := w.NPCs[f.boss]
	return boss != nil && !boss.Dead &&
		(f.phase != mythicStaging || boss.CurrentEnemy != 0 || len(boss.Threats) != 0)
}

func (w *World) raidEntryRefusalLocked(in *dungeonInst, char uint32) string {
	d := &w.dungeons.defs[in.def]
	// During a pull the roster decides who may return. A participant
	// whose client never negotiated cutscenes has no intro acknowledgement.
	if d.heroicRaid() && w.raidPullActiveLocked(in) {
		roster := in.raidPull
		if roster == nil { // pulled, and the fight's next step saves its roster
			roster = w.raidOccupantsLocked(in)
		}
		if !roster[char] {
			return fmt.Sprintf("%s is in progress. New players can enter after the pull ends.", d.Name)
		}
	} else if d.Intro != nil && !in.intro.Seen[char] && w.introFightActiveLocked(in) {
		return "The fight is in progress. Enter after the pull ends."
	}
	if !d.heroicRaid() {
		return ""
	}
	if in.raidPull != nil && !in.raidPull[char] && w.raidWonLocked(in) {
		return fmt.Sprintf(raidLineLocked, d.Name) // raidclose.go
	}
	chars := w.raidOccupantsLocked(in)
	if !chars[char] && len(chars) >= heroicRaidCap {
		return fmt.Sprintf("%s already has %d players. Wait for a spot to open.", d.Name, heroicRaidCap)
	}
	return ""
}

func (w *World) setDungeonInstanceLocked(p *Player, in *dungeonInst) {
	d := &w.dungeons.defs[in.def]
	if st, ok := w.dungeons.stays[p.CharServerID]; ok {
		st.GukTest = 0
		if d.Key == gukTestKey {
			st.GukTest = in.id
		}
		w.dungeons.stays[p.CharServerID] = st
	}
	if p.Instance != in.id || p.World != d.World {
		p.raidVisit = 0 // one moved within it stays the visitor it was
	}
	if p.Instance != in.id {
		w.icetombLeaveRaidLocked(w.dungeons.insts[p.Instance], p)
		w.dropIntroViewerLocked(p)
	}
	p.Instance = in.id
	w.reserveDungeonIntroLocked(p, in, nil, w.dungeonNowLocked(), true)
	p.raidEntry, p.raidEntrySeen = 0, time.Time{}
	if d.heroicRaid() && p.World != d.World {
		p.raidEntry = in.id
	}
}

// A rez returns only to the copy where the character died. Its frozen roster
// still includes that character after a respawn outside the raid.
func (w *World) reserveRaidReturnLocked(sess *session.Session, p *Player, world uint8, inst uint32) bool {
	raidWorld := false
	for i := range w.dungeons.defs {
		d := &w.dungeons.defs[i]
		if d.World == world && d.heroicRaid() {
			raidWorld = true
			break
		}
	}
	if !raidWorld {
		return true
	}
	if inst == 0 && p.World == world {
		inst = p.Instance // a rez saved before its instance was recorded
	}
	in := w.dungeons.insts[inst]
	if in == nil || w.dungeons.defs[in.def].World != world || !w.dungeons.defs[in.def].heroicRaid() ||
		!in.stood[p.CharServerID] || !in.removed[p.CharServerID].IsZero() {
		w.sendColoredLocked(sess, "You can no longer return to the raid instance where you died.", castRefusalRGB)
		return false
	}
	if why := w.raidEntryRefusalLocked(in, p.CharServerID); why != "" {
		w.sendColoredLocked(sess, why, castRefusalRGB)
		return false
	}
	w.setDungeonInstanceLocked(p, in)
	return true
}

// FinishRaidEntry releases a seat if a queued world transfer failed.
func (w *World) FinishRaidEntry(id EntityID, inst uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.Players[id]; p != nil && p.raidEntry == inst {
		p.raidEntry = 0
		if p.Instance == inst {
			p.Instance = 0
		}
	}
}

// raidSeatSettleLocked lets go of a seat reserved for a player on its way in:
// once it stands in the raid, or after raidEntryHold if it never arrived. A
// GM's teleport, a board's way back and Return Home move a player without
// place, so a seat left to raidPlacementLocked alone could stay taken.
func (w *World) raidSeatSettleLocked(p *Player, now time.Time) {
	if p.raidEntry == 0 {
		return
	}
	in := w.dungeons.insts[p.raidEntry]
	if in != nil && (p.Instance != in.id || p.World != w.dungeons.defs[in.def].World) {
		if p.raidEntrySeen.IsZero() {
			p.raidEntrySeen = now
		}
		if now.Sub(p.raidEntrySeen) < raidEntryHold {
			return
		}
		if p.Instance == in.id {
			p.Instance = 0
		}
	}
	p.raidEntry, p.raidEntrySeen = 0, time.Time{}
}

// raidPlacementLocked keeps a raid instance ID only on its own map. A player
// arriving from another map first needs a seat from the door, summon or rez.
func (w *World) raidPlacementLocked(p *Player, world uint8) {
	if in := w.dungeons.insts[p.Instance]; in != nil {
		d := &w.dungeons.defs[in.def]
		if d.heroicRaid() {
			switch {
			case p.World == d.World || p.raidEntry == in.id:
				if world != d.World {
					w.icetombLeaveRaidLocked(in, p)
					p.Instance = 0
				} else {
					// Wait for a successful placement. A failed transfer leaves
					// the player's group and mercenaries intact.
					w.benchRaidMercsLocked(p, d, w.dungeonNowLocked())
				}
			case world == d.World:
				p.Instance = 0
			}
		}
	}
	p.raidEntry = 0
}
