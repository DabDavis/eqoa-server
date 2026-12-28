package entity

import (
	"testing"
	"time"
)

// other puts a second player in the world at (x, z), of no session.
func (f *aggroFix) other(id EntityID, name string, x, z float32) *Player {
	p := &Player{ServerID: id, CharServerID: uint32(id), Name: name, Level: 45, HP: 900, MaxHP: 900, X: x, Y: 10, Z: z}
	f.w.Players[id] = p
	f.w.SpatialIndex.Insert(id, x, z)
	return p
}

// A high player's heal over time ticks on a low one long after the healer has gone: each tick was the
// healer's hate, however far off, so the creature turned to one it could not find, gave the fight up and
// was whole again (Live petition 7825). A healer who is not by the creature draws none; one who is, does,
// and may take it.
func TestAFarHealersTicksLeaveTheCreatureAlone(t *testing.T) {
	const healer EntityID = 1700
	for _, c := range []struct {
		name  string
		place func(f *aggroFix) // puts the healer somewhere, or nowhere
		drawn bool
	}{
		{"by the fight", func(f *aggroFix) { f.other(healer, "Healer", 1040, 1000) }, true},
		{"at the far end of a creature's chase", func(f *aggroFix) { f.other(healer, "Healer", 1000+npcGiveUp-10, 1000) }, true},
		{"far across the world", func(f *aggroFix) { f.other(healer, "Healer", 9000, 1000) }, false},
		{"in another world", func(f *aggroFix) { f.other(healer, "Healer", 1040, 1000).World = 2 }, false},
		{"logged out", func(f *aggroFix) {}, false},
		{"a far one's pet", func(f *aggroFix) { f.npc(healer, "Hydromancer", 50, humanBody, 9000, 1000).Owner = 1701 }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAggroFix(t, 10)
			n := f.npc(100, "skeleton", 10, gnollBody, 1003, 1000)
			c.place(f)
			f.fightAt(n, 100) // of its 500
			f.ticks(time.Second)
			effects := []*ActiveEffect{{Caster: healer, Mods: StatMods{HoT: 60}}}
			for i := 0; i < 5; i++ {
				f.w.mu.Lock()
				f.w.statHoTHateLocked(f.p.ServerID, effects)
				f.w.mu.Unlock()
				f.p.HP = f.p.MaxHP
				f.ticks(time.Second)
			}
			if got := n.Threats[healer]; (got > 0) != c.drawn {
				t.Errorf("the healer's hate is %d, want some: %v", got, c.drawn)
			}
			if want := map[bool]EntityID{true: healer, false: f.p.ServerID}[c.drawn]; n.CurrentEnemy != want {
				t.Errorf("it fights %d, want %d", n.CurrentEnemy, want)
			}
			if n.HP != 100 {
				t.Errorf("its hit points went from 100 to %d", n.HP)
			}
		})
	}
}

// The same for a pet that is gone with its master: the creature turns from it to the one still there.
func TestACreatureWhosePetEnemyIsGoneTurnsToTheNext(t *testing.T) {
	const pet EntityID = 1700
	for _, others := range []bool{true, false} {
		f := newAggroFix(t, 10)
		n := f.npc(100, "skeleton", 10, gnollBody, 1003, 1000)
		foe := f.npc(pet, "Fire Elemental", 45, gnollBody, 1006, 1000)
		foe.Owner = f.other(1701, "Mage", 1010, 1000).ServerID
		f.w.mu.Lock()
		n.HP = 100
		f.w.addThreatLocked(n, pet, 5000)
		if others {
			f.w.addThreatLocked(n, f.p.ServerID, 10)
		}
		f.w.wakeNPCLocked(n)
		f.w.mu.Unlock()
		f.ticks(time.Second)
		if n.CurrentEnemy != pet {
			t.Fatalf("it fights %d, want the pet", n.CurrentEnemy)
		}
		foe.X, f.w.Players[1701].X = 9000, 9000
		f.now = f.now.Add(100 * time.Millisecond)
		f.w.mu.Lock()
		f.w.aiSystem(f.now)
		f.w.mu.Unlock()
		if want := map[bool]EntityID{true: f.p.ServerID}[others]; n.CurrentEnemy != want {
			t.Errorf("others there %v: it fights %d, want %d", others, n.CurrentEnemy, want)
		}
		if others && n.HP != 100 {
			t.Errorf("its hit points went from 100 to %d", n.HP)
		}
	}
}

// A creature whose enemy is gone turns to the next of the fight still by it, its wounds kept, where it
// gave the whole fight up; with nobody else there it goes home as ever, and so it does past its leash.
func TestACreatureWhoseEnemyIsGoneTurnsToTheNext(t *testing.T) {
	const gone EntityID = 1700
	for _, c := range []struct {
		name  string
		leave func(f *aggroFix, p *Player)
		alone bool // nobody else fights it
		near  bool // the enemy did not leave
		far   bool // the creature stands past its leash
		keeps bool // the fight goes on, with the one left
	}{
		{name: "gated off", leave: func(f *aggroFix, p *Player) { p.X = 9000 }, keeps: true},
		{name: "in another world", leave: func(f *aggroFix, p *Player) { p.World = 2 }, keeps: true},
		{name: "gated off, nobody else", leave: func(f *aggroFix, p *Player) { p.X = 9000 }, alone: true},
		{name: "still there, past its leash", leave: func(f *aggroFix, p *Player) {}, near: true, far: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAggroFix(t, 10)
			n := f.npc(100, "skeleton", 10, gnollBody, 1003, 1000)
			p := f.other(gone, "Mage", 1006, 1000)
			f.w.mu.Lock()
			n.HP = 100
			f.w.addThreatLocked(n, gone, 5000)
			if !c.alone {
				f.w.addThreatLocked(n, f.p.ServerID, 10)
			}
			f.w.wakeNPCLocked(n)
			f.w.mu.Unlock()
			f.ticks(time.Second)
			if n.CurrentEnemy != gone {
				t.Fatalf("it fights %d, want the mage", n.CurrentEnemy)
			}
			c.leave(f, p)
			if c.far {
				n.chase.fromX -= DefaultLeash + 10
			}
			f.now = f.now.Add(100 * time.Millisecond)
			f.w.mu.Lock()
			f.w.aiSystem(f.now)
			f.w.mu.Unlock()
			if c.keeps {
				if n.CurrentEnemy != f.p.ServerID || n.HP != 100 {
					t.Errorf("it fights %d with %d hit points, want the one left and its 100", n.CurrentEnemy, n.HP)
				}
				if _, on := n.Threats[gone]; on {
					t.Error("the one gone is still on its list")
				}
				return
			}
			if n.CurrentEnemy != 0 || len(n.Threats) != 0 {
				t.Errorf("it still fights %d (%d on its list)", n.CurrentEnemy, len(n.Threats))
			}
		})
	}
}
