package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

const zaoranTestObject = uint32(0x13653A0)
const zaoranTestFaction = "Citizens of Freeport"

func zaoranFight(t *testing.T, levels ...int) (*killWorld, *NPC) {
	t.Helper()
	k := newKillWorld(t, levels...)
	n := &NPC{ServerID: 5230, Name: "Plateau guard", World: zaoranWorld, X: 4802, Z: 7000,
		SpawnX: 4802, SpawnZ: 7000, Level: 50, HP: 5000, MaxHP: 5000}
	k.w.NPCs[n.ServerID] = n
	k.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	k.w.SetCorpseOpenAfter(6 * time.Minute)
	k.w.SetFactionHits([]database.FactionHitRow{{NPCName: n.Name, Faction: zaoranTestFaction, Delta: 12}})
	for i, p := range k.players {
		p.CharServerID, p.World = uint32(p.ServerID), n.World
		p.X, p.Z = n.X-1, n.Z
		p.Power, p.MaxPower = 2000, 2000
		k.w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
		v := GetOrCreateVisibility(k.sess[i])
		v.ChannelEntity[0], v.ChannelObjectID[0] = n.ServerID, zaoranTestObject
	}
	return k, n
}

func TestZaoranGroupRewardsAfterOneDirectAction(t *testing.T) {
	for _, tc := range []struct {
		name       string
		merc       bool
		acts       bool
		rival      bool
		outside    bool
		wantCredit bool
	}{
		{name: "pet alone"},
		{name: "mercenary alone", merc: true},
		{name: "group taunt then pet", acts: true, wantCredit: true},
		{name: "group taunt then mercenary", acts: true, merc: true, wantCredit: true},
		{name: "only a rival group acted", acts: true, rival: true},
		{name: "spawn outside Plateau", outside: true, wantCredit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k, n := zaoranFight(t, 50, 50, 50)
			w, owner := k.w, k.players[0]
			group := w.groups[owner.GroupID]
			group.Members = group.Members[:2]
			k.players[2].GroupID = 0
			now := time.Now()
			var kills []KillCredit
			w.OnKill(func(c KillCredit) { kills = append(kills, c) })
			if tc.outside {
				n.SpawnX = 6001 // it was pulled into the Plateau
			}
			if tc.acts {
				actor := 1
				if tc.rival {
					actor = 2
				}
				if !w.StartCast(k.sess[actor], goad(), zaoranTestObject, now) {
					t.Fatal("the taunt did not start")
				}
				w.castSystem(now.Add(time.Second))
				if !n.zaoranGroups[w.killGroupKeyLocked(k.players[actor])] || n.HP != n.MaxHP {
					t.Fatal("the taunt did not register as a direct action without damage")
				}
			}
			standings := make([]int, len(k.players))
			for i, p := range k.players {
				standings[i] = w.ownStandingLocked(p, zaoranTestFaction)
			}
			companion := &NPC{ServerID: 5320, Name: "Companion", Owner: owner.ServerID,
				Level: owner.Level, World: owner.World, X: owner.X, Z: owner.Z}
			n.HP = 1
			if tc.merc {
				w.mercDamageLocked(&mercState{owner: owner, npc: companion}, n, 100, numberMelee, now)
			} else {
				w.petDamageLocked(&petState{owner: owner, npc: companion}, n, 100, now, numberMelee)
			}
			if !n.Dead || n.CorpseOfNothing() == tc.wantCredit {
				t.Fatalf("death: dead %v, lootable %v, want lootable %v", n.Dead, !n.CorpseOfNothing(), tc.wantCredit)
			}
			for i, p := range k.players {
				delta := w.ownStandingLocked(p, zaoranTestFaction) - standings[i]
				wantRewards := tc.wantCredit && i < 2
				wantFaction := 0
				if wantRewards {
					wantFaction = 12
				}
				if gotXP := earned(p, 0); (gotXP > 0) != wantRewards || delta != wantFaction {
					t.Errorf("member %d: XP %d, faction %+d, want rewards %v", i, gotXP, delta, wantRewards)
				}
			}
			if !tc.wantCredit {
				if len(kills) != 0 {
					t.Fatalf("unrewarded kill published %d quest and loot credits", len(kills))
				}
				return
			}
			if len(kills) != 1 || len(kills[0].Players) != 2 || kills[0].Group != group.ID {
				t.Fatalf("kill credit %+v, want the two players in group %d", kills, group.ID)
			}
			if kills[0].OpenAt.IsZero() == tc.outside {
				t.Errorf("public loot time %v for spawn outside Plateau %v", kills[0].OpenAt, tc.outside)
			}
		})
	}
}

