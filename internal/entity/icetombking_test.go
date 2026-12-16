package entity

import (
	"encoding/json"
	"github.com/eqoa/server/internal/cutscene"
	"math"
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func namedKingRecipe(t *testing.T) DungeonDef {
	t.Helper()
	d := namedKingShieldRecipe(t)
	d.Icetomb.FirstShieldSeconds, d.Icetomb.IceBlockModel, d.Icetomb.IceBlockScale, d.Icetomb.ShieldFX = 0, 0, 0, 0
	return d
}

func namedKingShieldRecipe(t *testing.T) DungeonDef {
	t.Helper()
	def := fullNamedKingRecipe(t)
	def.Icetomb.Raid, def.Icetomb.Relic, def.Icetomb.SealModel, def.Icetomb.ShatterFX = nil, 0, 0, 0
	def.Icetomb.FirstShieldSeconds = 10
	def.Icetomb.Kit.Brand, def.Icetomb.Kit.BrandBelowPct, def.Icetomb.Kit.ResistBrand = false, 0, false
	return def
}

func fullNamedKingRecipe(t *testing.T) DungeonDef {
	t.Helper()
	var recipe struct {
		World    uint8
		Dungeons []struct {
			Key, Name, Via string
			Boxes          [][4]float32
			Entrance       struct{ X, Y, Z float32 }
			Icetomb        *IcetombEncounter
			Scenery        []DungeonActor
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
	if d.Icetomb == nil || !d.Icetomb.Valid() || d.Icetomb.King == nil || d.Icetomb.Raid == nil || recipe.World != 20 || d.Via != HeroicRaidBoardName {
		t.Fatalf("invalid full King recipe: %+v", d.Icetomb)
	}
	def := DungeonDef{Key: d.Key, Name: d.Name, Via: d.Via, World: recipe.World, Icetomb: d.Icetomb, Scenery: d.Scenery,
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
	if a == nil || b == nil || a == b || len(a.npcs) != 2 || len(b.npcs) != 2 || a.creatures != 1 || b.creatures != 1 {
		t.Fatalf("each party must get its own instance and one King: %v and %v", a, b)
	}
	for _, in := range []*dungeonInst{a, b} {
		king := w.NPCs[in.icetomb.boss]
		lady := w.NPCs[in.scenery["the red queen"]]
		if lady == nil || lady.Instance != in.id || lady.World != 20 || lady.Name != icetombQueenName || lady.Size != 1.62 ||
			lady.X != 8916.5712890625 || lady.Y != 33.313453674316406 || lady.Z != 4115.21923828125 ||
			math.Round(float64(lady.Facing)*256/(2*math.Pi)) != 126 || uint32(lady.ModelID) != 0xE7FA3501 || dungeonKillable(lady) {
			t.Fatalf("wrong Red Queen placement or combat flags: %+v", lady)
		}
		glow := w.NPCPieceAurasOf(lady)
		if glow == nil || glow[AuraChest].Kind != database.AuraShell || glow[AuraChest].Color != 0xFF3010FF || glow[AuraLegs] != glow[AuraChest] {
			t.Fatal("the red cloth shell must cover the chest and skirt")
		}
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
	if len(a.npcs) != 2 || a.icetomb.boss != king.ServerID {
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
		t.Fatal("neither the defeated King nor the freed Queen should respawn after a keep restart")
	}
	live := resumed.dungeons.insts[b.id]
	if live.scenery["the red queen"] == 0 || live.scenery["the red queen"] != ids[b.scenery["the red queen"]] || resumed.dungeons.insts[a.id].scenery["the red queen"] != ids[a.scenery["the red queen"]] {
		t.Fatal("keep lost the actors' client ID mappings")
	}
	if len(live.npcs) != 2 || ids[other.ServerID] != live.npcs[0] || resumed.NPCs[live.npcs[0]].HP != other.HP {
		t.Fatal("keep duplicated the living King or failed to restore his HP and client ID mapping")
	}
	other.HP -= w.npcTakesLocked(other, 1500, r.now)
	oldX := other.X
	other.X += 6
	w.SpatialIndex.Update(other.ServerID, oldX, other.Z, other.X, other.Z)
	second.HP = 0
	w.stepIcetombLocked(b, r.now)
	if other.HP != other.MaxHP || other.X != other.SpawnX || other.Y != other.SpawnY || other.Z != other.SpawnZ || len(b.npcs) != 2 {
		t.Fatal("a wipe should reset the existing King at the throne")
	}
	w.dungeonCloseLocked(a, "test", r.now)
	if w.NPCs[king.ServerID] != nil || w.NPCs[other.ServerID] != other {
		t.Fatal("closing one instance did not retire only its own King")
	}
}

func TestIcetombIntroGuardsThePlacedKing(t *testing.T) {
	r := newDungeons(t, 2)
	w := r.w
	d := namedKingRecipe(t)
	scene, err := cutscene.Load("../../tools/cutscenes/icetomb.json")
	if err != nil {
		t.Fatal(err)
	}
	d.Intro = scene
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	w.dungeons.clock = func() time.Time { return r.now }
	r.group(r.ps...)
	for _, s := range r.ss {
		s.SetServerWorlds([]uint8{20})
		s.AcceptCutscenes()
		if why, ok := w.DungeonEnterVia(s, d.Key, d.Via, r.now); !ok {
			t.Fatal(why)
		}
	}
	r.land()
	in := w.dungeons.insts[r.ps[0].Instance]
	king := w.NPCs[in.icetomb.boss]
	var staged struct {
		Name     string
		Position [3]float32
		Size     float32
		Facing   uint8
	}
	raw, err := os.ReadFile("../../tools/cutscenes/icetomb-king.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &staged); err != nil {
		t.Fatal(err)
	}
	if staged.Name != king.Name || scene.Title != king.Name || staged.Position != [3]float32{king.X, king.Y, king.Z} || staged.Size != king.Size || float32(staged.Facing)*(2*math.Pi/256) != king.Facing {
		t.Fatal("the filmed King and the fightable King must match")
	}
	for _, s := range r.ss {
		w.ArmDungeonIntro(s)
	}
	for i, s := range r.ss {
		ticket := in.intro.Viewers[r.ps[i].CharServerID].Ticket
		w.DungeonIntroReply(s, 2, in.id, ticket, r.now.Add(time.Duration(i)*time.Second))
		if i == 0 {
			w.DungeonIntroReply(s, 4, in.id, ticket, r.now.Add(time.Second))
		}
	}
	first, slower := r.ps[0], r.ps[1]
	w.addThreatLocked(king, first.ServerID, 10)
	if king.CurrentEnemy != 0 || w.threatensLocked(king, first) || !w.introHeldLocked(20, in.id) {
		t.Fatal("the King could engage the first player during the other player's intro")
	}
	ticket := in.intro.Viewers[slower.CharServerID].Ticket
	w.DungeonIntroReply(r.ss[1], 4, in.id, ticket, r.now.Add(17*time.Second))
	w.addThreatLocked(king, first.ServerID, 10)
	if w.introHeldLocked(20, in.id) || king.CurrentEnemy != first.ServerID {
		t.Fatal("finishing the final intro did not open this King for combat")
	}
}

// The owner, 2026-12-10 ("look at heroic nagafen"): a won Icetomb copy closes as a won heroic raid does, RaidCloseAfter
// after the King's death, so its party's next entry opens a fresh copy with the King, the intro and the music.
func TestIcetombWonCopyClosesAsAHeroicRaid(t *testing.T) {
	r := newDungeons(t, 1)
	w := r.w
	d := namedKingRecipe(t)
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{CloseAfter: time.Hour})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	r.ss[0].SetServerWorlds([]uint8{20})
	if why, ok := w.DungeonEnterVia(r.ss[0], d.Key, d.Via, r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	in := w.dungeons.insts[r.ps[0].Instance]
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.raidWonLocked(in) {
		t.Fatal("won before the King died")
	}
	w.NPCs[in.icetomb.boss].Dead = true
	w.stepIcetombLocked(in, r.now)
	if !w.raidWonLocked(in) || w.raidCloseStepLocked(in, r.now) || in.closeAt.IsZero() {
		t.Fatal("the King's death must start the won raid's close")
	}
	if w.raidCloseStepLocked(in, r.now.Add(RaidCloseAfter)) == false || w.dungeons.insts[in.id] != nil {
		t.Fatal("the won copy did not close RaidCloseAfter after the kill")
	}
}
