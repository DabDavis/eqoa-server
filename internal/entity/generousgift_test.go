package entity

import (
	"strings"
	"testing"
)

// generousGiftJSON is Ahrianna's Generous Gift (701097) as the owner set it on 2026-12-05: power for its target, 500
// + 20% CHA (SOE's Class Balancing notes, 2006-03-07: "Generous Gift (60 path ability) now has a 20% Charisma
// Modifier"), and a small burst for the target's group, 100 + 5% CHA (TeamJosh's level 60 list: "transfers power
// from caster to target, also provides target's group with small power insta as well").
const generousGiftJSON = `{"v":1,"scope":"target_aoe","target_type":"Friendly","harmful":false,"stack":0,"level":60,"min_level":36,"radius":30,"req_equipment":"Any","sheet_type":"Statistic Change","arch_type":"Power Stack","effects":[` +
	`{"id":"02EA","type":"Statistic Change","kind":"power","amount":500,"scale":"cha","scale_pct":20,"scope":"target"},` +
	`{"id":"02EA","type":"Statistic Change","kind":"power","amount":100,"scale":"cha","scale_pct":5,"scope":"target_group"}]}`

// A "target_group" part makes a target-based helping area its target's group alone: the target takes both parts,
// its group's others in the radius the group's part, a friend in the radius outside the group and a member out of
// it nothing. The same spell without it (plain "target_aoe") still reaches every friend in the area (the control).
func TestGenerousGiftTargetAndItsGroup(t *testing.T) {
	sp := wbSpell(701097, 60, 1, "Ahrianna's Generous Gift", generousGiftJSON)
	a := sp.Def.Area
	if a == nil || a.Centre != AreaOnTarget || !a.GroupOfTarget || len(a.Effects) != 1 || a.Effects[0].Amount != 100 {
		t.Fatalf("its area: %+v", a)
	}
	if len(sp.Def.Effects) != 2 || sp.Def.Harmful || len(sp.Def.Unsupported) != 0 {
		t.Fatalf("its effects: %+v (unsupported %v)", sp.Def.Effects, sp.Def.Unsupported)
	}

	r := newAreaRig(t)
	r.p.Class, r.p.Power = 12, 5000
	friend := r.player(1002, "Friend", 1010, 1000)
	member := r.player(1003, "Member", 1030, 1000)     // 20 from the friend
	stranger := r.player(1004, "Stranger", 1015, 1000) // 5 from the friend, in no group
	far := r.player(1005, "Far", 1050, 1000)           // 40 from the friend
	r.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{r.p.ServerID, friend.ServerID, member.ServerID, far.ServerID}}}
	r.p.GroupID, friend.GroupID, member.GroupID, far.GroupID = 7, 7, 7, 7
	r.cast(t, sp, friend.ServerID)

	// CHA 100: the target's 500 + 20, the group's 100 + 5
	if friend.Power != 100+520+105 {
		t.Errorf("the target's power: %d, want %d", friend.Power, 100+520+105)
	}
	if member.Power != 100+105 {
		t.Errorf("a member by the target: %d, want %d", member.Power, 100+105)
	}
	if r.p.Power != 5000-sp.PowerCost+105 {
		t.Errorf("the caster, of the group and by the target: %d, want %d", r.p.Power, 5000-sp.PowerCost+105)
	}
	if stranger.Power != 100 {
		t.Errorf("a friend by the target outside its group: %d, want 100", stranger.Power)
	}
	if far.Power != 100 {
		t.Errorf("a member 40 off the target: %d, want 100", far.Power)
	}

	// the control: a plain target-based area reaches the stranger too
	plain := strings.Replace(generousGiftJSON, `"scope":"target_group"`, `"scope":"target_aoe"`, 1)
	cp := wbSpell(701098, 60, 1, "Test Plain Gift", plain)
	if cp.Def.Area == nil || cp.Def.Area.GroupOfTarget {
		t.Fatalf("the control's area: %+v", cp.Def.Area)
	}
	r.t0 = r.t0.Add(60e9)
	r.cast(t, cp, friend.ServerID)
	if stranger.Power != 100+105 {
		t.Errorf("the control's stranger: %d, want %d (the area's part)", stranger.Power, 100+105)
	}
}

// A target in no group: it alone takes the spell, its own part and the group's.
func TestGenerousGiftTargetInNoGroup(t *testing.T) {
	sp := wbSpell(701097, 60, 1, "Ahrianna's Generous Gift", generousGiftJSON)
	r := newAreaRig(t)
	r.p.Class = 12
	friend := r.player(1002, "Friend", 1010, 1000)
	other := r.player(1003, "Other", 1015, 1000)
	r.cast(t, sp, friend.ServerID)
	if friend.Power != 100+520+105 || other.Power != 100 {
		t.Errorf("the target %d (want %d), a friend beside it %d (want 100)", friend.Power, 100+520+105, other.Power)
	}
}

// "target_group" in a harmful spell is not acted on: logged, its area every foe in it as before.
func TestTargetGroupInAHarmfulSpellIsUnsupported(t *testing.T) {
	js := `{"v":1,"scope":"target_aoe","target_type":"Enemy","harmful":true,"radius":20,"effects":[` +
		`{"id":"0001","kind":"hp","amount":-100,"scope":"target"},{"id":"0001","kind":"hp","amount":-50,"scope":"target_group"}]}`
	d := SpellDefFrom("Test Splash", "", "", js)
	if d.Area == nil || d.Area.GroupOfTarget || len(d.Unsupported) == 0 {
		t.Errorf("its area %+v, unsupported %v", d.Area, d.Unsupported)
	}
}
