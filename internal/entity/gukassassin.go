package entity

import (
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/eqoa/server/internal/worlds"
)

const assassinShadowHP = 10_000

const (
	assassinSnare = -1662160 - iota
	assassinBlind
	assassinNumb
	assassinVenom
)

type assassinPuff struct {
	cast, expires time.Time
}

type assassinFight struct {
	boss               *NPC
	waves              int
	reveal, nextPoison time.Time
	poisons            [4]int
	poisonIndex        int
	shadows            []*NPC
	smoke              map[*NPC]assassinPuff
}

func (w *World) assassinFightLocked(n *NPC, now time.Time) *assassinFight {
	if !w.gukWardEnabled || n.CopyOf != gukAssassinRow || n.stepPlaced || n.shadowOf != nil || n.World != 14 || n.Dead || n.Owner != 0 {
		return nil
	}
	in := w.dungeons.insts[n.Instance]
	if in == nil || w.dungeons.defs[in.def].Key != gukTestKey {
		return nil
	}
	if in.assassin == nil {
		if !slices.Contains(in.npcs, n.ServerID) {
			return nil
		}
		f := &assassinFight{boss: n, nextPoison: now.Add(8 * time.Second), poisons: [4]int{assassinSnare, assassinBlind, assassinNumb, assassinVenom}, smoke: make(map[*NPC]assassinPuff)}
		rand.Shuffle(4, func(i, j int) { f.poisons[i], f.poisons[j] = f.poisons[j], f.poisons[i] })
		in.assassin = f
	}
	if in.assassin.boss != n {
		return nil
	}
	return in.assassin
}

func (w *World) assassinTakesLocked(f *assassinFight, damage int, now time.Time) int {
	n := f.boss
	if !f.reveal.IsZero() {
		return 0
	}
	if f.waves >= 5 {
		return damage
	}
	gate := max(1, n.MaxHP*(100-17*(f.waves+1))/100)
	if n.HP-damage > gate {
		return damage
	}
	f.waves++
	f.reveal = now.Add(NPCRefreshHold)
	w.clearShadowsLocked(f)
	w.gukSayLocked(n, "Fourfold Shadow. Which blade is mine?")
	w.assassinSmokeLocked(f, n, now)
	w.breakAssassinLockLocked(n)
	n.HiddenUntil = f.reveal.Add(time.Second)
	n.stopMoving()
	n.endRound()
	n.roam = roamState{}
	if n.tfight != nil {
		n.tfight.swings = nil
	}
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc == n })
	return max(0, n.HP-gate)
}

// Forget the old client object as well as its server targeting and pending attacks.
// When the real NPC reappears, even a client that missed the hide frame gets a new ID.
func (w *World) breakAssassinLockLocked(n *NPC) {
	w.mercForgetCallsLocked(n.ServerID)
	for _, p := range w.Players {
		if p.Instance != n.Instance || p.World != n.World {
			continue
		}
		if p.AttackTarget == n.ServerID {
			p.disengage()
		}
		s := w.findSessionByEntityIDLocked(p.ServerID)
		if s == nil {
			continue
		}
		v, _ := s.VisibilityState().(*VisibilityState)
		if v == nil {
			continue
		}
		for i, id := range v.ChannelEntity {
			if id != n.ServerID {
				continue
			}
			if p.TargetObjectID == v.ChannelObjectID[i] {
				p.TargetObjectID = 0
				p.disengage()
			}
			if state := s.Connection().GetServerObject(i + 1); state != nil {
				state.MarkRemoved()
			}
			v.ChannelEntity[i], v.ChannelObjectID[i] = 0, 0
		}
	}
	for _, c := range w.casts {
		for i, id := range c.targets {
			if id == n.ServerID {
				c.targets[i] = 0
			}
		}
	}
}

func (w *World) assassinSmokeLocked(f *assassinFight, at *NPC, now time.Time) {
	n := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Smoke", NoSelect: true, World: at.World, Instance: at.Instance, ModelID: worlds.ShutakiMistAnchor, Size: 1, Temporary: true, NoLoot: true, NPCType: 0x80, HP: 1, MaxHP: 1, Level: 1, X: at.X, Y: at.Y, Z: at.Z, SpawnX: at.X, SpawnY: at.Y, SpawnZ: at.Z}
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	f.smoke[n] = assassinPuff{cast: now.Add(200 * time.Millisecond), expires: now.Add(2 * time.Second)}
}

