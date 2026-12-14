package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// Use the same placement as a board trip, including the raid seat check.
func (r *dungeonsRig) placeMercTrip(t *testing.T) {
	t.Helper()
	due := r.w.gates.due
	r.w.gates.due = nil
	if len(due) != 1 {
		t.Fatalf("got %d trips, want one", len(due))
	}
	g := due[0]
	if _, _, ok := r.w.PlaceFacing(g.P.ServerID, g.To.X, g.To.Y, g.To.Z, g.To.World, g.Facing); !ok {
		t.Fatal("could not place raid traveller")
	}
	if g.RaidEntry != 0 {
		r.w.FinishRaidEntry(g.P.ServerID, g.RaidEntry)
	}
}

func TestIcetombMercsWaitOutside(t *testing.T) {
	r := newDungeons(t, 2)
	d := fullNamedKingRecipe(t)
	w, s, p := r.w, r.ss[0], r.ps[0]
	w.SetDungeons(true, d.World, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(d.World, false); dungeonWorlds[d.World].Store(false) })
	r.group(r.ps...)
	s.SetServerWorlds([]uint8{d.World})
	kits := []MercKit{{Name: "One", Level: p.Level, Class: 10}, {Name: "Two", Level: p.Level}}
	var hired []*mercState
	for i, kit := range kits {
		if _, why, standby := w.HireMercAt(s, i+1, kit, MercAssist, r.now); why != "" || standby {
			t.Fatalf("initial hire %d: %q, standby %t", i+1, why, standby)
		}
		ms := w.mercAtLocked(p, i+1)
		if ms == nil {
			t.Fatalf("no active merc in slot %d", i+1)
		}
		hired = append(hired, ms)
	}
	w.putNPCLocked(&NPC{ServerID: 4900, Name: "Fire Elemental", Level: 39, HP: 2340, MaxHP: 2340, Size: 1, NPCType: 0x80})
	fire := bookSpell(717, "Fire Elemental", 0, 0, 0, 0, "Summons a Fire Elemental to aid you")
	fire.Level = 28
	w.mercSummonLandLocked(hired[0], &fire, r.now)
	pet := hired[0].pet
	if pet == nil {
		t.Fatal("mercenary did not summon its pet")
	}
	// A failed board transfer must not disturb the player's group.
	if why, ok := w.DungeonEnterVia(s, d.Key, d.Via, r.now); !ok {
		t.Fatal(why)
	}
	w.mercSystem(r.now)
	w.gates.due = nil
	w.FinishRaidEntry(p.ServerID, p.raidEntry)
	if len(w.mercsOfLocked(p)) != 2 || pet.npc.Dead {
		t.Fatal("lost mercs or pet despite failed transfer")
	}
	if why, ok := w.DungeonEnterVia(s, d.Key, d.Via, r.now); !ok {
		t.Fatal(why)
	}
	r.placeMercTrip(t)
	if w.playerIcetombRaidLocked(p) == nil {
		t.Fatal("did not reach the Named King raid")
	}
	g := w.groups[p.GroupID]
	if g == nil || !groupHas(g, p.ServerID) || !groupHas(g, r.ps[1].ServerID) {
		t.Fatal("the two players should remain grouped")
	}
	for _, ms := range hired {
		if w.NPCs[ms.npc.ServerID] != nil || groupHas(g, ms.npc.ServerID) {
			t.Errorf("%s still in the world or group on arrival", ms.npc.Name)
		}
	}
	if hired[0].pet != nil || !pet.npc.Dead {
		t.Fatal("mercenary left its pet in play")
	}
	if why := w.MercTeamRefusal(s); why == "" {
		t.Error("a saved team could be called inside")
	}
	// A login, revive or already queued return must not put a merc inside.
	if _, why, standby := w.HireMercAt(s, 1, kits[0], MercAssist, r.now); why != "" || !standby {
		t.Errorf("return in Icetomb: %q, standby %t", why, standby)
	}
	w.mercSystem(r.now.Add(time.Second))
	if len(w.mercsOfLocked(p)) != 0 || len(w.MercStandby(s)) != 2 {
		t.Fatalf("want both mercs on standby, got %v", w.MercStandby(s))
	}
	for _, note := range w.mercNotes {
		if note.Kind == MercNoteBack {
			t.Fatal("standby called back inside the raid")
		}
	}
	if why, ok := w.DungeonLeave(s); !ok {
		t.Fatal(why)
	}
	r.placeMercTrip(t)
	w.mercBenchSystemLocked(r.now.Add(2 * time.Second))
	for _, note := range w.mercNotes {
		if note.Kind == MercNoteBack {
			w.HireMercAt(note.Sess, note.Slot, kits[note.Slot-1], MercAssist, r.now.Add(2*time.Second))
		}
	}
	if len(w.mercsOfLocked(p)) != 2 || len(w.MercStandby(s)) != 0 {
		t.Fatal("both mercenaries should return after leaving")
	}
}

