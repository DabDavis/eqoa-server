package handlers

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// bindsKept is a bindStore that remembers what it was given.
type bindsKept map[uint32]database.BindRow

func (b bindsKept) SaveBind(id uint32, r database.BindRow) error {
	b[id] = r
	return nil
}

// said is the chat lines queued for the session (taken from a copy).
func said(tw *talkWorld) []string {
	var out []string
	for _, l := range heard(tw.t, tw.s) {
		out = append(out, l.text)
	}
	return out
}

// bindCasts is the 0x00B1s queued for the session (taken from a copy): the
// caster's and target's ids, the cast time and the visual.
func bindCasts(s *session.Session) [][4]uint32 {
	var out [][4]uint32
	for _, m := range s.Queue().PeekPending() {
		d := m.Data()
		if len(d) >= 19 && protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeCastingCombat {
			le := binary.LittleEndian
			out = append(out, [4]uint32{le.Uint32(d[2:]), le.Uint32(d[6:]), le.Uint32(d[11:]), le.Uint32(d[15:])})
		}
	}
	return out
}

// A spiritmaster asks "Would you like to be bound?" (the live game's), its one
// answer binds the player right in front of it, kept, with its cast of the bind's
// visual onto the player as the reference server's Zole did, and Return Home takes it
// there (F3 20261025-172313). The controls: Exit binds nothing, and before any
// bind Return Home goes where every login starts.
func TestASpiritmasterBinds(t *testing.T) {
	tw := newTalkWorld(t, 23594, 6304)
	tw.p.Y = 32.6
	tw.p.CharServerID = 44
	kept := bindsKept{}
	tw.h.binds = kept
	savi := &entity.NPC{ServerID: 101714, Name: "Spiritmaster Savi", SpawnX: 23594.3, SpawnY: 32.6, SpawnZ: 6300.9,
		SpawnFacing: float32(252) / 256 * 2 * math.Pi}
	id := tw.add(1, savi)
	ch := &CharacterHandler{gameWorld: tw.w}

	// before: home is the login spawn, beside Vaal
	ch.gatePlayer(tw.s, tw.p)
	vx, _, _, _ := teleported(tw.s)
	tw.s.Queue().GetPending()
	if want := teleDests[loginSpawnDest].X + loginSpawnOffset; math.Abs(float64(vx-want)) > 0.1 {
		t.Fatalf("the control: Return Home before a bind went to x %.1f, want the login spawn's %.1f", vx, want)
	}
	tw.w.UpdatePosition(tw.p.ServerID, 23594, 32.6, 6304, 0) // back at Savi's

	tw.talk(id)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Yes, bind me."}) {
		t.Fatalf("Spiritmaster Savi offered %q, want the live game's one answer", got)
	}
	tw.pick(id, 1) // the client's Exit, after the one answer
	if _, bound := tw.w.BindOf(tw.p.ServerID); bound || len(kept) != 0 {
		t.Fatal("the control: Exit bound the player")
	}
	if cast := bindCasts(tw.s); len(cast) != 0 {
		t.Fatalf("the control: Exit played the bind's visual %v", cast)
	}
	tw.s.SetPlayerObjectID(500000001)
	tw.talk(id)
	tw.s.Queue().GetPending()
	tw.pick(id, 0)
	if cast := bindCasts(tw.s); len(cast) != 1 || cast[0] != [4]uint32{id, tw.s.PlayerObjectID(), 3000, bindVisual} {
		t.Fatalf("Yes cast %v; want Savi's 0x00B1 onto the player, 3000 ms, 0x08F3B955", cast)
	}
	b, bound := tw.w.BindOf(tw.p.ServerID)
	if !bound {
		t.Fatal("Yes did not bind the player")
	}
	if d := math.Hypot(float64(b.X-savi.SpawnX), float64(b.Z-savi.SpawnZ)); math.Abs(d-bindReach) > 0.01 {
		t.Errorf("bound %.2f from Savi, want %.1f in front of her", d, bindReach)
	}
	h := float64(savi.SpawnFacing)
	if dx, dz := float64(b.X-savi.SpawnX), float64(b.Z-savi.SpawnZ); dx*math.Sin(h)+dz*math.Cos(h) < 2.9 {
		t.Errorf("bound at (%.1f, %.1f), not in front of Savi (heading %.2f)", b.X, b.Z, h)
	}
	if r, ok := kept[44]; !ok || r.Spiritmaster != "Spiritmaster Savi" || r.X != b.X || r.Z != b.Z {
		t.Errorf("kept %+v (%v), want the bind under character 44", r, ok)
	}
	if got := said(tw); !slices.Contains(got, "Spiritmaster Savi: "+boundLine) {
		t.Errorf("Savi said %q", got)
	}
	tw.s.Queue().GetPending()
	ch.gatePlayer(tw.s, tw.p)
	if x, z, w, ok := teleported(tw.s); !ok || x != b.X || z != b.Z || w != 0 {
		t.Errorf("Return Home went to (%.1f, %.1f) world %d (%v), want the bind point (%.1f, %.1f)", x, z, w, ok, b.X, b.Z)
	}
}

