package entity

import (
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The enchanter's proc line (F3 20261025-165245): Chaotic Flux, Mark and
// Glyph, as this server keeps them (spellpattern 522, 541, 571; their lines
// EQOA-Data's in spelleffect).

const (
	fluxLine = "Target, Decrease Hitpoints by 64, 5min"
	fluxDesc = "Imbues your attacks with chaotic arcane energy, giving them a chance to deal additional arcane damage."
)

func chaoticFlux() CastSpell {
	return CastSpell{SpellID: 522, DisplayIndex: 9, Level: 16, Scope: 1, Name: "Chaotic Flux", Icon: 0x1A2B3C4D,
		CastTime: time.Second, Recast: time.Second, PowerCost: 40, Range: 30, Def: ParseSpell(fluxLine, fluxDesc)}
}

// dice is a procIntn that answers its rolls in turn: a chance roll under the
// chance procs, a resist roll at or over the resist does not resist.
func dice(rolls ...int) func(int) int {
	i := 0
	return func(n int) int {
		r := rolls[i%len(rolls)]
		i++
		return min(r, n-1)
	}
}

// flatStat is a bearer whose every stat is n.
func flatStat(n int) func(Stat) int {
	return func(Stat) int { return n }
}

// A hit whose description names a proc is the proc's damage, on a friend,
// for its duration; one whose description does not, or a line with no hit,
// is as it was. The control: the line alone is a five-minute hit, harmful,
// which a friend refuses ("Target is friendly.", the report's).
func TestTheChaoticLineIsAProc(t *testing.T) {
	for _, c := range []struct {
		line, desc string
		dmg        int
	}{
		{fluxLine, fluxDesc, 64},
		{"Target, Decrease Hitpoints by 96, 5min", "Arcane Offensive Proc", 96},
		{"Target, Decrease Hitpoints by 156, 5min", "Arcane Offensive Proc", 156},
	} {
		d := ParseSpell(c.line, c.desc)
		if d.Harmful || d.Target != TargetSingle || d.Duration != 5*time.Minute || len(d.Effects) != 1 ||
			d.Effects[0] != (SpellEffect{Kind: EffectProc, Amount: c.dmg, AmountMax: c.dmg}) {
			t.Errorf("%q / %q: %+v", c.line, c.desc, d)
		}
	}
	if d := ParseSpellText(fluxLine); !d.Harmful {
		t.Errorf("the control: the line alone reads %+v, want a harmful hit", d)
	}
	if d := ParseSpell("Target, Decrease Hitpoints by 74 ; Increase 10% based on DEX",
		"Delivers arcane based damage to the target. Modified by DEX."); !d.Harmful || d.Effects[0].Kind != EffectHP {
		t.Errorf("Chaotic Feedback, a nuke: %+v", d)
	}
	// its "Add DS" is a damage shield (dshield.go), no proc
	if d := ParseSpell("Pet, Increase INT by 35, Add Offensive Proc:, Add DS, 10min", "Arcane Offensive Proc"); d.Harmful ||
		len(d.Effects) != 2 || d.Effects[0].Kind != EffectStat || d.Effects[1].Kind != EffectShield {
		t.Errorf("Burning Mark, no damage named: %+v", d)
	}
}

// The chance grows with INT, the beta sheet's (betaformula.webp, the owner
// 2026-11-11: "a base chance of 25% plus 1% for every 10 points of INT"), whole
// tens only, to the whole of the hits at 750; the resist with the creature's
// level over the bearer's, from none to a cap. The control: a weapon's proc
// keeps its own rule by DEX (3%, 1 each 20, at most 25%: petition 1360).
func TestProcChanceAndResist(t *testing.T) {
	for dex, want := range map[int]int{0: 3, 100: 8, 300: 18, 440: 25, 2000: 25} {
		if got := weaponProcChancePct(dex); got != want {
			t.Errorf("a weapon's, DEX %d: %d%%, want %d%%", dex, got, want)
		}
	}
	for intel, want := range map[int]int{-5: 25, 0: 25, 9: 25, 10: 26, 100: 35, 155: 40, 300: 55, 740: 99, 750: 100, 2000: 100} {
		if got := procChancePct(intel); got != want {
			t.Errorf("INT %d: %d%%, want %d%%", intel, got, want)
		}
	}
	// 1 a level for the first ten above, 5 a level past them (the user: "shouldnt be resist much unless huge level difference")
	for _, c := range []struct{ bearer, target, want int }{{20, 20, 5}, {20, 25, 10}, {20, 18, 3}, {20, 14, 0}, {20, 30, 15},
		{20, 31, 20}, {20, 35, 40}, {8, 17, 14}, {10, 60, 75}} {
		if got := procResistPct(c.bearer, c.target); got != c.want {
			t.Errorf("a %d on a %d: %d%%, want %d%%", c.bearer, c.target, got, c.want)
		}
	}
}

// procRig is an enchanter of 20 (INT 140), a warrior friend of 20 in its
// view, each with a session, and a creature both see.
type procRig struct {
	*caster
	fsess  *session.Session
	friend *Player
	fid    uint32 // the friend as the enchanter knows it
	npcF   uint32 // the creature as the friend knows it
}

func newProcRig(t *testing.T) *procRig {
	c := newCaster(t)
	c.p.Class, c.p.Level, c.p.Int = classEnchanter, 20, 140
	c.npc.Level, c.npc.HP, c.npc.MaxHP = 20, 5000, 5000
	fsess := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 9), Port: 7001}, 2, 2, 2, 3, true)
	friend := &Player{ServerID: 1002, Name: "Tank", Class: 0, Level: 20, HP: 900, MaxHP: 900, Str: 100, Dex: 80, Int: 60,
		Speed: 8.833333, X: 101, Y: 10, Z: 100}
	c.w.Players[friend.ServerID] = friend
	fsess.SetECSEntity(friend)
	fsess.SetCharacterInWorld(true)
	fsess.SetPlayerObjectID(0x0140AAA0)
	vs := GetOrCreateVisibility(c.sess)
	vs.ChannelEntity[1], vs.ChannelObjectID[1] = friend.ServerID, 0x0140AAA1
	fv := GetOrCreateVisibility(fsess)
	fv.ChannelEntity[0], fv.ChannelObjectID[0] = c.npc.ServerID, 0x01312EA0
	return &procRig{caster: c, fsess: fsess, friend: friend, fid: 0x0140AAA1, npcF: 0x01312EA0}
}

