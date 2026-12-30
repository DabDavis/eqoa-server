package entity

import (
	"encoding/binary"
	"math"
	"net"
	"slices"
	"testing"
	"time"
)

// Illusions (F3 20261025-173245, a GM's). The bodies are charactermodel's
// rows (race, sex, model, as the wire carries a model id) and this server's
// own Clay Golems'.

const (
	gnomeMale   uint32 = 2845600533
	trollMale   uint32 = 1282385202
	trollFemale uint32 = 1306732289
	elfMale     uint32 = 3637866488
	elfFemale   uint32 = 3783858679
	clayGolem   uint32 = 3966371332
)

func raceBodies() map[[2]int]uint32 {
	return map[[2]int]uint32{
		{3, 0}: gnomeMale, {5, 0}: trollMale, {5, 1}: trollFemale, {1, 0}: elfMale, {1, 1}: elfFemale,
	}
}

// illusionRig is newCaster's druid made a gnome enchanter with pink hair of
// style 3, among the races' bodies and three Clay Golems.
func illusionRig(t *testing.T) *caster {
	t.Helper()
	c := newCaster(t)
	c.p.Class, c.p.Race, c.p.Sex, c.p.ModelID, c.p.Size = 12, 3, 0, int64(gnomeMale), 1
	c.p.HairColor, c.p.HairLength, c.p.HairStyle, c.p.FaceOption = 9, 2, 3, 1
	c.w.SetRaceModels(raceBodies())
	for i := 0; i < 3; i++ {
		c.w.NPCs[EntityID(5000+i)] = &NPC{ServerID: EntityID(5000 + i), Name: "Clay Golem", Level: 40, ModelID: int64(clayGolem), Size: 1.25}
	}
	return c
}

func illusionSpell(id int, name, line, desc string) CastSpell {
	return CastSpell{SpellID: id, DisplayIndex: 5, Scope: 1, Name: name, Icon: 0x12345678,
		CastTime: 5 * time.Second, Recast: time.Second, PowerCost: 120, Range: 30, Def: ParseSpellNamed(name, line, desc)}
}

func troll() CastSpell {
	return illusionSpell(565, "Illusion: Troll", "Self, Troll form, Faction Change, 10min", "Illusion only")
}

// channelBody is the model and scale a player's entity channel shows.
func channelBody(p *Player) (uint32, float32) {
	b := SerializePlayerUpdate(1, p)
	return binary.LittleEndian.Uint32(b[28:32]), math.Float32frombits(binary.LittleEndian.Uint32(b[36:40]))
}

// land casts spell at target and lands it.
func (c *caster) land(t *testing.T, spell CastSpell, target uint32, at time.Duration) {
	t.Helper()
	if !c.w.StartCast(c.sess, spell, target, c.at(at)) {
		t.Fatalf("%q did not begin: %x", spell.Name, c.sent())
	}
	c.tick(at + spell.CastTime + castLand)
	c.sent()
}

