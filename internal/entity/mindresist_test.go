package entity

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The mind resist (StatMind, ours, a GM's ask of 2026-12-02): a hidden resist
// for tuning by hand. Nothing gives it; an effect on it lands as if no resist
// were there, but on a creature whose template names MIND.

// The effects JSON names it as an effect's resist alone ("resist": "mind"):
// as a stat it is refused, and a line does not read it. A resist debuff can be
// put on it.
func TestTheMindResistIsAResistsNameAlone(t *testing.T) {
	nuke := SpellDefFrom("Test Mind Blast", "", "", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"stack":0,"level":30,
		"effects":[{"kind":"hp","amount":-500,"resist":"mind"},{"kind":"hp_tick","amount":-50,"resist":" MIND "}]}`)
	if len(nuke.Effects) != 2 || nuke.Effects[0].Kind != EffectHP || nuke.Effects[0].Resist != StatMind ||
		nuke.Effects[1].Kind != EffectHPTick || nuke.Effects[1].Resist != StatMind {
		t.Errorf("a mind nuke reads %+v, want its hit and its tick on the mind resist", nuke.Effects)
	}
	if st, ok := workbookResist(&nuke); !ok || st != StatMind {
		t.Errorf("a templated creature's mind nuke goes by %v %v, want mind", st, ok)
	}
	debuff := SpellDefFrom("Test Unravel", "", "", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":60,"stack":0,"level":30,
		"effects":[{"kind":"stat","stat":"ar","amount":-75,"resist":"mind"}]}`)
	if len(debuff.Effects) != 1 || debuff.Effects[0].Stat != StatAR || debuff.Effects[0].Amount != -75 || debuff.Effects[0].Resist != StatMind {
		t.Errorf("an arcane resist debuff on mind reads %+v", debuff.Effects)
	}
	for _, js := range []string{
		`{"v":1,"scope":"target","stack":0,"level":30,"duration_s":600,"effects":[{"kind":"stat","stat":"mind","amount":60}]}`,
		`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"stack":0,"level":30,"duration_s":60,"effects":[{"kind":"stat","stat":"mind","amount":-60}]}`,
		`{"v":1,"scope":"self","stack":0,"level":1,"effects":[{"kind":"stat_set","stat":"mind","amount":500}]}`,
	} {
		if d := SpellDefFrom("Test", "", "", js); len(d.Effects) != 0 {
			t.Errorf("%s reads %+v, want nothing: mind is no stat", js, d.Effects)
		}
	}
	if got := ParseSpellText("Target, Increase Resist Mind by 50"); len(got.Effects) != 0 {
		t.Errorf("a line raising mind reads %+v, want nothing", got.Effects)
	}
	p := &Player{Wis: 300, FireR: 40, ArcaneR: 40, Mods: StatMods{FR: 10, AR: 10, Wis: 70}}
	if got := p.StatNow(StatMind); got != 0 {
		t.Errorf("a player's mind resist: %d, want 0 whatever its gear, WIS and buffs", got)
	}
	if !elementStat(StatMind) || playerSideResist(StatMind) != StatNone || playerSideResist(StatFR) != StatFR ||
		playerSideResist(StatNone) != StatNone {
		t.Errorf("elementStat / playerSideResist")
	}
	if shieldResistStat(" mind ") != StatMind || shieldResistStat("MND") != StatNone || statName(StatMind) != "MIND" {
		t.Errorf("a template's MIND and its #stats name")
	}
}

