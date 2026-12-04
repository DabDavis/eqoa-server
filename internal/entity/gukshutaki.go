package entity

import (
	"math/rand/v2"
	"slices"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/worlds"
)

// The straight passage containing Shutaki's spawn in world 14. Its eastern
// end opens into the perpendicular passage. The floor is at -2.
const (
	shutakiRow    EntityID = 166170
	shutakiFloor  float32  = -2
	shutakiGreen           = 300
	shutakiBlue            = -300
	shutakiRadius float32  = worlds.ShutakiBedRadius
	shutakiPulses          = 3
	shutakiWest            = 24673
	shutakiEast            = 24705
)

type sporeBed struct {
	x, z float32
	pr   int
}

var shutakiBeds = [...]sporeBed{
	{24677, 28989, shutakiGreen}, {24677, 28993, shutakiBlue},
	{24685, 28989, shutakiBlue}, {24685, 28993, shutakiGreen},
	{24693, 28989, shutakiGreen}, {24693, 28993, shutakiBlue},
	{24701, 28989, shutakiBlue}, {24701, 28993, shutakiGreen},
}
var shutakiTints = []database.NPCTint{
	{Name: "green sporecaps", Color: 0x5AFF68FF, Glow: 0x18DF4AFF, AuraKind: database.AuraShell},
	{Name: "blue sporecaps", Color: 0x407FFFFF, Glow: 0x3979FFFF, AuraKind: database.AuraShell},
	{Name: "shutaki (mistform)", Color: 0xA0B6C480},
}

type mistPoint struct {
	nextCloud time.Time
	id        EntityID
	x, z      float32
}
type shutakiFight struct {
	boss EntityID
	// A nil party means the talk-start encounter is idle.
	party                   map[EntityID]*Player
	props                   []EntityID
	floors                  [len(shutakiBeds)]EntityID
	fog                     []mistPoint
	originX                 float32
	quarters, color, pulses int
	start, next             time.Time
}

func shutakiHall(x, y, z float32) bool {
	return x >= shutakiWest && x <= shutakiEast && z >= 28987 && z <= 28995 && y >= shutakiFloor-1 && y < 4
}

// Use the footprint of the ring placed in this fight for both resistance
// and mist pulses. A player's resistance modifier can outlive a movement packet.
func (w *World) shutakiCapAtLocked(f *shutakiFight, x, y, z float32) (resist int, safe bool) {
	if !shutakiHall(x, y, z) || y >= shutakiFloor+3 {
		return 0, false
	}
	for i, id := range f.floors {
		ring := w.NPCs[id]
		if ring == nil {
			continue
		}
		dx, dz := x-ring.X, z-ring.Z
		if dx*dx+dz*dz <= shutakiRadius*shutakiRadius {
			return shutakiBeds[i].pr, ring.ModelID == worlds.ShutakiGreenRing.Safe || ring.ModelID == worlds.ShutakiBlueRing.Safe
		}
	}
	return 0, false
}

func (p *Player) setSporeResist(inst uint32, pr int) {
	if pr == 0 {
		inst = 0
	}
	if p.sporePR != pr || p.sporeInst != inst {
		p.sporePR, p.sporeInst = pr, inst
		p.StatsDirty = true
	}
}

func (n *NPC) isTestShutaki() bool {
	return n.gukTest && n.CopyOf == shutakiRow && !n.stepPlaced
}

// Scale the finished template figure. In particular, a 337% class template
// rounds its hit points before the encounter adds another 150%.
func (n *NPC) shutakiMaxHP(normal int) int {
	if n.isTestShutaki() {
		return (5*normal + 1) / 2
	}
	return normal
}

func (w *World) openShutakiLocked(in *dungeonInst) {
	for _, id := range in.npcs {
		n := w.NPCs[id]
		if n != nil && n.CopyOf == shutakiRow && !n.stepPlaced && !n.Dead {
			// A fresh dungeon copy carries the source NPC's finished maximum.
			n.MaxHP = n.shutakiMaxHP(n.MaxHP)
			in.shutaki = &shutakiFight{boss: id}
			w.resetShutakiLocked(n)
			return
		}
	}
}

