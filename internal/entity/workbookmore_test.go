package entity

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// The rest of the workbook's kinds (workbookmore.go), on made-up spells.

// A proc that casts a stat taken and a defensive one that taunts: the first
// fires on the bearer's melee hit at the proc's chance and leaves its debuff
// on the creature (the control, a roll against the chance, leaves none); the
// second at every hit on the bearer (the legend's 100%) and angers it.
func TestWorkbookSpellProcs(t *testing.T) {
	buff := wbSpell(1101, 10, 0, "Test Brand", `{"v":1,"scope":"self","duration_s":600,"effects":[
		{"kind":"proc","procs":[{"kind":"stat","stat":"ac","amount":-10,"on":"offense","duration_s":60,"resist":"ar"}]},
		{"kind":"def_proc","procs":[{"kind":"hate","amount":50,"on":"defense"}]}]}`)
	if len(buff.Def.ProcSpells) != 2 || buff.Def.ProcSpells[1].Chance != 100 || buff.Def.ProcSpells[0].Duration != time.Minute {
		t.Fatalf("its procs: %+v", buff.Def.ProcSpells)
	}
	for _, fires := range []bool{false, true} {
		c := newCaster(t)
		c.npc.HP, c.npc.MaxHP = 1000, 1000
		c.castOn(t, buff, 0)
		old := procIntn
		procIntn = func(int) int { return 99 } // no proc
		if fires {
			procIntn = func(int) int { return 0 } // every proc; the level 1 creature resists nothing
		}
		c.w.mu.Lock()
		now := c.at(10 * time.Second)
		c.w.playerProcsLocked(c.sess, c.p, c.npc, now)
		c.w.procSpellsLocked(c.p, c.sess, c.p.Effects, c.npc, true, now)
		c.w.mu.Unlock()
		procIntn = old
		debuffed := false
		for _, e := range c.npc.Effects {
			debuffed = debuffed || e.Mods.AC == -10
		}
		if debuffed != fires || c.npc.Threats[c.p.ServerID] < 50 {
			t.Errorf("fires %v: debuffed %v, threat %d", fires, debuffed, c.npc.Threats[c.p.ServerID])
		}
	}
}

// Melee resists: a creature's slash debuff of 35 makes a slashing weapon's
// hit 35% more and nothing else's; its spells of that basis are resisted the
// less; the workbook's "ranged" is pierce.
func TestWorkbookMeleeResists(t *testing.T) {
	now := time.Now()
	npc := &NPC{Level: 30, Effects: []*ActiveEffect{{Until: now.Add(time.Minute), Mods: StatMods{Slash: -35}}}}
	for _, tc := range []struct {
		hand byte
		want int
	}{{1, 135}, {2, 135}, {3, 100}, {5, 100}, {0, 100}} {
		if got := meleeDebuffed(&Player{PrimaryType: tc.hand}, 1, npc, 100, now); got != tc.want {
			t.Errorf("hand %d: %d, want %d", tc.hand, got, tc.want)
		}
	}
	plain := &NPC{Level: 30}
	if a, b := npcSpellResistPct(20, plain, StatSlash, now), npcSpellResistPct(20, npc, StatSlash, now); b >= a {
		t.Errorf("a slash spell's resist under the debuff: %d, before %d", b, a)
	}
	d := SpellDefFrom("Test Expose", "", "", `{"v":1,"scope":"target","harmful":true,"duration_s":30,"effects":[{"kind":"stat","stat":"ranged","amount":-20}]}`)
	var m StatMods
	m.add(d.Effects[0].Stat, d.Effects[0].Amount)
	if len(d.Unsupported) != 0 || m.Pierce != -20 {
		t.Errorf("a ranged debuff: %+v, mods %+v", d, m)
	}
}

