package entity

import (
	"testing"
	"time"
)

// skinJSON is a mitigation of half with no most (max 0), with more in it.
func skinJSON(more string) string {
	return `{"v":1,"scope":"self","duration_s":10,"effects":[{"kind":"mitigation","mitigation":{"pct":50,"max":0` + more + `}}]}`
}

// incomingSkin is the effect such a spell puts on, until then.
func incomingSkin(until time.Time) *ActiveEffect {
	return &ActiveEffect{SpellID: 970, Name: "Test Skin", Until: until, Rules: EffectRules{MitigatePct: 50, MitigateIncoming: true}}
}

// A mitigation with incoming reads as MitigateIncoming, with no most at max 0, cast and kept in
// parts; the controls, without it, do not.
func TestAnIncomingMitigationIsRead(t *testing.T) {
	for more, want := range map[string]bool{`,"incoming":true`: true, ``: false, `,"all":true`: false} {
		d := SpellDefFrom("Test Skin", "", "", skinJSON(more))
		if len(d.Effects) != 1 || d.Effects[0].MitigateIncoming != want {
			t.Fatalf("%q: %+v, want incoming %v", more, d.Effects, want)
		}
		c := newCaster(t)
		c.castOn(t, wbSpell(970, 5, 0, "Test Skin", skinJSON(more)), 0)
		if len(c.p.Effects) != 1 {
			t.Fatalf("%q: %d effects on", more, len(c.p.Effects))
		}
		r := c.p.Effects[0].Rules
		if r.MitigateIncoming != want || r.MitigateCapped || r.MitigatePct != 50 {
			t.Errorf("%q: rules %+v", more, r)
		}
		p := partOf(c.p.Effects[0], SpellEffect{Kind: EffectMitigate})
		if m := mergeParts([]*effectPart{p}); m.MitigateIncoming != want {
			t.Errorf("%q: merged parts, incoming %v, want %v", more, m.MitigateIncoming, want)
		}
	}
}

// A duel's hit of 100 is 50, and an incoming mitigation makes it 25, of any kind and by the foe or
// its pet; however much it takes off, it stays. The control, the same half without incoming, takes
// its share off a melee hit alone.
func TestAnIncomingMitigationHalvesADuelsEveryHit(t *testing.T) {
	for _, incoming := range []bool{true, false} {
		d := newDuelists(t)
		duel := d.start(t)
		d.w.mu.Lock()
		skin := incomingSkin(d.at(time.Hour))
		skin.Rules.MitigateIncoming = incoming
		d.w.addEffectLocked(d.a, skin, d.at(0))
		pet := &NPC{ServerID: 4005, Name: "Construct", Level: 50, HP: 4000, MaxHP: 4000, Owner: d.b.ServerID}
		d.w.NPCs[pet.ServerID] = pet
		for _, k := range []struct {
			what string
			kind numberKind
			src  EntityID
		}{
			{"melee", numberMelee, d.b.ServerID}, {"spell", numberSpell, d.b.ServerID},
			{"proc", numberProc, d.b.ServerID}, {"damage over time", numberDoT, d.b.ServerID},
			{"shield", numberShield, d.b.ServerID}, {"pet melee", numberMelee.byPet(), pet.ServerID},
			{"pet spell", numberSpell.byPet(), pet.ServerID},
		} {
			want := 25
			if !incoming && k.kind&^numberByPet != numberMelee {
				want = 50
			}
			hp := d.a.HP
			d.w.duelHurtLocked(duel, d.b, k.src, d.a, 100, d.at(time.Second), k.kind)
			if got := hp - d.a.HP; got != want {
				t.Errorf("incoming %v, %s: 100 took %d, want %d", incoming, k.what, got, want)
			}
		}
		// no most: 200,000 stopped in one hit, and it is still on
		d.a.HP, d.a.MaxHP = 10_000_000, 10_000_000
		hp := d.a.HP
		d.w.duelHurtLocked(duel, d.b, d.b.ServerID, d.a, 800_000, d.at(2*time.Second), numberMelee)
		if got := hp - d.a.HP; got != 200_000 || len(d.a.Effects) != 1 {
			t.Errorf("incoming %v: 800,000 took %d with %d effects on, want 200,000 and 1", incoming, got, len(d.a.Effects))
		}
		d.w.mu.Unlock()
	}
}

