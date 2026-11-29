package entity

import (
	"sort"
	"strings"
)

// guildgm.go — a GM's #makeguild (handlers/guildgm.go; the owner, 2026-11-29: "/makeguild guildname
// targetplayer" makes the target player the leader of that guild). The character is named by its database
// id with its record (online or not: a guild keeps its offline members' records too, so nothing here needs
// the character in the world); the guild by name, as a player's creation names it (trimmed, no two alike
// in any case).
//
//   - No guild of that name: it is made, the character its master, as a player's creation makes it
//     (CreateGuild), with no cost (a player's creation has none either).
//   - The guild: the character becomes its master (GuildRankLeader); every other master is set one rank
//     down, to Elder (GuildRankElder): kept in the guild, not removed. A guild may have several masters
//     (petition 2976), and the GM's word is that this one leads it, so none is left beside it.
//   - The character in another guild: it leaves that one first as a member's own leave does (LeaveGuild:
//     a departing master hands the guild to its highest member still playing, the last one out ends it).

// GuildRankElder is the rank below master (CLIENT's sRankWords: 2 Elder, word 539).
const GuildRankElder = GuildRankLeader - 1

// GMGuildLead is what #makeguild did: the guild (made or not), the character's record in it and its rank
// before (-1: it was not in it), the masters set down to Elder, and the guild it left (nil if none), whether
// that one ended and who leads it now (nil: unchanged or ended).
type GMGuildLead struct {
	Guild    *Guild
	Created  bool
	Member   GuildMember
	WasRank  int
	Demoted  []GuildMember
	Old      *Guild
	OldEnded bool
	OldLead  *GuildMember
}

// GMMakeGuildLeader makes the character m (m.ID its database id; its name, class, race and level its
// record's, refreshed from its Player when it is in the world) the master of the guild named name, made if
// there is none (guildgm.go). ErrGuildName: an empty name.
func (w *World) GMMakeGuildLeader(name string, m GuildMember) (GMGuildLead, error) {
	var writes []guildWrite
	defer writeGuilds(&writes)
	w.mu.Lock()
	defer w.mu.Unlock()
	name = strings.TrimSpace(name)
	if name == "" || m.ID == 0 {
		return GMGuildLead{}, ErrGuildName
	}
	if w.guilds == nil {
		w.guilds = make(map[uint32]*Guild)
	}
	p := w.memberPlayerLocked(m.ID)
	if p != nil {
		m.Name, m.Class, m.Race, m.Level = p.Name, p.Class, p.Race, p.Level
	}
	var g *Guild
	for _, x := range w.guilds {
		if strings.EqualFold(x.Name, name) {
			g = x
			break
		}
	}
	res := GMGuildLead{WasRank: -1}
	// the guild it is in now, by its record (offline too)
	for _, x := range w.guilds {
		if x.Members[m.ID] != nil && x != g {
			res.Old = x
			break
		}
	}
	if res.Old != nil {
		res.OldEnded, res.OldLead = w.removeLocked(res.Old, m.ID)
		if res.OldLead != nil {
			lead := *res.OldLead
			res.OldLead = &lead
		}
		w.keepGuildLocked(&writes, res.Old, res.OldEnded)
	}
	if g == nil {
		w.nextGuildID++
		g = &Guild{ID: w.nextGuildID, Name: name, Members: map[uint32]*GuildMember{}}
		w.guilds[g.ID] = g
		res.Created = true
	}
	res.Guild = g
	rec := g.Members[m.ID]
	if rec != nil {
		res.WasRank = rec.Rank
		rec.Name, rec.Class, rec.Race, rec.Level = m.Name, m.Class, m.Race, m.Level
	} else {
		rec = &GuildMember{ID: m.ID, Name: m.Name, Class: m.Class, Race: m.Race, Level: m.Level}
		g.Members[m.ID] = rec
	}
	rec.Rank = GuildRankLeader
	if p != nil {
		p.GuildID, p.GuildName, p.GuildRank, p.GuildMOTD = g.ID, g.Name, GuildRankLeader, g.Charter
	}
	for _, o := range g.Members {
		if o.ID == m.ID || o.Rank != GuildRankLeader {
			continue
		}
		o.Rank = GuildRankElder
		if op := w.memberPlayerLocked(o.ID); op != nil && op.GuildID == g.ID {
			op.GuildRank = GuildRankElder
		}
		res.Demoted = append(res.Demoted, *o)
	}
	sort.Slice(res.Demoted, func(i, j int) bool { return res.Demoted[i].ID < res.Demoted[j].ID })
	res.Member = *rec
	w.keepGuildLocked(&writes, g, false)
	return res, nil
}
