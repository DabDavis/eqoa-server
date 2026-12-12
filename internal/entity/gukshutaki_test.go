package entity

import (
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/worlds"
)

func shutakiRig(t *testing.T, shard string) (*dungeonsRig, *dungeonInst, *NPC) {
	t.Helper()
	return shutakiRigOf(t, shard, 2, false)
}

// shutakiRigOf is shutakiRig with count players, grouped or not, the first put on
// the raid's Shutaki (PR #99).
func shutakiRigOf(t *testing.T, shard string, count int, grouped bool) (*dungeonsRig, *dungeonInst, *NPC) {
	t.Helper()
	r := newShutakiRigN(t, shard, count)
	if grouped {
		r.group(r.ps...)
	}
	in := enterGukWard(t, r, 0)
	for _, id := range in.npcs {
		if b := r.w.NPCs[id]; b.CopyOf == shutakiRow {
			r.w.putAtLocked(r.ps[0], 14, b.X, b.Y, b.Z)
			return r, in, b
		}
	}
	t.Fatal("missing raid copy")
	return nil, nil, nil
}

func newShutakiRig(t *testing.T, shard string) *dungeonsRig {
	t.Helper()
	return newShutakiRigN(t, shard, 2)
}

func newShutakiRigN(t *testing.T, shard string, count int) *dungeonsRig {
	t.Helper()
	r := newDungeons(t, count)
	r.w.ConfigureGukWard(shard)
	n := &NPC{ServerID: shutakiRow, Name: "Shutaki", World: 14, HP: 1000, MaxHP: 1000, Level: 66, X: 24676, Y: -2, Z: 28989.1, SpawnX: 24676, SpawnY: -2, SpawnZ: 28989.1}
	r.w.putNPCLocked(n)
	r.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	defs := dungeonsTestDefs()
	defs[0].Boxes = append(defs[0].Boxes, DungeonBox{X0: 24670, X1: 24710, Z0: 28984, Z1: 28998})
	r.w.SetDungeons(true, 14, defs, DungeonSettings{})
	return r
}