// What each name says: Illusion and the forms are the caster's, Glamour the
// caster's or a group member's, Remove Illusion and True Form end one; the
// lines' "X form" clauses are no longer unread, "Faction Change" still is.
// The controls: the same lines read without their names give no illusion,
// and a beast's power "without changing your form" is none.
func TestIllusionsAreReadOffTheirNames(t *testing.T) {
	for _, c := range []struct {
		name, line, desc string
		kind             FormKind
		form             string
		dur              time.Duration
	}{
		{"Illusion: Troll", "Self, Troll form, Faction Change, 10min", "Illusion only", FormSelf, "troll", 10 * time.Minute},
		{"Illusion: Dark Elf", "Self, Delf form, Faction Change, 10min", "Illusion only", FormSelf, "dark elf", 10 * time.Minute},
		{"Illusion: Clay Golem", "Self, Golem Form, 10min", "Illusion only", FormSelf, "clay golem", 10 * time.Minute},
		{"Glamour: Elf", "Elf form, Faction Change, Increase DEX by 10, DR by 10, 10min", "CM: Illusion and faction change.", FormGroup, "elf", 10 * time.Minute},
		{"Illusion: Rat", "", "", FormSelf, "rat", illusionDuration},
		{"Mouse Form", "", "Assume the form of a mouse.", FormSelf, "mouse", wereFormLasts}, // a were form: until dropped
		{"Feral Lion Form", "", "CM: Illusion", FormSelf, "feral lion", wereFormLasts},
		{"Feral Lion Form", "", "This spell grants the power of the beast without changing your form.", FormNone, "", 0},
		{"Remove Illusion", "", "This ability removes the current illusion on you.", FormEnd, "", 0},
		{"True Form", "Reverts caster to natural form", "Returns Caster to Natural Self.", FormEnd, "", 0},
	} {
		d := ParseSpellNamed(c.name, c.line, c.desc)
		if d.FormKind != c.kind || d.Form != c.form || d.Duration != c.dur || d.Harmful {
			t.Errorf("%q: kind %d form %q for %v harmful %v, want %d %q for %v", c.name, d.FormKind, d.Form, d.Duration, d.Harmful, c.kind, c.form, c.dur)
		}
		if c.kind == FormNone {
			continue
		}
		for _, u := range d.Unread {
			if u != "faction change" {
				t.Errorf("%q: %q still unread", c.name, u)
			}
		}
		if bare := ParseSpell(c.line, c.desc); bare.FormKind != FormNone || slices.ContainsFunc(bare.Effects, func(e SpellEffect) bool {
			return e.Kind == EffectIllusion || e.Kind == EffectEndIllusion
		}) {
			t.Errorf("the control: %q's line read alone gives an illusion", c.name)
		}
	}
	glamour := ParseSpellNamed("Glamour: Elf", "Elf form, Faction Change, Increase DEX by 10, DR by 10, 10min", "")
	var m StatMods
	for _, e := range glamour.Effects {
		if e.Kind == EffectStat {
			m.add(e.Stat, e.Amount)
		}
	}
	if m.Dex != 10 || m.DR != 10 {
		t.Errorf("Glamour: Elf's stats %+v, want DEX and DR +10", m)
	}
}

// Illusion: Troll with a creature targeted lands on its caster, as a troll's
// body of the caster's sex, the gnome's own hair and face numbers on it, at
// the caster's own scale; Remove Illusion gives the gnome back, and so does
// the end of its ten minutes. The control: the record's scope (a target
// spell) refuses it at a creature, as before ("Target is not friendly.").
func TestIllusionShowsTheCasterAsTheRace(t *testing.T) {
	c := illusionRig(t)
	before := SerializePlayerUpdate(1, c.p)
	c.land(t, troll(), c.npcO, 0)
	if m, s := channelBody(c.p); m != trollMale || s != 1 {
		t.Fatalf("the troll's body: model %d scale %v, want %d at 1", m, s, trollMale)
	}
	after := SerializePlayerUpdate(1, c.p)
	if !slices.Equal(before[105:109], after[105:109]) || before[144] != after[144] || before[110] != after[110] {
		t.Errorf("hair/face %v -> %v, race %d -> %d, sex %d -> %d: the gnome's own must stay", before[105:109], after[105:109], before[144], after[144], before[110], after[110])
	}
	if c.npc.Effects != nil {
		t.Error("the illusion landed on the creature")
	}
	if len(c.p.Buffs) != 1 || c.p.Buffs[0].Name != "Illusion: Troll" {
		t.Errorf("the effects channel: %+v", c.p.Buffs)
	}

	end := illusionSpell(1793, "Remove Illusion", "", "This ability removes the current illusion on you.")
	end.Scope = 0
	c.land(t, end, 0xFFFFFFFF, 20*time.Second)
	if m, _ := channelBody(c.p); m != gnomeMale || len(c.p.Buffs) != 0 {
		t.Fatalf("after Remove Illusion: model %d, buffs %+v; want the gnome's %d and none", m, c.p.Buffs, gnomeMale)
	}

	c.land(t, troll(), 0xFFFFFFFF, 40*time.Second)
	c.tick(40*time.Second + 5*time.Second + castLand + 10*time.Minute)
	if m, _ := channelBody(c.p); m != gnomeMale {
		t.Fatalf("after its ten minutes: model %d, want the gnome's", m)
	}

	ctl := illusionRig(t)
	plain := troll()
	plain.Def = ParseSpell("Self, Troll form, Faction Change, 10min", "Illusion only")
	if ctl.w.StartCast(ctl.sess, plain, ctl.npcO, ctl.at(0)) {
		t.Fatal("the control: read without its name, the illusion went at the creature")
	}
}