func (w *World) TalkShutaki(p *Player, id EntityID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p == nil {
		return false
	}
	in := w.dungeons.insts[p.Instance]
	if in == nil || in.shutaki == nil || in.shutaki.boss != id {
		return false
	}
	f, b := in.shutaki, w.NPCs[id]
	if b == nil || b.Dead || p.IsDead() || p.respawnPending() || p.visitsRaid(in.id) || !w.npcSharesLocked(b, p) || !shutakiHall(p.X, p.Y, p.Z) || dist3(p.X, p.Y, p.Z, b.X, b.Y, b.Z) > InteractRange {
		return false
	}
	if f.party != nil {
		return true
	}
	f.party = map[EntityID]*Player{p.ServerID: p}
	f.color = shutakiGreen
	if rand.IntN(2) == 0 {
		f.color = shutakiBlue
	}
	for _, bed := range shutakiBeds {
		name := "Green Sporecaps"
		model := int64(worlds.ShutakiGreenCap)
		if bed.pr == shutakiBlue {
			name = "Blue Sporecaps"
			model = worlds.ShutakiBlueCap
		}
		f.props = append(f.props, w.shutakiPropLocked(b, name, model, bed.x, bed.z, 1))
	}
	// Each pair of beds sits inside one eight-unit tile. Its cutouts leave
	// the exact circular cover regions free of the exposed-floor hatching.
	for i := 0; i < len(shutakiBeds); i += 2 {
		first, second := shutakiBeds[i], shutakiBeds[i+1]
		f.props = append(f.props, w.gukFloorMarkerLocked(b, "Exposed Ground", worlds.ShutakiExposedFloor, first.x, shutakiFloor, (first.z+second.z)/2, 0, 1))
	}
	w.showShutakiFloorLocked(f, b)
	b.setGukProtection(false)
	w.refreshShutakiPartyLocked(in, b, time.Now())
	w.shutakiSayLocked(f, b, "Green caps drink venom. Blue caps drink lightning. When the mist rises, stand in a double ring. Crossed ground will burn you.")
	w.addThreatLocked(b, p.ServerID, 1)
	w.mercCallLocked(p, b)
	return true
}

func (w *World) showShutakiFloorLocked(f *shutakiFight, b *NPC) {
	for i, bed := range shutakiBeds {
		art := worlds.ShutakiGreenRing
		if bed.pr == shutakiBlue {
			art = worlds.ShutakiBlueRing
		}
		model := art.Ready
		if b.shutakiMist {
			model = art.Unsafe
			if bed.pr == f.color {
				model = art.Safe
			}
		}
		if prev := w.NPCs[f.floors[i]]; prev != nil {
			w.removeNPCLocked(prev)
		}
		f.floors[i] = w.placeGukFloorLocked(b, "Spore Glow", model, bed.x, shutakiFloor, bed.z, 0, 1)
	}
}

func (w *World) shutakiPropLocked(b *NPC, name string, model int64, x, z, size float32) EntityID {
	n := &NPC{ServerID: w.allocFreeIDLocked(), Name: name, ModelID: model, World: b.World, Instance: b.Instance, Temporary: true, NoLoot: true, NPCType: 0x80, Level: 1, Size: size, HP: 1, MaxHP: 1, X: x, Y: shutakiFloor, Z: z, SpawnX: x, SpawnY: shutakiFloor, SpawnZ: z}
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, x, z)
	return n.ServerID
}

func (w *World) shutakiSayLocked(f *shutakiFight, b *NPC, line string) {
	for _, p := range f.party {
		if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
			w.sendChatToSession(s, b.Name+": "+line)
		}
	}
}

