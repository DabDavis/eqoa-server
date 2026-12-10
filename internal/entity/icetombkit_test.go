package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func TestIcetombKitValid(t *testing.T) {
	good := IcetombKit{Resist: "cr", Breath: true, Brand: true, BrandBelowPct: 50, Heat: true, ResistBrand: true, ResistHeat: true}
	if !good.valid() || good.stat() != StatCR {
		t.Fatal("a cold kit with every ability is valid and checked against CR")
	}
	for name, k := range map[string]IcetombKit{
		"no element":                    {Breath: true},
		"MIND (no element of damage)":   {Resist: "MIND", Breath: true},
		"nothing chosen":                {Resist: "CR"},
		"a brand's share with no brand": {Resist: "CR", Heat: true, BrandBelowPct: 50},
		"a share past the whole":        {Resist: "CR", Brand: true, BrandBelowPct: 101},
		"a resisted pulse with none":    {Resist: "CR", Breath: true, ResistHeat: true},
	} {
		if k.valid() {
			t.Errorf("%s: valid", name)
		}
	}
}

// kitRig puts two grouped raiders in one copy of the Named King's arena with the recipe's kit, its abilities the test's.
func kitRig(t *testing.T, kit IcetombKit) (*dungeonsRig, *dungeonInst, *NPC) {
	t.Helper()
	r := newDungeons(t, 2)
	w := r.w
	d := namedKingRecipe(t)
	cfg := *d.Icetomb
	cfg.Kit = &kit
	d.Icetomb = &cfg
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	r.group(r.ps[0], r.ps[1])
	for i, sess := range r.ss {
		sess.SetServerWorlds([]uint8{20})
		if why, ok := w.DungeonEnterVia(sess, d.Key, d.Via, r.now); !ok {
			t.Fatalf("raider %d could not enter: %s", i, why)
		}
	}
	r.land()
	in := w.dungeons.insts[r.ps[0].Instance]
	if in == nil || r.ps[1].Instance != in.id {
		t.Fatal("the party must share one instance")
	}
	king := w.NPCs[in.icetomb.boss]
	for i, p := range r.ps { // in a line ahead of him, both in his beam's path
		w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
		p.X, p.Y, p.Z = king.X, king.Y, king.Z+float32(10+10*i)
		p.HP, p.MaxHP = 1_000_000, 1_000_000
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
	}
	king.CurrentEnemy = r.ps[0].ServerID
	w.npcTakesLocked(king, 1, r.now) // the pull
	return r, in, king
}

func (r *dungeonsRig) kitStep(in *dungeonInst, d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(250 * time.Millisecond)
		r.w.mu.Lock()
		r.w.stepIcetombLocked(in, r.now)
		r.w.mu.Unlock()
	}
}

// A cold breath is checked against cold resist: a raider with a high CR takes less of it than one with the same FR,
// whose FR does nothing (the negative control), and the King stands for his beam.
func TestIcetombKitBreathIsResistedByItsElement(t *testing.T) {
	r, in, king := kitRig(t, IcetombKit{Resist: "CR", Breath: true})
	cold, fire := r.ps[0], r.ps[1]
	cold.Mods.CR, fire.Mods.FR = 300, 300
	r.kitStep(in, mythicBreathFirst+mythicBreathWarn-mythicBreathAim+250*time.Millisecond)
	if !r.w.icetombHoldsLocked(king, r.now) {
		t.Fatal("he must stand for his beam's aim")
	}
	r.kitStep(in, mythicBreathAim+mythicBeamFor+time.Second)
	lostCold, lostFire := cold.MaxHP-cold.HP, fire.MaxHP-fire.HP
	if lostFire <= 0 || lostCold <= 0 || lostCold >= lostFire {
		t.Fatalf("breath: CR 300 lost %d, FR 300 (no CR) lost %d: want both hit, the cold resist taking less", lostCold, lostFire)
	}
	if r.w.icetombHoldsLocked(king, r.now) || in.icetomb.kit.beamHits != 0 {
		t.Fatal("the beam must end and his swings come back")
	}
}

