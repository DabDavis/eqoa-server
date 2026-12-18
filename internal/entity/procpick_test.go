package entity

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// jibrish, 2026-12-07: "proc spells should not stack unless otherwise explicitly stated";
// "Some enchanter proc spells, like rune of animation, are stacking with other proc buffs".
// Of a bearer's offensive proc buffs only the strongest works at a hit (procpick.go).

// runeOfAnimation is Rune of Animation as both shards hold it: 600 and 75% of its bearer's INT,
// arcane, 30 minutes.
func runeOfAnimation(until time.Time) *ActiveEffect {
	return &ActiveEffect{SpellID: 701218, Name: "Rune of Animation", Proc: 600, ProcMax: 600, ProcScale: StatInt,
		ProcScalePct: 75, Rules: EffectRules{Resist: StatAR}, Until: until}
}

// anarchicRune is the enchanter's group proc of 55, 280 and no mod.
func anarchicRune(until time.Time) *ActiveEffect {
	return &ActiveEffect{SpellID: 701072, Name: "Anarchic Rune", Proc: 280, ProcMax: 280, Until: until}
}

// procStrike is one proc pass of the friend's melee hit on the rig's creature, every proc roll
// under its chance and over its resist: the damage taken and the figures the friend was told.
func procStrike(r *procRig, at time.Duration) (took int, told []int) {
	r.npc.HP, r.npc.Dead = r.npc.MaxHP, false
	r.fsess.Queue().GetPending()
	procIntn = dice(0, 99) // under each chance, over each resist
	r.w.mu.Lock()
	r.w.playerProcsLocked(r.fsess, r.friend, r.npc, r.at(at))
	r.w.mu.Unlock()
	return r.npc.MaxHP - r.npc.HP, figures(r.fsess)
}

// Rune of Animation with the Anarchic Rune on: one proc a hit, Rune of Animation's (600 and 75%
// of 60 INT: 645), whichever landed first. Until now both fired, 925 at a hit. Once the rune
// ends the Anarchic Rune works again; the weaker one stays on all along.
func TestOnlyTheStrongestProcBuffWorks(t *testing.T) {
	r := newProcRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	runeEnds, anarchicEnds := r.at(10*time.Minute), r.at(time.Hour)
	for _, order := range []string{"rune first", "anarchic first"} {
		rune, anarchic := runeOfAnimation(runeEnds), anarchicRune(anarchicEnds)
		r.friend.Effects = []*ActiveEffect{rune, anarchic}
		if order == "anarchic first" {
			r.friend.Effects = []*ActiveEffect{anarchic, rune}
		}
		if took, told := procStrike(r, time.Minute); took != 645 || len(told) != 1 || told[0] != -645 {
			t.Errorf("%s: took %d, told %v; want Rune of Animation's 645 alone", order, took, told)
		}
		if took, _ := procStrike(r, 20*time.Minute); took != 280 {
			t.Errorf("%s, the rune over: took %d, want the Anarchic Rune's 280", order, took)
		}
		if len(r.friend.Effects) != 2 {
			t.Errorf("%s: %d effects on; the weaker one is not taken off", order, len(r.friend.Effects))
		}
	}

	// the control: either alone works as before
	r.friend.Effects = []*ActiveEffect{anarchicRune(anarchicEnds)}
	if took, _ := procStrike(r, time.Minute); took != 280 {
		t.Errorf("the Anarchic Rune alone took %d, want 280", took)
	}

	// one marked to stack works beside the strongest
	extra := &ActiveEffect{SpellID: 9100, Name: "Test Stacking Proc", Proc: 50, ProcMax: 50,
		Rules: EffectRules{ProcStacks: true}, Until: anarchicEnds}
	r.friend.Effects = []*ActiveEffect{anarchicRune(anarchicEnds), extra, runeOfAnimation(runeEnds)}
	procIntn = dice(0, 99)
	if took, told := procStrike(r, time.Minute); took != 645+50 || len(told) != 2 {
		t.Errorf("with a proc marked to stack: took %d, told %v; want 645 and 50", took, told)
	}
}