// A live damage formula's figure, which takes the built-in's place, is what is halved, once.
func TestAnIncomingMitigationFollowsTheFormula(t *testing.T) {
	d := newDuelists(t)
	writeFormulas(t, d.w, "formulas:\n  pvp_melee: base + 10\n  pvp_spell: base + 10\n")
	duel := d.start(t)
	d.w.mu.Lock()
	defer d.w.mu.Unlock()
	d.w.addEffectLocked(d.a, incomingSkin(d.at(time.Hour)), d.at(0))
	for _, kind := range []numberKind{numberMelee, numberSpell} {
		hp := d.a.HP
		d.w.duelHurtLocked(duel, d.b, d.b.ServerID, d.a, 100, d.at(time.Second), kind)
		if got := hp - d.a.HP; got != 30 {
			t.Errorf("kind %d: 100 took %d, want (50 + 10) / 2 = 30", kind, got)
		}
	}
}

// A creature's spell, proc, damage over time, special and shield are halved once, after another
// mitigation of theirs; a spell's own price is not a hit.
func TestAnIncomingMitigationHalvesACreaturesHitsOnce(t *testing.T) {
	for _, tc := range []struct {
		what  string
		other *EffectRules
		want  int
	}{
		{"alone", nil, 50},
		{"with one of melee", &EffectRules{MitigatePct: 40}, 50},
		{"with one of every creature's hit", &EffectRules{MitigatePct: 40, MitigateAll: true}, 30},
	} {
		c := newCaster(t)
		until := time.Now().Add(time.Hour) // formulaDamage reads the clock
		c.p.Effects = []*ActiveEffect{incomingSkin(until)}
		if tc.other != nil {
			c.p.Effects = append(c.p.Effects, &ActiveEffect{SpellID: 971, Name: "Other", Until: until, Rules: *tc.other})
		}
		c.w.mu.Lock()
		for _, k := range []dmgKind{dkSpell, dkProc, dkDoT, dkSpecial, dkShield} {
			if got := c.w.formulaDamage(100, dmgIn{src: srcNPC, kind: k, an: c.npc, dp: c.p, raw: 100}); got != tc.want {
				t.Errorf("%s, kind %d: 100 took %d, want %d", tc.what, k, got, tc.want)
			}
		}
		hp := c.p.HP
		c.w.selfCostLocked("Test Price", c.p, c.sess, 100, false, c.at(0))
		if got := hp - c.p.HP; got != 100 {
			t.Errorf("%s: a price of 100 took %d", tc.what, got)
		}
		c.w.mu.Unlock()
	}
}

// A creature's melee is halved once, a template's fixed figure too; an enrage's rampage is a share
// of the whole hit, so the second foe's is cut by its own mitigation alone.
func TestAnIncomingMitigationAndARampage(t *testing.T) {
	for _, tc := range []struct{ main, second bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		r := newTemplateRig(t)
		r.godTemplate("rager", ", class, melee_fixed", ", 0, 400",
			`[{"kind":"enrage","below":10,"rampage":50}]`, "gnoll guard")
		guard := r.npc("Gnoll Guard")
		pool(guard, 100_000)
		main, _ := r.player("Main", guard.X+1, guard.Z)
		second, _ := r.player("Second", guard.X-1, guard.Z)
		until := time.Now().Add(time.Hour) // the special's formulaDamage reads the clock, the melee the rig's
		if u := r.at(time.Hour); u.After(until) {
			until = u
		}
		for _, p := range []*Player{main, second} {
			p.HP, p.MaxHP = 10_000_000, 10_000_000
		}
		if tc.main {
			main.Effects = append(main.Effects, incomingSkin(until))
		}
		if tc.second {
			second.Effects = append(second.Effects, incomingSkin(until))
		}
		guard.Threats = map[EntityID]int64{main.ServerID: 1000, second.ServerID: 500}
		guard.CurrentEnemy = main.ServerID
		guard.HP = guard.MaxHP * 9 / 100
		r.godTick(100 * time.Millisecond)
		if guard.tfight == nil || guard.tfight.enraged == nil {
			t.Fatal("not enraged")
		}
		r.w.mu.Lock()
		at := guard.tfight.enraged.at
		guard.RoundStart = at.Add(time.Second)
		hm, hs := main.HP, second.HP
		r.w.npcAttackPlayer(guard, main.ServerID, at.Add(2*time.Second))
		r.w.mu.Unlock()
		wantMain, wantSecond := 400, 200
		if tc.main {
			wantMain = 200
		}
		if tc.second {
			wantSecond = 100
		}
		if got := hm - main.HP; got != wantMain {
			t.Errorf("%+v: a hit of a fixed 400 took %d, want %d", tc, got, wantMain)
		}
		if got := hs - second.HP; got != wantSecond {
			t.Errorf("%+v: its rampage of 200 took %d, want %d", tc, got, wantSecond)
		}
	}
}

