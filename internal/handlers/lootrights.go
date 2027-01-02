package handlers

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// lootrights.go — who may open a corpse, and how many at once (2026-11-11).
//
// The kill group's alone (petition 1537: "Should not allow players from
// outside of kill group to loot mobs"): a corpse whose death a player was credited
// with (entity's KillCredit: a melee kill, a spell's, a pet's, a GM's #kill) opens
// only for those the kill counted for (the killer and its group's members near it,
// KillCredit.Players) and for whoever is in the killer's group (a raid's too) when
// it opens, a member who was farther off included. Anyone else is told CLIENT's
// own word 675, "That corpse belongs to another player or group" (0x0085 3). A
// corpse no player was credited with (the town guards', a dummy's, one from before
// a restart) is anyone's, as every corpse was.
// From the kill's OpenAt (six minutes after the death, entity/corpseopen.go: the
// GM a GM's Live petition 5035) a corpse is anyone's too, a raid's included,
// whatever is left on it; it lies to 20 minutes after the death
// (entity/corpselinger.go). Outside a raid (a GM's Heirloom petition 2752,
// entity/corpsesolo.go) OpenAt is seven minutes after the death and the corpse
// lies 10, each opening putting its 10 back, ten times at most; the con line reads
// both from the kill and the World, so it tells either rule. Considering a corpse (0x0010 on it) says so in one line
// (corpseConLine).
//
// One the group finder put in the group (entity/groupfinder.go: auto join takes in whoever
// fits, asking no one) is of the group for what died after it joined alone: what the group
// killed before is not its, nor its merc's, to loot (killGroupHas). One invited is as ever.
//
// A Heroic Raid's corpse (KillCredit.Fought, entity/raidclose.go) is its fighters'
// alone instead, in the killer's group or not, and never anyone's.
//
// One looter at a time (petition 1540: "should only allow one person to
// loot corpse at a time"): while a corpse's window is open for one player, another
// opening it is told word 673, "That corpse is already being looted by another
// player" (0x0085 1). The window is let go when its looter closes it (0x0016),
// empties the corpse, or the corpse goes; and a holder no longer looting is passed
// over and its window closed: one out of the world, one that walked off
// (lootHoldReach beyond the corpse's reach), or one that has done nothing in it
// for lootHoldIdle.

// lootHoldIdle is how long an open window holds its corpse with nothing taken.
const lootHoldIdle = 60 * time.Second

// lootHoldReach is how far past a corpse's opening reach its looter may stand
// and still hold it.
const lootHoldReach float32 = 5

// lootRight is a corpse's kill group: the death it is of, the characters the
// kill counted for and the killer's group.
type lootRight struct {
	died  time.Time
	chars map[uint32]bool
	group uint32
	// openAt is when it is anyone's (KillCredit.OpenAt), zero never
	openAt time.Time
	// hcEarned: a Hardcore group's kill it earned alone (KillCredit.HCEarned,
	// entity/hcrules.go), which its members farther off may open too
	hcEarned bool
	// fought are a Heroic Raid's fighters (KillCredit.Fought), nil for any other
	// corpse
	fought map[uint32]bool
	// took and buffers are how many were in its fight (KillCredit.Took, droprules.go)
	took, buffers int
}

// heardKillRight takes a kill from the World (its lock held: never wait here)
// and keeps its kill group for the corpse.
func (h *NPCWindowHandler) heardKillRight(k entity.KillCredit) {
	if len(k.Players) == 0 && !k.Hardcore {
		return
	}
	r := lootRight{died: k.Died, chars: map[uint32]bool{}, group: k.Group, openAt: k.OpenAt, hcEarned: k.HCEarned, fought: k.Fought,
		took: k.Took, buffers: k.Buffers}
	if r.fought != nil {
		r.openAt = time.Time{}
	}
	for _, p := range k.Players {
		if r.fought == nil || r.fought[p.ServerID] {
			r.chars[p.ServerID] = true
		}
	}
	h.killRights.Store(k.NPCID, r)
}

// mayLoot reports whether the player may open the corpse of that death (the
// file's doc).
func (h *NPCWindowHandler) mayLoot(player *entity.Player, id entity.EntityID, died time.Time) bool {
	v, ok := h.killRights.Load(id)
	if ok && player != nil {
		if r := v.(lootRight); r.died.Equal(died) && r.fought != nil && !r.fought[player.CharServerID] {
			return false
		}
	}
	if player != nil && player.HardcoreBound() {
		return h.hardcoreMayLoot(player, v, ok, died)
	}
	if !ok {
		return true
	}
	r := v.(lootRight)
	if !r.died.Equal(died) || player == nil || r.chars[player.CharServerID] || r.fought[player.CharServerID] {
		return true
	}
	if h.killGroupHas(r, player) {
		return true
	}
	if !r.openAt.IsZero() && !h.lootClock().Before(r.openAt) {
		log.Printf("Loot: %s opens another's kill: anyone's %v after its death (not a raid's)", player.Name, r.openAt.Sub(r.died))
		return true
	}
	return false
}

