package entity

import (
	"fmt"
	"slices"
	"sort"
	"time"
)

// mercsongs.go — a bard merc's songs and an enchanter merc's gifts to its
// team (the owner, 2026-11-11: "enchanter cast procs on party members and
// power. bard merc keeps buffs up since they are a lower cooldown").
//
// A bard's book's group songs (its anthems, dirges, Concerto to Harmony, the
// Power Jig line: two minutes and less, mostly, which a merc's book left out
// as a fight's buffs, mercBuffLasts) are kept up on its team, in a fight and
// out of one: each, the best rank of its line, sung again only as it wears off
// on the bard (its cast timed to land as the old one ends, or gone), the first
// of them that is ready by its level, so they come round in turn on their short
// recasts, while it has the power for them (its power's return is what it
// sings with). Its arts only above half its power (mercBardSpare): until then its songs
// went once and its arts took the rest, its songs gone two minutes on.
//
// A power song and a heal song are sung only to a need (the owner, 2026-12-02,
// Heirloom petition 3880: "a bard mercenary will sit and keep casting spells
// while you are idle until he goes oom"; his yes to "a power or healing song
// only when someone in the group is missing power or health, a buff song only
// once it has worn off"; one bard sang 645 songs in a day for a team at full):
// a song that gives power over time while one of the team it reaches, not the
// bard itself (its own power is mercSelfPowerTurnLocked's: a song it pays for
// would sing for itself for ever), lacks power; a song that heals over time
// while one of them (the bard too) lacks health (mercSongWantedLocked). A song
// that gives anything more (Marr's Blessing's AC beside its heal) is a buff
// song (mercSongNeeds), kept up whatever the need. Until
// then its songs were kept up whatever the need (the owner, 2026-11-29: "Bard
// songs aren't meant to be reactive, just continous"; Heirloom petition 3664),
// and each was sung again six seconds before it ended. A heal song (Hymn of
// Vigor, a heal over time of its team) is still one of its songs, not a heal
// waiting for a team mate under mercEmergencyPct (mercBardSongHeal).
//
// Of one line its songs are tried the strongest first
// (mercSongFigure), so a power path song (Celedonicus' Inspiring Performance,
// Power Groove, Power Vibe, Power Jig: PoT for 24 s on a 48 s recast) goes the
// moment it is ready, over the line's weaker song on, which a stronger song of
// its line still on, or on its way, keeps back (mercSongCoveredLocked); and a weaker song of the line
// stays in the book while the stronger cannot hold the line up alone
// (mercSongHolds), so the path's songs are sung in turn, each filling the
// others' gaps (the owner: "it should keep mana songs up and use the power
// path off cooldown also", then "also cause the bard merc to cast power jig,
// and the level 40, 50, 60 versions. The Power over time should quickly
// offset the cost").

// mercBardSpare is the share of its power a bard keeps for its songs: its
// arts only above it.
const mercBardSpare = 50

// classBard is the bard's class id.
const classBard = 5

// mercKeepsShort is whether a class's merc keeps a buff of under
// mercBuffLasts in its book: a bard's songs of its team (scope 1 or 2), an
// enchanter's power bursts (scope 1, power over time).
func mercKeepsShort(class int, s *CastSpell) bool {
	if s.Def.Duration <= 0 {
		return false
	}
	switch class {
	case classBard:
		return s.Scope == 1 || s.Scope == 2
	case classEnchanter:
		return s.Scope == 1 && mercGivesPower(s)
	}
	return false
}

// mercBardSongHeal is whether a spell of a bard's book is a heal song it
// keeps up (the file's doc): one that heals its team over time (scope 1 or 2,
// lasting) and that mercUseOf reads as a heal of the hurt.
func mercBardSongHeal(class int, s *CastSpell, u mercUse) bool {
	if class != classBard || u != useGroupHeal && u != useHoT || s.Scope != 1 && s.Scope != 2 || s.Def.Duration <= 0 {
		return false
	}
	return mercSongHeals(s)
}

// mercSongHolds is whether a song alone keeps its line up: sung again as it
// runs out, its recast no longer than it lasts.
func mercSongHolds(s *CastSpell) bool {
	return s.Recast <= s.Def.Duration
}

// mercSongLine is the line a bard's song is weighed in: its buff line, or for
// a heal over time, which has none (its stacking is its heal slot's: hot.go),
// its slot's, so the ranks of one heal song (Celebration of Vigor, Health,
// Life) are one line. Until then each was a line of its own: all three stayed
// in the book, none was up while another was on, and the bard sang the lower
// ones every two seconds, each held off by the stronger on (hotHeldLocked) and
// never on, and stood singing instead of following (Heirloom petition 3673).
func mercSongLine(s *CastSpell) string {
	if l := EffectLine(s); l != "" {
		return l
	}
	if mercSongHeals(s) {
		return fmt.Sprintf("hot slot %d", hotSlot(s))
	}
	return ""
}

