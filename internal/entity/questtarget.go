package entity

import "github.com/eqoa/server/internal/session"

// QuestCopyTarget returns the client's id for a hostile copy of the NPC the
// player is talking to. The quest engine checks who the spawn belongs to.
// Wait for a visibility channel, then consider the change once, even if the
// player has picked another target. The normal client reply sets the target.
func (w *World) QuestCopyTarget(sess *session.Session, charID uint32, id EntityID) uint32 {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.CharServerID != charID || w.Players[p.ServerID] != p || p.IsDead() || p.lastQuestTarget == id {
		return NoAssist
	}
	foe := w.NPCs[id]
	if foe == nil || !foe.QuestSpawn || !foe.Temporary || foe.Dead || foe.HP <= 0 ||
		foe.NoSelect || foe.Owner != 0 || foe.NPCType&0x80 != 0 || !w.npcSharesLocked(foe, p) {
		return NoAssist
	}
	object := w.assistIDLocked(sess, foe)
	if object == NoAssist {
		return NoAssist
	}
	p.lastQuestTarget = id
	talker, ok := w.playerTargetLocked(p, sess).(*NPC)
	if !ok || talker.Temporary || talker.Dead || talker.NPCType&0x80 == 0 ||
		foe.CopyOf != talker.ServerID || !w.npcSharesLocked(talker, p) {
		return NoAssist
	}
	return object
}