func TestShutakiMists(t *testing.T) {
	r, in, b := shutakiRig(t, "heirloom")
	w, p := r.w, r.ps[0]
	other := enterGukWard(t, r, 1)
	q := r.ps[1]
	w.putAtLocked(q, 14, p.X, p.Y, p.Z)
	pr, lr := p.StatNow(StatPR), p.StatNow(StatLR)
	f := in.shutaki
	beforeTalk := time.Now()
	if w.npcTakesLocked(b, 100, r.now) != 0 || w.TalkShutaki(q, b.ServerID) || f.party != nil || !w.TalkShutaki(p, b.ServerID) {
		t.Fatal("passive talk-start or instance isolation failed")
	}
	nprops := len(f.props)
	if nprops != len(shutakiBeds)+len(shutakiBeds)/2 || !w.TalkShutaki(p, b.ServerID) || len(f.props) != nprops {
		t.Fatal("wrong or duplicated beds")
	}
	if w.NPCs[f.props[0]].ModelID != worlds.ShutakiGreenCap || w.NPCs[f.props[1]].ModelID != worlds.ShutakiBlueCap {
		t.Fatal("incorrect mushroom bodies")
	}
	now := f.next
	if now.Before(beforeTalk.Add(15*time.Second)) || now.After(time.Now().Add(15*time.Second)) {
		t.Fatal("first warning not scheduled fifteen seconds after engagement")
	}
	w.spellHitLocked(p, r.ss[0], b, 1000, numberProc)
	if b.HP != 1500 || b.shutakiMist {
		t.Fatal("crossing 75% HP still triggered a mist")
	}
	prev := 0
	for stage := 1; stage <= 4; stage++ {
		at := now
		w.stepShutakiLocked(in, at.Add(-time.Millisecond))
		if b.shutakiMist || b.gukProtected {
			t.Fatal("early mist", stage)
		}
		w.stepShutakiLocked(in, at)
		if b.MaxHP != 2500 || b.HP != 1500 || !b.shutakiMist || !b.gukProtected || w.npcTakesLocked(b, 9999, now) != 0 || f.color == prev || f.start != at {
			t.Fatal("mist cycle skipped", stage, b.HP)
		}
		prev = f.color
		if f.fog[0].id == 0 || f.fog[len(f.fog)-1].id != 0 {
			t.Fatal("mist failed to start at the boss")
		}
		w.visibilitySystem()
		drain(r.ss[0])
		drain(r.ss[1])
		anchor := w.objectIDSeenByLocked(r.ss[0], f.fog[0].id)
		model := int64(worlds.ShutakiPoisonFog)
		fx := worlds.ShutakiPoisonCloud
		if f.color == shutakiBlue {
			fx = worlds.ShutakiStormCloud
			model = worlds.ShutakiLightningFog
		}
		for _, step := range []struct {
			after time.Duration
			want  int
		}{{199 * time.Millisecond, 0}, {200 * time.Millisecond, 1}, {time.Second, 0}, {1200 * time.Millisecond, 1}} {
			w.stepShutakiLocked(in, at.Add(step.after))
			got := 0
			for _, c := range castsIn(drain(r.ss[0])) {
				if c.caster == anchor {
					if c.target != anchor || c.fx != fx {
						t.Fatalf("mist cast from %d had target %d and effect %#x", anchor, c.target, c.fx)
					}
					got++
				}
			}
			if anchor == 0 || got != step.want || len(castsIn(drain(r.ss[1]))) != 0 {
				t.Fatalf("stage %d at %v: saw %d mist casts from %d, want %d in this instance only", stage, step.after, got, anchor, step.want)
			}
		}
		for _, bed := range shutakiBeds {
			if bed.pr == f.color {
				w.putAtLocked(p, 14, bed.x, -2, bed.z)
				break
			}
		}
		before := p.HP
		w.stepShutakiLocked(in, at.Add(2*time.Second-time.Millisecond))
		if f.pulses != 0 {
			t.Fatal("early mist damage")
		}
		w.stepShutakiLocked(in, at.Add(2*time.Second))
		if f.pulses != 1 {
			t.Fatal("missing first pulse after two seconds")
		}
		if p.HP != before || p.StatNow(StatPR) != pr+f.color || p.StatNow(StatLR) != lr-f.color {
			t.Fatal("matching bed or resist sign failed", stage)
		}
		for _, m := range f.fog {
			n := w.NPCs[m.id]
			if n == nil || n.Y != shutakiFloor || n.ModelID != model || !n.NoSelect {
				t.Fatal("missing full-width floor fog")
			}
		}
		for _, bed := range shutakiBeds {
			if bed.pr == -f.color {
				w.putAtLocked(p, 14, bed.x, -2, bed.z)
				break
			}
		}
		w.stepShutakiLocked(in, f.next)
		if p.HP >= before || before-p.HP < max(1, p.MaxHPNow()*22/100/4) || p.sporePR != -f.color {
			t.Fatal("wrong color did not take Nagafen pool damage")
		}
		p.HP = before
		w.putAtLocked(p, 14, 24689, -2, 28991)
		w.stepShutakiLocked(in, f.next)
		if b.shutakiMist || b.gukProtected || len(f.fog) != 0 || p.sporePR != 0 || p.HP >= before {
			t.Fatal("mist did not clear after the third pulse")
		}
		p.HP = before
		now = at.Add(15 * time.Second)
		if f.next != now {
			t.Fatal("mist start interval changed")
		}
	}
	if q.sporePR != 0 || other.shutaki.party != nil {
		t.Fatal("cross-instance fight")
	}
	ids := append([]EntityID(nil), f.props...)
	w.spellHitLocked(p, r.ss[0], b, 5000, numberProc)
	w.stepShutakiLocked(in, now)
	if !b.Dead || in.shutaki != nil {
		t.Fatal("no kill after final mist")
	}
	for _, id := range ids {
		if w.NPCs[id] != nil {
			t.Fatal("mushrooms persisted after kill")
		}
	}
}