// A creature never resists a mind effect whole by its level: a workbook
// effect, a proc and a defensive proc that its level would turn all land.
func TestAMindEffectIsNeverResistedWhole(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	npc := &NPC{ServerID: 9, Level: 70}
	if got := npcSpellResistPct(10, npc, StatAR, now); got <= 0 {
		t.Fatalf("the control: a level 70's resist of a level 10's arcane effect is %d%%", got)
	}
	if got := npcSpellResistPct(10, npc, StatMind, now); got != 0 {
		t.Errorf("a level 70's resist of a level 10's mind effect: %d%%, want 0", got)
	}
	notUndead := func() bool { return false }
	for _, c := range []struct {
		resist   Stat
		resisted int
	}{{StatAR, 1}, {StatNone, 1}, {StatMind, 0}} {
		effects := []*ActiveEffect{{Proc: 64, ProcMax: 64, Until: now.Add(time.Minute), Rules: EffectRules{Resist: c.resist}}}
		if hits, resisted := procRolls(effects, flatStat(100), 30, 30, 0, notUndead, now, dice(0, 4)); len(hits) != 1 || resisted != c.resisted {
			t.Errorf("a proc of resist %v at par, its resist roll under 5: hits %v, resisted %d; want %d", c.resist, hits, resisted, c.resisted)
		}
		ward := shieldEffect("A Ward", 0, 50, now.Add(time.Minute))
		ward.Rules.Resist = c.resist
		if hits, resisted := shieldAnswers([]*ActiveEffect{ward}, 44, 44, 0, notUndead, now, dice(0, 0, 0)); len(hits) != 1 || resisted != c.resisted {
			t.Errorf("a defensive proc of resist %v, its resist roll 0: hits %+v, resisted %d; want %d", c.resist, hits, resisted, c.resisted)
		}
	}
}

// A template strong in mind (resist_kind MIND, or MIND:N) takes a mind hit as
// one strong in fire takes a fire hit (TestACreatureStrongInAResist); one
// strong in all six takes a mind hit whole; a taken_resist of MIND raises it.
func TestACreatureTunedForMind(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	now := time.Unix(1_800_000_000, 0)
	tm := &ClassTemplate{}
	tm.ResistKind, tm.ResistPct = "MIND", 75
	npc := &NPC{ServerID: 9, Level: 54, tmpl: tm}
	if got := creatureResists(StatMind, npc, -1000, now); got != -250 {
		t.Errorf("mind at 75%%: %d, want -250", got)
	}
	if got := creatureResists(StatFR, npc, -1000, now); got != -1000 {
		t.Errorf("fire on a creature strong in mind: %d, want -1000", got)
	}
	if got := creatureResists(StatMind, &NPC{Level: 54}, -1000, now); got != -1000 {
		t.Errorf("mind on a creature of no template: %d, want -1000", got)
	}
	tm.ResistKind, tm.ResistPct = "FR,CR,LR,AR,PR,DR", 90
	if got := creatureResists(StatMind, npc, -1000, now); got != -1000 {
		t.Errorf("mind on a creature strong in the six: %d, want -1000", got)
	}
	tm.ResistKind = "FR,MIND:40"
	if got := creatureResists(StatMind, npc, -1000, now); got != -600 {
		t.Errorf("MIND:40: %d, want -600", got)
	}
	tm.ResistKind, tm.ResistPct, tm.TakenResist = "", 0, "MIND:120"
	if got := creatureResists(StatMind, npc, -1000, now); got != -1200 {
		t.Errorf("taken_resist MIND:120: %d, want -1200", got)
	}
	if got := creatureResists(StatFR, npc, -1000, now); got != -1000 {
		t.Errorf("fire beside taken_resist MIND:120: %d, want -1000", got)
	}
}

