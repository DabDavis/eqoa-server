package entity

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// NPC class templates (classtemplate.go) over a real database: the seeded
// templates, the spells their abilities pick from, npctemplate rows a GM
// writes, and a world with the NPCs loaded from it, fighting players.

const (
	fxLifeTap   = 0x0A0A0A01
	fxSiphon    = 0x0A0A0A02
	fxFireStorm = 0x0A0A0A03
	fxGaze      = 0x0A0A0A04
	fxExplode   = 0x0A0A0A05
	fxPhoenix   = 0x0A0A0A06
	fxShock     = 0x0A0A0A07
	fxHealing   = 0x0A0A0A08
	fxFireBolt  = 0x0A0A0A09
)

type templateRig struct {
	t     *testing.T
	db    *database.SQLiteDB
	w     *World
	mgr   *session.Manager
	t0    time.Time
	npcID map[string]EntityID
	next  uint32
}

func newTemplateRig(t *testing.T) *templateRig {
	t.Helper()
	db, err := database.NewSQLite(t.TempDir() + "/templates.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// the game's own spells, as this server keeps them (spellpattern's cast
	// and recast in seconds, range 16880: 30)
	type sp struct {
		id, level, cast, recast int
		name, line              string
		fx                      uint32
		class                   int
	}
	for _, s := range []sp{
		{880, 3, 2, 2, "Life Tap", "Target, Decrease Drain HP by 10", fxLifeTap, 11},
		{903, 16, 2, 3, "Siphon Life", "Target, Drain HP by 30 and gives to self", fxSiphon, 11},
		{1638, 18, 2, 3, "Plague Bolt", "Target, Decrease Hitpoints by 90", 0, 11}, // a nuke: no tap
		{700145, 16, 2, 3, "Fire Storm", "Target, Decrease Hitpoints by 82, aoe Decrease Hitpoints by 36", fxFireStorm, 13},
		{700138, 16, 2, 3, "Burning Gaze", "Target, Decrease Hitpoints by 134", fxGaze, 13},
		{700096, 12, 2, 180, "Explode", "Target, Decrease Hitpoints by 186", fxExplode, 13},
		{700668, 15, 15, 0, "Phoenix Glory", "Target, Decrease Hitpoints by 5000 aoe Decrease Hitpoints by 1998", fxPhoenix, 13},
		{700081, 8, 2, 3, "Static Shock", "Target, Decrease Hitpoints by 104", fxShock, 13},
		{1100, 10, 2, 3, "Healing", "Target, Increase Hitpoints by 125", fxHealing, 9},
		{1632, 4, 2, 3, "Fire Bolt", "Target Debuff Hp by 100", fxFireBolt, 13},
	} {
		exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast,
			eqprequire, spellname, spelldesc) VALUES (?, ?, 0, 0, 16880, ?, 10, 0, 0, 1, ?, 0, ?, '')`, s.id, s.level, s.cast, s.recast, s.name)
		exec(`INSERT INTO spelleffect (spellid, line, fxdict, source) VALUES (?, ?, ?, 'test')`, s.id, s.line, int64(s.fx))
		exec(`INSERT INTO classspells (class, spellid, source) VALUES (?, ?, 'dump')`, s.class, s.id)
	}
	// the creatures: a template's, and controls of no template
	r := &templateRig{t: t, db: db, t0: time.Unix(1_800_000_000, 0), npcID: map[string]EntityID{}, next: 0x00100001}
	for i, n := range []struct {
		name  string
		level int
		x     float32
	}{
		{"Gnoll Necro", 20, 100}, {"Gnoll Pup", 20, 103}, {"Gnoll Mage", 20, 1000}, {"Gnoll Brute", 34, 2000},
		{"Gnoll Guard", 30, 3000}, {"Gnoll Priest", 20, 4000}, {"Gnoll Pyro", 20, 5000},
	} {
		id := 500 + i
		exec(`INSERT INTO npcs (id, npc_name, world, x_coord, y_coord, z_coord, facing, modelid, size, npc_level, npc_type, race)
			VALUES (?, ?, 0, ?, 10, 100, 0, 1893243078, 1.0, ?, 0, '0')`, id, n.name, n.x, n.level)
		r.npcID[n.name] = EntityID(id)
	}
	w := NewWorld()
	r.mgr = session.NewManager()
	w.SessionManager = r.mgr
	w.LoadNPCs(database.NewNPCStore(db))
	r.w = w
	return r
}

func (r *templateRig) at(d time.Duration) time.Time { return r.t0.Add(d) }

func (r *templateRig) npc(name string) *NPC { return r.w.NPCs[r.npcID[name]] }

// assign writes an npctemplate row and has the world read the tables again,
// as the GM panel's edit does.
func (r *templateRig) assign(name, template string) int {
	r.t.Helper()
	if template == "" {
		if _, err := r.db.Exec(`DELETE FROM npctemplate WHERE name = ?`, name); err != nil {
			r.t.Fatal(err)
		}
	} else if _, err := r.db.Exec(`INSERT OR REPLACE INTO npctemplate (name, template) VALUES (?, ?)`, name, template); err != nil {
		r.t.Fatal(err)
	}
	n, err := r.w.LoadClassTemplates(r.db)
	if err != nil {
		r.t.Fatal(err)
	}
	return n
}

// player puts a player in the world beside (x, z), seeing every NPC.
func (r *templateRig) player(name string, x, z float32) (*Player, *session.Session) {
	r.t.Helper()
	id := EntityID(1001 + len(r.w.Players))
	sess := r.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 1, byte(id)), Port: 7000}, uint32(id), 1, 1, 2, true)
	p := &Player{ServerID: id, Name: name, Class: 0, Level: 20, HP: 100000, MaxHP: 100000, Speed: 8.833333, X: x, Y: 10, Z: z}
	r.w.Players[id] = p
	r.w.SpatialIndex.Insert(id, x, z)
	sess.SetECSEntity(p)
	sess.SetCharacterInWorld(true)
	sess.SetPlayerObjectID(0x14000000 + uint32(id))
	vs := GetOrCreateVisibility(sess)
	i := 0
	for _, nid := range r.npcID {
		vs.ChannelEntity[i] = nid
		vs.ChannelObjectID[i] = r.objectID(nid)
		i++
	}
	for _, other := range r.w.Players {
		if other != p {
			vs.ChannelEntity[i] = other.ServerID
			vs.ChannelObjectID[i] = r.objectID(other.ServerID)
			i++
		}
	}
	return p, sess
}

// objectID is the id every session here knows an entity by.
func (r *templateRig) objectID(id EntityID) uint32 { return 0x00200000 + uint32(id) }

// fight sets an NPC on a player (or a pet), as a hit would.
func (r *templateRig) fight(n *NPC, foe EntityID) {
	n.Threats = map[EntityID]int64{foe: 1}
	n.CurrentEnemy = foe
}

// tick runs the specials' hits, the fights and the templates' landings at d, in the world tick's
// order (systems.go).
func (r *templateRig) tick(d time.Duration) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.critLandSystem(r.at(d))
	r.w.aiSystem(r.at(d))
	r.w.templateSystem(r.at(d))
}

// b1 is a 0x00B1: its caster, target, others, cast time and visual.
type b1 struct {
	caster, target uint32
	others         []uint32
	ms, fx         uint32
}

func castsIn(msgs [][]byte) []b1 {
	var out []b1
	for _, m := range msgs {
		if opOfMsg(m) != protocol.OpcodeCastingCombat {
			continue
		}
		c := b1{caster: binary.LittleEndian.Uint32(m[2:]), target: binary.LittleEndian.Uint32(m[6:])}
		n := int(m[10])
		for i := 0; i < n; i++ {
			c.others = append(c.others, binary.LittleEndian.Uint32(m[11+4*i:]))
		}
		c.ms = binary.LittleEndian.Uint32(m[11+4*n:])
		c.fx = binary.LittleEndian.Uint32(m[15+4*n:])
		out = append(out, c)
	}
	return out
}

// A necromancer's template on a level 20 creature: its hit points are the
// template's 90% of its level's, it is a necromancer, and in its fight it
// taps the player with the highest necromancer life tap at or below its level
// (Siphon Life, 16: not Life Tap, 3, nor Plague Bolt, a nuke) every 5 s from
// 1 s in, its melee held while it casts: the 0x00B1 from it with the tap's
// cast time and visual, the hit (half the line's 30) in a 0x00DB and a line
// to the player, and as much back on the creature. The control fights beside
// it: a creature of no template keeps its level's hit points and casts
// nothing. Taken away again, the template's numbers go with it.
func TestAClassTemplateChangesStatsAndCastsOnItsCadence(t *testing.T) {
	r := newTemplateRig(t)
	necro, pup := r.npc("Gnoll Necro"), r.npc("Gnoll Pup")
	if necro.MaxHP != NPCMaxHP(20) || necro.Class != 0 || necro.TemplateName() != "" {
		t.Fatalf("before any assignment: %d HP, class %d, template %q", necro.MaxHP, necro.Class, necro.TemplateName())
	}
	if n := r.assign("gnoll necro", "necromancer"); n != 1 {
		t.Fatalf("%d NPCs by a template, want the one", n)
	}
	if necro.TemplateName() != "necromancer" || necro.Class != classNecromancer || necro.MaxHP != NPCMaxHP(20)*90/100 || necro.HP != necro.MaxHP {
		t.Errorf("the necromancer: template %q, class %d, %d/%d HP; want class 11 and %d", necro.TemplateName(), necro.Class,
			necro.HP, necro.MaxHP, NPCMaxHP(20)*90/100)
	}
	if pup.TemplateName() != "" || pup.MaxHP != NPCMaxHP(20) || pup.Class != 0 {
		t.Errorf("the control changed: %q %d %d", pup.TemplateName(), pup.MaxHP, pup.Class)
	}

	p, sess := r.player("Hero", 101.5, 100)
	r.fight(necro, p.ServerID)
	r.fight(pup, p.ServerID)
	necro.HP = necro.MaxHP / 2
	hurt := necro.HP
	var taps []time.Duration
	var pupCasts int
	var lines []string
	var heals int
	for d := time.Duration(0); d <= 20*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		msgs := drain(sess)
		for _, c := range castsIn(msgs) {
			switch c.caster {
			case r.objectID(necro.ServerID):
				if c.fx == fxSiphon {
					if c.ms != 2000 || c.target != sess.PlayerObjectID() {
						t.Errorf("the tap's 0x00B1: %+v", c)
					}
					taps = append(taps, d)
				} else if c.fx == fxLifeTap || c.fx == fxDamage {
					t.Errorf("cast %#x at %v: not its level's tap", c.fx, d)
				}
			case r.objectID(pup.ServerID):
				if c.ms != 4000 { // the control's swings alone (Attack2)
					pupCasts++
				}
			}
		}
		for _, f := range damageIndications(msgs) {
			if f[0] == int64(sess.PlayerObjectID()) && f[2] == int64(r.objectID(necro.ServerID)) && f[1] == 15 { // over the necro (petition 3205)
				heals++
			}
		}
		for _, l := range linesOf(msgs) {
			lines = append(lines, l)
		}
	}
	want := []time.Duration{time.Second, 6 * time.Second, 11 * time.Second, 16 * time.Second}
	if fmt.Sprint(taps) != fmt.Sprint(want) {
		t.Errorf("taps at %v, want %v (every 5 s from 1 s in)", taps, want)
	}
	if pupCasts != 0 {
		t.Errorf("the control cast %d times", pupCasts)
	}
	tapLines := 0
	for _, l := range lines {
		switch {
		case l == "Gnoll Necro's Siphon Life hits you for 15 (your resist took 0%).":
			tapLines++
		case strings.Contains(l, "Gnoll Pup"):
			t.Errorf("a line of the control's: %q", l)
		}
	}
	if tapLines != 4 || heals != 4 || necro.HP != hurt+60 {
		t.Errorf("%d tap lines, %d heals told, HP %d (from %d); want 4, 4 and +60: %q", tapLines, heals, necro.HP, hurt, lines)
	}

	// taken away: its own numbers back, and no more casts
	r.assign("gnoll necro", "")
	if necro.TemplateName() != "" || necro.Class != 0 || necro.MaxHP != NPCMaxHP(20) {
		t.Errorf("after the row's delete: %q, class %d, max %d", necro.TemplateName(), necro.Class, necro.MaxHP)
	}
	for d := 21 * time.Second; d <= 30*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		for _, c := range castsIn(drain(sess)) {
			if c.caster == r.objectID(necro.ServerID) && c.fx == fxSiphon {
				t.Fatalf("a tap at %v after the template went", d)
			}
		}
	}
}

// With npctemplate empty, as the table is made, no NPC fights by a template:
// every one keeps its level's hit points and its class, the seeded templates
// all there to be given.
func TestNoAssignmentChangesNothing(t *testing.T) {
	r := newTemplateRig(t)
	before := map[EntityID][2]int{}
	for id, n := range r.w.NPCs {
		before[id] = [2]int{n.MaxHP, n.Class}
	}
	n, err := r.w.LoadClassTemplates(r.db)
	if err != nil || n != 0 {
		t.Fatalf("%d NPCs by a template (%v), want none", n, err)
	}
	for id, npc := range r.w.NPCs {
		if b := before[id]; b != [2]int{npc.MaxHP, npc.Class} || npc.tmpl != nil {
			t.Errorf("%s changed: %v -> %d %d %v", npc.Name, b, npc.MaxHP, npc.Class, npc.tmpl != nil)
		}
	}
	sum := r.w.ClassTemplateSummary()
	if !strings.HasPrefix(sum[0], "no NPC fights by a class template") {
		t.Errorf("the summary: %q", sum)
	}
	for _, name := range []string{"melee", "necromancer", "shadowknight", "tank", "wizard", "pet animation"} {
		if !strings.Contains(sum[0], name) { // a GM's five, and the pets' (pettemplate.go)
			t.Errorf("the summary lacks %q: %q", name, sum[0])
		}
	}
	p, sess := r.player("Hero", 1001.5, 100)
	mage := r.npc("Gnoll Mage")
	r.fight(mage, p.ServerID)
	for d := time.Duration(0); d <= 20*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		for _, c := range castsIn(drain(sess)) {
			if c.ms != 4000 && c.ms != 3000 {
				t.Fatalf("a creature of no template cast %+v", c)
			}
		}
	}
}

// The wizard's template chain-casts: its area spell (the highest wizard one at
// or below its level: Fire Storm, not Phoenix Glory, whose 15 s cast its
// max_cast leaves out) 2 s into the fight, naming the player beside its
// target and not one beyond the area, then at once its single target's
// (Burning Gaze, not Explode, whose recast is 180 s, nor Static Shock, lower);
// both every 15 s. Each lands castLand after its cast time, at 35%: the target
// the storm's 82 and the gaze's 134, the one beside it the storm's 36.
func TestTheWizardChainCastsAnAreaThenASingleTarget(t *testing.T) {
	r := newTemplateRig(t)
	r.assign("gnoll mage", "wizard")
	mage := r.npc("Gnoll Mage")
	if mage.Class != 13 || mage.MaxHP != NPCMaxHP(20)*85/100 {
		t.Fatalf("the wizard: class %d, %d HP", mage.Class, mage.MaxHP)
	}
	target, ts := r.player("Target", 1001.5, 100)
	beside, bs := r.player("Beside", 1001.5, 108)
	far, fs := r.player("Far", 1001.5, 125)
	// each sees the others (player rebuilt the tables in order)
	for _, s := range []*session.Session{ts, bs} {
		vs := GetOrCreateVisibility(s)
		for i, id := range []EntityID{target.ServerID, beside.ServerID, far.ServerID} {
			vs.ChannelEntity[20+i], vs.ChannelObjectID[20+i] = id, r.objectID(id)
		}
	}
	r.fight(mage, target.ServerID)
	type when struct {
		d  time.Duration
		fx uint32
		n  int
	}
	var casts []when
	got := map[string][]string{}
	// to 21 s: the second storm (17 s) lands at 19.5, its cast time and castLand on
	for d := time.Duration(0); d <= 21*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		msgs := map[string][][]byte{"target": drain(ts), "beside": drain(bs), "far": drain(fs)}
		for _, c := range castsIn(msgs["target"]) {
			if c.caster == r.objectID(mage.ServerID) && c.ms != 3000 {
				casts = append(casts, when{d, c.fx, len(c.others)})
				if c.fx == fxFireStorm && (len(c.others) != 1 || c.others[0] != r.objectID(beside.ServerID)) {
					t.Errorf("the storm's others: %#x, want the one beside", c.others)
				}
			}
		}
		for name, m := range msgs {
			got[name] = append(got[name], linesOf(m)...)
		}
	}
	want := []when{{2 * time.Second, fxFireStorm, 1}, {4400 * time.Millisecond, fxGaze, 0},
		{17 * time.Second, fxFireStorm, 1}, {19400 * time.Millisecond, fxGaze, 0}}
	if fmt.Sprint(casts) != fmt.Sprint(want) {
		t.Errorf("casts %v, want %v", casts, want)
	}
	wantTarget := []string{"Gnoll Mage's Fire Storm hits you for 29 (your resist took 0%).",
		"Gnoll Mage's Burning Gaze hits you for 47 (your resist took 0%).",
		"Gnoll Mage's Fire Storm hits you for 29 (your resist took 0%)."}
	if strings.Join(got["target"], "|") != strings.Join(wantTarget, "|") {
		t.Errorf("the target was told %q, want %q", got["target"], wantTarget)
	}
	if strings.Join(got["beside"], "|") != "Gnoll Mage's Fire Storm hits you for 13 (your resist took 0%).|Gnoll Mage's Fire Storm hits you for 13 (your resist took 0%)." {
		t.Errorf("the one beside was told %q", got["beside"])
	}
	if len(got["far"]) != 0 || far.HP != far.MaxHP {
		t.Errorf("the one beyond the area: %q, HP %d", got["far"], far.HP)
	}
	if beside.HP != beside.MaxHP-26 {
		t.Errorf("the one beside lost %d, want 26", beside.MaxHP-beside.HP)
	}
}

// The melee's template kicks in its share of rounds (the dice here always
// say yes), a second after the round's last hit (Attack2's at 1.5 s): a
// two-hit creature's special, two single red swings of cast 0, and the level
// times 7.4, whatever the player's armour; its melee hits are 115% of its
// roll. The tank's takes 85% of a player's melee and has 130% of its level's
// hit points.
func TestTheMeleeKicksAndTheTankTakesLess(t *testing.T) {
	r := newTemplateRig(t)
	r.assign("gnoll brute", "melee")
	r.assign("gnoll guard", "tank")
	defer func(f func(int) int) { templateIntn = f }(templateIntn)
	templateIntn = func(int) int { return 0 }
	brute, guard := r.npc("Gnoll Brute"), r.npc("Gnoll Guard")
	if brute.Class != 4 || brute.meleeOut(100) != 115 || brute.MaxHP != NPCMaxHP(34) {
		t.Errorf("the melee: class %d, a 100 hit %d, %d HP", brute.Class, brute.meleeOut(100), brute.MaxHP)
	}
	if guard.MaxHP != NPCMaxHP(30)*130/100 || guard.Class != 0 {
		t.Errorf("the tank: %d HP, class %d", guard.MaxHP, guard.Class)
	}
	p, sess := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	fixed := func(int) int { return 0 }
	plain := &NPC{Name: "plain", Level: 30}
	if got, base := playerMeleeHit(p, guard, fixed), playerMeleeHit(p, plain, fixed); got != int(math.Round(float64(base)*0.85)) {
		t.Errorf("a player's hit on the tank %d, on a plain creature %d", got, base)
	}
	r.fight(brute, p.ServerID)
	var kicks, kickHits []time.Duration
	for d := time.Duration(0); d <= 7*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		msgs := drain(sess)
		for _, f := range damageIndications(msgs) {
			if f[0] == int64(r.objectID(brute.ServerID)) && f[1] == -252 {
				kickHits = append(kickHits, d)
			}
		}
		for _, c := range castsIn(msgs) {
			if c.caster == r.objectID(brute.ServerID) && c.fx == templateSpecialFX {
				t.Errorf("the default visual at %v: a two-hit creature's kick shows as red swings", d)
			}
			if c.caster == r.objectID(brute.ServerID) && c.fx == redSwingFX {
				if c.ms != 0 {
					t.Errorf("the kick's cast time %d", c.ms)
				}
				kicks = append(kicks, d)
			}
		}
	}
	// a two-hit creature's special (critswing.go): a red swing as it begins (2 s: 1 s after the
	// round's last hit, 1 s) and as it lands, 2 s on (4 s); the next round's (from 4 s, as the kick
	// landed) at 6 s, its red swing shown as the round's swing (sent after the 4 s red one) ends
	// (swingqueue.go)
	if got, want := fmt.Sprint(kicks), ds(2000, 4000, 6100); got != want {
		t.Errorf("the kicks' red swings at %v, want %v", got, want)
	}
	if got, want := fmt.Sprint(kickHits), ds(4000); got != want {
		t.Errorf("the kick's 252 at %s, want %s", got, want)
	}
}

// A heal is cast on the NPC itself, and only when it is below its share
// (here 50%): at 60% none, at 40% one, the heal's figure added.
func TestAHealIsCastBelowItsShare(t *testing.T) {
	r := newTemplateRig(t)
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, abilities) VALUES ('priest', 9, '[{"kind": "heal", "every": 4}]')`); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll priest", "priest")
	priest := r.npc("Gnoll Priest")
	p, sess := r.player("Hero", 4001.5, 100)
	r.fight(priest, p.ServerID)
	priest.HP = priest.MaxHP * 60 / 100
	heals := 0
	run := func(from, to time.Duration) {
		for d := from; d <= to; d += 100 * time.Millisecond {
			r.tick(d)
			for _, c := range castsIn(drain(sess)) {
				if c.fx == fxHealing {
					if c.caster != r.objectID(priest.ServerID) || c.target != c.caster {
						t.Errorf("the heal's 0x00B1: %+v, want the priest on itself", c)
					}
					heals++
				}
			}
		}
	}
	run(0, 5*time.Second)
	if heals != 0 {
		t.Fatalf("%d heals at 60%%", heals)
	}
	priest.HP = priest.MaxHP * 40 / 100
	low := priest.HP
	run(5100*time.Millisecond, 9*time.Second)
	if heals != 1 || priest.HP != low+125 {
		t.Errorf("%d heals at 40%%, HP %d from %d; want one, +125", heals, priest.HP, low)
	}
}