// mercSameSongLine is whether two songs are of one line (mercSongLine).
func mercSameSongLine(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a == b || sameLine(a, b)
}

// mercSongUp is mercBuffUp for a bard's song: s, or a song of its line as
// strong, on effects with more than lead to run. A song of the book is weighed
// by what it gives (mercSongFigure), as the line's verdict weighs it
// (lineVerdict, since 2026-11-14), not by rank: by rank Harmony (55, PoT 30)
// on its owner read as Power Vibe (49, PoT 134) up, and Power Vibe was never
// sung again; one of no book's (another bard's) by mercBuffUp's rank.
func mercSongUp(book []mercSpell, effects []*ActiveEffect, s *CastSpell, now time.Time, lead time.Duration) bool {
	line, songLine, fig := BuffLine(s), mercSongLine(s), mercSongFigure(s)
	for _, e := range effects {
		if !e.Until.IsZero() && e.Until.Sub(now) <= lead {
			continue
		}
		if e.SpellID == s.SpellID {
			return true
		}
		if o := mercBookSpell(book, e.SpellID); o != nil {
			if mercSameSongLine(songLine, mercSongLine(o)) && mercSongFigure(o) >= fig {
				return true
			}
			continue
		}
		if sameLine(e.Line, line) && e.Rank >= lineRank(s) {
			return true
		}
	}
	return false
}

// mercBookSpell is the book's spell of that id, nil for none.
func mercBookSpell(book []mercSpell, id int) *CastSpell {
	for _, sp := range book {
		if sp.s.SpellID == id {
			return sp.s
		}
	}
	return nil
}

// mercSongCovered is whether a stronger song of s's line in the book is on
// the bard, or on its way (the file's doc): s, the weaker, waits for it to end
// (the owner, 2026-11-29: "stagger the power path spells, only cast lower once
// the higher is over and not off cooldown"). Until a song on its way counted,
// a bard began a line's every song in its first second, the weaker refused as
// they landed and their power spent: it had too little left for the path's
// strongest when it came ready. Must be called with the lock held.
func (w *World) mercSongCoveredLocked(ms *mercState, book []mercSpell, s *CastSpell, now time.Time) bool {
	line, fig := mercSongLine(s), mercSongFigure(s)
	for _, sp := range book {
		if sp.s == s || sp.use != useBuff || mercSongFigure(sp.s) <= fig || !mercSameSongLine(line, mercSongLine(sp.s)) {
			continue
		}
		if mercSongUp(book, ms.npc.Effects, sp.s, now, 0) || w.mercCastingLocked(ms, sp.s) {
			return true
		}
	}
	return false
}

// mercGivesPower is whether a spell gives power over time; mercGivesProc
// whether it puts a melee proc on its target.
func mercGivesPower(s *CastSpell) bool {
	for _, e := range s.Def.Effects {
		if !e.Self && (e.Kind == EffectStat && e.Stat == StatPoT && e.Amount > 0 || e.Kind == EffectPowerTick && e.Amount > 0) {
			return true
		}
	}
	return false
}

func mercGivesProc(s *CastSpell) bool {
	for _, e := range s.Def.Effects {
		if !e.Self && e.Kind == EffectProc {
			return true
		}
	}
	return false
}

// mercBuffUp is whether s (or a rank as good of its line) is on effects with
// more than lead to run.
func mercBuffUp(effects []*ActiveEffect, s *CastSpell, now time.Time, lead time.Duration) bool {
	line := BuffLine(s)
	for _, e := range effects {
		if e.SpellID == s.SpellID || sameLine(e.Line, line) && e.Rank >= lineRank(s) {
			if e.Until.IsZero() || e.Until.Sub(now) > lead {
				return true
			}
		}
	}
	return false
}

// mercCastingLocked is whether the merc has s on its way.
func (w *World) mercCastingLocked(ms *mercState, s *CastSpell) bool {
	for _, c := range w.mercCasts {
		if c.ms == ms && c.life == ms.life && c.spell.SpellID == s.SpellID {
			return true
		}
	}
	return false
}

// mercSongTurnLocked is a bard's song, if one is due (the file's doc). It
// reports a cast begun. Must be called with the lock held.
func (w *World) mercSongTurnLocked(ms *mercState, now time.Time) bool {
	m := ms.npc
	if ms.kit.Class != classBard || m.MaxPower <= 0 || w.ownFightLocked(ms.owner) {
		return false
	}
	book := ms.mercBook()
	// the strongest of each line first (the file's doc): a power path song
	// the moment it is ready
	songs := slices.Clone(book)
	sort.SliceStable(songs, func(i, j int) bool { return mercSongFigure(songs[i].s) > mercSongFigure(songs[j].s) })
	for _, sp := range songs {
		s := sp.s
		if sp.use != useBuff || s.Scope != 2 && s.Scope != 1 || !ms.mercReady(s, now) || w.mercCastingLocked(ms, s) {
			continue
		}
		if mercSongUp(book, m.Effects, s, now, s.CastTime+castLand) || w.mercSongCoveredLocked(ms, book, s, now) {
			continue
		}
		if !w.mercSongWantedLocked(ms, s) {
			continue // a power or heal song with no one short of it (the file's doc)
		}
		if s.Scope == 2 {
			w.mercCastLocked(ms, s, m.ServerID, true, now)
		} else {
			w.mercCastLocked(ms, s, m.ServerID, false, now)
		}
		return true
	}
	return false
}

