package entity

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The looks of a proc (proclook.go): proc_fx with proc_fx_target at each kind of proc.

const (
	fxTestA = 0x830D8A96 // yellow and green, a thorn shield's
	fxTestB = 0x2BC8F163 // cyan, a heal's
)

// lookJSON is a proc buff's effects: one effect of the kind ("proc" or "def_proc") holding procs, extra
// (",..." or "") on the effect itself.
func lookJSON(kind, extra string, procs ...string) string {
	return `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":300,"stack":1,"level":60,"effects":[` +
		`{"id":"1","kind":"` + kind + `"` + extra + `,"procs":[` + strings.Join(procs, ",") + `]}]}`
}

const (
	lookHit    = `{"kind":"hp","amount":-40,"on":"offense","scope":"target"%s}`
	lookHeal   = `{"kind":"hp","amount":30,"on":"offense","scope":"self"%s}`
	lookShield = `{"kind":"hp","amount":-40,"on":"defense","scope":"target"%s}`
	lookWard   = `{"kind":"hp","amount":52,"scale":"cha","scale_pct":5,"on":"defense","scope":"self","target_type":"Self"%s}`
	lookTick   = `{"kind":"hp_tick","amount":20,"on":"defense","scope":"self","duration_s":18%s}`
	lookHate   = `{"kind":"hate","amount":30,"on":"defense","scope":"target"%s}`
)

// fxOf is a proc's look keys: its visual, 0 none, and its proc_fx_target, "" none.
func fxOf(fx uint32, at string) string {
	out := ""
	if fx != 0 {
		out += fmt.Sprintf(`,"proc_fx":"0x%08X"`, fx)
	}
	if at != "" {
		out += `,"proc_fx_target":"` + at + `"`
	}
	return out
}

// lookBuff is the buff of those effects as caster's cast lands it.
func lookBuff(t *testing.T, js string, caster *Player, now time.Time) *ActiveEffect {
	t.Helper()
	d, err := ParseSpellJSON("Test Look", "", js)
	if err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	return lasting(&castState{spell: CastSpell{SpellID: 9900, Name: "Test Look", Level: 60, Def: d}, caster: caster.ServerID}, caster, now)
}

// look is one visual: from whom, on whom, which.
type look struct{ from, on, fx uint32 }

func looksOf(msgs [][]byte) []look {
	out := []look{}
	for _, c := range castsIn(msgs) {
		if c.ms != 0 {
			out = append(out, look{fx: 0xBAD}) // a cast time would be a cast's animation
		}
		out = append(out, look{c.caster, c.target, c.fx})
	}
	return out
}

func wantLooks(t *testing.T, got []look, want ...look) {
	t.Helper()
	if fmt.Sprintf("%x", got) != fmt.Sprintf("%x", append([]look{}, want...)) {
		t.Errorf("the visuals %x, want %x", got, want)
	}
}

// proc_fx_target reads as self or target on the proc, else its proc effect's; the two keys inherit
// apart; anything else is refused.
func TestProcLookReads(t *testing.T) {
	for _, c := range []struct {
		name, parent, own string
		fx                uint32
		at                procFXAt
	}{
		{"none", "", "", 0, procFXDefault},
		{"its own", "", fxOf(fxTestA, "self"), fxTestA, procFXSelf},
		{"any case", "", fxOf(fxTestA, " Target "), fxTestA, procFXTarget},
		{"its parent's", fxOf(fxTestB, "self"), "", fxTestB, procFXSelf},
		{"its own over its parent's", fxOf(fxTestB, "self"), fxOf(fxTestA, "target"), fxTestA, procFXTarget},
		{"its own visual, its parent's target", fxOf(fxTestB, "self"), fxOf(fxTestA, ""), fxTestA, procFXSelf},
	} {
		for _, k := range []string{lookHit, lookHeal, lookShield, lookWard, lookHate} {
			d, err := ParseSpellJSON("x", "", lookJSON("proc", c.parent, fmt.Sprintf(k, c.own)))
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			var fx uint32
			var at procFXAt
			if len(d.ProcSpells) == 1 {
				fx, at = d.ProcSpells[0].FX, d.ProcSpells[0].FXAt
			} else {
				fx, at = d.Effects[0].ProcFX, d.Effects[0].ProcFXAt
			}
			if fx != c.fx || at != c.at {
				t.Errorf("%s, %s: %#x at %d, want %#x at %d", c.name, k, fx, at, c.fx, c.at)
			}
		}
	}
}

