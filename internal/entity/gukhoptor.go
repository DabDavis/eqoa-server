package entity

import (
	"math"
	"slices"

	"github.com/eqoa/server/internal/database"
)

type hoptorPhase byte

const (
	hoptorGuards hoptorPhase = iota + 1
	hoptorDuel
	hoptorCalling
	hoptorAssassin
	hoptorFinal
)

type hoptorFight struct {
	phase    hoptorPhase
	guards   [2]EntityID
	assassin EntityID
}

const (
	hoptorGuardName   = "Froglok Shadow Knight"
	shadowKnightClass = 3
	virtueSword       = 0x88EC092D
	gukFroglokKnight  = 337378828 // the model of the Heroic Guk froglok templar
	hoptorShieldName  = "Lord Hoptor (Shielded)"
)

var hoptorShell = database.NPCTint{Name: "lord hoptor (shielded)", Color: 0xFFFFFFFF, Glow: 0x3060FFFF, AuraKind: database.AuraShell}
var hoptorSwordGlow = PieceAuras{AuraMainHand: {Kind: database.AuraEpic, Source: virtueSword}}

func (w *World) isHoptorLocked(n *NPC) bool {
	return !n.Dead && n.Owner == 0 && w.heroicHoptorLocked(n)
}

// The regular Guk lord has the same name and a different spawn row.
func (w *World) heroicHoptorLocked(n *NPC) bool {
	if n.CopyOf != hoptorRow || n.stepPlaced || n.World != 14 || !w.gukWardEnabled {
		return false
	}
	in := w.dungeons.insts[n.Instance]
	return in != nil && w.dungeons.defs[in.def].Key == gukTestKey
}

func (n *NPC) hoptorShielded() bool {
	return n.tfight != nil && n.tfight.hoptor != nil && n.gukProtected
}

func (n *NPC) hoptorGuard() bool {
	return n.add != nil && n.add.by != nil && n.add.by.CopyOf == hoptorRow && n.Name == hoptorGuardName
}

func (w *World) gukSayLocked(h *NPC, words string) {
	for _, p := range w.Players {
		if p.Instance == h.Instance && p.World == h.World {
			if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
				w.sendChatToSession(s, h.Name+": "+words)
			}
		}
	}
}

func (w *World) hoptorRaiseShieldLocked(h *NPC) {
	h.setGukProtection(true)
	h.stopMoving()
	h.chase.returning = false
	h.roam = roamState{}
	h.endRound()
	h.tfight.swings = nil
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc == h })
	w.mercForgetCallsLocked(h.ServerID)
}

func (w *World) openHoptorLocked(h *NPC) {
	f := &hoptorFight{phase: hoptorGuards}
	h.fight().hoptor = f
	w.gukSayLocked(h, "To me, my oathsworn! Keep the Black Vigil. Let no blade reach your lord!")
	w.hoptorRaiseShieldLocked(h)
	p := w.hoptorTargetLocked(h)
	level := max(1, h.Level-2)
	hp := max(1, h.MaxHP/5)
	for i, side := range [...]float64{-math.Pi / 2, math.Pi / 2} {
		x, y, z := h.X, h.Y, h.Z
		s, c := math.Sincos(float64(h.Facing) + side)
		for _, span := range [...]float32{3, 2, 1} {
			px, pz := h.X+span*float32(s), h.Z+span*float32(c)
			floor, ok := w.gukLandingFloorLocked(h.World, h.X, h.Y, h.Z, px, pz)
			if ok {
				x, y, z = px, floor, pz
				break
			}
		}
		g := &NPC{ServerID: w.allocFreeIDLocked(), Name: hoptorGuardName, Temporary: true, NoLoot: true,
			World: h.World, Instance: h.Instance, ModelID: gukFroglokKnight, Size: h.Size, Race: h.Race,
			Level: level, Class: shadowKnightClass, HP: hp, MaxHP: hp, PrimaryWeapon: virtueSword,
			X: x, Y: y, Z: z, SpawnX: x, SpawnY: y, SpawnZ: z, Facing: h.Facing, SpawnFacing: h.Facing,
			tmpl: h.tmpl, add: &addTie{by: h, fight: h.tfight, pct: 150, level: level, class: shadowKnightClass}}
		w.putNPCLocked(g)
		w.SpatialIndex.Insert(g.ServerID, x, z)
		f.guards[i] = g.ServerID
		h.tfight.adds = append(h.tfight.adds, g.ServerID)
		w.adds = append(w.adds, g)
		w.joinAddLocked(g, h)
		w.mercCallLocked(p, g)
	}
}

