package entity

import (
	"maps"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// What a merc's turn asks every tick, made cheaper on 2026-12-22 (each line
// read once for all it is weighed against, the spell's own effect looked for
// first, the creatures nobody calls it to passed over first, who is near asked
// once): held here to the answers of the code before.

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

// chooseTargetBefore is mercChooseTargetLocked as it was.
func (w *World) chooseTargetBefore(ms *mercState) {
	owner, m := ms.owner, ms.npc
	if w.duelEngagedLocked(owner.ServerID) {
		if ms.target != 0 || ms.ordered != 0 {
			ms.target, ms.ordered = 0, 0
			m.endRound()
		}
		return
	}
	valid := func(id EntityID) *NPC {
		t := w.NPCs[id]
		if t == nil || !mercMayFight(m, t) || !w.mercGuardsLocked(ms, t.X, t.Z, petLeash) || w.walledOffLocked(owner, m, t) {
			return nil
		}
		return t
	}
	if ms.ordered != 0 {
		if valid(ms.ordered) != nil {
			ms.target = ms.ordered
			return
		}
		ms.ordered = 0
	}
	if ms.target != 0 && (valid(ms.target) == nil || w.mercLeftBehindLocked(ms, ms.target)) {
		ms.target = 0
		m.endRound()
	}
	if ms.stance == MercPassive {
		if ms.target != 0 {
			ms.target = 0
			m.endRound()
		}
		return
	}
	if owner.Attacking() {
		if t := valid(owner.AttackTarget); t != nil && w.attackEngagedLocked(owner, t) {
			w.mercCallLocked(owner, t)
			ms.target = t.ServerID
			return
		}
	}
	if ms.target != 0 {
		return
	}
	if t := w.mercPetFightLocked(ms); t != nil && valid(t.ServerID) != nil {
		ms.target = t.ServerID
		return
	}
	var best *NPC
	var bestD float32
	mates := w.mercGroupMatesLocked(ms)
	for _, id := range w.aroundBefore(ms, petAssist) {
		npc := w.NPCs[id]
		if npc == nil || !mercMayFight(m, npc) || w.walledOffLocked(owner, m, npc) {
			continue
		}
		if npc.CurrentEnemy != m.ServerID && !w.mercCalledForLocked(ms, mates, npc) {
			continue
		}
		if d := distXZ(m.X, m.Z, npc.X, npc.Z); best == nil || d < bestD {
			best, bestD = npc, d
		}
	}
	if best != nil {
		ms.target = best.ServerID
	}
}

// petChoosesBefore is mercPetChooseTargetLocked as it was.
func (w *World) petChoosesBefore(ms *mercState, ps *petState) {
	pet, m, owner := ps.npc, ms.npc, ms.owner
	if !pet.petFights() {
		if ps.target != 0 {
			ps.target = 0
			pet.endRound()
		}
		return
	}
	valid := func(id EntityID) *NPC {
		t := w.NPCs[id]
		if id == 0 || t == nil || !mercMayFight(pet, t) || !w.mercGuardsLocked(ms, t.X, t.Z, petLeash) || w.walledOffLocked(owner, pet, t) {
			return nil
		}
		return t
	}
	set := func(t *NPC) {
		id := EntityID(0)
		if t != nil {
			id = t.ServerID
		}
		if ps.target != id {
			ps.target = id
			pet.endRound()
		}
	}
	if ms.stance == MercPassive {
		set(valid(ms.target))
		return
	}
	if owner.Attacking() || ms.petCall != 0 && ms.petCall == owner.AttackTarget {
		if t := valid(owner.AttackTarget); t != nil {
			set(t)
			return
		}
	}
	if t := valid(ms.target); t != nil {
		set(t)
		return
	}
	mates := w.mercGroupMatesLocked(ms)
	mine := func(npc *NPC) bool {
		return npc.CurrentEnemy == pet.ServerID || npc.CurrentEnemy == m.ServerID || w.mercCalledForLocked(ms, mates, npc) ||
			ms.stance == MercAggressive && mercPetDefends(owner, mates, npc)
	}
	if t := valid(ps.target); t != nil && mine(t) {
		return
	}
	var best *NPC
	var bestD float32
	for _, id := range w.aroundBefore(ms, petAssist) {
		npc := valid(id)
		if npc == nil || !mine(npc) {
			continue
		}
		if d := distXZ(pet.X, pet.Z, npc.X, npc.Z); best == nil || d < bestD {
			best, bestD = npc, d
		}
	}
	set(best)
}

// aroundBefore is mercAroundLocked with every query put to the index.
func (w *World) aroundBefore(ms *mercState, r float32) []EntityID {
	o, c := ms.owner, ms.camp
	ids := w.SpatialIndex.QueryRadius(o.X, o.Z, r)
	if !w.mercCampHoldsLocked(ms) || ms.npc.World != c.World || (c.X == o.X && c.Z == o.Z) {
		return ids
	}
	for _, id := range w.SpatialIndex.QueryRadius(c.X, c.Z, r) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// leavingOf is the far sides the walls remember (questWallState.leaving), and
// setLeaving puts them back.
func (w *World) leavingOf() map[wallKey]bool {
	out := map[wallKey]bool{}
	w.qwalls.leaving.Range(func(k, _ any) bool { out[k.(wallKey)] = true; return true })
	return out
}

func (w *World) setLeaving(keys map[wallKey]bool) {
	w.qwalls.leaving.Clear()
	for k := range keys {
		w.qwalls.leaving.Store(k, true)
	}
}

// A merc and its pet take on what they did, whoever fights, calls or stands
// behind a wall; the same calls are let go of, and the walls remember the same
// of who walks out of their far sides.
func TestMercsTakeOnWhatTheyDidBefore(t *testing.T) {
	r := newMercRig(t)
	ms := mercWithPet(t, r, MercAggressive)
	w, ps := r.w, ms.pet
	_, bea := r.player("Bea", 0, 0)
	_, cal := r.player("Cal", 0, 0)
	r.group(bea)
	var foes []*NPC
	for i := range 24 {
		foes = append(foes, r.creature("a crab", 28+i%4, float32(i)))
	}
	// a wall in the way, and two that remember: one whose far side the owner
	// walks out of, one Bea opens for him
	ox, oz, bx, bz := r.p.X, r.p.Z, bea.X, bea.Z
	for id, at := range map[EntityID][2]float32{900: {ox + 12, oz}, 901: {ox - 20, oz + 20}, 902: {ox + 20, oz + 20}} {
		putWall(w, id, 0, at[0], r.p.Y, at[1])
	}
	all := map[EntityID]database.QuestWall{900: {NPCID: 900, QuestID: 1, Step: 7},
		901: {NPCID: 901, Item: 42, Inner: []database.WallBox{{X0: ox - 6, Y0: -1e4, Z0: oz - 40, X1: ox + 6, Y1: 1e4, Z1: oz - 4}}},
		902: {NPCID: 902, QuestID: 1, Step: 7, GroupOpens: true}}
	w.SetQuestState(bea.CharServerID, map[EntityID]bool{902: true}, nil)
	places := [][2]float32{{ox, oz}, {ox, oz - 10}, {ox - 20, oz + 20}, {ox + 20, oz + 20}, {ox + 4, oz + 6}}
	rnd := rand.New(rand.NewSource(1222))
	fighters := []EntityID{0, 0, 0, 0, 0, r.p.ServerID, ms.npc.ServerID, ps.npc.ServerID, bea.ServerID, cal.ServerID}
	pick := func() EntityID { return foes[rnd.Intn(len(foes))].ServerID }
	w.mu.Lock()
	defer w.mu.Unlock()
	took, petTook, letGo, walled := 0, 0, 0, 0
	remembered := map[EntityID]int{}
	for round := range 6000 {
		for _, n := range foes {
			x, z := r.p.X+rnd.Float32()*120-60, r.p.Z+rnd.Float32()*20-10
			w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, z)
			n.X, n.Z = x, z
			n.CurrentEnemy, n.Dead = 0, rnd.Intn(12) == 0
			if rnd.Intn(6) == 0 {
				n.CurrentEnemy = fighters[rnd.Intn(len(fighters))]
			}
			n.Threats, n.chase.returning = nil, rnd.Intn(20) == 0
			if rnd.Intn(3) == 0 {
				n.Threats = map[EntityID]int64{r.p.ServerID: 5}
			}
		}
		w.mercCalls = map[EntityID]map[EntityID]bool{}
		for _, p := range []*Player{r.p, bea, cal} {
			for range rnd.Intn(3) {
				if w.mercCalls[p.ServerID] == nil {
					w.mercCalls[p.ServerID] = map[EntityID]bool{}
				}
				w.mercCalls[p.ServerID][pick()] = true
			}
			p.AttackTarget, p.AutoAttack = 0, rnd.Intn(2) == 0
			if rnd.Intn(3) == 0 {
				p.AttackTarget = pick()
			}
		}
		ms.stance = []MercStance{MercPassive, MercAssist, MercAggressive, MercAggressive}[rnd.Intn(4)]
		ms.camp = nil
		if rnd.Intn(3) == 0 {
			ms.camp = &mercCamp{World: r.p.World, X: r.p.X + 25, Y: r.p.Y, Z: r.p.Z}
		}
		ms.target, ms.ordered, ms.petCall, ps.target = 0, 0, 0, 0
		for _, id := range []*EntityID{&ms.target, &ms.ordered, &ms.petCall, &ps.target} {
			if rnd.Intn(8) == 0 {
				*id = pick()
			}
		}
		calls := map[EntityID]map[EntityID]bool{}
		for id, c := range w.mercCalls {
			calls[id] = maps.Clone(c)
		}
		target, ordered, petTarget := ms.target, ms.ordered, ps.target
		at := places[rnd.Intn(len(places))]
		w.SpatialIndex.Update(r.p.ServerID, r.p.X, r.p.Z, at[0], at[1])
		r.p.X, r.p.Z = at[0], at[1]
		bea.X, bea.Z = bx, bz
		if rnd.Intn(2) == 0 {
			bea.X += 500 // out of reach of who she opens it for
		}
		// all the walls one round in four; else one, so that none is asked or
		// not by a map's order (once one stands between, no more are)
		w.qwalls.walls = all
		if id := EntityID(900 + rnd.Intn(4)); id <= 902 {
			w.qwalls.walls = map[EntityID]database.QuestWall{id: all[id]}
		}
		leaving := w.leavingOf()

		w.chooseTargetBefore(ms)
		wantT, wantO := ms.target, ms.ordered
		w.petChoosesBefore(ms, ps)
		wantP, wantCalls, wantLeaving := ps.target, w.mercCalls, w.leavingOf()
		w.setLeaving(leaving)

		had := 0
		for _, c := range calls {
			had += len(c)
		}
		ms.target, ms.ordered, ps.target, w.mercCalls = target, ordered, petTarget, calls
		w.mercChooseTargetLocked(ms)
		if ms.target != wantT || ms.ordered != wantO {
			t.Fatalf("round %d: the merc takes on %d (ordered %d), before %d (%d)", round, ms.target, ms.ordered, wantT, wantO)
		}
		w.mercPetChooseTargetLocked(ms, ps)
		if ps.target != wantP {
			t.Fatalf("round %d: its pet takes on %d, before %d", round, ps.target, wantP)
		}
		if !maps.EqualFunc(w.mercCalls, wantCalls, maps.Equal[map[EntityID]bool, map[EntityID]bool]) {
			t.Fatalf("round %d: the calls left are %v, before %v", round, w.mercCalls, wantCalls)
		}
		if got := w.leavingOf(); len(w.qwalls.walls) == 1 {
			if !maps.Equal(got, wantLeaving) {
				t.Fatalf("round %d: the walls remember %v, before %v (%v at its start)", round, got, wantLeaving, leaving)
			}
			for id := range w.qwalls.walls {
				if k := (wallKey{r.p.CharServerID, id}); got[k] != leaving[k] {
					remembered[id]++
				}
			}
		}
		for _, c := range w.mercCalls {
			had -= len(c)
		}
		if had > 0 {
			letGo++
		}
		if target == 0 && ms.target != 0 {
			took++
		}
		if petTarget == 0 && ps.target != 0 {
			petTook++
		}
		for _, n := range foes {
			if w.walledOffLocked(r.p, ms.npc, n) {
				walled++
			}
		}
	}
	t.Logf("%d fights taken on, %d by the pet, %d rounds that let go of a call, %d creatures behind a wall, what a wall remembers changed %v",
		took, petTook, letGo, walled, remembered)
	if took < 500 || petTook < 500 || letGo < 300 || walled < 1000 || remembered[901] < 200 || remembered[902] < 200 {
		t.Error("too plain a test")
	}
}

// Who is near is the index's own answer whatever moved between, and one
// asker's list is not written over by the next question.
func TestNearbyIsTheIndexsAnswer(t *testing.T) {
	w := NewWorld()
	rnd := rand.New(rand.NewSource(5))
	at := map[EntityID][2]float32{}
	again := 0
	place := func() (x, z float32) { return 1000 + rnd.Float32()*400, 1000 + rnd.Float32()*400 }
	var last, was []EntityID
	x, z, reach := float32(1200), float32(1200), float32(80)
	for i := range 40000 {
		id := EntityID(1 + rnd.Intn(300))
		p, in := at[id]
		switch k := rnd.Intn(20); {
		case k == 0 && !in:
			nx, nz := place()
			w.SpatialIndex.Insert(id, nx, nz)
			at[id] = [2]float32{nx, nz}
		case k == 1 && in:
			w.SpatialIndex.Remove(id, p[0], p[1])
			delete(at, id)
		case k <= 3 && in:
			nx, nz := place()
			w.SpatialIndex.Update(id, p[0], p[1], nx, nz)
			at[id] = [2]float32{nx, nz}
		case k == 4:
			x, z = place()
		case k == 5:
			reach = float32(20 + rnd.Intn(100))
		}
		changes := w.nearLast.changes
		got := w.nearbyLocked(x, z, reach)
		if want := w.SpatialIndex.QueryRadius(x, z, reach); !slices.Equal(got, want) {
			t.Fatalf("question %d: %v near, the index says %v", i, got, want)
		}
		if w.nearLast.changes == changes {
			again++
		}
		if !slices.Equal(last, was) {
			t.Fatalf("question %d wrote over the answer to the one before", i)
		}
		last, was = got, slices.Clone(got)
	}
	if again < 1000 {
		t.Errorf("only %d questions asked with nothing moved", again)
	}
}
