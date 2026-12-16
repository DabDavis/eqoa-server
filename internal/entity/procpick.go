package entity

import (
	"fmt"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
)

// procpick.go — one proc buff works at a hit (jibrish, 2026-12-07: "proc spells should not
// stack unless otherwise explicitly stated, this was a prior rule", on "Some enchanter proc
// spells, like rune of animation, are stacking with other proc buffs"). The prior rule is his
// of 2026-12-01 for what a hit on a player sets off ("spells dont stack with other spell unless
// otherwise specific ... this is for any kind of 'proc when hit' situation"); this is the same
// rule for what the bearer's own hits set off. Until then each offensive proc buff on a bearer
// rolled on its own at each of its melee hits (procRollsOf, procHealsLocked,
// procSpellsOnLocked), so Rune of Animation, an Anarchic or Chaotic proc, Stormlord's Rune, a
// class's own proc line (Stormblade, Night Breath, Crusader's Aura) and a Visage all fired
// beside each other.
//
// At each melee hit of a player or a pet, on a creature or in a duel, only one of the
// offensive proc buffs on the bearer works (ActiveEffect.offensiveProc: a proc's hit, a proc's
// heal or a spell a proc casts, set off by the bearer's hits): the first by rank (procRank).
// The others stay on, their icons, their times and every other part of them (stats, shields)
// as they are, and work again once they rank first, as the weaker when-hit effects do under
// the 2026-12-01 rule. One marked to stack (`"stacks": true` on its effects JSON's Offensive
// Proc: EffectRules.ProcStacks) works beside the one picked; no proc spell's words say it
// stacks, so none is marked. (The weaker kept on, dormant, is jibrish's, 2026-12-07: "your build
// staying unused for if the newer proc buff goes away, wears off is best"; the live game's
// overwrote it.)
//
// The live game's (checked 2026-12-07): the Ability Stacking Guide written after Class Balancing
// (2006-04-13; Cryptic Souls' copy "From EQOA News", Questmasters' id263) puts buffs in four
// categories, target, self, group/AoE and form, one of each per stat, but of damage
// shields/defensive procs and offensive procs "You can only have 1 of each active at one time":
// the categories never made one proc a category. Before it the players found the same: two spell
// procs did not stack, a weapon's proc stacked with a spell's (Allakhazam's forum, 2004-05-19,
// 2005-04-27; Downfall's with Veil and Shroud of Death, 2004-09-02), and after it Shroud of
// Death (46) overwrote the Death Knight familiar's proc buff (40) (SOE's shadowknight board,
// 2006-04-21). TestFourCategoriesOfProcBuffsMakeOneProc.
//
// The rank (jibrish, 2026-12-07: "crusader aura should always take precedence, you can rank
// them by MCA or not, with the users own MCA always taking precedence over non MCA's, then if
// its an epic spell, then by level"):
//  1. Crusader's Aura, always;
//  2. a master class's ability (an MCA: its classspells source "mca" or "master <name>",
//     World.spellRanks), the bearer's own (it cast it; a pet's, its owner) before another's,
//     before any that is not one;
//  3. a level-60 epic's ability (classspells "epic") before one that is not;
//  4. the higher level (spellpattern's);
//  5. of two still the same, the stronger at that hit (procWeightOf, ours: the order the
//     2026-12-01 rule weighs by, told to jibrish then): the most damage its procs can do to what
//     the hit lands on, each proc's figure at the top of its range (its bearer's stat's share
//     and its cap in it, the creature's resist of its kind and a debuffed creature's percent
//     more taken) times its chance in percent at that hit; with no damage between two, the most
//     healing, then power, then hate, then anything else; then the first on the bearer.
//
// Only a buff that can do something at that hit is ranked (ours): a proc for the undead alone
// does not hold the place on a living creature.
//
// Not of this rule: a weapon's own proc and the form a weapon gives (weaponproc.go: an item's,
// not a spell's), the heroic procs, a pet's template proc (Red Swarming Death's, which an era
// comment, Allakhazam 2004-10-12, says stacks with Largesse of Plague's), a cleric's mark or
// brand on a creature (markhit.go), and the procs and shields a hit on the bearer sets off
// (dshield.go, the 2026-12-01 rule).

// offensiveProc reports whether ae is an offensive proc buff: a proc's hit, a proc's heal or a
// spell a proc casts, set off by its bearer's own hits.
func (ae *ActiveEffect) offensiveProc() bool {
	if len(ae.procLines()) > 0 || (ae.Rules.ProcHeal > 0 && !ae.Rules.ProcHealDef) {
		return true
	}
	for _, ps := range ae.ProcSpells {
		if !ps.Defense {
			return true
		}
	}
	return false
}

