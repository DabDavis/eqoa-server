package entity

import "github.com/eqoa/server/internal/session"

// chathidden.go — the quick chat's Commands > Privacy choices about whole
// channels: Ignore Guild and Restore Guild (0x0578 sub 13, {u8 show}), Ignore
// Shouts and Restore Shouts (0x0C01 sub 1, {u8 hear}). CLIENT keeps nothing of
// either: it sends the choice and prints whatever line comes (0x0468's 13 and
// 14 set m_showChat, which nothing reads), so the server holds the lines back.
// Until 2026-12-27 ours logged both and sent the lines all the same (petition
// 7671: "hide guild chat in menu does not work").
//
// A player's own line still comes back to it, as the group's does with its
// chat hidden (GroupChatHearers). A choice lasts to the logout, and over a keep
// restart (keep.go).

// SetGuildChatShown is Restore Guild (true) or Ignore Guild (false): the
// guild's chat is sent to the session's player or not. False with no player.
func (w *World) SetGuildChatShown(sess *session.Session, show bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	p.GuildChatHidden = !show
	return true
}

// GuildChatHearers is who hears p's line in the guild's chat: the guild's
// members in the world who have not hidden it, and p itself.
func (w *World) GuildChatHearers(guildID uint32, p *Player) []*Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []*Player
	for _, m := range w.Players {
		if guildID != 0 && m.GuildID == guildID && m.HearsGuildChatOf(p) {
			out = append(out, m)
		}
	}
	return out
}

// HearsGuildChatOf reports whether p is sent speaker's lines in the guild
// they share: its own always.
func (p *Player) HearsGuildChatOf(speaker *Player) bool {
	return !p.GuildChatHidden || p == speaker || speaker != nil && p.ServerID == speaker.ServerID
}

// SetShoutsHeard is Restore Shouts (true) or Ignore Shouts (false) for the
// session's player. False with no player.
func (w *World) SetShoutsHeard(sess *session.Session, heard bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	p.ShoutsHidden = !heard
	return true
}

// ShoutsHidden is the characters (by character id) in the world who chose
// Ignore Shouts: no shout goes to them but their own. Nil when nobody did.
func (w *World) ShoutsHidden() map[uint32]bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out map[uint32]bool
	for _, p := range w.Players {
		if p.ShoutsHidden {
			if out == nil {
				out = map[uint32]bool{}
			}
			out[p.CharServerID] = true
		}
	}
	return out
}