// A melee hit with two proc buffs on shows one proc figure after the melee's (it showed two).
func TestAMeleeHitWithTwoProcBuffsProcsOnce(t *testing.T) {
	r := newProcRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	until := time.Now().Add(time.Hour)
	r.friend.Effects = []*ActiveEffect{anarchicRune(until), runeOfAnimation(until)}
	procIntn = dice(0, 99)
	r.fsess.Queue().GetPending()
	r.w.mu.Lock()
	r.w.hitAsItsRoundLocked(r.fsess, r.friend, r.npc, r.npcF)
	r.w.mu.Unlock()
	if f := figures(r.fsess); len(f) != 2 || f[0] != -645 { // the proc first (roundprocs.go)
		t.Errorf("figures %v; want the melee's and Rune of Animation's -645", f)
	}
}

// The strongest is the most damage times its chance at that hit: a 300 proc at a sure chance
// beats a 600 one at the INT chance (60 INT: 31%); a creature's resist of a proc's kind counts.
func TestTheStrongestProcWeighsItsChanceAndTheResist(t *testing.T) {
	until := time.Unix(2_000_000_000, 0)
	now := time.Unix(1_900_000_000, 0)
	at := procAt{stat: flatStat(60), undead: notUndead}
	big := &ActiveEffect{Name: "big", Proc: 600, ProcMax: 600, Until: until}
	sure := &ActiveEffect{Name: "sure", Proc: 300, ProcMax: 300, Rules: EffectRules{ProcChance: 100}, Until: until}
	if got := procPick([]*ActiveEffect{big, sure}, at, now); len(got) != 1 || got[0] != sure {
		t.Errorf("picked %v; want the sure 300", procNames(got))
	}
	// the same chance: the bigger figure
	sure.Rules.ProcChance = 0
	if got := procPick([]*ActiveEffect{sure, big}, at, now); len(got) != 1 || got[0] != big {
		t.Errorf("picked %v; want the 600", procNames(got))
	}
	// a creature that takes most of the big one's kind (fire, 75% off) makes the other stronger
	big.Rules.Resist = StatFR
	at.dealt = func(resist Stat, n, _ int) int {
		if resist == StatFR {
			return n / 4
		}
		return n
	}
	if got := procPick([]*ActiveEffect{big, sure}, at, now); len(got) != 1 || got[0] != sure {
		t.Errorf("against a fire-strong creature picked %v; want the 300", procNames(got))
	}
}

// Of one rank, damage beats healing, healing beats hate: a heal proc gives way to any proc that
// hits, and a Visage's hate to a heal. A proc for the undead alone holds no place on a living
// creature, and is the stronger on an undead one.
func TestProcKindsAndTheUndead(t *testing.T) {
	until := time.Unix(2_000_000_000, 0)
	now := time.Unix(1_900_000_000, 0)
	p := &Player{Level: 60, Int: 100, Cha: 100}
	at := procAt{stat: flatStat(100), bearer: p, undead: notUndead}
	heal := &ActiveEffect{Name: "Test Heal Proc", Rules: EffectRules{ProcHeal: 400, ProcHealChance: 100}, Until: until}
	tiny := &ActiveEffect{Name: "Chilling Aura", Proc: 2, ProcMax: 2, Until: until}
	hate := &ActiveEffect{Name: "Ghastly Visage", Until: until,
		ProcSpells: []ProcSpell{{Chance: 100, Effects: []SpellEffect{{Kind: EffectHate, Amount: 40, AmountMax: 40}}}}}
	if got := procPick([]*ActiveEffect{heal, tiny, hate}, at, now); len(got) != 1 || got[0] != tiny {
		t.Errorf("picked %v; want the hit", procNames(got))
	}
	if got := procPick([]*ActiveEffect{hate, heal}, at, now); len(got) != 1 || got[0] != heal {
		t.Errorf("picked %v; want the heal", procNames(got))
	}
	// a defensive proc buff is not of this rule
	spirit := &ActiveEffect{Name: "Spirit Shield", Rules: EffectRules{ProcHeal: 52, ProcHealDef: true}, Until: until}
	if got := procPick([]*ActiveEffect{spirit}, at, now); len(got) != 0 {
		t.Errorf("a when-hit buff picked: %v", procNames(got))
	}

	smite := &ActiveEffect{Name: "Undead Proc Level 55", Proc: 650, ProcMax: 650, ProcUndead: true, Until: until}
	anarchic := anarchicRune(until)
	if got := procPick([]*ActiveEffect{smite, anarchic}, at, now); len(got) != 1 || got[0] != anarchic {
		t.Errorf("on a living creature picked %v; want the Anarchic Rune", procNames(got))
	}
	at.undead = func() bool { return true }
	if got := procPick([]*ActiveEffect{smite, anarchic}, at, now); len(got) != 1 || got[0] != smite {
		t.Errorf("on an undead creature picked %v; want the undead proc", procNames(got))
	}
}

