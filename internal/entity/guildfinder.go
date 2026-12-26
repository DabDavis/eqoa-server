package entity

import (
	"sort"
	"strconv"
	"strings"
)

// guildfinder.go: the world's side of the guild list players apply from
// (petition 7153). The applications themselves are the database's; the world
// keeps only how many wait on each guild, to remind its officers as they come
// into the world.

// GuildOfficerRank is the lowest rank that invites, and that sees and answers
// applications.
const GuildOfficerRank = 1

// GuildSummary is one guild as the list shows it.
type GuildSummary struct {
	ID              uint32
	Name            string
	Members, Online int
	Leader          string // a master's name, the lowest id's among several
}

// GuildSummaries is every guild with members, the most online first, then by
// name.
func (w *World) GuildSummaries() []GuildSummary {
	w.mu.RLock()
	defer w.mu.RUnlock()
	online := map[uint32]int{}
	for _, p := range w.Players {
		if p.GuildID != 0 {
			online[p.GuildID]++
		}
	}
	var out []GuildSummary
	for _, g := range w.guilds {
		if len(g.Members) == 0 {
			continue
		}
		s := GuildSummary{ID: g.ID, Name: g.Name, Members: len(g.Members), Online: online[g.ID]}
		if m := highest(g); m != nil {
			s.Leader = m.Name
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online > out[j].Online
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// GuildNamed is the guild called name (any case), else the one guild whose name
// begins with it; matches is how many begin with it when there is no one guild.
func (w *World) GuildNamed(name string) (g *Guild, matches int) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return nil, 0
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, o := range w.guilds {
		low := strings.ToLower(o.Name)
		if low == name {
			return o, 1
		}
		if strings.HasPrefix(low, name) {
			g, matches = o, matches+1
		}
	}
	if matches != 1 {
		return nil, matches
	}
	return g, 1
}

// GuildOfCharacter is the guild whose roster has the character id, or nil.
func (w *World) GuildOfCharacter(id uint32) *Guild {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.guildOfCharacterLocked(id)
}

func (w *World) guildOfCharacterLocked(id uint32) *Guild {
	for _, g := range w.guilds {
		if g.Members[id] != nil {
			return g
		}
	}
	return nil
}

// JoinGuildOffline adds the character m, who is not in the world, to g's
// roster as a member.
func (w *World) JoinGuildOffline(g *Guild, m GuildMember) error {
	var writes []guildWrite
	defer writeGuilds(&writes)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.guilds[g.ID] != g {
		return ErrNotInGuild
	}
	if w.guildOfCharacterLocked(m.ID) != nil || w.memberPlayerLocked(m.ID) != nil {
		return ErrInGuild
	}
	m.Rank = GuildRankMember
	g.Members[m.ID] = &m
	w.keepGuildLocked(&writes, g, false)
	return nil
}

// SetGuildApplicants sets how many applications wait on each guild (the
// database's count, at the start and after each change).
func (w *World) SetGuildApplicants(counts map[uint32]int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.guildApplicants = counts
}

// applicantsLine is what an officer of g is told as it comes into the world
// while applications wait, "" when none do. Must be called with the lock held.
func (w *World) applicantsLine(g *Guild, p *Player) string {
	n := w.guildApplicants[g.ID]
	if n == 0 || p.GuildRank < GuildOfficerRank {
		return ""
	}
	who := "1 player has"
	if n > 1 {
		who = strconv.Itoa(n) + " players have"
	}
	return who + " applied to join " + g.Name + ". Type /applications to see (on a PS2, /t applications)."
}