// A bind point the session's game cannot load, or no place to stand, is
// passed over for the login spawn (homeOf).
func TestAnUnusableBindIsPassedOver(t *testing.T) {
	tw := newTalkWorld(t, 23594, 6304)
	tw.w.SetBind(tw.p.ServerID, entity.Bind{Set: true, World: 8, X: 1125, Y: -62.2, Z: 1143.7, By: "Spiritmaster Far"})
	x, _, _, world, _, ok := homeOf(tw.w, tw.s, tw.p.ServerID)
	if want := teleDests[loginSpawnDest].X + loginSpawnOffset; !ok || world != 0 || x != want {
		t.Errorf("a bind in world 8 for the disc's six: home (%.1f) world %d, want the login spawn", x, world)
	}
	tw.w.SetBind(tw.p.ServerID, entity.Bind{Set: true, World: 0, X: 23597, Y: 32.6, Z: 6300, By: "Spiritmaster Savi"})
	if x, _, _, world, _, ok := homeOf(tw.w, tw.s, tw.p.ServerID); !ok || world != 0 || x != 23597 {
		t.Errorf("the control: a good bind gave home x %.1f world %d", x, world)
	}
}

// Waysender Brindel sends a player of level 55 or more to Lavastorm's
// outpost (world 3), asked as Yes or No, and tells anyone below that they
// are too weak (F3 20261025-173746). The control: No sends nobody.
func TestBrindelSendsTheStrongToLavastorm(t *testing.T) {
	tw := newTalkWorld(t, 24300, 6563)
	brindel := tw.add(1, &entity.NPC{ServerID: 106277, Name: "Waysender Brindel", SpawnX: 24300.9, SpawnY: 54.1, SpawnZ: 6566.5})
	tw.w.NPCs[900] = &entity.NPC{ServerID: 900, Name: "Explorer Springa", World: 3, SpawnX: 7908, SpawnY: 75, SpawnZ: 5925}

	tw.p.Level = 30
	tw.talk(brindel)
	var box string
	for _, m := range tw.s.Queue().GetPending() {
		if d := m.Data(); len(d) > 6 && protocol.GameOpcode(d[0])|protocol.GameOpcode(d[1])<<8 == protocol.OpcodeDialogueBox {
			box = wideText(d[6:])
		}
	}
	if !strings.Contains(box, "too weak") || !strings.Contains(box, "Lavastorm") {
		t.Fatalf("a level 30 was told %q, want too weak for Lavastorm", box)
	}
	tw.pick(brindel, 0)
	if _, _, _, moved := teleported(tw.s); moved {
		t.Fatal("a level 30 was sent to Lavastorm")
	}

	tw.p.Level = 55
	tw.talk(brindel)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Yes", "No"}) {
		t.Fatalf("a level 55 was offered %q, want Yes and No", got)
	}
	tw.pick(brindel, 1)
	if _, _, _, moved := teleported(tw.s); moved {
		t.Fatal("the control: No sent the player")
	}
	tw.talk(brindel)
	tw.s.Queue().GetPending()
	tw.pick(brindel, 0)
	x, z, world, moved := teleported(tw.s)
	if d := math.Hypot(float64(x-7908), float64(z-5925)); !moved || world != 3 || math.Abs(d-bindReach) > 0.01 {
		t.Errorf("Yes sent the player to (%.1f, %.1f) world %d (%v), want Lavastorm's outpost, %.0f from Explorer Springa (7908, 5925) in world 3",
			x, z, world, moved, bindReach)
	}
	if got := said(tw); !slices.Contains(got, "Waysender Brindel: Very well.") {
		t.Errorf("Brindel said %q", got)
	}
	if tw.p.World != 3 {
		t.Errorf("the server filed the player in world %d, want 3", tw.p.World)
	}
}