// A new illusion takes the old one's place, a creature's body comes at the
// creature's own size, and both are kept over a logout (buffsave.go).
func TestIllusionsReplaceEachOtherAndAreKept(t *testing.T) {
	c := illusionRig(t)
	c.land(t, troll(), 0xFFFFFFFF, 0)
	golem := illusionSpell(575, "Illusion: Clay Golem", "Self, Golem Form, 10min", "Illusion only")
	c.land(t, golem, 0xFFFFFFFF, 20*time.Second)
	if m, s := channelBody(c.p); m != clayGolem || s != 1.25 {
		t.Fatalf("the golem: model %d scale %v, want %d at its 1.25", m, s, clayGolem)
	}
	n := 0
	for _, e := range c.p.Effects {
		if e.Form != 0 {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d illusions on, want the newest only", n)
	}

	rows := savedEffects(c.p, c.at(30*time.Second))
	d := illusionRig(t)
	if d.w.RestoreEffects(d.sess, rows, d.at(0)) != 1 {
		t.Fatalf("restored: %+v", d.p.Effects)
	}
	if m, s := channelBody(d.p); m != clayGolem || s != 1.25 {
		t.Fatalf("after a logout: model %d scale %v, want the golem's", m, s)
	}
}

// Glamour lands on a member of the caster's group, as that member's own
// sex's body with the line's stats; at no one it is the caster's own; at
// anyone outside the group it is refused in red.
func TestGlamourIsTheCastersOrTheGroups(t *testing.T) {
	c := illusionRig(t)
	sess2 := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 12), Port: 7000}, 2, 2, 2, 3, true)
	friend := &Player{ServerID: 1002, Name: "Friend", Race: 0, Sex: 1, ModelID: 223572789, Size: 1, HP: 100, MaxHP: 100, X: 104, Y: 10, Z: 100}
	c.w.Players[friend.ServerID] = friend
	sess2.SetECSEntity(friend)
	sess2.SetCharacterInWorld(true)
	sess2.SetPlayerObjectID(0x22220001)
	vs := GetOrCreateVisibility(c.sess)
	vs.ChannelEntity[1] = friend.ServerID
	vs.ChannelObjectID[1] = 0x01312E99
	elf := illusionSpell(503, "Glamour: Elf", "Elf form, Faction Change, Increase DEX by 10, DR by 10, 10min", "CM: Illusion and faction change.")

	// outside the group: refused
	if c.w.StartCast(c.sess, elf, 0x01312E99, c.at(0)) {
		t.Fatal("a glamour at someone outside the group began")
	}
	if msgs := c.sent(); len(msgs) != 1 || chatText(msgs[0]) != castNotInGroup {
		t.Fatalf("the refusal: %x", msgs)
	}

	c.p.GroupID, friend.GroupID = 7, 7
	c.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{c.p.ServerID, friend.ServerID}}}
	c.land(t, elf, 0x01312E99, 10*time.Second)
	if m, _ := channelBody(friend); m != elfFemale || friend.Mods.Dex != 10 {
		t.Fatalf("the friend: model %d, DEX +%d; want the elf woman's %d and +10", m, friend.Mods.Dex, elfFemale)
	}
	if m, _ := channelBody(c.p); m != gnomeMale {
		t.Errorf("the caster became model %d", m)
	}
	c.land(t, elf, 0xFFFFFFFF, 30*time.Second)
	if m, _ := channelBody(c.p); m != elfMale {
		t.Errorf("at no one: the caster is model %d, want the elf man's", m)
	}

	selfOnly := illusionSpell(504, "Glamour: Troll", "Self, Troll form, 10min", "CM: Illusion")
	selfOnly.Scope = 0
	c.land(t, selfOnly, 0x01312E99, 50*time.Second)
	if m, _ := channelBody(c.p); m != trollMale {
		t.Errorf("self-only form with a friend selected: caster model %d, want %d", m, trollMale)
	}
	if m, _ := channelBody(friend); m != elfFemale {
		t.Errorf("self-only form changed the friend's model to %d, want %d", m, elfFemale)
	}
}

