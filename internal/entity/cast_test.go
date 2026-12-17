package entity

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Casting held to what the reference server sent a druid of 23 (eqoa harvest,
// 2026-10-21): the bytes of its starts, refusals, heal figures and lockout
// ends, and the arithmetic of its lines (CHA 60, DEX 105). The spells here
// are made up but for those numbers.

type caster struct {
	w    *World
	sess *session.Session
	p    *Player
	npc  *NPC
	t0   time.Time
	me   uint32
	npcO uint32
}

func newCaster(t *testing.T) *caster {
	t.Helper()
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	sess := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 8), Port: 7000}, 1, 1, 1, 2, true)
	p := &Player{ServerID: 1001, Name: "Druid", Class: 7, Level: 23, HP: 500, MaxHP: 536, Power: 900, MaxPower: 1025,
		Str: 60, Sta: 103, Agi: 100, Dex: 105, Wis: 87, Int: 55, Cha: 60, Speed: 8.833333, X: 100, Y: 10, Z: 100}
	w.Players[p.ServerID] = p
	sess.SetECSEntity(p)
	sess.SetCharacterInWorld(true)
	sess.SetPlayerObjectID(0x1424A1D0)
	npc := &NPC{ServerID: 2002, Name: "Rotting Flesh", Level: 1, HP: 30, MaxHP: 30, X: 102, Y: 10, Z: 100}
	w.NPCs[npc.ServerID] = npc
	vs := GetOrCreateVisibility(sess)
	vs.ChannelEntity[0] = npc.ServerID
	vs.ChannelObjectID[0] = 0x01312E98
	return &caster{w: w, sess: sess, p: p, npc: npc, t0: time.Unix(1_800_000_000, 0), me: 0x1424A1D0, npcO: 0x01312E98}
}

func (c *caster) at(d time.Duration) time.Time { return c.t0.Add(d) }

func (c *caster) tick(d time.Duration) []respawnDue {
	c.w.mu.Lock()
	defer c.w.mu.Unlock()
	gates := c.w.castSystem(c.at(d))
	c.w.effectSystem(c.at(d))
	return gates
}

