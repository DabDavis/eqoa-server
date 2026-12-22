package entity

import (
	"math/rand"
	"slices"
	"testing"
	"time"
)

// What a merc's turn asks every tick, made cheaper on 2026-12-22 (each line
// read once for all it is weighed against, the spell's own effect looked for
// first): held here to the answers of the code before.

// familyBefore is two lines' stats as weighed against each other, false for
// lines not of one family.
func familyBefore(a, b string) (pa, pb lineParts, ka, kb []string, ok bool) {
	pa, oka := parseLineText(a)
	pb, okb := parseLineText(b)
	if !oka || !okb || !lineFamily(&pa, &pb) {
		return pa, pb, nil, nil, false
	}
	ka, kb = categoryKeys(pa.keys, pb.keys)
	return pa, pb, ka, kb, true
}

func sameLineBefore(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	pa, pb, ka, kb, ok := familyBefore(a, b)
	if !ok {
		return false
	}
	if pa.stack > 0 && pb.stack > 0 {
		return slices.ContainsFunc(ka, func(k string) bool { return slices.Contains(kb, k) })
	}
	return slices.Equal(ka, kb)
}

func nestedLinesBefore(a, b string) bool {
	_, _, ka, kb, ok := familyBefore(a, b)
	if !ok || len(ka) == 0 || len(kb) == 0 || slices.Equal(ka, kb) {
		return false
	}
	return keysWithin(ka, kb) || keysWithin(kb, ka)
}

func lineStrengthBefore(a, b *ActiveEffect) int {
	pa, oka := parseLineText(a.Line)
	pb, okb := parseLineText(b.Line)
	if !oka || !okb {
		return 0
	}
	ka, kb := categoryKeys(pa.keys, pb.keys)
	n := 0
	for st := Stat(1); int(st) < len(statLineNames)-1; st++ {
		if hasStatKey(ka, "+"+statLineNames[st]) && hasStatKey(kb, "+"+statLineNames[st]) {
			n += max(a.Mods.get(st), 0)
		}
	}
	return n
}

func lineOutranksBefore(a, b *ActiveEffect) bool {
	if sa, sb := lineStrengthBefore(a, b), lineStrengthBefore(b, a); sa != sb {
		return sa > sb
	}
	return a.Rank > b.Rank
}

func procRivalsBefore(a, b *ActiveEffect) bool {
	if !nestedLinesBefore(a.Line, b.Line) {
		return false
	}
	pa, _ := parseLineText(a.Line)
	pb, _ := parseLineText(b.Line)
	return hasProcKey(pa.keys) && hasProcKey(pb.keys)
}

func lineVerdictButBefore(effects []*ActiveEffect, ae *ActiveEffect, gives func(*ActiveEffect) bool) *ActiveEffect {
	if ae.Line == "" {
		return nil
	}
	for _, e := range effects {
		if oneSpell(e.SpellID, ae.SpellID) || empathyStacksWith(e.SpellID, ae.SpellID) {
			continue
		}
		if gives != nil && gives(e) {
			continue
		}
		if procRivalsBefore(e, ae) {
			if !procOutranks(e, ae) {
				continue
			}
		} else if nestedLinesBefore(e.Line, ae.Line) {
			if !effectCovers(e, ae) {
				continue
			}
		} else if !sameLineBefore(e.Line, ae.Line) || !lineOutranksBefore(e, ae) {
			continue
		}
		return e
	}
	return nil
}

func buffOnBefore(effects []*ActiveEffect, s *CastSpell) bool {
	ae := &ActiveEffect{SpellID: s.SpellID, Line: EffectLine(s), Rank: lineRank(s), Mods: staticMods(s)}
	for _, e := range effects {
		if e.SpellID == s.SpellID || sameLineBefore(e.Line, ae.Line) && !lineOutranksBefore(ae, e) {
			return true
		}
	}
	return lineVerdictButBefore(effects, ae, nil) != nil
}

func buffWaitsBefore(effects []*ActiveEffect, e *ActiveEffect) bool {
	if len(effects) < 2 || !e.canWait() {
		return false
	}
	for _, o := range effects {
		if o == nil || o == e || oneSpell(o.SpellID, e.SpellID) || empathyStacksWith(o.SpellID, e.SpellID) ||
			!sameLineBefore(o.Line, e.Line) || nestedLinesBefore(o.Line, e.Line) {
			continue
		}
		if lineStrengthBefore(o, e) > 0 && lineOutranksBefore(o, e) {
			return true
		}
	}
	return false
}

