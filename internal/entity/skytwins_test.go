package entity

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/ground"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/worlds"
)

type skyTwinsRoom struct {
	Key, Name, Via, Encounter string
	Cap                       int
	Boxes                     [][4]float32
	Entrance                  HomeSpot
	Layout                    map[string][3]float32
}

func readSkyTwinsRoom(t *testing.T) (uint8, skyTwinsRoom) {
	t.Helper()
	recipe, err := worlds.ReadRecipe("../../tools/worlds/mythic_sky_twins.json")
	if err != nil {
		t.Fatal(err)
	}
	var rooms []skyTwinsRoom
	if err := json.Unmarshal(recipe.Dungeons, &rooms); err != nil || len(rooms) != 1 {
		t.Fatalf("expected one room in the recipe: %v (%v)", err, rooms)
	}
	return uint8(recipe.World), rooms[0]
}

// skyTwinsInstalled is the numbers the raid's installer gives a twin.
func skyTwinsInstalled(t *testing.T, i int) database.ClassTemplate {
	t.Helper()
	tool, err := os.ReadFile("../../tools/mythic_sky_twins.py")
	if err != nil {
		t.Fatal(err)
	}
	var out database.ClassTemplate
	for _, row := range []struct {
		line string
		into []any
	}{
		{`    ` + []string{"TALON", "BULWARK"}[i] + `: \("[^"]+", (\d+), (\d+), (\d+), (\d+), ([\d.]+), \d+, \d+, \d+\),`,
			[]any{&out.HPPct, &out.TakenPct, &out.MeleePct, &out.SpecialFixed, &out.RunSpeed}},
		{`RESIST = \("([^"]+)", (\d+)\)`, []any{&out.ResistKind, &out.ResistPct}},
	} {
		found := regexp.MustCompile(`(?m)^` + row.line).FindStringSubmatch(string(tool))
		if found == nil {
			t.Fatalf("the installer has no line like %s", row.line)
		}
		for k, into := range row.into {
			if _, err := fmt.Sscan(found[k+1], into); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out
}

// skyTwinsTraits gives a twin's template the resist and the run speed the
// installer does.
func skyTwinsTraits(t *testing.T, i int, tmpl *ClassTemplate) *ClassTemplate {
	t.Helper()
	installed := skyTwinsInstalled(t, i)
	tmpl.ResistKind, tmpl.ResistPct, tmpl.RunSpeed = installed.ResistKind, installed.ResistPct, installed.RunSpeed
	return tmpl
}

func newSkyTwins(t *testing.T, players int) *dungeonsRig {
	t.Helper()
	r := newDungeons(t, players)
	world, room := readSkyTwinsRoom(t)
	def := DungeonDef{Key: room.Key, Name: room.Name, Via: room.Via, Encounter: room.Encounter, Cap: room.Cap,
		World: world, Entrance: room.Entrance}
	for _, b := range room.Boxes {
		def.Boxes = append(def.Boxes, DungeonBox{X0: b[0], Z0: b[1], X1: b[2], Z1: b[3]})
	}
	for i, actor := range []struct{ name, place string }{{SkyTwinsTalonName, "talon"}, {SkyTwinsBulwarkName, "bulwark"}} {
		spot := room.Layout[actor.place]
		tmpl := &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleeFixed: 300, MeleePct: 100, TakenPct: 100}}
		n := &NPC{ServerID: EntityID(930901 + i), Name: actor.name, Level: 65, World: world, HP: 10000, MaxHP: 10000,
			ModelID: 2957408071, Size: 1.4, X: spot[0], Y: spot[1], Z: spot[2], SpawnX: spot[0], SpawnY: spot[1], SpawnZ: spot[2],
			tmpl: skyTwinsTraits(t, i, tmpl)}
		r.w.putNPCLocked(n)
		r.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	r.w.SetDungeons(true, 14, []DungeonDef{def}, DungeonSettings{})
	for _, s := range r.ss {
		s.SetServerWorlds([]uint8{world})
	}
	t.Cleanup(func() { SetInstancedWorld(world, false); dungeonWorlds[world].Store(false) })
	return r
}

// arrive lands the queued travellers by the server's own placement, which a
// raid's seats are kept by (land moves them alone).
func (r *dungeonsRig) arrive() {
	r.w.mu.Lock()
	due := r.w.gates.due
	r.w.gates.due = nil
	r.w.mu.Unlock()
	for _, t := range due {
		if t.HasFacing {
			r.w.PlaceFacing(t.P.ServerID, t.To.X, t.To.Y, t.To.Z, t.To.World, t.Facing)
		} else {
			r.w.PlaceRespawn(t.P.ServerID, t.To.X, t.To.Y, t.To.Z, t.To.World)
		}
	}
}

// enterSkyTwins enters player i and puts its twins past their run home at 75%
// (skyTwinsPastGates), as every test of the fight before it was written;
// enterSkyTwinsFresh leaves them before it.
func enterSkyTwins(t *testing.T, r *dungeonsRig, i int) *dungeonInst {
	t.Helper()
	in := enterSkyTwinsFresh(t, r, i)
	skyTwinsPastGates(in.skyTwins)
	return in
}

func enterSkyTwinsFresh(t *testing.T, r *dungeonsRig, i int) *dungeonInst {
	t.Helper()
	if why, ok := r.w.DungeonEnterVia(r.ss[i], EncounterMythicSkyTwins, HeroicRaidTestBoardName, r.now); !ok {
		t.Fatalf("player %d could not enter: %s", i, why)
	}
	r.arrive()
	in := r.w.dungeons.insts[r.ps[i].Instance]
	if in == nil || in.skyTwins == nil || in.skyTwins.bosses[0] == 0 || in.skyTwins.bosses[1] == 0 {
		t.Fatalf("player %d has no twins in their instance", i)
	}
	return in
}

func TestSkyTwinsEntryAndSeparateThreat(t *testing.T) {
	r := newSkyTwins(t, heroicRaidCap+1)
	r.group(r.ps[:heroicRaidCap]...)
	if _, ok := r.w.DungeonEnterVia(r.ss[0], EncounterMythicSkyTwins, HeroicRaidBoardName, r.now); ok {
		t.Fatal("the raid in testing could be entered at the players' board")
	}
	if _, ok := r.w.DungeonEnter(r.ss[0], EncounterMythicSkyTwins, r.now); ok {
		t.Fatal("the hidden raid could be entered by key")
	}
	if _, ok := r.w.DungeonEnterVia(r.ss[1], EncounterMythicSkyTwins, HeroicRaidTestBoardName, r.now); ok {
		t.Fatal("a raid member opened before their leader")
	}
	first := enterSkyTwins(t, r, 0)
	for i := 1; i < heroicRaidCap; i++ {
		if enterSkyTwins(t, r, i) != first {
			t.Fatalf("raid member %d entered a different instance", i)
		}
	}
	second := enterSkyTwins(t, r, heroicRaidCap)
	w := r.w
	talon, bulwark := w.skyTwinLocked(first.skyTwins, 0), w.skyTwinLocked(first.skyTwins, 1)
	main, off := r.ps[0].ServerID, r.ps[1].ServerID
	w.updateAggro(bulwark, main, 1000)
	if talon.CurrentEnemy != main || bulwark.CurrentEnemy != main || talon.Threats[main] != 1 {
		t.Fatal("pulling Bulwark did not bring Talon with opening threat")
	}
	w.tauntHateLocked(talon, off, 50, 100, 60)
	if talon.CurrentEnemy != off || bulwark.CurrentEnemy != main || bulwark.Threats[off] != 0 {
		t.Fatal("the off-tank could not take Talon independently")
	}
	if second == first || second.skyTwins.active || w.skyTwinLocked(second.skyTwins, 0).CurrentEnemy != 0 {
		t.Fatal("the second instance joined the first raid's pull")
	}
}

// The board's roster rules on the twins: ten characters at once, no one new
// while either twin is fought, a swap between pulls, and a resurrection back
// in for one who was in the pull.
func TestSkyTwinsRosterLimitAndReturnDuringPull(t *testing.T) {
	for pulled, name := range []string{"Talon", "Bulwark"} {
		t.Run(name, func(t *testing.T) {
			r := newSkyTwins(t, heroicRaidCap+2)
			r.group(r.ps...)
			w := r.w
			tryEnter := func(i int) (string, bool) {
				return w.DungeonEnterVia(r.ss[i], EncounterMythicSkyTwins, HeroicRaidTestBoardName, r.now)
			}
			leave := func(i int) {
				t.Helper()
				if why, ok := w.DungeonLeave(r.ss[i]); !ok {
					t.Fatalf("player %d could not leave: %s", i, why)
				}
				r.arrive()
			}
			// All ten requests are queued before the travel hook lands any of them.
			for i := range heroicRaidCap {
				if why, ok := tryEnter(i); !ok {
					t.Fatalf("player %d was refused: %s", i, why)
				}
			}
			if why, ok := tryEnter(heroicRaidCap); ok || !strings.Contains(why, "already has 10 players") {
				t.Fatalf("eleventh join: %q, %v", why, ok)
			}
			r.arrive()
			in := w.dungeons.insts[r.ps[0].Instance]
			spare, late := heroicRaidCap, heroicRaidCap+1
			leave(9)
			if enterSkyTwins(t, r, spare) != in {
				t.Fatal("the swap before the pull went to another instance")
			}

			f := in.skyTwins
			w.updateAggro(w.skyTwinLocked(f, pulled), r.ps[0].ServerID, 10)
			dead := r.ps[8]
			w.mu.Lock()
			dead.noteRezChance(1, r.now)
			dead.HP, dead.DiedAt = 0, r.now
			w.offerRezReturnLocked(r.ps[0], dead, r.now)
			w.mu.Unlock()
			w.PlaceRespawn(dead.ServerID, 5520, 132, 4016, 0) // its bind point, outside the raid
			if why, ok := tryEnter(late); ok || !strings.Contains(why, "in progress") {
				t.Fatalf("mid-pull join: %q, %v", why, ok)
			}
			if len(in.raidPull) != heroicRaidCap || !in.raidPull[r.ps[spare].CharServerID] || in.raidPull[r.ps[9].CharServerID] {
				t.Fatalf("the pull saved the wrong roster: %v", in.raidPull)
			}
			if why, ok := w.JoinInstanceOf(r.ps[late].ServerID, r.ps[0].ServerID, true); ok || !strings.Contains(why, "in progress") {
				t.Fatalf("mid-pull summon: %q, %v", why, ok)
			}
			if why := w.DungeonAddMember(r.ss[0], r.ps[late].Name, 0); why != instLineRaidPull {
				t.Fatalf("mid-pull add command: %q", why)
			}
			if why := w.DungeonRemoveMember(r.ss[0], r.ps[1].Name, 0, r.now); why != instLineRaidPull {
				t.Fatalf("mid-pull remove command: %q", why)
			}

			// One twin down: the survivor is still the same pull.
			first := w.skyTwinLocked(f, pulled)
			w.mu.Lock()
			first.HP = 0
			w.killNPC(first)
			w.mu.Unlock()
			w.encounterSystem(r.now)
			if why, ok := tryEnter(late); ok || !strings.Contains(why, "in progress") {
				t.Fatalf("join with one twin dead: %q, %v", why, ok)
			}
			world, x, y, z, ok := w.TakeRezReturn(r.ss[8], true, r.now)
			if !ok || world != first.World || dead.Instance != in.id {
				t.Fatalf("rez did not reserve the original instance: %v, world %d instance %d", ok, world, dead.Instance)
			}
			if placed, _, ok := w.PlaceRespawn(dead.ServerID, x, y, z, world); !ok || placed.Instance != in.id || placed.HP != placed.MaxHP {
				t.Fatalf("rez did not return the raider alive: %v %+v", ok, placed)
			}

			// A reset opens the roster again, and the next pull saves its own.
			leave(spare)
			w.mu.Lock()
			w.giveUpLocked(w.skyTwinLocked(f, 1-pulled))
			w.encounterSystem(r.now)
			w.mu.Unlock()
			if f.active || in.raidPull != nil {
				t.Fatalf("the reset kept the pull's roster: active %v, %v", f.active, in.raidPull)
			}
			if enterSkyTwins(t, r, late) != in {
				t.Fatal("the swap after the reset went to another instance")
			}
			w.updateAggro(w.skyTwinLocked(f, 1-pulled), r.ps[0].ServerID, 10)
			if !in.raidPull[r.ps[late].CharServerID] || in.raidPull[r.ps[spare].CharServerID] {
				t.Fatalf("the second pull kept the first pull's roster: %v", in.raidPull)
			}

			// Both dead: the raid is over, and its roster's alone (raidclose.go).
			w.mu.Lock()
			for i := range f.bosses {
				n := w.skyTwinLocked(f, i)
				n.HP = 0
				w.killNPC(n)
			}
			w.mu.Unlock()
			if !in.encounterDone() || !in.raidPull[r.ps[late].CharServerID] || w.raidPullActiveLocked(in) {
				t.Fatalf("after the kill: done %v, roster %v, a pull %v", in.encounterDone(), in.raidPull, w.raidPullActiveLocked(in))
			}
			leave(late)
			if why, ok := tryEnter(spare); ok || !strings.Contains(why, "Only the players who were in the fight") {
				t.Fatalf("one not in the fight, after the kill: %q, %v", why, ok)
			}
			if why, ok := tryEnter(late); !ok {
				t.Fatalf("a fighter's way back after the kill was refused: %s", why)
			}
		})
	}
}

func TestSkyTwinsProximityAndPeriodicHealthBalance(t *testing.T) {
	r := newSkyTwins(t, 1)
	in := enterSkyTwins(t, r, 0)
	w, f := r.w, in.skyTwins
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	w.updateAggro(talon, r.ps[0].ServerID, 50)
	if bulwark.CurrentEnemy != r.ps[0].ServerID {
		t.Fatal("pulling Talon did not bring Bulwark")
	}
	bulwark.X, bulwark.Z = talon.X+1, talon.Z
	// Different maxima make this a test of percentage points, not raw HP.
	talon.HP, bulwark.HP, bulwark.MaxHP = 8000, 12000, 20000
	w.encounterSystem(r.now)
	tank := r.ps[0]
	before := tank.HP
	w.npcMeleeOnPlayerLocked(talon, tank, 100, false, r.now)
	if got := before - tank.HP; got != 468 { // 300 * 1.30 * 1.20
		t.Errorf("higher twin's close hit on a player = %d, want 468", got)
	}
	pet := &NPC{ServerID: 950001, HP: 9000, MaxHP: 9000, World: tank.World, Instance: tank.Instance}
	w.npcMeleeOnPetLocked(bulwark, pet, 100, false, r.now)
	if got := 9000 - pet.HP; got != 390 {
		t.Errorf("lower twin's close hit on a pet = %d, want 390", got)
	}
	talon.HP = 5000
	w.encounterSystem(r.now.Add(skyTwinsBalancePeriod - time.Millisecond))
	if got := w.skyTwinsMeleeLocked(talon, 100); got != 156 {
		t.Errorf("the bonus changed before the interval: got %d, want 156", got)
	}
	w.encounterSystem(r.now.Add(skyTwinsBalancePeriod))
	if a, b := w.skyTwinsMeleeLocked(talon, 100), w.skyTwinsMeleeLocked(bulwark, 100); a != 130 || b != 143 {
		t.Errorf("the health lead did not switch: Talon %d Bulwark %d", a, b)
	}
}

func TestSkyTwinsDeathSnapshotAndWipe(t *testing.T) {
	r := newSkyTwins(t, 1)
	in := enterSkyTwins(t, r, 0)
	w, f := r.w, in.skyTwins
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	w.updateAggro(talon, r.ps[0].ServerID, 10)
	bulwark.HP = 6000
	w.encounterSystem(r.now)
	bulwark.HP = bulwark.MaxHP
	skyTwinsApart(talon, bulwark, skyTwinsNeutral)
	talon.HP = 0
	w.killNPC(talon)
	if in.encounterDone() || w.skyTwinsMeleeLocked(bulwark, 300) != 600 || w.npcTakesLocked(bulwark, 100, r.now) != 100 {
		t.Fatal("the first death must snapshot +100% on the survivor, and no distance bonus halfway")
	}
	bulwark.HP = 1500
	w.encounterSystem(r.now.Add(5 * time.Second))
	if w.skyTwinsMeleeLocked(bulwark, 300) != 600 {
		t.Fatal("the death bonus followed the survivor's HP")
	}
	// Surviving long enough for the first corpse to decay must still allow a clean wipe.
	w.removeNPCLocked(talon)
	r.ps[0].HP = 0
	w.encounterSystem(r.now.Add(6 * time.Second))
	talon = w.skyTwinLocked(f, 0)
	if talon == nil || talon.Dead || talon.HP != talon.MaxHP || bulwark.HP != bulwark.MaxHP || f.healthBonus != [2]float64{} || f.active {
		t.Fatal("the wipe did not reset both twins and their modifier state")
	}
	if len(in.npcs) != 2 || w.dungeonAliveLocked(in) != 2 {
		t.Fatal("restoring a decayed twin duplicated or lost an instance creature")
	}
	r.ps[0].HP = r.ps[0].MaxHP
	w.updateAggro(talon, r.ps[0].ServerID, 10)
	talon.HP, bulwark.HP = 0, 1
	w.killNPC(talon)
	bulwark.HP = 0
	w.killNPC(bulwark)
	if !in.encounterDone() {
		t.Fatal("killing both twins in one tick did not complete the encounter")
	}
}

func TestSkyTwinsKeepRestart(t *testing.T) {
	for _, complete := range []bool{false, true} {
		r := newSkyTwins(t, 1)
		in := enterSkyTwins(t, r, 0)
		talon, bulwark := r.w.skyTwinLocked(in.skyTwins, 0), r.w.skyTwinLocked(in.skyTwins, 1)
		r.w.updateAggro(talon, r.ps[0].ServerID, 10)
		talon.HP = 0
		r.w.killNPC(talon)
		r.w.removeNPCLocked(talon)
		bulwark.HP = bulwark.MaxHP * 9 / 10
		if complete {
			bulwark.HP = 0
			r.w.killNPC(bulwark)
			r.w.removeNPCLocked(bulwark)
		}
		kept := roundTripKeptDungeons(t, r.w, r.now)
		fresh := newSkyTwins(t, 1)
		restored := fresh.w
		restored.RestoreDungeons(kept)
		rejoinKeptDungeon(t, restored, fresh.ps[0], r.ps[0])
		restored.DungeonsResumed(r.now.Add(30 * time.Second))
		got := restored.dungeons.insts[in.id]
		if got == nil || got.skyTwins == nil || got.encounterDone() != complete {
			t.Fatalf("restart lost the instance or changed completion (%v)", complete)
		}
		if complete && restored.dungeonAliveLocked(got) != 0 {
			t.Fatal("a cleared instance revived after restart")
		}
		if !complete {
			if n := restored.skyTwinLocked(got.skyTwins, 0); n != nil || !got.skyTwins.defeated[0] {
				t.Fatal("the defeated twin came back")
			}
			survivor := restored.skyTwinLocked(got.skyTwins, 1)
			if survivor == nil || survivor.HP != bulwark.HP || survivor.CurrentEnemy != fresh.ps[0].ServerID || !got.skyTwins.active {
				t.Fatalf("the surviving twin lost its pull: %+v", survivor)
			}
			survivor.HP = 0
			restored.killNPC(survivor)
			if !got.encounterDone() {
				t.Fatal("the surviving twin's death did not complete the raid")
			}
		}
	}
}

func skyTwinsTestBreath(id int, name string, element Stat) *CastSpell {
	return &CastSpell{SpellID: id, Name: name, resist: element, CastTime: 3 * time.Second,
		Area: SpellArea{Centre: AreaOnTarget, Radius: 16},
		Def:  SpellDef{Effects: []SpellEffect{{Kind: EffectHP, Amount: -1200, AmountMax: -1200, Resist: element}}}}
}

func TestSkyTwinsAbilityDamageAndCritRound(t *testing.T) {
	r := newSkyTwins(t, 1)
	in := enterSkyTwins(t, r, 0)
	w, f, tank := r.w, in.skyTwins, r.ps[0]
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	bulwark.X, bulwark.Z = talon.X+5, talon.Z
	w.SpatialIndex.Update(tank.ServerID, tank.X, tank.Z, talon.X, talon.Z+2)
	tank.X, tank.Y, tank.Z = talon.X, talon.Y, talon.Z+2
	talon.tmpl.SpecialFixed, talon.tmpl.SpecialEvery = 2969, 10
	talon.tmpl.areaRampage = &database.TemplateAbility{Kind: database.AbilityRampage, Radius: 10}
	talon.HP, bulwark.HP = 8000, 6000
	w.updateAggro(talon, tank.ServerID, 10)
	w.encounterSystem(r.now)
	start := tank.HP
	// Today's figure (jibrish, 2026-12-03, board #936 item 13: "accepts the new, harder numbers"): since
	// PR #69 (a creature's hits 1 s apart, the first with the swing) the opening round offers its ordinary
	// swing beside the crit, 4 times in these 3 s; refused here, so the crit's figure below is the crit's alone.
	// Until then no ordinary swing came through.
	swings := 0
	for d := time.Duration(0); d <= 3*time.Second; d += 100 * time.Millisecond {
		w.critLandSystem(r.now.Add(d))
		w.npcRoundLocked(talon, tank, r.now.Add(d), func() bool {
			swings++
			return false
		})
	}
	if swings != 4 {
		t.Errorf("the opening round offered %d ordinary swings, want 4 (today's)", swings)
	}
	if got := start - tank.HP; got != 4632 { // 2969 * 1.30 * 1.20
		t.Errorf("the higher twin's close crit = %d, want 4632", got)
	}
	start = tank.HP
	if got := w.areaRampageLocked(talon, tank.ServerID, r.now.Add(8*time.Second)); got != 1 || start-tank.HP != 468 {
		t.Errorf("rampage reached %d and dealt %d, want one hit of 468", got, start-tank.HP)
	}
	breath := skyTwinsTestBreath(990001, "Talon's Breath", StatFR)
	pet := &NPC{ServerID: 950001, Owner: tank.ServerID, World: tank.World, Instance: tank.Instance, HP: 9000, MaxHP: 9000}
	w.putNPCLocked(pet)
	cast := &npcCast{npc: talon, tmpl: talon.tmpl, spell: breath, pct: 100}
	w.templateHitLocked(cast, pet.ServerID, breath.Def.Effects, r.now)
	if got := 9000 - pet.HP; got != 1872 {
		t.Errorf("the higher twin's close breath on a pet = %d, want 1872", got)
	}
	bulwark.HP = 0
	w.killNPC(bulwark)
	talon.HP = 2500 // the survivor's health bonus stays at 80% after its partner dies
	talon.X += 100  // and its distance bonus at what it was then
	tank.HP = tank.MaxHP
	w.templateHitLocked(cast, tank.ServerID, breath.Def.Effects, r.now)
	if got := tank.MaxHP - tank.HP; got != 2808 { // 1200 * 1.30 * 1.80
		t.Errorf("the survivor's breath = %d, want 2808", got)
	}
}

func TestSkyTwinsAreaSpacingAndWipe(t *testing.T) {
	r := newSkyTwins(t, 4)
	r.group(r.ps[:3]...)
	in := enterSkyTwins(t, r, 0)
	enterSkyTwins(t, r, 1)
	enterSkyTwins(t, r, 2)
	enterSkyTwins(t, r, 3)
	w, f := r.w, in.skyTwins
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	tank, leaving, entering, otherInstance := r.ps[0], r.ps[1], r.ps[2], r.ps[3]
	move := func(p *Player, dx float32) {
		x, z := talon.X+dx, talon.Z+2
		w.SpatialIndex.Update(p.ServerID, p.X, p.Z, x, z)
		p.X, p.Y, p.Z = x, talon.Y, z
	}
	move(tank, 0)
	move(leaving, 3)
	move(entering, 20)
	move(otherInstance, 3)
	for i, boss := range []*NPC{talon, bulwark} {
		spell := skyTwinsTestBreath(990002+i, "Breath", []Stat{StatFR, StatCR}[i])
		boss.tmpl.abilities = []templateAbility{{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE},
			every: 32 * time.Second, pinned: spell}}
		boss.tmpl.areaRampage = &database.TemplateAbility{Kind: database.AbilityRampage, Radius: 10, Every: 32}
	}
	w.updateAggro(talon, tank.ServerID, 10)
	if !w.templateTurnLocked(talon, tank.ServerID, r.now) || len(w.npcCasts) != 1 {
		t.Fatal("Talon's breath did not cast")
	}
	breath := w.npcCasts[0]
	impact := breath.lands.Add(10 * time.Second) // an overdue cast is still pending
	if w.templateTurnLocked(bulwark, tank.ServerID, impact) {
		t.Fatal("Bulwark cast during the other breath")
	}
	start := tank.HP
	w.areaRampageTurnLocked(bulwark, tank.ServerID, impact)
	if tank.HP != start {
		t.Fatal("Bulwark rampaged during the other breath")
	}
	move(leaving, 20)
	move(entering, 3)
	w.templateSystem(impact)
	if tank.HP == start || entering.HP == entering.MaxHP || leaving.HP != leaving.MaxHP || otherInstance.HP != otherInstance.MaxHP {
		t.Fatal("breath hit the wrong recipients at impact")
	}
	ready := impact.Add(skyTwinsAreaGap)
	if w.templateTurnLocked(bulwark, tank.ServerID, ready.Add(-time.Millisecond)) {
		t.Fatal("the gap expired before four seconds since impact")
	}
	if !w.templateTurnLocked(bulwark, tank.ServerID, ready) || len(w.npcCasts) != 1 {
		t.Fatal("Bulwark's delayed breath was lost")
	}
	debuff := &ActiveEffect{Caster: bulwark.ServerID, SpellID: 990105, Name: "Chill", Until: ready.Add(24 * time.Second)}
	debuff.Mods.CR = -60
	w.addEffectLocked(tank, debuff, ready)
	w.giveUpLocked(bulwark)
	w.encounterSystem(ready)
	if len(w.npcCasts) != 0 || len(tank.Effects) != 0 || f.areaCast != nil || !f.nextArea.IsZero() {
		t.Fatal("the canceled pull left a pending cast, debuff or area timer")
	}
}