// sent drains the queue: each message whole, opcode first.
func (c *caster) sent() [][]byte {
	var out [][]byte
	for _, m := range c.sess.Queue().GetPending() {
		out = append(out, append([]byte(nil), m.Data()...))
	}
	return out
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func opOfMsg(b []byte) protocol.GameOpcode { return protocol.GameOpcode(binary.LittleEndian.Uint16(b)) }

func wantOps(t *testing.T, msgs [][]byte, want ...protocol.GameOpcode) {
	t.Helper()
	if len(msgs) != len(want) {
		t.Fatalf("sent %d messages %x, want %v", len(msgs), msgs, want)
	}
	for i := range want {
		if opOfMsg(msgs[i]) != want[i] {
			t.Fatalf("message %d is %04X, want %v (all: %x)", i, uint16(opOfMsg(msgs[i])), want, msgs)
		}
	}
}

// A heal like Minor Healing: display index 0, cast 2, recast 1, cost 15.
func minorHeal() CastSpell {
	return CastSpell{SpellID: 457, DisplayIndex: 0, Scope: 1, Name: "Minor Mending", Icon: 0x828563AF,
		CastTime: 2 * time.Second, Recast: time.Second, PowerCost: 15, Range: 30, FX: 0xC2B700FA,
		Def: ParseSpellText("Target, Increase HP per tic by 20 ; Increase 25% based on CHA, Decrease Power by 1, 24sec")}
}

// A strike like Fiery Burst: display index 12, cast 2, recast 3, cost 21.
func strike() CastSpell {
	return CastSpell{SpellID: 650, DisplayIndex: 12, Scope: 1, Name: "Burst", Icon: 0x11111111,
		CastTime: 2 * time.Second, Recast: 3 * time.Second, PowerCost: 21, Range: 30, FX: 0xE78024D9,
		Def: ParseSpellText("Target, Decrease Hitpoints by 26 ; Increase 8% based on DEX")}
}

// The start: 0x00CD then 0x00B1, in the reference server's bytes (its druid's ids) but
// for the lockout's figure, the cost taken at once. Then the landing 0.5 s
// after the cast time (castLand): 0x00DB of +35 (20 + 25% of CHA 60), byte for
// byte, and the effect on the channel. Then the lockout's end, the cast time
// and the recast (3000 ms) from the start: 0x00CD with 0.
func TestCastBeginsLandsAndLocksOut(t *testing.T) {
	c := newCaster(t)
	if !c.w.StartCast(c.sess, minorHeal(), c.me, c.at(0)) {
		t.Fatal("not begun")
	}
	msgs := c.sent()
	wantOps(t, msgs, protocol.OpcodeCooldownTimer, protocol.OpcodeCastingCombat)
	if w := unhex(t, "cd000000000000f02e"); !bytes.Equal(msgs[0], w) { // 3000 ms
		t.Errorf("0x00CD % X, want % X", msgs[0], w)
	}
	if w := unhex(t, "b100d0a12414d0a1241400d0070000fa00b7c2"); !bytes.Equal(msgs[1], w) {
		t.Errorf("0x00B1 % X, want Sandstorm's % X", msgs[1], w)
	}
	if c.p.Power != 885 || !c.p.StatsDirty {
		t.Errorf("power %d (dirty %v), want 885 at once", c.p.Power, c.p.StatsDirty)
	}

	// the landing at 2.5 s, before the lockout's end
	c.tick(2499 * time.Millisecond)
	if msgs := c.sent(); len(msgs) != 0 {
		t.Fatalf("by 2.499 s: %x, want nothing", msgs)
	}
	c.tick(2500 * time.Millisecond)
	msgs = c.sent()
	wantOps(t, msgs, protocol.OpcodeDamageIndication)
	if w := unhex(t, "db00d0a1241446d0a12414"); !bytes.Equal(msgs[0], w) {
		t.Errorf("0x00DB % X, want Sandstorm's % X (+35)", msgs[0], w)
	}
	if c.p.HP != 535 || len(c.p.Buffs) != 1 || c.p.Buffs[0] != (BuffSlot{Icon: 0x828563AF, Name: "Minor Mending"}) {
		t.Errorf("HP %d, effects %+v", c.p.HP, c.p.Buffs)
	}
	// the lockout's end at 3 s
	c.tick(2999 * time.Millisecond)
	if msgs := c.sent(); len(msgs) != 0 {
		t.Fatalf("by 2.999 s: %x, want nothing", msgs)
	}
	c.tick(3000 * time.Millisecond)
	if msgs := c.sent(); len(msgs) != 1 || !bytes.Equal(msgs[0], unhex(t, "cd00000000000000")) {
		t.Fatalf("at 3 s: %x, want the lockout's end alone", msgs)
	}
	// the next tick, 6 s on: +35 again (short of the maximum by 1)
	c.tick(8500 * time.Millisecond)
	if msgs := c.sent(); len(msgs) != 1 || !bytes.Equal(msgs[0], unhex(t, "db00d0a1241446d0a12414")) || c.p.HP != 536 {
		t.Errorf("second tick: %x, HP %d", msgs, c.p.HP)
	}
	// at full hit points a tick is told whole all the same (the reference server told
	// nothing; petition 2016, owner-approved 2026-11-15: cast.go's healLocked)
	c.tick(14500 * time.Millisecond)
	if msgs := c.sent(); len(msgs) != 1 || !bytes.Equal(msgs[0], unhex(t, "db00d0a1241446d0a12414")) || c.p.HP != 536 {
		t.Errorf("a tick at full HP: %x, HP %d; want +35 told, nothing healed", msgs, c.p.HP)
	}
	// 24 s after landing it wears off
	c.tick(26500 * time.Millisecond)
	if len(c.p.Effects) != 0 || len(c.p.Buffs) != 0 {
		t.Errorf("still on: %+v", c.p.Buffs)
	}
}

func TestCastLockoutEnds(t *testing.T) {
	c := newCaster(t)
	c.w.StartCast(c.sess, minorHeal(), c.me, c.at(0))
	c.sent()
	c.p.HP = c.p.MaxHP              // no heal figure
	c.tick(2999 * time.Millisecond) // cast 2 + recast 1: 3000 ms
	for _, m := range c.sent() {
		if opOfMsg(m) == protocol.OpcodeCooldownTimer {
			t.Fatal("the lockout ended early")
		}
	}
	c.tick(3000 * time.Millisecond)
	msgs := c.sent()
	wantOps(t, msgs, protocol.OpcodeCooldownTimer)
	if w := unhex(t, "cd00000000000000"); !bytes.Equal(msgs[0], w) {
		t.Errorf("0x00CD % X, want Sandstorm's % X", msgs[0], w)
	}
}

// The reference server's five refusals, byte for byte, none taking power or starting a
// lockout.
func TestCastRefusalsAreSandstorms(t *testing.T) {
	cases := []struct {
		name   string
		spell  func() CastSpell
		target func(c *caster) uint32
		setup  func(c *caster)
		want   string
	}{
		{"No target.", strike, func(c *caster) uint32 { return 0xFFFFFFFF }, nil,
			"7b0a0a0000004e006f0020007400610072006700650074002e00ff3f3f"},
		{"Target is friendly.", strike, func(c *caster) uint32 { return c.me }, nil,
			"7b0a13000000540061007200670065007400200069007300200066007200690065006e0064006c0079002e00ff3f3f"},
		{"Target is not friendly.", minorHeal, func(c *caster) uint32 { return c.npcO }, nil,
			"7b0a1700000054006100720067006500740020006900730020006e006f007400200066007200690065006e0064006c0079002e00ff3f3f"},
		{"Out of range.", strike, func(c *caster) uint32 { return c.npcO }, func(c *caster) { c.npc.X = 155 },
			"7b0a0d0000004f007500740020006f0066002000720061006e00670065002e00ff3f3f"},
		{"Not enough power.", strike, func(c *caster) uint32 { return c.npcO }, func(c *caster) { c.p.Power = 20 },
			"7b0a110000004e006f007400200065006e006f00750067006800200070006f007700650072002e00ff3f3f"},
	}
	for _, tc := range cases {
		c := newCaster(t)
		if tc.setup != nil {
			tc.setup(c)
		}
		power := c.p.Power
		if c.w.StartCast(c.sess, tc.spell(), tc.target(c), c.at(0)) {
			t.Errorf("%s: begun", tc.name)
		}
		msgs := c.sent()
		if len(msgs) != 1 || !bytes.Equal(msgs[0], unhex(t, tc.want)) {
			t.Errorf("%s: sent %x\n want %s", tc.name, msgs, tc.want)
		}
		if c.p.Power != power || len(c.p.Lockouts) != 0 || c.p.Casting != nil {
			t.Errorf("%s: power %d, lockouts %v", tc.name, c.p.Power, c.p.Lockouts)
		}
	}
}

// A cast sent during another, or during its own cast time, is not
// answered; the other spell is free once the cast is over.
func TestCastDuringACastIsNotAnswered(t *testing.T) {
	c := newCaster(t)
	c.w.StartCast(c.sess, minorHeal(), c.me, c.at(0))
	c.sent()
	if c.w.StartCast(c.sess, strike(), c.npcO, c.at(600*time.Millisecond)) || len(c.sent()) != 0 {
		t.Error("a cast 0.6 s into another was answered")
	}
	if c.w.StartCast(c.sess, strike(), c.npcO, c.at(1999*time.Millisecond)) || len(c.sent()) != 0 {
		t.Error("a cast just before another finished was answered")
	}
	if c.w.StartCast(c.sess, minorHeal(), c.me, c.at(1999*time.Millisecond)) || len(c.sent()) != 0 {
		t.Error("a cast within its own cast time was answered")
	}
	if !c.w.StartCast(c.sess, strike(), c.npcO, c.at(2*time.Second)) {
		t.Error("another spell at the end of the cast was refused")
	}
}

// The shared minimum runs from the accepted start. The spell's own recast
// still follows its cast time and the client sees that same lockout.
func TestCastStartSpacing(t *testing.T) {
	const ms = time.Millisecond
	for _, tc := range []struct {
		name                    string
		cast, recast, next, own time.Duration
	}{
		{"instant", 0, 0, 400 * ms, 400 * ms},
		{"short", 150 * ms, 0, 400 * ms, 400 * ms},
		{"exact", 400 * ms, 0, 400 * ms, 400 * ms},
		{"one second", time.Second, 0, time.Second, time.Second},
		{"short with recast", 250 * ms, 200 * ms, 400 * ms, 450 * ms},
		{"listed recast", time.Second, time.Second, time.Second, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, same := range []bool{true, false} {
				c := newCaster(t)
				s := minorHeal()
				s.CastTime, s.Recast = tc.cast, tc.recast
				if !c.w.StartCast(c.sess, s, c.me, c.at(0)) {
					t.Fatal("first cast refused")
				}
				msgs := c.sent()
				if len(msgs) == 0 {
					t.Fatal("missing cooldown message")
				}
				if got := cdLockout(t, msgs[0]); got != tc.own {
					t.Fatalf("client lockout %v, want %v", got, tc.own)
				}
				next, at := s, tc.own
				if !same {
					next.SpellID++
					next.DisplayIndex++
					at = tc.next
				}
				power := c.p.Power
				c.tick(at - ms)
				if c.w.StartCast(c.sess, next, c.me, c.at(at-ms)) || c.p.Power != power {
					t.Fatalf("same spell %v, started or charged at %v", same, at-ms)
				}
				if !c.w.StartCast(c.sess, next, c.me, c.at(at)) {
					t.Fatalf("same spell %v, refused at %v", same, at)
				}
			}
		})
	}
}

