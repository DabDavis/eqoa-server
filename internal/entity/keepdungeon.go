package entity

// keepdungeon.go — the dungeons' instances through a restart that keeps the
// sessions (the owner, 2026-11-13: "on server restart the instanced raids are
// booting players, lets keep them in the instance and progress"; dungeons.go).
//
// Until this an instance lived in memory alone: a keep restart lost every one,
// its creatures (Temporary copies, which keepnpc.go and keepcopy.go pass over)
// with it, and the players carried through came back standing in the dungeons'
// world in no instance, so dungeonsSystem sent them out after its grace.
//
// Now each open instance is written down (KeepDungeons): its id, its dungeon by
// KEY (a recipe reordered still maps), its owner, the owner's group, its times,
// how many creatures it opened with, the characters standing in it, and each of
// its creatures still in the world: the row it is a copy of and its state as
// keepnpc.go carries a row's creature (its place, hit points, way home, path,
// cooldowns), or, dead, its corpse that still lies (its death's and its going's
// times, a raid's hold). A creature killed whose corpse is gone is not written:
// that is the instance's progress ("xx of yy killed" counts it still, from the
// number it opened with). Also kept: the next instance's id and where each
// character in the dungeons came from (its way out).
//
// The new process makes each instance again under its id (RestoreDungeons),
// before the sessions are put back: each creature a copy of its row as the
// instance's opening made it (spawnCopyLocked, Instance), under its old id when
// free, then given what was kept as keepnpc.go gives a row's creature
// (restoreNPCLocked): alive where it stood at its hit points, or dead, its corpse
// lying, whose contents, kill group's right and raid's hold handlers/keep.go puts
// back by the ids returned. A character carried through standing in an instance
// is put back in it where it stood (resumeIn: CreatePlayer's
// dungeonInstanceOnLoadLocked, and handlers' dungeonLogin, which leaves it in
// place rather than at the entrance); the groups come back under their ids after
// the players (udp/keep.go), so an instance's group is its group again, and once
// they have (DungeonsResumed) every player in the dungeons is given the grace a
// move gets.
//
// A creature a step placed in the instance (a heroic raid's trigger spawn:
// SpawnNPCCopyIn, stepPlaced) is no creature its opening made: its spawn is the
// step's place, not its row's, and the step made it hostile (its NPC bit cleared,
// EventAggro), or named, levelled or reserved it otherwise. It is written with
// what the step made of it (KeptInstOwn), and made again on its own spawn so made,
// its place and its way home from a fight kept as a row's creature's are. Until
// this (Heirloom petition 3774) such a boss was taken for a row a data step had
// moved: made again on its row's spawn far off in the dungeon (its clients let go
// of it), its fight's way home dropped and with its row's flags, not its step's,
// so the party mid-fight saw it vanish and it healed whole out of their reach.
// (The triggers' own keep, keeptrigger.go, passes over an instance's spawns: they
// are written here, once.)
//
// An active instance pull keeps its threats, chase origin, damage credit and
// encounter progress. Rebind the threats after the players and their followers
// return and shift the encounter deadlines by the hold. Ordinary casts and
// swings end at the hold. A dungeon removed from the recipe or a missing spawn
// row can still invalidate the corresponding kept instance or creature.

import (
	"log"
	"sort"
	"strings"
	"time"
)

// KeptDungeons is the dungeons' instances as a restart carries them.
type KeptDungeons struct {
	Next     uint32            `json:"next"`
	Captured time.Time         `json:"captured,omitzero"`
	Insts    []KeptDungeonInst `json:"insts,omitempty"`
	Stays    []KeptDungeonStay `json:"stays,omitempty"`
	// Lockouts are the lockouts still running (dungeonlockout.go)
	Lockouts []KeptDungeonLock `json:"lockouts,omitempty"`
	// Returns are the Scrolls of Returning's ways back still in their window (dungeonreturn.go)
	Returns []KeptDungeonReturn `json:"returns,omitempty"`
	// TestReturns are kept even on a server without heroic dungeons.
	TestReturns []KeptTestReturn `json:"test_returns,omitempty"`
}