// A breath's warning at the mouth of the twin that casts it: marks no one can
// see or be stopped by, in every raider's view when they cast the twin's
// element, following it until the breath has landed, and gone at once when it
// will not land.
func TestSkyTwinsBreathWarningAtTheMouth(t *testing.T) {
	start := func(t *testing.T, caster int) (*dungeonsRig, *dungeonInst, *NPC, *npcCast) {
		r := newSkyTwins(t, 1)
		w, tank := r.w, r.ps[0]
		sign := &NPC{ServerID: 930903, Name: SkyTwinsSignName, Level: 65, World: 19, NPCType: 0x180, HP: 1, MaxHP: 1,
			ModelID: 1786918188, Size: 1, X: 5109, Y: 235.871, Z: 5715, SpawnX: 5109, SpawnY: 235.871, SpawnZ: 5715}
		w.putNPCLocked(sign)
		w.SpatialIndex.Insert(sign.ServerID, sign.X, sign.Z)
		in := enterSkyTwins(t, r, 0)
		for i := range in.skyTwins.bosses {
			boss := w.skyTwinLocked(in.skyTwins, i)
			boss.tmpl.abilities = []templateAbility{{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE},
				every: 32 * time.Second, pinned: skyTwinsTestBreath(990002+i, "Breath", []Stat{StatFR, StatCR}[i])}}
		}
		boss := w.skyTwinLocked(in.skyTwins, caster)
		w.SpatialIndex.Update(tank.ServerID, tank.X, tank.Z, boss.X, boss.Z+6)
		tank.X, tank.Y, tank.Z = boss.X, boss.Y, boss.Z+6
		w.updateAggro(boss, tank.ServerID, 10)
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.templateTurnLocked(boss, tank.ServerID, r.now) || len(w.npcCasts) != 1 {
			t.Fatal("the breath did not cast")
		}
		return r, in, boss, w.npcCasts[0]
	}
	marks := func(r *dungeonsRig, in *dungeonInst) (out []*NPC) {
		for _, n := range r.w.NPCs {
			if n.Temporary && n.Instance == in.id && n.ModelID == 0 {
				out = append(out, n)
			}
		}
		return out
	}

	for caster, name := range []string{"Talon", "Bulwark"} {
		t.Run(name, func(t *testing.T) {
			r, in, boss, breath := start(t, caster)
			w, sess := r.w, r.ss[0]
			w.mu.Lock()
			defer w.mu.Unlock()
			alive := w.dungeonAliveLocked(in)
			all := len(skyTwinsMouth) + skyTwinsBreathLine + skyTwinsBreathRing
			if got := marks(r, in); len(got) != all || alive != 2 {
				t.Fatalf("%d marks and %d creatures to kill, want %d and 2", len(got), alive, all)
			}
			for _, m := range marks(r, in) {
				if dungeonKillable(m) || m.tmpl != nil || m.skyTwins != nil || slices.Contains(in.npcs, m.ServerID) {
					t.Fatalf("a mark is more than a mark: %+v", m)
				}
			}
			for _, id := range in.skyTwins.warn.marks[:len(skyTwinsMouth)] {
				m := w.NPCs[id]
				if d := distXZ(m.X, m.Z, boss.X, boss.Z); d < 7 || d > 8 || m.Y < boss.Y+7 {
					t.Errorf("a mark stands %.1f from the twin and %.1f over it, not at its mouth", d, m.Y-boss.Y)
				}
			}
			casts := func() (n int) {
				for _, m := range drain(sess) {
					if opOfMsg(m) == protocol.OpcodeCastingCombat && binary.LittleEndian.Uint32(m[len(m)-4:]) == skyTwinsWarnFX[caster] {
						if ms := binary.LittleEndian.Uint32(m[len(m)-8:]); ms != uint32((breath.lands.Sub(r.now) - skyTwinsWarnFrom).Milliseconds()) {
							t.Errorf("a mark's cast lasts %d ms, which is not up to the breath's landing", ms)
						}
						n++
					}
				}
				return n
			}
			w.encounterSystem(r.now.Add(skyTwinsWarnFrom - time.Millisecond))
			if n := casts(); n != 0 {
				t.Fatalf("%d casts before the marks are in view", n)
			}
			w.visibilitySystem()
			boss.X, boss.Facing = boss.X+2, boss.Facing+1
			w.encounterSystem(r.now.Add(skyTwinsWarnFrom))
			if n := casts(); n != all {
				t.Fatalf("a raider was sent %d of the warning's %d casts", n, all)
			}
			for i, id := range in.skyTwins.warn.marks {
				x, y, z := w.skyTwinsMarkAtLocked(boss, &in.skyTwins.warn, i, r.now.Add(skyTwinsWarnFrom))
				if i < len(skyTwinsMouth) {
					x, y, z = skyTwinsMouthOf(boss, skyTwinsMouth[i])
				}
				if m := w.NPCs[id]; m.X != x || m.Y != y || m.Z != z {
					t.Errorf("mark %d did not follow the twin", i)
				}
			}
			w.encounterSystem(r.now.Add(skyTwinsWarnFrom + time.Second))
			if n := casts(); n != 0 {
				t.Errorf("%d casts more than one a mark", n)
			}
			w.templateSystem(breath.lands)
			w.encounterSystem(breath.lands.Add(skyTwinsWarnTail - time.Millisecond))
			if got := len(marks(r, in)); got != all {
				t.Fatalf("%d marks as the breath's burst ends, want %d", got, all)
			}
			w.encounterSystem(breath.lands.Add(skyTwinsWarnTail))
			if got := len(marks(r, in)); got != 0 {
				t.Fatalf("%d marks left after the breath", got)
			}
		})
	}

	for name, end := range map[string]func(r *dungeonsRig, in *dungeonInst, boss *NPC){
		"the caster's death": func(r *dungeonsRig, in *dungeonInst, boss *NPC) {
			boss.HP = 0
			r.w.killNPC(boss)
		},
		"a leash reset": func(r *dungeonsRig, in *dungeonInst, boss *NPC) { r.w.giveUpLocked(boss) },
		"a wipe":        func(r *dungeonsRig, in *dungeonInst, boss *NPC) { r.ps[0].HP = 0 },
		"both deaths": func(r *dungeonsRig, in *dungeonInst, boss *NPC) {
			for i := range in.skyTwins.bosses {
				n := r.w.skyTwinLocked(in.skyTwins, i)
				n.HP = 0
				r.w.killNPC(n)
			}
		},
		"the instance closing": func(r *dungeonsRig, in *dungeonInst, boss *NPC) {
			r.w.dungeonCloseLocked(in, "test", r.now)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, in, boss, _ := start(t, 0)
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			end(r, in, boss)
			r.w.encounterSystem(r.now.Add(time.Second))
			if got := len(marks(r, in)); got != 0 {
				t.Fatalf("%d marks left", got)
			}
		})
	}
}

