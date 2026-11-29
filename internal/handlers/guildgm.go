package handlers

import (
	"fmt"
	"log"
	"strings"
	"unicode/utf16"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// guildgm.go — #makeguild <guild name> <character> (and /makeguild from a client that forwards a /command;
// the owner, 2026-11-29: "/makeguild guildname targetplayer" makes the target player the leader of that
// guild). A GM's (gmCommands); what it does to the guilds is entity/guildgm.go's GMMakeGuildLeader:
//
//   - the guild is named as a player's creation names it (0x0578 sub 1: the console's characters, at most 63
//     UTF-16 units, no two guilds alike in any case); none of that name: it is made, at no cost (a player's
//     creation costs nothing either);
//   - the character is named by its name, in the world or not (a guild keeps its offline members' records,
//     and the character's row gives its class, race and level), and becomes the guild's master; the guild's
//     other masters are set down one rank, to Elder, and stay in it;
//   - a character in another guild leaves it first as its own leave would (its lead handed on, the guild
//     ended when it was the last one): a GM's word is the owner's ruling, and a leave is a thing every player
//     may do at any time, so it is not refused.
//
// The guild's name: in quotes ("#makeguild \"Bad Boys\" Bob"), or every word but the last, which is the
// character ("#makeguild Bad Boys Bob"). Every client in the world that it concerns is told as the
// player's own commands tell it (guild.go): the character's client gets its guild whole (0x0468/1 and a /3
// a member) or its record and "Your guild rank has changed." (579); the guild's members online its record
// and the demoted ones'; the old guild's the removal and its new lead. The GM, the character and every
// demoted master online are told in a line; each use is a "live" line in gm_audit (database.AuditGMLive),
// as #reward's is.

const makeGuildUsage = `Usage: #makeguild <guild name> <character> - the character (online or not) made the guild's master, ` +
	`the guild made if there is none; quote a name of several words ("Bad Boys") or the last word is the character`

// makeGuildArgs reads #makeguild's text after the command: the guild's name and the character's. A name
// in double quotes is the name, the rest the character; else the last word is the character, the words
// before it the name.
func makeGuildArgs(text string) (guild, who string, ok bool) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, `"`) {
		end := strings.Index(text[1:], `"`)
		if end < 0 {
			return "", "", false
		}
		guild, who = strings.TrimSpace(text[1:1+end]), strings.TrimSpace(text[2+end:])
	} else {
		f := strings.Fields(text)
		if len(f) < 2 {
			return "", "", false
		}
		guild, who = strings.Join(f[:len(f)-1], " "), f[len(f)-1]
	}
	return guild, who, guild != "" && who != "" && !strings.Contains(who, " ")
}

// makeGuildCommand is #makeguild; text is the line after the command.
func (h *ChatHandler) makeGuildCommand(sess *session.Session, gm *entity.Player, text string) {
	if h.gameWorld == nil || h.guildGM == nil {
		h.gmReply(sess, "#makeguild: guilds are not served here")
		return
	}
	name, who, ok := makeGuildArgs(text)
	if !ok {
		h.gmReply(sess, makeGuildUsage)
		return
	}
	clean := consoleLine(name, guildNameMaxUnits*4)
	if clean != name || len(utf16.Encode([]rune(name))) > guildNameMaxUnits {
		h.gmReply(sess, fmt.Sprintf("#makeguild: %q is not a guild name a player could give (at most %d of the console's characters)",
			name, guildNameMaxUnits))
		return
	}
	s, ok := h.gmCharacter(sess, gm, who, "#makeguild")
	if !ok {
		return
	}
	m := entity.GuildMember{ID: s.serverID, Name: s.name}
	if s.p != nil {
		m.Class, m.Race, m.Level = s.p.Class, s.p.Race, s.p.Level
	} else if h.resets != nil {
		if rec, err := h.resets.GetByServerID(s.serverID); err == nil && rec != nil {
			m.Class, m.Race, m.Level = rec.TClass, rec.Race, rec.Level
		}
	}
	res, err := h.guildGM.gmMakeLeader(gm.Name, name, m)
	if err != nil {
		h.gmReply(sess, fmt.Sprintf("#makeguild: %v", err))
		return
	}
	h.makeGuildTold(sess, gm, res)
}