// A look written wrong, or empty, never costs the spell its effect.
func TestABadProcLookKeepsTheSpell(t *testing.T) {
	for _, c := range []struct {
		keys  string
		fx    uint32
		noted int
	}{
		{`,"proc_fx":"0x2BC8F163","proc_fx_target":"enemy"`, fxTestB, 1},
		{`,"proc_fx":"0x2BC8F163","proc_fx_target":7`, fxTestB, 1},
		{`,"proc_fx":"cyan","proc_fx_target":"self"`, 0, 1},
		{`,"proc_fx":-1`, 0, 1},
		{`,"proc_fx":"","proc_fx_target":""`, 0, 0},
		{`,"proc_fx":null,"proc_fx_target":null`, 0, 0},
	} {
		d := SpellDefFrom("Bad Look", "", "", lookJSON("def_proc", "", fmt.Sprintf(lookWard, c.keys)))
		if len(d.Effects) != 1 || d.Effects[0].Kind != EffectProcHeal || d.Effects[0].Amount != 52 || d.Effects[0].ProcFX != c.fx || len(d.Unsupported) != c.noted {
			t.Errorf("%s: %+v, noted %q", c.keys, d.Effects, d.Unsupported)
		}
	}
}

// A proc written as two rows, its figure and its figure with a scale, is one proc whichever row holds
// the look (it was two, and twice the damage, with the look on one alone).
func TestALookOnOneRowKeepsOneProc(t *testing.T) {
	for _, row := range []string{"0D26", "0D27"} {
		js := strings.Replace(stormlordRows, `"id":"`+row+`",`, `"id":"`+row+`"`+fxOf(fxTestA, "self")+`,`, 1)
		ae := landedProcBuff(t, "Stormlord's Rune", js)
		if len(ae.MoreProcs) != 0 || ae.Proc != 336 || ae.ProcScale != StatDex || ae.Rules.ProcFX != fxTestA || ae.Rules.ProcFXAt != procFXSelf {
			t.Errorf("the look on row %s: %d, more %+v, look %#x at %d", row, ae.Proc, ae.MoreProcs, ae.Rules.ProcFX, ae.Rules.ProcFXAt)
		}
	}
}

// A look that shows on who plays it alone is played by whom it is to show on.
func TestASourceOnlyLookShowsOnItsTarget(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	const arcane = 0x2FD51B3B
	for _, at := range []string{"target", "self"} {
		for _, pet := range []bool{false, true} {
			r := newTagRig(t)
			now := time.Now()
			r.npc.HP, r.npc.MaxHP = 50000, 50000
			ae := lookBuff(t, lookJSON("def_proc", "", fmt.Sprintf(lookShield, fxOf(arcane, at))), r.p, now)
			on := r.me
			r.w.mu.Lock()
			if pet {
				on = r.petO
				r.pet.Effects = []*ActiveEffect{ae}
				r.w.petShieldsLocked(r.pet, r.npc, now)
			} else {
				r.p.Effects = []*ActiveEffect{ae}
				r.w.playerShieldsLocked(r.sess, r.p, r.npc, now)
			}
			r.w.mu.Unlock()
			if at == "target" {
				on = r.npcO
			}
			wantLooks(t, looksOf(r.sent()), look{on, on, arcane})
		}
	}
}

// A buff whose first proc heal ends before its second shows the look of the one left.
func TestALookGoesWithItsPart(t *testing.T) {
	first := &effectPart{ProcHeal: 10, ProcHealFX: fxTestA, ProcHealFXAt: procFXTarget, Contact: true}
	second := &effectPart{ProcHeal: 20, ProcHealFX: fxTestB, ProcHealFXAt: procFXSelf}
	ae := &ActiveEffect{Rules: EffectRules{ProcHeal: 10, ProcHealFX: fxTestA, ProcHealFXAt: procFXTarget}, parts: []*effectPart{first, second}}
	if matched, whole := ae.endParts(partOnContact); !matched || whole || ae.Rules.ProcHeal != 20 || ae.Rules.ProcHealFX != fxTestB || ae.Rules.ProcHealFXAt != procFXSelf {
		t.Errorf("matched %v whole %v: heal %d, look %#x at %d", matched, whole, ae.Rules.ProcHeal, ae.Rules.ProcHealFX, ae.Rules.ProcHealFXAt)
	}
}

