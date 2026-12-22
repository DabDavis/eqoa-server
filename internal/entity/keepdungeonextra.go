package entity

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// Encounter actors are outside the instance's original creature count. They
// include boss adds, barriers and markers, each owned by an encounter phase.
type keptDungeonExtra struct {
	KeptNPC
	Row, Parent                     EntityID
	RowName                         string `json:"row_name,omitempty"`
	Model                           int64
	Size                            float32
	Race                            string `json:"race,omitempty"`
	Level, Class, Max, NPCType      int
	Weapons                         [3]int  `json:"weapons,omitzero"`
	WeaponTypes                     [2]byte `json:"weapon_types,omitzero"`
	NoLoot, NoSelect, Event, Shadow bool
	Add                             *keptDungeonAdd    `json:"add,omitempty"`
	Combat                          *keptDungeonCombat `json:"combat,omitempty"`
}

type keptDungeonAdd struct {
	Pct, Level, Class int
	Burst             bool
	Until             time.Time `json:"until,omitzero"`
}

func (w *World) keepDungeonExtrasLocked(in *dungeonInst, now time.Time) []keptDungeonExtra {
	actors := map[EntityID]*NPC{}
	add := func(ids ...EntityID) {
		for _, id := range ids {
			if n := w.NPCs[id]; n != nil && n.Temporary && n.Instance == in.id && n.Owner == 0 &&
				(!n.Dead || n.corpseLies(now, w.corpseDecay)) {
				actors[id] = n
			}
		}
	}
	for _, id := range in.npcs {
		if n := w.NPCs[id]; n != nil && n.tfight != nil {
			add(n.tfight.adds...)
		}
	}
	if f := in.enc; f != nil {
		add(f.guard)
		add(f.auraMarks...)
		add(f.mouthMarks...)
		add(f.laneMarks...)
		for _, pool := range f.pools {
			add(pool.npc)
		}
	}
	if f := in.skyTwins; f != nil {
		add(f.phase.marks...)
	}
	if f := in.buggup; f != nil {
		add(f.pet)
		add(f.marks...)
		add(f.blockers[:]...)
		for _, row := range f.seals {
			add(row[:]...)
		}
	}
	if f := in.shutaki; f != nil {
		add(f.props...)
		add(f.floors[:]...)
		for _, fog := range f.fog {
			add(fog.id)
		}
	}
	if f := in.assassin; f != nil {
		for _, shadow := range f.shadows {
			add(shadow.ServerID)
		}
	}
	for _, id := range in.npcs {
		delete(actors, id) // already written with the instance's own creatures
	}
	var out []keptDungeonExtra
	for _, id := range slices.Sorted(maps.Keys(actors)) {
		n := actors[id]
		k, ok := w.keptStateLocked(n, now, true)
		if !ok || n.Size-n.Size != 0 {
			continue
		}
		e := keptDungeonExtra{KeptNPC: k, Row: n.CopyOf, Model: n.ModelID, Size: n.Size, Race: n.Race,
			Level: n.Level, Class: n.Class, Max: n.MaxHP, NPCType: n.NPCType, NoLoot: n.NoLoot, NoSelect: n.NoSelect,
			Event: n.EventAggro, Shadow: n.shadowOf != nil, Combat: w.keepDungeonCombatLocked(n),
			Weapons: [3]int{n.PrimaryWeapon, n.SecondaryWeapon, n.Shield}, WeaponTypes: [2]byte{n.PrimaryType, n.SecondaryType}}
		if row := w.NPCs[e.Row]; row != nil {
			e.RowName = row.Name
		}
		if a := n.add; a != nil && a.by != nil {
			e.Parent = a.by.ServerID
			e.Add = &keptDungeonAdd{a.pct, a.level, a.class, a.burst, a.until}
		}
		out = append(out, e)
	}
	return out
}

func (w *World) restoreDungeonExtraLocked(in *dungeonInst, k *keptDungeonExtra, buggup *keptBuggup, r *NPCsRestored) *NPC {
	id := EntityID(k.ID)
	if id == 0 || w.NPCs[id] != nil || w.Players[id] != nil {
		id = w.allocFreeIDLocked()
	}
	var n *NPC
	switch {
	case buggup != nil && EntityID(k.ID) == buggup.Pet && buggup.Waves > 0 && buggup.Waves <= len(buggup.Order):
		element := buggup.Order[buggup.Waves-1]
		if element < 0 || element >= len(buggupElements) {
			return nil
		}
		n = w.makeBuggupPetLocked(buggupElements[element], k.World, in.id, k.Max)
		if n == nil {
			return nil
		}
	case k.Row != 0:
		t := w.NPCs[k.Row]
		if t == nil || t.Temporary || !strings.EqualFold(k.RowName, t.Name) {
			return nil
		}
		n = w.spawnCopyAsLocked(t, k.Spawn[0], k.Spawn[1], k.Spawn[2], k.Spawn[3], k.World, id)
	default:
		n = &NPC{}
	}
	if n.ServerID == 0 {
		n.ServerID = id
		n.X, n.Y, n.Z, n.Facing = k.Spawn[0], k.Spawn[1], k.Spawn[2], k.Spawn[3]
		n.SpawnX, n.SpawnY, n.SpawnZ, n.SpawnFacing = n.X, n.Y, n.Z, n.Facing
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(id, n.X, n.Z)
	}
	n.Instance, n.World, n.Temporary = in.id, k.World, true
	w.fileNPCLocked(n) // a copy now, if it came with no row of its own (npcfind.go)
	n.Name, n.ModelID, n.Size, n.Race = k.Name, k.Model, k.Size, k.Race
	n.Level, n.Class, n.NPCType = k.Level, k.Class, k.NPCType
	n.NoLoot, n.NoSelect, n.EventAggro = k.NoLoot, k.NoSelect, k.Event
	n.PrimaryWeapon, n.SecondaryWeapon, n.Shield = k.Weapons[0], k.Weapons[1], k.Weapons[2]
	n.PrimaryType, n.SecondaryType = k.WeaponTypes[0], k.WeaponTypes[1]
	n.MaxHP, n.HP = max(1, k.Max), max(1, k.Max)
	w.restoreDungeonNPCLocked(n, &k.KeptNPC, k.Combat, true, r)
	return n
}

func (w *World) restoreDungeonAddLocked(k *keptDungeonExtra, ids map[EntityID]EntityID, pause time.Duration) {
	n, parent := w.NPCs[ids[EntityID(k.ID)]], w.NPCs[ids[k.Parent]]
	if n == nil || parent == nil || k.Add == nil {
		return
	}
	a := k.Add
	n.add = &addTie{by: parent, fight: parent.fight(), pct: a.Pct, level: a.Level, class: a.Class, burst: a.Burst, until: a.Until}
	shiftDungeonTimes(pause, &n.add.until)
	if a.Pct > 0 {
		n.tmpl = parent.tmpl
	}
	if k.Shadow {
		n.shadowOf = parent
	} else if !n.Dead {
		parent.tfight.adds = append(parent.tfight.adds, n.ServerID)
		w.adds = append(w.adds, n)
	}
}

func remapDungeonActors(ids map[EntityID]EntityID, old []EntityID) []EntityID {
	remapped := slices.Clone(old)
	for i, id := range remapped {
		remapped[i] = ids[id]
	}
	return remapped
}
