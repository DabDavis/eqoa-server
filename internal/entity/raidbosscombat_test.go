package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func TestRaidBossCombatOnLoadAndSpawn(t *testing.T) {
	db := keepNPCDB(t)
	w := NewWorld()
	n := &NPC{ServerID: 1, Name: "Lord Nagafen$"}
	w.putNPCLocked(n)
	if _, err := w.LoadCharmRules(db); err != nil {
		t.Fatal(err)
	}
	if !n.raidBossCombat() || n.chaseSpeed() != RunSpeed*speedBuff || n.runSpeed() != n.chaseSpeed() {
		t.Fatal("listed boss missed at startup")
	}
	copy := &NPC{ServerID: 2, Name: "LORD NAGAFEN", Instance: 4, Temporary: true}
	w.putNPCLocked(copy)
	if !copy.raidBossCombat() {
		t.Fatal("new boss copy missed")
	}
	n.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{RunSpeed: 15}}
	if n.chaseSpeed() != 15 || n.runSpeed() != 15 {
		t.Fatal("faster scripted run slowed")
	}
	w.setRaidBossCombat(nil)
	if n.raidBossCombat() || copy.raidBossCombat() || copy.chaseSpeed() != NPCChaseSpeed {
		t.Fatal("stale protections after list removal")
	}
}

func TestRaidBossCombatLevel60EpicPace(t *testing.T) {
	w := NewWorld()
	if _, err := w.LoadCharmRules(keepNPCDB(t)); err != nil {
		t.Fatal(err)
	}
	// The quest level is 60. Boss levels on the two shards range from 62 to 67.
	epics := map[string]int{
		"Ahriaana the Ultimate": 66, "Aktana the Flamekissed": 65,
		"An Ancient Corpse": 62, "Avatar of Hate": 65, "Avatar of Love": 63,
		"Cyrcalis": 65, "Megametamilipizon": 65, "Synder of the Indigo": 67,
		"Vylinnuza of the Tide": 63,
	}
	now := time.Unix(1800000000, 0)
	caster := &Player{Level: 60}
	charm := captivation()
	for name, level := range epics {
		b := &NPC{ServerID: 1, Name: name + "$", Level: level, Temporary: true, Instance: 2}
		w.putNPCLocked(b)
		if b.chaseSpeed() != NPCChaseSpeed || b.runSpeed() != NPCRunSpeed {
			t.Errorf("%s: chase %v, reset %v", name, b.chaseSpeed(), b.runSpeed())
		}
		b.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{RunSpeed: 10}}
		if b.chaseSpeed() != 10 || b.runSpeed() != 10 {
			t.Errorf("%s: lost explicit run speed", name)
		}
		for _, effect := range []*ActiveEffect{{Root: true}, {Snare: true}} {
			if w.rootResistLocked(caster, nil, b, effect, now) || effect.Root || effect.Snare {
				t.Errorf("%s: movement control landed", name)
			}
		}
		if w.charmStartLocked(&charm, []EntityID{b.ServerID}) != charmCannot || w.charmResistLocked(b, now) != 100 {
			t.Errorf("%s: charm protection lost", name)
		}
	}
	// A level 60 NPC and a god spoken to in an epic quest still get SoW.
	for _, name := range []string{"Lady Vox", "Erollisi Marr"} {
		b := &NPC{ServerID: 1, Name: name, Level: 60}
		w.putNPCLocked(b)
		if b.chaseSpeed() != RunSpeed*speedBuff || b.runSpeed() != RunSpeed*speedBuff {
			t.Errorf("%s: lost innate SoW", name)
		}
	}
}

func TestRaidBossCombatScope(t *testing.T) {
	w := NewWorld()
	w.setRaidBossCombat([]string{"lord nagafen"})
	w.SetRaidBossNames([]string{"raid add"})
	tier := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "dungeon boss", HPPct: RaidBossHPPct}}
	for _, tc := range []struct {
		name string
		n    *NPC
		want bool
	}{
		{"loot and HP alone", &NPC{Name: "raid add", tmpl: tier}, false},
		{"group dungeon boss", &NPC{Instance: 1, tmpl: tier}, false},
		{"trigger add", &NPC{Instance: 1, stepPlaced: true}, false},
		{"heroic raid boss", &NPC{Instance: 1, stepPlaced: true, tmpl: tier}, true},
		{"mythic", &NPC{mythic: &mythicFight{}}, true},
		{"twin", &NPC{skyTwins: &skyTwinsFight{}}, true},
		{"king", &NPC{icetombKing: true}, true},
		{"pet", &NPC{Name: "Lord Nagafen", Owner: 7}, false},
		{"creature pet", &NPC{Name: "Lord Nagafen", petOf: 7}, false},
		{"summon", &NPC{Name: "Lord Nagafen", add: &addTie{}}, false},
	} {
		w.applyRaidBossCombatLocked(tc.n)
		if tc.n.raidBossCombat() != tc.want {
			t.Errorf("%s: want boss %v", tc.name, tc.want)
		}
	}
}