// KeptDungeonInst is one open instance.
type KeptDungeonInst struct {
	ID        uint32    `json:"id"`
	Key       string    `json:"key"` // its dungeon's (DungeonDef.Key)
	Owner     uint32    `json:"owner"`
	OwnerName string    `json:"owner_name"`
	Group     uint32    `json:"group,omitempty"`
	Opened    time.Time `json:"opened"`
	LastIn    time.Time `json:"last_in"`
	Creatures int       `json:"creatures"` // how many it opened with
	// Killable: Creatures counts those a player can kill alone (dungeonKillable, ticket 2010); an instance kept
	// before counted every creature, and is counted again as it is made again
	Killable bool `json:"killable,omitempty"`
	// NPCs are its creatures still in the world, alive or a corpse that lies
	NPCs []KeptInstNPC `json:"npcs,omitempty"`
	// In are the characters standing in it
	In []uint32 `json:"in,omitempty"`
	// Visiting are those of In who are a Heroic Raid's visitors (dungeonvisit.go)
	Visiting []uint32            `json:"visiting,omitempty"`
	Intro    *dungeonIntro       `json:"intro,omitempty"`
	Scenery  map[string]EntityID `json:"scenery,omitempty"`
	// Stood are the characters who stood in it, locked out of its dungeon when it closes (dungeonlockout.go)
	Stood []uint32 `json:"stood,omitempty"`
	// Added are the characters added to it beyond its party, Removed those it took out
	// and when (instancemembers.go)
	Added   []KeptInstMember `json:"added,omitempty"`
	Removed []KeptInstMember `json:"removed,omitempty"`
	// Scripted encounter checkpoints and the actors they created during the pull.
	Done     bool               `json:"done,omitempty"`
	Mythic   *keptMythic        `json:"mythic,omitempty"`
	SkyTwins *keptSkyTwins      `json:"sky_twins,omitempty"`
	Icetomb  *keptIcetomb       `json:"icetomb,omitempty"`
	Buggup   *keptBuggup        `json:"buggup,omitempty"`
	Shutaki  *keptShutaki       `json:"shutaki,omitempty"`
	Assassin *keptAssassin      `json:"assassin,omitempty"`
	Extras   []keptDungeonExtra `json:"extras,omitempty"`
    GukMinis []keptGukMini `json:"guk_minis,omitempty"`
	// GukCourt distinguishes a run with the ward lowered from one that predates the encounter.
	GukCourt bool `json:"guk_court,omitempty"`
	// GukCaster is the template row sustaining a closed ward.
	GukCaster EntityID `json:"guk_caster,omitempty"`
	// Fought are the fighters seated when the raid began. CloseAt is when a won raid closes.
	Fought  []uint32  `json:"fought,omitempty"`
	CloseAt time.Time `json:"close_at,omitempty"`
}

// KeptInstMember is a character an instance added (its name) or took out (when).
type KeptInstMember struct {
	Char uint32    `json:"char"`
	Name string    `json:"name,omitempty"`
	At   time.Time `json:"at,omitempty"`
}

// KeptInstNPC is an instance's creature: its state as keepnpc.go carries a
// row's, and the row it is a copy of.
type KeptInstNPC struct {
	KeptNPC
	Row    uint32             `json:"row"`
	Combat *keptDungeonCombat `json:"combat,omitempty"`
	// Own is what a step that placed it made of it (stepPlaced), nil for one its
	// instance's opening made
	Own *KeptInstOwn `json:"own,omitempty"`
}

// KeptInstOwn is a creature a step placed in an instance, as the step made it
// (keeptrigger.go's KeptEventNPC's part beyond its state): it is made again on its
// own spawn (KeptNPC.Spawn), not its row's.
type KeptInstOwn struct {
	RowName string `json:"row_name"` // its row's name at the writing: another creature on the row since is not it
	Level   int    `json:"level"`
	FullHP  int    `json:"full_hp"` // its hit points' maximum
	NPCType int    `json:"npc_type"`
	Event   bool   `json:"event,omitempty"`  // EventAggro: attacks any player on sight
	NoLoot  bool   `json:"noloot,omitempty"` // a corpse of nothing
	// Enemy is the NPC a sic set it on (0 none), Casts whether it fights it by its class template's casts too
	Enemy uint32 `json:"enemy,omitempty"`
	Casts bool   `json:"casts,omitempty"`
	// Reserve is the party it is kept for (reserve.go), nil none
	Reserve *KeptReserve `json:"reserve,omitempty"`
}

