package entity

import (
	"testing"
	"time"
)

// onceWardJSON is a ward in the shape the era's Tribal Ward and Battle
// Regeneration take: a friend's buff whose defensive proc puts a heal over
// time on its bearer, spent by its first proc when once.
func onceWardJSON(once bool) string {
	o := ""
	if once {
		o = `,"once":true`
	}
	return `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":1800,
		"effects":[{"id":"0001","type":"Defensive Proc","kind":"def_proc"` + o + `,"procs":[{"id":"0002","type":"Heal","kind":"hp_tick",
		"amount":550,"duration_s":24,"scope":"self","on":"defense"}]}]}`
}

// The effects JSON's "once" reads as the spell's and its lasting effect's.
func TestOnceReadsFromTheEffectsJSON(t *testing.T) {
	for _, once := range []bool{true, false} {
		d := SpellDefFrom("Tribal Ward", "", "", onceWardJSON(once))
		if d.ProcOnce != once || rulesOf(&d).ProcOnce != once {
			t.Errorf("once %v: the spell's %v, its rules' %v", once, d.ProcOnce, rulesOf(&d).ProcOnce)
		}
		if len(d.ProcSpells) != 1 || !d.ProcSpells[0].Defense {
			t.Errorf("once %v: proc spells %+v", once, d.ProcSpells)
		}
	}
}

// onceWard is the ward of onceWardJSON as its landing puts it on a bearer.
func onceWard(r *tagRig, once bool) *ActiveEffect {
	d := SpellDefFrom("Tribal Ward", "", "", onceWardJSON(once))
	ae := &ActiveEffect{SpellID: 701246, Name: "Tribal Ward", Caster: r.p.ServerID, Until: time.Now().Add(30 * time.Minute),
		Rules: rulesOf(&d), ProcSpells: d.ProcSpells}
	return ae
}

// procHoT is the heal over time the ward's proc put on its bearer, nil none.
func procHoT(effects []*ActiveEffect) *ActiveEffect {
	for _, e := range effects {
		if e.SpellID == procSpellID(701246, 0) {
			return e
		}
	}
	return nil
}

// A once-only ward on a player: the first creature hit sets off its heal over
// time and ends the ward; the heal runs on. The control: the same ward without
// once stays on after the hit.
func TestAOnceWardIsSpentByItsFirstProc(t *testing.T) {
	noResist(t)
	for _, once := range []bool{true, false} {
		r := newTagRig(t)
		ward := onceWard(r, once)
		r.p.Effects = append(r.p.Effects, ward)
		r.p.Buffs = append(r.p.Buffs, BuffSlot{Name: ward.Name, Icon: ward.Icon})
		r.w.mu.Lock()
		r.w.defenceProcsLocked(r.sess, r.p, r.npc, time.Now())
		r.w.mu.Unlock()
		hot := procHoT(r.p.Effects)
		if hot == nil || hot.HPTick != 550 {
			t.Errorf("once %v: the ward's heal over time on the player: %+v", once, hot)
		}
		kept := false
		for _, e := range r.p.Effects {
			kept = kept || e == ward
		}
		if kept == once {
			t.Errorf("once %v: the ward is still on after its proc: %v", once, kept)
		}
	}
}

// A once-only defensive heal (a heal proc set off by a hit) is spent by its
// first heal too.
func TestAOnceHealProcIsSpentByItsFirstHeal(t *testing.T) {
	noResist(t)
	r := newTagRig(t)
	r.p.HP = 100
	ae := &ActiveEffect{SpellID: 901833, Name: "Battle Regeneration", Caster: r.p.ServerID, Until: time.Now().Add(time.Minute),
		Rules: EffectRules{ProcHeal: 250, ProcHealDef: true, ProcHealChance: 100, ProcOnce: true}}
	r.p.Effects = append(r.p.Effects, ae)
	r.w.mu.Lock()
	r.w.defenceProcsLocked(r.sess, r.p, r.npc, time.Now())
	r.w.defenceProcsLocked(r.sess, r.p, r.npc, time.Now())
	r.w.mu.Unlock()
	if r.p.HP != 350 {
		t.Errorf("HP after two hits: %d, want 350 (one heal of 250)", r.p.HP)
	}
	if len(r.p.Effects) != 0 {
		t.Errorf("the spent effect stayed: %d effects", len(r.p.Effects))
	}
}

// A once-only ward on a pet is spent by its first proc too; its heal runs on.
func TestAOnceWardOnAPetIsSpent(t *testing.T) {
	noResist(t)
	r := newTagRig(t)
	ward := onceWard(r, true)
	r.pet.Effects = append(r.pet.Effects, ward)
	now := time.Now()
	r.w.mu.Lock()
	r.w.bearerDefenceProcsLocked(r.pet, r.npc, now)
	r.w.mu.Unlock()
	if hot := procHoT(r.pet.Effects); hot == nil || hot.HPTick != 550 {
		t.Errorf("the ward's heal on the pet: %+v", hot)
	}
	if now.Before(ward.Until) {
		t.Errorf("the ward on the pet lasts on to %v after its proc", ward.Until)
	}
}