func TestRaidBossCombatPetAreaRoot(t *testing.T) {
	c := rootRig(t, rootBalance(0, 0))
	w, b := c.w, c.npc
	b.Name = "Lady Vox"
	w.setRaidBossCombat([]string{"lady vox"})
	guard := &NPC{ServerID: 777, Name: "Guard", X: b.X + 2, Y: b.Y, Z: b.Z, HP: 500}
	w.putNPCLocked(guard)
	w.SpatialIndex.Insert(guard.ServerID, guard.X, guard.Z)
	pet := &NPC{ServerID: 778, Owner: c.p.ServerID, X: b.X, Y: b.Y, Z: b.Z}
	spell := rootSpell()
	spell.Area = SpellArea{Centre: AreaOnTarget, Radius: 12}
	w.petRootLocked(&petState{owner: c.p, npc: pet}, b, &spell, 0, c.t0)
	if b.rooted(c.t0) || !guard.rooted(c.t0) {
		t.Fatal("only the guard should take the area root")
	}
}

func TestRaidBossCombatResistsAndKeepsRunning(t *testing.T) {
	c := rootRig(t, rootBalance(0, 0))
	w, b, p, now := c.w, c.npc, c.p, c.t0
	b.Name = "Lord Nagafen"
	old := &ActiveEffect{Root: true, Snare: true, HPTick: -8, Until: now.Add(time.Minute)}
	old.Rules.SpeedPct = -80
	b.Effects = []*ActiveEffect{old}
	w.setRaidBossCombat([]string{"lord nagafen"})
	if b.rooted(now) || b.snareFactor(now) != 1 || old.HPTick != -8 {
		t.Fatal("live refresh should remove movement penalties only")
	}
	b.Effects = nil
	w.SetCharmRules(map[string]database.CharmRule{"lord nagafen": {Charmable: true}})
	charm := captivation()
	if w.charmStartLocked(&charm, []EntityID{b.ServerID}) != charmCannot || w.charmResistLocked(b, now) != 100 {
		t.Fatal("charm must fail at selection and landing")
	}
	hp := b.HP
	w.landOnNPCLocked(&castState{spell: thornyRoot(), caster: p.ServerID, targets: []EntityID{b.ServerID}}, p, c.sess, b, now)
	if b.HP != hp-22 {
		t.Fatalf("damaging root hit for %d", hp-b.HP)
	}
	slow := &WeaponProc{Kind: ProcSnare, SnarePct: 75}
	w.weaponHoldLocked(c.sess, p, slow, b, now)
	w.weaponHoldLocked(c.sess, p, &WeaponProc{Kind: ProcRoot}, b, now)
	m := &mercState{npc: &NPC{ServerID: 777}, owner: p, body: p}
	root := rootSpell()
	w.mercHarmLocked(m, &root, b, now)
	w.mercHarmLocked(m, &weaponSnareCast(p, slow, b.ServerID).spell, b, now)
	mixed := &ActiveEffect{HPTick: -42}
	mixed.Rules.SpeedPct = -85
	if !w.rootResistLocked(p, nil, b, mixed, now) || mixed.HPTick != -42 || mixed.Rules.SpeedPct != 0 {
		t.Fatal("percentage snare should leave only damage")
	}
	if b.rooted(now) || b.snared(now) || b.snareFactor(now) != 1 || len(b.Effects) != 0 {
		t.Fatalf("boss kept movement effects: %+v", b.Effects)
	}
	w.chaseLocked(b, b.X, b.Y, b.Z+25, 0, 0, now)
	z := b.Z
	w.chaseLocked(b, b.X, b.Y, z+25, 0, 0, now.Add(500*time.Millisecond))
	if got := b.Z - z; absf(got-RunSpeed*speedBuff/2) > .001 {
		t.Fatalf("boss moved %.3f in half a second after a hit", got)
	}
}