func (w *World) refreshShutakiPartyLocked(in *dungeonInst, b *NPC, now time.Time) *Player {
	f := in.shutaki
	for id, p := range f.party {
		if w.Players[id] != p || p.IsDead() || p.respawnPending() || p.World != b.World || p.Instance != in.id || p.visitsRaid(in.id) {
			if p.sporeInst == in.id {
				p.setSporeResist(0, 0)
			}
			delete(f.party, id)
		}
	}
	for id, p := range w.Players {
		if p.IsDead() || p.respawnPending() || p.visitsRaid(in.id) || !w.npcSharesLocked(b, p) {
			continue
		}
		inside := shutakiHall(p.X, p.Y, p.Z)
		if !inside && f.party[id] == nil && b.Threats[id] <= 0 {
			continue
		}
		f.party[id] = p
		if !inside {
			// Return just inside the elbow, on neutral ground. Record the
			// server move so late position packets do not undo the recall.
			w.putAtLocked(p, b.World, 24702, shutakiFloor, 28991)
			p.mv.serverMoved(p, now, true)
			w.sendMoveBackLocked(p, p.World, p.X, p.Y, p.Z)
			if s := w.findSessionByEntityIDLocked(id); s != nil {
				w.sendChatToSession(s, "Shutaki: You thought you could escape? Every root in this hall knows your step.")
			}
		}
		pr, _ := w.shutakiCapAtLocked(f, p.X, p.Y, p.Z)
		p.setSporeResist(in.id, pr)
	}
	var target *Player
	for _, p := range f.party {
		if target == nil || b.Threats[p.ServerID] > b.Threats[target.ServerID] || (b.Threats[p.ServerID] == b.Threats[target.ServerID] && p.ServerID < target.ServerID) {
			target = p
		}
	}
	return target
}

func (w *World) shutakiTakesLocked(b *NPC, damage int, now time.Time) int {
	in := w.dungeons.insts[b.Instance]
	if in == nil || in.shutaki == nil || in.shutaki.boss != b.ServerID {
		return damage
	}
	f := in.shutaki
	if f.party == nil || b.shutakiMist {
		return 0
	}
	if f.quarters == 3 {
		return damage
	}
	gate := max(1, b.MaxHP*(3-f.quarters)/4)
	if b.HP-damage > gate {
		return damage
	}
	f.quarters++
	if f.quarters > 1 {
		f.color = -f.color
	}
	f.start, f.next, f.pulses = now, now.Add(mythicBreathWarn), 0
	f.originX = max(shutakiWest, min(b.X, shutakiEast))
	for x := float32(shutakiWest + worlds.ShutakiFogHalfLength); x < shutakiEast; x += 2 * worlds.ShutakiFogHalfLength {
		f.fog = append(f.fog, mistPoint{x: x, z: 28991})
	}
	b.shutakiMist = true
	w.showShutakiFloorLocked(f, b)
	b.setGukProtection(true)
	b.stopMoving()
	b.endRound()
	if b.tfight != nil {
		b.tfight.swings = nil
	}
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc == b })
	if f.color == shutakiGreen {
		w.shutakiSayLocked(f, b, "Emerald Blight seeps from the roots. Stand inside a green double ring!")
	} else {
		w.shutakiSayLocked(f, b, "Cobalt Sporestorm crackles underfoot. Stand inside a blue double ring!")
	}
	return max(0, b.HP-gate)
}

