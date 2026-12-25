package handlers

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The wizard's teleports, cast end to end (0x0032 from the bar, the cast system, the travel hook, the teleport to
// each client) over the rows a shard has for them. The owner, 2026-12-25: a merchant's gate moves its caster alone,
// a Relocation mastery's portal the group, and every escape and evacuation the group (petition 7004: Commons Escape
// moved its caster alone, as its seeded row said).

// wizardTeleport is one of them, by its spellpattern id: whom the owner says it moves.
type wizardTeleport struct {
	id    int
	name  string
	group bool
}

var wizardTeleports = []wizardTeleport{
	// the merchants' gates
	{700157, "Nerius Gate", false}, {700168, "Baga Gate", false}, {700266, "Sslathis Gate", false},
	{700310, "Melton Gate", false}, {700365, "Commons Gate", false}, {700437, "North Ro Gate", false},
	{700502, "Kelinar's Gate", false}, {700727, "Odus gate", false},
	// the merchants' three 20-yard portals (the owner, 2026-12-25: the caster alone)
	{700669, "Rathe Mountains Portal", false}, {700733, "Stonebrunt Portal", false}, {901755, "Barrens Coast Portal", false},
	// every escape and evacuation
	{700364, "Commons Escape", true}, {901653, "Nerius Escape", true}, {901672, "Sslathis Escape", true},
	{901714, "Kelinar's Escape", true}, {901743, "Odus Escape", true}, {700284, "Freeport Evacuation", true},
	{700415, "Melton Evacuation", true}, {700554, "Highpass Evacuation", true},
	// the Relocation masteries' portals
	{901684, "Sslathis Portal", true}, {901696, "Desert Hate Portal", true}, {901709, "Wymondham Portal", true},
	{901720, "Zentar's Keep Portal", true}, {901719, "Cazic Thule Portal", true},
	{901739, "Stonewatcher's Portal", true}, {901774, "Theatre Bizarre Portal", true},
}

// commonsEscapeTakesTheGroup is the row's change for the owner's word, as the shards' data script writes it.
const commonsEscapeTakesTheGroup = `UPDATE spellgates SET kind = 'group', radius = 30 WHERE spell = 'commons escape'`

type wizMember struct {
	sess *session.Session
	p    *entity.Player
}

type wizScene struct {
	t     *testing.T
	c     *chatWorld
	db    *database.SQLiteDB
	book  *database.SpellbookStore
	reg   *Registry
	wiz   wizMember
	ids   int
	gates map[string]database.SpellGate
}

// wizX, wizZ is where the wizard casts from.
const wizX, wizZ float32 = 25000, 16000

// wizardBook is a database with the rows (commonsEscapeTakesTheGroup applied when fixed) and the wizard's
// character; a scene of its own world is made over it for each cast (scene).
type wizardBook struct {
	db    *database.SQLiteDB
	store *database.SQLiteCharacterStore
	id    int
}

func newWizardBook(t *testing.T, fixed bool) wizardBook {
	t.Helper()
	db, err := database.NewSQLite(t.TempDir() + "/wizard.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	raw, err := os.ReadFile("testdata/wizard_teleports.sql")
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "INSERT INTO ") {
			stmts = append(stmts, line)
		}
	}
	if fixed {
		stmts = append(stmts, commonsEscapeTakesTheGroup)
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%v: %s", err, q)
		}
	}
	store := database.NewSQLiteCharacterStore(db)
	rec := &database.CharacterRecord{CharName: "Wizard", AccountID: 1}
	if err := store.Create(rec); err != nil {
		t.Fatal(err)
	}
	return wizardBook{db: db, store: store, id: int(rec.ServerID)}
}

