package entity

import (
	"strings"
	"testing"
	"time"
)

// werepower_test.go — jibrish, 2027-01-02: each were form's stats without its
// look, never beside a were form or another illusion of stats, beside one of
// looks alone; hunted by werehunters and ended by Remove Illusion as a form is.

func ratPower() CastSpell {
	return wereSpell(918201, "Feral Rat Power", "The power of the beast without changing your form.", wereRatJSON)
}

func feralRat() CastSpell { return wereSpell(1812, "Feral Rat Form", "CM: Illusion", wereRatJSON) }

func namesOn(p *Player) string {
	var n []string
	for _, e := range p.Effects {
		n = append(n, e.Name)
	}
	return strings.Join(n, ", ")
}

func TestEveryWereFormHasItsPowersName(t *testing.T) {
	for form := range wereForms {
		name := strings.TrimSuffix(form, " form") + " Power"
		if !IsWerePower(name) || !IsWereForm(name) || firstWereForms[strings.ToLower(name)] {
			t.Errorf("%q: power %v, were form %v", name, IsWerePower(name), IsWereForm(name))
		}
		if IsWerePower(form) {
			t.Errorf("%q read as a power", form)
		}
	}
	for _, name := range []string{"Gather Power", "Bear Power", "Power", " power", "", "Vampire Power", "Ratwere"} {
		if IsWerePower(name) {
			t.Errorf("%q read as a were's power", name)
		}
	}
}

// The power gives the form's stats, the form's time and its bearer's own body,
// and Remove Illusion ends it whole.
func TestAWerePowerGivesTheFormsStatsInItsBearersBody(t *testing.T) {
	c := illusionRig(t)
	c.p.Level = 45 // five sixths of a form's figures (werescale.go)
	agi := c.p.StatNow(StatAgi)
	c.land(t, feralRat(), 0xFFFFFFFF, 0)
	gain := c.p.StatNow(StatAgi) - agi
	c.land(t, ratPower(), 0xFFFFFFFF, 20*time.Second)
	if got := namesOn(c.p); got != "Feral Rat Power" {
		t.Fatalf("the power over its form leaves %q, want the power alone", got)
	}
	if got := c.p.StatNow(StatAgi) - agi; got != gain || got != 67 {
		t.Errorf("the power gives %d AGI, the form %d, want 67 each", got, gain)
	}
	if m, s := channelBody(c.p); m != gnomeMale || s != 1 {
		t.Errorf("under the power: model %#x scale %v, want the gnome's own", m, s)
	}
	if left := c.p.Effects[0].Until.Sub(c.at(0)); left < wereFormLasts/2 {
		t.Errorf("the power lasts %v, want until dropped", left)
	}
	c.land(t, illusionSpell(1793, "Remove Illusion", "", ""), 0xFFFFFFFF, 40*time.Second)
	if len(c.p.Effects) != 0 || c.p.StatNow(StatAgi) != agi {
		t.Errorf("after Remove Illusion: %q on, AGI %d, want none and %d", namesOn(c.p), c.p.StatNow(StatAgi), agi)
	}
}