func TestZaoranMeleeNeedsAFreshInRangeSwingAfterReset(t *testing.T) {
	k, n := zaoranFight(t, 50)
	w, p, sess := k.w, k.players[0], k.sess[0]
	now := time.Now()
	p.X -= 10
	if !w.EngageAttack(sess, zaoranTestObject, swing6s, now) {
		t.Fatal("auto-attack did not start")
	}
	p.AutoAttack = true
	w.attackSystem(now.Add(500 * time.Millisecond))
	if len(n.zaoranGroups) != 0 {
		t.Fatal("swing out of reach earned participation")
	}
	p.X = n.X - 1
	w.attackSystem(now.Add(time.Second))
	group := w.killGroupKeyLocked(p)
	if !n.zaoranGroups[group] {
		t.Fatal("in-range auto-attack did not earn participation")
	}
	w.giveUpLocked(n)
	w.playerHitLocked(sess, p, n, zaoranTestObject) // a round from the original press
	if len(n.zaoranGroups) != 0 {
		t.Fatal("pre-reset auto-attack carried into the new fight")
	}
	if !w.EngageAttack(sess, zaoranTestObject, swing6s, n.zaoranResetAt.Add(time.Millisecond)) {
		t.Fatal("fresh auto-attack did not start")
	}
	w.playerHitLocked(sess, p, n, zaoranTestObject)
	if !n.zaoranGroups[group] {
		t.Fatal("a fresh melee action did not earn participation")
	}
}

func TestZaoranSupportRequiresAnEffectivePlayerCastInTheFight(t *testing.T) {
	k, n := zaoranFight(t, 50, 50)
	w, tank, healer := k.w, k.players[0], k.players[1]
	sess, now := k.sess[1], time.Now()
	heal := spellOf(111, 1, "Heal", "Target, Increase HP by 90")
	cast := &castState{spell: heal, caster: healer.ServerID, playerAction: true}
	tank.HP = 10
	w.landOnPlayerLocked(cast, healer, sess, tank, now)
	if tank.HP <= 10 || len(n.zaoranGroups) != 0 {
		t.Fatalf("out-of-combat heal: HP %d, participation %v", tank.HP, n.zaoranGroups)
	}
	w.updateAggro(n, tank.ServerID, 1)
	tank.HP = tank.MaxHPNow()
	w.landOnPlayerLocked(cast, healer, sess, tank, now)
	if len(n.zaoranGroups) != 0 {
		t.Fatal("a heal at full health earned participation")
	}
	tank.HP = 10
	automatic := *cast
	automatic.playerAction = false
	w.landOnPlayerLocked(&automatic, healer, sess, tank, now)
	if len(n.zaoranGroups) != 0 {
		t.Fatal("an automatic heal earned participation")
	}
	tank.HP = 10
	w.landOnPlayerLocked(cast, healer, sess, tank, now)
	if !n.zaoranGroups[w.killGroupKeyLocked(healer)] {
		t.Fatal("effective player heal in combat did not earn group participation")
	}
}

func TestZaoranUnclaimedCorpseStaysEmptyThroughKeepAndRespawns(t *testing.T) {
	k, n := zaoranFight(t, 50)
	n.HP = 0
	k.w.killNPC(n)
	k.w.awardNPCKillLocked(k.sess[0], k.players[0], n)
	kept, ok := k.w.keptStateLocked(n, n.DeathTime, false)
	if !ok || !kept.ZaoranUnclaimed {
		t.Fatal("keep did not record that the Plateau corpse has no rewards")
	}
	restored, m := zaoranFight(t, 50)
	restored.w.RestoreNPCs([]KeptNPC{kept})
	if !m.Dead || !m.CorpseOfNothing() {
		t.Fatal("the restored corpse can be looted")
	}
	restored.w.respawnNPCLocked(m)
	if m.Dead || m.CorpseOfNothing() || len(m.zaoranGroups) != 0 {
		t.Fatal("the fresh NPC inherited the previous death")
	}
}