// A player's and a pet's procs, offensive and defensive: whom each look plays on, one for each proc that
// works, and none (or the stand-in, as before) where the proc names none.
func TestProcLooksByPath(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	const stand = fxShieldHit
	const me, foe = 1, 2 // the bearer, the creature
	type at struct {
		on int
		fx uint32
	}
	for _, c := range []struct {
		name, js    string
		defense     bool
		player, pet []at
	}{
		{"a hit", lookJSON("proc", "", fmt.Sprintf(lookHit, fxOf(fxTestA, ""))), false, []at{{foe, fxTestA}}, []at{{foe, fxTestA}}},
		{"a hit, target", lookJSON("proc", "", fmt.Sprintf(lookHit, fxOf(fxTestA, "target"))), false, []at{{foe, fxTestA}}, []at{{foe, fxTestA}}},
		{"a hit, self", lookJSON("proc", "", fmt.Sprintf(lookHit, fxOf(fxTestA, "self"))), false, []at{{me, fxTestA}}, []at{{me, fxTestA}}},
		{"a hit with none", lookJSON("proc", "", fmt.Sprintf(lookHit, "")), false, []at{{foe, stand}}, nil},
		{"a target alone changes nothing", lookJSON("proc", "", fmt.Sprintf(lookHit, fxOf(0, "self"))), false, []at{{foe, stand}}, nil},
		{"a heal", lookJSON("proc", "", fmt.Sprintf(lookHeal, fxOf(fxTestB, ""))), false, []at{{me, fxTestB}}, []at{{me, fxTestB}}},
		{"a heal, target", lookJSON("proc", "", fmt.Sprintf(lookHeal, fxOf(fxTestB, "target"))), false, []at{{foe, fxTestB}}, []at{{foe, fxTestB}}},
		{"a heal with none", lookJSON("proc", "", fmt.Sprintf(lookHeal, "")), false, nil, nil},
		{"a life steal's two", lookJSON("proc", "", fmt.Sprintf(lookHit, fxOf(fxTestA, "")), fmt.Sprintf(lookHeal, fxOf(fxTestB, ""))), false,
			[]at{{foe, fxTestA}, {me, fxTestB}}, []at{{foe, fxTestA}, {me, fxTestB}}},
		{"two hits, each its own", lookJSON("proc", "", fmt.Sprintf(lookHit, fxOf(fxTestA, "")), fmt.Sprintf(lookHit, fxOf(fxTestB, "self"))), false,
			[]at{{foe, fxTestA}, {me, fxTestB}}, []at{{foe, fxTestA}, {me, fxTestB}}},
		{"a damage shield", lookJSON("def_proc", "", fmt.Sprintf(lookShield, fxOf(fxTestA, "target"))), true, []at{{foe, fxTestA}}, []at{{foe, fxTestA}}},
		{"a damage shield, self", lookJSON("def_proc", "", fmt.Sprintf(lookShield, fxOf(fxTestA, "self"))), true, []at{{me, fxTestA}}, []at{{me, fxTestA}}},
		{"a damage shield with none", lookJSON("def_proc", "", fmt.Sprintf(lookShield, "")), true, []at{{foe, stand}}, []at{{foe, stand}}},
		{"Spirit Shield", lookJSON("def_proc", "", fmt.Sprintf(lookWard, fxOf(fxTestB, "self"))), true, []at{{me, fxTestB}}, []at{{me, fxTestB}}},
		{"Spirit Shield with none", lookJSON("def_proc", "", fmt.Sprintf(lookWard, "")), true, nil, nil},
		{"a heal over time", lookJSON("def_proc", "", fmt.Sprintf(lookTick, fxOf(fxTestB, ""))), true, []at{{me, fxTestB}}, []at{{me, fxTestB}}},
		{"a hate", lookJSON("def_proc", "", fmt.Sprintf(lookHate, fxOf(fxTestA, ""))), true, []at{{foe, fxTestA}}, []at{{foe, fxTestA}}},
		{"a hate with none", lookJSON("def_proc", "", fmt.Sprintf(lookHate, "")), true, nil, nil},
	} {
		for _, pet := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/pet %v", c.name, pet), func(t *testing.T) {
				r := newTagRig(t)
				now := time.Now() // the world's own steps read the clock
				r.npc.HP, r.npc.MaxHP = 50000, 50000
				buff := lookBuff(t, c.js, r.p, now)
				// every chance made, every resist missed: a chance's roll comes before its resist's
				rolls := 0
				procIntn = func(n int) int {
					rolls++
					if !c.defense && strings.Contains(c.js, `"amount":-`) && rolls%2 == 0 {
						return n - 1
					}
					return 0
				}
				id, want := r.me, c.player
				r.w.mu.Lock()
				if pet {
					id, want = r.petO, c.pet
					r.pet.Effects = []*ActiveEffect{buff}
					if c.defense {
						r.w.petShieldsLocked(r.pet, r.npc, now)
						r.w.bearerDefenceProcsLocked(r.pet, r.npc, now)
					} else {
						r.w.petProcsLocked(r.ps, r.npc, now)
					}
				} else {
					r.p.Effects = []*ActiveEffect{buff}
					if c.defense {
						r.w.playerShieldsLocked(r.sess, r.p, r.npc, now)
						r.w.defenceProcsLocked(r.sess, r.p, r.npc, now)
					} else {
						r.w.playerProcsLocked(r.sess, r.p, r.npc, now)
					}
				}
				r.w.mu.Unlock()
				var looks []look
				for _, a := range want {
					looks = append(looks, look{id, map[int]uint32{me: id, foe: r.npcO}[a.on], a.fx})
				}
				wantLooks(t, looksOf(r.sent()), looks...)
			})
		}
	}
}

