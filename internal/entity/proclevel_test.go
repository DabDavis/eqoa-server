package entity

import (
	"testing"
	"time"
)

// The workbook's two rows that scale by level and by the bearer's stat:
// Flametongue (10 + 2 a level + 10% STR) and Cursed Hand (two procs, each
// 20 + 1 a level + 10% of INT or STR).
const flametongueRows = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":300,"stack":2,"level":13,"min_level":1,
"effects":[{"id":"054C","type":"Offensive Proc","kind":"proc","procs":[
{"id":"0D5C","type":"Dmg/Heal","kind":"hp","amount":-10,"scale":"str","scale_pct":10,"level_pct":200,"resist":"fr","on":"offense","scope":"target","target_type":"Enemy"}]}]}`

const cursedHandRows = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":600,"stack":2,"level":4,"min_level":1,
"effects":[{"id":"0727","type":"Offensive Proc","kind":"proc","procs":[
{"id":"0D74","type":"Dmg/Heal","kind":"hp","amount":-20,"scale":"int","scale_pct":10,"level_pct":100,"resist":"ar","on":"offense","scope":"target","target_type":"Enemy"},
{"id":"0D75","type":"Dmg/Heal","kind":"hp","amount":-20,"scale":"str","scale_pct":10,"level_pct":100,"resist":"dr","on":"offense","scope":"target","target_type":"Enemy"}]}]}`

// A proc that takes its bearer's stat keeps the part its level adds (petition
// 8724: a level 20 ranger's Flametongue did the STR part and the flat 10
// alone). The stat is still the bearer's at each proc, and a resisted proc is
// its figure without it.
func TestABearersProcKeepsItsLevelShare(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)

	flame := landedProcBuff(t, "Flametongue", flametongueRows) // at level 60
	if flame.Proc != 130 || flame.ProcMax != 130 || flame.ProcScale != StatStr || flame.ProcScalePct != 10 {
		t.Fatalf("Flametongue: %d to %d + %d%% of %v, want 130 + 10%% STR", flame.Proc, flame.ProcMax, flame.ProcScalePct, flame.ProcScale)
	}
	// its chance passes, no resist: 130 and 10% of 200
	if hits, _ := procRolls([]*ActiveEffect{flame}, flatStat(200), 60, 60, 0, notUndead, now, dice(0, 99)); len(hits) != 1 || hits[0] != 150 {
		t.Errorf("Flametongue on STR 200: %v, want 150", hits)
	}
	// resisted: the level's part stays, the bearer's stat does not
	if hits, resisted := procRolls([]*ActiveEffect{flame}, flatStat(200), 60, 60, 0, notUndead, now, dice(0, 0)); resisted != 1 || len(hits) != 1 || hits[0] != 130 {
		t.Errorf("Flametongue resisted: %v (%d resisted), want 130", hits, resisted)
	}

	hand := landedProcBuff(t, "Cursed Hand", cursedHandRows)
	if hand.Proc != 80 || hand.ProcScale != StatInt || len(hand.MoreProcs) != 1 || hand.MoreProcs[0].Proc != 80 || hand.MoreProcs[0].Scale != StatStr {
		t.Fatalf("Cursed Hand: first %d by %v, more %+v; want 80 by INT and 80 by STR", hand.Proc, hand.ProcScale, hand.MoreProcs)
	}
}