// keptInstOwnLocked is what a step made of c, which it placed in an instance; nil
// for one its opening made. Must be called with the lock held.
func (w *World) keptInstOwnLocked(c *NPC) *KeptInstOwn {
	if !c.stepPlaced {
		return nil
	}
	o := &KeptInstOwn{Level: c.Level, FullHP: c.MaxHP, NPCType: c.NPCType, Event: c.EventAggro, NoLoot: c.NoLoot,
		Reserve: keptReserveLocked(c)}
	if t := w.NPCs[c.CopyOf]; t != nil {
		o.RowName = t.Name
	}
	if e := w.NPCs[c.CurrentEnemy]; c.CurrentEnemy != 0 && e != nil && !e.Dead {
		o.Enemy = uint32(c.CurrentEnemy)
		o.Casts = c.castsAt == c.CurrentEnemy
	}
	return o
}

// KeptDungeonStay is where a character in the dungeons came from.
type KeptDungeonStay struct {
	GukTest uint32   `json:"guk_test,omitempty"`
	Char    uint32   `json:"char"`
	From    GateSpot `json:"from"`
	Facing  float32  `json:"facing,omitempty"`
}

// DungeonsRestored says what RestoreDungeons did.
type DungeonsRestored struct {
	Insts, InstsLost int // instances made again; not (their dungeon gone, the dungeons off, the id taken)
	Alive, Dead      int // creatures made again, alive and as corpses
	NPCsLost         int // creatures not made again (their row gone, or another's)
	Players          int // characters to be put back in one
}

type dungeonKeptResume struct {
	state    *KeptDungeonInst
	captured time.Time
	ids      map[EntityID]EntityID
	pulls    []keptDungeonPull
}

