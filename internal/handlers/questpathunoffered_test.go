package handlers

import (
	"fmt"
	"testing"
)

// Petition 7123: an option of a level 49 menu that no path is offered makes no
// path ability, so its spell is anyone's to scribe and blocks no path's. The
// controls: an offered option's still is one, and so is an unoffered one for
// the character who picked it while it was offered.
func TestAnUnofferedOptionMakesNoPathAbility(t *testing.T) {
	f := newPathRig(t, 49)
	const aura = 990011
	f.spell(aura, "Incinerating Aura", 49, "")
	if _, err := f.db.Exec(`UPDATE queststeps SET choices = json_set(choices, '$.options[#]', json(?)) WHERE questid = ? AND step = 1`,
		fmt.Sprintf(`{"answer":"Incinerating Aura","says":"It is yours.","spells":"%d"}`, aura), qEnc49); err != nil {
		t.Fatal(err)
	}
	f.qe.ReloadQuests()
	policy := f.qe.pathBookChoices(f.p, 49)
	if !policy.names["boundless mind"] || !policy.names["infinite mind"] {
		t.Fatalf("the offered options are not path abilities: %v", policy.names)
	}
	if policy.names["incinerating aura"] {
		t.Error("an option no path is offered made a path ability")
	}
	f.done(qEnc49, "1:2")
	if policy = f.qe.pathBookChoices(f.p, 49); !policy.names["incinerating aura"] || !policy.chosen["incinerating aura"] {
		t.Errorf("the character's own pick is not their path ability: %v, chosen %v", policy.names, policy.chosen)
	}
}
