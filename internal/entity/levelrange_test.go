package entity

import (
	"strings"
	"testing"
)

// levelShare with a level range (SpellEffect.LevelFrom, LevelTo): the
// figure at LevelFrom and below, LevelPct/100 a level past it, none past
// LevelTo; with no range the caster's whole level counts, as before.
func TestLevelShareRange(t *testing.T) {
	human := SpellEffect{Kind: EffectStat, Stat: StatMaxHP, Amount: 50, AmountMax: 50, LevelPct: 500, LevelFrom: 20, LevelTo: 60}
	half := SpellEffect{Kind: EffectStat, Stat: StatDex, Amount: 5, AmountMax: 5, LevelPct: 50, LevelFrom: 20, LevelTo: 60}
	open := SpellEffect{Kind: EffectHP, Amount: -100, AmountMax: -100, LevelPct: 1000}
	from := SpellEffect{Kind: EffectStat, Stat: StatStr, Amount: 15, AmountMax: 15, LevelPct: 75, LevelFrom: 40}
	// a third of a point short a level by level_pct; amount_to lands on it
	barb := SpellEffect{Kind: EffectStat, Stat: StatMaxHP, Amount: 50, AmountMax: 50, AmountTo: 150, LevelFrom: 30, LevelTo: 60}
	for _, c := range []struct {
		name  string
		e     SpellEffect
		level int
		want  int
	}{
		{"below the range: none", human, 1, 0},
		{"at its first level: none", human, 20, 0},
		{"a level past it", human, 21, 5},
		{"mid range", human, 40, 100},
		{"at its last level", human, 60, 200},
		{"past its last level: held", human, 75, 200},
		{"half a point a level, rounded down", half, 21, 0},
		{"half a point a level at 60", half, 60, 20},
		{"no range: the whole level", open, 30, 300},
		{"a start and no top", from, 70, 22},
		{"amount_to: below its range", barb, 10, 0},
		{"amount_to: a level in", barb, 31, 3},
		{"amount_to: halfway", barb, 45, 50},
		{"amount_to: its figure at its last level", barb, 60, 100},
		{"amount_to: held past it", barb, 70, 100},
	} {
		if got := levelShare(c.e, c.level); got != c.want {
			t.Errorf("%s: levelShare at %d = %d, want %d", c.name, c.level, got, c.want)
		}
	}
}

// glamourHuman and glamourBrownie are the revamped Glamours' effects JSON
// as the data change writes them (tier 1 from level 20; tier 5 flat, its
// run speed its caster's alone).
const glamourHuman = `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":3600,"stack":4,"level":1,"min_level":1,"req_equipment":"Any","sheet_type":"Faction Change","arch_type":"Illusion","effects":[
{"id":"024E","type":"Faction Change","kind":"faction"},
{"id":"024F","type":"Statistic Change","kind":"stat","stat":"maxhp","amount":50,"amount_to":250,"level_from":20,"level_to":60},
{"id":"024F","type":"Statistic Change","kind":"stat","stat":"ac","amount":50,"amount_to":150,"level_from":20,"level_to":60},
{"id":"0250","type":"Alter Appearance","kind":"illusion","sprite":"0xC698D870"}]}`

const glamourBrownie = `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":3600,"stack":4,"level":60,"min_level":36,"req_equipment":"Any","sheet_type":"Statistic Change","arch_type":"Illusion","effects":[
{"id":"02F0","type":"Statistic Change","kind":"stat","stat":"agi","amount":70},
{"id":"02F0","type":"Statistic Change","kind":"stat","stat":"dex","amount":70},
{"id":"02F0","type":"Statistic Change","kind":"stat","stat":"cha","amount":70},
{"id":"02F0","type":"Statistic Change","kind":"stat","stat":"maxpower","amount":250},
{"id":"02F1","type":"Alter Appearance","kind":"illusion","sprite":"0x52EB7643"},
{"id":"021B","type":"Increase Speed","kind":"speed","amount":130,"self_only":true}]}`