// OFF mods count the foe lower and DEF mods the creature's melee lower;
// none (the control) as before. HP factors add a level's worth each.
func TestWorkbookOffDefModsAndHPFactor(t *testing.T) {
	npc := &NPC{Level: 40}
	if a, b := targetDefenceAt(npc, 40), targetDefenceAt(npc, 30); b >= a || a != targetDefence(npc) {
		t.Errorf("defence at 40 %v, counted 30 %v, its own %v", a, b, targetDefence(npc))
	}
	p := &Player{Class: 0, Level: 40, Gear: Gear{WeaponDamage: 30, WeaponCond: 1}}
	_, _, high := playerMeleeRoll(p, npc)
	p.Mods.OffMod = 10
	if _, _, h := playerMeleeRoll(p, npc); h <= high {
		t.Errorf("an OFF mod of 10: high %d, before %d", h, high)
	}
	if a, b := npcMeleeRollFor(npc, &Player{}).Top, npcMeleeRollFor(npc, &Player{Mods: StatMods{DefMod: 5}}).Top; b >= a {
		t.Errorf("a DEF mod of 5: the creature's top %v, before %v", b, a)
	}
	c := newCaster(t)
	before := c.p.MaxHPNow()
	c.p.Mods.HPFactor = 2
	if got := c.p.MaxHPNow(); got != before+2*c.p.Level {
		t.Errorf("an HP factor of 2 at %d: %d, before %d", c.p.Level, got, before)
	}
	d := SpellDefFrom("Test Passive", "", "", `{"v":1,"scope":"self","duration_s":60,"effects":[{"kind":"hp_factor","amount":10},
		{"kind":"off_mod","amount":1},{"kind":"def_mod","amount":2}]}`)
	if len(d.Effects) != 3 || d.Effects[0].Stat != StatHPFactor || d.Effects[1].Stat != StatOffMod || d.Effects[2].Stat != StatDefMod {
		t.Errorf("the mods read: %+v", d.Effects)
	}
}

