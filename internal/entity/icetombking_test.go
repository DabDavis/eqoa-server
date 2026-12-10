package entity

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func namedKingRecipe(t *testing.T) DungeonDef {
	t.Helper()
	var recipe struct {
		World    uint8
		Dungeons []struct {
			Key, Name, Via string
			Boxes          [][4]float32
			Entrance       struct{ X, Y, Z float32 }
			Icetomb        *IcetombEncounter
		}
	}
	raw, err := os.ReadFile("../../tools/worlds/icetomb.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &recipe); err != nil {
		t.Fatal(err)
	}
	d := recipe.Dungeons[0]
	if d.Icetomb == nil || !d.Icetomb.Valid() || d.Icetomb.King == nil || d.Icetomb.Relic != 0 || recipe.World != 20 || d.Via != HeroicRaidTestBoardName {
		t.Fatalf("invalid base King recipe: %+v", d.Icetomb)
	}
	def := DungeonDef{Key: d.Key, Name: d.Name, Via: d.Via, World: recipe.World, Icetomb: d.Icetomb,
		Entrance: HomeSpot{X: d.Entrance.X, Y: d.Entrance.Y, Z: d.Entrance.Z}}
	for _, b := range d.Boxes {
		def.Boxes = append(def.Boxes, DungeonBox{b[0], b[1], b[2], b[3]})
	}
	return def
}

func TestIcetombNamedKingIsOneFightableBossPerInstance(t *testing.T) {
	r := newDungeons(t, 2)
	w := r.w
	d := namedKingRecipe(t)
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	for i, sess := range r.ss {
		sess.SetServerWorlds([]uint8{20})
		if why, ok := w.DungeonEnterVia(sess, d.Key, d.Via, r.now); !ok {
			t.Fatalf("party %d failed to enter via the raid board: %s", i, why)
		}
	}
	r.land()
	first, second := r.ps[0], r.ps[1]
	a, b := w.dungeons.insts[first.Instance], w.dungeons.insts[second.Instance]
	if a == nil || b == nil || a == b || len(a.npcs) != 1 || len(b.npcs) != 1 || a.creatures != 1 || b.creatures != 1 {
		t.Fatalf("each party must get its own instance and one King: %v and %v", a, b)
	}
	for _, in := range []*dungeonInst{a, b} {
		king := w.NPCs[in.npcs[0]]
		if king == nil || king.Name != "The Named King" || king.Instance != in.id || king.World != 20 ||
			king.X != 8916.04 || king.Y != 57.0625 || king.Z != 4028.62 || king.Facing != 0 || king.Size != 1.701 ||
			uint32(king.ModelID) != 0xE7FA3401 || uint32(king.PrimaryWeapon) != 0xE7FA3491 || king.Head != 4 || king.RobeStyle != "255" ||
			king.Dead || !king.EventAggro || !king.CorpseOfNothing() || !dungeonKillable(king) || in.icetomb.phases {
			t.Fatalf("wrong King body, location, or combat state: %+v", king)
		}
		dyes := w.npcDyesLocked(king)
		if dyes == nil || dyes[database.DyeHelm] != 0x586373FF || dyes[database.DyeHelmTrim] != 0x83DAEDFF || dyes[database.DyePrimary] != 0xA5E6FFFF {
			t.Fatalf("Glowing Ice Axe dyes missing: %v", dyes)
		}
		auras := w.NPCPieceAurasOf(king)
		if auras == nil || auras[AuraHelmHat].Source != 0xBF6ADFDB || auras[AuraHelm].Source != 0x63DCEFAB || auras[AuraMainHand].Source != 0x5FD4AE7C {
			t.Fatalf("Glowing Ice Axe aura or crown missing: %v", auras)
		}
	}
	for _, n := range w.NPCs {
		if n.Name == "The Named King" && n.Instance == 0 {
			t.Fatal("the generated King must never exist in the shared world")
		}
	}
	king := w.NPCs[a.icetomb.boss]
	other := w.NPCs[b.icetomb.boss]
	if king == other || !w.npcSharesLocked(king, first) || w.npcSharesLocked(king, second) || !w.threatensLocked(king, first) {
		t.Fatal("the King should be hostile and visible only in his own instance")
	}
	if why, ok := w.DungeonEnterVia(r.ss[0], d.Key, d.Via, r.now); !ok {
		t.Fatalf("same party could not reuse the instance: %s", why)
	}
	if len(a.npcs) != 1 || a.icetomb.boss != king.ServerID {
		t.Fatal("re-entry duplicated or replaced the King")
	}
	if damage := w.npcTakesLocked(king, king.MaxHP, r.now); damage != king.MaxHP || a.icetomb.walled || a.icetomb.blockers != [icetombRooms]EntityID{} {
		t.Fatal("base fight must be killable without either relic or any sealed rooms")
	}
	xp := first.XPInLevel
	king.HP = 0
	w.killNPC(king)
	w.awardNPCKillLocked(r.ss[0], first, king)
	if first.XPInLevel != xp || other.Dead || other.HP != other.MaxHP {
		t.Fatal("the King awarded experience or changed the other party's fight")
	}
	state := w.keepIcetombLocked(a.icetomb, r.now)
	if !state.Defeated {
		t.Fatal("keep must remember that the King was defeated")
	}
	// A living King's state is restored before old client IDs are remapped.
	other.HP /= 2
	k := w.KeepDungeons(r.now)
	resumed := newDungeons(t, 0).w
	resumed.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	ids, _ := resumed.RestoreDungeons(k)
	resumed.DungeonsResumed(r.now.Add(time.Second))
	if len(resumed.dungeons.insts[a.id].npcs) != 0 || !resumed.dungeons.insts[a.id].encounterDone() {
		t.Fatal("a defeated King should not be respawned by a keep restart")
	}
	live := resumed.dungeons.insts[b.id]
	if len(live.npcs) != 1 || ids[other.ServerID] != live.npcs[0] || resumed.NPCs[live.npcs[0]].HP != other.HP {
		t.Fatal("keep duplicated the living King or failed to restore his HP and client ID mapping")
	}
	other.HP -= w.npcTakesLocked(other, 1500, r.now)
	oldX := other.X
	other.X += 6
	w.SpatialIndex.Update(other.ServerID, oldX, other.Z, other.X, other.Z)
	second.HP = 0
	w.stepIcetombLocked(b, r.now)
	if other.HP != other.MaxHP || other.X != other.SpawnX || other.Y != other.SpawnY || other.Z != other.SpawnZ || len(b.npcs) != 1 {
		t.Fatal("a wipe should reset the existing King at the throne")
	}
	w.dungeonCloseLocked(a, "test", r.now)
	if w.NPCs[king.ServerID] != nil || w.NPCs[other.ServerID] != other {
		t.Fatal("closing one instance did not retire only its own King")
	}
}