// makeGuildTold says to the GM what #makeguild did and audits it.
func (h *ChatHandler) makeGuildTold(sess *session.Session, gm *entity.Player, res entity.GMGuildLead) {
	g, m := res.Guild, res.Member
	var parts []string
	switch {
	case res.Created:
		parts = append(parts, fmt.Sprintf("guild %q made (id %d) with %s its master", g.Name, g.ID, m.Name))
	case res.WasRank == entity.GuildRankLeader && len(res.Demoted) == 0:
		parts = append(parts, fmt.Sprintf("%s was already the master of %q", m.Name, g.Name))
	default:
		parts = append(parts, fmt.Sprintf("%s is now the master of %q (id %d)", m.Name, g.Name, g.ID))
	}
	for _, d := range res.Demoted {
		parts = append(parts, fmt.Sprintf("%s set down to Elder", d.Name))
	}
	if res.Old != nil {
		switch {
		case res.OldEnded:
			parts = append(parts, fmt.Sprintf("%s left %q, which ended (no one left)", m.Name, res.Old.Name))
		case res.OldLead != nil:
			parts = append(parts, fmt.Sprintf("%s left %q, now led by %s", m.Name, res.Old.Name, res.OldLead.Name))
		default:
			parts = append(parts, fmt.Sprintf("%s left %q", m.Name, res.Old.Name))
		}
	}
	summary := strings.Join(parts, "; ")
	detail := fmt.Sprintf("#makeguild in the game, character %d: %s", m.ID, summary)
	if h.guildAudit != nil {
		who := database.GMEdit{AccountID: sess.AccountID(), Via: "game"}
		if a := sess.RemoteAddr(); a != nil {
			who.IP = a.IP.String()
		}
		if _, err := h.guildAudit.AuditGMLive(who, detail); err != nil {
			log.Printf("GM: #makeguild's audit line not written: %v", err)
		}
	}
	log.Printf("GM: account %d (%s): %s", sess.AccountID(), gm.Name, detail)
	h.gmReply(sess, "#makeguild: "+summary+".")
}

// SetGuildGM gives #makeguild the guilds and its audit log (database.SQLiteDB; nil: nothing audited).
func (h *ChatHandler) SetGuildGM(g *GuildHandler, a rewardAuditor) { h.guildGM, h.guildAudit = g, a }

// gmMakeLeader makes m the master of the guild named name (made if there is none) for GM gmName and tells
// every client it concerns (guildgm.go).
func (h *GuildHandler) gmMakeLeader(gmName, name string, m entity.GuildMember) (entity.GMGuildLead, error) {
	res, err := h.gameWorld.GMMakeGuildLeader(name, m)
	if err != nil {
		return res, err
	}
	g, rec := res.Guild, res.Member
	if res.WasRank == entity.GuildRankLeader && len(res.Demoted) == 0 {
		return res, nil // its master already, alone: nothing changed, no one told
	}
	tp := h.gameWorld.GuildMemberPlayer(rec.ID)
	// the guild it left
	if res.Old != nil && !res.OldEnded {
		h.broadcast(res.Old, nil, entity.BuildGuildRemoveMember(rec.ID))
		h.announceLead(res.Old, res.OldLead)
	}
	// its own client
	joined := res.WasRank < 0
	if tp != nil {
		if ts := h.gameWorld.FindSessionByEntityID(tp.ServerID); ts != nil {
			if joined {
				if res.Old != nil {
					queueReliable(ts, protocol.OpcodeGuildInfo, entity.BuildGuildReset())
				}
				h.sendFullGuild(ts, g)
				queueReliable(ts, protocol.OpcodeGuildInfo, entity.BuildGuildWord(entity.GuildWordJoined))
				h.gameWorld.MarkGuildAnnounced(tp)
			} else if res.WasRank != entity.GuildRankLeader {
				queueReliable(ts, protocol.OpcodeGuildInfo, entity.BuildGuildWord(entity.GuildWordRank))
			}
			SendColoredChat(ts, fmt.Sprintf("GM %s has made you the master of the guild %s.", gmName, g.Name), 255, 255, 0)
		}
	}
	// the guild's members online: the character's record (a newcomer's client has it whole) and the
	// demoted masters'
	var msgs [][]byte
	msgs = append(msgs, entity.BuildGuildMember(rec, tp != nil))
	if joined {
		msgs = append(msgs, entity.BuildGuildAdded(gmName, rec.Name))
	}
	for _, d := range res.Demoted {
		msgs = append(msgs, entity.BuildGuildMember(d, h.gameWorld.GuildMemberPlayer(d.ID) != nil))
	}
	for _, o := range h.gameWorld.GuildMembers(g.ID) {
		if o == tp && joined {
			continue
		}
		h.sendTo(o, msgs...)
	}
	for _, d := range res.Demoted {
		if dp := h.gameWorld.GuildMemberPlayer(d.ID); dp != nil {
			h.sendTo(dp, entity.BuildGuildWord(entity.GuildWordRank))
			if ds := h.gameWorld.FindSessionByEntityID(dp.ServerID); ds != nil {
				SendColoredChat(ds, fmt.Sprintf("GM %s has made %s the master of the guild %s; you are now an Elder.",
					gmName, rec.Name, g.Name), 255, 255, 0)
			}
		}
	}
	return res, nil
}