// KeepDungeons is the dungeons' open instances at now (the file's doc); nil
// with none and no one's way out. The listener is paused.
func (w *World) KeepDungeons(now time.Time) *KeptDungeons {
	w.mu.Lock() // not RLock: as KeepNPCs
	defer w.mu.Unlock()
	locks := w.keptLockoutsLocked(now)
	testReturns := w.keepTestReturnsLocked(now)
	if !w.dungeons.on {
		if len(testReturns) > 0 {
			return &KeptDungeons{TestReturns: testReturns}
		}
		return nil
	}
	if len(w.dungeons.insts) == 0 && len(w.dungeons.stays) == 0 && len(locks) == 0 && len(testReturns) == 0 {
		return nil
	}
	k := &KeptDungeons{Next: w.dungeons.next, Captured: now, Lockouts: locks, Returns: w.keptReturnsLocked(now), TestReturns: testReturns}
	ids := make([]uint32, 0, len(w.dungeons.insts))
	for id := range w.dungeons.insts {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		in := w.dungeons.insts[id]
		w.dungeonFollowOwnerLocked(in)
		ki := KeptDungeonInst{ID: in.id, Key: w.dungeons.defs[in.def].Key, Owner: in.owner, OwnerName: in.ownerName,
			Group: in.group, Opened: in.opened, LastIn: in.lastIn, Creatures: in.creatures, Killable: true, Done: in.encounterDone()}
		ki.Intro = in.intro.snapshot()
		ki.Scenery = in.scenery // assigned once when this instance is populated
		ki.Mythic, ki.SkyTwins = w.keepMythicLocked(in.enc), keepSkyTwins(in.skyTwins)
		ki.Icetomb = w.keepIcetombLocked(in.icetomb, now)
		ki.Buggup, ki.Shutaki, ki.Assassin = w.keepBuggupLocked(in.buggup), w.keepShutakiLocked(in.shutaki), keepAssassin(in.assassin)
		ki.Extras = w.keepDungeonExtrasLocked(in, now)
        ki.GukMinis=w.keepGukMinisLocked(in)
		ki.GukCourt = len(in.gukCourt) > 0
		if in.gukWard != nil {
			ki.GukCaster = in.gukWard.row
		}
		for _, cid := range in.npcs {
			c := w.NPCs[cid]
			if c == nil || !c.Temporary || c.Instance != in.id || c.CopyOf == 0 || c.petOf != 0 {
				continue
			}
			if c.Dead && !c.corpseLies(now, w.corpseDecay) {
				continue // killed, its corpse gone: the instance's progress
			}
			kn, ok := w.keptStateLocked(c, now, true)
			if !ok {
				continue
			}
			ki.NPCs = append(ki.NPCs, KeptInstNPC{KeptNPC: kn, Row: uint32(c.CopyOf), Own: w.keptInstOwnLocked(c), Combat: w.keepDungeonCombatLocked(c)})
		}
		for _, p := range w.Players {
			if w.inDungeonsLocked(p) && p.Instance == in.id {
				ki.In = append(ki.In, p.CharServerID)
				if p.visitsRaid(in.id) {
					ki.Visiting = append(ki.Visiting, p.CharServerID)
				}
			}
		}
		sort.Slice(ki.In, func(i, j int) bool { return ki.In[i] < ki.In[j] })
		sort.Slice(ki.Visiting, func(i, j int) bool { return ki.Visiting[i] < ki.Visiting[j] })
		for c := range in.stood {
			ki.Stood = append(ki.Stood, c)
		}
		sort.Slice(ki.Stood, func(i, j int) bool { return ki.Stood[i] < ki.Stood[j] })
		if w.raidWonLocked(in) { // raidclose.go
			ki.CloseAt = in.closeAt
		}
		for c := range in.raidPull {
			ki.Fought = append(ki.Fought, c)
		}
		sort.Slice(ki.Fought, func(i, j int) bool { return ki.Fought[i] < ki.Fought[j] })
		for c, n := range in.invited {
			ki.Added = append(ki.Added, KeptInstMember{Char: c, Name: n})
		}
		for c, at := range in.removed {
			ki.Removed = append(ki.Removed, KeptInstMember{Char: c, At: at})
		}
		sort.Slice(ki.Added, func(i, j int) bool { return ki.Added[i].Char < ki.Added[j].Char })
		sort.Slice(ki.Removed, func(i, j int) bool { return ki.Removed[i].Char < ki.Removed[j].Char })
		k.Insts = append(k.Insts, ki)
	}
	for c, s := range w.dungeons.stays {
		k.Stays = append(k.Stays, KeptDungeonStay{GukTest: s.GukTest, Char: c, From: s.From, Facing: s.FromFacing})
	}
	sort.Slice(k.Stays, func(i, j int) bool { return k.Stays[i].Char < k.Stays[j].Char })
	return k
}

