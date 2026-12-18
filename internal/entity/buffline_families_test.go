package entity

import (
	"testing"
	"time"
)

// The test amounts are the effective bonuses on the bearer, after scaling.
func TestElementalResistsAcrossClasses(t *testing.T) {
	target := t277Stat(701057, 51, 1, "Consume Elements", "target", 1, "fr:80,cr:80")
	group := t277Stat(701061, 51, 2, "Group Consume Elements", "group", 3, "fr:80,cr:80")
	cloak := t277Stat(701191, 60, 1, "Nature's Cloak", "target", 1, "fr:90,cr:90")
	ward := t277Stat(701255, 49, 1, "Ward of Blessings", "target", 1, "fr:75,cr:75,lr:75,pr:75,dr:75,ar:75")
	for _, pair := range [][2]CastSpell{{target, group}, {group, target}, {cloak, group}, {group, cloak}} {
		for _, seq := range [][3]CastSpell{{pair[0], ward, pair[1]}, {ward, pair[0], pair[1]}, {pair[0], pair[1], ward}} {
			c := newCaster(t)
			for j, sp := range seq {
				c.castOn(t, sp, time.Duration(j)*10*time.Second)
			}
			want := 75 + max(staticMods(&pair[0]).FR, staticMods(&pair[1]).FR)
			if m := c.p.Mods; m.FR != want || m.CR != want || m.LR != 75 || m.PR != 75 || m.DR != 75 || m.AR != 75 {
				t.Fatalf("%s, %s, %s: %+v, want fire and cold %d and four other resists 75", seq[0].Name, seq[1].Name, seq[2].Name, m, want)
			}
		}
	}
}

func TestElementsWithAreaWard(t *testing.T) {
	ward := wbSpell(701185, 60, 0, "Mega's Mighty Carapace", carapaceJSON)
	weak := t277Stat(700358, 33, 1, "Resist Elements", "target", 1, "fr:45,cr:45")
	strong := t277Stat(701061, 51, 2, "Group Consume Elements", "group", 3, "fr:80,cr:80")
	strong.Def.Duration = time.Minute
	c := newCaster(t)
	c.castOn(t, ward, 0)
	c.castOn(t, strong, 10*time.Second)
	c.castOn(t, weak, 20*time.Second)
	if m := c.p.Mods; m.FR != 155 || m.CR != 155 || m.PR != 75 {
		t.Fatalf("group elements and the ward: %+v", m)
	}
	c.tick(80 * time.Second)
	if m := c.p.Mods; m.FR != 120 || m.CR != 120 || m.PR != 75 {
		t.Fatalf("targeted elements should resume beside the ward: %+v", m)
	}
}

func TestAlchemistAreaUpgrades(t *testing.T) {
	inspiration := t277Stat(700719, 60, 0, "Inspiration", "player_aoe", 700719, "agi:60,int:60")
	concentration := t277Stat(900127, 60, 0, "Concentration", "player_aoe", 900127, "dex:60,wis:60")
	for _, seq := range [][]CastSpell{
		{t277Stat(700730, 55, 1, "Prodigious Thought", "target", 700833, "agi:50,int:50"), inspiration,
			t277Stat(701153, 60, 2, "Group Cunning", "group", 700065, "dex:55,wis:55"), concentration},
		{concentration, t277Stat(700773, 60, 1, "Cunning Intent", "target", 700065, "dex:55,wis:55"),
			inspiration, t277Stat(701081, 55, 2, "Group Prodigiousness", "group", 700833, "agi:50,int:50")},
	} {
		c := newCaster(t)
		for j, sp := range seq {
			c.castOn(t, sp, time.Duration(j)*10*time.Second)
		}
		if m := c.p.Mods; m.Agi != 60 || m.Int != 60 || m.Dex != 60 || m.Wis != 60 {
			t.Fatalf("area and ordinary ranks: %+v", m)
		}
		c.castOn(t, t277Stat(701245, 60, 0, "Tribal Spirit", "player_aoe", 700149, "str:65,sta:65,agi:65,dex:65"), 50*time.Second)
		if m := c.p.Mods; m.Agi != 125 || m.Dex != 125 || m.Wis != 60 || m.Int != 60 {
			t.Fatalf("with Tribal Spirit: %+v", m)
		}
	}
}

func TestClericPaladinACOnly(t *testing.T) {
	order := t277Stat(700805, 60, 1, "Order", "target", 700189, "ac:650,maxhp:650")
	center := t277Stat(700090, 6, 1, "Center", "target", 700189, "ac:120,maxhp:120")
	defender := t277Stat(700831, 55, 2, "Zealous Defender", "group", 3, "ac:310,pr:185,dr:185")
	druid := t277Stat(700828, 60, 1, "Tunare's Blessing", "target", 1, "ac:750,maxhp:150,maxpower:300")
	for _, cleric := range []CastSpell{order, center} {
		for _, pair := range [][2]CastSpell{{cleric, defender}, {defender, cleric}} {
			c := newCaster(t)
			c.castOn(t, druid, 0)
			c.castOn(t, pair[0], 10*time.Second)
			c.castOn(t, pair[1], 20*time.Second)
			hp := staticMods(&cleric).MaxHP
			want := StatMods{AC: 750 + max(310, hp), MaxHP: 150 + hp, MaxPower: 300, PR: 185, DR: 185}
			if c.p.Mods != want {
				t.Fatalf("%s then %s: %+v, want %+v", pair[0].Name, pair[1].Name, c.p.Mods, want)
			}
			if got := (&NPC{Effects: c.p.Effects}).effectMods(); got != want {
				t.Fatalf("pet: %+v, want %+v", got, want)
			}
			c.tick(c.p.Effects[1].Until.Sub(c.at(0)) + time.Millisecond)
			if got := c.p.Mods; got != staticMods(&pair[1]) {
				t.Fatalf("after expiry: %+v, want %s alone", got, pair[1].Name)
			}
		}
	}
}

// A keep restart can restore both pre-fix lines at equal rank and strength.
// Neither a second contribution nor dropping the longer timer is correct.
func TestOldStackLinesAfterRestore(t *testing.T) {
	now := time.Unix(1800000000, 0)
	for _, tc := range []struct {
		a, b          int
		first, second string
		mods          StatMods
	}{
		{701057, 701061, "stack1 player +CR +FR", "stack3 player +CR +FR", StatMods{CR: 80, FR: 80}},
		{700719, 700730, "stack700719 player +AGI +INT", "stack700833 player +AGI +INT", StatMods{Agi: 60, Int: 60}},
		{900127, 700773, "stack900127 player +DEX +WIS", "stack700065 player +DEX +WIS", StatMods{Dex: 60, Wis: 60}},
	} {
		es := []*ActiveEffect{{SpellID: tc.a, Name: "one", Rank: 60, Line: tc.first, Mods: tc.mods, Until: now.Add(time.Minute)},
			{SpellID: tc.b, Name: "two", Rank: 60, Line: tc.second, Mods: tc.mods, Until: now.Add(2 * time.Minute)}}
		rows := effectRows(es, now, nil)
		if len(rows) != 2 {
			t.Fatalf("saved %d effects", len(rows))
		}
		restored := []*ActiveEffect{effectFromRow(rows[0], now), effectFromRow(rows[1], now)}
		for _, active := range [][]*ActiveEffect{restored, restored[1:]} {
			if got := sumEffectMods(active); got != tc.mods {
				t.Fatalf("%d and %d after restore: %+v, want %+v", tc.a, tc.b, got, tc.mods)
			}
		}
	}
}