func (w *World) gukLandingFloorLocked(world uint8, fromX, y, fromZ, x, z float32) (float32, bool) {
	if w.ground == nil {
		return y, true
	}
	floor, _, roofed, ok := w.standLocked(world, x, y, z)
	return floor, ok && !roofed && absf(floor-y) <= 1.5 && !w.inPlacedLocked(world, x, floor, z) && w.inSightLocked(world, fromX, y, fromZ, x, floor, z)
}

func (w *World) hoptorTakesLocked(h *NPC, damage int) int {
	if !w.isHoptorLocked(h) {
		return damage
	}
	// The opening hit establishes hate before the guards take the field.
	if h.tfight == nil || h.tfight.hoptor == nil {
		return 0
	}
	f := h.tfight.hoptor
	half := max(1, h.MaxHP/2)
	if f.phase != hoptorDuel || h.HP-damage > half {
		return damage
	}
	if a := w.livingGukBossLocked(h, gukAssassinRow); a != nil {
		f.phase, f.assassin = hoptorCalling, a.ServerID
		return min(damage, max(0, h.HP-half))
	}
	f.phase = hoptorFinal
	w.gukSayLocked(h, "Assassin! ... So you found my blade before I could draw it. Then face mine!")
	return damage
}

func (w *World) hoptorDeathLocked(n *NPC) {
	if n.hoptorGuard() {
		h := n.add.by
		if h.Dead || h.tfight != n.add.fight || !h.hoptorShielded() {
			return
		}
		f := h.tfight.hoptor
		if f.phase != hoptorGuards {
			return
		}
		for _, id := range f.guards {
			if g := w.NPCs[id]; g != nil && !g.Dead {
				return
			}
		}
		f.phase = hoptorDuel
		w.hoptorResumeLocked(h, n, "You kept your oath, my brothers. Rest now. I will answer their steel.")
		return
	}
	if n.CopyOf != gukAssassinRow && n.CopyOf != hoptorRow {
		return
	}
	in := w.dungeons.insts[n.Instance]
	if in == nil {
		return
	}
	if n.tfight != nil && n.tfight.hoptor != nil {
		w.gukSayLocked(n, "My watch... is ended.")
		n.setGukProtection(false)
		return
	}
	for _, id := range in.npcs {
		h := w.NPCs[id]
		if h == nil || h.Dead || !h.hoptorShielded() {
			continue
		}
		f := h.tfight.hoptor
		if f.phase == hoptorAssassin && f.assassin == n.ServerID {
			f.phase = hoptorFinal
			w.hoptorResumeLocked(h, n, "Even my shadow falls. Look me in the eye, then!")
			return
		}
	}
}

func (w *World) hoptorResumeLocked(h, defeated *NPC, words string) {
	h.setGukProtection(false)
	h.endRound()
	w.gukSayLocked(h, words)
	p := w.hoptorTargetLocked(h)
	if p == nil {
		p = w.hoptorTargetLocked(defeated)
	}
	if p != nil {
		if h.tfight.hoptor.phase == hoptorFinal || h.CurrentEnemy == 0 {
			w.hoptorEngagePlayerLocked(h, p)
		}
		w.mercCallLocked(p, h)
	}
}

func (w *World) hoptorWaitLocked(h *NPC) bool {
	if h.Dead {
		return false
	}
	p := w.hoptorTargetLocked(h)
	if p == nil && h.hoptorShielded() {
		f := h.tfight.hoptor
		for _, id := range [...]EntityID{f.guards[0], f.guards[1], f.assassin} {
			if n := w.NPCs[id]; n != nil && !n.Dead {
				if p = w.hoptorTargetLocked(n); p != nil {
					w.addSingleThreatLocked(h, p.ServerID, 1)
					break
				}
			}
		}
	}
	if p == nil || distXZ(p.X, p.Z, h.X, h.Z) > w.leashLocked(h) {
		w.giveUpLocked(h)
		return true
	}
	if !h.hoptorShielded() {
		return false
	}
	h.stopMoving()
	return true
}

func (w *World) resetHoptorLocked(h *NPC) {
	f := h.tfight.hoptor
	w.gukSayLocked(h, "Still these halls belong to Guk. Take your posts.")
	if a := w.NPCs[f.assassin]; f.phase == hoptorAssassin && a != nil && !a.Dead {
		w.giveUpLocked(a)
	}
	h.endTemplateFight()
	h.HP = h.MaxHP
}
