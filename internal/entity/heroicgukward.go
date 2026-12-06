package entity

import (
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/eqoa/server/internal/worlds"
)

// The marked divider meets the room walls at Z 28950 and 28966. The ceiling is at -20.
const (
	gukX         float32 = 24625.5
	gukZ1, gukZ2 float32 = 28950, 28966
	gukFloor     float32 = -33
	gukHeight    float32 = 13
	GukWardName          = "Shimmering Ward"
)

// Heirloom's world-14 template rows: Mugwerp, Rubbip, Buggup and Vahk'Kiv.
var gukCasters = [...]EntityID{165988, 166193, 166042, 166029}

type gukWard struct {
	row, caster EntityID
	name        string
	seals       [8]EntityID
	announced   map[uint32]bool // characters told who sustains this ward
}

func (n *NPC) gukKingVenom(spellID int) bool {
	return n.gukTest && !n.stepPlaced && n.CopyOf == 166246 && spellID == 905023
}

// Resolve the physical part of the same area hit separately from poison.
// Slash modifiers are percentages. Mercenaries use their equipped player body.
func (w *World) castSlashLocked(base int, p *Player, n *NPC, now time.Time) int {
	if base == 0 {
		return 0
	}
	if n != nil && n.isMerc() {
		p = n.merc.body
	}
	if p != nil {
		slash := max(0, base*(100-p.Mods.Slash)/100)
		return w.mitigateLocked(p, slash, now)
	}
	slash := -meleeArtDebuffed(nil, SpellEffect{Resist: StatSlash}, nil, n, -base, now)
	if t := n.charmResists(); t != nil {
		if pct, ok := t.kindTaken[StatSlash]; ok {
			return max(1, slash*pct/100)
		}
	}
	return n.kindTakenOf(StatSlash, slash)
}

// The King's poison rolls a new delay on the pull and after each cast.
func (n *NPC) castInterval(a *templateAbility, normal time.Duration) time.Duration {
	if n.gukKingVenom(a.SpellID) {
		return time.Duration(5+templateIntn(3)) * time.Second
	}
	return normal
}

func (w *World) announceGukWardLocked(p *Player, now time.Time) {
	ward := w.playerGukWardLocked(p)
	if ward == nil || ward.announced[p.CharServerID] || w.travelDueLocked(p) {
		return
	}
	s := w.findSessionByEntityIDLocked(p.ServerID)
	if s == nil || !s.CharacterInWorld() || s.StateChannelsHeld() || s.WorldLoadUnderway(now, dungeonsLoadMost) {
		return
	}
	w.sendColoredLocked(s, ward.name+" sustains the ward protecting the Froglok King. Defeat the caster to open the throne room.", dungeonColour)
	ward.announced[p.CharServerID] = true
}

func (ward *gukWard) clue() string {
	return ward.name + "'s voice carries through the ward."
}

// ConfigureGukWard uses the GM panel's shard identity (unset means Heirloom).
func (w *World) ConfigureGukWard(shard string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	shard = strings.TrimSpace(shard)
	w.gukWardEnabled = shard == "" || strings.EqualFold(shard, "heirloom")
	w.npcTints.mu.Lock()
	w.npcTints.gukShells = w.gukWardEnabled
	w.npcTints.body = nil
	w.npcTints.mu.Unlock()
}

func (w *World) openGukWardLocked(in *dungeonInst) {
	if w.gukWardEnabled && w.dungeons.defs[in.def].Key == gukTestKey {
		w.restoreGukCourtLocked(in, gukCasters[rand.IntN(len(gukCasters))])
	}
}

// Resolve the actual caster copy each time an instance is made or restored.
// A missing or dead copy leaves the passage open.
func (w *World) restoreGukCourtLocked(in *dungeonInst, row EntityID) {
	d := w.dungeons.defs[in.def]
	if !w.gukWardEnabled || d.World != 14 || d.Key != gukTestKey {
		return
	}
	// Bind the King's court by original spawn, including after an open ward is restored.
	for _, id := range in.npcs {
		if c := w.NPCs[id]; c != nil && !c.stepPlaced && slices.Contains(gukCourtRows[:], c.CopyOf) {
			in.gukCourt = append(in.gukCourt, id)
		}
	}
	if !slices.Contains(gukCasters[:], row) {
		return
	}
	for _, id := range in.npcs {
		c := w.NPCs[id]
		if c == nil || c.CopyOf != row || c.stepPlaced || c.Instance != in.id || c.Dead || c.HP <= 0 {
			continue
		}
		ward := &gukWard{row: row, caster: id, name: c.Name, announced: make(map[uint32]bool)}
		for i := range ward.seals {
			const columns = 4
			t := (float32(i%columns) + 0.5) / columns
			z := gukZ1 + (gukZ2-gukZ1)*t
			y := gukFloor + float32(i/columns)*gukHeight/2
			n := &NPC{ServerID: w.allocFreeIDLocked(), Name: GukWardName, Temporary: true,
				Instance: in.id, World: d.World, ModelID: worlds.GukThroneBarrier, Size: 2,
				NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1, Facing: math.Pi / 2, SpawnFacing: math.Pi / 2,
				X: gukX, Y: y, Z: z, SpawnX: gukX, SpawnY: y, SpawnZ: z}
			w.putNPCLocked(n)
			w.SpatialIndex.Insert(n.ServerID, gukX, z)
			ward.seals[i] = n.ServerID
		}
		in.gukWard = ward
		w.protectGukCourtLocked(in, true)
		return
	}
}

