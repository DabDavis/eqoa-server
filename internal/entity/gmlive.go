package entity

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// What the GM panel (internal/gmweb) does to the running world. A row of npcs
// edited, added or deleted there takes effect at once rather than at the next
// restart, and a player's level and purse change where the game holds them,
// in the Player, as well as in its row.

// NPCRefreshHold is how long an NPC the panel changed stays out of every view:
// more than two visibility rounds (VisibilityTickInterval ticks each), so every
// client is told to delete it before it is made again from its new record.
const NPCRefreshHold = 1200 * time.Millisecond

// UpsertNPC puts the NPC a row describes into the world, or makes the one there
// match it: alive, at full health, on its spawn point, out of any fight, with
// the class given. One already in the world keeps its pointer, so nothing that
// holds it (the spell effects) is left with a stale copy. It reports whether
// the NPC is new. An id held by a player or a GM's spawn cannot be placed: the
// spatial index knows one entity an id.
func (w *World) UpsertNPC(rec *database.NPCRecord, class int) (created bool, err error) {
	fresh := NPCFromRecord(rec, class, w.rangedModels)
	fresh.HiddenUntil = time.Now().Add(NPCRefreshHold)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.applyNPCSettingsLocked(fresh)
	w.campRecordLocked(rec, class) // a camp's copy of the row (campspawn.go)
	if _, taken := w.Players[fresh.ServerID]; taken {
		return false, fmt.Errorf("entity id %d is a player's in the world now; the NPC comes at the next restart", fresh.ServerID)
	}
	if existing, ok := w.NPCs[fresh.ServerID]; ok {
		if existing.Temporary {
			return false, fmt.Errorf("entity id %d is a GM spawn's; despawn it first", fresh.ServerID)
		}
		w.charmGoesForRemakeLocked(existing)
		oldX, oldZ := existing.X, existing.Z
		*existing = *fresh
		w.npcChangedLocked(existing) // npcsets.go
		w.SpatialIndex.Update(existing.ServerID, oldX, oldZ, existing.X, existing.Z)
		delete(w.affected, existing.ServerID)
		return false, nil
	}
	w.putNPCLocked(fresh)
	w.SpatialIndex.Insert(fresh.ServerID, fresh.X, fresh.Z)
	w.levels.rows = nil // its name on a row more (levelroll.go)
	return true, nil
}

// RemoveNPC takes an NPC out of the world at once, whether a row or a GM's
// spawn made it (DespawnNPC refuses a row's: this is for a row deleted). Each
// client deletes it at its next visibility round.
func (w *World) RemoveNPC(id EntityID) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	if !ok {
		return "", false
	}
	w.removeNPCLocked(npc)
	delete(w.affected, id)
	w.levels.rows = nil // its name on a row fewer (levelroll.go)
	return npc.Name, true
}

// RespawnNPCNow brings an NPC back at once on its spawn point, alive and at
// full health, out of any fight (a corpse included).
func (w *World) RespawnNPCNow(id EntityID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	if !ok {
		return false
	}
	w.respawnNPCLocked(npc)
	npc.Effects = nil
	npc.endDummyFight()
	delete(w.affected, id)
	return true
}

// KillNPCNow kills an NPC outright (no swing, no experience): it lies as a
// corpse for its corpse time and comes back after its respawn time, as one a
// player killed. It reports false for an NPC not in the world or dead already.
func (w *World) KillNPCNow(id EntityID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	if !ok || npc.Dead || npc.Dummy != NotDummy {
		return false
	}
	npc.HP = 0
	w.killNPC(npc)
	return true
}

