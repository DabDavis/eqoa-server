package entity

import (
	"fmt"
	"log"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// lifetap.go — what a spell takes for its caster, and what it costs it.
//
// A life tap's damage heals its caster (F3 20261025-215541, a GM: the
// necromancer's tap line "is supposed to heal you as well for the damage it
// deals"; -215810: "bloodleech and other lifetaps not draining hp"). The
// lines say so in several ways, all EQOA-Data's: "Decrease Drain HP by 156"
// (Spirit Tap), "Drain HP by 22 and transfer to caster" (Life Draw), "Drain
// HP by 500 give self; Increase 20% based on INT" (the shadow knight's
// Bloodleech), "Decrease HP by 76 and transfer to caster" (Lifespike); a
// stat or power drained is the caster's for as long as the target lacks it
// ("Drain STR by 10 and give to self, 60sec", the paladin's "Drain Power by
// 39 to self"); "Decrease Drain Group HP by 125" heals the caster's group.
// Until now the words after the hit were cut off and the tap was a plain
// nuke.
//
// A pact heals its target and costs its caster (F3 20261025-214751, a GM:
// "damaging the necromancer, and healing the target. The damage is Arcane
// Resistance on the player and can be resisted with higher AR ... pacts
// should do more damage than the heal if unresisted ... the necro should be
// able to kill themselves with pacts if they overdo it"): "Target, Increase
// Hitpoints by 25, Decrease Hitpoints by 50 to Self" (Gloom Pact), "...
// by 90 Self Only", "Decrease 270 Hitpoints to Self", "Decrease Hitpoints
// 360 to Self". The price was unread, so a pact was a small heal. Every pact
// in the lists costs twice its heal and every covenant three times, but one:
// Infernal Pact's 1820 (tools/fix_taps_pacts.py makes it 1080).
//
// Here:
//   - an effect marked Self lands on the caster, once a cast, before the
//     targets (landOnCasterLocked): a price in hit points, less the share
//     the caster's resist of the price's own element takes, whole when it
//     names none (payPriceLocked; resist.go, the one rule on this
//     server for a resist's share, as the sparring dummy's strikes take
//     theirs: 75% at the cap of 315, in proportion below it, and at the cap
//     a chance to fail wholly or in part); it can kill. A gain in hit points or power is the
//     caster's own; a stat changed lasts the line's duration as an effect of
//     the spell's name on the caster;
//   - a drained effect lands on its target as before, and then the caster
//     (or each of its group in range) gains what was taken: a tap's figure in
//     hit points (what its hit did, on a sky twin: tapTake), the power, or the
//     stat for the line's duration (drainLocked);
//   - a cast is harmful by what it does to its target: a price does not make
//     a pact one, so it is cast at a friend, oneself included, and on oneself
//     the price is paid first and the heal comes after.
//
// The resist's share below the cap is the server's own, not measured; so is healing the
// whole figure of a tap that kills (EverQuest's taps do).

// DrainTo is where a drained effect's take goes.
type DrainTo int

const (
	DrainNone   DrainTo = iota
	DrainCaster         // the caster: a life tap, a stat or power taken
	DrainGroup          // the caster's group in range: "Drain Group HP"
)

var (
	// the words that send the take to the caster or its group, longest
	// first where one ends another
	transferWords = []struct {
		words string
		to    DrainTo
	}{
		{"and transfer to caster", DrainCaster}, {"transfer to caster", DrainCaster},
		{"and gives to self", DrainCaster}, {"and give to self", DrainCaster},
		{"gives to self", DrainCaster}, {"give to self", DrainCaster},
		{"gives self", DrainCaster}, {"give self", DrainCaster},
		{"and gives to group", DrainGroup}, {"and give to group", DrainGroup},
		{"gives to group", DrainGroup}, {"give to group", DrainGroup},
	}
	// the words that put an effect on the caster instead of the target
	selfWords = []string{"self only", "to self", "to caster"}
	// "Increase Self AC by 500", "Increase Caster HP by 1160"
	reSelfSubject = regexp.MustCompile(`^(increase|decrease|buff|debuff|drain|raise|lower|heal)\s+(?:self|caster)\s+(.+)$`)
	// a price with no "by": "Decrease 270 Hitpoints", "Decrease Hitpoints 360"
	reNumBefore = regexp.MustCompile(`^(increase|decrease|drain)\s+(\d+)\s+(hitpoints|hit points|hp|health|power)$`)
	reNumAfter  = regexp.MustCompile(`^(increase|decrease|drain)\s+(hitpoints|hit points|hp|health|power)\s+(\d+)$`)
	// "Drain Group HP by 125", "Increase Group Power by 300"
	reGroupPool = regexp.MustCompile(`\bgroup\s+(hp|hitpoints|hit points|health|power)\b`)
)

// cutWords takes the first whole-word occurrence of words out of part,
// reporting whether there was one.
func cutWords(part, words string) (string, bool) {
	padded := " " + part + " "
	i := strings.Index(padded, " "+words+" ")
	if i < 0 {
		return part, false
	}
	return strings.Join(strings.Fields(padded[:i]+" "+padded[i+len(words)+2:]), " "), true
}

// splitTransfer takes a clause's words of transfer out of it: where what it
// takes goes, and whether it is the caster's own. What is left is read as
// any clause is; it is "" when the clause was those words alone ("Decrease
// STA by 30, give to self").
func splitTransfer(part string) (string, DrainTo, bool) {
	to, self := DrainNone, false
	for _, t := range transferWords {
		if rest, ok := cutWords(part, t.words); ok {
			part, to = rest, t.to
			break
		}
	}
	for _, w := range selfWords {
		if rest, ok := cutWords(part, w); ok {
			part, self = rest, true
		}
	}
	part = strings.TrimSpace(strings.TrimSuffix(part, " to target")) // Defile's other half
	if m := reSelfSubject.FindStringSubmatch(part); m != nil {
		part, self = m[1]+" "+m[2], true
	}
	if strings.HasSuffix(part, " self") {
		part, self = strings.TrimSuffix(part, " self"), true
	} else if part == "self" {
		part, self = "", true
	}
	if m := reGroupPool.FindStringSubmatch(part); m != nil {
		part = strings.Replace(part, m[0], m[1], 1)
		if to == DrainNone {
			to = DrainGroup
		}
	}
	// a number before or after its "hitpoints", with no "by"
	if m := reNumBefore.FindStringSubmatch(part); m != nil {
		part = m[1] + " " + m[3] + " by " + m[2]
	} else if m := reNumAfter.FindStringSubmatch(part); m != nil {
		part = m[1] + " " + m[2] + " by " + m[3]
	}
	return strings.TrimSpace(part), to, self
}

// resolveTransfer is what a clause's words of transfer make of one of its
// effects, by its verb and sign: a drain gives what it takes to the caster
// (or the group) whatever else it says ("Drain Power by 39 to self" is the
// paladin's power taken, not paid); a decrease that gives to the caster is a
// drain too ("Decrease STA by 15 and gives to self"); an increase that gives
// to self is the caster's own ("Increase AC by 85 give Self"), and one of
// the group's pool a plain heal where the spell lands ("Group, Increase
// Group HP by 500"); otherwise "to Self" puts it on the caster.
func resolveTransfer(verb string, sign int, to DrainTo, self bool) (DrainTo, bool) {
	if verb == "drain" {
		if to == DrainNone {
			to = DrainCaster
		}
		return to, false
	}
	if to != DrainNone {
		switch {
		case sign < 0:
			return to, false
		case to == DrainCaster:
			return DrainNone, true
		}
		return DrainNone, false
	}
	return DrainNone, self
}

// transferFrom gives the effects from index i on a clause's words of
// transfer that were read before them (a clause cut in two, or a clause of
// those words alone, which are the effect before it's).
func (d *SpellDef) transferFrom(i int, verb string, to DrainTo, self bool) {
	if to == DrainNone && !self {
		return
	}
	for j := max(i, 0); j < len(d.Effects); j++ {
		e := &d.Effects[j]
		if e.Drain != DrainNone || e.Self {
			continue
		}
		sign := 1
		if e.Amount < 0 {
			sign = -1
		}
		e.Drain, e.Self = resolveTransfer(verb, sign, to, self)
	}
}

// landOnCasterLocked lands what the cast does to its caster (its effects
// marked Self), once, before the targets, and returns the cast as its
// targets have it: those effects left out. A price the caster cannot pay
// kills it.
func (w *World) landOnCasterLocked(cs *castState, caster *Player, sess *session.Session, now time.Time) *castState {
	d := &cs.spell.Def
	var own []SpellEffect
	for _, e := range d.Effects {
		if e.Self {
			own = append(own, e)
		}
	}
	if len(own) == 0 {
		return cs
	}
	rest := make([]SpellEffect, 0, len(d.Effects)-len(own))
	for _, e := range d.Effects {
		if !e.Self {
			rest = append(rest, e)
		}
	}
	out := *cs
	out.spell.Def.Effects = rest
	own = heroicHealEffects(cs, caster, own) // heroicmarks.go

	var mods, shared StatMods
	stats, group, sharedStats, always := false, false, false, false
	sharedPower := 0
	// a price before a gift (a pact's: price first, then heal; Celedonicus'
	// Grand Finale's -5000 before its +5000, so a full bard pays and is
	// given back rather than given nothing and charged)
	sort.SliceStable(own, func(i, j int) bool { return own[i].Amount < 0 && own[j].Amount >= 0 })
	for _, e := range own {
		n := spellAmountOf(e, caster, cs.spell.SpellID) // its own running share left out of its scale (cast.go)
		switch e.Kind {
		case EffectHP:
			if n < 0 {
				w.payPriceLocked(cs, caster, sess, -n, e, now)
			} else {
				w.healLocked(caster, sess, caster, n, cs.spell.healKind())
			}
		case EffectPower:
			caster.Power = min(max(caster.Power+n, 0), caster.MaxPowerNow())
			caster.StatsDirty = true
			if e.ShareGroup && n > 0 {
				sharedPower += n // Destroy Contraption's power for the group
				group = true
			}
		case EffectStat:
			mods.add(e.Stat, n)
			stats = true
			if e.ShareGroup {
				shared.add(e.Stat, n)
				group, sharedStats = true, true
			}
		}
		always = always || e.ShareAll
	}
	lasting := d.Duration > 0
	if stats && lasting && !caster.IsDead() {
		w.casterShareLocked(cs, caster, mods, now)
		if len(rest) == 0 {
			// every part was its caster's (and its group's) share, which lasts
			// as its own effect: the cast left for its targets is nothing, and
			// its duration alone made a second, empty effect of the spell's
			// name on each, "a duration over nothing" (lastingParts), shown as
			// the song twice (Live petition 5724: a bard's Chant of
			// Battle, a PB AE song, listed twice after one cast)
			out.spell.Def.Duration = 0
		}
	}
	// a mastery's form of it shares the group's part with the caster's group
	// in its radius (the user, 2026-11-01: "SK drain should land on themself
	// by default, CM may allow group"): its stats for the spell's time, its
	// power at once
	if group && !caster.IsDead() && (always || w.masterySpellLocked(cs.spell.SpellID)) {
		for _, m := range w.groupMembersLocked(caster) {
			if m == caster || m.IsDead() || m.World != caster.World || outOfRange(caster, m.X, m.Y, m.Z, groupShareReach(cs)) {
				continue
			}
			if lasting && sharedStats {
				w.shareOnLocked(cs, caster, m, shared, now)
			}
			if sharedPower > 0 {
				was := m.Power
				m.Power = min(m.Power+sharedPower, m.MaxPowerNow())
				m.StatsDirty = true
				w.dpsPowerLocked(caster.ServerID, m.ServerID, m.Power-was) // the meter's power given (dpsheal.go)
			}
		}
		// the group's mercs take it as its players do (petition 1909:
		// Celedonicus' Grand Finale's +5000 reached no merc)
		for _, id := range w.groupMercsLocked(caster, nil, groupShareReach(cs)) {
			w.shareOnMercLocked(cs, caster, w.NPCs[id], shared, sharedStats && lasting, sharedPower, now)
		}
	}
	return &out
}

// groupShareReach is how far a group's share reaches its caster's group:
// the workbook's radius of the spell, else its range.
func groupShareReach(cs *castState) float32 {
	if r := cs.spell.Def.ShareRadius; r > 0 {
		return r
	}
	return cs.spell.Range
}

// payPriceLocked takes a price of n hit points off the caster, the price
// effect e's: less the share of the caster's resist that e names (its JSON
// "resist", on the player's line: elemental.go; the legacy model's
// resist.go RollPactResist, 90% at 315: petition 1532's scale); a price that
// names none, or "none", is taken whole (priceResist). The figure on the
// caster, a line saying it, and a death when nothing is left.
//
// Until 2026-12-16 every price was cut by the caster's arcane resist,
// whatever its effect said (petition 1532, the owner 2026-11-11): the
// Doomseeker's Sacrifice, which every era source says kills its caster ("Large
// heal, kills caster"), cost a resist-capped caster a tenth; Defile's price,
// "DR resistable self damage", went by arcane; Subversion's, "unresistable self
// damage", by arcane too. jibrish on the master class audit, 2026-12-16: "oh yeah
// thats bad, fix it": each price's own resist decides.
func (w *World) payPriceLocked(cs *castState, caster *Player, sess *session.Session, n int, e SpellEffect, now time.Time) {
	resist := 0
	st, resisted := priceResist(e)
	if resisted {
		resist = caster.StatNow(st)
	}
	res := resolvePlayerElemental(playerElem{d0: n, resist: resist, pact: true, noFloor: true})
	share, how, taken := res.Share, res.How, res.Taken
	log.Printf("Cast: %s's %q costs %s %d of %d hit points (resist %.0f%%; HP %d)",
		caster.Name, cs.spell.Name, caster.Name, taken, n, share*100, caster.HP)
	switch {
	case sess == nil:
	case resisted:
		w.sendChatToSession(sess, fmt.Sprintf("%s costs you %d hit points (%s).", cs.spell.Name, taken, resistWords(share, how)))
	default:
		w.sendChatToSession(sess, fmt.Sprintf("%s costs you %d hit points.", cs.spell.Name, taken)) // no resist of its own
	}
	if taken <= 0 {
		return
	}
	caster.HP = max(caster.HP-taken, 0)
	caster.StatsDirty = true
	w.tellAmountLocked(caster, sess, caster.ServerID, -taken, 0) // a price on the caster: untagged (numbertags.go)
	if caster.HP <= 0 {
		caster.setDeathCause(CauseSelf, "their own spell") // hardcore.go
		w.playerDiedLocked(sess, caster, now)
	}
}

// priceResist is the resist a price effect is cut by: its own resist when
// that is an element's (fire, cold, lightning, poison, disease, arcane), and
// false for none: no resist named, "none" (Unresistable), or one a player has
// no figure of (mind, a melee kind), so the price is taken whole.
func priceResist(e SpellEffect) (Stat, bool) {
	if e.Unresistable || e.Resist < StatFR || e.Resist > StatAR {
		return StatNone, false
	}
	return e.Resist, true
}

// selfCostLocked takes a self spell's own price of n hit points off its
// bearer, in full, where the spell's line or its workbook effects put the loss
// on the caster alone (a GM's PR #1, a GM's ruling of 2026-10-29: "You
// could definitely kill yourself with lich form, pacts and so on. That was a
// drawback people had to actively manage with remove illusion."): the
// shaman's five Cannibalize ranks' "Decrease Hitpoints by N" at the landing
// (ownPrice: until then healLocked was handed a negative heal, which heals
// nothing, and Cannibalize gave its power for nothing), and the shadow
// knight's Cursed Flesh's "Decrease HP per tic by 800" at each tick
// (runTickLocked, where a player's own damage tick did nothing). The figure on
// the bearer and, when say, a line saying it. Either may kill, as a pact's
// price does (payPriceLocked), and as the Lich form's price over time does
// (regen.go; the owner, 2026-11-10: a price over time can kill, as the ruling
// says): it reports the death, so nothing more of the spell lands and its
// tick does no more. A pact's price, a clause "... to Self", stays
// payPriceLocked's, resisted.
func (w *World) selfCostLocked(name string, p *Player, sess *session.Session, n int, say bool, now time.Time) bool {
	if n <= 0 || p.IsDead() {
		return false
	}
	log.Printf("Cast: %q costs %s %d hit points (HP %d)", name, p.Name, n, p.HP)
	if say && sess != nil {
		w.sendChatToSession(sess, fmt.Sprintf("%s costs you %d hit points.", name, n))
	}
	p.HP = max(p.HP-n, 0)
	p.StatsDirty = true
	w.tellAmountLocked(p, sess, p.ServerID, -n, 0) // a price on the bearer: untagged (numbertags.go)
	if p.HP > 0 {
		return false
	}
	p.setDeathCause(CauseSelf, "their own spell") // hardcore.go
	w.playerDiedLocked(sess, p, now)
	return true
}

// ownPrice reports whether the spell's lost hit points on t are its caster's
// own price (selfCostLocked): a self spell landing on its caster that reaches
// no one else. A self spell with an area (the custom races' Giant's Stomp and
// Tail Sweep, Frost Breath: the workbook's player-based areas) hits the
// creatures round its caster with that figure and costs the caster nothing; a
// potion's price is paid as it is drunk (potion.go usePotion).
func (s *CastSpell) ownPrice(caster, t *Player) bool {
	return t == caster && s.Def.Target == TargetSelf && s.Area.Centre == AreaNone && s.Travel == nil && s.Familiar == nil
}

// casterShareLocked puts a cast's stat changes on its caster for the line's
// duration: an effect of the spell's name (its id negated, so it is not the
// one the spell leaves on a target, oneself included). A share landed this
// same moment (a second stat of one line) is added to it.
func (w *World) casterShareLocked(cs *castState, caster *Player, mods StatMods, now time.Time) {
	w.shareOnLocked(cs, caster, caster, mods, now)
}

// shareOnLocked is casterShareLocked's on any bearer of the caster's side
// (a mastery's scream's group: landOnCasterLocked).
func (w *World) shareOnLocked(cs *castState, caster, bearer *Player, mods StatMods, now time.Time) {
	until := now.Add(cs.spell.Def.Duration)
	id := -cs.spell.SpellID
	for _, e := range bearer.Effects {
		if e.SpellID == id && e.Until.Equal(until) {
			speed := bearer.SpeedNow()
			e.Mods.sum(mods)
			w.effectsChangedLocked(bearer, speed)
			return
		}
	}
	ae := &ActiveEffect{SpellID: id, Name: cs.spell.Name, Icon: cs.spell.Icon,
		Caster: caster.ServerID, Until: until, Mods: mods, Line: BuffLine(&cs.spell), Rank: cs.spell.Level}
	if !w.shareTakesLocked(bearer, ae) { // only the best of a line (buffline.go)
		return
	}
	w.dropLineLocked(bearer, ae)
	w.addEffectLocked(bearer, ae, now)
}

// shareOnMercLocked is shareOnLocked's and the shared power's for a merc of
// the caster's group: its stats an effect on it for the spell's time (as a
// buff on a pet: putOnPetLocked; its body takes them, syncMercBody), its
// power at once. Must be called with the lock held.
func (w *World) shareOnMercLocked(cs *castState, caster *Player, m *NPC, mods StatMods, stats bool, power int, now time.Time) {
	if m == nil || m.Dead {
		return
	}
	if stats {
		ae := &ActiveEffect{SpellID: -cs.spell.SpellID, Name: cs.spell.Name, Icon: cs.spell.Icon,
			Caster: caster.ServerID, Until: now.Add(cs.spell.Def.Duration), Mods: mods}
		if putOnPetLocked(m, &cs.spell, ae) == nil {
			m.syncEffectMaxHP()
		}
	}
	if power > 0 && m.MaxPower > 0 {
		was := m.Power
		m.Power = min(m.Power+power, m.MaxPower)
		w.dpsPowerLocked(caster.ServerID, m.ServerID, m.Power-was) // the meter's power given (dpsheal.go)
	}
}

// drainLocked gives the caster (or its group) what one drained effect took
// from its target: n hit points (a tap's figure, whole, though it killed),
// n power, or n of the stat for the line's duration.
func (w *World) drainLocked(cs *castState, caster *Player, sess *session.Session, e SpellEffect, n int, now time.Time) {
	if e.Drain == DrainNone || n <= 0 || caster.IsDead() {
		return
	}
	n = drainShare(e, n)
	if n <= 0 {
		return
	}
	switch e.Kind {
	case EffectHP:
		n += heroicHealBonus(caster)
		for _, p := range w.drainersLocked(cs, caster, e.Drain) {
			w.healLocked(caster, sess, p, n, cs.spell.healKind()) // a tap's take: its heal (numbertags.go)
		}
		if e.Drain == DrainGroup {
			w.drainToPetLocked(caster, sess, cs.spell.Range, n, cs.spell.healKind())
		}
		log.Printf("Cast: %s's %q takes %d hit points for %s", caster.Name, cs.spell.Name, n, drainName(e.Drain))
	case EffectPower:
		for _, p := range w.drainersLocked(cs, caster, e.Drain) {
			was := p.Power
			p.Power = min(p.Power+n, p.MaxPowerNow())
			p.StatsDirty = true
			w.dpsPowerLocked(caster.ServerID, p.ServerID, p.Power-was) // the meter's power given, its caster's own none (dpsheal.go)
		}
	case EffectStat:
		if cs.spell.Def.Duration > 0 {
			var m StatMods
			m.add(e.Stat, n)
			w.casterShareLocked(cs, caster, m, now)
		}
	}
}

// drainShare is the part of a take of n its caster gets: DrainFlat where the
// effect gives a fixed amount (Vampiric Strike's flat heal) and something was
// taken, else DrainPct percent of it, rounded, where the effect gives only a
// share, else all of it.
func drainShare(e SpellEffect, n int) int {
	if n <= 0 {
		return 0
	}
	if e.DrainFlat > 0 {
		return e.DrainFlat
	}
	if e.DrainPct <= 0 || e.DrainPct >= 100 {
		return n
	}
	return int(math.Round(float64(n) * float64(e.DrainPct) / 100))
}

// drainersLocked is whom a take goes to: the caster, or the caster and each
// of its group alive in its world within the spell's range of it and in its
// sight (sight.go).
func (w *World) drainersLocked(cs *castState, caster *Player, to DrainTo) []*Player {
	if to != DrainGroup {
		return []*Player{caster}
	}
	out := []*Player{caster}
	for _, m := range w.groupMembersLocked(caster) {
		if m != caster && !m.IsDead() && m.World == caster.World && !outOfRange(caster, m.X, m.Y, m.Z, cs.spell.Range) &&
			w.playerSeesLocked(caster, m) { // in its sight (sight.go)
			out = append(out, m)
		}
	}
	return out
}

// tickDrainersLocked is drainersLocked's for a drain over time's tick: the
// caster, or the caster and its group within the spell's range of it and in
// its sight then.
func (w *World) tickDrainersLocked(caster *Player, ae *ActiveEffect) []*Player {
	if ae.TickDrain != DrainGroup {
		return []*Player{caster}
	}
	out := []*Player{caster}
	for _, m := range w.groupMembersLocked(caster) {
		if m != caster && !m.IsDead() && m.World == caster.World && !outOfRange(caster, m.X, m.Y, m.Z, ae.TickRange) &&
			w.playerSeesLocked(caster, m) { // in its sight at each tick (sight.go)
			out = append(out, m)
		}
	}
	return out
}

// drainToPetLocked gives a group drain's take to its caster's own pet too
// (Heirloom petition 2789: "Necs blood line should heal their own pet in
// addition to the group and themselves"): alive, in the caster's world,
// within the spell's range and in its sight, as its group's members; told as
// the take's heal (numbertags.go). A pet at full health is told the figure, as
// a player is (healLocked). Must be called with the lock held.
func (w *World) drainToPetLocked(caster *Player, sess *session.Session, r float32, n int, kind numberKind) {
	pet := w.petOfLocked(caster)
	if pet == nil || pet.Dead || n <= 0 || pet.World != caster.World || outOfRange(caster, pet.X, pet.Y, pet.Z, r) ||
		!w.inSightLocked(pet.World, caster.X, caster.Y, caster.Z, pet.X, pet.Y, pet.Z) {
		return
	}
	was := pet.HP
	pet.HP = min(pet.HP+n, pet.MaxHP)
	w.healHateLocked(caster.ServerID, pet.ServerID, n)
	w.dpsWorthLocked(pet.HP-was, func() { w.tellAmountLocked(caster, sess, pet.ServerID, n, kind) }) // dpsheal.go
}

func drainName(to DrainTo) string {
	if to == DrainGroup {
		return "the caster's group"
	}
	return "the caster"
}