func (w *World) popShadowLocked(n *NPC, now time.Time) {
	if n.Dead || w.NPCs[n.ServerID] != n {
		return
	}
	n.HP, n.Dead = 0, true
	if in := w.dungeons.insts[n.Instance]; in != nil && in.assassin != nil {
		f := in.assassin
		w.assassinSmokeLocked(f, n, now)
		f.shadows = slices.DeleteFunc(f.shadows, func(s *NPC) bool { return s == n })
	}
	w.dropAssassinShadowLocked(n)
}

func (w *World) dropAssassinShadowLocked(n *NPC) {
	if n.Charm != nil {
		for _, ps := range [...]*petState{w.pets[n.Owner], w.sidePets[n.Owner]} {
			if ps != nil && ps.npc == n {
				w.releaseCharmLocked(ps, w.findSessionByEntityIDLocked(n.Owner), "The shadow dissolves.", false)
				break
			}
		}
	}
	w.mercForgetCallsLocked(n.ServerID)
	w.dropAggroLocked(n.ServerID)
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc == n })
	w.removeNPCLocked(n)
}

func (w *World) clearShadowsLocked(f *assassinFight) {
	for _, n := range f.shadows {
		w.dropAssassinShadowLocked(n)
	}
	f.shadows = nil
}

func (w *World) endAssassinBossLocked(n *NPC) {
	if n.CopyOf != gukAssassinRow {
		return
	}
	if in := w.dungeons.insts[n.Instance]; in != nil && in.assassin != nil && in.assassin.boss == n {
		w.endAssassinLocked(in)
	}
}

func (w *World) endAssassinLocked(in *dungeonInst) {
	f := in.assassin
	if f == nil {
		return
	}
	w.clearShadowsLocked(f)
	for n := range f.smoke {
		w.removeNPCLocked(n)
	}
	f.boss.HiddenUntil = time.Time{}
	for _, p := range w.Players {
		for _, ae := range slices.Clone(p.Effects) {
			if ae.npcFoe == f.boss.ServerID && ae.SpellID <= assassinSnare && ae.SpellID >= assassinVenom {
				w.removeEffectLocked(p, ae.SpellID)
			}
		}
	}
	in.assassin = nil
}

// Pick a square on the player's floor. Rotate the whole ring and then shrink
// it in a tight doorway. At a wall keep individual positions on the reachable side.
func (w *World) assassinRingLocked(p *Player) (spots [4]PathPoint) {
	start := rand.Float64() * 2 * math.Pi
	for _, r := range [...]float32{3.5, 2, 1} {
		for turn := 0; turn < 4; turn++ {
			clear := true
			for i := range spots {
				s, c := math.Sincos(start + float64(turn)*math.Pi/8 + float64(i)*math.Pi/2)
				x, z := p.X+r*float32(s), p.Z+r*float32(c)
				y, ok := w.gukLandingFloorLocked(p.World, p.X, p.Y, p.Z, x, z)
				if !ok {
					clear = false
					break
				}
				spots[i] = PathPoint{X: x, Y: y, Z: z}
			}
			if clear {
				return
			}
		}
	}
	found := 0
	for _, r := range [...]float32{2.5, 1, .5} {
		for i := 0; i < 16; i++ {
			s, c := math.Sincos(start + float64(i)*math.Pi/8)
			x, z := p.X+r*float32(s), p.Z+r*float32(c)
			if y, ok := w.gukLandingFloorLocked(p.World, p.X, p.Y, p.Z, x, z); ok {
				spots[found] = PathPoint{X: x, Y: y, Z: z}
				found++
				if found == 4 {
					return
				}
			}
		}
	}
	for i := found; i < len(spots); i++ {
		spots[i] = PathPoint{X: p.X, Y: p.Y, Z: p.Z}
	}
	return
}

