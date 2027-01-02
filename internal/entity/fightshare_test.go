package entity

import (
	"testing"
	"time"
)

// Who a kill says took part in the fight (fightshare.go), by the paths the game takes. Ann fights the
// creature in every case but where said; Bob does what the case says, and is grouped with her where said.
func TestWhoTookPartInAFight(t *testing.T) {
	heal := spellOf(111, 1, "Heal", "Target, Increase HP by 90")
	hot := spellOf(112, 1, "Regrowth", "Target, Increase HP by 10 every 6 seconds for 1 minute")
	buff := spellOf(113, 1, "Might", "Target, Increase STR by 20 for 30 minutes")
	slow := spellOf(114, 1, "Weaken", "Target, Decrease STR by 20 for 1 minute")
	type rig struct {
		*raidRig
		n             *NPC
		ann, bob, cal *Player
		now           time.Time
	}
	help := func(r *rig, s CastSpell, from, to int) {
		r.p[to].HP = 100
		r.w.landOnPlayerLocked(&castState{spell: s, caster: r.p[from].ServerID, playerAction: true}, r.p[from], r.sess[from], r.p[to], r.now)
	}
	harm := func(r *rig, s CastSpell, from int) {
		r.w.landOnNPCLocked(&castState{spell: s, caster: r.p[from].ServerID, playerAction: true}, r.p[from], r.sess[from], r.n, r.now)
	}
	hit := func(r *rig, i, n int) { r.w.spellHitLocked(r.p[i], r.sess[i], r.n, n, numberSpell) }
	pet := func(r *rig, owner *Player) *NPC {
		p := &NPC{ServerID: 9900, Name: "a pet", Level: 50, HP: 900, MaxHP: 900, X: 1000, Y: 10, Z: 1000, Owner: owner.ServerID, Temporary: true}
		r.w.putNPCLocked(p)
		return p
	}
	for _, c := range []struct {
		name    string
		grouped bool
		before  func(*rig) // before Ann's first hit
		do      func(*rig)
		took    int
		buffers int
	}{
		{name: "alone", took: 1},
		{name: "grouped, the other idle", grouped: true, took: 1},
		{name: "one runs by and is chased", do: func(r *rig) { r.w.drawLocked(r.n, r.bob, true) }, took: 1},
		{name: "one runs by healing himself", do: func(r *rig) { r.w.drawLocked(r.n, r.bob, true); help(r, heal, 1, 1); help(r, hot, 1, 1) }, took: 1},
		{name: "one runs by, and a stranger heals him", do: func(r *rig) { r.w.drawLocked(r.n, r.bob, true); help(r, heal, 2, 1) }, took: 1},
		{name: "one runs by with a shield on", do: func(r *rig) {
			r.w.drawLocked(r.n, r.bob, true)
			r.w.spellHitLocked(r.bob, r.sess[1], r.n, 20, numberShield)
		}, took: 1},
		{name: "one holds it with a shield alone", do: func(r *rig) { r.w.spellHitLocked(r.bob, r.sess[1], r.n, 600, numberShield) }, took: 2},
		{name: "both hit it", do: func(r *rig) { hit(r, 1, 1) }, took: 2},
		{name: "a debuff", do: func(r *rig) { harm(r, slow, 1) }, took: 2},
		{name: "a taunt", do: func(r *rig) { r.w.tauntHateLocked(r.n, r.bob.ServerID, 50, 100, 50) }, took: 2},
		{name: "his pet fights, he does nothing", do: func(r *rig) {
			r.w.tallyPetDamageLocked(r.n, r.bob, 5)
			r.w.updateAggro(r.n, pet(r, r.bob).ServerID, 5)
		}, took: 2},
		{name: "his pet only taunts", do: func(r *rig) { r.w.petTopHateLocked(pet(r, r.bob), r.n) }, took: 2},
		{name: "his pet is chased", do: func(r *rig) { r.w.petDrawLocked(r.n, pet(r, r.bob), r.bob) }, took: 1},
		{name: "her own pet too", do: func(r *rig) { r.w.updateAggro(r.n, pet(r, r.ann).ServerID, 5) }, took: 1},
		{name: "a heal in the fight", do: func(r *rig) { help(r, heal, 1, 0) }, took: 2},
		{name: "a healer's healer", do: func(r *rig) { help(r, heal, 1, 0); help(r, heal, 2, 1) }, took: 3},
		{name: "a buff in the fight", do: func(r *rig) { help(r, buff, 1, 0) }, took: 2},
		{name: "power in the fight", do: func(r *rig) {
			r.ann.Power, r.ann.MaxPower = 10, 500
			help(r, spellOf(115, 1, "Boon", "Target, Increase Power by 50"), 1, 0)
		}, took: 2},
		{name: "a buff on her pet in the fight", do: func(r *rig) {
			p := pet(r, r.ann)
			r.w.updateAggro(r.n, p.ServerID, 5)
			r.w.landOnPetLocked(&castState{spell: buff, caster: r.bob.ServerID, playerAction: true}, r.bob, r.sess[1], p, r.now)
		}, took: 2},
		{name: "a heal over time on her pet, from before it", do: func(r *rig) {
			p := pet(r, r.ann)
			r.w.updateAggro(r.n, p.ServerID, 5)
			r.w.pets = map[EntityID]*petState{r.ann.ServerID: {npc: p, owner: r.ann}}
			p.Effects = []*ActiveEffect{{SpellID: 9200, Caster: r.bob.ServerID, HPTick: 20, Until: r.now.Add(time.Hour), NextTick: r.now}}
			r.w.petEffectsLocked(&petState{npc: p, owner: r.ann}, r.now)
		}, took: 2},
		{name: "a healing stat on her pet, from before it", do: func(r *rig) {
			p := pet(r, r.ann)
			r.w.pets = map[EntityID]*petState{r.ann.ServerID: {npc: p, owner: r.ann}}
			r.w.updateAggro(r.n, p.ServerID, 5)
			r.w.statHoTHateLocked(p.ServerID, []*ActiveEffect{{SpellID: 716, Caster: r.bob.ServerID, Until: r.now.Add(time.Hour), Mods: StatMods{HoT: 20}}})
		}, took: 2},
		{name: "a buff from before it, still near", before: func(r *rig) { help(r, buff, 1, 0) }, took: 1, buffers: 1},
		{name: "a buff from before it, gone", before: func(r *rig) { help(r, buff, 1, 0); r.bob.X += 500 }, took: 1},
		{name: "a fight given up", before: func(r *rig) { hit(r, 1, 50); r.w.giveUpLocked(r.n) }, took: 1},
		{name: "one who logged out and in", do: func(r *rig) {
			delete(r.w.Players, r.ann.ServerID)
			r.ann.ServerID += 5000
			r.w.Players[r.ann.ServerID] = r.ann
		}, took: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := &rig{raidRig: newRaidRig(t, 3, 50), now: time.Now()}
			r.ann, r.bob, r.cal = r.p[0], r.p[1], r.p[2]
			if c.grouped {
				r.join(0, 1)
			}
			var k KillCredit
			r.w.OnKill(func(c KillCredit) { k = c })
			r.n = &NPC{ServerID: 9800, Name: "a crab", Level: 50, HP: 5000, MaxHP: 5000, X: 1002, Y: 10, Z: 1000, Size: 1}
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			r.w.putNPCLocked(r.n)
			r.w.SpatialIndex.Insert(r.n.ServerID, r.n.X, r.n.Z)
			if c.before != nil {
				c.before(r)
			}
			hit(r, 0, 1000)
			if c.do != nil {
				c.do(r)
			}
			hit(r, 0, 100000)
			if !r.n.Dead {
				r.w.killNPC(r.n)
			}
			if k.NPCID == 0 {
				r.w.creditKillLocked(r.sess[0], r.ann, r.n)
			}
			if k.Took != c.took || k.Buffers != c.buffers {
				t.Errorf("took part %d, buffers %d; want %d and %d", k.Took, k.Buffers, c.took, c.buffers)
			}
		})
	}
}

// A restart in the middle of a fight keeps who was in it.
func TestWhoTookPartComesThroughARestart(t *testing.T) {
	mk := func() (*World, *NPC) {
		w := NewWorld()
		w.SetPlayerModels(map[uint32]bool{humanModel: true})
		addNPC(w, 7000, "a crab", 4500, 6500, creatureModel, 0)
		return w, w.NPCs[7000]
	}
	w, n := mk()
	n.HP = n.MaxHP / 2
	n.fought = map[uint32]bool{11: true}
	n.helped = map[uint32]map[uint32]bool{12: {11: true}, 13: {14: true}}
	w2, n2 := mk()
	w2.RestoreNPCs(w.KeepNPCs())
	if got := w2.foughtLocked(n2); len(got) != 2 || got[0] != 11 || got[1] != 12 {
		t.Errorf("after a restart %v took part, want 11 and 12", got)
	}
}