// glamourOn is the Glamour's effect on bearer after rig r's enchanter, at
// level, casts it there; nil when nothing of it is on.
func glamourOn(t *testing.T, r *tagRig, id int, name, effects string, level int, bearer *Player) *ActiveEffect {
	t.Helper()
	d := SpellDefFrom(name, "", "", effects)
	if len(d.Effects) == 0 {
		t.Fatalf("%s: no effects read", name)
	}
	r.p.Level = level
	cs := &castState{spell: CastSpell{SpellID: id, Name: name, Level: 60, Scope: 1, Def: d},
		caster: r.p.ServerID, targets: []EntityID{bearer.ServerID}}
	r.w.landOnPlayerLocked(cs, r.p, r.sess, bearer, r.t0)
	for _, ae := range bearer.Effects {
		if ae.SpellID == id {
			return ae
		}
	}
	return nil
}

// The revamped Glamour: Human on a friend grows with its caster's level from
// 20 to 60 (50 to 250 hit points, 50 to 150 AC), its base below 20 and held
// at 60 above it.
func TestGlamourScalesWithCasterLevel(t *testing.T) {
	r := newTagRig(t)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	for _, c := range []struct{ level, hp, ac int }{
		{1, 50, 50}, {20, 50, 50}, {30, 100, 75}, {40, 150, 100}, {60, 250, 150},
	} {
		r.friend.Effects = nil
		ae := glamourOn(t, r, 496, "Glamour: Human", glamourHuman, c.level, r.friend)
		if ae == nil {
			t.Fatalf("level %d: the Glamour did not land", c.level)
		}
		if hp, ac := ae.Mods.get(StatMaxHP), ae.Mods.get(StatAC); hp != c.hp || ac != c.ac {
			t.Errorf("level %d caster: %d HP, %d AC, want %d, %d", c.level, hp, ac, c.hp, c.ac)
		}
	}
}

// Glamour: Brownie's run speed is its caster's alone: cast on a friend, the
// friend takes its stats and no speed; cast on itself, the enchanter takes
// both. The control: without self_only the friend runs too.
func TestGlamourBrownieSpeedOnCasterOnly(t *testing.T) {
	r := newTagRig(t)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.friend.Level = 60 // the Brownie's lowest is 36

	on := glamourOn(t, r, 701147, "Glamour: Brownie", glamourBrownie, 60, r.friend)
	if on == nil {
		t.Fatal("cast on a friend: nothing landed")
	}
	if on.Speed {
		t.Error("cast on a friend: the friend runs, want the speed its caster's alone")
	}
	if got := on.Mods.get(StatAgi); got != 70 {
		t.Errorf("cast on a friend: AGI %d, want 70", got)
	}
	if got := on.Mods.get(StatMaxPower); got != 250 {
		t.Errorf("cast on a friend: power %d, want 250", got)
	}
	for _, ae := range r.p.Effects {
		if ae.SpellID == 701147 || ae.SpellID == -701147 {
			t.Errorf("cast on a friend: its caster got %q too", ae.Name)
		}
	}

	self := glamourOn(t, r, 701147, "Glamour: Brownie", glamourBrownie, 60, r.p)
	if self == nil {
		t.Fatal("cast on itself: nothing landed")
	}
	if !self.Speed {
		t.Error("cast on itself: no run speed")
	}
	if got := self.Mods.get(StatCha); got != 70 {
		t.Errorf("cast on itself: CHA %d, want 70", got)
	}

	// the control: the same spell with its speed for anyone
	r.friend.Effects = nil
	open := glamourOn(t, r, 701147, "Glamour: Brownie", strings.Replace(glamourBrownie, `,"self_only":true`, ``, 1), 60, r.friend)
	if open == nil || !open.Speed {
		t.Error("control: without self_only the friend should run")
	}
}