// Under a power an illusion of stats is refused before it costs anything; one
// of looks alone lands and shows, and the next takes only the look off.
func TestUnderAWerePowerOnlyALookAloneLands(t *testing.T) {
	c := illusionRig(t)
	c.p.Level = 60
	agi := c.p.StatNow(StatAgi)
	c.land(t, ratPower(), 0xFFFFFFFF, 0)
	form := feralRat()
	form.PowerCost = 10
	power := c.p.Power
	if c.w.StartCast(c.sess, form, 0xFFFFFFFF, c.at(20*time.Second)) {
		t.Fatal("Feral Rat Form began under Feral Rat Power")
	}
	c.sent()
	if c.p.Power != power || namesOn(c.p) != "Feral Rat Power" {
		t.Errorf("the refused form: power %d of %d, effects %q", c.p.Power, power, namesOn(c.p))
	}

	c.p.Power = c.p.MaxPower
	elf := illusionSpell(503, "Glamour: Elf", "Elf form, Increase DEX by 10, 10min", "")
	power = c.p.Power
	if c.w.StartCast(c.sess, elf, 0xFFFFFFFF, c.at(40*time.Second)) || c.p.Power != power || namesOn(c.p) != "Feral Rat Power" {
		t.Errorf("a glamour of stats under the power began: power %d of %d, %q", c.p.Power, power, namesOn(c.p))
	}
	c.sent()

	c.p.Power = c.p.MaxPower
	c.land(t, troll(), 0xFFFFFFFF, 60*time.Second)
	if m, _ := channelBody(c.p); m != trollMale || c.p.StatNow(StatAgi) != agi+80 {
		t.Errorf("Illusion: Troll under the power: model %#x, AGI %d; want the troll's and %d (%q)", m, c.p.StatNow(StatAgi), agi+80, namesOn(c.p))
	}
	c.p.Power = c.p.MaxPower
	golem := illusionSpell(566, "Illusion: Clay Golem", "Self, Golem Form, 10min", "Illusion only")
	c.land(t, golem, 0xFFFFFFFF, 80*time.Second)
	if m, _ := channelBody(c.p); m != clayGolem || namesOn(c.p) != "Feral Rat Power, Illusion: Clay Golem" {
		t.Errorf("the next look: model %#x, effects %q", m, namesOn(c.p))
	}

	// another power takes the power's place, the look staying
	mouse := wereSpell(918202, "Mouse Power", "", wereRatJSON)
	c.land(t, mouse, 0xFFFFFFFF, 100*time.Second)
	if m, _ := channelBody(c.p); m != clayGolem || namesOn(c.p) != "Illusion: Clay Golem, Mouse Power" {
		t.Errorf("Mouse Power over it: model %#x, effects %q", m, namesOn(c.p))
	}
	// revealed, the beast shows through the look
	c.p.Effects = append(c.p.Effects, &ActiveEffect{SpellID: WereRevealSpellID, Name: "Revealed", Until: c.at(time.Hour)})
	if m, _ := channelBody(c.p); m != spriteBody(0x81073811) {
		t.Errorf("revealed: model %#x, want the rat's", m)
	}
}

// The control: with no power on, every illusion still replaces the last.
func TestIllusionsStillReplaceEachOtherWithNoPower(t *testing.T) {
	c := illusionRig(t)
	c.p.Level = 60
	c.land(t, feralRat(), 0xFFFFFFFF, 0)
	c.land(t, troll(), 0xFFFFFFFF, 20*time.Second)
	if namesOn(c.p) != "Illusion: Troll" {
		t.Errorf("Illusion: Troll over a were form leaves %q", namesOn(c.p))
	}
	c.land(t, feralRat(), 0xFFFFFFFF, 40*time.Second)
	if namesOn(c.p) != "Feral Rat Form" {
		t.Errorf("a were form over Illusion: Troll leaves %q", namesOn(c.p))
	}
}

func TestAPowerStacksWithOtherBuffsAsItsFormDoes(t *testing.T) {
	form, power := feralRat(), ratPower()
	if EffectLine(&form) != EffectLine(&power) {
		t.Errorf("lines %q and %q", EffectLine(&form), EffectLine(&power))
	}
}

func TestAWerehunterHuntsAWerePower(t *testing.T) {
	f := newAggroFix(t, 34)
	f.p.Effects = append(f.p.Effects, &ActiveEffect{SpellID: 918203, Name: "Wolfwere Power", Form: 0x1234, Until: f.now.Add(time.Hour)})
	h := f.npc(4101, "Werehunter", 37, humanBody, 1050, 1000)
	f.huntFor(5 * time.Second)
	if !f.p.wereRevealed() {
		t.Fatal("a were's power was not revealed")
	}
	f.huntFor(WereHuntWait + 500*time.Millisecond)
	if !f.attacks(h) {
		t.Fatal("the werehunter did not attack a were's power")
	}

	f = newAggroFix(t, 34)
	f.p.Effects = append(f.p.Effects, &ActiveEffect{SpellID: 918203, Name: "Wolfwere Power", Form: 0x1234, Until: f.now.Add(time.Hour)})
	h = f.npc(4101, "Werehunter", 37, humanBody, 1050, 1000)
	f.huntFor(5 * time.Second)
	f.dropForm() // Remove Illusion in time
	f.huntFor(WereHuntWait + time.Second)
	if f.attacks(h) {
		t.Error("the werehunter attacked after Remove Illusion")
	}
}

