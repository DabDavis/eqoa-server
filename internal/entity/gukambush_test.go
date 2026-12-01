package entity

import (
	"math"
	"testing"
)

func ambushRig(t *testing.T, shard string) (*dungeonsRig, *dungeonInst, *NPC, *NPC) {
	t.Helper()
	r := newDungeons(t, 2)
	r.w.ConfigureGukWard(shard)
	for id, name := range map[EntityID]string{hoptorRow: "Lord Hoptor", gukAssassinRow: "froglok assassin"} {
		n := &NPC{ServerID: id, Name: name, World: 14, Level: 60, HP: 100, MaxHP: 100, X: 1000, Y: 50, Z: 1000, SpawnX: 1000, SpawnY: 50, SpawnZ: 1000}
		r.w.putNPCLocked(n)
		r.w.SpatialIndex.Insert(id, n.X, n.Z)
	}
	r.w.SetDungeons(true, 14, dungeonsTestDefs(), DungeonSettings{})
	in := enterGukWard(t, r, 0)
	var h, a *NPC
	for _, id := range in.npcs {
		switch n := r.w.NPCs[id]; n.CopyOf {
		case hoptorRow:
			h = n
		case gukAssassinRow:
			a = n
		}
	}
	return r, in, h, a
}

func TestHoptorAmbushUsesCrossingHitsHate(t *testing.T) {
	r, in, h, a := ambushRig(t, "heirloom")
	w, p, q := r.w, r.ps[0], r.ps[1]
	q.Instance, q.World = in.id, 14
	q.X, q.Y, q.Z, q.Facing = 1010, 50, 1015, math.Pi/2
	h.MaxHP, h.HP = 100, 51
	h.Threats = map[EntityID]int64{p.ServerID: 50, q.ServerID: 48}
	w.spellHitLocked(p, r.ss[0], h, 1, numberProc)
	if h.HP != 50 || a.X != a.SpawnX {
		t.Fatalf("at half: Hoptor HP %d assassin at %v", h.HP, a.X)
	}
	initialHP := a.HP
	w.spellHitLocked(q, r.ss[1], h, 10, numberProc)
	if a.X != q.X-2.5 || a.Z != q.Z || a.CurrentEnemy != q.ServerID || a.HP != initialHP || w.NPCs[a.ServerID] != a {
		t.Fatalf("ambush at %v %v, target %d; want behind %s", a.X, a.Z, a.CurrentEnemy, q.Name)
	}
	if !a.chase.returnToSpawn {
		t.Fatal("lost assassin's way back to camp")
	}
	h.HP = 60
	q.X += 30
	w.spellHitLocked(q, r.ss[1], h, 12, numberProc)
	if a.X == q.X-2.5 {
		t.Fatal("second ambush on same pull")
	}
	w.giveUpLocked(a)
	if a.chase.fromX != a.SpawnX || a.chase.fromZ != a.SpawnZ {
		t.Fatal("assassin did not return toward its camp")
	}
	h.endTemplateFight()
	h.HP = h.MaxHP
	w.spellHitLocked(q, r.ss[1], h, 51, numberProc)
	if a.X != q.X-2.5 {
		t.Fatal("ambush missing after a fresh pull")
	}
}

func TestHoptorAmbushPrekillAndShardScope(t *testing.T) {
	for _, shard := range []string{"heirloom", "live"} {
		r, _, h, a := ambushRig(t, shard)
		other := enterGukWard(t, r, 1)
		if shard == "heirloom" {
			r.w.killNPC(a)
		}
		r.w.spellHitLocked(r.ps[0], r.ss[0], h, h.MaxHP, numberProc)
		if !h.Dead || a.X != a.SpawnX || a.Z != a.SpawnZ || a.Dead != (shard == "heirloom") {
			t.Fatalf("wrong assassin state on %s", shard)
		}
		for _, id := range other.npcs {
			n := r.w.NPCs[id]
			if n.CopyOf == gukAssassinRow && (n.X != n.SpawnX || n.Z != n.SpawnZ || n.CurrentEnemy != 0) {
				t.Fatal("moved another instance's assassin")
			}
		}
	}
}

func TestHoptorAmbushMercenaryKill(t *testing.T) {
	r, in, h, a := ambushRig(t, "heirloom")
	p := r.ps[0]
	merc := &NPC{ServerID: r.w.allocFreeIDLocked(), Owner: p.ServerID, Level: 60, World: 14, Instance: in.id, HP: 100, MaxHP: 100}
	r.w.putNPCLocked(merc)
	ms := &mercState{owner: p, npc: merc}
	if !r.w.petLandHitLocked(&petState{owner: p, npc: merc, merc: ms}, h, 100000, r.now, false, numberMelee) || a.CurrentEnemy != p.ServerID {
		t.Fatal("lethal mercenary hit failed to summon behind its owner")
	}
}

func TestHoptorAmbushPrefersPlayerThreat(t *testing.T) {
	r, in, h, _ := ambushRig(t, "heirloom")
	p, q := r.ps[0], r.ps[1]
	q.World, q.Instance = h.World, in.id
	merc := &NPC{ServerID: r.w.allocFreeIDLocked(), Owner: p.ServerID, World: h.World, Instance: in.id, HP: 100}
	r.w.putNPCLocked(merc)
	h.Threats = map[EntityID]int64{merc.ServerID: 100, q.ServerID: 5}
	if got := r.w.hoptorTargetLocked(h); got != q {
		t.Fatal("expected the player with direct threat even when a mercenary is tanking")
	}
	q.Instance = 0
	if got := r.w.hoptorTargetLocked(h); got != p {
		t.Fatal("expected the mercenary's owner after the other player left")
	}
}

func TestHoptorAmbushLandingNearWall(t *testing.T) {
	r, _, _, _ := ambushRig(t, "heirloom")
	p := r.ps[0]
	p.X, p.Y, p.Z, p.Facing = 0, 0, 0, math.Pi/2
	r.w.SetGround(slotWallGround{wall: -2})
	x, _, z := r.w.assassinLandingLocked(p)
	if x < -2 || x >= 0 || z == 0 {
		t.Fatalf("expected a rear quarter on the player's side of the wall, got (%v, %v)", x, z)
	}
	r.w.SetGround(slotWallGround{wall: -0.1})
	x, _, z = r.w.assassinLandingLocked(p)
	if x != 0 || z != 0 {
		t.Fatalf("expected the player's feet with all rear positions blocked, got (%v, %v)", x, z)
	}
}