// Spirit Shield as the spec writes it: struck, its bearer heals 52 and 5% of its CHA, and the creature
// that struck loses nothing.
func TestSpiritShieldHealsItsBearerAlone(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	procIntn = func(int) int { return 0 }
	for _, c := range []string{fxOf(fxTestB, "self"), fxOf(fxTestB, "target"), ""} { // the look moves, the heal never
		r := newTagRig(t)
		now := time.Now()
		r.p.Effects = []*ActiveEffect{lookBuff(t, lookJSON("def_proc", "", fmt.Sprintf(lookWard, c)), r.p, now)}
		hp, foe := r.p.HP, r.npc.HP
		r.w.mu.Lock()
		r.w.playerShieldsLocked(r.sess, r.p, r.npc, now)
		r.w.defenceProcsLocked(r.sess, r.p, r.npc, now)
		r.w.mu.Unlock()
		if want := 52 + r.p.StatNow(StatCha)*5/100; r.p.HP-hp != want || r.npc.HP != foe {
			t.Errorf("%q: healed %d, want %d; the creature %d -> %d", c, r.p.HP-hp, want, foe, r.npc.HP)
		}
	}
}

// A reverse damage shield's look: on the cursed creature, from it; "target" on whom it hit; none, none.
func TestACursesLook(t *testing.T) {
	noResist(t)
	for _, c := range []struct {
		name, fx string
		on       string
	}{
		{"with no target", fxOf(fxTestA, ""), "creature"},
		{"self", fxOf(fxTestA, "self"), "creature"},
		{"target", fxOf(fxTestA, "target"), "player"},
		{"none", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newTagRig(t)
			now := time.Now()
			r.npc.HP, r.npc.MaxHP = 50000, 50000
			ae := lookBuff(t, strings.Replace(lookJSON("def_proc", "", fmt.Sprintf(lookShield, c.fx)), `"harmful":false`, `"harmful":true`, 1), r.p, now)
			ae.Rules.Harm = true
			r.npc.Effects = []*ActiveEffect{ae}
			hp, mine := r.npc.HP, r.p.HP
			r.w.mu.Lock()
			r.w.playerShieldsLocked(r.sess, r.p, r.npc, now)
			r.w.mu.Unlock()
			if hp == r.npc.HP || mine != r.p.HP {
				t.Errorf("the curse took %d off the creature and %d off the player", hp-r.npc.HP, mine-r.p.HP)
			}
			var want []look
			if c.on != "" {
				want = []look{{r.npcO, map[string]uint32{"creature": r.npcO, "player": r.me}[c.on], fxTestA}}
			}
			wantLooks(t, looksOf(r.sent()), want...)
		})
	}
}