// Waysender Ti`Thox lists Freeport and Grobb with their fees and takes the
// fee from a player who has it; one who has not is told the price and stays.
func TestATripCostsItsFee(t *testing.T) {
	tw := newTalkWorld(t, 25027, 8910)
	tw.p.Y = 0.6
	thox := tw.add(1, &entity.NPC{ServerID: 2616, Name: "Waysender Ti`Thox", SpawnX: 25027.5, SpawnY: 0.6, SpawnZ: 8913.3})
	tw.w.NPCs[695] = &entity.NPC{ServerID: 695, Name: "Waysender Abodai", SpawnX: 25405.4, SpawnY: 54.1, SpawnZ: 15781}
	tw.w.NPCs[101655] = &entity.NPC{ServerID: 101655, Name: "Waysender Zapgit", SpawnX: 25436.3, SpawnY: 63.8, SpawnZ: 31347.3}
	tw.h.spend = func(_ *session.Session, p *entity.Player, n int) bool {
		if n > p.Tunar {
			return false
		}
		p.Tunar -= n
		return true
	}

	tw.p.Tunar = 50
	tw.talk(thox)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Freeport (100 tunar)", "Grobb (225 tunar)"}) {
		t.Fatalf("Ti`Thox offered %q", got)
	}
	tw.pick(thox, 0)
	if _, _, _, moved := teleported(tw.s); moved || tw.p.Tunar != 50 {
		t.Fatalf("a player with 50 tunar was sent (tunar now %d)", tw.p.Tunar)
	}

	tw.p.Tunar = 500
	tw.talk(thox)
	tw.s.Queue().GetPending()
	tw.pick(thox, 0)
	if x, z, _, moved := teleported(tw.s); !moved || math.Abs(math.Hypot(float64(x-25405.4), float64(z-15781))-bindReach) > 0.01 {
		t.Errorf("Freeport: sent to (%.1f, %.1f) (%v), want just in front of Abodai", x, z, moved)
	}
	if tw.p.Tunar != 400 {
		t.Errorf("tunar %d after the trip, want 400", tw.p.Tunar)
	}
}

