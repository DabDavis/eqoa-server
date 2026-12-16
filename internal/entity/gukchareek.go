package entity

import (
	"math/rand/v2"
	"time"
)

const (
	chareekRow EntityID = 165992
	gukAgraRow EntityID = 165995
)

// Four clear patches of floor inside the heroic spawn's room. Each has
// space for a bodyguard 1.5 units to either side along the X axis.
var chareekLandings = [...]PathPoint{
	{X: 24951, Y: 29, Z: 29261},
	{X: 24960, Y: 29, Z: 29261},
	{X: 24952, Y: 29, Z: 29268},
	{X: 24958, Y: 29, Z: 29266},
}

type chareekFight struct {
	announced, pending bool
	calledAgra         bool
	waves              int
	used               [len(chareekLandings)]bool
}

func (w *World) isChareekLocked(n *NPC) bool {
	if !w.gukWardEnabled || n.CopyOf != chareekRow || n.World != 14 || n.stepPlaced || n.Owner != 0 || n.Dead {
		return false
	}
	in := w.dungeons.insts[n.Instance]
	return in != nil && w.dungeons.defs[in.def].Key == gukTestKey
}

func (n *NPC) chareekFight() *chareekFight {
	f := n.fight()
	if f.chareek == nil {
		f.chareek = &chareekFight{}
	}
	return f.chareek
}

// An opening hit can land before the attacker is on the hate list. Hold at
// this threshold until the pair can inherit a target, including on a DoT tick.
func (w *World) chareekTakesLocked(n *NPC, damage int) int {
	f := n.chareekFight()
	if f.pending {
		return 0
	}
	if f.waves < 4 {
		gate := max(1, n.MaxHP*(4-f.waves)/5)
		if n.HP-damage <= gate {
			f.pending = true
			return max(0, n.HP-gate)
		}
	} else if gate := max(1, n.MaxHP/10); !f.calledAgra && n.CurrentEnemy != 0 && n.HP-damage <= gate {
		f.calledAgra = true
		if a := w.livingGukBossLocked(n, gukAgraRow); a != nil {
			w.callAgraLocked(n, a)
			return max(0, n.HP-gate)
		}
	}
	return damage
}

func (w *World) stepChareekLocked(n *NPC) {
	f := n.chareekFight()
	if !f.announced {
		w.gukSayLocked(n, "Now you see me. Now you don't. Tell me, which way is your shield facing?")
		f.announced = true
	}
	if !f.pending {
		return
	}
	f.pending = false
	w.gukSayLocked(n, "Marshlight Feint! Guards, take the opening!")
	f.waves++
	// Prefer a fresh spot, but if the party kited him onto the last one,
	// reuse a distant spot so every maneuver actually moves him.
	order := rand.Perm(len(chareekLandings))
	destination := order[0]
	for _, i := range order {
		p := chareekLandings[i]
		if distXZ(n.X, n.Z, p.X, p.Z) < 4 {
			continue
		}
		destination = i
		if !f.used[i] {
			break
		}
	}
	f.used[destination] = true
	p := chareekLandings[destination]
	w.SpatialIndex.Update(n.ServerID, n.X, n.Z, p.X, p.Z)
	n.X, n.Y, n.Z = p.X, p.Y, p.Z
	if x, _, z, _, ok := w.fightSpotLocked(n.CurrentEnemy); ok {
		n.Facing = headingTo(x-p.X, z-p.Z)
	}
	n.stopMoving()
	n.endRound()
	n.tfight.swings = nil
	n.roam = roamState{}
	n.chase = chaseState{on: true, fromX: n.SpawnX, fromY: n.SpawnY, fromZ: n.SpawnZ}
	for _, dx := range [...]float32{-1.5, 1.5} {
		w.spawnChareekGuardLocked(n, p.X+dx)
	}
}

func (w *World) spawnChareekGuardLocked(n *NPC, x float32) {
	level, hp := max(1, n.Level-2), max(1, n.MaxHP*6/100)
	g := &NPC{ServerID: w.allocFreeIDLocked(), Name: "froglok bodyguard", Temporary: true, NoLoot: true,
		World: n.World, Instance: n.Instance, ModelID: gukFroglokKnight, Race: n.Race, Size: n.Size,
		Level: level, Class: n.Class, HP: hp, MaxHP: hp, Facing: n.Facing, SpawnFacing: n.Facing,
		X: x, Y: n.Y, Z: n.Z, SpawnX: x, SpawnY: n.Y, SpawnZ: n.Z,
		tmpl: n.tmpl, add: &addTie{by: n, fight: n.tfight, pct: 30, level: level, class: n.Class}}
	w.putNPCLocked(g)
	w.SpatialIndex.Insert(g.ServerID, g.X, g.Z)
	w.joinAddLocked(g, n)
	n.tfight.adds = append(n.tfight.adds, g.ServerID)
	w.adds = append(w.adds, g)
}

func (w *World) callAgraLocked(n, agra *NPC) {
	x, y, z := n.X, n.Y, n.Z
	for _, offset := range [...][2]float32{{0, 2.5}, {0, -2.5}, {2.5, 0}, {-2.5, 0}} {
		px, pz := n.X+offset[0], n.Z+offset[1]
		if floor, ok := w.gukLandingFloorLocked(n.World, n.X, n.Y, n.Z, px, pz); ok {
			x, y, z = px, floor, pz
			break
		}
	}
	w.gukSayLocked(n, "Agra, to my side! Close the pincer!")
	w.recallGukBossLocked(agra, x, y, z, n.Facing, "Agra breaks free at Chareek's call.")
	w.joinAddLocked(agra, n)
	w.gukAgraCalledLocked(agra, time.Now())
}