// What counts as an illusion of stats, by the effects the database holds.
func TestWhichIllusionsGiveStats(t *testing.T) {
	def := func(name, effects string) SpellDef {
		return SpellDefFrom(name, "", "", `{"v":1,"scope":"self","target_type":"Self","duration_s":600,"stack":0,"effects":[`+
			`{"type":"Alter Appearance","kind":"illusion","sprite":"0x81073811"}`+effects+`]}`)
	}
	for _, c := range []struct {
		name, effects string
		want          bool
	}{
		{"a look alone", ``, false},
		{"a faction's regard", `,{"type":"Faction Change","kind":"faction"}`, false},
		{"a speed", `,{"type":"Increase Speed","kind":"speed","amount":130}`, false},
		{"a stat", `,{"type":"Statistic Change","kind":"stat","stat":"dex","amount":10}`, true},
		{"a stat all of scaling", `,{"type":"Statistic Change","kind":"stat","stat":"int","amount":0,"scale":"int","scale_pct":5}`, true},
		{"a stat set", `,{"type":"Statistic Absolute","kind":"stat_set","stat":"str","amount":500}`, true},
		{"a hit point factor", `,{"type":"Statistic Change","kind":"hp_factor","amount":12}`, true},
		{"a loss alone", `,{"type":"Statistic Change","kind":"stat","stat":"int","amount":-25}`, false},
	} {
		if d := def("Minotaur's Persistence", c.effects); d.statIllusion() != c.want || !d.hasIllusion() {
			t.Errorf("%s: gives stats %v, want %v (an illusion %v)", c.name, d.statIllusion(), c.want, d.hasIllusion())
		}
	}
	// no illusion at all: a buff of stats goes on under a power
	if d := SpellDefFrom("Talisman", "Self, Increase STR by 20, 10min", "", ""); d.statIllusion() {
		t.Error("a plain buff read as an illusion of stats")
	}
}

// A potion and a weapon's form of stats under a power: nothing drunk, nothing
// given; a potion of a look alone goes.
func TestAPotionOfStatsIsNotDrunkUnderAWerePower(t *testing.T) {
	c := illusionRig(t)
	c.p.Level = 60
	c.land(t, ratPower(), 0xFFFFFFFF, 0)
	def := func(more ...SpellEffect) SpellDef {
		return SpellDef{Target: TargetSelf, Duration: time.Minute, FormKind: FormSelf, FormModel: clayGolem,
			Effects: append([]SpellEffect{{Kind: EffectIllusion}}, more...)}
	}
	drink := PotionEffect{PatternID: 990001, ItemName: "Draft of the Golem", Name: "Golem", Def: def(SpellEffect{Kind: EffectStat, Stat: StatStr, Amount: 20})}
	if why, err := c.w.UsePotion(c.sess, drink, 0xFFFFFFFF, c.at(20*time.Second)); err != nil || !strings.Contains(why, "Feral Rat Power") {
		t.Errorf("a potion of stats: %q, %v; want it refused", why, err)
	}
	wp := &WeaponProc{Item: "Blade", Form: "Golem Form", Body: clayGolem, Chance: 100, Duration: time.Minute, FormStat: StatStr, FormStatBy: 20, pattern: 990002}
	c.w.mu.Lock()
	c.w.formProcLocked(c.sess, c.p, wp, c.at(25*time.Second))
	c.w.mu.Unlock()
	if namesOn(c.p) != "Feral Rat Power" {
		t.Errorf("after both: %q", namesOn(c.p))
	}
	drink = PotionEffect{PatternID: 990003, ItemName: "Draft of Guise", Name: "Guise", Def: def()}
	if why, err := c.w.UsePotion(c.sess, drink, 0xFFFFFFFF, c.at(40*time.Second)); err != nil || why != "" {
		t.Errorf("a potion of a look: %q, %v", why, err)
	}
	if namesOn(c.p) != "Feral Rat Power, Guise" {
		t.Errorf("after the look: %q", namesOn(c.p))
	}
}

// A friend's glamour of stats is refused at a player with a power, and a
// group's form passes that player by.
func TestAFriendsIllusionOfStatsUnderAWerePower(t *testing.T) {
	c := illusionRig(t)
	c.p.Level = 60
	c.land(t, ratPower(), 0xFFFFFFFF, 0)
	friend := &Player{ServerID: 77, Name: "Friend"}
	elf := illusionSpell(503, "Glamour: Elf", "Elf form, Increase DEX by 10, 10min", "")
	to := []EntityID{c.p.ServerID}
	if why := c.w.werePowerRefusalLocked(friend, &elf, to); !strings.Contains(why, c.p.Name) || strings.Contains(why, "Power") {
		t.Errorf("a friend's glamour of stats: %q", why)
	}
	look := troll()
	if why := c.w.werePowerRefusalLocked(friend, &look, to); why != "" {
		t.Errorf("a friend's look alone: %q", why)
	}
	c.w.mu.Lock()
	elf.Scope = 2
	c.w.landOnPlayerLocked(&castState{spell: elf, caster: c.p.ServerID, targets: to}, c.p, nil, c.p, c.at(20*time.Second))
	c.w.mu.Unlock()
	if namesOn(c.p) != "Feral Rat Power" {
		t.Errorf("a group's glamour of stats: %q", namesOn(c.p))
	}
}