func TestShutakiPartyChangesCapsBetweenMistPulses(t *testing.T) {
	r, in, b := shutakiRigOf(t, "heirloom", 3, true)
	w, f := r.w, in.shutaki
	for i := 1; i < len(r.ps); i++ {
		if enterGukWard(t, r, i) != in {
			t.Fatal("party did not enter together")
		}
	}
	if !w.TalkShutaki(r.ps[0], b.ServerID) {
		t.Fatal("encounter did not start")
	}
	f.color = shutakiGreen
	for _, phase := range []struct {
		attack        string
		safe, crossed int64
	}{
		{"Emerald Blight", worlds.ShutakiGreenRing.Safe, worlds.ShutakiBlueRing.Unsafe},
		{"Cobalt Sporestorm", worlds.ShutakiBlueRing.Safe, worlds.ShutakiGreenRing.Unsafe},
	} {
		w.stepShutakiLocked(in, f.next)
		var safe, crossed *NPC
		for _, id := range f.floors {
			switch n := w.NPCs[id]; n.ModelID {
			case phase.safe:
				safe = n
			case phase.crossed:
				crossed = n
			}
		}
		if safe == nil || crossed == nil {
			t.Fatalf("%s is showing the wrong markers", phase.attack)
		}
		for pulse := range shutakiPulses {
			for i, p := range r.ps {
				p.HP = p.MaxHPNow()
				switch (i + pulse) % 3 {
				case 0: // Just inside the visible outer ring.
					w.putAtLocked(p, b.World, safe.X+shutakiRadius-.05, shutakiFloor, safe.Z)
				case 1: // Directly over the wrong color.
					w.putAtLocked(p, b.World, crossed.X, shutakiFloor+1, crossed.Z)
				case 2: // Bare floor just past the matching ring.
					w.putAtLocked(p, b.World, safe.X+shutakiRadius+.05, shutakiFloor, safe.Z)
				}
				drain(r.ss[i])
			}
			w.stepShutakiLocked(in, f.next)
			for i, p := range r.ps {
				covered := (i+pulse)%3 == 0
				line := phase.attack + " hits you for"
				if covered {
					line = "shelter you from " + phase.attack
				}
				if (p.HP == p.MaxHPNow()) != covered || !chatHas(r.ss[i], line) {
					t.Fatalf("%s pulse %d player %d: HP %d/%d, expected covered=%v and %q", phase.attack, pulse, i, p.HP, p.MaxHPNow(), covered, line)
				}
			}
		}
	}
}

func TestShutakiMercenaryCover(t *testing.T) {
	r, in, b := shutakiRig(t, "heirloom")
	w, p := r.w, r.ps[0]
	w.TalkShutaki(p, b.ServerID)
	m := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Mercenary", Level: 60, HP: 1000, MaxHP: 1000, Owner: p.ServerID, World: 14, Instance: in.id, X: 24689, Y: -2, Z: 28991}
	m.merc = &mercState{owner: p, npc: m, slot: 1, body: &Player{Level: 60, HP: 1000, MaxHP: 1000}}
	w.putNPCLocked(m)
	w.mercs = map[EntityID][]*mercState{p.ServerID: {m.merc}}
	f := in.shutaki
	w.stepShutakiLocked(in, f.next)
	var safe sporeBed
	for _, bed := range shutakiBeds {
		if bed.pr == f.color {
			safe = bed
			break
		}
	}
	w.putAtLocked(p, 14, safe.x, -2, safe.z)
	w.stepShutakiLocked(in, f.next)
	if m.HP != m.MaxHP {
		t.Fatal("mercenary's owner reached safety but the mercenary still took damage")
	}
	w.putAtLocked(p, 14, 24689, -2, 28991)
	m.X, m.Z = safe.x, safe.z
	w.stepShutakiLocked(in, f.next)
	if m.HP != m.MaxHP {
		t.Fatal("matching bed failed to protect the mercenary")
	}
	m.X, m.Z = p.X, p.Z
	w.stepShutakiLocked(in, f.next)
	if m.HP >= m.MaxHP {
		t.Fatal("exposed mercenary escaped mist")
	}
}

func TestShutakiRecallWipeAndScope(t *testing.T) {
	r, in, b := shutakiRig(t, "heirloom")
	w, p := r.w, r.ps[0]
	q := r.ps[1]
	q.World, q.Instance = 14, in.id
	w.putAtLocked(q, 14, 24702, -2, 28975)
	if !w.TalkShutaki(p, b.ServerID) {
		t.Fatal("could not start")
	}
	w.putAtLocked(p, 14, 24702, -2, 28979)
	w.stepShutakiLocked(in, r.now)
	if !shutakiHall(p.X, p.Y, p.Z) || p.sporePR != 0 || q.Z != 28975 {
		t.Fatal("incorrect recall or bystander summoned")
	}
	w.putAtLocked(p, 14, 24677, -2, 28989)
	w.stepShutakiLocked(in, r.now)
	if p.sporePR != 300 {
		t.Fatal("no green cover")
	}
	w.stepShutakiLocked(in, in.shutaki.next)
	w.stepShutakiLocked(in, in.shutaki.start.Add(time.Second))
	p.HP = 0
	w.stepShutakiLocked(in, r.now)
	if p.sporePR != 0 || in.shutaki.party != nil || in.shutaki.fog != nil || !b.gukProtected || b.shutakiMist || b.HP != 2500 || b.MaxHP != 2500 {
		t.Fatal("wipe failed to reset the room")
	}
	p.HP = p.MaxHP
	if !w.TalkShutaki(p, b.ServerID) {
		t.Fatal("could not restart")
	}
	ids := append([]EntityID(nil), in.shutaki.props...)
	w.dungeonCloseLocked(in, "test", r.now)
	for _, id := range ids {
		if w.NPCs[id] != nil {
			t.Fatal("room art survived instance close")
		}
	}
	l, li, lb := shutakiRig(t, "live")
	if lb.MaxHP != 1000 || w.NPCs[shutakiRow].MaxHP != 1000 || li.shutaki != nil || l.w.TalkShutaki(l.ps[0], lb.ServerID) || lb.gukProtected || w.NPCs[shutakiRow].gukProtected {
		t.Fatal("non-heroic or non-Heirloom spawn modified")
	}
}