// Repeating an item cast has no spell lockout to enforce the minimum.
func TestCastSpacingWithoutAbilityLockout(t *testing.T) {
	c := newCaster(t)
	s := minorHeal()
	s.ItemCast, s.CastTime, s.Recast = true, 0, 0
	if !c.w.StartCast(c.sess, s, c.me, c.at(0)) || len(c.p.Lockouts) != 0 {
		t.Fatal("expected a cast without an ability lockout")
	}
	if c.w.StartCast(c.sess, s, c.me, c.at(399*time.Millisecond)) {
		t.Fatal("item cast repeated early")
	}
	if !c.w.StartCast(c.sess, s, c.me, c.at(400*time.Millisecond)) {
		t.Fatal("item cast refused at 400 ms")
	}
}

// An instant heal can land on the very next tick. That must not let a
// sequence of different instant abilities through the shared minimum.
func TestCastSpacingAfterInstantLanding(t *testing.T) {
	c := newCaster(t)
	c.p.HP = 100
	s := minorHeal()
	s.CastTime, s.Recast = 0, 5*time.Second
	s.Def = ParseSpellText("Target, Increase Hitpoints by 1")
	for i := 0; i < 3; i++ {
		start := time.Duration(i) * 400 * time.Millisecond
		if !c.w.StartCast(c.sess, s, c.me, c.at(start)) {
			t.Fatalf("instant %d refused at %v", i, start)
		}
		hp, power := c.p.HP, c.p.Power
		c.tick(start + time.Millisecond)
		if c.p.HP <= hp || c.p.Casting != nil {
			t.Fatal("instant heal did not finish on its first tick")
		}
		s.SpellID++
		s.DisplayIndex++
		for _, d := range []time.Duration{time.Millisecond, 399 * time.Millisecond} {
			now := c.at(start + d)
			if !c.w.TravelBusy(c.sess, now) {
				t.Errorf("travel free after %v", d)
			}
			if c.w.StartCast(c.sess, s, c.me, now) || c.p.Power != power {
				t.Fatalf("instant %d left another cast free after %v", i, d)
			}
		}
	}
}