// figures is each 0x00DB a session was sent: its amount.
func figures(s *session.Session) []int {
	var out []int
	for _, m := range s.Queue().GetPending() {
		b := m.Data()
		if len(b) >= 7 && protocol.GameOpcode(binary.LittleEndian.Uint16(b)) == protocol.OpcodeDamageIndication {
			out = append(out, int(int32(zigzagDecode(b[6:]))))
		}
	}
	return out
}

func zigzagDecode(b []byte) uint32 {
	var v uint64
	for i, s := 0, uint(0); i < len(b) && i < 10; i, s = i+1, s+7 {
		v |= uint64(b[i]&0x7F) << s
		if b[i]&0x80 == 0 {
			break
		}
	}
	return uint32(int64(v>>1) ^ -int64(v&1))
}

// Chaotic Flux lands on a friend (it was "Target is friendly."), shown on
// its effects channel with the proc's damage kept; a creature refuses it as
// any friend's spell. The friend's melee then procs 64, told to the friend;
// a roll over the chance does not proc, nor one the creature resists.
func TestChaoticFluxLandsOnAFriendAndProcs(t *testing.T) {
	r := newProcRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	if !r.w.StartCast(r.sess, chaoticFlux(), r.fid, r.at(0)) {
		t.Fatalf("Chaotic Flux on a friend did not begin: %x", r.sent())
	}
	r.tick(time.Second + castLand)
	if len(r.friend.Effects) != 1 || r.friend.Effects[0].Proc != 64 || len(r.friend.Buffs) != 1 || r.friend.Buffs[0].Name != "Chaotic Flux" {
		t.Fatalf("on the friend: %+v, buffs %+v", r.friend.Effects, r.friend.Buffs)
	}
	if r.w.StartCast(r.sess, chaoticFlux(), r.npcO, r.at(10*time.Second)) {
		t.Error("cast at a creature")
	}

	hp := r.npc.HP
	r.fsess.Queue().GetPending()
	procIntn = dice(0, 99) // under the chance, over the resist
	r.w.mu.Lock()
	r.w.playerProcsLocked(r.fsess, r.friend, r.npc, r.at(20*time.Second))
	r.w.mu.Unlock()
	if r.npc.HP != hp-64 {
		t.Errorf("the proc took %d, want 64", hp-r.npc.HP)
	}
	if f := figures(r.fsess); len(f) != 1 || f[0] != -64 {
		t.Errorf("the friend was told %v, want [-64]", f)
	}
	for name, c := range map[string]struct {
		roll []int
		took int
	}{"over the chance": {[]int{99, 99}, 0}, "resisted: the least it does": {[]int{0, 0}, 64}} {
		procIntn = dice(c.roll...)
		hp = r.npc.HP
		r.w.mu.Lock()
		r.w.playerProcsLocked(r.fsess, r.friend, r.npc, r.at(21*time.Second))
		r.w.mu.Unlock()
		if hp-r.npc.HP != c.took {
			t.Errorf("%s: it took %d, want %d", name, hp-r.npc.HP, c.took)
		}
	}
	// over at its end
	procIntn = dice(0, 99)
	hp = r.npc.HP
	r.w.mu.Lock()
	r.w.playerProcsLocked(r.fsess, r.friend, r.npc, r.at(time.Second+castLand+5*time.Minute))
	r.w.mu.Unlock()
	if r.npc.HP != hp {
		t.Errorf("a proc after its five minutes took %d", hp-r.npc.HP)
	}
}