// scene is a fresh World with the wizard in it, its book and masteries empty.
func (b wizardBook) scene(t *testing.T) *wizScene {
	t.Helper()
	db, store := b.db, b.store
	for _, q := range []string{`DELETE FROM spells`, `DELETE FROM charcms`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	c := newChatWorld(t)
	s := &wizScene{t: t, c: c, db: db, book: database.NewSpellbookStore(db), reg: NewRegistry(), ids: b.id}
	s.wiz = s.join("Wizard", 0)
	s.wiz.p.Class = 13

	NewSpellbookHandler(c.gw, s.book).RegisterHandlers(s.reg)
	cm := NewClassMasteryHandler(c.sm)
	cm.SetGameWorld(c.gw)
	cm.SetStore(store)
	cm.SetSpellbook(s.book)
	cm.RegisterHandlers(s.reg)
	NewWorldLoadHandler(c.gw).RegisterHandlers(s.reg)
	ch := NewCharacterHandler(store, c.sm, nil, s.book)
	ch.SetGameWorld(c.gw)
	c.gw.OnTravel(ch.travelPlayer)
	if _, err := c.gw.LoadSpellGates(db); err != nil {
		t.Fatal(err)
	}
	if _, err := c.gw.LoadCMCatalog(db); err != nil {
		t.Fatal(err)
	}
	rows, _, err := db.SpellGates()
	if err != nil {
		t.Fatal(err)
	}
	s.gates = rows
	return s
}

// join stands a level 60 player east yards of the wizard.
func (s *wizScene) join(name string, east float32) wizMember {
	s.t.Helper()
	sess, p := s.c.join(s.ids, name, wizX+east, wizZ, 0)
	s.ids++
	p.Level, p.HP, p.MaxHP, p.Power, p.MaxPower = 60, 4000, 4000, 4000, 4000
	return wizMember{sess, p}
}

// group forms a plain group of the wizard and members (at most three).
func (s *wizScene) group(members ...wizMember) {
	s.t.Helper()
	gw := s.c.gw
	for _, m := range members {
		gw.GroupInvite(s.wiz.sess, gw.IDSeenBy(s.wiz.sess, m.p))
		gw.GroupAccept(m.sess, gw.IDSeenBy(m.sess, s.wiz.p))
	}
	if n := len(gw.GroupMembers(s.wiz.p)); n != len(members)+1 {
		s.t.Fatalf("a group of %d, want %d", n, len(members)+1)
	}
}

// send runs a client's message through its handler.
func (s *wizScene) send(sess *session.Session, op protocol.GameOpcode, write func(*buffer.Writer)) {
	s.t.Helper()
	msg := protocol.NewMessage(protocol.MessageTypeReliable, op)
	if write != nil {
		msg.SetData(build(op, 16, write)[2:])
	}
	fn, ok := s.reg.Get(op)
	if !ok {
		s.t.Fatalf("no handler for 0x%04X", uint16(op))
	}
	if err := fn(sess, msg); err != nil {
		s.t.Fatal(err)
	}
}

// learn puts a spell into the wizard's book and onto bar slot.
func (s *wizScene) learn(id, slot int) {
	s.t.Helper()
	if _, err := s.db.Exec(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide)
		VALUES (?, ?, ?, 1, ?, 0, -1)`, s.wiz.p.CharServerID, id, slot, slot); err != nil {
		s.t.Fatal(err)
	}
}

// cast presses bar slot (0x0032) and runs the world past the spell's cast time.
func (s *wizScene) cast(slot, id int) {
	s.t.Helper()
	var seconds int
	if err := s.db.QueryRow(`SELECT casttime FROM spellpattern WHERE spellid = ?`, id).Scan(&seconds); err != nil {
		s.t.Fatal(err)
	}
	s.send(s.wiz.sess, protocol.OpcodeUseSkill, func(w *buffer.Writer) {
		w.WriteUint32(0)
		w.WriteByte(byte(slot))
		w.WriteUint32(0)
	})
	s.c.gw.Tick(time.Now().Add(time.Duration(seconds)*time.Second + time.Second))
}

// check casts and says who moved: those in moved were each sent a teleport (0x00B2) to the spell's place and stand
// there in the World; those in stayed were sent none and stand where they stood.
func (s *wizScene) check(slot, id int, name string, moved, stayed map[string]wizMember) {
	s.t.Helper()
	g, ok := s.gates[database.SpellGateKey(name)]
	if !ok {
		s.t.Fatalf("no spellgates row for %s", name)
	}
	type at struct {
		x, z  float32
		world uint8
	}
	before := map[string]at{}
	for who, m := range stayed {
		before[who] = at{m.p.X, m.p.Z, m.p.World}
	}
	for _, set := range []map[string]wizMember{moved, stayed} {
		for _, m := range set {
			m.sess.Queue().GetPending()
		}
	}
	s.cast(slot, id)
	for who, m := range moved {
		x, z, world, told := teleported(m.sess)
		p, _ := s.c.gw.PlayerSnapshot(m.p.ServerID)
		if !told || x != g.X || z != g.Z || world != g.World || p.X != g.X || p.Z != g.Z || p.World != g.World {
			s.t.Errorf("%s: %s not moved: teleport %v (%.1f, %.1f) world %d; stands (%.1f, %.1f) world %d; want (%.1f, %.1f) world %d",
				name, who, told, x, z, world, p.X, p.Z, p.World, g.X, g.Z, g.World)
		}
	}
	for who, m := range stayed {
		_, _, _, told := teleported(m.sess)
		p, _ := s.c.gw.PlayerSnapshot(m.p.ServerID)
		if b := before[who]; told || p.X != b.x || p.Z != b.z || p.World != b.world {
			s.t.Errorf("%s: %s moved (teleport sent %v), stands (%.1f, %.1f) world %d", name, who, told, p.X, p.Z, p.World)
		}
	}
}

// Every wizard gate, escape, evacuation and Relocation portal, cast by a grouped wizard with a member 3 yards off and
// one 18 off, and an ungrouped stranger beside them: a merchant's gate takes the wizard alone; the rest take the
// group, never the stranger.
func TestWizardTeleportsTakeTheGroupOrTheCaster(t *testing.T) {
	b := newWizardBook(t, true)
	for _, sp := range wizardTeleports {
		t.Run(sp.name, func(t *testing.T) {
			s := b.scene(t)
			near, mid := s.join("Near", 3), s.join("Mid", 18)
			s.group(near, mid)
			stranger := s.join("Stranger", 3)
			s.learn(sp.id, 1)
			moved := map[string]wizMember{"the wizard": s.wiz}
			stayed := map[string]wizMember{"the stranger": stranger}
			for who, m := range map[string]wizMember{"the member 3 off": near, "the member 18 off": mid} {
				if sp.group {
					moved[who] = m
				} else {
					stayed[who] = m
				}
			}
			s.check(1, sp.id, sp.name, moved, stayed)
		})
	}
}

// The spellgates row says whom a teleport takes, not the spell's record: Commons Escape's record is a group spell's
// (scope 2, radius 30), and under its seeded self row it left the group behind (petition 7004).
func TestTheGateRowSaysWhomNotTheSpellsRecord(t *testing.T) {
	s := newWizardBook(t, false).scene(t)
	near := s.join("Near", 3)
	s.group(near)
	s.learn(700364, 1)
	s.check(1, 700364, "Commons Escape", map[string]wizMember{"the wizard": s.wiz}, map[string]wizMember{"the member": near})
}

// A wizard with the merchant's Sslathis Gate goes alone; with Marshy Relocation bought in the mastery window (0x1401)
// the gate leaves its book for Sslathis Portal, which, memorized (0x0033) and cast, takes the group.
func TestRelocationMasteryTurnsTheGateIntoAGroupPortal(t *testing.T) {
	s := newWizardBook(t, true).scene(t)
	near, mid := s.join("Near", 3), s.join("Mid", 18)
	s.group(near, mid)
	s.learn(700266, 1)
	s.check(1, 700266, "Sslathis Gate", map[string]wizMember{"the wizard": s.wiz},
		map[string]wizMember{"the member 3 off": near, "the member 18 off": mid})

	// back to the group, the clients loaded
	if _, _, ok := s.c.gw.PlaceRespawn(s.wiz.p.ServerID, wizX, 50, wizZ, 0); !ok {
		t.Fatal("the wizard did not come back")
	}
	s.send(s.wiz.sess, protocol.OpcodeEnableChannel, nil)

	s.send(s.wiz.sess, protocol.OpcodeClassMastery, func(w *buffer.Writer) {
		w.WriteByte(cmBuy)
		w.WriteUint32(1)
		w.WriteUint32(900805)
	})
	book, err := s.book.GetCharacterSpells(s.wiz.p.CharServerID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int
	index := -1
	for _, e := range book {
		ids = append(ids, e.Pattern.SpellID)
		if e.Pattern.SpellID == 901684 {
			index = e.AddedOrder
		}
	}
	if !slices.Equal(ids, []int{901684}) {
		t.Fatalf("the book after Marshy Relocation: %v, want Sslathis Portal alone", ids)
	}
	s.send(s.wiz.sess, protocol.OpcodeAddSkillToBar, func(w *buffer.Writer) {
		w.WriteUint32(2)
		w.WriteByte(byte(index))
		w.WriteByte(2)
	})
	s.check(2, 901684, "Sslathis Portal",
		map[string]wizMember{"the wizard": s.wiz, "the member 3 off": near, "the member 18 off": mid}, nil)
}

// Who of the group goes: a member (of a raid, any of its groups) within the spell's radius of the caster as it lands
// (a portal's 30, an escape's and an evacuation's 20: entity.EscapeRadius), alive, in its world and not still loading one.
func TestWhomAWizardsGroupTeleportTakes(t *testing.T) {
	b := newWizardBook(t, true)
	for _, tc := range []struct {
		name string
		id   int
		edge bool // the member 25 off goes
	}{
		{"Sslathis Portal", 901684, true},
		{"Commons Escape", 700364, false}, // 25 off: past an escape's 20, though its row says 30
		{"Highpass Evacuation", 700554, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := b.scene(t)
			near := s.join("Near", 3)
			s.group(near)
			edge, far := s.join("Edge", 4), s.join("Far", 5)
			dead, elsewhere := s.join("Dead", 6), s.join("Elsewhere", 7)
			loading, loaded := s.join("Loading", 8), s.join("Loaded", 9)
			// past four it is a raid: the wizard's flag asks those round it
			s.c.gw.RaidCall(s.wiz.sess)
			for _, m := range []wizMember{edge, far, dead, elsewhere, loading, loaded} {
				s.c.gw.GroupAccept(m.sess, s.c.gw.IDSeenBy(m.sess, s.wiz.p))
			}
			if n := len(s.c.gw.GroupMembers(s.wiz.p)); n != 8 {
				t.Fatalf("a raid of %d, want 8", n)
			}
			stranger := s.join("Stranger", 3)
			edge.p.X = wizX + 25
			far.p.X = wizX + 45
			dead.p.HP, dead.p.DiedAt = 0, time.Now()
			elsewhere.p.World = 1
			loading.sess.HoldStateChannels(time.Minute)
			loaded.sess.HoldStateChannels(time.Minute)
			s.send(loaded.sess, protocol.OpcodeEnableChannel, nil) // its client has finished loading (0x0049)
			s.learn(tc.id, 1)

			moved := map[string]wizMember{"the wizard": s.wiz, "the member 3 off": near, "the member who had loaded": loaded}
			stayed := map[string]wizMember{"the member 45 off": far, "the dead member": dead,
				"the member in another world": elsewhere, "the member still loading": loading, "the stranger": stranger}
			if tc.edge {
				moved["the member 25 off"] = edge
			} else {
				stayed["the member 25 off"] = edge
			}
			s.check(1, tc.id, tc.name, moved, stayed)
		})
	}
}
