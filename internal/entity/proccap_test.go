package entity

import (
	"strings"
	"testing"
	"time"
)

// A proc buff whose offensive proc has a most ("cap" in the effects JSON): a level 60 self buff of
// flat STR and DEX and a 385 + 20% DEX proc at most 500, and its +10% copy (424 + 22% DEX, at most
// 550). Without "cap" the proc has no most, as before.
const cappedProcBuff = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":300,"stack":2,"level":60,"min_level":1,"req_equipment":"Any","sheet_type":"Statistic Change","effects":[{"id":"041C","type":"Statistic Change","kind":"stat","stat":"str","amount":125},{"id":"041C","type":"Statistic Change","kind":"stat","stat":"dex","amount":125},{"id":"041D","type":"Offensive Proc","kind":"proc","procs":[{"id":"0D4B","type":"Dmg/Heal","kind":"hp","amount":-385,"scale":"dex","scale_pct":20,"cap":500,"resist":"blunt","on":"offense","scope":"target","target_type":"Enemy","duration_s":24}]}]}`

const cappedProcBuffPlus = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":300,"stack":2,"level":60,"min_level":1,"req_equipment":"Any","sheet_type":"Statistic Change","effects":[{"id":"041C","type":"Statistic Change","kind":"stat","stat":"str","amount":138},{"id":"041C","type":"Statistic Change","kind":"stat","stat":"dex","amount":138},{"id":"041D","type":"Offensive Proc","kind":"proc","procs":[{"id":"0D4B","type":"Dmg/Heal","kind":"hp","amount":-424,"scale":"dex","scale_pct":22,"cap":550,"resist":"blunt","on":"offense","scope":"target","target_type":"Enemy","duration_s":24}]}]}`

// procHit is the one proc ae makes at a hit of a level 60 bearer of that DEX on a level 60
// creature: the chance rolls 0 (it procs), the resist rolls 99 (not resisted) or 0 (resisted).
func procHit(t *testing.T, ae *ActiveEffect, dex int, resisted bool) int {
	t.Helper()
	roll := dice(0, 99)
	if resisted {
		roll = dice(0, 0)
	}
	hits, n := procRollsOf([]*ActiveEffect{ae}, byStat(map[Stat]int{StatDex: dex}), 60, 60, 0, notUndead,
		time.Unix(1_900_000_000, 0), roll)
	if len(hits) != 1 || (n == 1) != resisted {
		t.Fatalf("DEX %d resisted %v: hits %+v, resisted %d; want one", dex, resisted, hits, n)
	}
	return hits[0].n
}

func TestAnOffensiveProcStopsAtItsCap(t *testing.T) {
	for _, c := range []struct {
		name, js        string
		cap             int
		at500, resisted int
	}{
		{"capped proc buff", cappedProcBuff, 500, 485, 385},
		{"capped proc buff +", cappedProcBuffPlus, 550, 534, 424},
	} {
		d, err := ParseSpellJSON(c.name, "", c.js)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var procs []SpellEffect
		for _, e := range d.Effects {
			if e.Kind == EffectProc {
				procs = append(procs, e)
			}
		}
		if len(procs) != 1 || procs[0].Cap != c.cap || !procs[0].ScaleBearer {
			t.Fatalf("%s: procs %+v; want one, cap %d, scaled by its bearer", c.name, procs, c.cap)
		}
		ae := landedProcBuff(t, c.name, c.js)
		if ae.ProcCap != c.cap {
			t.Fatalf("%s: the landed buff's ProcCap %d, want %d", c.name, ae.ProcCap, c.cap)
		}
		if got := procHit(t, ae, 500, false); got != c.at500 {
			t.Errorf("%s at 500 DEX: %d, want %d", c.name, got, c.at500)
		}
		for _, dex := range []int{575, 640} {
			if got := procHit(t, ae, dex, false); got != c.cap {
				t.Errorf("%s at %d DEX: %d, want its cap %d", c.name, dex, got, c.cap)
			}
		}
		if got := procHit(t, ae, 640, true); got != c.resisted {
			t.Errorf("%s resisted: %d, want its base %d", c.name, got, c.resisted)
		}

		// kept over a logout: the saved buff carries the cap
		back := restoreSavedEffect(t, ae)
		if back.ProcCap != c.cap || procHit(t, back, 640, false) != c.cap {
			t.Errorf("%s after a save: ProcCap %d, want %d", c.name, back.ProcCap, c.cap)
		}
	}
}

func TestAnOffensiveProcWithNoCapIsUnchanged(t *testing.T) {
	for _, c := range []struct {
		name, js               string
		at500, at640, resisted int
	}{
		{"uncapped proc buff", strings.Replace(cappedProcBuff, `"cap":500,`, "", 1), 485, 513, 385},
		{"uncapped proc buff +", strings.Replace(cappedProcBuffPlus, `"cap":550,`, "", 1), 534, 564, 424},
		{"zero cap proc buff", strings.Replace(cappedProcBuff, `"cap":500,`, `"cap":0,`, 1), 485, 513, 385},
		{"negative cap proc buff", strings.Replace(cappedProcBuff, `"cap":500,`, `"cap":-5,`, 1), 485, 513, 385},
	} {
		d, err := ParseSpellJSON(c.name, "", c.js)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for _, e := range d.Effects {
			if e.Cap != 0 {
				t.Fatalf("%s: %+v has cap %d, want none", c.name, e, e.Cap)
			}
		}
		ae := landedProcBuff(t, c.name, c.js)
		if got := procHit(t, ae, 500, false); got != c.at500 {
			t.Errorf("%s at 500 DEX: %d, want %d", c.name, got, c.at500)
		}
		if got := procHit(t, ae, 640, false); got != c.at640 {
			t.Errorf("%s at 640 DEX: %d, want %d", c.name, got, c.at640)
		}
		if got := procHit(t, ae, 640, true); got != c.resisted {
			t.Errorf("%s resisted: %d, want %d", c.name, got, c.resisted)
		}
	}
}

// A defensive proc's "cap" is not read: the cap is for offensive procs alone.
func TestADefensiveProcIgnoresCap(t *testing.T) {
	js := `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":300,"stack":2,"level":60,"min_level":1,"req_equipment":"Any","sheet_type":"Statistic Change","effects":[{"id":"041A","type":"Defensive Proc","kind":"def_proc","procs":[{"id":"0D4A","type":"Dmg/Heal","kind":"hp","amount":-40,"cap":10,"resist":"blunt","on":"defense","scope":"target","target_type":"Enemy"}]}]}`
	d, err := ParseSpellJSON("capped shield", "", js)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Effects) == 0 {
		t.Fatalf("no effects")
	}
	for _, e := range d.Effects {
		if e.Cap != 0 {
			t.Errorf("%+v: cap %d, want none on a defensive proc", e, e.Cap)
		}
	}
}

// restoreSavedEffect is ae kept at a logout and put back at the login.
func restoreSavedEffect(t *testing.T, ae *ActiveEffect) *ActiveEffect {
	t.Helper()
	now := time.Unix(1_900_000_000, 0)
	rows := effectRows([]*ActiveEffect{ae}, now, nil)
	if len(rows) != 1 {
		t.Fatalf("kept rows %+v, want one", rows)
	}
	back := effectFromRow(rows[0], now)
	back.Until = ae.Until
	return back
}