func TestCadaverGlovesWaysenderRoundTrip(t *testing.T) {
	tw := newTalkWorld(t, 23796, 6387)
	tw.p.Y, tw.p.Level, tw.p.Tunar = 0, 7, 200
	tw.h.spend = func(_ *session.Session, p *entity.Player, fee int) bool {
		if fee > p.Tunar {
			return false
		}
		p.Tunar -= fee
		return true
	}
	glowbap := &entity.NPC{ServerID: 106240, Name: "Waysender Glowbap", SpawnX: 23796, SpawnZ: 6390}
	abodai := &entity.NPC{ServerID: 695, Name: "Waysender Abodai", SpawnX: 25405.4, SpawnY: 54.1, SpawnZ: 15781}
	glowbapID := tw.add(1, glowbap)
	tw.w.NPCs[abodai.ServerID] = abodai
	tw.w.NPCs[1] = &entity.NPC{ServerID: 1, Name: "Waysender Windfoot", SpawnX: 18300, SpawnZ: 11300}
	tw.w.NPCs[2] = &entity.NPC{ServerID: 2, Name: "Waysender Ilganis", SpawnX: 4810, SpawnZ: 21480}
	tw.w.NPCs[3] = &entity.NPC{ServerID: 3, Name: "Waysender Ti`Thox", SpawnX: 25027, SpawnZ: 8913}

	tw.talk(glowbapID)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Rivervale", "Highbourne", "Freeport (100 tunar)"}) {
		t.Fatalf("Glowbap offered %q", got)
	}
	tw.s.Queue().GetPending()
	tw.pick(glowbapID, 2)
	if x, z, world, moved := teleported(tw.s); !moved || world != 0 ||
		math.Abs(math.Hypot(float64(x-abodai.SpawnX), float64(z-abodai.SpawnZ))-bindReach) > 0.01 || tw.p.Tunar != 100 {
		t.Fatalf("Freeport: sent to (%.1f, %.1f) world %d (%v), tunar %d; want Abodai and 100 tunar", x, z, world, moved, tw.p.Tunar)
	}

	tw.s.Queue().GetPending()
	abodaiID := tw.add(2, abodai)
	tw.talk(abodaiID)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Neriak (100 tunar)", "Klik'Anon (100 tunar)"}) {
		t.Fatalf("Abodai offered %q", got)
	}
	tw.s.Queue().GetPending()
	tw.pick(abodaiID, 1)
	if x, z, world, moved := teleported(tw.s); !moved || world != 0 ||
		math.Abs(math.Hypot(float64(x-glowbap.SpawnX), float64(z-glowbap.SpawnZ))-bindReach) > 0.01 || tw.p.Tunar != 0 {
		t.Fatalf("Klik'Anon: sent to (%.1f, %.1f) world %d (%v), tunar %d; want Glowbap and 0 tunar", x, z, world, moved, tw.p.Tunar)
	}
}

// A new box replaces the old one: a spiritmaster's question left open, then
// a coachman's list, and the pick goes to the coachman's list.
func TestANewBoxReplacesTheOld(t *testing.T) {
	tw := newTalkWorld(t, 25274, 15716)
	savi := tw.add(1, &entity.NPC{ServerID: 1, Name: "Spiritmaster Imaryn", SpawnX: 25275, SpawnY: 57.8, SpawnZ: 15717})
	ronks := tw.add(2, &entity.NPC{ServerID: 2, Name: "Coachman Ronks", SpawnX: 25273.7, SpawnY: 54.1, SpawnZ: 15719.1})
	tw.w.NPCs[3] = &entity.NPC{ServerID: 3, Name: "Coachman Huff", SpawnX: 18334.8, SpawnY: 54, SpawnZ: 11357.8}
	tw.talk(savi)
	tw.talk(ronks)
	tw.s.Queue().GetPending()
	tw.pick(ronks, 0)
	if x, _, _, moved := teleported(tw.s); !moved || x != 18334.8 {
		t.Errorf("the pick went to the spiritmaster's question, not to Rivervale (moved %v to x %.1f)", moved, x)
	}
	if _, bound := tw.w.BindOf(tw.p.ServerID); bound {
		t.Error("the coach's pick bound the player")
	}
}

// A sparring dummy asks its level, then its element, and is set to them
// (F3 20261025-174503). The control: a Training Dummy says nothing.
func TestASparringDummyAsksLevelAndElement(t *testing.T) {
	tw := newTalkWorld(t, 25362, 15716)
	spar := &entity.NPC{ServerID: 7001, Name: "Sparring Dummy", Level: 10, SpawnX: 25362, SpawnY: 54.1, SpawnZ: 15719,
		Dummy: entity.SparringDummy}
	id := tw.add(1, spar)
	tw.talk(id)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Level 10", "Level 20", "Level 30", "Level 40", "Level 50", "More..."}) {
		t.Fatalf("its first question offered %q", got)
	}
	tw.pick(id, 3)
	if got := optionBox(t, tw.s); !slices.Equal(got, []string{"Fire", "Cold", "Lightning", "Arcane", "Poison", "Disease"}) {
		t.Fatalf("its second question offered %q", got)
	}
	tw.pick(id, 1)
	if spar.Level != 40 || spar.SparElement != 1 {
		t.Errorf("set to level %d, element %d; want 40 and cold (1)", spar.Level, spar.SparElement)
	}
	if got := said(tw); !slices.Contains(got, "Sparring Dummy: Level 40, cold. Strike me when you are ready.") {
		t.Errorf("it said %q", got)
	}
	tw.s.Queue().GetPending()
	td := tw.add(2, &entity.NPC{ServerID: 7002, Name: "Training Dummy Lv50", Level: 50, SpawnX: 25365.9, SpawnY: 54.1, SpawnZ: 15716.5,
		Dummy: entity.TrainingDummy})
	tw.talk(td)
	if got := opcodes(tw.s); len(got) != 0 {
		t.Errorf("the control: a Training Dummy answered %v", got)
	}
}