// A dummy's hit, a sparring dummy's strike and the mythic Nagafen's fire are halved too.
func TestAnIncomingMitigationHalvesADummysAndMythicHits(t *testing.T) {
	c := newDummy(t, "Training Dummy Lv35", 35)
	c.p.AC = 600 // the Lv35's floor, 14, every hit (dummy_test.go)
	c.p.HP, c.p.MaxHP = 1000, 5000
	c.p.Effects = []*ActiveEffect{incomingSkin(c.at(time.Hour))}
	c.w.mu.Lock()
	c.w.dummyHitLocked(c.sess, c.npc, c.p, c.at(time.Second))
	if want := 1000 - 7 + dummyHeal; c.p.HP != want {
		t.Errorf("a dummy's 14: HP %d, want %d", c.p.HP, want)
	}
	for _, tc := range []struct {
		skin        bool
		hp, n, left int
	}{
		{false, 1000, 300, 700},
		{true, 1000, 300, 850},
		{true, 100, 150, 25}, // halved before it is held to the hit points left
	} {
		c.p.HP, c.p.Effects = tc.hp, nil
		if tc.skin {
			c.p.Effects = []*ActiveEffect{incomingSkin(c.at(time.Hour))}
		}
		c.w.mythicHurtPlayerLocked(nil, c.p, tc.n, "%d", c.at(time.Second))
		if c.p.HP != tc.left {
			t.Errorf("skin %v: a mythic %d on %d left %d, want %d", tc.skin, tc.n, tc.hp, c.p.HP, tc.left)
		}
	}
	c.w.mu.Unlock()

	s := newDummy(t, "Sparring Dummy", 10)
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	strikes := func(skin bool) int { // what 400 strikes take, each rolled
		s.p.Effects = nil
		if skin {
			s.p.Effects = []*ActiveEffect{incomingSkin(s.at(time.Hour))}
		}
		total := 0
		for i := 0; i < 400; i++ {
			s.p.HP, s.p.MaxHP = 1_000_000, 1_000_000
			start := s.at(time.Second)
			s.npc.RoundStart, s.npc.SparRounds, s.npc.SparStruck = start, sparNukeEvery, time.Time{}
			s.w.sparRoundLocked(s.sess, s.npc, s.p, start, start.Add(sparStrikeAt))
			total += 1_000_000 - s.p.HP
		}
		return total
	}
	whole, half := strikes(false), strikes(true)
	if whole == 0 || float64(half) < 0.4*float64(whole) || float64(half) > 0.6*float64(whole) {
		t.Errorf("400 strikes took %d, with the skin %d: want about half", whole, half)
	}
}