// True Form takes a buff's body and leaves its stats (petition 2106: Leopard's
// Elegance, DEX, WIS and CHA in a leopard's look): the bearer its own body
// again, the stats on to their time, and kept so over a logout. An illusion
// with nothing but its body goes whole, as before.
func TestTrueFormKeepsAFormsBuff(t *testing.T) {
	c := illusionRig(t)
	elegance := illusionSpell(900490, "Illusion: Troll", "Self, Troll form, Increase DEX by 40, 30min", "A buff that increases your DEX. Changes your appearance.")
	c.land(t, elegance, 0xFFFFFFFF, 0)
	if m, _ := channelBody(c.p); m != trollMale {
		t.Fatalf("the buff's body: model %d, want the troll's", m)
	}
	var buff *ActiveEffect
	for _, e := range c.p.Effects {
		if e.SpellID == 900490 {
			buff = e
		}
	}
	if buff == nil || buff.Mods.Dex <= 0 {
		t.Fatalf("no DEX buff on: %+v", c.p.Effects)
	}
	trueForm := illusionSpell(454, "True Form", "", "Returns Caster to Natural Self.")
	c.land(t, trueForm, 0xFFFFFFFF, 20*time.Second)
	if m, _ := channelBody(c.p); m != gnomeMale {
		t.Fatalf("after True Form: model %d, want the gnome's own %d", m, gnomeMale)
	}
	kept := false
	for _, e := range c.p.Effects {
		if e.SpellID == 900490 && e.Mods.Dex > 0 && e.Form == 0 {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("the DEX buff went with its body: %+v", c.p.Effects)
	}
	rows := savedEffects(c.p, c.at(30*time.Second))
	d := illusionRig(t)
	d.w.RestoreEffects(d.sess, rows, d.at(0))
	if m, _ := channelBody(d.p); m != gnomeMale {
		t.Fatalf("after a logout: model %d, want the gnome's own", m)
	}

	e := illusionRig(t)
	e.land(t, troll(), 0xFFFFFFFF, 0)
	e.land(t, trueForm, 0xFFFFFFFF, 20*time.Second)
	for _, x := range e.p.Effects {
		if x.SpellID == 565 {
			t.Fatalf("a bare illusion stayed after True Form: %+v", x)
		}
	}
}

// A form that holds its bearer (the druid's Spirit Form: a body, stats and a
// root) goes whole with True Form or Remove Illusion, the hold with it: kept
// as a buff without its body, it stayed rooted, and the next illusion, seeing
// no body on it, never took it off (Heirloom petition 5013).
func TestTrueFormEndsAFormThatHolds(t *testing.T) {
	c := illusionRig(t)
	// the record as eqoaclassic has it, with a troll's body for the rig's
	spirit := illusionSpell(900418, "Spirit Form", "", "")
	def, err := ParseSpellJSON("Spirit Form", "CM: A buff that increases your STA, armor and power regeneration. Changes your appearance.",
		`{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":1800,"stack":2,"level":51,"min_level":1,"req_equipment":"Any","sheet_type":"Alter Appearance","arch_type":"Illusion","effects":[{"id":"01E4","type":"Alter Appearance","kind":"illusion","sprite":"0x32A56F4C"},{"id":"01E5","type":"Statistic Change","kind":"stat","stat":"sta","amount":100},{"id":"01E5","type":"Statistic Change","kind":"stat","stat":"ac","amount":2500},{"id":"01E5","type":"Statistic Change","kind":"stat","stat":"pot","amount":500},{"id":"01E6","type":"Statistic Absolute","kind":"speed","amount":-50,"absolute":true,"dispel_on_contact":true}]}`)
	if err != nil {
		t.Fatal(err)
	}
	spirit.Def = def
	c.land(t, spirit, 0xFFFFFFFF, 0)
	if m, _ := channelBody(c.p); m != trollMale {
		t.Fatalf("the form's body: model %d, want the troll's", m)
	}
	if s := c.p.SpeedNow(); s != 0 {
		t.Fatalf("Spirit Form does not hold: speed %g", s)
	}
	trueForm := illusionSpell(454, "True Form", "", "Returns Caster to Natural Self.")
	c.land(t, trueForm, 0xFFFFFFFF, 20*time.Second)
	for _, e := range c.p.Effects {
		if e.SpellID == 900418 {
			t.Fatalf("Spirit Form stayed after True Form: %+v", e)
		}
	}
	if s := c.p.SpeedNow(); s <= 0 {
		t.Fatalf("still held after True Form: speed %g", s)
	}
	if m, _ := channelBody(c.p); m != gnomeMale {
		t.Fatalf("after True Form: model %d, want the gnome's own", m)
	}
}

// An "Illusion: <race>" of target scope lands on the chosen member of
// the caster's group, in that player's own sex's body; at a player outside it
// (the caster in no group, or in another) it is refused in red; at no one or
// at a creature it is the caster's own; one of self scope stays the caster's
// (the owner, 2026-11-18, Live petition 5253: "Make them targetable";
// 2026-12-30: "can only be cast on group members").
func TestIllusionLandsOnTheChosenPlayer(t *testing.T) {
	c := illusionRig(t)
	sess2 := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 12), Port: 7000}, 2, 2, 2, 3, true)
	friend := &Player{ServerID: 1002, Name: "Friend", Race: 0, Sex: 1, ModelID: 223572789, Size: 1, HP: 100, MaxHP: 100, X: 104, Y: 10, Z: 100}
	c.w.Players[friend.ServerID] = friend
	sess2.SetECSEntity(friend)
	sess2.SetCharacterInWorld(true)
	sess2.SetPlayerObjectID(0x22220001)
	vs := GetOrCreateVisibility(c.sess)
	vs.ChannelEntity[1] = friend.ServerID
	vs.ChannelObjectID[1] = 0x01312E99

	// a player outside the caster's group: refused, nothing changes
	outside := func(what string, caster, target uint32) {
		t.Helper()
		c.p.GroupID, friend.GroupID = caster, target
		c.sent()
		if c.w.StartCast(c.sess, troll(), 0x01312E99, c.at(0)) {
			t.Fatalf("%s: an illusion at someone outside the group began", what)
		}
		if msgs := c.sent(); len(msgs) != 1 || chatText(msgs[0]) != castNotInGroup {
			t.Fatalf("%s: the refusal: %x", what, msgs)
		}
		if m, _ := channelBody(friend); m != 223572789 || len(friend.Buffs) != 0 {
			t.Fatalf("%s: the friend: model %d, effects %+v", what, m, friend.Buffs)
		}
	}
	outside("neither in a group", 0, 0)
	outside("the caster in none", 0, 7)
	outside("the friend in another", 7, 8)

	// a member of it: the friend becomes the troll woman
	c.p.GroupID, friend.GroupID = 7, 7
	c.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{c.p.ServerID, friend.ServerID}}}
	c.land(t, troll(), 0x01312E99, 0)
	if m, _ := channelBody(friend); m != trollFemale {
		t.Fatalf("the friend: model %d, want the troll woman's %d", m, trollFemale)
	}
	if m, _ := channelBody(c.p); m != gnomeMale {
		t.Errorf("the caster became model %d", m)
	}
	if len(friend.Buffs) != 1 || friend.Buffs[0].Name != "Illusion: Troll" {
		t.Errorf("the friend's effects: %+v", friend.Buffs)
	}

	// at no one: the caster's own
	c.land(t, troll(), 0xFFFFFFFF, 20*time.Second)
	if m, _ := channelBody(c.p); m != trollMale {
		t.Errorf("at no one: the caster is model %d, want the troll man's", m)
	}

	// at a creature: the caster's own, nothing on the creature
	d := illusionRig(t)
	d.land(t, troll(), d.npcO, 0)
	if m, _ := channelBody(d.p); m != trollMale || d.npc.Effects != nil {
		t.Errorf("at a creature: caster model %d, creature effects %+v", m, d.npc.Effects)
	}

	// out of reach: refused, nothing changes
	friend.X = 100 + 500
	elfIll := illusionSpell(700035, "Illusion: Elf", "Elf form, Faction Change, 10min", "")
	if c.w.StartCast(c.sess, elfIll, 0x01312E99, c.at(40*time.Second)) {
		t.Fatal("an illusion at a player out of reach began")
	}
	if msgs := c.sent(); len(msgs) == 0 || chatText(msgs[0]) == castNotInGroup {
		t.Errorf("out of reach: %x", msgs)
	}
	friend.X = 104

	// self scope: the caster's, whoever is chosen
	self := troll()
	self.Scope = 0
	e := illusionRig(t)
	sess3 := e.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 13), Port: 7000}, 3, 3, 3, 4, true)
	f2 := &Player{ServerID: 1003, Name: "Other", Race: 0, Sex: 1, ModelID: 223572789, Size: 1, HP: 100, MaxHP: 100, X: 104, Y: 10, Z: 100}
	e.w.Players[f2.ServerID] = f2
	sess3.SetECSEntity(f2)
	sess3.SetCharacterInWorld(true)
	sess3.SetPlayerObjectID(0x22220002)
	ev := GetOrCreateVisibility(e.sess)
	ev.ChannelEntity[1] = f2.ServerID
	ev.ChannelObjectID[1] = 0x01312E9A
	e.land(t, self, 0x01312E9A, 0)
	if m, _ := channelBody(f2); m == trollFemale {
		t.Error("a self-scope illusion landed on the chosen player")
	}
	if m, _ := channelBody(e.p); m != trollMale {
		t.Errorf("self scope: the caster is model %d, want the troll man's", m)
	}

}