// procWeight is how strong an offensive proc buff is at one hit: each of its parts' figure
// times its chance in percent, by kind (the file's doc).
type procWeight struct{ damage, heal, power, hate, other int }

// beats reports a stronger than b: more damage, then healing, power, hate and the rest.
func (a procWeight) beats(b procWeight) bool {
	for _, d := range [...]int{a.damage - b.damage, a.heal - b.heal, a.power - b.power, a.hate - b.hate, a.other - b.other} {
		if d != 0 {
			return d > 0
		}
	}
	return false
}

// procLineChance is one of ae's proc lines' chance a hit, in percent, for a bearer of those
// stats, as procRollsOf rolls it: a together effect's one roll (procChanceOf), else the line's
// own chance, else its buff's (its own, by DEX or by INT).
func procLineChance(ae *ActiveEffect, l MoreProc, stat func(Stat) int) int {
	if !ae.Rules.ProcTogether && l.Chance > 0 {
		return l.Chance
	}
	return procChanceOf(ae, stat)
}

// procAt is one hit's bearer and what its procs land on, for ranking them (procRankOf).
type procAt struct {
	stat   func(Stat) int // the bearer's stats
	bearer *Player        // whose stats a spell proc's figure reads: the bearer, a pet's owner, a merc's body (npcprocs.go)
	own    EntityID       // whose casts are the bearer's own: the player's, a pet's owner's
	undead func() bool    // whether what the hit landed on is undead
	// dealt is what n of a proc's damage of that resist comes to on what it lands on, with a
	// debuffed creature's percent more (pct); nil: n
	dealt func(resist Stat, n, pct int) int
	// ranks is each spell's master class, epic and level (World.spellRanks); nil: none known
	ranks map[int]database.SpellRank
}

// procRank is an offensive proc buff's place at one hit (the file's doc), compared in order.
type procRank struct {
	crusader, ownMaster, master, epic bool
	level                             int
	wt                                procWeight
}

// beats reports a ranks before b (the file's doc).
func (a procRank) beats(b procRank) bool {
	for _, d := range [...]int{b2i(a.crusader) - b2i(b.crusader), b2i(a.ownMaster) - b2i(b.ownMaster),
		b2i(a.master) - b2i(b.master), b2i(a.epic) - b2i(b.epic), a.level - b.level} {
		if d != 0 {
			return d > 0
		}
	}
	return a.wt.beats(b.wt)
}

// b2i is 1 for true.
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// crusadersAura reports a spell of that name the paladin's Crusader's Aura (its + and Ascended
// copies too), which always ranks first.
func crusadersAura(name string) bool {
	n := strings.ToLower(name)
	return strings.Contains(n, "crusader's aura") || strings.Contains(n, "crusaders aura")
}

// procRankOf is ae's place at the hit h (the file's doc).
func procRankOf(ae *ActiveEffect, h procAt) procRank {
	r := procRank{crusader: crusadersAura(ae.Name), level: ae.spellLevel, wt: procWeightOf(ae, h)}
	if sr, ok := h.ranks[ae.SpellID]; ok {
		r.master, r.epic = sr.Master, sr.Epic
		if sr.Level > 0 {
			r.level = sr.Level
		}
	}
	r.ownMaster = r.master && h.own != 0 && ae.Caster == h.own
	return r
}

// procWeightOf is how strong ae is at the hit h (the file's doc).
func procWeightOf(ae *ActiveEffect, h procAt) procWeight {
	var wt procWeight
	lines := ae.procLines()
	for _, l := range lines {
		if l.Proc <= 0 || (l.Undead && !h.undead()) {
			continue
		}
		n := max(l.ProcMax, l.Proc)
		if l.Scale != StatNone && l.ScalePct != 0 {
			n += h.stat(l.Scale) * l.ScalePct / 100
		}
		n = capAmount(n, l.Cap)
		if h.dealt != nil {
			n = h.dealt(l.Resist, n, l.DebuffedPct)
		}
		wt.damage += max(n, 0) * procLineChance(ae, l, h.stat)
	}
	if r := ae.Rules; r.ProcHeal > 0 && !r.ProcHealDef && (!r.ProcHealUndead || h.undead()) {
		n := r.ProcHeal
		if r.ProcHealScale != StatNone && r.ProcHealScalePct != 0 {
			n += h.stat(r.ProcHealScale) * r.ProcHealScalePct / 100
		}
		var chance int
		switch {
		case ae.Proc > 0 && len(lines) > 0 && (!ae.ProcUndead || h.undead()):
			chance = procLineChance(ae, lines[0], h.stat) // its heal comes with its first hit (procTapLocked)
		case r.ProcTogether:
			chance = procChanceOf(ae, h.stat)
		default:
			if chance = r.ProcHealChance; chance <= 0 {
				chance = procChancePct(h.stat(StatInt))
			}
		}
		wt.heal += max(n, 0) * chance
	}
	if h.bearer == nil {
		return wt // no one's stats to read a spell proc's figure off
	}
	for _, ps := range ae.ProcSpells {
		if ps.Defense || (ps.Undead && !h.undead()) {
			continue
		}
		chance := ps.Chance
		if ae.Rules.ProcTogether {
			chance = procChanceOf(ae, h.stat)
		} else if chance <= 0 {
			chance = procChancePct(h.stat(StatInt))
		}
		for _, e := range ps.Effects {
			n := procSpellTop(e, h.bearer)
			if e.Kind == EffectHPTick || e.Kind == EffectPowerTick {
				n *= max(int(ps.Duration/effectTick), 1)
			}
			switch {
			case !e.Self && (e.Kind == EffectHP || e.Kind == EffectHPTick) && n < 0:
				n = -n
				if h.dealt != nil {
					n = h.dealt(e.Resist, n, ps.DebuffedPct)
				}
				wt.damage += max(n, 0) * chance
			case e.Self && (e.Kind == EffectHP || e.Kind == EffectHPTick) && n > 0:
				wt.heal += n * chance
			case e.Self && (e.Kind == EffectPower || e.Kind == EffectPowerTick) && n > 0:
				wt.power += n * chance
			case e.Kind == EffectHate:
				wt.hate += max(n, -n) * chance
			default:
				wt.other += chance
			}
		}
	}
	return wt
}