// A pickpocket takes tunar and angers nothing; again at once there is
// nothing left; caught, the creature fights.
func TestWorkbookPickpocket(t *testing.T) {
	pick := wbSpell(1111, 8, 1, "Test Pick", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"effects":[{"kind":"pickpocket"}]}`)
	c := newCaster(t)
	c.npc.Level, c.npc.HP, c.npc.MaxHP = 20, 1000, 1000
	old := pickIntn
	defer func() { pickIntn = old }()
	var asked []int
	pickIntn = func(n int) int { asked = append(asked, n); return 0 }
	cast := func(at time.Duration) {
		t.Helper()
		if !c.w.StartCast(c.sess, pick, c.npcO, c.at(at)) {
			t.Fatal("not begun")
		}
		c.tick(at + pick.CastTime + castLand)
	}
	cast(0)
	if c.p.Tunar != 1 || c.npc.CurrentEnemy != 0 {
		t.Fatalf("after a pick: %d tunar, enemy %d", c.p.Tunar, c.npc.CurrentEnemy)
	}
	// work board 658: an ordinary corpse's amount, 1 + 0..level/4 (a level 20's 1-6), not its level to twice it
	if len(asked) != 2 || asked[1] != 6 {
		t.Fatalf("the dice were asked %v, want the chance then 0..5 (level 20 / 4)", asked)
	}
	cast(10 * time.Second)
	if c.p.Tunar != 1 {
		t.Errorf("picked again at once: %d tunar", c.p.Tunar)
	}
	c.npc.pickedAt = time.Time{}
	pickIntn = func(int) int { return 99 }
	cast(20 * time.Second)
	if c.p.Tunar != 1 || c.npc.CurrentEnemy != c.p.ServerID {
		t.Errorf("caught: %d tunar, enemy %d", c.p.Tunar, c.npc.CurrentEnemy)
	}
}

// Petition 2447: a creature's pockets are full again at a new spawn. The
// pick's wait (pickAgain) was kept over the creature's death, so a fresh
// spawn said it had nothing left to take before anyone picked it. The
// control: alive, the wait holds.
func TestPickpocketWaitEndsAtRespawn(t *testing.T) {
	w := NewWorld()
	npc := &NPC{ServerID: 3, Name: "Test Nasehir", Level: 30, HP: 100, MaxHP: 100}
	w.NPCs[npc.ServerID] = npc
	w.mu.Lock()
	defer w.mu.Unlock()
	npc.pickedAt = time.Now()
	w.respawnNPCLocked(npc)
	if npc.pickedAt.IsZero() {
		t.Fatal("the control: alive, the wait was dropped")
	}
	npc.Dead, npc.HP = true, 0
	w.respawnNPCLocked(npc)
	if !npc.pickedAt.IsZero() {
		t.Errorf("a new spawn keeps the last life's pick: %v", npc.pickedAt)
	}
}

// A disguise keeps a faction's NPC from attacking on sight; the control, the
// same player without it, is attacked.
func TestWorkbookDisguise(t *testing.T) {
	w := NewWorld()
	w.SetNPCFactions([]database.NPCFactionRow{{Name: "Test Warden", World: -1, Faction: "The Freeport Militia"}})
	npc := &NPC{ServerID: 3, Name: "Test Warden", Level: 30, HP: 100, MaxHP: 100}
	p := &Player{ServerID: 4, Level: 30, Factions: map[string]int{"The Freeport Militia": -1000}}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.threatensLocked(npc, p) {
		t.Fatal("the control: not attacked")
	}
	p.Effects = []*ActiveEffect{{Until: time.Now().Add(time.Minute), Rules: EffectRules{Disguise: true}}}
	if w.threatensLocked(npc, p) {
		t.Error("disguised, attacked")
	}
	d := SpellDefFrom("Illusion: Test", "", "", `{"v":1,"scope":"self","duration_s":600,"effects":[{"kind":"illusion","sprite":"0x12345678"},{"kind":"faction"}]}`)
	if len(d.Unsupported) != 0 || len(d.Effects) != 2 || d.Effects[1].Kind != EffectDisguise {
		t.Errorf("the illusion's faction change: %+v", d)
	}
}

// Call of the Hero (callhero.go; a GM's PR #1): cast on its caster whatever its
// scope, it asks the far members of its group, in another world too, and lands
// on no one: the member near it is neither asked nor moved, the one below the
// spell's lowest level is not asked (its caster told), and nothing travels
// until a Yes (HeroCallBring: the caster's place when it comes). The control:
// with no far member, the caster is told no one was far enough.
func TestWorkbookSummonPlayer(t *testing.T) {
	c := newCaster(t)
	c.p.Level = 51
	far := &Player{ServerID: 1003, Name: "Far", Level: 30, HP: 100, MaxHP: 100, World: 2, X: 5000}
	near := &Player{ServerID: 1004, Name: "Near", Level: 30, HP: 100, MaxHP: 100, X: 105, Y: 10, Z: 100}
	low := &Player{ServerID: 1005, Name: "Low", Level: 20, HP: 100, MaxHP: 100, X: 900, Y: 10, Z: 900}
	sessOf := map[EntityID]*session.Session{}
	for i, m := range []*Player{far, near, low} {
		c.w.Players[m.ServerID] = m
		s := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 1, byte(i+1)), Port: 7000}, uint32(i+2), 2, 2, 3, true)
		s.SetECSEntity(m)
		s.SetCharacterInWorld(true)
		sessOf[m.ServerID] = s
	}
	c.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{c.p.ServerID, far.ServerID, near.ServerID, low.ServerID}}}
	c.p.GroupID, far.GroupID, near.GroupID, low.GroupID = 7, 7, 7, 7
	call := wbSpell(1121, 51, 2, "Test Call", `{"v":1,"scope":"group","target_type":"Friendly","min_level":30,"radius":30,"effects":[{"kind":"summon_player"}]}`)
	var asked []HeroCall
	c.w.OnHeroCall(func(h HeroCall) { asked = append(asked, h) })
	c.land(t, call, 0xFFFFFFFF, 0)
	c.w.runHeroCalls()
	if len(asked) != 1 || asked[0].Member != far.ServerID || asked[0].World != c.p.World || asked[0].Sess != sessOf[far.ServerID] {
		t.Fatalf("asked %+v, want the far member alone, for the caster's world", asked)
	}
	if len(c.w.gates.due) != 0 || near.X != 105 {
		t.Fatalf("a call moved someone unasked: travels %+v, the near member at %.0f", c.w.gates.due, near.X)
	}

	// a Yes: the member queued to the caster's place as it is then
	c.p.X, c.p.Z = 150, 160
	if ok, gone := c.w.HeroCallBring(c.p.ServerID, far.ServerID, sessOf[far.ServerID], asked[0].Ring, call.Name); !ok || gone {
		t.Fatalf("a Yes did not bring the member: %v %v", ok, gone)
	}
	if due := c.w.gates.due; len(due) != 1 || due[0].P != far || due[0].To.World != c.p.World || due[0].To.X != 150 || due[0].To.Z != 160 {
		t.Errorf("the travel: %+v", due)
	}
	// its caster dead by then: the member stays, the caller gone
	c.w.gates.due = nil
	c.p.HP = 0
	if ok, gone := c.w.HeroCallBring(c.p.ServerID, far.ServerID, sessOf[far.ServerID], 1, call.Name); ok || !gone || len(c.w.gates.due) != 0 {
		t.Errorf("a Yes to a dead caster: %v %v, travels %+v", ok, gone, c.w.gates.due)
	}

	// the control: no one far enough
	o := newCaster(t)
	o.p.Level = 51
	var none []HeroCall
	o.w.OnHeroCall(func(h HeroCall) { none = append(none, h) })
	o.land(t, call, 0xFFFFFFFF, 0)
	o.w.runHeroCalls()
	if len(none) != 0 {
		t.Errorf("a caster with no group asked %+v", none)
	}
}

// Required equipment: a cast is refused unless a hand holds a weapon it
// names; any, a shield, bare hands, a bow.
func TestWorkbookRequiredEquipment(t *testing.T) {
	for _, tc := range []struct {
		req             string
		primary, second byte
		shield          uint32
		fits            bool
	}{
		{"1HS,2HS", 1, 0, 0, true}, {"1HS,2HS", 2, 0, 0, true}, {"1HS,2HS", 3, 0, 0, false},
		{"1HB,1HS,1HP, 2HB,2HS,2HP", 6, 0, 0, true}, {"1HP", 0, 0, 0, false},
		{"Shield", 1, 0, 9, true}, {"Shield", 1, 0, 0, false},
		{"None", 0, 0, 0, true}, {"None", 11, 0, 0, true}, {"None", 1, 0, 0, false},
		{"Range", 1, 7, 0, true}, {"Range", 1, 0, 0, false}, {"Any", 0, 0, 0, true},
	} {
		p := &Player{PrimaryType: tc.primary, SecondaryType: tc.second, Shield: tc.shield}
		if got := equipFits(p, tc.req); got != tc.fits {
			t.Errorf("%q with %d/%d shield %d: fits %v, want %v", tc.req, tc.primary, tc.second, tc.shield, got, tc.fits)
		}
	}
	art := wbSpell(1131, 5, 1, "Test Slash", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"req_equipment":"1HS,2HS",
		"effects":[{"kind":"hp","amount":-10}]}`)
	c := newCaster(t)
	c.p.PrimaryType = 3
	if c.w.StartCast(c.sess, art, c.npcO, c.at(0)) {
		t.Fatal("begun with a mace")
	}
	var told bool
	for _, m := range c.sent() {
		told = told || strings.Contains(string(m), "w\x00e\x00a\x00p\x00o\x00n")
	}
	if !told {
		t.Error("the refusal not told")
	}
	c.p.PrimaryType = 1
	if !c.w.StartCast(c.sess, art, c.npcO, c.at(time.Second)) {
		t.Error("refused with a sword")
	}
}