// A spell's hit is cut by the player's resist to its element, by its name:
// Fire Bolt by fire resist at the cap, 90% (the dice holding it). An ability
// that pins its spell casts it whatever the class's spells are.
func TestATemplatesSpellIsResisted(t *testing.T) {
	r := newTemplateRig(t)
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, abilities) VALUES ('pyro', -1, '[{"kind": "nuke", "spell": "fire bolt", "every": 10}]')`); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll pyro", "pyro")
	defer func(f func() float64) { resistRand = f }(resistRand)
	resistRand = func() float64 { return 0.5 }
	pyro := r.npc("Gnoll Pyro")
	if pyro.Class != 0 {
		t.Errorf("class %d: -1 keeps its own", pyro.Class)
	}
	p, sess := r.player("Hero", 5001.5, 100)
	p.FireR = ResistCap
	r.fight(pyro, p.ServerID)
	var lines []string
	for d := time.Duration(0); d <= 4*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		lines = append(lines, linesOf(drain(sess))...)
	}
	if strings.Join(lines, "|") != "Gnoll Pyro's Fire Bolt hits you for 10 (your resist took 90%)." {
		t.Errorf("lines %q", lines)
	}
	for name, want := range map[string]Stat{"Ice Storm": StatCR, "Fire Storm": StatFR, "Energy Storm": StatLR, "Siphon Life": StatAR,
		"Static Clash": StatLR, "Plague Bolt": StatDR, "Protect": StatAR} {
		if got := templateResist(name, ""); got != want {
			t.Errorf("%s: resist %v, want %v", name, got, want)
		}
	}
	if got := templateResist("Greater Ice Storm", "Target, Decrease Hitpoints by 682 aoe Decrease Hitpoints by 292 - Cold Based AoE"); got != StatCR {
		t.Errorf("by its line: %v", got)
	}
}

// A templated creature fighting a pet casts at the pet: the tap's figure off
// the pet whole (a pet has no resist), as much back on the creature.
func TestATemplateCastsAtAPet(t *testing.T) {
	r := newTemplateRig(t)
	r.assign("gnoll necro", "necromancer")
	necro := r.npc("Gnoll Necro")
	owner, _ := r.player("Owner", 130, 100)
	pet := &NPC{ServerID: 3000, Name: "skeleton", Level: 20, HP: 1000, MaxHP: 1000, X: 101.5, Y: 10, Z: 100, Owner: owner.ServerID}
	r.w.NPCs[pet.ServerID] = pet
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	r.fight(necro, pet.ServerID)
	necro.HP = 100
	for d := time.Duration(0); d <= 4500*time.Millisecond; d += 100 * time.Millisecond {
		r.tick(d)
	}
	if pet.HP > 1000-15 || necro.HP < 115 {
		t.Errorf("the pet %d HP, the necromancer %d: want the tap's 15 off the one and on the other", pet.HP, necro.HP)
	}
}

// A GM's copy of a templated creature fights by its template, its fight its
// own; a pet made on a templated creature's body fights by none.
func TestCopiesAndPetsOfATemplatedCreature(t *testing.T) {
	r := newTemplateRig(t)
	r.assign("gnoll necro", "necromancer")
	necro := r.npc("Gnoll Necro")
	necro.fight().on, necro.fight().busy = true, r.at(time.Hour)
	id, _, ok := r.w.SpawnNPCCopy("Gnoll Necro", 600, 10, 600, 0, 0)
	if !ok {
		t.Fatal("no copy")
	}
	c := r.w.NPCs[id]
	if c.TemplateName() != "necromancer" || c.MaxHP != necro.MaxHP || c.tfight != nil {
		t.Errorf("the copy: %q, %d HP, its fight %+v", c.TemplateName(), c.MaxHP, c.tfight)
	}
	owner := &Player{ServerID: 1500, Name: "Owner", World: 0}
	pet := newPet(necro, 4000, owner, "Summon Gnoll", 20)
	if pet.tmpl != nil || pet.Class != classWarrior || pet.MaxHP != NPCMaxHP(20) {
		t.Errorf("the pet: template %v, class %d, %d HP", pet.tmpl != nil, pet.Class, pet.MaxHP)
	}
}

// The kinds a template's abilities pick: a nuke is a harmful hit of one
// target and no drain, an area spell a hit with an area, a tap a hit that
// heals its caster, a heal a heal that is no pact, a dot a damage over time of
// one target with no hit or take of its own (petition 1388); a summoning, a
// charm or a spell for undead alone none of them.
func TestTheKindsOfAbility(t *testing.T) {
	spell := func(name, line string) *CastSpell {
		s := SpellOf(&database.SpellPatternRecord{SpellName: name, Scope: 1, CastTime: 2, Recast: 3, Range: 16880}, 0, line, 0)
		return &s
	}
	for _, c := range []struct {
		name, line string
		kinds      string
	}{
		{"Burning Gaze", "Target, Decrease Hitpoints by 134", "nuke"},
		{"Fire Storm", "Target, Decrease Hitpoints by 82, aoe Decrease Hitpoints by 36", "aoe"},
		{"Siphon Life", "Target, Drain HP by 29 and gives to self", "lifetap"},
		{"Darkstrike", "Target, Decrease Hitpoints by 58 ; Increase 20% based on STR, Drain HP by 9 give self; Increase 2% based on INT", "lifetap"},
		{"Healing", "Target, Increase Hitpoints by 125", "heal"},
		{"Gloom Pact", "Target, Increase Hitpoints by 25, Decrease Hitpoints by 50 to Self", ""},
		{"Summon Bones", "Summons a pet", ""},
		{"Smite Undead", "Target undead, Decrease Hitpoints by 100", ""},
		{"Root", "Target, Root, 36sec", "root"},
		{"Toxxulian Blight", "Target, Decrease HP per tic by 193 ; Increase 15% based on DEX, 24sec", "dot"},
		{"Swarming Plague", "Target, Decrease HP per tic by 300, 24sec", "dot"},
		{"Infernal Bond", "Target, Decrease HP per tic by 240, give to self, 24sec", ""},
		{"Agony", "Target, Decrease Hitpoints by 100, Decrease HP per tic by 50, 24sec", "nuke"},
	} {
		s := spell(c.name, c.line)
		var kinds []string
		for _, k := range database.AbilityKinds {
			if templateKindTakes(k, s) {
				kinds = append(kinds, k)
			}
		}
		if strings.Join(kinds, ",") != c.kinds {
			t.Errorf("%s (%q): %v, want %q", c.name, c.line, kinds, c.kinds)
		}
	}
}

// #stats on a templated creature says its template: its hit points against
// its own, its kick, and what each ability casts at its level; the control,
// a creature of no template, has no such line.
func TestStatsSayATemplate(t *testing.T) {
	r := newTemplateRig(t)
	r.assign("gnoll mage", "wizard")
	_, sess := r.player("GM", 1001.5, 100)
	mage, pup := r.npc("Gnoll Mage"), r.npc("Gnoll Pup")
	lines := strings.Join(r.w.StatsReport(sess, r.objectID(mage.ServerID), r.at(0)), "\n")
	for _, want := range []string{
		"Class template wizard: a Wizard, hit points 1020 (85% of its 1200)",
		"aoe Fire Storm (level 16, 2s cast) every 15s at 35%",
		"nuke Burning Gaze (level 16, 2s cast) chained at 35%",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("#stats on the wizard lacks %q:\n%s", want, lines)
		}
	}
	if lines := strings.Join(r.w.StatsReport(sess, r.objectID(pup.ServerID), r.at(0)), "\n"); strings.Contains(lines, "Class template") {
		t.Errorf("the control has a template line:\n%s", lines)
	}
}

// A template's special on a clock (special_every): the first special_first
// into the fight (from its first turn in reach), then one every
// special_every, each special_jitter either way, for the level times
// special_damage, fixed and through any armour, with the reference server's creature
// special's visual; the templates' dice at their low end and their high end
// put each where the jitter says. The control fights beside it: the same
// template with no clock (special_every 0) and no chance never specials.
func TestATimedSpecialComesOnItsClock(t *testing.T) {
	r := newTemplateRig(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// the seeded roamer (database.SeedClassTemplates), and a control of no clock
	exec(`INSERT INTO classtemplates (name, class, special, special_damage, special_every, special_first, special_jitter)
		VALUES ('plainwar', 0, '', 7.4, 0, 0, 0)`)
	r.assign("gnoll brute", "roamer")
	r.assign("gnoll guard", "plainwar")
	brute, guard := r.npc("Gnoll Brute"), r.npc("Gnoll Guard")
	if brute.TemplateName() != "roamer" || guard.TemplateName() != "plainwar" {
		t.Fatalf("templates %q, %q", brute.TemplateName(), guard.TemplateName())
	}
	for _, c := range []struct {
		dice  func(int) int
		want  []time.Duration
		label string
	}{
		// the crit opens the fight on its first turn in reach, whatever special_first, and begins
		// again as soon as it is ready (critround.go); a level 34 brute's round has two hits, so
		// its crit lands 2 s after it begins and shows as red swings (critswing.go)
		{func(int) int { return 0 }, []time.Duration{0, 25 * time.Second, 50 * time.Second}, "low end: the opening, then ready every 25 s"},
		{func(n int) int { return n - 1 }, []time.Duration{0, 35 * time.Second}, "high end: the opening, then ready every 35 s"},
	} {
		func() {
			defer func(f func(int) int) { templateIntn = f }(templateIntn)
			templateIntn = c.dice
			p, sess := r.player("Hero", 2001.5, 100)
			p.AC = 1763
			q, qsess := r.player("Control", 3001.5, 100)
			brute.endTemplateFight()
			guard.endTemplateFight()
			brute.endRound()
			guard.endRound()
			r.fight(brute, p.ServerID)
			r.fight(guard, q.ServerID)
			var at, hits []time.Duration
			for d := time.Duration(0); d <= 70*time.Second; d += 100 * time.Millisecond {
				r.tick(d)
				msgs := drain(sess)
				for _, f := range damageIndications(msgs) {
					if f[0] == int64(r.objectID(brute.ServerID)) && f[1] == -252 && d <= 68*time.Second {
						hits = append(hits, d-twoHitSpecialLands)
					}
				}
				for _, cc := range castsIn(msgs) {
					if cc.caster == r.objectID(brute.ServerID) && cc.fx == templateSpecialFX {
						t.Errorf("%s: the default visual at %v", c.label, d)
					}
					if cc.caster == r.objectID(brute.ServerID) && cc.fx == redSwingFX && len(at) < 2*len(c.want) {
						at = append(at, d)
					}
				}
				for _, cc := range castsIn(drain(qsess)) {
					if cc.caster == r.objectID(guard.ServerID) && cc.fx == templateSpecialFX {
						t.Errorf("%s: the control specialed at %v", c.label, d)
					}
				}
			}
			if len(at) != 2*len(c.want) || at[0] != c.want[0] {
				t.Errorf("%s: red swings at %v, want two for each of %v", c.label, at, c.want)
			}
			if fmt.Sprint(hits) != fmt.Sprint(c.want) {
				t.Errorf("%s: 0x00DBs of 252 (7.4 x 34, through 1,763 AC) %v after %v, want %v", c.label, twoHitSpecialLands, hits, c.want)
			}
			delete(r.w.Players, p.ServerID)
			delete(r.w.Players, q.ServerID)
		}()
	}
}

// A timed special's clock counts no time its NPC casts: the wizard template
// with a clock every 5 s from 2 s in melees from 0 to 1.9 s, chain-casts its
// area spell at 2 s and its single target's after it, and the special, a
// tenth of a second of melee short when the casts began, comes a tick after
// they are over (6.8 s: 6.9 s), never inside one.
func TestATimedSpecialWaitsForACast(t *testing.T) {
	r := newTemplateRig(t)
	if _, err := r.db.Exec(`UPDATE classtemplates SET special = 'a critical hit', special_damage = 7.4, special_every = 5,
		special_first = 2 WHERE name = 'wizard'`); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll mage", "wizard")
	defer func(f func(int) int) { templateIntn = f }(templateIntn)
	templateIntn = func(int) int { return 0 }
	mage := r.npc("Gnoll Mage")
	p, sess := r.player("Hero", 1001.5, 100)
	r.fight(mage, p.ServerID)
	var specials, casts []time.Duration
	var castEnds []time.Duration
	for d := time.Duration(0); d <= 14*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		for _, c := range castsIn(drain(sess)) {
			if c.caster != r.objectID(mage.ServerID) {
				continue
			}
			switch {
			case c.fx == templateSpecialFX:
				specials = append(specials, d)
			case c.fx&0xFFFFFF00 == 0x0A0A0A00: // a spell of the rig's (its melee rounds' swings are not casts)
				casts = append(casts, d)
				castEnds = append(castEnds, d+time.Duration(c.ms)*time.Millisecond+castBusy)
			}
		}
	}
	// the crit opens the fight on its first turn, and the next comes once its clock, stopped
	// through the casts, has run out
	if len(specials) < 2 || len(casts) == 0 || specials[0] != 0 {
		t.Fatalf("specials at %v (want the first at 0 s, then another after the casts), casts at %v", specials, casts)
	}
	for _, s := range specials {
		for i, c := range casts {
			if s >= c && s < castEnds[i] {
				t.Errorf("a timed special at %v inside the cast from %v to %v", s, c, castEnds[i])
			}
		}
	}
}

// A special from a level on (special_from, the roamer's 10: the user's "they
// get it around level 10 starting, but before only auto attack"), read off
// the creature's own level at each fight, not its name: the same creature at
// level 9 fights a minute with its melee alone, at level 10 it crits on its
// clock, softly below level 20 (critlevel.go: 7.4 x 10 x 10/20 = 37, where it
// was 74).
func TestARoamerCritsFromLevelTen(t *testing.T) {
	r := newTemplateRig(t)
	r.assign("gnoll brute", "roamer")
	defer func(f func(int) int) { templateIntn = f }(templateIntn)
	templateIntn = func(int) int { return 0 }
	brute := r.npc("Gnoll Brute")
	for _, c := range []struct {
		level, want int
	}{{9, 0}, {10, 2}} {
		brute.Level = c.level
		brute.endTemplateFight()
		p, sess := r.player("Hero", 2001.5, 100)
		r.fight(brute, p.ServerID)
		crits, hits := 0, 0
		for d := time.Duration(0); d <= 40*time.Second; d += 100 * time.Millisecond {
			r.tick(d)
			msgs := drain(sess)
			for _, f := range damageIndications(msgs) {
				if f[1] == -int64(math.Round(7.4*float64(c.level)*float64(c.level)/CritFullLevel)) {
					hits++
				}
			}
			for _, cc := range castsIn(msgs) {
				if cc.caster == r.objectID(brute.ServerID) && cc.fx == templateSpecialFX {
					crits++
				}
			}
		}
		if crits != c.want || hits != c.want {
			t.Errorf("a level %d roamer: %d crits and %d hits of theirs in 40 s, want %d", c.level, crits, hits, c.want)
		}
		// #stats says so
		lines := strings.Join(r.w.StatsReport(sess, r.objectID(brute.ServerID), r.at(0)), "\n")
		want := "no Critical Hit below level 10"
		if c.level >= 10 {
			want = "Critical Hit for 37 beside its rounds: the first of every fight, then ready every 25-35 s at its enemy"
		}
		if !strings.Contains(lines, want) {
			t.Errorf("a level %d roamer's #stats has no %q:\n%s", c.level, want, lines)
		}
		delete(r.w.Players, p.ServerID)
	}
}

// A timed special's clock counts only its creature's time AT its enemy, as
// the reference server's specials come with its rounds: a level 34 roamer fights a
// player 5 s (of its first 10: its turns from 0 to 4.9 s count 4.9), is
// rooted with the player stepped 15 off for 30 s, and crits 5.1 s after it is
// back at the player (40.1 s: the turn it is back on starts its clock again),
// not on its return (35 s); the control fights on in reach and crits at 10 s
// and 35 s.
func TestATimedSpecialCountsTimeAtItsEnemy(t *testing.T) {
	r := newTemplateRig(t)
	r.assign("gnoll brute", "roamer")
	defer func(f func(int) int) { templateIntn = f }(templateIntn)
	templateIntn = func(int) int { return 0 } // first 10 s, every 25 s
	brute := r.npc("Gnoll Brute")
	for _, held := range []bool{false, true} {
		brute.endTemplateFight()
		brute.endRound()
		brute.Effects = nil
		p, sess := r.player("Hero", 2001.5, 100)
		p.AC = 1763
		r.fight(brute, p.ServerID)
		var crits []time.Duration
		for d := time.Duration(0); d <= 60*time.Second; d += 100 * time.Millisecond {
			if held && d == 5*time.Second {
				brute.Effects = append(brute.Effects, &ActiveEffect{Name: "Root", Root: true, Until: r.at(35 * time.Second)})
				p.X = brute.X + 15
			}
			if held && d == 35*time.Second {
				p.X = brute.X + 1.5
			}
			p.HP = p.MaxHP
			r.tick(d)
			for _, f := range damageIndications(drain(sess)) {
				if f[0] == int64(r.objectID(brute.ServerID)) && f[1] == -252 {
					crits = append(crits, d-twoHitSpecialLands) // a two-hit brute's crit lands 2 s on (critswing.go)
				}
			}
		}
		// the opening crit on the first turn, then ready 25 s of time at its enemy later, begun at
		// once: in reach throughout, at 25 s and 50 s; held off from 5 s to 35 s, 4.9 s counted
		// before and 20.1 s after its return (55.1 s)
		want := []time.Duration{0, 25 * time.Second, 50 * time.Second}
		if held {
			want = []time.Duration{0, 55100 * time.Millisecond}
		}
		if fmt.Sprint(crits) != fmt.Sprint(want) {
			t.Errorf("held off %v: crits at %v, want %v", held, crits, want)
		}
		delete(r.w.Players, p.ServerID)
	}
}

// A template's debuff (petition 1170, Lord Nagafen's: "a single target ability that cant be cured and lasts 2
// minutes, that he recasts every 2 minutes, that debuffs the tank for -100 agi and -115 FR"): it lands on the player
// the creature fights as a cast does, hits for nothing, takes its stats for the spell's time, is started again by the
// recast with one effect on, and no cure takes it off while another harm goes. It waits while a pet is what it fights.
func TestATemplatesDebuff(t *testing.T) {
	r := newTemplateRig(t)
	const dread, plainHarm, nuke, shows = 7001, 7002, 7003, 7004
	spell := func(id, cast int, name, line, effects string) {
		t.Helper()
		if _, err := r.db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast,
			eqprequire, spellname, spelldesc) VALUES (?, 60, 0, 0, 16880, ?, 0, 0, 5, 1, 0, 0, ?, '')`, id, cast, name); err != nil {
			t.Fatal(err)
		}
		if _, err := r.db.Exec(`INSERT INTO spelleffect (spellid, line, fxdict, source, effects) VALUES (?, ?, 99, 'test', ?)`, id, line, effects); err != nil {
			t.Fatal(err)
		}
	}
	spell(dread, 0, "Searing Dread", "Target, Decrease AGI by 100, Decrease FR by 115, 2min",
		`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":120,"stack":0,"level":60,"min_level":1,"req_equipment":"Any","effects":[{"kind":"stat","stat":"agi","amount":-100,"resist":"fr"},{"kind":"stat","stat":"fr","amount":-115,"resist":"fr"}]}`)
	spell(plainHarm, 0, "Plain Harm", "Target, Decrease STR by 10, 2min",
		`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":120,"stack":0,"level":60,"min_level":1,"req_equipment":"Any","effects":[{"kind":"stat","stat":"str","amount":-10}]}`)
	spell(nuke, 0, "Lava Breath", "Target, Decrease Hitpoints by 2000",
		`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"stack":0,"level":60,"min_level":1,"req_equipment":"Any","effects":[{"kind":"hp","amount":-2000,"resist":"fr"}]}`)
	spell(shows, 0, "Only Hits", "Target, Decrease Hitpoints by 5", "")
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, abilities) VALUES ('dragon', -1, ?)`,
		fmt.Sprintf(`[{"kind":"debuff","spell_id":%d,"every":120,"first":1,"no_cure":true},{"kind":"nuke","spell_id":%d,"every":30,"first":20}]`, dread, nuke)); err != nil {
		t.Fatal(err)
	}
	if got := r.assign("gnoll guard", "dragon"); got != 1 {
		t.Fatalf("%d creatures of the template", got)
	}
	defer func(f func() float64) { resistRand = f }(resistRand)
	resistRand = func() float64 { return 0.5 }
	guard := r.npc("Gnoll Guard")
	p, sess := r.player("Hero", guard.X+1, guard.Z)
	p.HP, p.FireR, p.Agi = 100000, 215, 300
	p.MaxHP = 100000
	effectOf := func() *ActiveEffect {
		for _, e := range p.Effects {
			if e.SpellID == dread {
				return e
			}
		}
		return nil
	}
	r.fight(guard, p.ServerID)
	r.tick(0)
	if p.hasEffect(dread) {
		t.Fatal("on before its first")
	}
	var lines []string
	r.tick(1 * time.Second) // begins
	r.tick(1*time.Second + castLand)
	lines = linesOf(drain(sess))
	if !p.hasEffect(dread) {
		t.Fatalf("not on after its cast: %q", lines)
	}
	if got := strings.Join(lines, "|"); !strings.Contains(got, "Gnoll Guard's Searing Dread takes hold of you.") {
		t.Errorf("its line: %q", got)
	}
	if got := strings.Join(lines, "|"); strings.Contains(got, "Searing Dread hits") {
		t.Errorf("it hit: %q", got)
	}
	if p.StatNow(StatFR) != 100 || p.StatNow(StatAgi) != 200 {
		t.Errorf("FR %d, AGI %d: want 100 and 200", p.StatNow(StatFR), p.StatNow(StatAgi))
	}
	if got := effectOf(); got == nil || !got.Rules.NoCure || !got.Until.Equal(r.at(1*time.Second+castLand+2*time.Minute)) {
		t.Errorf("its effect: %+v", got)
	}

	// no cure takes it off; the plain harm beside it goes, which shows the cures do work
	r.w.mu.Lock()
	r.w.addEffectLocked(p, &ActiveEffect{SpellID: plainHarm, Name: "Plain Harm", Until: r.at(10 * time.Minute), Mods: StatMods{Str: -10}, Rules: EffectRules{Harm: true}}, r.at(2*time.Second))
	cure := &castState{spell: CastSpell{SpellID: 9999, Def: SpellDef{Removes: []string{"harmful"}}}}
	if n := r.w.cureLocked(cure, p); n != 1 {
		t.Errorf("the cure took %d, want the plain harm alone", n)
	}
	if !p.hasEffect(dread) || p.hasEffect(plainHarm) {
		t.Errorf("after a spell's cure: debuff %v, plain harm %v", p.hasEffect(dread), p.hasEffect(plainHarm))
	}
	r.w.addEffectLocked(p, &ActiveEffect{SpellID: plainHarm, Name: "Plain Harm", Until: r.at(10 * time.Minute), Mods: StatMods{Str: -10}, Rules: EffectRules{Harm: true}}, r.at(2*time.Second))
	r.w.curePlayerLocked(p, 5)
	if !p.hasEffect(dread) || p.hasEffect(plainHarm) {
		t.Errorf("after a potion's cure: debuff %v, plain harm %v", p.hasEffect(dread), p.hasEffect(plainHarm))
	}
	r.w.mu.Unlock()

	// the nuke at its first, 2,000 before the FR the debuff left (100: 3/4 x 100/315 of it taken)
	drain(sess)
	r.tick(20 * time.Second)
	r.tick(20*time.Second + castLand)
	want := fmt.Sprintf("Gnoll Guard's Lava Breath hits you for %d (", int(math.Round(2000*(1-ResistShare(100)))))
	if got := strings.Join(linesOf(drain(sess)), "|"); !strings.Contains(got, want) {
		t.Errorf("the nuke's line: %q, want %q", got, want)
	}

	// kept over a logout, the rule with it
	kept := false
	for _, row := range savedEffects(p, r.at(30*time.Second)) {
		if row.SpellID == dread {
			var sm savedMods
			if err := json.Unmarshal([]byte(row.Mods), &sm); err != nil {
				t.Fatal(err)
			}
			if sm.Rules == nil || !sm.Rules.NoCure || sm.StatMods.FR != -115 {
				t.Errorf("as kept: %+v", sm)
			}
			kept = true
		}
	}
	if !kept {
		t.Error("not kept over a logout")
	}

	// the recast starts it again, one effect on
	r.tick(121 * time.Second)
	r.tick(121*time.Second + castLand)
	n := 0
	for _, e := range p.Effects {
		if e.SpellID == dread {
			n++
		}
	}
	if got := effectOf(); n != 1 || got == nil || !got.Until.Equal(r.at(121*time.Second+castLand+2*time.Minute)) {
		t.Errorf("after the recast: %d of it, %+v", n, got)
	}

	// a spell that takes no stat cannot be one
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, abilities) VALUES ('nostat', -1, ?)`,
		fmt.Sprintf(`[{"kind":"debuff","spell_id":%d,"every":120}]`, shows)); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll brute", "nostat")
	if got := r.w.ClassTemplateProblems(); !strings.Contains(strings.Join(got, "|"), "takes no stat") {
		t.Errorf("its problem: %q", got)
	}
}