// Through the landings, every roll a resist roll that would turn it: an arcane
// resist debuff put on mind lands where the same on arcane is resisted; a mind
// nuke lands whole where a fire one lands at its least; on a crab tuned strong in
// mind a mind nuke lands a quarter, and whole again on one strong in fire.
func TestTheMindResistThroughALanding(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	r, _, _ := charmRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	crab := r.enemy
	crab.HP, crab.MaxHP = 5000000, 5000000
	crab.Level = r.p.Level + 10 // a resist roll's chance above 0 against the caster
	land := func(s CastSpell, at time.Duration) int {
		before := crab.HP
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.landOnNPCLocked(&castState{spell: s, caster: r.p.ServerID, targets: []EntityID{crab.ServerID}}, r.p, r.sess, crab, r.at(at))
		return before - crab.HP
	}
	debuff := func(id int, resist string) CastSpell {
		return wbSpell(id, 20, 1, "Test Unravel "+resist, fmt.Sprintf(`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":600,"stack":0,"level":20,"min_level":1,"req_equipment":"Any",
			"effects":[{"id":"0001","type":"Statistic Change","kind":"stat","stat":"ar","amount":-75,"resist":"%s"}]}`, resist))
	}
	arcaneOff := func() int {
		off := 0
		for _, e := range crab.Effects {
			off = min(off, e.Mods.AR)
		}
		return off
	}
	procIntn = func(int) int { return 0 } // every resist roll under its chance: resisted, where it is rolled
	land(debuff(9321, "ar"), 0)
	if got := arcaneOff(); got != 0 {
		t.Fatalf("the control: the arcane debuff on arcane landed (%d AR) under a roll that resists it", got)
	}
	land(debuff(9322, "mind"), 0)
	if got := arcaneOff(); got != -75 {
		t.Errorf("the arcane debuff on mind: %d AR on the crab, want -75", got)
	}
	crab.Effects = nil

	nuke := func(id int, resist string) CastSpell {
		return wbSpell(id, 20, 1, "Test Nuke "+resist, fmt.Sprintf(`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"stack":0,"level":20,"min_level":1,"req_equipment":"Any",
			"effects":[{"id":"0001","type":"Dmg/Heal","kind":"hp","amount":-5000,"level_pct":10000,"resist":"%s"}]}`, resist)) // resisted, its least: 5000
	}
	mind, fire := nuke(9323, "mind"), nuke(9324, "fr")
	resistedFire, resistedMind := land(fire, time.Second), land(mind, time.Second)
	procIntn = func(int) int { return 99 } // nothing resisted whole
	whole := land(fire, time.Second)
	if whole <= 0 || resistedFire >= whole || resistedMind != whole {
		t.Errorf("under a roll that resists: fire %d, mind %d; unresisted %d (want fire at its least, mind whole)", resistedFire, resistedMind, whole)
	}
	near := func(got, want int) bool { return got >= want-2 && got <= want+2 }
	crab.tmpl = &ClassTemplate{}
	crab.tmpl.ResistKind, crab.tmpl.ResistPct = "MIND", 75
	if got := land(mind, time.Second); !near(got, whole/4) {
		t.Errorf("a mind nuke on a crab strong in mind: %d, want a quarter of %d", got, whole)
	}
	if got := land(fire, time.Second); got != whole {
		t.Errorf("a fire nuke on a crab strong in mind: %d, want %d", got, whole)
	}
	crab.tmpl.ResistKind = "FR"
	if got := land(mind, time.Second); got != whole {
		t.Errorf("a mind nuke on a crab strong in fire: %d, want %d", got, whole)
	}
}

// A creature's proc of MIND on a player lands whole and its line names no
// resist; the same of FR names the player's resist (the control). The player's
// line is all a player sees of it.
func TestACreaturesMindHitOnAPlayerIsUnnamed(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	r, _, _ := charmRig(t)
	crab := r.enemy
	r.p.FireR = 175
	hit := func(resist string) (int, [][]byte) {
		r.p.HP, r.p.MaxHP = 5000, 5000
		r.sent()
		r.w.mu.Lock()
		r.w.creatureProcHitLocked(r.sess, r.p, crab, "Brain Pinch", 400, resist, r.at(time.Second))
		r.w.mu.Unlock()
		return 5000 - r.p.HP, r.sent()
	}
	said := func(msgs [][]byte, s string) bool {
		for _, m := range msgs {
			if bytes.Contains(m, wide16(s)) || bytes.Contains(m, []byte(s)) {
				return true
			}
		}
		return false
	}
	fr, frMsgs := hit("FR")
	if fr != 200 || !said(frMsgs, "your resist took") {
		t.Errorf("the control, an FR proc on 175 FR: took %d (want 200), its line naming the resist: %v", fr, said(frMsgs, "your resist took"))
	}
	mind, mindMsgs := hit("MIND")
	if mind != 400 || said(mindMsgs, "resist") || !said(mindMsgs, "hits you for 400.") {
		t.Errorf("a MIND proc: took %d (want 400), naming a resist %v, its plain line %v", mind, said(mindMsgs, "resist"), said(mindMsgs, "hits you for 400."))
	}
}