func (w *World) revealAssassinLocked(f *assassinFight, p *Player) {
	b := f.boss
	spots := w.assassinRingLocked(p)
	real := rand.IntN(len(spots))
	for i, spot := range spots {
		h := headingTo(p.X-spot.X, p.Z-spot.Z)
		if i == real {
			w.recallGukBossLocked(b, spot.X, spot.Y, spot.Z, h, "")
			continue
		}
		n := w.spawnCopyAsLocked(b, spot.X, spot.Y, spot.Z, h, b.World, 0)
		n.shadowOf, n.NoLoot, n.MaxHP, n.HP = b, true, assassinShadowHP, assassinShadowHP
		body, size := b.Body()
		n.ModelID, n.Size = int64(body), size
		n.PrimaryWeapon, n.SecondaryWeapon, n.Shield = b.PrimaryWeapon, b.SecondaryWeapon, b.Shield
		n.PrimaryType, n.SecondaryType = b.PrimaryType, b.SecondaryType
		n.chase = chaseState{}
		n.endRound()
		n.add = &addTie{by: b, fight: b.fight(), pct: 25, level: b.Level, class: b.Class}
		w.joinAddLocked(n, b)
		f.shadows = append(f.shadows, n)
	}
	b.HiddenUntil, f.reveal = time.Time{}, time.Time{}
	// The ambush is aimed at the player inside the ring, even if a mercenary
	// led the old hate list. The normal AI takes its opening swing on the
	// first tick after the new objects enter each player's view.
	w.hoptorEngagePlayerLocked(b, p)
	for _, shadow := range f.shadows {
		w.hoptorEngagePlayerLocked(shadow, p)
	}
}

func (w *World) stepAssassinLocked(in *dungeonInst, now time.Time) {
	f, b := in.assassin, in.assassin.boss
	p := w.hoptorTargetLocked(b)
	if w.NPCs[b.ServerID] != b || b.Dead || b.Owner != 0 || p == nil || b.CurrentEnemy == 0 {
		w.endAssassinLocked(in)
		return
	}
	for n, puff := range f.smoke {
		if !now.Before(puff.expires) {
			w.removeNPCLocked(n)
			delete(f.smoke, n)
		} else if !puff.cast.IsZero() && !now.Before(puff.cast) {
			w.mythicMarkCastLocked(n.ServerID, n.ServerID, 0, worlds.GukShadowCloud)
			puff.cast = time.Time{}
			f.smoke[n] = puff
		}
	}
	if !f.reveal.IsZero() {
		if now.Before(f.reveal) {
			return
		}
		w.revealAssassinLocked(f, p)
	}
	if now.Before(f.nextPoison) {
		return
	}
	// Any surviving image can deliver the poison. A shared clock keeps the
	// pressure the same with one player and mercenaries as in a group.
	source := b
	if i := rand.IntN(1 + len(f.shadows)); i > 0 {
		source = f.shadows[i-1]
	}
	w.assassinPoisonLocked(b, source, p, f.poisons[f.poisonIndex], now)
	f.poisonIndex = (f.poisonIndex + 1) % len(f.poisons)
	if f.poisonIndex == 0 {
		rand.Shuffle(4, func(i, j int) { f.poisons[i], f.poisons[j] = f.poisons[j], f.poisons[i] })
	}
	f.nextPoison = now.Add(time.Duration(10+rand.IntN(5)) * time.Second)
}

func (w *World) assassinPoisonLocked(b, source *NPC, p *Player, kind int, now time.Time) {
	ae := &ActiveEffect{SpellID: kind, Caster: source.ServerID, npcFoe: b.ServerID, Until: now.Add(8 * time.Second), Rules: EffectRules{Harm: true, Resist: StatPR}}
	switch kind {
	case assassinSnare:
		ae.Name = "Mire Venom"
		ae.Rules.SpeedPct = -40
	case assassinBlind:
		ae.Name = "Blackveil Venom"
		ae.Until = now.Add(3 * time.Second)
	case assassinNumb:
		ae.Name = "Numbing Venom"
	case assassinVenom:
		ae.Name = "Gravebite Venom"
		ae.HPTick = -max(1, p.MaxHPNow()*3/100)
		ae.npcResist = StatPR
		ae.NextTick = now
		ae.Until = now.Add(2*effectTick + time.Second)
	}
	w.broadcastNPCCastLocked(source, p.ServerID, 0, fxDamage)
	w.addEffectLocked(p, ae, now)
	if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
		w.sendChatToSession(s, b.Name+"'s "+ae.Name+" takes hold.")
	}
}