// A form that is a group's lands on the whole group with everything else its
// spell gives, whoever is targeted (the live game's lists: "Group Wolf Form -
// Group, Wolf Form, Increase STR by 29, AGI by 29, SoW"; Live petition 7808:
// "why doesn't group wolf form change the whole group?"). It went as a
// glamour does, to its caster or the one member it had targeted. The
// controls: a member out of its range and someone near who is not of the
// group keep their own bodies.
func TestGroupFormLandsOnTheWholeGroup(t *testing.T) {
	c := illusionRig(t)
	add := func(id uint32, name string, x float32, group uint32) *Player {
		s := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, byte(id)), Port: 7000}, id, id, uint16(id), 3, true)
		p := &Player{ServerID: EntityID(1000 + id), Name: name, Race: 0, Sex: 1, ModelID: 223572789, Size: 1, Level: 46, HP: 100, MaxHP: 100, Speed: c.p.Speed, X: x, Y: c.p.Y, Z: c.p.Z, GroupID: group}
		c.w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		s.SetPlayerObjectID(0x22220000 + id)
		return p
	}
	near, far, stranger := add(11, "Near", c.p.X+4, 7), add(12, "Far", c.p.X+60, 7), add(13, "Stranger", c.p.X+4, 0)
	c.p.GroupID = 7
	c.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{c.p.ServerID, near.ServerID, far.ServerID}}}
	vs := GetOrCreateVisibility(c.sess)
	vs.ChannelEntity[1], vs.ChannelObjectID[1] = near.ServerID, 0x01312E99

	const wolf = 0x30f8e15a
	js := `{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":1800,"stack":3,"level":46,"min_level":1,"radius":30,"effects":[` +
		`{"id":"01CC","type":"Statistic Absolute","kind":"speed","amount":130,"absolute":true,"dispel_on_cast":true,"dispel_on_contact":true},` +
		`{"id":"01CD","type":"Alter Appearance","kind":"illusion","sprite":"0x5AE1F830"},` +
		`{"id":"01CE","type":"Statistic Change","kind":"stat","stat":"str","amount":29},{"id":"01CE","type":"Statistic Change","kind":"stat","stat":"agi","amount":29}]}`
	pack := wbSpell(700538, 46, 2, "Group Wolf Form", js)
	plain := near.SpeedNow()
	for i, target := range []uint32{0xFFFFFFFF, 0x01312E99} { // no one targeted, then one of the group
		at := time.Duration(i) * time.Minute
		for _, p := range []*Player{c.p, near} {
			c.w.endIllusionsLocked(p, 0)
		}
		c.land(t, pack, target, at)
		for _, p := range []*Player{c.p, near} {
			if m, _ := channelBody(p); m != wolf {
				t.Errorf("target %#x: %s is model %#x, want the wolf's %#x", target, p.Name, m, wolf)
			}
			if p.Mods.Str != 29 || p.Mods.Agi != 29 || p.SpeedNow() <= plain {
				t.Errorf("target %#x: %s has STR +%d AGI +%d and runs at %v; want 29, 29 and faster than %v", target, p.Name, p.Mods.Str, p.Mods.Agi, p.SpeedNow(), plain)
			}
		}
		for _, p := range []*Player{far, stranger} {
			if m, _ := channelBody(p); m != uint32(p.ModelID) || len(p.Effects) != 0 {
				t.Errorf("target %#x: %s is model %#x with %d effects, want its own body and none", target, p.Name, m, len(p.Effects))
			}
		}
	}
}