// The brand begins only below its share of his hit points, marks a raider who is not his tank, and bursts into a pool.
func TestIcetombKitBrandBeginsBelowItsShare(t *testing.T) {
	r, in, king := kitRig(t, IcetombKit{Resist: "CR", Brand: true, BrandBelowPct: 50, ResistBrand: true})
	king.HP = king.MaxHP * 6 / 10
	r.kitStep(in, mythicBrandFirst+mythicBrandWarn+2*time.Second)
	if in.icetomb.kit.brandArmed || len(in.icetomb.kit.pools) != 0 {
		t.Fatal("no brand above its share")
	}
	king.HP = king.MaxHP * 49 / 100
	r.kitStep(in, mythicBrandFirst+time.Second)
	if !in.icetomb.kit.brandArmed || in.icetomb.kit.brandOn != r.ps[1].ServerID {
		t.Fatalf("the brand must mark the raider who is not his tank: on %d", in.icetomb.kit.brandOn)
	}
	r.kitStep(in, mythicBrandWarn+mythicPoolDelay+time.Second)
	if len(in.icetomb.kit.pools) != 1 || r.ps[1].HP >= r.ps[1].MaxHP {
		t.Fatalf("the brand must burst into a pool that burns its raider: %d pools, HP %d", len(in.icetomb.kit.pools), r.ps[1].HP)
	}
	// a wipe ends the pull's kit and its pools
	for _, p := range r.ps {
		p.HP = 0
	}
	r.kitStep(in, 250*time.Millisecond)
	if in.icetomb.kit.active || len(in.icetomb.kit.pools) != 0 {
		t.Fatal("a wipe must end the kit")
	}
}

// The pulse is the ramp's, checked against the element when the kit says so; behind the ice shield it lands at the
// shielded figure.
func TestIcetombKitHeatRampsAndShieldBoosts(t *testing.T) {
	r, in, _ := kitRig(t, IcetombKit{Resist: "CR", Heat: true})
	p := r.ps[0]
	r.kitStep(in, mythicHeatEvery+500*time.Millisecond) // the kit begins at the pull's first tick
	first, _ := MythicHeat(0)
	if lost := p.MaxHP - p.HP; lost != first {
		t.Fatalf("the first pulse took %d, want %d", lost, first)
	}
	p.HP = p.MaxHP
	in.icetomb.walled = true
	in.icetomb.pulseAt = r.now.Add(time.Hour) // the shield's own frost pulse kept out of the count
	r.kitStep(in, mythicHeatEvery)
	second, _ := MythicHeat(1)
	if lost := p.MaxHP - p.HP; lost != second*mythicHeatValveTarget/mythicHeatTargetDamage {
		t.Fatalf("a shielded pulse took %d, want %d", lost, second*mythicHeatValveTarget/mythicHeatTargetDamage)
	}
}

// With no kit in the recipe nothing of it runs (the control for the tests above).
func TestIcetombWithoutKitHasNone(t *testing.T) {
	r := newDungeons(t, 1)
	d := namedKingRecipe(t)
	cfg := *d.Icetomb
	cfg.Kit = nil
	d.Icetomb = &cfg
	r.w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	r.ss[0].SetServerWorlds([]uint8{20})
	if why, ok := r.w.DungeonEnterVia(r.ss[0], d.Key, d.Via, r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	in := r.w.dungeons.insts[r.ps[0].Instance]
	king := r.w.NPCs[in.icetomb.boss]
	r.w.npcTakesLocked(king, 1, r.now)
	hp := r.ps[0].HP
	r.kitStep(in, time.Minute)
	if in.icetomb.kit.active || r.ps[0].HP != hp {
		t.Fatal("no kit, no abilities")
	}
}

// The King takes the template npctemplate gives his name at his spawn, as a reload would give it.
func TestIcetombKingTakesHisNamesTemplate(t *testing.T) {
	r := newDungeons(t, 1)
	tm := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "test king", Class: 0, HPPct: 200, TakenPct: 100, MeleePct: 100,
		MeleeFixed: 123, MeleeMin: 45}}
	r.w.templates.byName = map[string]*ClassTemplate{"test king": tm}
	r.w.templates.use = map[string]string{database.NPCClassKey("The Named King"): "test king"}
	d := namedKingRecipe(t)
	r.w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	r.ss[0].SetServerWorlds([]uint8{20})
	if why, ok := r.w.DungeonEnterVia(r.ss[0], d.Key, d.Via, r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	king := r.w.NPCs[r.w.dungeons.insts[r.ps[0].Instance].icetomb.boss]
	if king.TemplateName() != "test king" || king.Class != 0 || king.MaxHP != 2*d.Icetomb.King.MaxHP || king.HP != king.MaxHP {
		t.Fatalf("the King must fight by his name's template: %q class %d HP %d/%d", king.TemplateName(), king.Class, king.HP, king.MaxHP)
	}
}