// A cast sent into its own recovery, its cast time over, is answered as
// the reference server answered four spammed (lane-spellfx24): the red line with the
// lockout left to a tenth, the reference server's line with this lockout's "(2.9 s)", and the
// player's own 0x00B1 at itself, cast 0, the lockout cloud 0x9EC7854A, in
// those bytes with this player's id; then nothing for 1.2 s, then answered
// again; nothing taken, nothing begun, until the lockout is over. The
// controls: sends within the cast time get nothing.
func TestCastIntoItsRecoveryIsAnswered(t *testing.T) {
	c := newCaster(t)
	rock := minorHeal()
	rock.SpellID, rock.DisplayIndex, rock.CastTime, rock.Recast = 353, 8, 4*time.Second, 3*time.Second // Rockskin's 4 + 3: 7000 ms
	if !c.w.StartCast(c.sess, rock, c.me, c.at(0)) {
		t.Fatal("the cast did not begin")
	}
	c.sent()
	power := c.p.Power
	if c.w.StartCast(c.sess, rock, c.me, c.at(3500*time.Millisecond)) || len(c.sent()) != 0 {
		t.Error("a send within its cast time was answered")
	}
	if c.w.StartCast(c.sess, strike(), c.npcO, c.at(3900*time.Millisecond)) || len(c.sent()) != 0 {
		t.Error("another spell 0.1 s before the cast ended was answered")
	}
	// 4.1 s in, 2.9 s of the 7 left: the live game's line with the time left
	// rounded up (Heirloom petitions 2763/2764; none in it from board 686 to them)
	if c.w.StartCast(c.sess, rock, c.me, c.at(4100*time.Millisecond)) {
		t.Fatal("begun inside its own lockout")
	}
	msgs := c.sent()
	wantOps(t, msgs, protocol.OpcodeColoredChat, protocol.OpcodeCastingCombat)
	const live = "Recovery time for that ability has not been met. (3 seconds remaining)"
	line := append(append([]byte{0x7b, 0x0a, byte(len(live)), 0, 0, 0}, utf16le(live)...), 0xff, 0x3f, 0x3f)
	if !bytes.Equal(msgs[0], line) {
		t.Errorf("the line % X\n want the live game's % X", msgs[0], line)
	}
	if cloud := unhex(t, "b100d0a12414d0a1241400000000004a85c79e"); !bytes.Equal(msgs[1], cloud) {
		t.Errorf("the cloud % X, want % X", msgs[1], cloud)
	}
	for _, ms := range []int{4350, 4600, 5250} { // 1.2 s to the next answer (5.3 s)
		if c.w.StartCast(c.sess, rock, c.me, c.at(time.Duration(ms)*time.Millisecond)) || len(c.sent()) != 0 {
			t.Errorf("answered again at %d ms, within 1.2 s", ms)
		}
	}
	if c.w.StartCast(c.sess, rock, c.me, c.at(5400*time.Millisecond)) {
		t.Fatal("begun inside its own lockout")
	}
	msgs = c.sent()
	wantOps(t, msgs, protocol.OpcodeColoredChat, protocol.OpcodeCastingCombat)
	const second = "Recovery time for that ability has not been met. (2 seconds remaining)" // 1.6 s left
	line2 := append(append([]byte{0x7b, 0x0a, byte(len(second)), 0, 0, 0}, utf16le(second)...), 0xff, 0x3f, 0x3f)
	if !bytes.Equal(msgs[0], line2) {
		t.Errorf("the second line % X, want % X", msgs[0], line2)
	}
	if c.p.Power != power || len(c.p.Lockouts) != 1 {
		t.Errorf("an answer took power or locked: power %d -> %d, %d lockouts", power, c.p.Power, len(c.p.Lockouts))
	}
	c.tick(7000 * time.Millisecond) // the lockout's end
	c.sent()
	if !c.w.StartCast(c.sess, rock, c.me, c.at(7400*time.Millisecond)) {
		t.Error("refused after its lockout")
	}
}

