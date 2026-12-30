package entity

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// levelCamp is a world with a camp of n rows of name at level in world, ids from 9001, its level
// rule at spread.
func levelCamp(t *testing.T, spread, n int, name string, level int, world int) (*World, []*NPC) {
	t.Helper()
	w := NewWorld()
	w.SetLevelSpread(spread)
	npcs := make([]*NPC, n)
	for i := range npcs {
		if _, err := w.UpsertNPC(levelRow(9001+i, name, level, world), 0); err != nil {
			t.Fatal(err)
		}
		npcs[i] = w.NPCs[EntityID(9001+i)]
	}
	return w, npcs
}

func levelRow(id int, name string, level, world int) *database.NPCRecord {
	return &database.NPCRecord{ID: id, World: world, NPCName: name, NPCLevel: level,
		XCoord: 12000 + 3*float32(id-9001), YCoord: 50, ZCoord: 12000, ModelID: 2909774932}
}

// nextLife kills npc and brings it back.
func nextLife(w *World, npc *NPC) {
	npc.Dead, npc.HP = true, 0
	w.respawnNPCLocked(npc)
}

// livesOf is how often npc had each level over so many lives, its figures checked each life to
// be a row of that level's.
func livesOf(t *testing.T, w *World, npc *NPC, lives int) map[int]int {
	t.Helper()
	seen := map[int]int{}
	for i := range lives {
		nextLife(w, npc)
		l := npc.Level
		seen[l]++
		hp := w.balance.NPCMaxHP(l)
		if tm := npc.tmpl; tm != nil {
			hp = int(float64(hp)*float64(tm.HPPct)/100 + 0.5)
		}
		if npc.Dead || npc.MaxHP != hp || npc.HP != hp || npc.OffMod != NPCOffMod(l) || npc.DefMod != NPCDefMod(l) || npc.WeaponDamage != NPCWeaponDamage(l) {
			t.Fatalf("life %d at level %d: dead %v, HP %d/%d want %d, off %d def %d weapon %d: not a row of that level's",
				i, l, npc.Dead, npc.HP, npc.MaxHP, hp, npc.OffMod, npc.DefMod, npc.WeaponDamage)
		}
	}
	return seen
}

// A camp's creature draws one of three levels each life, each as likely, round its row's; the
// rule off (the control), its row's every life.
func TestCampLevelsVary(t *testing.T) {
	const lives = 3000
	w, camp := levelCamp(t, 1, 4, "pickclaw soldier", 27, 0)
	seen := livesOf(t, w, camp[0], lives)
	if len(seen) != 3 {
		t.Fatalf("levels seen %v, want 26, 27 and 28", seen)
	}
	for l := 26; l <= 28; l++ {
		if n := seen[l]; n < lives/3-150 || n > lives/3+150 { // some six deviations of the draw
			t.Errorf("level %d on %d of %d lives, want about a third: %v", l, n, lives, seen)
		}
	}
	if camp[0].ownLevel() != 27 {
		t.Errorf("after %d lives its row's level reads %d", lives, camp[0].ownLevel())
	}
	off, still := levelCamp(t, 0, 4, "pickclaw soldier", 27, 0)
	if seen := livesOf(t, off, still[0], 200); len(seen) != 1 || seen[27] != 200 {
		t.Errorf("the rule off: %v", seen)
	}
}