// jibrish, 2026-12-07: "crusader aura should always take precedence, you can rank them by MCA
// or not, with the users own MCA always taking precedence over non MCA's, then if its an epic
// spell, then by level". The spells and their classspells sources as Heirloom holds them.
func TestProcBuffsRankByCrusadersAuraMCAEpicAndLevel(t *testing.T) {
	until := time.Unix(2_000_000_000, 0)
	now := time.Unix(1_900_000_000, 0)
	const me, enchanter = EntityID(1002), EntityID(1001)
	ranks := map[int]database.SpellRank{
		701122: {Master: true, Level: 60}, // Crusader's Aura, master Crusader
		701218: {Master: true, Level: 60}, // Rune of Animation, master Animator
		701232: {Master: true, Level: 60}, // Stormlord's Rune, master Animator
		701150: {Epic: true, Level: 60},   // Graal's Final Strike, the ranger's epic
		701072: {Level: 55},               // Anarchic Rune, a mastery
		700651: {Level: 49},               // Stormblade
		700623: {Level: 49},               // Natureblade
	}
	p := &Player{ServerID: me, Level: 60, Int: 100, Str: 100, Cha: 100}
	at := procAt{stat: flatStat(100), bearer: p, own: me, undead: notUndead, ranks: ranks}
	buff := func(id int, name string, caster EntityID, proc int) *ActiveEffect {
		return &ActiveEffect{SpellID: id, Name: name, Caster: caster, Proc: proc, ProcMax: proc, Until: until}
	}
	crusader := &ActiveEffect{SpellID: 701122, Name: "Crusader's Aura", Caster: me, Until: until,
		Rules: EffectRules{ProcHeal: 200, ProcHealGroup: 30}}
	rune := buff(701218, "Rune of Animation", enchanter, 600)
	ownRune := buff(701218, "Rune of Animation", me, 600)
	stormlord := buff(701232, "Stormlord's Rune", me, 336)
	graal := buff(701150, "Graal's Final Strike", me, 400)
	anarchic := buff(701072, "Anarchic Rune", enchanter, 280)
	stormblade := buff(700651, "Stormblade", me, 200)
	natureblade := buff(700623, "Natureblade", me, 250)

	for _, c := range []struct {
		why  string
		on   []*ActiveEffect
		want *ActiveEffect
	}{
		{"Crusader's Aura, always: over a stronger MCA, an epic", []*ActiveEffect{rune, graal, crusader}, crusader},
		{"an MCA, another's, over the bearer's own epic", []*ActiveEffect{graal, rune}, rune},
		{"an MCA over a stronger plain proc", []*ActiveEffect{buff(700651, "Stormblade", me, 5000), rune}, rune},
		{"the bearer's own MCA over another's, weaker or not", []*ActiveEffect{rune, stormlord}, stormlord},
		{"an epic over a plain one", []*ActiveEffect{anarchic, graal}, graal},
		{"of neither, the higher level over a stronger one", []*ActiveEffect{buff(700651, "Stormblade", me, 900), anarchic}, anarchic},
		{"one level, the stronger", []*ActiveEffect{stormblade, natureblade}, natureblade},
	} {
		if got := procPick(c.on, at, now); len(got) != 1 || got[0] != c.want {
			t.Errorf("%s: picked %v, want %s", c.why, procNames(got), c.want.Name)
		}
	}
	// the bearer's own Rune of Animation and another's Stormlord's Rune: the own one
	if got := procPick([]*ActiveEffect{buff(701232, "Stormlord's Rune", enchanter, 336), ownRune}, at, now); len(got) != 1 || got[0] != ownRune {
		t.Errorf("own MCA: picked %v, want the bearer's own Rune of Animation", procNames(got))
	}
	// with no ranks known (a database that could not be read) the level an effect carries ranks
	// it, then the strength; Crusader's Aura still first, by its name
	at.ranks = nil
	if got := procPick([]*ActiveEffect{rune, crusader}, at, now); len(got) != 1 || got[0] != crusader {
		t.Errorf("no ranks: picked %v, want Crusader's Aura", procNames(got))
	}
}