// A creature's spell, its drain of power and its damage over time on the mind
// resist land whole on a player, however strong its resists, and their lines
// name no resist; a fire spell's beside them names it (the control).
func TestACreaturesMindSpellOnAPlayerIsUnnamed(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	c := newCaster(t)
	c.p.HP, c.p.MaxHP, c.p.Power, c.p.MaxPower = 100000, 100000, 5000, 5000
	c.p.FireR, c.p.ArcaneR = 315, 315
	tm := &ClassTemplate{}
	npc := &NPC{ServerID: 2003, Name: "a mind flayer", Level: 30, HP: 500, MaxHP: 500, X: 101, Y: 10, Z: 100, tmpl: tm}
	c.w.NPCs[npc.ServerID] = npc
	cast := func(resist Stat, effects []SpellEffect) (int, int, string) {
		hp, power := c.p.HP, c.p.Power
		drain(c.sess)
		c.w.mu.Lock()
		c.w.templateHitLocked(&npcCast{npc: npc, tmpl: tm, spell: &CastSpell{Name: "Brain Blast", resist: resist}, pct: 100},
			c.p.ServerID, effects, c.at(time.Second))
		c.w.mu.Unlock()
		return hp - c.p.HP, power - c.p.Power, strings.Join(linesOf(drain(c.sess)), "|")
	}
	hit := []SpellEffect{{Kind: EffectHP, Amount: -1000, AmountMax: -1000}}
	if took, _, lines := cast(StatFR, hit); took != 100 || !strings.Contains(lines, "resist") {
		t.Errorf("the control, fire at 315 FR: took %d (want 100), lines %q", took, lines)
	}
	if took, _, lines := cast(StatMind, hit); took != 1000 || strings.Contains(lines, "resist") || !strings.Contains(lines, "hits you for 1000.") {
		t.Errorf("mind: took %d (want 1000), lines %q", took, lines)
	}
	tap := []SpellEffect{{Kind: EffectPower, Amount: -300, AmountMax: -300}}
	if _, lost, lines := cast(StatMind, tap); lost != 300 || strings.Contains(lines, "resist") || !strings.Contains(lines, "drains 300 of your power.") {
		t.Errorf("a mind power drain: lost %d (want 300), lines %q", lost, lines)
	}
	tick := func(resist Stat) (int, string) {
		hp := c.p.HP
		drain(c.sess)
		c.w.mu.Lock()
		c.w.npcTickLocked(c.p, &ActiveEffect{Name: "Brain Rot", HPTick: -200, npcFoe: npc.ServerID, npcResist: resist}, c.at(2*time.Second))
		c.w.mu.Unlock()
		return hp - c.p.HP, strings.Join(linesOf(drain(c.sess)), "|")
	}
	if took, lines := tick(StatAR); took != 20 || !strings.Contains(lines, "resist") {
		t.Errorf("the control, an arcane tick at 315 AR: took %d (want 20), lines %q", took, lines)
	}
	if took, lines := tick(StatMind); took != 200 || strings.Contains(lines, "resist") || !strings.Contains(lines, "hits you for 200.") {
		t.Errorf("a mind tick: took %d (want 200), lines %q", took, lines)
	}
}