// A creature's template proc pinned on a spell whose look is on itself.
func TestATemplateProcsLookOnItself(t *testing.T) {
	r := newTagRig(t)
	r.p.HP, r.p.MaxHP = 5000, 5000
	for _, self := range []bool{false, true} {
		r.w.mu.Lock()
		r.w.creatureProcStatHitLocked(r.sess, r.p, r.npc, "Test", 10, StatNone, fxTestA, self, time.Now())
		r.w.mu.Unlock()
		on := r.me
		if self {
			on = r.npcO
		}
		wantLooks(t, looksOf(r.sent()), look{r.npcO, on, fxTestA})
	}
}

// In a duel each look plays between the two of it, as in a creature's fight.
func TestProcLooksInADuel(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	for _, c := range []struct {
		name, js string
		defense  bool
		fx       uint32
		self     bool
	}{
		{"a hit", lookJSON("proc", "", fmt.Sprintf(lookHit, fxOf(fxTestA, "target"))), false, fxTestA, false},
		{"a hit, self", lookJSON("proc", "", fmt.Sprintf(lookHit, fxOf(fxTestA, "self"))), false, fxTestA, true},
		{"a damage shield", lookJSON("def_proc", "", fmt.Sprintf(lookShield, fxOf(fxTestA, ""))), true, fxTestA, false},
		{"a heal", lookJSON("def_proc", "", fmt.Sprintf(lookWard, fxOf(fxTestB, ""))), true, fxTestB, true},
		{"a heal, target", lookJSON("def_proc", "", fmt.Sprintf(lookWard, fxOf(fxTestB, "target"))), true, fxTestB, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuelists(t)
			duel := d.start(t)
			rolls := 0
			procIntn = func(n int) int { // the chance made, the resist missed
				if rolls++; rolls == 2 {
					return n - 1
				}
				return 0
			}
			now := d.at(time.Second)
			d.a.Effects = []*ActiveEffect{lookBuff(t, c.js, d.a, now)}
			duelDrain(d.sa)
			d.w.mu.Lock()
			if c.defense {
				d.w.duelAnswerLocked(duel, d.a, duelMark{t: d.b}, now)
			} else {
				d.w.duelProcsLocked(duel, d.a, duelMark{t: d.b}, now)
			}
			d.w.mu.Unlock()
			me := d.sa.PlayerObjectID()
			on := d.aSeesB
			if c.self {
				on = me
			}
			wantLooks(t, looksOf(duelDrain(d.sa)), look{me, on, c.fx})
		})
	}
}

// A buff's looks come through a logout with it.
func TestProcLooksKeptOverALogout(t *testing.T) {
	r := newTagRig(t)
	now := time.Now()
	js := lookJSON("proc", fxOf(fxTestA, "self"), fmt.Sprintf(lookHit, ""), fmt.Sprintf(lookHit, fxOf(fxTestB, "target")),
		fmt.Sprintf(lookHeal, ""), fmt.Sprintf(lookShield, ""), fmt.Sprintf(lookHate, ""))
	was := lookBuff(t, js, r.p, now)
	r.p.Effects = []*ActiveEffect{was}
	rows, ok := r.w.SavedEffects(r.p.ServerID, now)
	if !ok || len(rows) != 1 {
		t.Fatalf("kept %d (%v)", len(rows), ok)
	}
	r.p.Effects = nil
	if n := r.w.RestoreEffects(r.sess, rows, now); n != 1 || len(r.p.Effects) != 1 {
		t.Fatalf("restored %d", n)
	}
	words := func(ae *ActiveEffect) string {
		return fmt.Sprintf("%x %d, %x %d, %x %d, %x %d, %x %d", ae.Rules.ProcFX, ae.Rules.ProcFXAt, ae.MoreProcs[0].FX, ae.MoreProcs[0].FXAt,
			ae.Rules.ProcHealFX, ae.Rules.ProcHealFXAt, ae.Shield.FX, ae.Shield.FXAt, ae.ProcSpells[0].FX, ae.ProcSpells[0].FXAt)
	}
	want := fmt.Sprintf("%x 1, %x 2, %x 1, %x 1, %x 1", fxTestA, fxTestB, fxTestA, fxTestA, fxTestA)
	if words(was) != want || words(r.p.Effects[0]) != want {
		t.Errorf("landed %q, restored %q, want %q", words(was), words(r.p.Effects[0]), want)
	}
}