// Every level of a sparring dummy can be picked, the 65 and 70 of 2026-11-28
// too: on CLIENT's box of six past "More...", whose last box's "More..." goes
// back to the first, and in one box on a client that shows them all. A number
// past a box's answers sets nothing.
func TestEverySparringLevelCanBePicked(t *testing.T) {
	first := []string{"Level 10", "Level 20", "Level 30", "Level 40", "Level 50", "More..."}
	second := []string{"Level 60", "Level 65", "Level 70", "More..."}
	all := []string{"Level 10", "Level 20", "Level 30", "Level 40", "Level 50", "Level 60", "Level 65", "Level 70"}
	sevens := []string{"Level 10", "Level 20", "Level 30", "Level 40", "Level 50", "Level 60", "More..."}
	for _, tt := range []struct {
		name  string
		room  int        // what the client said it shows; 0 a PS2, which says nothing
		boxes [][]string // each box in turn, the picks between them
		picks []byte
		level int // the level its element then sets; 0 none
	}{
		{"PS2, 10", 0, [][]string{first}, []byte{0}, 10},
		{"PS2, 50", 0, [][]string{first}, []byte{4}, 50},
		{"PS2, 60", 0, [][]string{first, second}, []byte{5, 0}, 60},
		{"PS2, 65", 0, [][]string{first, second}, []byte{5, 1}, 65},
		{"PS2, 70", 0, [][]string{first, second}, []byte{5, 2}, 70},
		{"PS2, round to 20", 0, [][]string{first, second, first}, []byte{5, 3, 1}, 20},
		{"PS2, past the second box", 0, [][]string{first, second}, []byte{5, 4}, 0},
		{"seven answers, 70", 7, [][]string{sevens, {"Level 65", "Level 70", "More..."}}, []byte{6, 1}, 70},
		{"eight answers, 65", 8, [][]string{all}, []byte{6}, 65},
		{"the most answers, 70", session.MaxDialogRoom, [][]string{all}, []byte{7}, 70},
		{"the most answers, past the box", session.MaxDialogRoom, [][]string{all}, []byte{8}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tw := newTalkWorld(t, 25362, 15716)
			if tt.room != 0 {
				tw.s.SetDialogRoom(tt.room)
			}
			spar := &entity.NPC{ServerID: 7001, Name: "Sparring Dummy", Level: 1, SpawnX: 25362, SpawnY: 54.1, SpawnZ: 15719,
				Dummy: entity.SparringDummy}
			id := tw.add(1, spar)
			tw.talk(id)
			for i, want := range tt.boxes {
				if got := optionBox(t, tw.s); !slices.Equal(got, want) {
					t.Fatalf("box %d offered %q, want %q", i+1, got, want)
				}
				tw.pick(id, tt.picks[i])
			}
			if tt.level == 0 {
				if spar.Level != 1 || tw.p.PendingSpar.Asked != 0 {
					t.Errorf("a number past the box: level %d, question %d open; want 1 and none", spar.Level, tw.p.PendingSpar.Asked)
				}
				return
			}
			if got := optionBox(t, tw.s); len(got) != len(entity.SparElements) || got[0] != "Fire" {
				t.Fatalf("after the level it offered %q, want the elements", got)
			}
			tw.pick(id, 0)
			if spar.Level != tt.level || spar.MaxHP != entity.NPCMaxHP(tt.level) {
				t.Errorf("set to level %d with %d hit points, want %d with %d", spar.Level, spar.MaxHP, tt.level, entity.NPCMaxHP(tt.level))
			}
		})
	}
}