func (w *World) stepShutakiLocked(in *dungeonInst, now time.Time) {
	f := in.shutaki
	b := w.NPCs[f.boss]
	if b == nil || b.Dead {
		w.clearShutakiLocked(in)
		in.shutaki = nil
		return
	}
	target := w.refreshShutakiPartyLocked(in, b, now)
	if target == nil {
		w.clearShutakiLocked(in)
		w.resetShutakiLocked(b)
		return
	}
	if !b.shutakiMist {
		if b.CurrentEnemy == 0 {
			w.addThreatLocked(b, target.ServerID, 1)
		}
		return
	}
	// The leading edge travels eight units per second from the boss. The
	// full-width banks keep scrolling after the front passes.
	element := StatPR
	fx := worlds.ShutakiPoisonCloud
	model := int64(worlds.ShutakiPoisonFog)
	attack := "Emerald Blight"
	if f.color == shutakiBlue {
		element = StatLR
		fx = worlds.ShutakiStormCloud
		model = worlds.ShutakiLightningFog
		attack = "Cobalt Sporestorm"
	}
	ending := f.pulses == shutakiPulses-1 && !now.Before(f.next)
	radius := float32(now.Sub(f.start).Seconds()) * 8
	for i := range f.fog {
		m := &f.fog[i]
		if m.id == 0 && absf(m.x-f.originX) <= radius+worlds.ShutakiFogHalfLength {
			m.id = w.shutakiPropLocked(b, attack, model, m.x, m.z, 1)
			w.NPCs[m.id].NoSelect = true
			// Let the visibility pass send the actor before its first effect.
			m.nextCloud = now.Add(200 * time.Millisecond)
		}
		if m.id != 0 && !ending && !now.Before(m.nextCloud) {
			w.mythicMarkCastLocked(m.id, m.id, 0, fx)
			m.nextCloud = now.Add(time.Second)
		}
	}
	if now.Before(f.next) {
		return
	}
	// Nagafen's Cinder Pool: 22% of maximum HP every two seconds.
	// Matching the active color protects the player and their hired party.
	for _, p := range f.party {
		if _, safe := w.shutakiCapAtLocked(f, p.X, p.Y, p.Z); safe {
			if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
				w.sendChatToSession(s, "The sporecaps shelter you from "+attack+".")
			}
			continue
		}
		base := max(1, p.MaxHPNow()*mythicPoolPct/100)
		hit := resolvePlayerElemental(playerElem{d0: base, resist: p.StatNow(element), tmpl: b.tmpl}).Taken
		// Resist gear softens exposure. Only matching cover removes it.
		w.mythicHurtPlayerLocked(b, p, max(1, base/4, hit), "Shutaki's "+attack+" hits you for %d.", now)
	}
	for _, ms := range w.allMercsLocked() {
		m := ms.npc
		if m == nil || m.Dead || !w.npcsShareLocked(b, m) || !shutakiHall(m.X, m.Y, m.Z) {
			continue
		}
		owner := f.party[m.Owner]
		if owner == nil {
			continue
		}
		_, ownerSafe := w.shutakiCapAtLocked(f, owner.X, owner.Y, owner.Z)
		_, mercSafe := w.shutakiCapAtLocked(f, m.X, m.Y, m.Z)
		if !ownerSafe && !mercSafe {
			base := max(1, m.MaxHP*mythicPoolPct/100)
			hit, _ := m.petElementalHit(element, base, now, 1)
			w.mythicHurtMercLocked(b, m, max(1, base/4, hit), attack)
		}
	}
	f.pulses++
	if f.pulses < shutakiPulses {
		f.next = now.Add(mythicPoolEvery)
		return
	}
	w.clearShutakiFogLocked(f)
	b.shutakiMist = false
	w.showShutakiFloorLocked(f, b)
	b.setGukProtection(false)
	if p := w.refreshShutakiPartyLocked(in, b, now); p != nil {
		if b.CurrentEnemy == 0 {
			w.addThreatLocked(b, p.ServerID, 1)
		}
		w.mercCallLocked(p, b)
	}
}
func (w *World) resetShutakiLocked(b *NPC) {
	w.giveUpLocked(b)
	b.chase = chaseState{}
	b.endTemplateFight()
	b.stopMoving()
	w.SpatialIndex.Update(b.ServerID, b.X, b.Z, b.SpawnX, b.SpawnZ)
	b.X, b.Y, b.Z, b.Facing = b.SpawnX, b.SpawnY, b.SpawnZ, b.SpawnFacing
	b.HP = b.MaxHP
	b.setGukProtection(true)
}

func (w *World) clearShutakiFogLocked(f *shutakiFight) {
	for _, m := range f.fog {
		if n := w.NPCs[m.id]; n != nil {
			w.removeNPCLocked(n)
		}
	}
	f.fog = nil
}

func (w *World) clearShutakiLocked(in *dungeonInst) {
	f := in.shutaki
	for _, p := range f.party {
		if p.sporeInst == in.id {
			p.setSporeResist(0, 0)
		}
	}
	w.clearShutakiFogLocked(f)
	for _, id := range f.floors {
		if n := w.NPCs[id]; n != nil {
			w.removeNPCLocked(n)
		}
	}
	for _, id := range f.props {
		if n := w.NPCs[id]; n != nil {
			w.removeNPCLocked(n)
		}
	}
	if b := w.NPCs[f.boss]; b != nil {
		b.shutakiMist = false
		b.setGukProtection(false)
	}
	*f = shutakiFight{boss: f.boss}
}
