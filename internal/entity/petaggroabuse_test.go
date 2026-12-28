package entity

import (
	"math/rand"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// A creature that takes no hate from a pet (a Metal Moogie in his duel, another
// party's reserved creature) is not drawn by one: it would be drawn again, with
// its companions and a log line, twice a second for as long as the pet stood there.
func TestAPetDrawsNoneThatTakesNoHateFromIt(t *testing.T) {
	for name, set := range map[string]func(*aggroFix, *NPC){
		"its owner's duel": func(f *aggroFix, n *NPC) { n.challenge = &npcChallenge{player: f.p.ServerID} },
		"a pet not yet of the party": func(f *aggroFix, n *NPC) {
			n.reserve = &npcReserve{may: map[EntityID]bool{f.p.ServerID: true}}
		},
	} {
		f, pet := petAggroFix(t, 30)
		n := f.npc(2001, "Brown Bear", 25, bearBody, 1065, 1000)
		set(f, n)
		f.w.mu.Lock()
		drawn := f.w.lookDrawsLocked(n, &aggroLook{p: f.p, pet: pet}, f.now)
		f.w.mu.Unlock()
		if drawn {
			t.Errorf("%s: drawn by the pet, though it takes no hate from it", name)
		}
	}
}

func hide(n *NPC) {
	n.Effects = append(n.Effects, &ActiveEffect{SpellID: 99, Name: "Invisibility", Invis: true})
}

// A hit on a pet shows it, as a hit on a player does: else a pet tanks one
// creature with every other blind to it.
func TestAHitShowsAnInvisiblePet(t *testing.T) {
	f, pet := petAggroFix(t, 30)
	pet.HP, pet.MaxHP = 5000, 5000
	bear := f.npc(2001, "Brown Bear", 25, bearBody, 1062, 1000)
	hide(pet)
	f.w.mu.Lock()
	f.w.npcMeleeOnPetLocked(bear, pet, 100, false, f.now)
	f.w.mu.Unlock()
	if pet.HP == 5000 {
		t.Fatal("the control: the bear did not hit the pet")
	}
	if pet.invisible() {
		t.Error("the pet was hit and stayed invisible")
	}
}

// So does a spell the pet casts: a pet that nukes from where it stands swings at
// nothing, and would fight on unseen.
func TestACastShowsAnInvisiblePet(t *testing.T) {
	r, _ := newPetTemplateRig(t)
	r.p.Class = 10
	pet, _ := r.summon(t, airElemental, 0)
	ps := r.w.pets[r.p.ServerID]
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	for i, a := range ps.petAbilities() {
		if !petAtFoe(a.Kind) {
			continue
		}
		hide(pet)
		if !r.w.petCastLocked(ps, i, r.enemy, r.at(20*time.Second)) {
			continue
		}
		if pet.invisible() {
			t.Error("the pet cast at a foe and stayed invisible")
		}
		return
	}
	t.Fatal("the air pet cast nothing")
}

// A charmed creature let go is seen: it keeps what was cast on it, and an
// invisible one would attack players who could not see it.
func TestAReleasedCharmIsSeen(t *testing.T) {
	f, pet := petAggroFix(t, 30)
	hide(pet)
	pet.Charm = &charmHold{}
	f.w.mu.Lock()
	f.w.releaseCharmLocked(f.w.pets[f.p.ServerID], nil, "", false)
	f.w.mu.Unlock()
	if pet.Owner != 0 {
		t.Fatal("the control: the charm did not end")
	}
	if pet.invisible() {
		t.Error("the creature let go is invisible to the players round it")
	}
}

// The pets' looks on the tick's workers draw whom they draw on one, over
// standings, colours, invisible pets and owners (-race).
func TestPetLooksAreTheSameOnWorkers(t *testing.T) {
	defer tickWorkersSet.Store(tickWorkersSet.Load())
	drawn := func(workers int32) (map[EntityID]bool, int) {
		tickWorkersSet.Store(workers)
		w := crowdWithPets(200, true)
		w.mu.Lock()
		w.aggroSystem(time.Unix(1_800_000_000, 0))
		w.mu.Unlock()
		out, byPets := map[EntityID]bool{}, 0
		for id, n := range w.NPCs {
			if n.Owner == 0 && n.CurrentEnemy != 0 {
				out[id] = true
				if w.NPCs[n.CurrentEnemy] != nil {
					byPets++
				}
			}
		}
		return out, byPets
	}
	one, pets := drawn(1)
	if pets == 0 {
		t.Fatal("the control: no pet drew anything")
	}
	many, _ := drawn(8)
	if len(one) != len(many) {
		t.Fatalf("%d drawn on one worker, %d on eight", len(one), len(many))
	}
	for id := range one {
		if !many[id] {
			t.Errorf("%d drawn on one worker alone", id)
		}
	}
}

// crowdWithPets is n players among 6,000 creatures, each with a pet beside it.
func crowdWithPets(n int, pets bool) *World {
	rnd := rand.New(rand.NewSource(7))
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	w.playerModels = map[uint32]bool{humanBody: true}
	w.SetGround(wavyGround{})
	w.SetNPCFactions([]database.NPCFactionRow{{Name: "guard", World: -1, Faction: "Test Wardens"}})
	w.pets = map[EntityID]*petState{}
	for i := range n {
		sess := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 1, byte(i)), Port: 7000 + i}, 1, 1, 1, 2, true)
		p := &Player{ServerID: EntityID(1 + i), CharServerID: uint32(1 + i), Name: "Walker", Level: 5 + rnd.Intn(55), HP: 1000, MaxHP: 1000,
			X: 700 + rnd.Float32()*900, Y: 5, Z: 700 + rnd.Float32()*900, Factions: map[string]int{"Test Wardens": -1000 + rnd.Intn(2000)}}
		if i%3 == 0 {
			invisible(p)
		}
		w.Players[p.ServerID] = p
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
		sess.SetECSEntity(p)
		sess.SetCharacterInWorld(true)
		sess.SetPlayerObjectID(0x1424A1D0)
		if pets {
			pet := &NPC{ServerID: EntityID(100000 + i), Name: "pet", Level: p.Level, ModelID: int64(bearBody), HP: 500, MaxHP: 500,
				X: p.X + 12, Y: 5, Z: p.Z, Owner: p.ServerID}
			if i%5 == 0 {
				hide(pet)
			}
			w.NPCs[pet.ServerID] = pet
			w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
			w.pets[p.ServerID] = &petState{owner: p, npc: pet, stance: petPassive}
		}
	}
	for i := range 6000 {
		x, z := 680+rnd.Float32()*940, 680+rnd.Float32()*940
		npc := &NPC{ServerID: EntityID(1000 + i), Name: []string{"brown bear", "orc", "guard"}[i%3], Level: 1 + rnd.Intn(60),
			ModelID: int64(bearBody), HP: 500, MaxHP: 500, X: x, Y: 5, Z: z, SpawnX: x, SpawnZ: z, Faction: FactionNeutral,
			AggroRadius: DefaultAggroRadius, LeashRadius: DefaultLeash}
		w.NPCs[npc.ServerID] = npc
		w.SpatialIndex.Insert(npc.ServerID, x, z)
	}
	w.TickCount = aggroScanTicks + aggroScanPhase
	return w
}