// Each twin's average quad on a tank at neutral distance and even health, and
// its swing cap. The whole of a tank's damage, with its crits, breaths and
// rampages, is TestSkyTwinsAreaCadence's. The balance rows are the test's
// values.
func TestSkyTwinsTankPressure(t *testing.T) {
	w := NewWorld()
	w.SetBalance(NewBalance([]database.BalanceLevel{
		{Level: 60, HPPct: 400, DamagePct: 160, ConPct: 100},
	}, []database.BalanceCon{{Diff: 5, DamagePct: 230, TakenPct: 90}}).WithClassLevels([]database.BalanceClassLevel{
		{Class: 0, Level: 60, MeleeTakenPct: 85},
	}))
	f := &skyTwinsFight{bosses: [2]EntityID{1001, 1002}}
	armour := [4]int{2500, 4500, 6850, 10000}
	twins := [2]struct {
		name string
		cap  int
		quad [len(armour)]float64
	}{
		{"Talon", 1950, [...]float64{7772.5, 7169.8, 6643.5, 6289.5}},
		{"Bulwark", 900, [...]float64{3553.1, 3215.0, 2979.3, 2821.0}},
	}
	for i := range twins {
		n := &NPC{ServerID: f.bosses[i], Level: 65, skyTwins: f, X: float32(i) * skyTwinsNeutral,
			tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: skyTwinsInstalled(t, i).MeleePct}}}
		w.NPCs[n.ServerID] = n
	}
	for i, twin := range twins {
		n := w.NPCs[f.bosses[i]]
		if length, _, _, hits := npcRound(n); length != 6*time.Second || len(hits) != 4 {
			t.Fatalf("a round is %v and %d hits, not six seconds and four", length, len(hits))
		}
		for k, ac := range armour {
			p := &Player{Level: 60, AC: ac, Agi: 400}
			width, sum, high := npcMeleeRollFor(n, p).Width, 0, 0
			for k := 0; k <= width; k++ {
				hit := w.skyTwinsMeleeLocked(n, w.npcHitPlayerLocked(n, p, npcMeleeOn(n, p, func(int) int { return k })))
				sum, high = sum+hit, max(high, hit)
			}
			got, want := 4*float64(sum)/float64(width+1), twin.quad[k]
			t.Logf("%s at %d AC: the average quad %.1f and the highest %d", twin.name, ac, got, 4*high)
			if math.Abs(got-want) > 0.05 {
				t.Errorf("%s at %d AC: an average quad of %.2f, want %.1f", twin.name, ac, got, want)
			}
			if high > twin.cap {
				t.Errorf("%s at %d AC: a swing of %d, over its cap of %d", twin.name, ac, high, twin.cap)
			}
		}
	}
}

func TestSkyTwinsLayoutOnBakedGround(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names the baked ground")
	}
	world, room := readSkyTwinsRoom(t)
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	env, err := ground.OpenEnv(dir)
	if err != nil || !env.Knows(world) {
		t.Skipf("missing baked world %d environment: %v", world, err)
	}
	room.Layout["landing"] = [3]float32{room.Entrance.X, room.Entrance.Y, room.Entrance.Z}
	for name, spot := range room.Layout {
		h, _, roof, ok := g.Stand(world, spot[0], spot[1], spot[2])
		flags, known := env.Flags(world, spot[0], h+0.1, spot[2])
		if !ok || roof || !known || flags&4 != 0 || math.Abs(float64(h-spot[1])) > 0.1 {
			t.Errorf("%s at %v has floor %.3f, roof %v, flags %d (known %v)", name, spot, h, roof, flags, known)
		}
	}
}