// hardcoreMayLoot is mayLoot for a Hardcore character (entity/hcrules.go): only
// a corpse of a kill it, or its Hardcore group, earned alone, never once it is
// anyone's, never one no one was credited with.
func (h *NPCWindowHandler) hardcoreMayLoot(player *entity.Player, v any, ok bool, died time.Time) bool {
	if !ok {
		return false
	}
	r := v.(lootRight)
	if !r.died.Equal(died) {
		return false
	}
	if r.chars[player.CharServerID] {
		return true
	}
	return r.hcEarned && h.killGroupHas(r, player)
}

// killGroupHas reports the player in the killer's group now, and not put there by the group
// finder since the death (the file's doc).
func (h *NPCWindowHandler) killGroupHas(r lootRight, player *entity.Player) bool {
	if r.group == 0 || h.groupIDOf == nil || h.groupIDOf(player) != r.group {
		return false
	}
	return h.finderJoined == nil || !h.finderJoined(player).After(r.died)
}

// heldByOtherLocked reports whether another player's window holds the corpse
// (the file's doc); a holder no longer looting is let go of here, its window
// closed. Must be called with ls.mu held.
func (h *NPCWindowHandler) heldByOtherLocked(ls *lootState, sess *session.Session, npc *entity.NPC, now time.Time) (string, bool) {
	for s, open := range ls.open {
		if s == sess || open != npc.ServerID {
			continue
		}
		var holder *entity.Player
		if h.playerOf != nil {
			holder = h.playerOf(s)
		}
		reach := entity.InteractRange + npc.ReachExtra() + lootHoldReach
		switch {
		case holder == nil:
		case !entity.InRange(holder, npc, reach):
		case now.Sub(ls.since[s]) >= lootHoldIdle:
		default:
			return holder.Name, true
		}
		name := "a player gone"
		if holder != nil {
			name = holder.Name
		}
		log.Printf("Loot: %s's window on %q let go of (no longer looting)", name, npc.Name)
		delete(ls.open, s)
		delete(ls.since, s)
		delete(ls.keys, s)
		if holder != nil {
			queueReliable(s, protocol.OpcodeClientCloseLoot, closeLootPayload())
		}
	}
	return "", false
}

// lootClock is the time for the loot's holds (a test's stand-in, else now).
func (h *NPCWindowHandler) lootClock() time.Time {
	if h.lootNow != nil {
		return h.lootNow()
	}
	return time.Now()
}

// corpseConLine is the line a player considering a corpse is told (petition 5035: "When
// you con ... it should show a brief timer of how long is left till the corpse unlocks in
// the chat log"): to one not of the kill, "This corpse unlocks for everyone in M:SS."; to
// its owners, "Yours alone for M:SS more."; once it is anyone's, "Anyone may loot this
// corpse; it decays in M:SS." "" for a corpse no one loots (a pet's, an add's, the
// guards'), one gone, or none.
func (h *NPCWindowHandler) corpseConLine(sess *session.Session, npc *entity.NPC, decays time.Time) string {
	if npc == nil || !npc.Dead || npc.Owner != 0 || npc.CorpseBlocked() || (h.guardsKill != nil && h.guardsKill(npc.ServerID)) {
		return ""
	}
	died, lies := h.corpseOf(npc)
	if !lies {
		return ""
	}
	now := h.lootClock()
	if v, ok := h.killRights.Load(npc.ServerID); ok {
		if r := v.(lootRight); r.died.Equal(died) && (r.openAt.IsZero() || now.Before(r.openAt)) {
			var opener *entity.Player
			if h.playerOf != nil {
				opener = h.playerOf(sess)
			}
			mine := opener != nil && (r.chars[opener.CharServerID] || r.fought[opener.CharServerID] ||
				r.fought == nil && h.killGroupHas(r, opener))
			switch {
			case r.openAt.IsZero() && mine:
				return "This corpse is yours alone."
			case r.openAt.IsZero():
				return "This corpse belongs to another player or group."
			case mine:
				return "Yours alone for " + corpseClock(r.openAt.Sub(now)) + " more."
			}
			return "This corpse unlocks for everyone in " + corpseClock(r.openAt.Sub(now)) + "."
		}
	}
	if decays.IsZero() {
		return "Anyone may loot this corpse."
	}
	return "Anyone may loot this corpse; it decays in " + corpseClock(decays.Sub(now)) + "."
}

// corpseClock is a time left as M:SS, rounded up to the second, 0:00 at the least.
func corpseClock(d time.Duration) string {
	s := int((d + time.Second - 1) / time.Second)
	if s < 0 {
		s = 0
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// ConsideredCorpse tells a player who considers (targets) a corpse its line
// (corpseConLine), once a con. decays is when the corpse goes (World.CorpseDecaysAt).
func (h *NPCWindowHandler) ConsideredCorpse(sess *session.Session, npc *entity.NPC, decays time.Time) {
	if line := h.corpseConLine(sess, npc, decays); line != "" {
		SendClientMessage(sess, line)
	}
}