// RestoreDungeons makes the kept instances again (the file's doc), once the rows
// and the dungeons are loaded, the creatures' and the copies' corpses restored,
// and before the sessions are put back. It returns each creature's old id's new
// id (for the corpses' contents: handlers.RestoreCorpsesAs).
func (w *World) RestoreDungeons(k *KeptDungeons) (ids map[EntityID]EntityID, r DungeonsRestored) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids = map[EntityID]EntityID{}
	if k == nil {
		return ids, r
	}
	w.restoreTestReturnsLocked(k.TestReturns)
	if !w.dungeons.on {
		r.InstsLost = len(k.Insts)
		return ids, r
	}
	w.dungeons.next = max(w.dungeons.next, k.Next)
	for _, s := range k.Stays {
		w.dungeons.stays[s.Char] = dungeonStay{GukTest: s.GukTest, From: s.From, FromFacing: s.Facing}
	}
	if w.dungeons.lockouts == nil {
		w.dungeons.lockouts = map[dungeonLock]time.Time{}
	}
	// the Scrolls of Returning's ways back (dungeonreturn.go)
	w.restoreReturnsLocked(k.Returns)
	for _, l := range k.Lockouts { // dungeonlockout.go: a dungeon gone from the recipe keeps none
		for _, d := range w.dungeons.defs {
			if strings.EqualFold(d.Key, l.Key) {
				w.dungeons.lockouts[dungeonLock{l.Char, d.Key}] = l.Began
			}
		}
	}
	for i := range k.Insts {
		ki := &k.Insts[i]
		def := -1
		for j, d := range w.dungeons.defs {
			if strings.EqualFold(d.Key, ki.Key) {
				def = j
			}
		}
		if _, taken := w.dungeons.insts[ki.ID]; def < 0 || taken || ki.ID == 0 {
			log.Printf("Dungeons: instance %d of %q (%s's) not made again: its dungeon is gone, or its id taken", ki.ID, ki.Key, ki.OwnerName)
			r.InstsLost++
			continue
		}
		in := &dungeonInst{id: ki.ID, def: def, owner: ki.Owner, ownerName: ki.OwnerName, group: ki.Group,
			opened: ki.Opened, lastIn: ki.LastIn, creatures: ki.Creatures, closeAt: ki.CloseAt}
		if ki.Intro != nil && ki.Intro.Serial != 0 && w.dungeons.defs[def].Intro != nil {
			in.intro = *ki.Intro.snapshot()
		}
		in.kept = &dungeonKeptResume{state: ki, captured: k.Captured, ids: ids}
		for _, c := range ki.Fought { // raidclose.go
			if in.raidPull == nil {
				in.raidPull = map[uint32]bool{}
			}
			in.raidPull[c] = true
		}
		for _, c := range ki.Stood { // dungeonlockout.go
			in.markStood(c)
		}
		for _, m := range ki.Added { // instancemembers.go
			if in.invited == nil {
				in.invited = map[uint32]string{}
			}
			in.invited[m.Char] = m.Name
		}
		for _, m := range ki.Removed {
			if in.removed == nil {
				in.removed = map[uint32]time.Time{}
			}
			in.removed[m.Char] = m.At
		}
		var nr NPCsRestored
		for j := range ki.NPCs {
			kn := &ki.NPCs[j]
			t := w.NPCs[EntityID(kn.Row)]
			if kn.Own != nil {
				// placed by a step: made again on its own spawn, as the step made it
				c, ok := w.restoreInstOwnLocked(t, kn, in.id, &nr)
				if !ok {
					r.NPCsLost++
					continue
				}
				in.npcs = append(in.npcs, c.ServerID)
				ids[EntityID(kn.ID)] = c.ServerID
				if kn.Combat != nil {
					in.kept.pulls = append(in.kept.pulls, keptDungeonPull{c.ServerID, kn.Home, kn.Combat})
				}
				if c.Dead {
					r.Dead++
				} else {
					r.Alive++
				}
				continue
			}
			if t == nil || !w.dungeonTemplateLocked(t) {
				r.NPCsLost++
				continue
			}
			onRow := kn.World == t.World && kn.Spawn == [4]float32{t.SpawnX, t.SpawnY, t.SpawnZ, t.SpawnFacing}
			if !onRow && !strings.EqualFold(kn.Name, t.Name) {
				r.NPCsLost++ // another creature on the row now
				continue
			}
			want := EntityID(kn.ID)
			if _, taken := w.NPCs[want]; taken {
				want = 0
			} else if _, taken := w.Players[want]; taken {
				want = 0
			}
			// as dungeonOpenLocked makes it, on its row's spawn and path ...
			c := w.spawnCopyAsLocked(t, t.SpawnX, t.SpawnY, t.SpawnZ, t.SpawnFacing, t.World, want)
			if p := w.paths.byNPC[t.ServerID]; p != nil && p.World == t.World {
				w.setPathLocked(c.ServerID, p)
			}
			c.Instance = in.id
			c.gukTest = w.dungeons.defs[def].Key == gukTestKey
			c.RespawnTime, c.RespawnMax = t.RespawnTime, t.RespawnMax
			if c.gukTest { // the test encounter's hit points, as dungeonOpenLocked gives them (PR #98)
				c.MaxHP = c.gukTestMaxHP(c.MaxHP)
				c.HP = c.MaxHP
			}
			// ... then as it was (keepnpc.go)
			w.restoreDungeonNPCLocked(c, &kn.KeptNPC, kn.Combat, onRow, &nr)
			in.npcs = append(in.npcs, c.ServerID)
			ids[EntityID(kn.ID)] = c.ServerID
			if kn.Combat != nil && onRow {
				in.kept.pulls = append(in.kept.pulls, keptDungeonPull{c.ServerID, kn.Home, kn.Combat})
			}
			if c.Dead {
				r.Dead++
			} else {
				r.Alive++
			}
		}
		for j := range ki.Extras {
			kn := &ki.Extras[j]
			if kn.Parent != 0 && ids[kn.Parent] == 0 && !kn.Dead {
				continue // a live add needs its restored boss
			}
			if c := w.restoreDungeonExtraLocked(in, kn, ki.Buggup, &nr); c != nil {
				ids[EntityID(kn.ID)] = c.ServerID
				if kn.Combat != nil {
					in.kept.pulls = append(in.kept.pulls, keptDungeonPull{c.ServerID, kn.Home, kn.Combat})
				}
			}
		}
		if !ki.Killable {
			// kept before ticket 2010: its count took every creature, those no player can kill among them, who
			// never die and so are all made again
			for _, id := range in.npcs {
				if !dungeonKillable(w.NPCs[id]) {
					in.creatures--
				}
			}
		}
		if n := w.dungeonKillableCountLocked(in); in.creatures < n {
			in.creatures = n
		}
		w.dungeons.insts[in.id] = in
		w.dungeons.next = max(w.dungeons.next, in.id)
		if ki.GukCourt || ki.GukCaster != 0 {
			w.restoreGukCourtLocked(in, ki.GukCaster)
		}
		w.restoreIcetombBodyLocked(in, ki.Icetomb, ids)
		w.bindKeptRaidLocked(in, ki, k.Captured.IsZero())
		w.spawnDungeonSceneryLocked(in, ki.Scenery, ids)
		for _, c := range ki.In {
			if w.dungeons.resumeIn == nil {
				w.dungeons.resumeIn = map[uint32]uint32{}
			}
			w.dungeons.resumeIn[c] = in.id
			r.Players++
		}
		for _, c := range ki.Visiting {
			if w.dungeons.resumeVisit == nil {
				w.dungeons.resumeVisit = map[uint32]bool{}
			}
			w.dungeons.resumeVisit[c] = true
		}
		r.Insts++
		log.Printf("Dungeons: instance %d of %s (%s's, group %d) made again: %d of %d creatures alive, %d corpses lying, %d inside",
			in.id, w.dungeons.defs[def].Name, in.ownerName, in.group, w.dungeonAliveLocked(in), in.creatures,
			len(in.npcs)-w.dungeonAliveLocked(in), len(ki.In))
	}
	w.companionOf = nil // shamans and their pets pair within each again (companion.go)
	return ids, r
}