// What keeps its row's level under the server's own rule, each beside a camp of the same rows that
// does not.
func TestLevelsThatStay(t *testing.T) {
	stays := func(what string, w *World, npc *NPC) {
		t.Helper()
		if seen := livesOf(t, w, npc, 60); len(seen) != 1 || seen[npc.ownLevel()] != 60 {
			t.Errorf("%s: levels %v, want its row's %d alone", what, seen, npc.ownLevel())
		}
	}
	varies := func(what string, w *World, npc *NPC) {
		t.Helper()
		if seen := livesOf(t, w, npc, 200); len(seen) != 3 {
			t.Errorf("%s: levels %v, want three", what, seen)
		}
	}
	w, camp := levelCamp(t, 1, 2, "spectral guardian", 27, 0)
	stays("a name on two rows", w, camp[0])
	w, camp = levelCamp(t, 1, 3, "spectral guardian", 27, 0)
	varies("a name on three rows", w, camp[0])
	w, camp = levelCamp(t, 1, 3, "Madam Widow", 27, 0)
	stays("a capitalised name on three rows (named)", w, camp[0])
	w, camp = levelCamp(t, 1, 4, "Deathfist reaver", 27, 0)
	varies("a capitalised name on four", w, camp[0])
	w, camp = levelCamp(t, 1, 4, "decaying skeleton", levelRollFrom-1, 0)
	stays("a row of the first yards", w, camp[0])
	w, camp = levelCamp(t, 1, 4, "decaying skeleton", levelRollFrom, 0)
	varies("the first level past them", w, camp[0])
	w, camp = levelCamp(t, 1, 4, "pickclaw soldier", 27, int(rollLands)+1)
	stays("a world that is none of the lands", w, camp[0])

	w, camp = levelCamp(t, 1, 4, "pickclaw soldier", 27, 0)
	camp[0].NPCType |= 0x80
	stays("one players talk to", w, camp[0])
	camp[1].listedRaidBoss = true
	stays("a raid's boss", w, camp[1])
	camp[2].RareRow = 9004
	stays("a placeholder's rare", w, camp[2])
	varies("the fourth of them", w, camp[3])

	for pct, want := range map[int]int{levelRollRaidPct: 1, levelRollRaidPct - 1: 3} {
		w, camp = levelCamp(t, 1, 4, "fire goblin", 40, 0)
		w.templates.byName = map[string]*ClassTemplate{"x": {ClassTemplate: database.ClassTemplate{Name: "x", Class: -1, HPPct: pct, MeleePct: 100, TakenPct: 100}}}
		w.templates.use = map[string]string{"fire goblin": "x"}
		w.applyTemplateLocked(camp[0])
		if seen := livesOf(t, w, camp[0], 200); len(seen) != want {
			t.Errorf("a template of %d%% of the hit points: levels %v, want %d", pct, seen, want)
		}
	}
}

// A GM's row of npclevelrange sets a name's own range, one creature's row ahead of it, over what
// the server's rule leaves alone too, and with the server's rule off; the table is read again as
// a GM changes it.
func TestLevelRangeTable(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "eqoa.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	levels := func(w *World, npc *NPC) (lo, hi, of int) {
		seen := livesOf(t, w, npc, 400)
		lo = 1 << 20
		for l := range seen {
			lo, hi = min(lo, l), max(hi, l)
		}
		return lo, hi, len(seen)
	}
	exec(`INSERT INTO npclevelrange (name, below, above) VALUES ('Cracktooth Warrior', 2, 2), ('#9002', 0, 0), ('#9003', 0, 40), ('  ', 1, 1)`)
	for _, spread := range []int{0, 1} {
		w, camp := levelCamp(t, spread, 3, "cracktooth warrior", 23, 0)
		if n, err := w.LoadLevelRanges(db); err != nil || n != 3 {
			t.Fatalf("read %d rows, %v; want 3 (the blank name left out)", n, err)
		}
		if lo, hi, of := levels(w, camp[0]); lo != 21 || hi != 25 || of != 5 {
			t.Errorf("spread %d: the name's rows %d to %d (%d levels), want 21 to 25", spread, lo, hi, of)
		}
		if lo, hi, _ := levels(w, camp[1]); lo != 23 || hi != 23 {
			t.Errorf("spread %d: its row's own 0 and 0: %d to %d, want 23", spread, lo, hi)
		}
		if lo, hi, _ := levels(w, camp[2]); lo != 23 || hi != 23+database.LevelRangeMost {
			t.Errorf("spread %d: 40 over held to %d: %d to %d", spread, database.LevelRangeMost, lo, hi)
		}
	}
	// one of a kind and of the first yards, under its own row never below level 1
	w, one := levelCamp(t, 1, 1, "Boss Hurg", 2, 7)
	exec(`INSERT INTO npclevelrange (name, below, above) VALUES ('boss hurg', 5, 1)`)
	if lo, hi, _ := levels(w, one[0]); lo != 2 || hi != 2 {
		t.Errorf("before the table is read again: %d to %d", lo, hi)
	}
	if _, err := w.LoadLevelRanges(db); err != nil {
		t.Fatal(err)
	}
	if lo, hi, _ := levels(w, one[0]); lo != 1 || hi != 3 {
		t.Errorf("a name's own range over the rule's: %d to %d, want 1 to 3", lo, hi)
	}
}