func TestIcetombMercKeep(t *testing.T) {
	r, _, _ := icetombRaidRig(t, 1)
	kit := MercKit{Name: "Guard", Level: r.ps[0].Level}
	k := KeptMerc{Slot: 1, Name: kit.Name, HPPct: 1, PowerPct: 1}
	if r.w.RestoreMerc(r.ss[0], kit, k, r.now) || r.w.MercStandby(r.ss[0])[1] != kit.Name {
		t.Fatal("a restart should put a previously active merc on standby in Icetomb")
	}
	kept := r.w.keptMercsLocked(r.ps[0], r.now)
	if len(kept) != 1 || !kept[0].Standby {
		t.Fatal("standby must survive another restart")
	}
}

func TestIcetombMercSummonedPlayer(t *testing.T) {
	r, _, _ := icetombRaidRig(t, 2)
	s, p, leader := r.ss[1], r.ps[1], r.ps[0]
	if why, ok := r.w.DungeonLeave(s); !ok {
		t.Fatal(why)
	}
	r.placeMercTrip(t)
	kit := MercKit{Name: "Guard", Level: p.Level}
	if _, why, standby := r.w.HireMercAt(s, 1, kit, MercAssist, r.now); why != "" || standby {
		t.Fatalf("outside hire: %q, standby %t", why, standby)
	}
	// The GM's summon sets the world directly, without PlaceFacing.
	if why, ok := r.w.JoinInstanceOf(p.ServerID, leader.ServerID, true); !ok {
		t.Fatal(why)
	}
	p.World = leader.World
	r.w.UpdatePosition(p.ServerID, leader.X, leader.Y, leader.Z, leader.Facing)
	r.w.mercSystem(r.now.Add(time.Second))
	if len(r.w.mercsOfLocked(p)) != 0 || r.w.MercStandby(s)[1] != kit.Name {
		t.Fatal("mercenary followed a summoned player into Icetomb")
	}
}

func TestIcetombMercRuleLeavesOtherRaidsAlone(t *testing.T) {
	r := newMythic(t, 1)
	s, p := r.ss[0], r.ps[0]
	kit := MercKit{Name: "Guard", Level: p.Level}
	if _, why, standby := r.w.HireMercAt(s, 1, kit, MercAssist, r.now); why != "" || standby {
		t.Fatalf("initial hire: %q, standby %t", why, standby)
	}
	r.enter(t, 0)
	k := KeptMerc{Slot: 2, Name: "Second", HPPct: 1, PowerPct: 1}
	kit.Name = k.Name
	if r.w.mercAtLocked(p, 1) == nil || !r.w.RestoreMerc(s, kit, k, r.now) || r.w.MercTeamRefusal(s) != "" {
		t.Fatal("Mythic Nagafen should still allow mercenaries")
	}
	r.w.mercSystem(r.now.Add(time.Second))
	if len(r.w.mercsOfLocked(p)) != 2 {
		t.Fatal("the raid check benched a hire in Mythic Nagafen")
	}
}