// A strike lands as a hit of 26 + 8% of DEX 105 (34): 0x00DB from the
// caster, negative, and a 30 HP creature dies of it, the caster paid in XP:
// a level 20's worth to a level 23, the game's model (killexp.go: LevelExp(20)
// 24,696 x 0.85; the level 1 newCaster makes is grey to it, worth nothing).
func TestCastStrikeKills(t *testing.T) {
	c := newCaster(t)
	c.npc.Level = 20
	c.w.StartCast(c.sess, strike(), c.npcO, c.at(0))
	c.sent()
	c.tick(3400 * time.Millisecond)
	var hit []byte
	for _, m := range c.sent() {
		if opOfMsg(m) == protocol.OpcodeDamageIndication {
			hit = m
		}
	}
	// zigzag(-34) = 67 = 0x43
	if w := unhex(t, "db00d0a1241443982e3101"); !bytes.Equal(hit, w) {
		t.Errorf("0x00DB % X, want % X (-34)", hit, w)
	}
	if !c.npc.Dead || c.p.TotalXP != 20991 {
		t.Errorf("dead %v, XP %d, want 20991", c.npc.Dead, c.p.TotalXP)
	}
}

// What a buff adds, as Rockskin's did on the reference server (AC +150, max power
// +60, max HP +30) and as the stat channel then carries it; all of it gone
// when it wears off.
func TestCastBuffStats(t *testing.T) {
	c := newCaster(t)
	sp := CastSpell{SpellID: 900, DisplayIndex: 10, Scope: 1, Name: "Stoneskin", Icon: 0x727C44F8,
		CastTime: 4 * time.Second, Recast: 3 * time.Second, PowerCost: 120, Range: 30,
		Def: ParseSpellText("Target, Increase AC by 150, Max Power by 60, MaxHP by 30, HP by 30, 30min")}
	c.w.StartCast(c.sess, sp, c.me, c.at(0))
	c.tick(5400 * time.Millisecond)
	if c.p.MaxHPNow() != 566 || c.p.MaxPowerNow() != 1085 || c.p.StatNow(StatAC) != 150 || c.p.HP != 530 {
		t.Errorf("max HP %d, max power %d, AC %d, HP %d", c.p.MaxHPNow(), c.p.MaxPowerNow(), c.p.StatNow(StatAC), c.p.HP)
	}
	b := SerializeStatUpdate(c.p)
	if g := [3]uint32{binary.LittleEndian.Uint32(b[32:]), binary.LittleEndian.Uint32(b[40:]), binary.LittleEndian.Uint32(b[56:])}; g != [3]uint32{566, 1085, 150} {
		t.Errorf("stat channel max HP, max power, AC: %v", g)
	}
	// the base maximum is what the stamina gives (gear.go): this druid's
	// 514 by the live game's formula (the reference server, rounding STA/11 first,
	// sent 506), the buff's own 30 not in it
	if g := binary.LittleEndian.Uint32(b[148:]); g != 514 {
		t.Errorf("base max HP %d, want 514: the buff's hit points are not the base's", g)
	}
	c.tick(5400*time.Millisecond + 30*time.Minute)
	if c.p.MaxHPNow() != 536 || c.p.StatNow(StatAC) != 0 || c.p.HP > 536 {
		t.Errorf("worn off: max HP %d, AC %d, HP %d", c.p.MaxHPNow(), c.p.StatNow(StatAC), c.p.HP)
	}
}