func TestShutakiHallMistVisibleInCrowd(t *testing.T) {
	r, in, boss := shutakiRig(t, "heirloom")
	w, p := r.w, r.ps[0]
	if !w.TalkShutaki(p, boss.ServerID) {
		t.Fatal("encounter did not start")
	}
	w.putAtLocked(p, 14, 24704, -2, 28991)
	for i := 0; i < 32; i++ {
		n := &NPC{ServerID: w.allocFreeIDLocked(), World: 14, Instance: in.id, X: p.X, Y: p.Y, Z: p.Z, HP: 1, MaxHP: 1}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	w.stepShutakiLocked(in, in.shutaki.next)
	f := in.shutaki
	w.stepShutakiLocked(in, f.start.Add(2*time.Second))
	for _, x := range []float32{24704, 24674} {
		w.putAtLocked(p, 14, x, -2, 28991)
		w.visibilitySystem()
		view := GetOrCreateVisibility(r.ss[0]).ChannelEntity
		for i, bed := range shutakiBeds {
			if distXZ(bed.x, bed.z, p.X, p.Z) <= 5 && (!slices.Contains(view, f.props[i]) || !slices.Contains(view, f.floors[i])) {
				t.Fatalf("player at %v missing nearby cover at %+v", x, bed)
			}
		}
		for _, bank := range f.fog {
			if bank.id == 0 || !slices.Contains(view, bank.id) {
				t.Fatalf("player at %v missing fog at %v", x, bank.x)
			}
		}
	}
}

func TestShutakiHealthSurvivesTemplateAndBalanceReloads(t *testing.T) {
	r, _, boss := shutakiRig(t, "heirloom")
	w := r.w
	const name = "heroic guk shutaki"
	tmpl := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: name, HPPct: 337}}
	w.templates.use = map[string]string{RowKey(shutakiRow): name}
	w.templates.byName = map[string]*ClassTemplate{name: tmpl}
	for range 2 {
		w.applyTemplateLocked(boss)
		if boss.MaxHP != 8425 {
			t.Fatalf("applying the template gave %d HP, want 337%% of 1000, then 2.5×", boss.MaxHP)
		}
		delete(w.templates.use, RowKey(shutakiRow))
		w.applyTemplateLocked(boss)
		if boss.MaxHP != 2500 {
			t.Fatalf("removing the template gave %d HP, want 2500", boss.MaxHP)
		}
		w.templates.use[RowKey(shutakiRow)] = name
	}
	w.applyTemplateLocked(boss)
	row := w.NPCs[shutakiRow]
	w.applyTemplateLocked(row)
	w.applyBalanceLocked(row)
	w.applyBalanceLocked(boss)
	if want := (5*row.MaxHP + 1) / 2; boss.MaxHP != want || boss.HP != want {
		t.Fatalf("balance reload: source %d, test copy %d/%d, want %d", row.MaxHP, boss.HP, boss.MaxHP, want)
	}
}

func TestShutakiWaveFromPulledPosition(t *testing.T) {
	for _, origin := range []float32{24674, 24688, 24704} {
		r, in, boss := shutakiRig(t, "heirloom")
		w, p := r.w, r.ps[0]
		w.TalkShutaki(p, boss.ServerID)
		boss.X = origin
		w.stepShutakiLocked(in, in.shutaki.next)
		f := in.shutaki
		boss.X = 24676 // displacement after the cast must not redirect the wave
		if len(f.fog) != 8 {
			t.Fatalf("got %d banks", len(f.fog))
		}
		for tick := range 5 {
			w.stepShutakiLocked(in, f.start.Add(time.Duration(tick)*500*time.Millisecond))
			for i, bank := range f.fog {
				left := float32(24673 + 4*i)
				right := left + 4
				want := left <= origin+float32(8*tick) && right >= origin-float32(8*tick)
				if (bank.id != 0) != want || bank.x != left+2 || bank.z != 28991 {
					t.Fatalf("origin %v tick %d: bank %d = %+v, want active %v", origin, tick, i, bank, want)
				}
			}
		}
	}
}
