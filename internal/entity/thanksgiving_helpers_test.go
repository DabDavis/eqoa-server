package entity

import (
	"slices"
	"sort"
	"testing"
	"time"
)

// The King's kill names everyone who helped beside the group it goes to (thanksgiving.go's
// turkeyHelpersLocked), and nothing else of the kill changes. One life of the fight:
//   - Ann alone makes the most damage: the kill is hers, and no helper's;
//   - Bob alone hits him, dies and is released to another world: a helper;
//   - Cal alone heals Bob in the fight: a helper;
//   - Dee is on his hate list and heals herself: nothing;
//   - Eve hits him; of her group, Fay beside him and Hal, who died in the fight and was
//     released to another world, are helpers, and Gus, alive and out of reach, is not;
//   - Ivy stands by: nothing.
//
// The controls: the same fight with another creature names no one and tallies no healer, as does
// a King that is no event's copy; a fight given up starts over.
func TestTheKingsHelpers(t *testing.T) {
	type outcome struct {
		players, helpers []string
		healerTallied    bool
	}
	fight := func(t *testing.T, name string, row EntityID, copied, reset bool) outcome {
		t.Helper()
		r := newRaidRig(t, 9, 60)
		ann, bob, cal, dee, eve, fay, gus, hal := r.p[0], r.p[1], r.p[2], r.p[3], r.p[4], r.p[5], r.p[6], r.p[7]
		for _, i := range []int{5, 6, 7} {
			r.join(4, i)
		}
		var k KillCredit
		r.w.OnKill(func(c KillCredit) { k = c })
		id := EntityID(9800)
		if !copied {
			id = row
		}
		king := &NPC{ServerID: id, Name: name, Level: 64, HP: 2000000, MaxHP: 2000000, X: 1000, Y: 10, Z: 1000, Size: 1,
			Temporary: copied, CopyOf: row}
		now := time.Now()
		w := r.w
		w.mu.Lock()
		defer w.mu.Unlock()
		w.putNPCLocked(king)
		w.SpatialIndex.Insert(king.ServerID, king.X, king.Z)
		gus.X = king.X + KillShareRange + 50
		for _, p := range []*Player{ann, bob, dee, eve, hal} {
			w.addThreatLocked(king, p.ServerID, 10)
		}
		w.tallyDamageLocked(king, ann, 900)
		w.tallyDamageLocked(king, bob, 5)
		w.tallyDamageLocked(king, eve, 40)
		w.healHateLocked(cal.ServerID, bob.ServerID, 100)
		w.healHateLocked(dee.ServerID, dee.ServerID, 100)
		if king.Threats[cal.ServerID] == 0 || king.Threats[dee.ServerID] < 110 {
			t.Fatalf("the heals made no hate: %v", king.Threats)
		}
		_, healer := king.damageBy[cal.ServerID]
		release := func(i int) {
			w.playerDiedLocked(r.sess[i], r.p[i], now)
			p := r.p[i]
			p.DiedAt, p.HP = time.Time{}, p.MaxHP
			p.World, p.X, p.Z = 1, 24000, 9000
		}
		release(1)
		release(7)
		if reset {
			w.giveUpLocked(king)
			w.tallyDamageLocked(king, ann, 900)
		}
		king.HP = 0
		w.killNPC(king)
		cs, cp := w.killCreditLocked(king, r.sess[0], ann)
		w.creditKillLocked(cs, cp, king)
		names := func(ps []KillPlayer) []string {
			out := []string{}
			for _, p := range ps {
				if p.Session == nil || p.ServerID == 0 {
					t.Errorf("%s has no session or character", p.Name)
				}
				out = append(out, p.Name)
			}
			sort.Strings(out)
			return out
		}
		_ = fay
		return outcome{names(k.Players), names(k.Helpers), healer}
	}
	for _, tc := range []struct {
		what          string
		name          string
		row           EntityID
		copied, reset bool
		helpers       []string
		healer        bool
	}{
		{"the event's King", "Turkey King", turkeyKingRow, true, false, []string{"Bob", "Cal", "Eve", "Fay", "Hal"}, true},
		{"the fight given up, then Ann alone", "Turkey King", turkeyKingRow, true, true, []string{}, true},
		{"another creature", "a raid troll", 5001, true, false, []string{}, false},
		{"a copy of another row by his name", "Turkey King", 5001, true, false, []string{}, false},
		{"his court's own row", "Turkey King", turkeyKingRow, false, false, []string{}, false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			got := fight(t, tc.name, tc.row, tc.copied, tc.reset)
			if !slices.Equal(got.players, []string{"Ann"}) {
				t.Errorf("the kill is %v's, want Ann's alone", got.players)
			}
			if !slices.Equal(got.helpers, tc.helpers) {
				t.Errorf("helpers %v, want %v", got.helpers, tc.helpers)
			}
			if got.healerTallied != tc.healer {
				t.Errorf("the healer on the damage tally: %v, want %v", got.healerTallied, tc.healer)
			}
		})
	}
}