// A self spell lands on the caster whatever was targeted: the reference server
// answered one sent with no target and one sent at a creature so, and the
// 0x00B1's target is the caster.
func TestCastSelfScope(t *testing.T) {
	for _, target := range []uint32{0xFFFFFFFF, 0x01312E98} {
		c := newCaster(t)
		sp := CastSpell{SpellID: 901, DisplayIndex: 9, Scope: 0, Name: "Insight", CastTime: 4 * time.Second, Recast: 3 * time.Second,
			PowerCost: 10, Range: 30, FX: 0xD17B032D, Def: ParseSpellText("Self, Increase WIS by 12, 30min")}
		if !c.w.StartCast(c.sess, sp, target, c.at(0)) {
			t.Fatalf("target %#x: not begun", target)
		}
		msgs := c.sent()
		if w := unhex(t, "b100d0a12414d0a1241400a00f00002d037bd1"); len(msgs) != 2 || !bytes.Equal(msgs[1], w) {
			t.Errorf("target %#x: %x, want Sandstorm's %x", target, msgs, w)
		}
		c.tick(5400 * time.Millisecond)
		if c.p.StatNow(StatWis) != 99 {
			t.Errorf("WIS %d", c.p.StatNow(StatWis))
		}
	}
}

// A movement buff makes the run speed 1.3 times (8.83 -> 11.48 on
// the reference server) by 0x00F8, and back when it wears off.
func TestCastSpeed(t *testing.T) {
	c := newCaster(t)
	sp := CastSpell{SpellID: 902, DisplayIndex: 3, Scope: 1, Name: "Wolf Spirit", CastTime: 2 * time.Second, Recast: time.Second,
		PowerCost: 30, Range: 30, Def: ParseSpellText("Target, Sow, 30min")}
	c.w.StartCast(c.sess, sp, c.me, c.at(0))
	c.sent()
	c.tick(3400 * time.Millisecond)
	speed := func() []float32 {
		var out []float32
		for _, m := range c.sent() {
			if opOfMsg(m) == protocol.OpcodePlayerSpeed {
				out = append(out, math.Float32frombits(binary.LittleEndian.Uint32(m[2:])))
			}
		}
		return out
	}
	if s := speed(); len(s) != 1 || s[0] < 11.48 || s[0] > 11.49 {
		t.Errorf("0x00F8 %v, want 11.48", s)
	}
	c.tick(3400*time.Millisecond + 30*time.Minute)
	if s := speed(); len(s) != 1 || s[0] != c.p.Speed {
		t.Errorf("worn off: 0x00F8 %v", s)
	}
}