// A debuff waits while a pet is what the creature fights, and a pet's own turn casts none.
func TestATemplatesDebuffWaitsForAPlayer(t *testing.T) {
	r := newTemplateRig(t)
	if _, err := r.db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast,
		eqprequire, spellname, spelldesc) VALUES (7001, 60, 0, 0, 16880, 0, 0, 0, 5, 1, 0, 0, 'Searing Dread', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT INTO spelleffect (spellid, line, fxdict, source, effects) VALUES (7001, 'x', 99, 'test', ?)`,
		`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":120,"stack":0,"level":60,"min_level":1,"req_equipment":"Any","effects":[{"kind":"stat","stat":"fr","amount":-115}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, abilities) VALUES ('dragon', -1, '[{"kind":"debuff","spell_id":7001,"every":120,"first":0,"no_cure":true}]')`); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll guard", "dragon")
	guard := r.npc("Gnoll Guard")
	pet := &NPC{ServerID: 3000, Name: "skeleton", Level: 20, HP: 3500, MaxHP: 3500, X: guard.X + 1, Y: guard.Y, Z: guard.Z, Owner: 77}
	r.w.NPCs[pet.ServerID] = pet
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	p, _ := r.player("Hero", guard.X+1, guard.Z)
	r.w.mu.Lock()
	casting := r.w.templateTurnLocked(guard, pet.ServerID, r.at(0))
	waiting := len(r.w.npcCasts)
	casting2 := r.w.templateTurnLocked(guard, p.ServerID, r.at(time.Second))
	r.w.mu.Unlock()
	if casting || waiting != 0 {
		t.Errorf("at a pet: casting %v, %d casts", casting, waiting)
	}
	if !casting2 {
		t.Error("at a player, due since the pet: no cast")
	}
}