func benchLooks(b *testing.B, pets bool) {
	w := crowdWithPets(500, pets)
	now := time.Unix(1_800_000_000, 0)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.aggroSystem(now) // the drawn are in a fight: the looks of a standing crowd are left
	for b.Loop() {
		w.aggroSystem(now)
	}
}

func BenchmarkAggroLooks500(b *testing.B)     { benchLooks(b, false) }
func BenchmarkAggroLooks500Pets(b *testing.B) { benchLooks(b, true) }

// A pet whose owner has been away half an hour draws no one, whatever
// world.afk_minutes is; a walk or a new chat line has it drawn again, a line
// said again or an exempt account's owner changes nothing. The owner is still
// attacked as ever.
func TestAnAwayOwnersPetDrawsNone(t *testing.T) {
	for _, minutes := range []int{0, DefaultAFKMinutes, 60} {
		f, pet := petAggroFix(t, 30)
		if err := f.w.SetAFKRule(AFKRule{Minutes: minutes}); err != nil {
			t.Fatal(err)
		}
		bear := f.npc(2001, "Brown Bear", 25, bearBody, 1065, 1000)
		look := func(what string, want bool) {
			t.Helper()
			calm(bear)
			f.look()
			if got := bear.CurrentEnemy == pet.ServerID; got != want {
				t.Errorf("afk_minutes %d, %s: drawn by the pet %v, want %v", minutes, what, got, want)
			}
		}
		away := func(d time.Duration) { f.p.attend.since = f.now.Add(-d) }
		look("just come in", true)
		away(petAwayAfter - time.Second)
		look("a second short", true)
		away(petAwayAfter)
		look("half an hour away", false)

		f.w.ChatAttends(f.sess, "camping", f.now)
		look("a chat line", true)
		away(petAwayAfter)
		f.w.ChatAttends(f.sess, "camping", f.now)
		look("the same line again", false)

		f.w.mu.Lock()
		f.p.attend.at = [3]float32{f.p.X, f.p.Y, f.p.Z}
		before := f.p.attend.at
		f.p.X += attendMove - 1
		f.w.attendMovedLocked(f.p, before, f.now)
		f.w.mu.Unlock()
		look("a shuffle", false)
		f.w.mu.Lock()
		before = [3]float32{f.p.X, f.p.Y, f.p.Z}
		f.p.X += 2
		f.w.attendMovedLocked(f.p, before, f.now)
		f.w.mu.Unlock()
		look("a walk", true)

		away(petAwayAfter)
		near := f.npc(2002, "Brown Bear", 25, bearBody, f.p.X+5, 1000)
		look("away, a creature by the owner", false)
		if !f.attacks(near) {
			t.Error("the away owner was left alone")
		}
		f.p.AccountID = 9
		f.w.SetAFKExempt(map[int]bool{9: true})
		look("an exempt account's", true)
	}
}