// A spell for animals alone is refused at anything else, one for summoned
// creatures at anything not summoned.
func TestWorkbookTargetKinds(t *testing.T) {
	w := NewWorld()
	rat := &NPC{ServerID: 1, Name: "giant rat", Level: 3}
	orc := &NPC{ServerID: 2, Name: "orc pawn", Level: 3}
	elem := &NPC{ServerID: 3, Name: "lesser fire elemental", Level: 3}
	// a guide's own three (summonedBodies): none by its last word. The control:
	// the same names in another body
	construct := &NPC{ServerID: 4, Name: "construct of earth", Level: 58, ModelID: 0x37875221}
	gargoyle := &NPC{ServerID: 5, Name: "gargoyle soldier", Level: 48, ModelID: int64(int32(-0x4B2D2ECE))}
	moot := &NPC{ServerID: 6, Name: "guardian of saftemoot", Level: 60, ModelID: 0x8A416241}
	plain := &NPC{ServerID: 7, Name: "construct of earth", Level: 58, ModelID: 0x70D898C6}
	for _, n := range []*NPC{rat, orc, elem, construct, gargoyle, moot, plain} {
		w.NPCs[n.ServerID] = n
	}
	animal := SpellDefFrom("Test Charm Beast", "", "", `{"v":1,"scope":"target","target_type":"Enemy - Animal","harmful":true,"effects":[{"kind":"charm"}]}`)
	summoned := SpellDefFrom("Test Dismiss", "", "", `{"v":1,"scope":"target","target_type":"Enemy - Summoned","harmful":true,"effects":[{"kind":"hp","amount":-50}]}`)
	if animal.TargetKind != "animal" || summoned.TargetKind != "summoned" {
		t.Fatalf("the kinds: %q %q", animal.TargetKind, summoned.TargetKind)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, tc := range []struct {
		d       *SpellDef
		npc     *NPC
		refused bool
	}{{&animal, rat, false}, {&animal, orc, true}, {&summoned, elem, false}, {&summoned, rat, true},
		{&summoned, construct, false}, {&summoned, gargoyle, false}, {&summoned, moot, false}, {&summoned, plain, true}} {
		why, _ := w.targetKindStartLocked(tc.d, []EntityID{tc.npc.ServerID})
		if (why != "") != tc.refused {
			t.Errorf("%s at %s: %q", tc.d.TargetKind, tc.npc.Name, why)
		}
	}
}

// A hit on the bearer sets off a heal over time on it (petition 1195, Fervor; the
// shaman's Tribal Ward is written the same way): its own effect, renewed by the
// next hit and never a second, ticking its figure; the same spell's damage shield
// answers the hit as ever. The control: with no hit, no heal.
func TestAHitSetsOffAHealOverTime(t *testing.T) {
	buff := wbSpell(700032, 4, 0, "Fervor", `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":300,"stack":2,"level":4,"min_level":1,"req_equipment":"Any","sheet_type":"Defensive Proc","effects":[{"id":"04C8","type":"Defensive Proc","kind":"def_proc","procs":[{"id":"0D50","type":"Dmg/Heal","kind":"hp_tick","amount":1,"scale":"cha","scale_pct":15,"level_pct":125,"on":"defense","scope":"self","target_type":"Self","duration_s":18},{"id":"0D51","type":"Dmg/Heal","kind":"hp","amount":-10,"resist":"ar","on":"defense","scope":"target","target_type":"Enemy"}]}]}`)
	if len(buff.Def.ProcSpells) != 1 || !buff.Def.ProcSpells[0].Defense || buff.Def.ProcSpells[0].Chance != 100 || buff.Def.ProcSpells[0].Duration != 18*time.Second {
		t.Fatalf("its proc: %+v", buff.Def.ProcSpells)
	}
	c := newCaster(t)
	c.p.Level, c.p.Cha = 60, 300
	c.p.MaxHP, c.p.HP = 5000, 1000
	c.castOn(t, buff, 0)
	heals := func() []*ActiveEffect {
		var out []*ActiveEffect
		for _, e := range c.p.Effects {
			if e.SpellID == procSpellID(700032, 0) {
				out = append(out, e)
			}
		}
		return out
	}
	var shield *Shield
	for _, e := range c.p.Effects {
		if e.SpellID == 700032 {
			shield = e.Shield
		}
	}
	if shield == nil || shield.Min != 10 {
		t.Errorf("its damage shield: %+v", shield)
	}
	if len(heals()) != 0 {
		t.Fatal("a heal before any hit")
	}
	hit := func(at time.Duration) {
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		c.w.procSpellsLocked(c.p, c.sess, c.p.Effects, c.npc, true, c.at(at))
	}
	hit(10 * time.Second)
	got := heals()
	if len(got) != 1 {
		t.Fatalf("after a hit %d heals", len(got))
	}
	if want := 1 + 300*15/100 + 60*125/100; got[0].HPTick != want {
		t.Errorf("it ticks %d, want %d (at 60 with 300 CHA)", got[0].HPTick, want)
	}
	first := got[0].Until
	hit(15 * time.Second)
	got = heals()
	if len(got) != 1 || !got[0].Until.After(first) {
		t.Errorf("after a second hit %d heals, until %v (was %v)", len(got), got[0].Until, first)
	}
	if got[0].Name != "Fervor" {
		t.Errorf("it is named %q", got[0].Name)
	}
}

// Live petition 5561 (Tribal Ward "is heal ticking twice"): the proc's heal over
// time lands its first tick at once at the first hit, but a later hit that
// renews it before its next tick lands nothing at once and leaves the next tick
// a single one; every hit between two ticks had made that next tick land twice.
// The first hit's tick at once is one tick too (jibrish, 2026-12-08, Live
// petition 5964; it had been the workbook's two).
func TestARenewedProcHealTicksOnce(t *testing.T) {
	buff := wbSpell(701246, 60, 0, "Tribal Ward", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":300,"stack":1,"level":60,"min_level":36,"req_equipment":"Any","sheet_type":"Defensive Proc","arch_type":"Damage Shield","effects":[{"id":"071A","type":"Defensive Proc","kind":"def_proc","procs":[{"id":"0D72","type":"Dmg/Heal","kind":"hp_tick","amount":550,"on":"defense","scope":"self","target_type":"Self","duration_s":18}]}]}`)
	c := newCaster(t)
	c.p.Level = 60
	c.p.MaxHP, c.p.HP = 20000, 1000
	c.castOn(t, buff, 0)
	heal := func() *ActiveEffect {
		for _, e := range c.p.Effects {
			if e.SpellID == procSpellID(701246, 0) {
				return e
			}
		}
		return nil
	}
	hit := func(at time.Duration) {
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		c.w.procSpellsLocked(c.p, c.sess, c.p.Effects, c.npc, true, c.at(at))
	}
	hp := c.p.HP
	hit(10 * time.Second)
	h := heal()
	if h == nil || h.HPTick != 550 {
		t.Fatalf("after a hit: %+v", h)
	}
	if got := c.p.HP - hp; got != 550 {
		t.Errorf("the first hit's tick at once healed %d, want 550 (one tick)", got)
	}
	next := h.NextTick
	hp = c.p.HP
	hit(12 * time.Second) // a second hit before the next tick: a renewal
	h = heal()
	if h == nil || !h.NextTick.Equal(next) {
		t.Fatalf("the renewal's next tick %v, want the running one's %v", h.NextTick, next)
	}
	if got := c.p.HP - hp; got != 0 {
		t.Errorf("the renewal healed %d at once, want none", got)
	}
	hp = c.p.HP
	c.w.mu.Lock()
	c.w.tickEffectLocked(c.p, h, next)
	c.w.mu.Unlock()
	if got := c.p.HP - hp; got != 550 {
		t.Errorf("the tick after a renewal healed %d, want 550", got)
	}
}

// Petition 1557: Rakish's pierce debuff on a creature counts on each hand's
// hits by that hand's own weapon. With a weapon in each hand the odd hits of
// a round are the main hand's and the even ones the off hand's (as their
// procs, handProcLocked): a slashing main hand with a piercer in the off hand
// has its off hand's hits 25% more (Rakish Assault's 25 off pierce) and its
// main hand's as they were; two piercers have every hit more; a slasher alone
// none; a piercer in the main hand with a slasher in the off hand, the main
// hand's alone. The two-hander's every hit is its own.
func TestRakishCountsOnEachHandsWeapon(t *testing.T) {
	now := time.Now()
	rakish := &NPC{Level: 50, Effects: []*ActiveEffect{{Until: now.Add(time.Minute), Mods: StatMods{Pierce: -25}}}}
	plain := &NPC{Level: 50}
	const slash, pierce, slash2 = 1, 5, 2
	for _, tc := range []struct {
		name      string
		main, off int // attack types; off 0: nothing in the off hand
		two       bool
		want      [4]bool // hits 1-4: the debuff counted
	}{
		{"1HS + 1HP", slash, pierce, false, [4]bool{false, true, false, true}},
		{"1HP + 1HP", pierce, pierce, false, [4]bool{true, true, true, true}},
		{"1HS alone", slash, 0, false, [4]bool{}},
		{"1HP alone", pierce, 0, false, [4]bool{true, false, true, false}},
		{"1HP + 1HS", pierce, slash, false, [4]bool{true, false, true, false}},
		{"2HS", slash2, 0, true, [4]bool{}},
	} {
		p := &Player{Class: 6 /* rogue */, Level: 50, Str: 300, Dex: 300, PrimaryType: byte(tc.main)}
		p.Swing = SwingFor(p.Class, p.Level, [21]bool{14: !tc.two, 15: tc.off != 0, 16: tc.two}, true, tc.main, 0)
		p.Gear.WeaponDamage, p.Gear.WeaponCond, p.Gear.WeaponSlot, p.Gear.WeaponType = 300, 1, 14, tc.main
		if tc.two {
			p.Gear.WeaponSlot, p.Gear.WeaponTwoHanded = 16, true
		}
		if tc.off != 0 {
			p.Gear.OffArmed, p.Gear.OffType, p.SecondaryType = true, tc.off, byte(tc.off)
			p.Gear.OffDamage, p.Gear.OffCond = 300, 1
		}
		fixed := func(int) int { return 0 }
		for i, counted := range tc.want {
			p.RoundHits = i + 1
			base, got := playerMeleeHit(p, plain, fixed), playerMeleeHit(p, rakish, fixed)
			want := base
			if counted {
				want = base * 125 / 100
			}
			if base <= 0 || got != want {
				t.Errorf("%s, hit %d: %d under Rakish, %d without; want %d", tc.name, i+1, got, base, want)
			}
		}
	}
}