// procSpellTop is a spell proc's effect's figure at the top of its range, as spellAmount makes
// it for the bearer p (its stat's and its level's share, its cap), with no dice.
func procSpellTop(e SpellEffect, p *Player) int {
	n := e.Amount
	if e.AmountMax > n && e.AmountMax > 0 {
		n = e.AmountMax
	}
	bonus := levelShare(e, p.Level)
	if e.Scale != StatNone && e.ScalePct != 0 {
		bonus += p.StatNow(e.Scale) * e.ScalePct / 100
	}
	if n < 0 {
		n -= bonus
	} else {
		n += bonus
	}
	return capAmount(n, e.Cap)
}

// procPick is what of effects works at one hit h (the file's doc): the offensive proc buff that
// ranks first and each one marked to stack, in effects' order; nothing else of effects.
func procPick(effects []*ActiveEffect, h procAt, now time.Time) []*ActiveEffect {
	var best *ActiveEffect
	var bestRank procRank
	stacks := 0
	for _, ae := range effects {
		if !now.Before(ae.Until) || !ae.offensiveProc() {
			continue
		}
		if ae.Rules.ProcStacks {
			stacks++
			continue
		}
		r := procRankOf(ae, h)
		if r.wt == (procWeight{}) {
			continue // nothing it can do at this hit: it holds no place (the file's doc)
		}
		if best == nil || r.beats(bestRank) {
			best, bestRank = ae, r
		}
	}
	if best == nil && stacks == 0 {
		return nil
	}
	out := make([]*ActiveEffect, 0, stacks+1)
	for _, ae := range effects {
		if ae == best || (ae.Rules.ProcStacks && now.Before(ae.Until) && ae.offensiveProc()) {
			out = append(out, ae)
		}
	}
	return out
}

// playerProcPickLocked is p's proc buffs that work at its melee hit on npc (procPick): each
// weighed by what it would do to npc. Must be called with the lock held.
func (w *World) playerProcPickLocked(p *Player, npc *NPC, now time.Time) []*ActiveEffect {
	return procPick(p.Effects, procAt{stat: p.StatNow, bearer: p, own: p.ServerID, ranks: w.spellRanks,
		undead: func() bool { return w.undeadLocked(npc) },
		dealt: func(resist Stat, n, pct int) int {
			more := procDebuffedMorePct(pct, npc, p.ServerID, now)
			return -creatureResists(resist, npc, -n*(100+more)/100, now) // as playerProcsLocked lands it
		}}, now)
}

// SetSpellRanks sets each spell's master class, epic and level (procRankOf).
func (w *World) SetSpellRanks(ranks map[int]database.SpellRank) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.spellRanks = ranks
}

// LoadSpellRanks reads each spell's master class, epic and level (database.SpellRanks) into
// the world, for the one-proc rule: at the start. Call it without the database held. It
// reports how many spells are a master class's and how many an epic's.
func (w *World) LoadSpellRanks(db *database.SQLiteDB) (masters, epics int, err error) {
	ranks, err := db.SpellRanks()
	if err != nil {
		return 0, 0, fmt.Errorf("spell ranks: %w", err)
	}
	for _, r := range ranks {
		if r.Master {
			masters++
		}
		if r.Epic {
			epics++
		}
	}
	w.SetSpellRanks(ranks)
	return masters, epics, nil
}