// KillNPCNowBy is KillNPCNow by the GM sess plays, the TEST menu's KILL
// (0x0701 sub-op 16): credited to the GM as #kill's is (KillNPCByObjectID:
// the kill's faction hits, and the quests' kill and loot steps of the GM and
// its group's members near, so a loot step's item drops for each), still no
// experience. Until then the menu's KILL was credited to no one: the owner's
// group of 2026-11-12 had Quil'Eyne killed so twice, its two players on
// "The Vampires of Greyvax" step 3 within reach, and no blood dropped.
func (w *World) KillNPCNowBy(sess *session.Session, id EntityID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	if !ok || npc.Dead || npc.Dummy != NotDummy {
		return false
	}
	npc.HP = 0
	w.killNPC(npc)
	npc.zaoranUnclaimed = false // the TEST menu's deliberate faction and loot credit
	w.factionKillLocked(sess, w.sessionPlayerLocked(sess), npc)
	return true
}

// NPCState is an NPC as the world holds it now: where it stands (which is
// not its row's place while it fights or after a GM moved its row), whether it
// is alive and whom it fights.
type NPCState struct {
	ID         EntityID `json:"id"`
	Name       string   `json:"name"`
	World      uint8    `json:"world"`
	X          float32  `json:"x"`
	Y          float32  `json:"y"`
	Z          float32  `json:"z"`
	Facing     float32  `json:"facing"`
	SpawnX     float32  `json:"spawnX"`
	SpawnY     float32  `json:"spawnY"`
	SpawnZ     float32  `json:"spawnZ"`
	Level      int      `json:"level"`
	HP         int      `json:"hp"`
	MaxHP      int      `json:"maxHP"`
	Dead       bool     `json:"dead"`
	Class      int      `json:"class"`
	Faction    byte     `json:"faction"`
	Temporary  bool     `json:"temporary"`
	Fighting   string   `json:"fighting,omitempty"`
	ModelID    int64    `json:"modelID"`
	NPCType    int      `json:"npcType"`
	RespawnSec float64  `json:"respawnSec"`
	// RespawnMaxSec is the end of a GM's respawn window (npcrespawn.max_seconds), 0 none.
	RespawnMaxSec float64 `json:"respawnMaxSec,omitempty"`
	// Movement is whether it wanders round its spawn and why (movement.go)
	Movement string `json:"movement"`
	// Template is the class template it fights by (classtemplate.go)
	Template string `json:"template,omitempty"`
	// SpawnOnly: it stands out of the world, there for its spawns alone
	// (spawnonly.go, table npcspawnonly)
	SpawnOnly bool `json:"spawnOnly,omitempty"`
	// Stands: its row stands in the world though its name is spawn-only
	// (table npcstands: a GM's /place of a quest's or trigger's spawn)
	Stands bool `json:"standsDespiteSpawnOnly,omitempty"`
	// ContentLocked: held out of the world by a locked content pack (contenthold.go)
	ContentLocked bool `json:"contentLocked,omitempty"`
}

func (w *World) npcStateLocked(npc *NPC) NPCState {
	s := NPCState{
		ID: npc.ServerID, Name: npc.Name, World: npc.World,
		X: npc.X, Y: npc.Y, Z: npc.Z, Facing: npc.Facing,
		SpawnX: npc.SpawnX, SpawnY: npc.SpawnY, SpawnZ: npc.SpawnZ,
		Level: npc.Level, HP: npc.HP, MaxHP: npc.MaxHP, Dead: npc.Dead,
		Class: npc.Class, Faction: npc.Faction, Temporary: npc.Temporary,
		ModelID: npc.ModelID, NPCType: npc.NPCType,
		RespawnSec: npc.RespawnTime.Seconds(), RespawnMaxSec: npc.RespawnMax.Seconds(), SpawnOnly: npc.SpawnOnly,
	}
	_, why, word := w.movementLocked(npc)
	s.Movement = MoveWhyText(why, word)
	s.Template = npc.TemplateName()
	s.ContentLocked = npc.contentHeld
	s.Stands = w.spawnStands[npc.ServerID] && w.spawnOnlyLocked(npc.Name)
	if p, ok := w.Players[npc.CurrentEnemy]; ok && npc.CurrentEnemy != 0 {
		s.Fighting = p.Name
	} else if p, ok := w.Players[npc.DummyTarget]; ok && npc.DummyTarget != 0 {
		s.Fighting = p.Name
	}
	return s
}

