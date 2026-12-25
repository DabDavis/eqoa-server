package handlers

import (
	"slices"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// A step whose errand opens a waysender's trip is marked at the waysender too
// while riding is far shorter than the road (Live petition 7034: Farmer
// Hops's seed, Naelarie's trip to Rivervale). Near the seller it is not, nor
// for a step of no errand of hers.
func TestTheMapMarksTheErrandsWaysender(t *testing.T) {
	f, _ := errandFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	at := map[string][2]float32{"Waysender Naelarie": {4414, 17192}, "Waysender Windfoot": {18836, 11229}}
	for _, n := range f.tw.w.NPCs {
		if p, ok := at[n.Name]; ok {
			n.SpawnX, n.SpawnZ, n.X, n.Z = p[0], p[1], p[0], p[1]
		}
	}
	f.tw.w.NPCs[7100] = &entity.NPC{ServerID: 7100, Name: "Bebbin Mossfoot", SpawnX: 17866, SpawnZ: 10863, X: 17866, Z: 10863}
	f.errandQuest(100705, "Bebbin Mossfoot")
	f.errandQuest(9100, "Bebbin Mossfoot")
	f.tw.p.X, f.tw.p.Z = 4772, 17138
	f.onStep(100705, 1)
	if got, want := f.takeMarksBy(), []string{"?Bebbin Mossfoot", "?Waysender Naelarie"}; !slices.Equal(got, want) {
		t.Errorf("from Qeynos the marks are %q, want %q", got, want)
	}
	f.tw.p.X, f.tw.p.Z = 17900, 10900
	if got, want := f.takeMarksBy(), []string{"?Bebbin Mossfoot"}; !slices.Equal(got, want) {
		t.Errorf("by the seller the marks are %q, want %q", got, want)
	}
	f.tw.p.X, f.tw.p.Z = 4772, 17138
	if _, err := f.qe.SetCharacterQuest(f.sid, 100705, QuestComplete, 0); err != nil {
		t.Fatal(err)
	}
	f.onStep(9100, 1)
	if got, want := f.takeMarksBy(), []string{"?Bebbin Mossfoot"}; !slices.Equal(got, want) {
		t.Errorf("another quest's step at the seller: marks %q, want %q", got, want)
	}
}