// The world's ranks reach a player's hit: Rune of Animation (another's MCA) over the ranger's
// own Stormblade, however strong.
func TestTheWorldsRanksReachAHit(t *testing.T) {
	r := newProcRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	r.w.SetSpellRanks(map[int]database.SpellRank{701218: {Master: true, Level: 60}, 700651: {Level: 49}})
	until := r.at(time.Hour)
	r.friend.Effects = []*ActiveEffect{
		{SpellID: 700651, Name: "Stormblade", Caster: r.friend.ServerID, Proc: 2000, ProcMax: 2000, Until: until},
		runeOfAnimation(until)}
	if took, _ := procStrike(r, time.Minute); took != 645 {
		t.Errorf("took %d, want Rune of Animation's 645", took)
	}
}

// One proc buff of each of the four buff categories on at once does not make four procs: the
// Ability Stacking Guide (Cryptic Souls' copy "From EQOA News", and Questmasters' id263, after
// Class Balancing of 2006-04-13) gives buffs four categories, target, self, group/AoE and form,
// but of damage shields/defensive procs and of offensive procs "You can only have 1 of each
// active at one time". A ranger's own Stormblade (self), an enchanter's Rune of Animation
// (target), Anarchic Rune (group) and a necromancer's Corrupt (form): one proc a hit, Rune of
// Animation's (an MCA, the strongest of the two MCAs); with a paladin's Crusader's Aura on too,
// its heal alone. Each stays on.
func TestFourCategoriesOfProcBuffsMakeOneProc(t *testing.T) {
	r := newProcRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	r.w.SetSpellRanks(map[int]database.SpellRank{
		700651: {Level: 49},               // Stormblade, self
		701218: {Master: true, Level: 60}, // Rune of Animation, target
		701072: {Level: 55},               // Anarchic Rune, group
		701121: {Master: true, Level: 60}, // Corrupt, a form (its illusion)
		701122: {Master: true, Level: 60}, // Crusader's Aura, self
	})
	until := r.at(time.Hour)
	const enchanter, necro = EntityID(1001), EntityID(1003)
	stormblade := &ActiveEffect{SpellID: 700651, Name: "Stormblade", Caster: r.friend.ServerID, Proc: 200, ProcMax: 200, Until: until}
	rune := runeOfAnimation(until)
	rune.Caster = enchanter
	anarchic := anarchicRune(until)
	anarchic.Caster = enchanter
	corrupt := &ActiveEffect{SpellID: 701121, Name: "Corrupt", Caster: necro, Proc: 30, ProcMax: 30, Form: 0x8C89BB1B, Until: until}
	r.friend.Effects = []*ActiveEffect{stormblade, rune, anarchic, corrupt}
	if took, told := procStrike(r, time.Minute); took != 645 || len(told) != 1 {
		t.Errorf("four categories: took %d, told %v; want Rune of Animation's 645 alone", took, told)
	}
	if len(r.friend.Effects) != 4 {
		t.Errorf("%d proc buffs on; all four stay", len(r.friend.Effects))
	}
	// the control: as main had it, every one of them rolled (645 + 200 + 280 + 30)
	beginProcHit()
	if hits, _ := procRollsOf(r.friend.Effects, r.friend.StatNow, 20, 20, 0, notUndead, r.at(time.Minute), dice(0, 99)); len(hits) != 4 {
		t.Errorf("the control: %d procs rolled from all four, want 4", len(hits))
	}

	// a paladin's Crusader's Aura with the same four: its heal alone, no proc's hit
	crusader := &ActiveEffect{SpellID: 701122, Name: "Crusader's Aura", Caster: r.friend.ServerID, Until: until,
		Rules: EffectRules{ProcHeal: 200, ProcHealChance: 100}}
	r.friend.Effects = append(r.friend.Effects, crusader)
	r.friend.HP = 100
	if took, _ := procStrike(r, time.Minute); took != 0 || r.friend.HP != 300 {
		t.Errorf("with Crusader's Aura: took %d, healed to %d; want no hit and its 200 heal", took, r.friend.HP)
	}
}