// The friend's own melee hit procs, its proc rolled as its round begins
// (roundprocs.go): two figures, the proc's, then the melee's.
func TestAMeleeHitProcs(t *testing.T) {
	r := newProcRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	r.friend.Effects = []*ActiveEffect{{SpellID: 522, Name: "Chaotic Flux", Proc: 64, ProcMax: 64, Until: time.Now().Add(time.Minute)}}
	procIntn = dice(0, 99)
	r.fsess.Queue().GetPending()
	r.w.mu.Lock()
	killed := r.w.hitAsItsRoundLocked(r.fsess, r.friend, r.npc, r.npcF)
	r.w.mu.Unlock()
	f := figures(r.fsess)
	if killed || len(f) != 2 || f[0] != -64 || r.npc.HP != r.npc.MaxHP+f[0]+f[1] {
		t.Errorf("figures %v, HP %d/%d", f, r.npc.HP, r.npc.MaxHP)
	}
	r.friend.Effects = nil
	r.w.mu.Lock()
	r.w.hitAsItsRoundLocked(r.fsess, r.friend, r.npc, r.npcF)
	r.w.mu.Unlock()
	if f := figures(r.fsess); len(f) != 1 {
		t.Errorf("the control, no proc on: figures %v", f)
	}
}

// On a pet: it lands (a scope-1 spell at the pet, as on a friend), and the
// pet's hit procs, its owner told as of the pet's hits.
func TestAPetsHitProcs(t *testing.T) {
	r := newPetRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	pet, _ := r.summon(t, fireElemental(), 0)
	petID := r.w.objectIDForEntityLocked(r.sess, pet.ServerID)
	flux := chaoticFlux()
	if !r.w.StartCast(r.sess, flux, petID, r.at(20*time.Second)) {
		t.Fatalf("Chaotic Flux on the pet did not begin: %x", r.sent())
	}
	r.w.mu.Lock()
	r.w.castSystem(r.at(20*time.Second + flux.CastTime + castLand))
	r.w.mu.Unlock()
	if len(pet.Effects) != 1 || pet.Effects[0].Proc != 64 {
		t.Fatalf("on the pet: %+v", pet.Effects)
	}
	procIntn = dice(0, 99)
	r.sent()
	r.w.mu.Lock()
	ps := r.w.petStateLocked(r.p)
	pet.Effects[0].Until = r.at(10 * time.Minute)
	hp := r.enemy.HP
	r.w.petHitAsItsRoundLocked(ps, r.enemy, r.at(30*time.Second))
	r.w.mu.Unlock()
	f := figures(r.sess)
	if len(f) != 2 || f[0] != -64 || hp-r.enemy.HP != -f[1]+64 { // the proc first (roundprocs.go)
		t.Errorf("the owner was told %v; the crab lost %d", f, hp-r.enemy.HP)
	}
}

// Kept over a logout: the proc's damage rides in the mods column; a row
// kept before procs reads as none.
func TestAProcIsKeptOverALogout(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	p := &Player{Effects: []*ActiveEffect{{SpellID: 522, Name: "Chaotic Flux", Proc: 64, ProcMax: 64, Until: now.Add(time.Minute)}}}
	rows := savedEffects(p, now)
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 7), Port: 7000}, 1, 1, 1, 2, true)
	q := &Player{ServerID: 5}
	w.Players[5] = q
	s.SetECSEntity(q)
	if n := w.RestoreEffects(s, rows, now); n != 1 || q.Effects[0].Proc != 64 || q.Effects[0].ProcMax != 64 {
		t.Fatalf("restored %d: %+v", n, q.Effects)
	}
	old := rows[0]
	old.Mods, old.SpellID = `{"Str":5}`, 99
	if w.RestoreEffects(s, append(rows[:0:0], old), now); q.Effects[1].Proc != 0 || q.Effects[1].Mods.Str != 5 {
		t.Errorf("an old row: %+v", q.Effects[1])
	}
}

// notUndead is a creature that is not undead, for procRolls.
func notUndead() bool { return false }