// An illusion or a glamour whose target is no longer of the caster's group as
// it lands gives it nothing and tells the caster why: a member invited, cast
// at and gone before the five seconds are up kept the form. The control: one
// still a member as it lands has it.
func TestFormNeedsItsTargetInTheGroupAsItLands(t *testing.T) {
	elf := illusionSpell(503, "Glamour: Elf", "Elf form, Faction Change, Increase DEX by 10, 10min", "CM: Illusion and faction change.")
	for _, spell := range []CastSpell{troll(), elf} {
		for _, leaves := range []bool{false, true} {
			c := illusionRig(t)
			friend := &Player{ServerID: 1002, Name: "Friend", Race: 0, Sex: 1, ModelID: 223572789, Size: 1, HP: 100, MaxHP: 100, X: 104, Y: 10, Z: 100}
			c.w.Players[friend.ServerID] = friend
			vs := GetOrCreateVisibility(c.sess)
			vs.ChannelEntity[1] = friend.ServerID
			vs.ChannelObjectID[1] = 0x01312E99
			c.p.GroupID, friend.GroupID = 7, 7
			c.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{c.p.ServerID, friend.ServerID}}}
			if !c.w.StartCast(c.sess, spell, 0x01312E99, c.at(0)) {
				t.Fatalf("%s did not begin", spell.Name)
			}
			if leaves {
				friend.GroupID = 0
			}
			c.sent()
			c.tick(spell.CastTime + castLand)
			told := false
			for _, m := range redLines(c.sess) {
				told = told || m == castNotInGroup
			}
			m, _ := channelBody(friend)
			if changed := m != 223572789 || len(friend.Buffs) != 0; changed == leaves || told != leaves {
				t.Errorf("%s, leaves %v: model %d, effects %+v, refusal told %v", spell.Name, leaves, m, friend.Buffs, told)
			}
			if m, _ := channelBody(c.p); m != gnomeMale {
				t.Errorf("%s, leaves %v: the caster became model %d", spell.Name, leaves, m)
			}
		}
	}
}