func (w *World) removeGukWardLocked(in *dungeonInst) {
	if in.gukWard == nil {
		return
	}
	for _, id := range in.gukWard.seals {
		if n := w.NPCs[id]; n != nil && n.Instance == in.id && n.Name == GukWardName {
			w.removeNPCLocked(n)
		}
	}
	for _, p := range w.Players {
		if p.Instance == in.id && p.door.back && slices.Contains(in.gukWard.seals[:], p.door.backDoor) {
			p.door.back = false
		}
	}
	in.gukWard = nil
	w.protectGukCourtLocked(in, false)
}

func (w *World) gukWardDeathLocked(n *NPC) {
	in := w.dungeons.insts[n.Instance]
	if in == nil || in.gukWard == nil || in.gukWard.caster != n.ServerID || in.gukWard.row != n.CopyOf {
		return
	}
	w.removeGukWardLocked(in)
	for _, p := range w.Players {
		if p.Instance == in.id && p.World == n.World {
			if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
				w.sendColoredLocked(s, "The shimmering ward before the King fades.", dungeonColour)
			}
		}
	}
}

func (w *World) playerGukWardLocked(p *Player) *gukWard {
	if p.World == 14 {
		if in := w.dungeons.insts[p.Instance]; in != nil {
			return in.gukWard
		}
	}
	return nil
}

func (w *World) GukWardClue(p *Player, target EntityID) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	ward := w.playerGukWardLocked(p)
	if ward != nil && slices.Contains(ward.seals[:], target) {
		return ward.clue()
	}
	return ""
}

// Test the whole movement segment, including its height at the doorway:
// a long report cannot skip the wall, and paths on other floors stay clear.
func crossesGukWard(from [3]float32, x, y, z float32) bool {
	a, b := from[0]-gukX, x-gukX
	if a == 0 {
		// A login exactly on the divider may step back into the approach.
		return b > 0 && from[1] >= gukFloor-1 && from[1] <= gukFloor+gukHeight && from[2] >= gukZ1 && from[2] <= gukZ2
	}
	if a*b > 0 {
		return false
	}
	t := a / (a - b)
	height, along := from[1]+t*(y-from[1]), from[2]+t*(z-from[2])
	return height >= gukFloor-1 && height <= gukFloor+gukHeight && along >= gukZ1 && along <= gukZ2
}

// The hunter, priest, King, guk shaman and guk warrior. The elder spirit is the shaman's pet.
var gukCourtRows = [...]EntityID{166244, 166245, 166246, 166247, 166249}

func (n *NPC) setGukProtection(on bool) {
	if on && n.NPCType&0x80 == 0 {
		n.gukProtected = true
		n.NPCType |= 0x80
	} else if !on && n.gukProtected {
		n.gukProtected = false
		n.NPCType &^= 0x80
	}
	n.nature = 0
}

func (w *World) protectGukCourtLocked(in *dungeonInst, on bool) {
	for _, id := range in.gukCourt {
		if n := w.NPCs[id]; n != nil && n.Instance == in.id {
			n.setGukProtection(on)
			for _, pet := range w.creaturePetsOfLocked(id) {
				pet.setGukProtection(on)
			}
		}
	}
	w.companionOf = nil
}

// Each living member joins the opening pull once, with ordinary hate thereafter.
func (w *World) joinGukCourtLocked(n *NPC, enemy EntityID) {
	in := w.dungeons.insts[n.Instance]
	if in == nil || in.gukWard != nil || !slices.Contains(in.gukCourt, n.ServerID) {
		return
	}
	for _, id := range in.gukCourt {
		c := w.NPCs[id]
		if c != nil && c.Instance == in.id && c != n && !c.Dead && c.HP > 0 && c.Charm == nil && c.CurrentEnemy == 0 {
			w.addSingleThreatLocked(c, enemy, 1)
			w.companionJoinLocked(c, enemy)
		}
	}
}
