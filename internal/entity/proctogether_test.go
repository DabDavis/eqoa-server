package entity

import (
	"strings"
	"testing"
	"time"
)

// Live petition 5862 (Garrak, 2026-12-06): Shroud of Death's two procs rolled apart,
// "Both procs should fire at the same time". A proc effect marked "together" rolls
// once a hit; each of its parts then fires, resisted on its own.
func TestTogetherProcsFireOnOneRoll(t *testing.T) {
	js := strings.Replace(shroudTwoProcs, `"kind":"proc","procs"`, `"kind":"proc","together":true,"procs"`, 1)
	ae := landedProcBuff(t, "Shroud of Death +", js)
	if !ae.Rules.ProcTogether {
		t.Fatal("together not read onto the effect's rules")
	}
	stats := byStat(map[Stat]int{StatInt: 200, StatStr: 370})
	now := time.Unix(1_900_000_000, 0)

	// one roll hits (0), then each part's resist (99, 99): both fire
	beginProcHit()
	hits, resisted := procRollsOf([]*ActiveEffect{ae}, stats, 60, 60, 0, notUndead, now, dice(0, 99, 99))
	if resisted != 0 || len(hits) != 2 || hits[0].resist != StatAR || hits[1].resist != StatDR {
		t.Fatalf("hits %+v resisted %d; want both, AR then DR", hits, resisted)
	}
	// the one roll misses (99): neither fires, where apart the second would have rolled 0
	beginProcHit()
	if hits, _ = procRollsOf([]*ActiveEffect{ae}, stats, 60, 60, 0, notUndead, now, dice(99, 0, 99)); len(hits) != 0 {
		t.Fatalf("hits %+v; want none on a missed roll", hits)
	}
	// within one hit the roll is kept: a second path (heal, spell procs) sees the same answer
	beginProcHit()
	first := ae.procTogether(stats, dice(0))
	if again := ae.procTogether(stats, dice(99)); !first || !again {
		t.Fatalf("the hit's roll %v then %v; want it kept", first, again)
	}
	// a part still resisted on its own: the first resisted (0), the second not (99)
	beginProcHit()
	hits, resisted = procRollsOf([]*ActiveEffect{ae}, stats, 60, 60, 0, notUndead, now, dice(0, 0, 99))
	if len(hits) != 2 || resisted != 1 {
		t.Fatalf("hits %+v resisted %d; want two, one resisted", hits, resisted)
	}
}

// Shroud of Death as both shards hold it now: two drains, read as spell procs. Together, one
// roll a hit gates both.
func TestTogetherDrainProcsAreOneRoll(t *testing.T) {
	js := `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":900,"stack":2,"level":46,"min_level":1,
"req_equipment":"Any","sheet_type":"Offensive Proc","effects":[{"id":"0774","type":"Offensive Proc","kind":"proc","together":true,"procs":[
{"id":"0D79","type":"Drain","kind":"drain","amount":-56,"scale":"int","scale_pct":10,"resist":"ar","stat":"hp","give_pct":50,"on":"offense","scope":"target","target_type":"Enemy"},
{"id":"0D81","type":"Drain","kind":"drain","amount":-56,"scale":"str","scale_pct":10,"resist":"dr","stat":"hp","give_pct":50,"on":"offense","scope":"target","target_type":"Enemy"}]}]}`
	ae := landedProcBuff(t, "Shroud of Death +", js)
	if !ae.Rules.ProcTogether || len(ae.ProcSpells) != 2 {
		t.Fatalf("together %v, spell procs %d; want together, two", ae.Rules.ProcTogether, len(ae.ProcSpells))
	}
	// without "together" the same record keeps rolling each apart
	apart := landedProcBuff(t, "Shroud of Death +", strings.Replace(js, `"together":true,`, "", 1))
	if apart.Rules.ProcTogether {
		t.Fatal("a record without together read as together")
	}
}