// The rig's creature undead or not: the undead proc works there, the Anarchic Rune elsewhere.
func TestAnUndeadProcGivesWayOnTheLiving(t *testing.T) {
	r := newProcRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	until := r.at(time.Hour)
	r.friend.Effects = []*ActiveEffect{
		{SpellID: 902282, Name: "Undead Proc Level 55", Proc: 650, ProcMax: 650, ProcUndead: true, Until: until},
		anarchicRune(until)}
	for name, want := range map[string]int{"restless skeleton": 650, "sand crab": 280} {
		r.npc.Name = name
		if took, _ := procStrike(r, time.Minute); took != want {
			t.Errorf("%s: took %d, want %d", name, took, want)
		}
	}
}

// A pet with two proc buffs procs once a hit, the stronger.
func TestAPetsProcBuffsDoNotStack(t *testing.T) {
	r := newPetRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	pet, _ := r.summon(t, fireElemental(), 0)
	until := r.at(time.Hour)
	pet.Effects = []*ActiveEffect{anarchicRune(until),
		{SpellID: 700794, Name: "Largesse of Plague", Proc: 1200, ProcMax: 1200, Until: until}}
	procIntn = dice(0, 99)
	r.sent()
	r.w.mu.Lock()
	ps := r.w.petStateLocked(r.p)
	r.enemy.HP, r.enemy.MaxHP = 50000, 50000
	r.w.petHitAsItsRoundLocked(ps, r.enemy, r.at(30*time.Second))
	r.w.mu.Unlock()
	if f := figures(r.sess); len(f) != 2 || f[0] != -1200 { // the proc first (roundprocs.go)
		t.Errorf("the owner was told %v; want the pet's hit and Largesse of Plague's 1200 alone", f)
	}
}

// "stacks": true on an Offensive Proc marks it (EffectRules.ProcStacks), kept over a logout; a
// record without it is not marked.
func TestAProcMarkedToStackIsRead(t *testing.T) {
	js := `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":1800,"stack":1,"level":60,
"sheet_type":"Offensive Proc","effects":[{"type":"Offensive Proc","kind":"proc","stacks":true,"procs":[
{"type":"Dmg/Heal","kind":"hp","amount":-600,"scale":"int","scale_pct":75,"resist":"ar","on":"offense","scope":"target","target_type":"Enemy"}]}]}`
	ae := landedProcBuff(t, "Rune of Animation", js)
	if !ae.Rules.ProcStacks || ae.Proc != 600 {
		t.Fatalf("rules %+v proc %d; want marked to stack, 600", ae.Rules, ae.Proc)
	}
	if plain := landedProcBuff(t, "Rune of Animation", strings.Replace(js, `"stacks":true,`, "", 1)); plain.Rules.ProcStacks {
		t.Error("a record without stacks read as stacking")
	}

	r := newProcRig(t)
	now := r.at(time.Minute)
	ae.Until = r.at(time.Hour)
	r.friend.Effects = []*ActiveEffect{ae}
	rows := savedEffects(r.friend, now)
	r.friend.Effects, r.friend.Buffs = nil, nil
	if len(rows) != 1 || r.w.RestoreEffects(r.fsess, rows, now) != 1 || !r.friend.Effects[0].Rules.ProcStacks {
		t.Fatalf("after a logout: %+v", r.friend.Effects)
	}
}

func procNames(effects []*ActiveEffect) []string {
	var out []string
	for _, ae := range effects {
		out = append(out, ae.Name)
	}
	return out
}
