package entity

import "testing"

// The barrow's cultists leave a werebeast in its first form be (Live petition
// 6120): the white face and no attack on sight in a line's own form; the red face
// with no form on, in a Feral mastery's form, and from any other creature; and one
// it fights shows the red face whatever its form.
func TestBarrowCultistsAreNeutralToAFirstWereForm(t *testing.T) {
	f := newAggroFix(t, 43)
	f.w.SetAggroRules(map[string]AggroRule{"barrow cultist": {Aggressive: true}, "barrow ghoul": {Aggressive: true}})
	cult := &NPC{ServerID: 91001, Name: "barrow cultist", Level: 43, HP: 100, MaxHP: 100}
	ghoul := &NPC{ServerID: 91002, Name: "barrow ghoul", Level: 44, HP: 100, MaxHP: 100}
	f.w.NPCs[cult.ServerID], f.w.NPCs[ghoul.ServerID] = cult, ghoul
	for _, c := range []struct {
		form string
		red  bool
	}{{"", true}, {"Wolfwere", false}, {"Ratwere", false}, {"Lionesswere", false}, {"Feral Wolf Form", true}, {"Dire Wolf Form", true}, {"Spirit of the Wolf", true}} {
		f.p.Effects = nil
		if c.form != "" {
			f.p.Effects = []*ActiveEffect{{Name: c.form, Form: 1}}
		}
		if got := f.w.TargetFace(f.p, cult) == FaceHostile; got != c.red {
			t.Errorf("in %q the cultist's face is red %v, want %v", c.form, got, c.red)
		}
		if f.w.TargetFace(f.p, ghoul) != FaceHostile {
			t.Errorf("in %q the ghoul's face is not red", c.form)
		}
	}
	f.p.Effects = []*ActiveEffect{{Name: "Wolfwere", Form: 1}}
	cult.CurrentEnemy = f.p.ServerID
	if f.w.TargetFace(f.p, cult) != FaceHostile {
		t.Error("one it fights shows no red face")
	}
}