// restoreInstOwnLocked makes again a creature a step placed in instance inst (the
// file's doc), a copy of row t: on its own spawn, under its old id when free, as
// the step made it, then given what was kept as a row's creature on its row is
// (restoreNPCLocked): where it stood at its hit points, one in a fight running back
// to where it began; one set on an NPC still standing is set on it again. False
// (not made) for a row gone or another creature's now. Must be called with the
// lock held.
func (w *World) restoreInstOwnLocked(t *NPC, kn *KeptInstNPC, inst uint32, nr *NPCsRestored) (*NPC, bool) {
	o := kn.Own
	if t == nil || t.Temporary || o.RowName != "" && !strings.EqualFold(o.RowName, t.Name) {
		log.Printf("Dungeons: %q (copy %d of row %d) placed in instance %d not made again: its row is gone or another's",
			kn.Name, kn.ID, kn.Row, inst)
		return nil, false
	}
	want := EntityID(kn.ID)
	if _, taken := w.NPCs[want]; taken {
		want = 0
	} else if _, taken := w.Players[want]; taken {
		want = 0
	}
	// as SpawnNPCCopyIn made it, on its own spawn (and its row's path) ...
	c := w.spawnCopyAsLocked(t, kn.Spawn[0], kn.Spawn[1], kn.Spawn[2], kn.Spawn[3], kn.World, want)
	if p := w.paths.byNPC[t.ServerID]; p != nil && p.World == kn.World {
		w.setPathLocked(c.ServerID, p)
	}
	c.Instance, c.stepPlaced = inst, true
	c.RespawnTime, c.RespawnMax = t.RespawnTime, t.RespawnMax
	c.Name, c.NPCType, c.EventAggro, c.NoLoot = kn.Name, o.NPCType, o.Event, o.NoLoot
	if o.Level > 0 {
		c.Level = o.Level
	}
	if o.FullHP > 0 {
		c.MaxHP = o.FullHP
	}
	c.HP = c.MaxHP
	// ... then as it was (keepnpc.go); one set on an NPC still standing is set on it again, not sent home
	k := kn.KeptNPC
	enemy := w.NPCs[EntityID(o.Enemy)]
	if kn.Combat != nil || o.Enemy == 0 || enemy == nil || enemy.Dead {
		enemy = nil
	} else {
		k.Home = nil
	}
	w.restoreDungeonNPCLocked(c, &k, kn.Combat, true, nr)
	w.restoreReserveLocked(c, o.Reserve) // the party it was kept for (reserve.go)
	if enemy != nil && !c.Dead {
		w.addThreatLocked(c, enemy.ServerID, 1)
		c.CurrentEnemy = enemy.ServerID
		w.wakeNPCLocked(c) // npcsets.go
		if o.Casts {
			c.castsAt = enemy.ServerID
		}
	}
	return c, true
}