// With a most, an incoming mitigation takes its share off hits of every kind out of one pool, the
// hit that empties it takes only what is left, and it is then off; the next hit lands whole.
func TestAnIncomingMitigationStopsItsMost(t *testing.T) {
	d := SpellDefFrom("Test Skin", "", "", `{"v":1,"scope":"self","duration_s":10,"effects":[{"kind":"mitigation","mitigation":{"pct":50,"max":90,"incoming":true}}]}`)
	if len(d.Effects) != 1 || !d.Effects[0].MitigateIncoming || d.Effects[0].AmountMax != 90 {
		t.Fatalf("read as %+v", d.Effects)
	}
	capped := func(until time.Time) *ActiveEffect {
		e := incomingSkin(until)
		e.Rules.MitigateCapped, e.Rules.MitigateLeft = true, 90
		return e
	}

	// a duel's hits (half of 100 each): 25 and 25 and 25 stopped, then the 15 left, then none
	u := newDuelists(t)
	duel := u.start(t)
	u.w.mu.Lock()
	u.a.HP, u.a.MaxHP = 10_000, 10_000
	u.w.addEffectLocked(u.a, capped(u.at(time.Hour)), u.at(0))
	for i, k := range []struct {
		kind       numberKind
		took, left int
	}{{numberMelee, 25, 65}, {numberSpell, 25, 40}, {numberDoT, 25, 15}, {numberProc, 35, -1}, {numberSpell, 50, -1}} {
		hp := u.a.HP
		u.w.duelHurtLocked(duel, u.b, u.b.ServerID, u.a, 100, u.at(time.Second), k.kind)
		if got := hp - u.a.HP; got != k.took {
			t.Errorf("duel hit %d: took %d, want %d", i, got, k.took)
		}
		if on := len(u.a.Effects) == 1; on != (k.left >= 0) || on && u.a.Effects[0].Rules.MitigateLeft != k.left {
			t.Errorf("duel hit %d: effects %+v, want %d left", i, u.a.Effects, k.left)
		}
	}
	u.w.mu.Unlock()

	// a creature's, and the mythic Nagafen's fire, out of the same pool
	c := newCaster(t)
	until := time.Now().Add(time.Hour) // formulaDamage reads the clock, the fire takes the rig's
	if u := c.at(time.Hour); u.After(until) {
		until = u
	}
	c.w.mu.Lock()
	defer c.w.mu.Unlock()
	c.p.HP, c.p.MaxHP = 10_000, 10_000
	c.p.Effects = []*ActiveEffect{capped(until)}
	if got := c.w.formulaDamage(100, dmgIn{src: srcNPC, kind: dkDoT, an: c.npc, dp: c.p, raw: 100}); got != 50 {
		t.Errorf("a creature's 100 took %d, want 50", got)
	}
	hp := c.p.HP
	c.w.mythicHurtPlayerLocked(nil, c.p, 100, "%d", c.at(time.Second))
	if got := hp - c.p.HP; got != 60 || len(c.p.Effects) != 0 {
		t.Errorf("a fire of 100 took %d with %d effects on, want 60 and none", got, len(c.p.Effects))
	}

	// the dead spend none of it
	c.p.HP, c.p.Effects = 0, []*ActiveEffect{capped(until)}
	c.w.mythicHurtPlayerLocked(nil, c.p, 100, "%d", c.at(time.Second))
	if left := c.p.Effects[0].Rules.MitigateLeft; !c.p.IsDead() || left != 90 {
		t.Errorf("a dead player's has %d left, want 90", left)
	}
}

// What breaks in the middle of a player's own ticks leaves the rest of its effects ticking.
func TestAnIncomingMitigationBreaksInATick(t *testing.T) {
	c := newCaster(t)
	until := time.Now().Add(time.Hour)
	skin := incomingSkin(until)
	skin.Rules.MitigateCapped, skin.Rules.MitigateLeft = true, 10
	keep := &ActiveEffect{SpellID: 972, Name: "Kept", Until: until}
	c.p.HP, c.p.MaxHP = 10_000, 10_000
	c.p.Effects = []*ActiveEffect{skin, keep}
	c.w.mu.Lock()
	defer c.w.mu.Unlock()
	seen := 0
	for _, ae := range append([]*ActiveEffect(nil), c.p.Effects...) { // as the tick's loop (cast.go)
		seen++
		if ae == skin {
			if got := c.w.formulaDamage(100, dmgIn{src: srcNPC, kind: dkDoT, an: c.npc, dp: c.p, raw: 100}); got != 90 {
				t.Errorf("a tick of 100 took %d, want 90", got)
			}
		}
	}
	if seen != 2 || len(c.p.Effects) != 1 || c.p.Effects[0] != keep {
		t.Errorf("saw %d; effects %+v, want only the kept one", seen, c.p.Effects)
	}
}
