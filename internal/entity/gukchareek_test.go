package entity

import "testing"

func chareekRig(t *testing.T, shard string) (*dungeonsRig, *NPC) {
	t.Helper()
	r := newDungeons(t, 2)
	w := r.w
	w.ConfigureGukWard(shard)
	b := &NPC{ServerID: chareekRow, Name: "Chareek the Tactician", World: 14, Level: 65, HP: 1000, MaxHP: 1000,
		X: 24956, Y: 29.3438, Z: 29256.7, SpawnX: 24956, SpawnY: 29.3438, SpawnZ: 29256.7}
	w.putNPCLocked(b)
	w.SpatialIndex.Insert(b.ServerID, b.X, b.Z)
	a := &NPC{ServerID: gukAgraRow, Name: "Agra", World: 14, Level: 64, HP: 1200, MaxHP: 1200,
		X: 24975.4, Y: 29, Z: 29254.3, SpawnX: 24975.4, SpawnY: 29, SpawnZ: 29254.3}
	w.putNPCLocked(a)
	w.SpatialIndex.Insert(a.ServerID, a.X, a.Z)
	defs := dungeonsTestDefs()
	defs[0].Boxes = append(defs[0].Boxes, DungeonBox{X0: 24948, X1: 24978, Z0: 29252, Z1: 29270})
	w.SetDungeons(true, 14, defs, DungeonSettings{})
	in := enterGukWard(t, r, 0)
	b = r.copies(in.id)[b.Name]
	w.putAtLocked(r.ps[0], 14, b.X, b.Y, b.Z)
	return r, b
}

func TestChareekWaves(t *testing.T) {
	r, b := chareekRig(t, "heirloom")
	w, p := r.w, r.ps[0]
	other := enterGukWard(t, r, 1)
	otherBoss := r.copies(other.id)[b.Name]
	agra, otherAgra := r.copies(b.Instance)["Agra"], r.copies(other.id)["Agra"]
	agra.HP = 430 // the existing, injured boss is the one who answers
	seen := map[PathPoint]bool{}
	for wave := 1; wave <= 4; wave++ {
		x, z := b.X, b.Z
		// An otherwise lethal opening hit and subsequent bursts each trigger one wave.
		w.spellHitLocked(p, r.ss[0], b, 5000, numberProc)
		spot := PathPoint{X: b.X, Y: b.Y, Z: b.Z}
		if b.HP != 1000-200*wave || b.Dead || distXZ(b.X, b.Z, x, z) < 4 || seen[spot] || b.CurrentEnemy != p.ServerID {
			t.Fatalf("wave %d: hp %d, position %+v, enemy %d", wave, b.HP, spot, b.CurrentEnemy)
		}
		seen[spot] = true
		if want := wave == 1; msgsCarry(duelDrain(r.ss[0]), "Now you see me") != want || msgsCarry(duelDrain(r.ss[1]), "Now you see me") {
			t.Fatalf("wave %d: taunt repeated, missing, or in another instance", wave)
		}
		if len(w.adds) != wave*2 || len(b.tfight.adds) != wave*2 {
			t.Fatalf("wave %d: wrong guard count", wave)
		}
		for i, g := range w.adds[len(w.adds)-2:] {
			if g.Instance != b.Instance || g.X != b.X-1.5+float32(3*i) || g.Y != b.Y || g.Z != b.Z ||
				g.add.by != b || g.CurrentEnemy != p.ServerID || g.HP != 60 || !g.NoLoot || g.Level != 63 {
				t.Fatalf("wave %d: guard %d misplaced, mistuned, or idle", wave, i)
			}
		}
		// Healing back across the same threshold cannot rearm it.
		b.HP += 20
		w.spellHitLocked(p, r.ss[0], b, 20, numberProc)
		if len(w.adds) != wave*2 {
			t.Fatal("repeat wave after heal")
		}
	}
	w.spellHitLocked(p, r.ss[0], b, 5000, numberProc)
	if b.HP != 100 || b.Dead || agra.HP != 430 || distXZ(b.X, b.Z, agra.X, agra.Z) > 3 || agra.CurrentEnemy != p.ServerID ||
		agra.add != nil || !agra.chase.returnToSpawn || otherAgra.X != otherAgra.SpawnX || otherAgra.CurrentEnemy != 0 ||
		!msgsCarry(duelDrain(r.ss[0]), "Agra, to my side!") {
		t.Fatal("10% call failed to bring the existing Agra to Chareek")
	}
	b.HP = 115
	w.spellHitLocked(p, r.ss[0], b, 20, numberProc)
	if b.HP != 95 || msgsCarry(duelDrain(r.ss[0]), "Agra, to my side!") {
		t.Fatal("Agra was recalled twice")
	}
	w.spellHitLocked(p, r.ss[0], b, 5000, numberProc)
	if !b.Dead || agra.Dead || len(w.adds) != 8 || otherBoss.HP != otherBoss.MaxHP || otherBoss.tfight != nil {
		t.Fatal("wrong final or cross-instance outcome")
	}
	for _, g := range w.adds {
		if !g.Dead {
			t.Fatal("guard survived its boss")
		}
	}
}