// A player is made at the reference server's run speed, which the dump and the world
// entry's 0x00F8 carry, and Spirit of the Wolf makes it the reference server's
// 11.483333 to the bit (pcaps/ps2_sandstorm_cast_spells_and_autoattack.pcap:
// 0x410D5555 and 0x4137BBBB). The control is the 20 every player was made
// at until 2026-10-23.
func TestPlayerRunSpeedIsSandstorms(t *testing.T) {
	w := NewWorld()
	p := w.CreatePlayer(nil, &database.CharacterRecord{ServerID: 7, CharName: "Runner", Level: 50, TClass: 7, X: 100, Y: 54, Z: 100})
	if b := math.Float32bits(p.Speed); b != 0x410D5555 {
		t.Fatalf("run speed %v (%#x), want Sandstorm's 8.833333 (0x410D5555)", p.Speed, b)
	}
	if p.Speed == 20 {
		t.Fatal("the control: 20")
	}
	p.Effects = append(p.Effects, &ActiveEffect{Speed: true})
	if b := math.Float32bits(p.SpeedNow()); b != 0x4137BBBB {
		t.Errorf("under Spirit of the Wolf %v (%#x), want Sandstorm's 11.483333 (0x4137BBBB)", p.SpeedNow(), b)
	}
}

// The movement rate (the forum's 20 for running, 100 for Spirit of the Wolf
// and the most it can be): 20 is the run speed and 100 the reference server's Spirit of
// the Wolf to the bit, masteries between, nothing past 100. The control: the
// rate read as a speed, 100 five times 20, which this is not.
func TestMovementRate(t *testing.T) {
	w := NewWorld()
	p := w.CreatePlayer(nil, &database.CharacterRecord{ServerID: 8, CharName: "Mover", Level: 50, TClass: 7, X: 100, Y: 54, Z: 100})
	if r := p.MoveRate(); r != 20 || p.SpeedNow() != p.Speed {
		t.Fatalf("running: rate %d speed %v", r, p.SpeedNow())
	}
	p.MoveRateBonus = 40
	if r, s := p.MoveRate(), p.SpeedNow(); r != 60 || math.Abs(float64(s)-8.833333*1.15) > 1e-4 {
		t.Errorf("a mastery's 40: rate %d speed %v, want 60 and %v", r, s, 8.833333*1.15)
	}
	p.Effects = append(p.Effects, &ActiveEffect{Speed: true})
	if r, b := p.MoveRate(), math.Float32bits(p.SpeedNow()); r != 100 || b != 0x4137BBBB {
		t.Errorf("Spirit of the Wolf over a mastery: rate %d speed %#x, want 100 and 0x4137BBBB", r, b)
	}
	p.Effects = append(p.Effects, &ActiveEffect{Speed: true})
	p.MoveRateBonus = 500
	if r := p.MoveRate(); r != 100 {
		t.Errorf("two buffs and a big mastery: rate %d, want the most, 100", r)
	}
	if lit := p.Speed * float32(p.MoveRate()) / 20; lit == p.SpeedNow() {
		t.Error("the control: 100 read as five times the run")
	}
}

// Return Home lands as the caster's gate (the hook moves it, unlocked).
func TestCastGate(t *testing.T) {
	c := newCaster(t)
	sp := CastSpell{SpellID: 1623, DisplayIndex: 1, Scope: 0, Name: "Go Home", CastTime: 60 * time.Second, Recast: 5 * time.Second,
		PowerCost: 25, Range: 4.5, Def: ParseSpellText("Returns you to last bind point")}
	c.w.StartCast(c.sess, sp, 0xFFFFFFFF, c.at(0))
	if g := c.tick(60*time.Second + castLand - time.Millisecond); len(g) != 0 {
		t.Fatal("home before it landed")
	}
	if g := c.tick(60*time.Second + castLand); len(g) != 1 || g[0].p != c.p || g[0].sess != c.sess {
		t.Errorf("gates %+v", g)
	}
}

