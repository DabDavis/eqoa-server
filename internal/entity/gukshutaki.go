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
	shutakiRow       EntityID = 166170
	shutakiFloor     float32  = -2
	shutakiGreen              = 300
	shutakiBlue               = -300
	shutakiRadius    float32  = worlds.ShutakiBedRadius
	shutakiMistEvery          = 15 * time.Second
	shutakiMistWarn           = 2 * time.Second
	shutakiPulses             = 3
	shutakiExitZ              = 28987
	shutakiWest               = 24673
	shutakiEast               = 24705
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
	party         map[EntityID]*Player
	props         []EntityID
	floors        [len(shutakiBeds)]EntityID
	fog           []mistPoint
	originX       float32
	color, pulses int
	start, next   time.Time // last warning start and next event (warning or pulse)
}

func shutakiHall(x, y, z float32) bool {
	return x >= shutakiWest && x <= shutakiEast && z >= shutakiExitZ && z <= 28995 && y >= shutakiFloor-1 && y < 4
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

func (w *World) openShutakiLocked(in *dungeonInst) {
	for _, id := range in.npcs {
		n := w.NPCs[id]
		if n != nil && n.CopyOf == shutakiRow && !n.stepPlaced && !n.Dead {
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
	// The elbow opens from X 24697 to 24705, floor -2 to ceiling 6.
	// Scale two 1.5 by 3 panels to cover the opening. The server checks
	// only outgoing steps so respawned players can walk back in.
	for _, x := range [...]float32{shutakiEast - 6, shutakiEast - 2} {
		id := w.shutakiPropLocked(b, "Shutaki's Ward", worlds.GukDoorBarrier, x, shutakiExitZ, 8.0/3)
		w.NPCs[id].NoSelect = true
		f.props = append(f.props, id)
	}
	w.showShutakiFloorLocked(f, b)
	b.setGukProtection(false)
	now := time.Now()
	f.next = now.Add(shutakiMistEvery)
	w.refreshShutakiPartyLocked(in, b)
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

// Reject only an outward crossing of the visible opening, including a
// long step through it. Other floors and players coming back in pass freely.
func (w *World) shutakiExitLocked(p *Player, before [3]float32) EntityID {
	if p.World != 14 || before[2] < shutakiExitZ || p.Z >= shutakiExitZ || p.IsDead() || p.respawnPending() || p.visitsRaid(p.Instance) {
		return 0
	}
	in := w.dungeons.insts[p.Instance]
	if in == nil || in.shutaki == nil || in.shutaki.party == nil {
		return 0
	}
	t := (shutakiExitZ - before[2]) / (p.Z - before[2])
	x, y := before[0]+t*(p.X-before[0]), before[1]+t*(p.Y-before[1])
	if x < shutakiEast-8 || x > shutakiEast || y < shutakiFloor-.5 || y > shutakiFloor+8 {
		return 0
	}
	for _, id := range in.shutaki.props {
		if n := w.NPCs[id]; n != nil && n.ModelID == worlds.GukDoorBarrier {
			return id
		}
	}
	return 0
}

func (w *World) refreshShutakiPartyLocked(in *dungeonInst, b *NPC) *Player {
	f := in.shutaki
	for id, p := range f.party {
		if w.Players[id] != p || p.IsDead() || p.respawnPending() || p.World != b.World || p.Instance != in.id || p.visitsRaid(in.id) || !shutakiHall(p.X, p.Y, p.Z) {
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
		if !shutakiHall(p.X, p.Y, p.Z) {
			continue
		}
		f.party[id] = p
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

func (w *World) startShutakiMistLocked(f *shutakiFight, b *NPC, now time.Time) {
	if !f.start.IsZero() {
		f.color = -f.color
	}
	f.start, f.next, f.pulses = now, now.Add(shutakiMistWarn), 0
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
}

func (w *World) stepShutakiLocked(in *dungeonInst, now time.Time) {
	f := in.shutaki
	b := w.NPCs[f.boss]
	if b == nil || b.Dead {
		w.clearShutakiLocked(in)
		in.shutaki = nil
		return
	}
	target := w.refreshShutakiPartyLocked(in, b)
	if target == nil {
		w.clearShutakiLocked(in)
		w.resetShutakiLocked(b)
		return
	}
	if !b.shutakiMist {
		if now.Before(f.next) {
			if b.CurrentEnemy == 0 {
				w.addThreatLocked(b, target.ServerID, 1)
			}
			return
		}
		w.startShutakiMistLocked(f, b, now)
	}
	// Sweep the entire hall during the warning even from either end.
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
	radius := float32(now.Sub(f.start)) / float32(shutakiMistWarn) * (shutakiEast - shutakiWest)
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
	f.next = f.start.Add(shutakiMistEvery)
	w.clearShutakiFogLocked(f)
	b.shutakiMist = false
	w.showShutakiFloorLocked(f, b)
	b.setGukProtection(false)
	if p := w.refreshShutakiPartyLocked(in, b); p != nil {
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
			if n.ModelID == worlds.GukDoorBarrier {
				for _, p := range w.Players {
					delete(p.door.outside, id)
					if p.door.backDoor == id {
						p.door.back = false
					}
				}
			}
			w.removeNPCLocked(n)
		}
	}
	if b := w.NPCs[f.boss]; b != nil {
		b.shutakiMist = false
		b.setGukProtection(false)
	}
	*f = shutakiFight{boss: f.boss}
}