func TestChareekMercenaryAndReset(t *testing.T) {
	r, b := chareekRig(t, "heirloom")
	w, p := r.w, r.ps[0]
	merc := &NPC{ServerID: w.allocFreeIDLocked(), World: b.World, Instance: b.Instance, Owner: p.ServerID, HP: 2000, MaxHP: 2000, X: b.X, Y: b.Y, Z: b.Z}
	w.putNPCLocked(merc)
	w.SpatialIndex.Insert(merc.ServerID, merc.X, merc.Z)
	w.addThreatLocked(b, merc.ServerID, 1)
	if !msgsCarry(duelDrain(r.ss[0]), "Now you see me") || len(w.adds) != 0 {
		t.Fatal("mercenary pull failed")
	}
	b.HP -= w.npcTakesLocked(b, 200, r.now)
	if w.npcTakesLocked(b, 300, r.now) != 0 {
		t.Fatal("second hit passed unresolved threshold")
	}
	w.aiSystem(r.now)
	if len(w.adds) != 2 || w.adds[0].CurrentEnemy != merc.ServerID || w.adds[1].CurrentEnemy != merc.ServerID {
		t.Fatal("bodyguards lost mercenary aggro")
	}
	w.giveUpLocked(b)
	if b.tfight != nil {
		t.Fatal("a rapid repull could still inherit the previous wave")
	}
	w.aiSystem(r.now)
	w.addsSystem(r.now)
	if len(w.adds) != 0 || b.tfight != nil {
		t.Fatal("guards or wave state survived reset")
	}
	w.atHomeLocked(b)
	w.addThreatLocked(b, p.ServerID, 1)
	if b.HP != b.MaxHP || b.tfight.chareek.waves != 0 || !msgsCarry(duelDrain(r.ss[0]), "Now you see me") {
		t.Fatal("next pull failed to rearm")
	}
}

func TestChareekHeroicHeirloomOnly(t *testing.T) {
	r, b := chareekRig(t, "live")
	if got := r.w.npcTakesLocked(b, 5000, r.now); got != 5000 {
		t.Fatal("Live damage gated", got)
	}
	r.w.ConfigureGukWard("heirloom")
	for _, n := range []*NPC{r.w.NPCs[chareekRow], {Name: b.Name, World: 0, CopyOf: chareekRow}, {Name: b.Name, World: 14, Instance: b.Instance, CopyOf: 1}} {
		if r.w.isChareekLocked(n) {
			t.Fatalf("unexpected scripted spawn %v", n.ServerID)
		}
	}
}

func TestChareekOpeningHitWithNoHate(t *testing.T) {
	r, b := chareekRig(t, "heirloom")
	r.w.spellHitHateLocked(r.ps[0], r.ss[0], b, 5000, 100, numberProc, nil)
	if b.HP != 800 || len(r.w.adds) != 2 || b.CurrentEnemy != r.ps[0].ServerID {
		t.Fatal("opening hit left Chareek waiting without a target")
	}
}

func TestChareekWhenAgraAlreadyFell(t *testing.T) {
	r, b := chareekRig(t, "heirloom")
	other := enterGukWard(t, r, 1)
	otherAgra := r.copies(other.id)["Agra"]
	a := r.copies(b.Instance)["Agra"]
	r.w.killNPC(a)
	for i := 0; i < 5; i++ {
		r.w.spellHitLocked(r.ps[0], r.ss[0], b, 5000, numberProc)
	}
	if !b.Dead || !a.Dead || otherAgra.X != otherAgra.SpawnX || len(r.w.adds) != 8 ||
		msgsCarry(duelDrain(r.ss[0]), "Agra, to my side!") {
		t.Fatal("a dead Agra or another instance incorrectly triggered the call")
	}
}