// A per-tick line with no duration ticks for 24 s.
func TestCastTickWithoutDuration(t *testing.T) {
	c := newCaster(t)
	sp := minorHeal()
	sp.Def = ParseSpellText("Group, Increase HP per tic by 10 ; Increase 10% based on CHA")
	sp.Scope = 2
	c.p.HP = 400
	c.w.StartCast(c.sess, sp, 0xFFFFFFFF, c.at(0))
	c.tick(3400 * time.Millisecond)
	if c.p.HP != 416 || len(c.p.Effects) != 1 || !c.p.Effects[0].Until.Equal(c.at(27400*time.Millisecond)) {
		t.Errorf("HP %d, effects %+v", c.p.HP, c.p.Effects)
	}
}

// With no visual recorded, the stand-in of the spell's kind.
func TestCastVisualStandIns(t *testing.T) {
	heal, hit, buff := minorHeal(), strike(), CastSpell{Def: ParseSpellText("Self, Increase WIS by 2, 30min")}
	heal.FX, hit.FX = 0, 0
	if heal.visual() != fxHeal || hit.visual() != fxDamage || buff.visual() != fxBuff {
		t.Errorf("%08X %08X %08X", heal.visual(), hit.visual(), buff.visual())
	}
}

// A death ends the cast and takes every spell's effect off.
func TestCastDeathClears(t *testing.T) {
	c := newCaster(t)
	c.w.StartCast(c.sess, minorHeal(), c.me, c.at(0))
	c.tick(3400 * time.Millisecond)
	c.w.mu.Lock()
	c.w.playerDiedLocked(nil, c.p, c.at(4*time.Second))
	c.w.mu.Unlock()
	if len(c.p.Effects) != 0 || len(c.p.Buffs) != 0 || c.p.Casting != nil {
		t.Errorf("after death: %+v %+v", c.p.Effects, c.p.Buffs)
	}
}

// The time left in the red line (Heirloom petitions 2763/2764): whole seconds rounded
// up, minutes and seconds from a minute on.
func TestRecoveryLeftWords(t *testing.T) {
	for _, c := range []struct {
		left time.Duration
		want string
	}{
		{0, "1 second remaining"},
		{300 * time.Millisecond, "1 second remaining"},
		{time.Second, "1 second remaining"},
		{33100 * time.Millisecond, "34 seconds remaining"},
		{59 * time.Second, "59 seconds remaining"},
		{60 * time.Second, "1 minute remaining"},
		{61 * time.Second, "1 minute 1 second remaining"},
		{124500 * time.Millisecond, "2 minutes 5 seconds remaining"},
		{10 * time.Minute, "10 minutes remaining"},
	} {
		if got := recoveryLeftWords(c.left); got != c.want {
			t.Errorf("%v: %q, want %q", c.left, got, c.want)
		}
	}
}

// An older lockout a newer one of the same spell on the same ability replaced
// goes without its 0x00CD 0: CLIENT keeps one lockout an ability (Msg00CD sets
// it by display index), so the old end would free the button while the new one
// runs. The newer one's end is told, once; another ability's end still is.
func TestAReplacedLockoutEndsSilently(t *testing.T) {
	c := newCaster(t)
	c.p.Lockouts = []castLockout{
		{spellID: 700, displayIndex: 3, until: c.at(1 * time.Second)}, // replaced
		{spellID: 800, displayIndex: 5, until: c.at(1 * time.Second)}, // its own
		{spellID: 700, displayIndex: 3, until: c.at(10 * time.Second)},
	}
	c.sent()
	c.tick(2 * time.Second)
	if got := cooldownsOf(c.sent()); len(got) != 1 || got[5] != 0 {
		t.Fatalf("at 2 s 0x00CD %v, want ability 5 freed alone", got)
	}
	if len(c.p.Lockouts) != 1 || c.p.Lockouts[0].spellID != 700 {
		t.Fatalf("lockouts left %+v, want the newer one", c.p.Lockouts)
	}
	c.tick(11 * time.Second)
	if got := c.sent(); len(got) != 1 || cooldownsOf(got)[3] != 0 {
		t.Fatalf("at 11 s sent %d, 0x00CD %v; want ability 3 freed once", len(got), cooldownsOf(got))
	}

	// two of the same spell over in one tick: told once
	c.p.Lockouts = []castLockout{
		{spellID: 700, displayIndex: 3, until: c.at(12 * time.Second)},
		{spellID: 700, displayIndex: 3, until: c.at(13 * time.Second)},
	}
	c.tick(14 * time.Second)
	if got := c.sent(); len(got) != 1 {
		t.Fatalf("two ends in a tick sent %d messages, want one 0x00CD", len(got))
	}
}