// A healer kept on the King's tally (at no damage) never moves his kill: not to a healer alone,
// nor, its group's damage all made by one gone to another world, to the healer left beside him.
// The second would go to the healer without killCreditLocked's check of a zero.
func TestTheKingsHealersNeverTakeTheKill(t *testing.T) {
	r := newRaidRig(t, 3, 60)
	last, gone, healer := r.p[0], r.p[1], r.p[2]
	r.join(1, 2)
	w := r.w
	w.mu.Lock()
	defer w.mu.Unlock()
	king := &NPC{ServerID: 9800, Name: "Turkey King", HP: 2000000, MaxHP: 2000000, X: 1000, Y: 10, Z: 1000, Temporary: true, CopyOf: turkeyKingRow}
	w.turkeyHealedLocked(king, healer, last)
	if _, p := w.killCreditLocked(king, r.sess[0], last); p != last {
		t.Fatalf("no damage tallied: the kill went to %s", p.Name)
	}
	w.tallyDamageLocked(king, gone, 500)
	w.tallyDamageLocked(king, last, 10)
	gone.World = 1
	if _, p := w.killCreditLocked(king, r.sess[0], last); p != last {
		t.Fatalf("the kill went to %s, who made no damage", p.Name)
	}
	gone.World = 0
	if _, p := w.killCreditLocked(king, r.sess[0], last); p != gone {
		t.Fatalf("the kill went to %s, want the most damage's", p.Name)
	}
}

// A Hardcore character who helped others kill the King gets nothing, as for any kill
// (hcrules.go). The control: with Hardcore off on the shard, the same character is a helper.
func TestTheKingsHardcoreHelperGetsNothing(t *testing.T) {
	was := HardcoreOn()
	t.Cleanup(func() { SetHardcoreOn(was) })
	for _, on := range []bool{true, false} {
		SetHardcoreOn(on)
		r := newRaidRig(t, 2, 60)
		r.p[1].Hardcore = true
		var k KillCredit
		r.w.OnKill(func(c KillCredit) { k = c })
		king := &NPC{ServerID: 9800, Name: "Turkey King", HP: 2000000, MaxHP: 2000000, X: 1000, Y: 10, Z: 1000, Temporary: true, CopyOf: turkeyKingRow}
		r.w.mu.Lock()
		r.w.putNPCLocked(king)
		for i, n := range []int{900, 5} {
			r.w.addThreatLocked(king, r.p[i].ServerID, n)
			r.w.tallyDamageLocked(king, r.p[i], n)
		}
		r.w.killNPC(king)
		r.w.creditKillLocked(r.sess[0], r.p[0], king)
		r.w.mu.Unlock()
		if want := map[bool]int{true: 0, false: 1}[on]; len(k.Helpers) != want || len(k.Players) != 1 {
			t.Errorf("Hardcore %v: helpers %v, want %d", on, k.Helpers, want)
		}
	}
}