// NPCStateOf is the NPC of that id as the world holds it, and whether there
// is one.
func (w *World) NPCStateOf(id EntityID) (NPCState, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc, ok := w.NPCs[id]
	if !ok {
		return NPCState{}, false
	}
	return w.npcStateLocked(npc), true
}

// NPCStates is every NPC of a world as it stands now (world < 0: all of them),
// in id order. Tens of thousands: what the map draws of them is NPCMarks.
func (w *World) NPCStates(world int) []NPCState {
	var out []NPCState
	w.eachNPC(world, func(npc *NPC) { out = append(out, w.npcStateLocked(npc)) })
	slices.SortFunc(out, func(a, b NPCState) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// npcsAtOnce is how many NPCs eachNPC reads in one hold of the world's lock.
const npcsAtOnce = 1024

// eachNPC runs fn on every NPC of a world (world < 0: of all of them) under the
// world's read lock, let go and taken again every npcsAtOnce of them. A look at
// all 60,000 in one hold kept every tick that came meanwhile waiting for its end
// (2026-12-27: four GMs' open map pages asked for it more than once a second);
// this way a waiting tick goes in between. An NPC taken out of the world in one
// of the gaps is passed over, one put in is not seen.
func (w *World) eachNPC(world int, fn func(npc *NPC)) {
	w.mu.RLock()
	all := make([]*NPC, 0, len(w.NPCs))
	for _, npc := range w.NPCs {
		all = append(all, npc)
	}
	w.mu.RUnlock()
	for some := range slices.Chunk(all, npcsAtOnce) {
		w.mu.RLock()
		for _, npc := range some {
			if (world < 0 || int(npc.World) == world) && w.NPCs[npc.ServerID] == npc {
				fn(npc)
			}
		}
		w.mu.RUnlock()
	}
}

// NPCMark is an NPC as the panel's map draws it.
type NPCMark struct {
	ID          EntityID
	Name        string
	X, Z        float32
	Level, Type int
	Dead        bool
	Temporary   bool // a GM's spawn
	Hostile     bool
}

// NPCMarks is every NPC of a world as it stands now, as the map draws it (world
// < 0: all of them), in id order.
func (w *World) NPCMarks(world int) []NPCMark {
	var out []NPCMark
	w.eachNPC(world, func(npc *NPC) {
		out = append(out, NPCMark{ID: npc.ServerID, Name: npc.Name, X: npc.X, Z: npc.Z, Level: npc.Level, Type: npc.NPCType,
			Dead: npc.Dead, Temporary: npc.Temporary, Hostile: npc.Faction == FactionHostile})
	})
	slices.SortFunc(out, func(a, b NPCMark) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// TemporaryNPCs is every GM spawn in the world (devspawn.go), in id order.
func (w *World) TemporaryNPCs() []NPCState {
	var out []NPCState
	w.eachNPC(-1, func(npc *NPC) {
		if npc.Temporary && npc.petOf == 0 { // a creature's summoned pet is no GM's spawn (creaturepets.go)
			out = append(out, w.npcStateLocked(npc))
		}
	})
	slices.SortFunc(out, func(a, b NPCState) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// SetNPCClass gives every NPC whose npcclass key (database.NPCClassKey) is key
// the class: an npcclass row written or deleted (class 0, a warrior's, for a
// deleted one). One whose class template names a class keeps that one, the
// new class its own for when the template goes (classtemplate.go). One of no
// template of its own takes or leaves the fighters' generic crit with it
// (genericcrit.go). It returns how many NPCs it changed.
func (w *World) SetNPCClass(key string, class int) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.campClassLocked(key, class) // the camps' copies of rows of the name (campspawn.go)
	n := 0
	for _, npc := range w.NPCs {
		if database.NPCClassKey(npc.Name) != key {
			continue
		}
		if npc.tmpl != nil {
			npc.tbase.class = class
			if npc.tmpl.Class >= 0 {
				continue
			}
		}
		if npc.Class != class {
			npc.Class = class
			npc.endRound()
			n++
		}
		if npc.tmpl == nil || npc.tmpl.generic {
			w.applyTemplateLocked(npc) // a fighter's generic crit, or a caster's none
		}
	}
	return n
}

// ReloadNPCs puts the npcs table into the world again, whole: every NPC a row
// made is replaced by its row as it is now (one whose row is gone leaves, one
// whose row is new comes), each alive on its spawn point. A GM's spawns stay.
// Each changed NPC is made again in every view, as UpsertNPC's are.
func (w *World) ReloadNPCs(store *database.NPCStore) (loaded, removed int, err error) {
	recs, err := store.GetAllNPCs()
	if err != nil {
		return 0, 0, err
	}
	classes, err := store.NPCClasses()
	if err != nil {
		return 0, 0, err
	}
	w.readClosedAreas(store)
	hold := time.Now().Add(NPCRefreshHold)

	w.mu.Lock()
	defer w.mu.Unlock()
	keep := make(map[EntityID]bool, len(recs))
	for _, rec := range recs {
		fresh := NPCFromRecord(rec, classes[database.NPCClassKey(rec.NPCName)], w.rangedModels)
		w.applyNPCSettingsLocked(fresh) // as LoadNPCs makes it: its balanced hit points, then its class template
		// a camp's copy of the row (campspawn.go)
		w.campRecordLocked(rec, classes[database.NPCClassKey(rec.NPCName)])
		if _, taken := w.Players[fresh.ServerID]; taken {
			continue
		}
		if existing, ok := w.NPCs[fresh.ServerID]; ok {
			if existing.Temporary {
				continue
			}
			keep[fresh.ServerID] = true
			if npcSameRecord(existing, fresh) {
				continue // unchanged: left as it is, fight and all
			}
			// a camp's spawn standing as another of its kinds, or a placeholder
			// standing as its rare: unchanged when it is that kind as its row
			// would make it now (campspawn.go, npcrare.go). Until this every
			// reload made such a one its row's kind again: Tak Frostbiter, up on
			// a Freezeblood placeholder, gone a minute later (Heirloom petition 2568)
			if kind := w.standingKindLocked(existing); kind != nil && npcSameRecord(existing, w.kindOnRowLocked(rec, kind)) {
				continue
			}
			fresh.HiddenUntil = hold
			w.charmGoesForRemakeLocked(existing)
			oldX, oldZ := existing.X, existing.Z
			*existing = *fresh
			w.npcChangedLocked(existing) // npcsets.go
			w.SpatialIndex.Update(existing.ServerID, oldX, oldZ, existing.X, existing.Z)
			delete(w.affected, existing.ServerID)
			loaded++
			continue
		}
		keep[fresh.ServerID] = true
		fresh.HiddenUntil = hold
		w.putNPCLocked(fresh)
		w.SpatialIndex.Insert(fresh.ServerID, fresh.X, fresh.Z)
		loaded++
	}
	for id, npc := range w.NPCs {
		if !npc.Temporary && !keep[id] {
			w.removeNPCLocked(npc)
			delete(w.affected, id)
			removed++
		}
	}
	w.levels.rows = nil // counted again (levelroll.go)
	return loaded, removed, nil
}

// ownNPCType is the NPC's flags as its row gives them: a charmed creature's
// own, not the charm's (charmNPCType).
func (n *NPC) ownNPCType() int {
	if n.Charm != nil {
		return n.Charm.npcType
	}
	return n.NPCType
}

// charmGoesForRemakeLocked lets a charmed creature go before a GM's reload
// remakes it from its row. A charmed pet's charm flags differed from its row,
// so every reload remade it: its charm and owner wiped under its master's pet
// state, which then treated the wild creature as a summoned pet (pulled to
// its merc's side, killed when the merc charmed it again, and that charm
// taken on the corpse: Heirloom petition 2555, Matonxxsk: "charmed a raging
// rhino on merc enc , RR broke free n was killed now RR runs back to where
// died and stands there"). Now an unchanged row leaves it charmed
// (npcSameRecord by its own flags), and a changed one lets it go first. Must
// be called with the lock held.
func (w *World) charmGoesForRemakeLocked(npc *NPC) {
	if npc.Charm == nil {
		return
	}
	ps := w.petStateOfNPCLocked(npc)
	switch {
	case ps == nil:
	case ps.merc != nil:
		w.mercCharmReleaseLocked(ps.merc, false)
	default:
		w.releaseCharmLocked(ps, w.findSessionByEntityIDLocked(ps.owner.ServerID), "", false)
	}
}

// npcSameRecord is whether two NPCs were made from the same row as it was:
// every field NPCFromRecord sets from it; the level by the row's, whatever this
// life of either drew (levelroll.go), and with it the hit points that go by it.
func npcSameRecord(a, b *NPC) bool {
	return a.Name == b.Name && a.SpawnX == b.SpawnX && a.SpawnY == b.SpawnY && a.SpawnZ == b.SpawnZ &&
		a.SpawnFacing == b.SpawnFacing && a.World == b.World && a.ModelID == b.ModelID && a.Size == b.Size &&
		a.NPCID == b.NPCID && a.ownNPCType() == b.ownNPCType() &&
		a.kit == b.kit && a.Torso == b.Torso && a.Tint == b.Tint &&
		a.Forearm == b.Forearm && a.NPCGloves == b.NPCGloves && a.NPCLegs == b.NPCLegs && a.Feet == b.Feet &&
		a.Head == b.Head && a.HairColor == b.HairColor && a.HairLength == b.HairLength &&
		a.HairStyle == b.HairStyle && a.Face == b.Face && a.RobeStyle == b.RobeStyle && a.Race == b.Race &&
		a.ownLevel() == b.ownLevel() && (a.Level != b.Level || a.MaxHP == b.MaxHP) && a.Class == b.Class
}

// PlayerState is a player in the world as the GM panel lists it.
type PlayerState struct {
	ID        EntityID `json:"id"`
	ServerID  uint32   `json:"serverid"`
	AccountID int      `json:"accountid"`
	Name      string   `json:"name"`
	Level     int      `json:"level"`
	Class     int      `json:"class"`
	Race      int      `json:"race"`
	World     uint8    `json:"world"`
	X         float32  `json:"x"`
	Y         float32  `json:"y"`
	Z         float32  `json:"z"`
	Facing    float32  `json:"facing"`
	HP        int      `json:"hp"`
	MaxHP     int      `json:"maxHP"`
	Power     int      `json:"power"`
	MaxPower  int      `json:"maxPower"`
	Tunar     int      `json:"tunar"`
	Dead      bool     `json:"dead"`
	Target    string   `json:"target,omitempty"`
	Fighting  string   `json:"fighting,omitempty"`
	GroupID   uint32   `json:"groupID,omitempty"`
	GuildName string   `json:"guild,omitempty"`
	Speed     float32  `json:"speed"`
}

// PlayerStates is every player in the world, by name.
func (w *World) PlayerStates() []PlayerState {
	w.mu.RLock()
	out := make([]PlayerState, 0, len(w.Players))
	for _, p := range w.Players {
		s := PlayerState{
			ID: p.ServerID, ServerID: p.CharServerID, AccountID: p.AccountID, Name: p.Name,
			Level: p.Level, Class: p.Class, Race: p.Race, World: p.World,
			X: p.X, Y: p.Y, Z: p.Z, Facing: p.Facing,
			HP: p.HP, MaxHP: p.MaxHP, Power: p.Power, MaxPower: p.MaxPower,
			Tunar: p.Tunar, Dead: p.IsDead(), GroupID: p.GroupID, GuildName: p.GuildName,
			Speed: p.Speed,
		}
		if npc, ok := w.NPCs[p.AttackTarget]; ok && p.AttackTarget != 0 {
			s.Fighting = npc.Name
		}
		out = append(out, s)
	}
	w.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// PlayerByCharacter is the world's player for a character (its serverid), if
// one is in the world.
func (w *World) PlayerByCharacter(serverID uint32) (PlayerState, bool) {
	for _, s := range w.PlayerStates() {
		if s.ServerID == serverID {
			return s, true
		}
	}
	return PlayerState{}, false
}

// SetSelectedPlayerLook applies the appearance picked by a returning session
// to the live player it takes over. A chosen model replaces the base body.
func (w *World) SetSelectedPlayerLook(record *database.CharacterRecord, model int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.playerByCharacterLocked(uint32(record.ServerID)); p != nil {
		p.FaceOption, p.HairStyle, p.HairLength, p.HairColor = record.FaceOption, record.HairStyle, record.HairLength, record.HairColor
		if model != 0 {
			p.ModelID = model
		}
	}
}

// SetPlayerLevel sets an online player's level where the game holds it: its
// stats recalculated for it (hit points and power kept within the new
// maxima, filled to them on a rise: fillOnDing) and the stat channel sent at the next tick. It reports false for a
// character not in the world.
func (w *World) SetPlayerLevel(serverID uint32, level int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.playerByCharacterLocked(serverID)
	if p == nil {
		return false
	}
	was := p.Level
	p.Level = max(1, min(MaxGMLevel, level)) // its caller's to hold it to LevelCap
	p.XPInLevel = 0
	p.TotalXP = TotalXP(p.Level, 0)
	p.TopUpTrainingPoints()
	p.RecalcStats(false)
	if p.Level > was {
		p.fillOnDing()
	}
	p.StatsDirty = true
	if p.Level != was { // the level's hearers (questhooks.go: the heirlooms' figures)
		var sess *session.Session
		if w.SessionManager != nil {
			sess = w.findSessionByEntityIDLocked(p.ServerID)
		}
		for _, fn := range w.onLevelUp {
			fn(sess, p)
		}
	}
	return true
}

// SetPlayerTunar sets an online player's purse and bank where the game holds
// them (a merchant's sale writes the Player's purse back to the row, so a row
// changed alone would be undone by the next one).
// PurseOf is an online character's tunar carried and banked as the game holds
// them; false when it is not in the world.
func (w *World) PurseOf(serverID uint32) (tunar, bank int, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.playerByCharacterLocked(serverID)
	if p == nil {
		return 0, 0, false
	}
	return p.Tunar, p.BankTunar, true
}

func (w *World) SetPlayerTunar(serverID uint32, tunar, bank int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.playerByCharacterLocked(serverID)
	if p == nil {
		return false
	}
	p.Tunar, p.BankTunar = tunar, bank
	return true
}

// HealPlayer brings an online, living player's hit points and power to their
// maxima.
func (w *World) HealPlayer(serverID uint32) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.playerByCharacterLocked(serverID)
	if p == nil || p.IsDead() {
		return false
	}
	p.HP, p.Power = p.MaxHPNow(), p.MaxPowerNow()
	p.StatsDirty = true
	return true
}

// CharacterPlace is where a character (its serverid) stands while it has a
// Player in the world (played, or left behind by a client that dropped), as
// the Player holds it: the place a login that takes it over finds it in
// (handlers' placeTakenOver). False for a character not in the world.
func (w *World) CharacterPlace(serverID uint32) (x, y, z, facing float32, world uint8, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.playerByCharacterLocked(serverID)
	if p == nil {
		return 0, 0, 0, 0, 0, false
	}
	return p.X, p.Y, p.Z, p.Facing, p.World, true
}

// HasCharacter reports whether a character (its serverid) has a Player in
// the world: played, or left behind by a client that dropped or quit in a
// fight (linkdead.go) and not yet gone.
func (w *World) HasCharacter(serverID uint32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.playerByCharacterLocked(serverID) != nil
}

func (w *World) playerByCharacterLocked(serverID uint32) *Player {
	for _, p := range w.Players {
		if p.CharServerID == serverID {
			return p
		}
	}
	return nil
}