// The first lives are drawn at the start, the edit of a row shows the level typed, a reload of
// the table leaves alone what only drew another level, and a copy is made at its row's.
func TestLevelsAtStartEditAndCopy(t *testing.T) {
	w, camp := levelCamp(t, 1, 300, "gnoll scout", 20, 0)
	for _, npc := range camp {
		if npc.Level != 20 {
			t.Fatalf("a row just made stands at %d", npc.Level)
		}
	}
	c := w.RollLevels()
	if c.Of != 300 || c.Vary != 300 || c.Under < 60 || c.Above < 60 || c.Under+c.Above > 260 {
		t.Errorf("the start's draw: %+v", c)
	}
	var over *NPC
	for _, npc := range camp {
		if npc.Level == 21 {
			over = npc
		}
	}
	fresh := NPCFromRecord(levelRow(int(over.ServerID), "gnoll scout", 20, 0), 0, w.rangedModels)
	w.applyNPCSettingsLocked(fresh)
	if !npcSameRecord(over, fresh) {
		t.Error("a reload takes a creature whose level alone was drawn for a changed one")
	}
	other := NPCFromRecord(levelRow(int(over.ServerID), "gnoll scout", 21, 0), 0, w.rangedModels)
	w.applyNPCSettingsLocked(other)
	if npcSameRecord(over, other) {
		t.Error("a row changed to the level its creature happens to have passes for unchanged")
	}
	cp := w.spawnCopyLocked(over, 12000, 50, 12100, 0, 0)
	if cp.Level != 20 || cp.MaxHP != w.balance.NPCMaxHP(20) || cp.HP != cp.MaxHP || cp.WeaponDamage != NPCWeaponDamage(20) {
		t.Errorf("a copy of one standing at 21: level %d, HP %d/%d", cp.Level, cp.HP, cp.MaxHP)
	}
	if over.Level != 21 {
		t.Errorf("the original went to %d", over.Level)
	}
	// its corpse left where it fell is of the life that ended, its loot its row's, over a restart too
	hp := over.MaxHP
	over.HP, over.Dead, over.DeathTime = 0, true, time.Now()
	body := w.leaveCorpseLocked(over)
	if body.Level != 21 || body.MaxHP != hp || body.LootLevel() != 20 || over.LootLevel() != 20 {
		t.Errorf("a corpse left by one of 21: level %d (%d HP), loot's %d", body.Level, body.MaxHP, body.LootLevel())
	}
	copies := w.KeepCopies()
	if len(copies) != 1 || copies[0].Level != 21 || copies[0].Draw != 1 {
		t.Fatalf("the corpse kept: %+v", copies)
	}
	b, _ := levelCamp(t, 1, 300, "gnoll scout", 20, 0)
	b.RollLevels()
	ids, lost := b.RestoreCopies(copies)
	if c := b.NPCs[ids[EntityID(copies[0].ID)]]; lost != 0 || c == nil || c.Level != 21 || c.LootLevel() != 20 {
		t.Errorf("the corpse back (%d lost): %+v", lost, c)
	}
	nextLife(w, over)
	if _, err := w.UpsertNPC(levelRow(int(over.ServerID), "gnoll scout", 25, 0), 0); err != nil {
		t.Fatal(err)
	}
	if over.Level != 25 || over.ownLevel() != 25 {
		t.Errorf("a row's edit to 25 stands at %d", over.Level)
	}
	if seen := livesOf(t, w, over, 200); len(seen) != 3 || seen[24] == 0 || seen[26] == 0 {
		t.Errorf("after the edit: %v", seen)
	}
	// rows that go: the two left of the name are one of a kind
	for _, npc := range camp[2:] {
		w.RemoveNPC(npc.ServerID)
	}
	if seen := livesOf(t, w, camp[0], 60); len(seen) != 1 {
		t.Errorf("a name left on two rows: %v", seen)
	}
}

