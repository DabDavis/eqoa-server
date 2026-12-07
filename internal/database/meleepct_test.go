package database

import "testing"

// A template's melee_pct reaches MaxTemplateMeleePct and no further: a raid
// boss rated at its tank by the armour roll (about 8,700% for 3,000 a swing on
// a tank of about 7,000 AC) is a template the check takes; 9 and one past the
// most are still refused.
func TestATemplateMeleePctReachesItsMost(t *testing.T) {
	if MaxTemplateMeleePct < 8700 {
		t.Fatalf("MaxTemplateMeleePct %d: a raid boss's 8,700%% would be refused", MaxTemplateMeleePct)
	}
	if len(SeedClassTemplates) == 0 {
		t.Fatal("no seed template to build on")
	}
	tm := SeedClassTemplates[0]
	for _, pct := range []int{10, 5000, 8700, MaxTemplateMeleePct} {
		tm.MeleePct = pct
		if err := CheckClassTemplate(tm); err != nil {
			t.Errorf("melee_pct %d refused: %v", pct, err)
		}
	}
	for _, pct := range []int{9, MaxTemplateMeleePct + 1} {
		tm.MeleePct = pct
		if err := CheckClassTemplate(tm); err == nil {
			t.Errorf("melee_pct %d taken, want refused", pct)
		}
	}
}