// The debuff's forms: it names its spell, and no_cure is its alone.
func TestATemplatesDebuffForms(t *testing.T) {
	ok := database.ClassTemplate{Name: "boss", Class: 0, HPPct: 100, TakenPct: 100, MeleePct: 100,
		Abilities: []database.TemplateAbility{{Kind: database.AbilityDebuff, SpellID: 5, Every: 120, NoCure: true}}}
	if err := database.CheckClassTemplate(ok); err != nil {
		t.Errorf("a debuff: %v", err)
	}
	for name, a := range map[string]database.TemplateAbility{
		"a debuff of no spell": {Kind: database.AbilityDebuff, Every: 120},
		"no_cure on a nuke":    {Kind: database.AbilityNuke, SpellID: 5, Every: 120, NoCure: true},
	} {
		c := ok
		c.Abilities = []database.TemplateAbility{a}
		if database.CheckClassTemplate(c) == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// A creature fighting an enemy in its reach turns to it at its rate (petition 1177): a rogue that jumps
// behind stays behind for a moment, one circling it gets behind it and one standing before it does not, a swing does
// not snap it round, a larger creature turns the slower, and past its reach it faces the way it chases at once.
func TestACreatureTurnsAtItsRate(t *testing.T) {
	r := newTemplateRig(t)
	guard := r.npc("Gnoll Guard")
	p, _ := r.player("Hero", guard.X, guard.Z+3)
	const step = 100 * time.Millisecond
	at := time.Duration(0)
	run := func(d time.Duration, each func()) {
		for end := at + d; at < end; at += step {
			if each != nil {
				each()
			}
			r.tick(at)
		}
	}
	reset := func() {
		guard.Facing = 0
		guard.X, guard.Z = guard.SpawnX, guard.SpawnZ
		p.X, p.Z = guard.X, guard.Z+3
		r.fight(guard, p.ServerID)
		guard.endRound()
		guard.chase = chaseState{}
		run(step*3, nil)
	}
	reset()
	if behind(guard, p.X, p.Z) {
		t.Fatal("behind it at the start")
	}
	// jumps behind: 13.5 degrees a tick, about 13 ticks to come round
	p.X, p.Z = guard.X, guard.Z-3
	run(step*2, nil)
	if !behind(guard, p.X, p.Z) {
		t.Errorf("two ticks after jumping behind, the creature faces it: %.2f", guard.Facing)
	}
	run(step*20, nil)
	if behind(guard, p.X, p.Z) || math.Abs(float64(guard.Facing)-math.Pi) > 0.05 {
		t.Errorf("after two seconds it should face the player: %.2f", guard.Facing)
	}

	// standing before it, for as long as it likes: never behind
	reset()
	for i := 0; i < 40; i++ {
		run(step, nil)
		if behind(guard, p.X, p.Z) {
			t.Fatalf("behind it standing still before it, tick %d", i)
		}
	}

	// circling at 3 at the walk's run: behind within three seconds
	circle := func(speed float64, within time.Duration) time.Duration {
		t.Helper()
		reset()
		a, start := 0.0, at
		const radius = 3.0
		var when time.Duration
		run(within, func() {
			a += speed / radius * step.Seconds()
			p.X = guard.X + float32(radius*math.Sin(a))
			p.Z = guard.Z + float32(radius*math.Cos(a))
			if when == 0 && behind(guard, p.X, p.Z) {
				when = at - start
			}
		})
		if when == 0 {
			t.Errorf("circling at %.2f: never behind in %v", speed, within)
		}
		return when
	}
	slow, fast := circle(8.83, 4*time.Second), circle(11.48, 3*time.Second)
	if fast >= slow {
		t.Errorf("behind after %v at 8.83, %v at 11.48: the faster should be sooner", slow, fast)
	}
	t.Logf("behind after %v at the walk's run, %v at 11.48", slow, fast)

	// a swing does not snap it round in its fight
	reset()
	p.X, p.Z = guard.X, guard.Z-3
	before := guard.Facing
	r.w.mu.Lock()
	r.w.broadcastNPCSwingLocked(guard, p.ServerID, 0, 0)
	r.w.mu.Unlock()
	if guard.Facing != before {
		t.Errorf("a swing turned it from %.2f to %.2f", before, guard.Facing)
	}

	// past its reach it faces the way it chases at once
	p.X, p.Z = guard.X+15, guard.Z
	run(step*2, nil)
	if d := math.Abs(float64(guard.Facing - headingTo(p.X-guard.X, p.Z-guard.Z))); d > 0.01 {
		t.Errorf("chasing, it is %.2f off its enemy", d)
	}

	// a larger creature's reach is circled wider: it turns the slower for it
	if got, want := turnedInFight(&NPC{}, 3, 2, 4.5, 0.1), float32(npcTurnRate*0.1); math.Abs(float64(got-want)) > 1e-5 {
		t.Errorf("at the common reach: %.4f, want %.4f", got, want)
	}
	if got, want := turnedInFight(&NPC{}, 3, 2, 9, 0.1), float32(npcTurnRate*0.05); math.Abs(float64(got-want)) > 1e-5 {
		t.Errorf("at twice the reach: %.4f, want %.4f", got, want)
	}
	if got := turnedInFight(&NPC{}, 3, 20, 9, 0.1); got != 3 {
		t.Errorf("past its reach: %.4f, want it at once", got)
	}
	// the short way round, over north
	if got := turnToward(0.1, 2*math.Pi-0.1, 0.05); math.Abs(float64(got)-0.05) > 1e-5 {
		t.Errorf("the short way: %.4f", got)
	}
	if got := turnToward(0.02, 2*math.Pi-0.1, 0.05); math.Abs(float64(got)-(2*math.Pi-0.03)) > 1e-5 {
		t.Errorf("over north: %.4f", got)
	}
}

// A spell whose line says it cannot be resisted is not cut by any resist, the
// Earth Primeval's nuke (ticket 1196; the guide: "huge unresistable nuke"). The
// control: the same spell without the word is.
func TestATemplatesUnresistableSpell(t *testing.T) {
	for _, c := range []struct {
		line string
		want bool
	}{
		{"Target, Decrease Hitpoints by 11000, Unresistable", true},
		{"Target, Decrease Hitpoints by 11000", false},
	} {
		s := templateSpellOf(database.TemplateSpell{Pattern: database.SpellPatternRecord{SpellName: "Primeval Crush"}, Line: c.line})
		if s.unresistable != c.want {
			t.Errorf("%q: unresistable %v, want %v", c.line, s.unresistable, c.want)
		}
	}
}

// A template's kick on its own clock beside the special (a GM's petition 1249: Mr.
// Moogie's "kick every 5 seconds for 4k"): its first kick_first into the fight, then one every
// kick_every, each kick_damage, fixed and through any armour, with the special's visual. The
// control fights beside it: the same template with no kick never kicks.
func TestATemplatesKickComesOnItsClock(t *testing.T) {
	r := newTemplateRig(t)
	for _, q := range []string{
		`INSERT INTO classtemplates (name, class, special, special_damage, kick_damage, kick_every, kick_first) VALUES ('kicker', 0, '', 0, 4000, 5, 5)`,
		`INSERT INTO classtemplates (name, class, special, special_damage, kick_damage, kick_every, kick_first) VALUES ('plainwar', 0, '', 0, 0, 0, 0)`,
	} {
		if _, err := r.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	r.assign("gnoll brute", "kicker")
	r.assign("gnoll guard", "plainwar")
	brute, guard := r.npc("Gnoll Brute"), r.npc("Gnoll Guard")
	if brute.TemplateName() != "kicker" || guard.TemplateName() != "plainwar" {
		t.Fatalf("templates %q, %q", brute.TemplateName(), guard.TemplateName())
	}
	p, sess := r.player("Hero", 2001.5, 100)
	p.AC, p.HP, p.MaxHP = 3000, 1_000_000, 1_000_000
	q, qsess := r.player("Control", 3001.5, 100)
	q.HP, q.MaxHP = 1_000_000, 1_000_000
	r.fight(brute, p.ServerID)
	r.fight(guard, q.ServerID)
	var at []time.Duration
	for d := time.Duration(0); d <= 21*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		for _, f := range damageIndications(drain(sess)) {
			if f[0] == int64(r.objectID(brute.ServerID)) && f[1] == -4000 {
				at = append(at, d)
			}
		}
		for _, f := range damageIndications(drain(qsess)) {
			if f[1] == -4000 {
				t.Errorf("the control kicked at %v", d)
			}
		}
	}
	if want := []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second, 20 * time.Second}; fmt.Sprint(at) != fmt.Sprint(want) {
		t.Errorf("kicks of 4,000 at %v, want %v", at, want)
	}
}

// A template's fight_regen heals it each regeneration tick (six seconds) while
// it fights, to its maximum and no further (a GM's petition 1254: Mr.
// Moogie's "2000 HP per tick regeneration in combat"); the control, a template
// without it, heals nothing in its fight, as every creature did.
func TestATemplateHealsInItsFight(t *testing.T) {
	r := newTemplateRig(t)
	for _, q := range []string{
		`INSERT INTO classtemplates (name, class, special, special_damage, fight_regen) VALUES ('mender', 0, '', 0, 2000)`,
		`INSERT INTO classtemplates (name, class, special, special_damage, fight_regen) VALUES ('plainwar', 0, '', 0, 0)`,
	} {
		if _, err := r.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	r.assign("gnoll brute", "mender")
	r.assign("gnoll guard", "plainwar")
	brute, guard := r.npc("Gnoll Brute"), r.npc("Gnoll Guard")
	p, _ := r.player("Hero", 2001.5, 100)
	q, _ := r.player("Control", 3001.5, 100)
	for _, n := range []*NPC{brute, guard} {
		n.MaxHP, n.HP = 100000, 95000
	}
	r.fight(brute, p.ServerID)
	r.fight(guard, q.ServerID)
	var got []int
	for i := 1; i <= 4; i++ {
		r.w.mu.Lock()
		r.w.wakeNPCLocked(brute)
		r.w.wakeNPCLocked(guard)
		r.w.TickCount = uint64(i) * uint64(RegenInterval/(100*time.Millisecond))
		r.w.npcRegenSystem(r.at(time.Duration(i) * RegenInterval))
		r.w.mu.Unlock()
		got = append(got, brute.HP)
		if guard.HP != 95000 {
			t.Fatalf("the control healed in its fight: %d", guard.HP)
		}
	}
	if want := []int{97000, 99000, 100000, 100000}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("hit points a tick %v, want %v", got, want)
	}
}

// A template's run_speed is its pace in a chase (petition 1254: Mr. Moogie's
// "double that of spirit of the wolf", 22.97 a second); the control, a
// template without it, runs the creatures' 9.9.
func TestATemplateRunsAtItsSpeed(t *testing.T) {
	r := newTemplateRig(t)
	for _, q := range []string{
		`INSERT INTO classtemplates (name, class, special, special_damage, run_speed) VALUES ('sprinter', 0, '', 0, 22.966667)`,
		`INSERT INTO classtemplates (name, class, special, special_damage, run_speed) VALUES ('plainwar', 0, '', 0, 0)`,
	} {
		if _, err := r.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	r.assign("gnoll brute", "sprinter")
	r.assign("gnoll guard", "plainwar")
	brute, guard := r.npc("Gnoll Brute"), r.npc("Gnoll Guard")
	p, _ := r.player("Hero", 2060, 100)
	q, _ := r.player("Control", 3060, 100)
	p.HP, p.MaxHP, q.HP, q.MaxHP = 1_000_000, 1_000_000, 1_000_000, 1_000_000
	r.fight(brute, p.ServerID)
	r.fight(guard, q.ServerID)
	r.tick(0)
	bx, gx := brute.X, guard.X
	for d := 100 * time.Millisecond; d <= time.Second; d += 100 * time.Millisecond {
		r.w.TickCount++
		r.tick(d)
	}
	if run := brute.X - bx; run < 22 || run > 23.5 {
		t.Errorf("the sprinter ran %.2f in a second, want 22.97", run)
	}
	if run := guard.X - gx; run < 8.5 || run > 9.2 {
		t.Errorf("the control ran %.2f in a second, want 8.83 (NPCChaseSpeed)", run)
	}
}

// SetNPCOn (a trigger's sic) starts a fight between two NPCs: the one set on the
// other hits it, and the other fights back (guards.go's fight between NPCs). The
// control: a third NPC beside them, set on no one, is in no fight.
func TestAnNPCSetOnAnotherFightsAndIsFoughtBack(t *testing.T) {
	r := newTemplateRig(t)
	brute, guard, mage := r.npc("Gnoll Brute"), r.npc("Gnoll Guard"), r.npc("Gnoll Mage")
	guard.X, guard.Z, guard.SpawnX, guard.SpawnZ = brute.X+3, brute.Z, brute.X+3, brute.Z
	mage.X, mage.Z, mage.SpawnX, mage.SpawnZ = brute.X, brute.Z+3, brute.X, brute.Z+3
	for _, n := range []*NPC{brute, guard, mage} {
		n.HP, n.MaxHP = 100000, 100000
	}
	if name, ok := r.w.SetNPCOn(brute.ServerID, "gnoll guard", 30, false); !ok || name != "Gnoll Guard" {
		t.Fatalf("SetNPCOn: %q %v", name, ok)
	}
	for d := time.Duration(0); d <= 20*time.Second; d += 100 * time.Millisecond {
		r.w.TickCount++
		r.tick(d)
	}
	if guard.HP >= guard.MaxHP || guard.CurrentEnemy != brute.ServerID {
		t.Errorf("the guard: HP %d of %d, enemy %d; want hit, and fighting the brute %d", guard.HP, guard.MaxHP, guard.CurrentEnemy, brute.ServerID)
	}
	if brute.HP >= brute.MaxHP {
		t.Errorf("the brute was never hit back: HP %d of %d", brute.HP, brute.MaxHP)
	}
	if mage.CurrentEnemy != 0 || mage.HP != mage.MaxHP {
		t.Errorf("the control: enemy %d, HP %d of %d", mage.CurrentEnemy, mage.HP, mage.MaxHP)
	}
	if _, ok := r.w.SetNPCOn(brute.ServerID, "Nobody Here", 30, false); ok {
		t.Error("SetNPCOn found a Nobody Here")
	}
}

// A template's debuff whose spell has a damage tick puts a damage over time on
// the player it fights (a GM's petition 1259: the Ebony Recluse's
// "poison dot that lasts 30 seconds ... that ticks for 300"): the effect lands
// with its tick, each tick takes the figure less the player's resist to its
// element (its tick's resist, poison) and says it, every six seconds; a
// tick whose creature is dead does nothing. The control: a stat debuff (the test
// above) puts no tick on.
func TestATemplatesDebuffCanPoison(t *testing.T) {
	r := newTemplateRig(t)
	const venom = 7101
	if _, err := r.db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast,
		eqprequire, spellname, spelldesc) VALUES (?, 50, 0, 0, 16880, 0, 0, 0, 5, 1, 0, 0, 'Recluse Venom', '')`, venom); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT INTO spelleffect (spellid, line, fxdict, source, effects) VALUES (?, 'Target, Decrease HP per tic by 300, 30sec', 99, 'test',
		'{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":30,"stack":0,"level":50,"min_level":1,"req_equipment":"Any","effects":[{"id":"F1","type":"Dmg/Heal","kind":"hp_tick","amount":-300,"resist":"pr"}]}')`, venom); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, abilities) VALUES ('venomous', -1, ?)`,
		fmt.Sprintf(`[{"kind":"debuff","spell_id":%d,"every":30,"first":1}]`, venom)); err != nil {
		t.Fatal(err)
	}
	if got := r.assign("gnoll guard", "venomous"); got != 1 {
		t.Fatalf("%d creatures of the template", got)
	}
	defer func(f func() float64) { resistRand = f }(resistRand)
	resistRand = func() float64 { return 0.5 }
	guard := r.npc("Gnoll Guard")
	p, sess := r.player("Hero", guard.X+1, guard.Z)
	p.HP, p.MaxHP = 100000, 100000
	r.fight(guard, p.ServerID)
	effects := func(d time.Duration) {
		r.w.mu.Lock()
		r.w.effectSystem(r.at(d))
		r.w.mu.Unlock()
	}
	r.tick(0)
	r.tick(1 * time.Second)
	hp0 := p.HP
	r.tick(1*time.Second + castLand)
	var ae *ActiveEffect
	for _, e := range p.Effects {
		if e.SpellID == venom {
			ae = e
		}
	}
	if ae == nil || ae.HPTick != -300 || ae.npcFoe != guard.ServerID || ae.npcResist != StatPR {
		t.Fatalf("its effect: npcFoe %d (guard %d), npcResist %v (want %v), HPTick %d (lines %q)", ae.npcFoe, guard.ServerID, ae.npcResist, StatPR, ae.HPTick, linesOf(drain(sess)))
	}
	lines := linesOf(drain(sess)) // the first tick comes as it lands
	start := 1*time.Second + castLand
	for d := start; d <= start+31*time.Second; d += time.Second {
		effects(d)
	}
	lines = append(lines, linesOf(drain(sess))...)
	ticks := 0
	for _, l := range lines {
		if strings.Contains(l, "Gnoll Guard's Recluse Venom hits you for 300") {
			ticks++
		}
	}
	// a damage over time's first tick lands once (the workbook's twice is a HoT's
	// and a PoT's: Heirloom petition 3353), then one every 6 s
	melee := (hp0 - p.HP) - 300*ticks
	if ticks != 5 || melee < 0 || melee > 300 {
		t.Fatalf("%d ticks of 300 in its 30 s, %d taken: want 5 (one as it lands, then every 6 s): %q", ticks, hp0-p.HP, lines)
	}
	if p.hasEffect(venom) {
		t.Error("still on past its 30 s")
	}

	// a fresh one, then the creature dies: no tick lands after
	r.w.mu.Lock()
	r.w.addEffectLocked(p, &ActiveEffect{SpellID: venom, Name: "Recluse Venom", Caster: guard.ServerID, Until: r.at(10 * time.Minute),
		NextTick: r.at(2 * time.Minute), HPTick: -300, npcFoe: guard.ServerID, npcResist: StatPR}, r.at(2*time.Minute))
	guard.Dead = true
	r.w.mu.Unlock()
	before := p.HP
	for d := 2 * time.Minute; d <= 2*time.Minute+20*time.Second; d += time.Second {
		effects(d)
	}
	if p.HP != before {
		t.Errorf("a dead creature's poison took %d", before-p.HP)
	}
}

// An ability's classes (petition 1900, the dungeons' tiers of the creature's
// own class): only a creature of one of them casts it, by its book or by the
// spell it pins; every class without them, as before. A bad class is refused.
func TestATemplatesAbilityCastByItsClassesAlone(t *testing.T) {
	r := newTemplateRig(t)
	r.npc("Gnoll Mage").Class = 13
	r.npc("Gnoll Necro").Class = 11
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, abilities) VALUES
		('tier', -1, '[{"kind":"nuke","every":10,"classes":[13]},{"kind":"nuke","spell":"fire bolt","every":10,"classes":[13]}]'),
		('open', -1, '[{"kind":"nuke","every":10}]')`); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll mage", "tier")
	r.assign("gnoll necro", "tier")
	mage, necro := r.npc("Gnoll Mage"), r.npc("Gnoll Necro")
	p, _ := r.player("Hero", 1001.5, 100)
	q, _ := r.player("Other", 101.5, 100)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if s := mage.tmpl.abilities[0].spellFor(13, 20); s == nil {
		t.Error("the wizard's book gives its own class nothing")
	}
	if s := necro.tmpl.abilities[0].spellFor(11, 20); s != nil {
		t.Errorf("a necromancer's book gives an ability of the wizard's alone %q", s.Name)
	}
	if !r.w.templateCastLocked(mage, 1, p.ServerID, r.at(0)) {
		t.Error("the wizard does not cast its pinned spell")
	}
	if r.w.templateCastLocked(necro, 1, q.ServerID, r.at(0)) {
		t.Error("a necromancer cast the wizard's pinned spell")
	}
	r.w.mu.Unlock()
	r.assign("gnoll necro", "open")
	r.w.mu.Lock()
	if s := necro.tmpl.abilities[0].spellFor(11, 20); s == nil {
		t.Error("with no classes a necromancer's nuke finds nothing")
	}
	if _, err := database.ParseTemplateAbilities(`[{"kind":"nuke","every":10,"classes":[15]}]`); err == nil {
		t.Error("class 15 was taken")
	}
}