// A keep restart carries the level of a creature it carries for something else, dead or hurt,
// and of a charmed one; one whole on its spawn is not in the file for its level, and one the file
// has at its row's level is put back at it, whatever the start drew. A file from before, and a
// row changed since, give the row's.
func TestLevelsOverARestart(t *testing.T) {
	w, camp := levelCamp(t, 1, 4, "gnoll scout", 20, 0)
	hurt, dead, whole, even := camp[0], camp[1], camp[2], camp[3]
	for _, npc := range camp[:3] {
		w.drawnLevelLocked(npc, 21)
	}
	hurt.HP = hurt.MaxHP / 2
	even.HP = even.MaxHP / 2
	dead.HP, dead.Dead, dead.DeathTime = 0, true, time.Now()
	kept := w.KeepNPCs()
	if len(kept) != 3 {
		t.Fatalf("%d kept, want the hurt two and the dead one", len(kept))
	}
	byID := map[uint32]KeptNPC{}
	for _, k := range kept {
		byID[k.ID] = k
	}
	if byID[uint32(hurt.ServerID)].LifeLevel != 21 || byID[uint32(dead.ServerID)].LifeLevel != 21 || byID[uint32(even.ServerID)].LifeLevel != 0 {
		t.Fatalf("levels kept: %+v", kept)
	}
	if _, in := byID[uint32(whole.ServerID)]; in {
		t.Error("one whole on its spawn is carried for its level")
	}
	restart := func(level int, kept []KeptNPC) []*NPC {
		b, back := levelCamp(t, 1, 4, "gnoll scout", level, 0)
		for _, npc := range back {
			b.drawnLevelLocked(npc, level-1) // what the start drew
		}
		b.RestoreNPCs(kept)
		return back
	}
	back := restart(20, kept)
	if n := back[0]; n.Level != 21 || n.HP != hurt.HP || n.MaxHP != hurt.MaxHP {
		t.Errorf("the hurt one back at level %d, %d/%d, want 21, %d/%d", n.Level, n.HP, n.MaxHP, hurt.HP, hurt.MaxHP)
	}
	if n := back[1]; n.Level != 21 || !n.Dead || n.HP != 0 {
		t.Errorf("the dead one back at level %d, dead %v", n.Level, n.Dead)
	}
	if n := back[2]; n.Level != 19 {
		t.Errorf("one not in the file is at %d, want the start's draw", n.Level)
	}
	if n := back[3]; n.Level != 20 || n.HP != even.HP || n.MaxHP != even.MaxHP {
		t.Errorf("one the file has at its row's level back at %d, %d/%d", n.Level, n.HP, n.MaxHP)
	}
	if n := restart(40, kept)[0]; n.Level != 40 {
		t.Errorf("a level kept of a row since changed to 40: %d", n.Level)
	}
	old := append([]KeptNPC(nil), kept...)
	for i := range old {
		old[i].LifeLevel = 0
	}
	if n := restart(20, old)[0]; n.Level != 20 {
		t.Errorf("a file from before the levels: %d, want the row's", n.Level)
	}
}

// A charmed creature keeps the level it was charmed at: through its charm, over a restart, and
// (its charm's end, no death) after it.
func TestCharmedLevelStays(t *testing.T) {
	r, _, _ := charmRig(t)
	n := r.enemy
	r.w.SetLevelSpread(1)
	own := n.Level
	r.w.levels.ranges = map[string]database.LevelRange{n.classKey(): {Below: 1, Above: 1}}
	k := KeptPet{NPC: uint32(n.ServerID), Name: n.Name, World: n.World, Home: n.World, HPPct: 1, LifeLevel: own + 1}
	if !r.w.RestorePet(r.sess, k, nil, r.at(0)) || n.Level != own+1 {
		t.Fatalf("a kept charm's creature back at %d, want %d", n.Level, own+1)
	}
	if p := r.w.keptPetLocked(r.p, r.at(0)); p == nil || p.LifeLevel != own+1 {
		t.Fatalf("the charm kept again: %+v", p)
	}
	r.w.rollLevelLocked(n) // no draw while it is someone's: the band is none
	if below, above := r.w.levelBandLocked(n); below+above != 0 {
		t.Errorf("a charmed creature's band is %d and %d", below, above)
	}
}