// randomBuffs is spells of the lines the server makes, and effects of them as
// they land: of any rank and strength, some ticking, fast or with a proc.
func randomBuffs(r *rand.Rand) (spells []CastSpell, effects []*ActiveEffect) {
	texts := []string{
		"Target, Increase STR by 20, 30min", "Group, Increase AGI by 10, Radius 30, 30min",
		"Self, Increase AC by 40, Increase STA by 10, 30min", "Target, Increase DR by 10, 30min",
		"Target, Increase DR by 10, Increase PR by 10, 30min", "Target, Increase AC by 10, Increase PR by 10, Increase DR by 10, 30min",
		"Target, Increase FR by 20, Increase CR by 20, Increase DR by 20, Increase LR by 20, Increase PR by 20, 30min",
		"Target, Increase STR by 5, Increase DEX by 5, 30min", "Target, Increase movement speed by 30%, 30min",
		"Target, Increase maximum hit points by 200, 30min", "Increase Hitpoints by 100",
	}
	r.Shuffle(len(texts), func(i, j int) { texts[i], texts[j] = texts[j], texts[i] })
	texts = texts[:4]                                            // of a few lines, so that they meet
	ids := []int{700779, 700861, 701023, 700142, 700425, 700189} // Empathy and its groups', the Defenders' (buffline.go)
	for i := range 60 {
		s := bookSpell(800000+i, "S", r.Intn(4), 0, 0, 1, texts[r.Intn(len(texts))])
		s.Level = 1 + r.Intn(4)
		if r.Intn(4) == 0 {
			s.SpellID = ids[r.Intn(len(ids))]
		}
		for j := range s.Def.Effects {
			s.Def.Effects[j].Amount += r.Intn(3) * 5
		}
		if r.Intn(2) == 0 {
			s.Def.Workbook, s.Def.Stack = true, []int{1, 2, 3, 700189, 700833}[r.Intn(5)]
			s.Def.StackLevel = r.Intn(3)
		}
		spells = append(spells, s)
		ae := &ActiveEffect{SpellID: s.SpellID, Line: EffectLine(&s), Rank: lineRank(&s), Mods: staticMods(&s),
			Until: time.Unix(int64(r.Intn(4)), 0)}
		if ae.Line != "" && r.Intn(4) == 0 {
			ae.Line += " proc"
			ae.Proc = 10 * r.Intn(3)
		}
		switch r.Intn(12) {
		case 1:
			ae.Speed = true
		case 2:
			ae.Invis = true
		case 3:
			ae.HPTick = 5
		case 4:
			ae.Rules.SowPct = 120
		case 5:
			ae.Line = ""
		case 6:
			ae.SpellID = -ae.SpellID // a share on its caster
		}
		effects = append(effects, ae)
	}
	return spells, effects
}

func TestTheLinesAreWeighedAsBefore(t *testing.T) {
	r := rand.New(rand.NewSource(20261222))
	count := map[string]int{}
	tally := func(what string, got, want bool) {
		if got != want {
			t.Fatalf("%s: %v, before %v", what, got, want)
		}
		if got {
			count[what]++
		}
	}
	for range 16 {
		spells, all := randomBuffs(r)
		for _, a := range all {
			for _, b := range all {
				tally("same", sameLine(a.Line, b.Line), sameLineBefore(a.Line, b.Line))
				tally("nested", nestedLines(a.Line, b.Line), nestedLinesBefore(a.Line, b.Line))
				tally("rivals", procRivals(a, b), procRivalsBefore(a, b))
				tally("outranks", lineOutranks(a, b), lineOutranksBefore(a, b))
				if got, want := lineStrength(a, b), lineStrengthBefore(a, b); got != want {
					t.Fatalf("%q against %q: strength %d, before %d", a.Line, b.Line, got, want)
				}
			}
		}
		for range 25 {
			on := make([]*ActiveEffect, 0, 12)
			for range r.Intn(12) {
				on = append(on, all[r.Intn(len(all))])
			}
			for i := range spells {
				tally("on", buffOn(on, &spells[i]), buffOnBefore(on, &spells[i]))
			}
			for _, ae := range all {
				got, want := lineVerdict(on, ae), lineVerdictButBefore(on, ae, nil)
				tally("kept off", got != nil, want != nil)
				under := func(e *ActiveEffect) bool { return waitsUnder(ae, e) }
				if got != want || lineVerdictBut(on, ae, under) != lineVerdictButBefore(on, ae, under) {
					t.Fatalf("%q is kept off by another effect than before", ae.Line)
				}
			}
			var left []*ActiveEffect
			if len(on) > 0 && r.Intn(3) == 0 {
				on[r.Intn(len(on))] = nil // a tick's held one
			}
			for _, e := range on {
				if e == nil {
					left = append(left, nil)
					continue
				}
				waits := buffWaitsBefore(on, e)
				tally("waits", buffWaits(on, e), waits)
				if !waits {
					left = append(left, e)
				}
			}
			if !slices.Equal(withoutWaiting(on), left) {
				t.Fatal("the effects that do not wait are others than before")
			}
		}
	}
	for _, what := range []string{"same", "nested", "rivals", "outranks", "on", "kept off", "waits"} {
		if count[what] < 50 {
			t.Errorf("%s: only %d in the whole test", what, count[what])
		}
	}
	t.Log(count)
}