// mercSongHeals is whether a song heals its team over time.
func mercSongHeals(s *CastSpell) bool {
	for _, e := range s.Def.Effects {
		if !e.Self && e.Kind == EffectHPTick && e.Amount > 0 {
			return true
		}
	}
	return false
}

// mercSongNeeds is what a song answers when that is all it gives its team:
// power over time (power), health over time (heal), or both. A song that
// gives anything more (Marr's Blessing's +200 AC beside its heal: Heirloom
// petition 2660, a buff kept up) answers none: a buff song.
func mercSongNeeds(s *CastSpell) (power, heal bool) {
	for _, e := range s.Def.Effects {
		switch {
		case e.Self:
		case e.Kind == EffectStat && e.Stat == StatPoT && e.Amount > 0, e.Kind == EffectPowerTick && e.Amount > 0:
			power = true
		case e.Kind == EffectHPTick && e.Amount > 0:
			heal = true
		default:
			return false, false
		}
	}
	return power, heal
}

// mercSongWantedLocked is whether a bard's song is wanted now (the file's
// doc): a buff song always (mercSongNeeds); a power song while one of the
// team it reaches, alive and not the bard, lacks power; a heal song while one
// of them, the bard too, lacks health. A group song's team is whom it lands
// on (mercLandLocked: mercSpellTeamLocked within its reach), another's the
// bard alone. Must be called with the lock held.
func (w *World) mercSongWantedLocked(ms *mercState, s *CastSpell) bool {
	power, heal := mercSongNeeds(s)
	if !power && !heal {
		return true
	}
	m := ms.npc
	team := []mercMate{{n: m}}
	if s.Scope == 2 {
		team = w.mercSpellTeamLocked(ms, s, true)
	}
	reach := s.Range
	if s.Def.ShareRadius > 0 {
		reach = s.Def.ShareRadius
	}
	for _, mm := range team {
		if !mm.alive() || mm.world() != m.World {
			continue
		}
		if x, y, z := mm.place(); reach > 0 && dist3(m.X, m.Y, m.Z, x, y, z) > reach {
			continue
		}
		if hp, top := mm.hp(); heal && hp < top {
			return true
		}
		if pw, top := mm.power(); power && mm.id() != m.ServerID && top > 0 && pw < top {
			return true
		}
	}
	return false
}

// mercTeamBuffTurnLocked is an enchanter's proc or lasting power on one of its
// team (its power bursts: mercpower.go). It reports a cast begun. Must be
// called with the lock held.
func (w *World) mercTeamBuffTurnLocked(ms *mercState, now time.Time) bool {
	m := ms.npc
	if ms.kit.Class != classEnchanter || m.MaxPower <= 0 || w.ownFightLocked(ms.owner) {
		return false
	}
	team := w.mercBuffTeamLocked(ms) // its whole group, on assist or aggressive (merccall.go)
	book := ms.mercBook()
	reaches := func(s *CastSpell, mm mercMate) bool {
		x, y, z := mm.place()
		return mercReaches(m, s, x, y, z, 0)
	}
	if m.Power*100 < m.MaxPower*mercBuffSpare {
		return false
	}
	for _, sp := range book {
		s := sp.s
		if sp.use != useBuff || sp.short || sp.fight || s.Scope != 1 || !ms.mercReady(s, now) || w.mercCastingLocked(ms, s) {
			continue
		}
		proc, power := mercGivesProc(s), mercGivesPower(s)
		if !proc && !power {
			continue
		}
		for _, mm := range team {
			if proc && mm.p == nil {
				continue // a merc's swings run no procs
			}
			if _, top := mm.power(); power && !proc && top <= 0 {
				continue
			}
			id := mm.id()
			if mm.p != nil && mm.tooLow(s) || !reaches(s, mm) || ms.mateBuffHeld(s, id, now) {
				continue
			}
			if buffOn(mm.effects(), s) || w.mercBuffComingLocked(ms, s, id) {
				continue
			}
			w.mercMateBuffedLocked(ms, s, id, now)
			w.mercCastLocked(ms, s, id, false, now)
			return true
		}
	}
	return false
}

// power is a team mate's power and its most.
func (mm mercMate) power() (pw, top int) {
	if mm.p != nil {
		return mm.p.Power, mm.p.MaxPowerNow()
	}
	return mm.n.Power, mm.n.MaxPower
}