// DungeonResumeIn is the instance a character carried through a restart stood
// in, while the sessions are being put back (false: none, or it is gone).
func (w *World) DungeonResumeIn(char uint32, world int) (uint32, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if world < 0 || world > 255 || !w.dungeonWorldLocked(uint8(world)) {
		return 0, false
	}
	id, ok := w.dungeons.resumeIn[char]
	if !ok || w.dungeons.insts[id] == nil {
		return 0, false
	}
	return id, true
}

// DungeonsResumed ends a restart's putting back (once the sessions and the
// groups are): every player standing in the dungeons is left alone dungeonsGrace
// from now, as one just moved, and an instance with someone in it was last stood
// in now. It reports how many players stand in an instance.
func (w *World) DungeonsResumed(now time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dungeons.resumeIn, w.dungeons.resumeVisit = nil, nil
	if !w.dungeons.on {
		return 0
	}
	for _, in := range w.dungeons.insts {
		w.resumeDungeonLocked(in, now)
	}
	n := 0
	for _, p := range w.Players {
		if !w.inDungeonsLocked(p) {
			continue
		}
		w.dungeons.movedAt[p.ServerID] = now
		delete(w.dungeons.badAt, p.ServerID)
		if in := w.dungeons.insts[p.Instance]; in != nil {
			in.lastIn = now
			n++
		}
	}
	return n
}

func (w *World) resumeDungeonLocked(in *dungeonInst, now time.Time) {
	k := in.kept
	if k == nil {
		return
	}
	in.kept = nil
	pause := time.Duration(0)
	if !k.captured.IsZero() {
		pause = max(0, now.Sub(k.captured))
	}
	for j := range k.state.Extras {
		w.restoreDungeonAddLocked(&k.state.Extras[j], k.ids, pause)
	}
	for _, pull := range k.pulls {
		if n := w.NPCs[pull.npc]; n != nil {
			w.restoreDungeonTemplateLocked(n, pull.combat.Fight, k.ids, pause)
		}
		w.resumeDungeonPullLocked(pull, k.ids, pause)
	}
	w.restoreKeptMythicLocked(in.enc, k.state.Mythic, k.ids, pause)
	w.resumeIcetombLocked(in, k.state.Icetomb, k.ids, pause)
	restoreKeptSkyTwins(in.skyTwins, k.state.SkyTwins, k.ids, pause)
	w.restoreGukEncountersLocked(in, k.state, k.ids, pause)
}