func TestIcetombMercStandbyThroughDuel(t *testing.T) {
	r, in, _ := icetombRaidRig(t, 2)
	w, p, s := r.w, r.ps[0], r.ss[0]
	w.SetDuelArena(func(*session.Session, GateSpot, float32) {})
	t.Cleanup(func() { w.SetDuelArena(nil) })
	for _, player := range r.ss {
		player.SetServerWorlds([]uint8{p.World, DuelArenaWorld})
	}
	r.tick(time.Second) // settle the board seats
	kit := MercKit{Name: "Guard", Level: p.Level}
	if _, why, standby := w.HireMercAt(s, 1, kit, MercAssist, r.now); why != "" || !standby {
		t.Fatalf("expected standby inside the raid: %q", why)
	}
	w.ArenaChallenge(s, 0, r.ps[1].Name, r.now)
	match := w.duels.of[p.ServerID]
	if match == nil {
		t.Fatal("no arena invitation")
	}
	w.DuelAnswer(r.ss[1], match.ID, true, r.now.Add(time.Second))
	if p.World != DuelArenaWorld {
		t.Fatal("failed to enter the duel")
	}
	now := r.now.Add(2 * time.Second)
	w.mercSystem(now)
	for _, note := range w.mercNotes {
		if note.Kind == MercNoteBack {
			t.Error("the arena requested a standby mercenary")
		}
	}
	if w.MercTeamRefusal(s) == "" {
		t.Error("a saved team could be recalled during the trip")
	}
	// A return requested before the trip can arrive while the duel is open.
	if _, why, standby := w.HireMercAt(s, 1, kit, MercAssist, now); why != "" || !standby {
		t.Errorf("late recall in the arena: %q, standby %t", why, standby)
	}
	// Simulate a second hire already out before the return check.
	stale := w.spawnMercLocked(p, 2, MercKit{Name: "Second", Level: p.Level}, MercAssist, now)
	w.DuelCancel(s, now)
	if p.Instance != in.id || w.playerIcetombRaidLocked(p) == nil {
		t.Fatal("duel did not return to the same raid")
	}
	if w.mercLiveLocked(stale) || w.NPCs[stale.npc.ServerID] != nil {
		t.Error("a returning hire was still active before the next tick")
	}
	w.mercSystem(now.Add(time.Second))
	if len(w.raidMercsLocked(p.World, in.id)) != 0 || len(w.MercStandby(s)) != 2 {
		t.Fatal("both hires must stay outside after the duel")
	}
}

func TestIcetombMercMissedPlacement(t *testing.T) {
	r, _, _ := icetombRaidRig(t, 1)
	w, p, s := r.w, r.ps[0], r.ss[0]
	r.tick(time.Second)
	// A hire missed by a direct move must go before its first cast lands,
	// even on a tick when the usual standby pass doesn't run.
	kit := MercKit{Name: "Healer", Level: p.Level, Class: 9}
	ms := w.spawnMercLocked(p, 1, kit, MercAssist, r.now)
	heal := bookSpell(952, "Heal", 1, 0, 0, 40, "Target, Increase Hitpoints by 300")
	p.HP = 100
	w.mercCastLocked(ms, &heal, p.ServerID, false, r.now)
	w.TickCount = 1
	w.mercSystem(r.now.Add(time.Second))
	if p.HP != 100 || len(w.mercCasts) != 0 || w.mercLiveLocked(ms) || w.MercStandby(s)[1] != kit.Name {
		t.Fatalf("missed placement: HP %d, casts %d, standby %v", p.HP, len(w.mercCasts), w.MercStandby(s))
	}
	// Losing the instance while still on the dedicated map is not an exit.
	p.Instance = 0
	if _, why, standby := w.HireMercAt(s, 1, kit, MercAssist, r.now); why != "" || !standby {
		t.Fatal("a hire could enter every instance on the map")
	}
}

func TestIcetombMercUnrelatedDuel(t *testing.T) {
	r, in, _ := icetombRaidRig(t, 1)
	w, p, s := r.w, r.ps[0], r.ss[0]
	if why, ok := w.DungeonLeave(s); !ok {
		t.Fatal(why)
	}
	r.placeMercTrip(t)
	// The duel happens to have the same ID as the raid we just left.
	w.SetDuelArena(func(*session.Session, GateSpot, float32) {})
	t.Cleanup(func() { w.SetDuelArena(nil) })
	w.arenaLandLocked(p, &Duel{ID: in.id}, arenaZ, 0, false)
	kit := MercKit{Name: "Guard", Level: p.Level}
	if _, why, standby := w.HireMercAt(s, 1, kit, MercAssist, r.now); why != "" || standby {
		t.Fatalf("unrelated duel blocked a hire: %q, standby %t", why, standby)
	}
	w.leaveArenaLocked(p)
	w.mercSystem(r.now.Add(time.Second))
	if w.mercAtLocked(p, 1) == nil || len(w.MercStandby(s)) != 0 {
		t.Fatal("ordinary arena return put a hire on standby")
	}
}