// A proc whose own target type is the undead's (the workbook's "Enemy -
// Undead": Smite Undead, a buff on a friend) fires on an undead creature
// alone, and stays so over a logout; one whose target type is any enemy's
// (the control) fires on anything. The same for a proc heal and a spell
// proc.
func TestAProcForTheUndeadAlone(t *testing.T) {
	buff := func(tt string) string {
		return `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":300,"effects":[
			{"id":"0001","type":"Offensive Proc","kind":"proc","procs":[
				{"id":"0002","type":"Dmg/Heal","kind":"hp","amount":-35,"resist":"ar","on":"offense","scope":"target","target_type":"` + tt + `"},
				{"id":"0003","type":"Dmg/Heal","kind":"hp","amount":20,"on":"offense","scope":"self","target_type":"` + tt + `"},
				{"id":"0004","type":"Modify Hate","kind":"hate","amount":50,"on":"offense","scope":"target","target_type":"` + tt + `"}]}]}`
	}
	for tt, want := range map[string]bool{"Enemy - Undead": true, "Enemy": false} {
		d := SpellDefFrom("Test Holy Edge", "", "", buff(tt))
		var procs, heals int
		for _, e := range d.Effects {
			switch e.Kind {
			case EffectProc:
				procs++
				if e.Undead != want {
					t.Errorf("%s: the proc's undead %v, want %v", tt, e.Undead, want)
				}
			case EffectProcHeal:
				heals++
				if e.Undead != want {
					t.Errorf("%s: the proc heal's undead %v, want %v", tt, e.Undead, want)
				}
			}
		}
		if procs != 1 || heals != 1 || len(d.ProcSpells) != 1 || d.ProcSpells[0].Undead != want {
			t.Errorf("%s: %d procs, %d heals, spell procs %+v", tt, procs, heals, d.ProcSpells)
		}
	}

	r := newProcRig(t)
	defer func(f func(int) int) { procIntn = f }(procIntn)
	until := r.at(10 * time.Minute)
	r.friend.Effects = []*ActiveEffect{{SpellID: 9001, Name: "Test Holy Edge", Proc: 35, ProcMax: 35, ProcUndead: true, Until: until}}
	strike := func(name string) int {
		r.npc.Name, r.npc.Dead = name, false
		r.npc.HP = r.npc.MaxHP
		procIntn = dice(0, 99) // under the chance, over the resist
		r.w.mu.Lock()
		r.w.playerProcsLocked(r.fsess, r.friend, r.npc, r.at(time.Minute))
		r.w.mu.Unlock()
		return r.npc.MaxHP - r.npc.HP
	}
	if got := strike("restless skeleton"); got != 35 {
		t.Errorf("on an undead creature the proc took %d, want 35", got)
	}
	if got := strike("sand crab"); got != 0 {
		t.Errorf("on a crab the proc took %d, want none", got)
	}
	r.friend.Effects[0].ProcUndead = false // the control: a proc for any enemy
	if got := strike("sand crab"); got != 35 {
		t.Errorf("the control, a proc for any enemy, took %d from a crab, want 35", got)
	}

	// kept over a logout
	r.friend.Effects[0].ProcUndead = true
	rows := savedEffects(r.friend, r.at(time.Minute))
	r.friend.Effects, r.friend.Buffs = nil, nil
	if len(rows) != 1 || r.w.RestoreEffects(r.fsess, rows, r.at(time.Minute)) != 1 || !r.friend.Effects[0].ProcUndead {
		t.Fatalf("after a logout: %+v", r.friend.Effects)
	}
	if got := strike("sand crab"); got != 0 {
		t.Errorf("after a logout the proc took %d from a crab, want none", got)
	}

	// a proc heal and a spell proc for the undead alone
	r.friend.Effects = []*ActiveEffect{{SpellID: 9002, Name: "Test Holy Edge", Until: until,
		Rules:      EffectRules{ProcHeal: 20, ProcHealChance: 100, ProcHealUndead: true},
		ProcSpells: []ProcSpell{{Undead: true, Chance: 100, Effects: []SpellEffect{{Kind: EffectHP, Amount: -11, AmountMax: -11}}}}}}
	for name, want := range map[string]int{"restless skeleton": 20, "sand crab": 0} {
		r.friend.HP = 100
		hp := r.npc.MaxHP
		r.npc.Name, r.npc.Dead, r.npc.HP = name, false, hp
		procIntn = func(int) int { return 0 }
		r.w.mu.Lock()
		r.w.procHealsLocked(r.friend, r.friend.Effects, r.npc, false, r.at(time.Minute))
		r.w.procSpellsLocked(r.friend, r.fsess, r.friend.Effects, r.npc, false, r.at(time.Minute))
		r.w.mu.Unlock()
		if r.friend.HP-100 != want {
			t.Errorf("%s: the proc healed %d, want %d", name, r.friend.HP-100, want)
		}
		if took := hp - r.npc.HP; (want > 0) != (took > 0) {
			t.Errorf("%s: the spell proc took %d", name, took)
		}
	}
}
