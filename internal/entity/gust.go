package entity

import (
	"log"
	"time"

	"github.com/eqoa/server/internal/session"
)

// gust.go — the Gust (jib's board #435, owner-approved: Heirloom petitions 3493 and 3504):
// "Binding an Elemental" (quests 101223, 101224) ends in a weapon an air elemental is bound
// in ("An air elemental, bound in a simple weapon... When it strikes, the Gust comes"), the
// Ultimate Windblade, Windmace and Rod. Their proc (ProcGuardian, weaponProcsByName) calls
// Gust, a level 55 air elemental guardian: Cryptic Souls' "A Book of Qeynos" has it nuke for
// about 250, hit four times for 25-100 each, then die; jibrish's chance, "low" (a low-DEX
// tank's guess of about 1 in 50 strikes): 2% a landed hit at any DEX.
//
// Gust is a Temporary NPC beside the creature the weapon struck (the air elemental's body,
// NPC "Air Elemental"), never owned, on no hate list and never a target (the NPC bit, as a
// familiar's): it is the weapon's, so what it does is its wielder's, a proc's figures (0x00DB
// numberProc), its hate and a kill the wielder's (spellHitLocked). At once its nuke
// (gustNuke, resisted as the proc is: the least, gustNuke's GustHitFrom, when the creature
// resists it), then gustHits hits of GustHitFrom-GustHitTo every gustEvery; after the last, or
// once its creature is dead or gone, its wielder dead, gone or in another world, it goes
// (out of the world: it "dies"). One Gust a wielder at a time: a proc while one is out does
// nothing more. Not kept over a logout or a keep restart. Ours: its place, its pace, the
// resist and the one-at-a-time.

// The Gust's figures.
const (
	GustLevel          = 55
	GustNuke           = 250
	GustHitFrom        = 25
	GustHitTo          = 100
	gustHits           = 4
	gustEvery          = 1500 * time.Millisecond
	GustBody    uint32 = 3055564833 // the air elemental's (the NPC "Air Elemental")
	gustName           = "Gust"
	// HowlerBody is the arctic wolf's white body (the NPCs "arctic wolf", "arctic wolf cub"),
	// the Spear of the White Howler's The Howler (weaponProcsByName)
	HowlerBody uint32 = 4064235900
)

// guardDef is a guardian's name, body, level and hits: its weapon's own (WeaponProc.GuardName),
// else the Gust's.
type guardDef struct {
	name                  string
	body                  uint32
	level, hits, from, to int
}

func (wp *WeaponProc) guard() guardDef {
	if wp.GuardName == "" {
		return guardDef{gustName, GustBody, GustLevel, gustHits, GustHitFrom, GustHitTo}
	}
	g := guardDef{wp.GuardName, wp.Body, wp.GuardLevel, wp.GuardHits, wp.GuardHitFrom, wp.GuardHitTo}
	if g.body == 0 {
		g.body = GustBody
	}
	if g.to < g.from {
		g.to = g.from
	}
	return g
}

// gustState is a wielder's Gust out: its NPC, the creature it strikes, the hits left and
// when the next lands.
type gustState struct {
	owner  *Player
	npc    *NPC
	target EntityID
	left   int
	next   time.Time
	// name, from and to are its own name and hits (guardDef)
	name     string
	from, to int
}

// guardianProcLocked calls the wielder's Gust on npc (the file's doc), unless one is out.
// It reports a kill. Must be called with the lock held.
func (w *World) guardianProcLocked(sess *session.Session, p *Player, wp *WeaponProc, npc *NPC, now time.Time) bool {
	if w.gusts[p.ServerID] != nil {
		return false
	}
	gd := wp.guard()
	id := w.allocFreeIDLocked()
	n := &NPC{ServerID: id, Name: gd.name, World: npc.World, Level: gd.level, ModelID: int64(gd.body), Size: 1,
		NPCType: 0x80, Faction: FactionFriendly, Temporary: true, RespawnTime: petCorpseTime, CorpseDecay: petCorpseTime,
		MaxHP: 1000, HP: 1000, Race: "0"}
	// beside the creature, on the wielder's side of it
	dx, dz := p.X-npc.X, p.Z-npc.Z
	if d := distXZ(p.X, p.Z, npc.X, npc.Z); d > 0.01 {
		dx, dz = dx/d*2, dz/d*2
	} else {
		dx, dz = 2, 0
	}
	n.X, n.Y, n.Z = npc.X+dx, npc.Y, npc.Z+dz
	n.Facing = headingTo(npc.X-n.X, npc.Z-n.Z)
	n.SpawnX, n.SpawnY, n.SpawnZ, n.SpawnFacing = n.X, n.Y, n.Z, n.Facing
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	if w.gusts == nil {
		w.gusts = make(map[EntityID]*gustState)
	}
	g := &gustState{owner: p, npc: n, target: npc.ServerID, left: gd.hits, next: now.Add(gustEvery), name: gd.name, from: gd.from, to: gd.to}
	w.gusts[p.ServerID] = g
	nuke := wp.Damage
	if nuke <= 0 { // no first strike: it only hits (the Howler's bites)
		log.Printf("Proc: %s's %q calls %s (id %d) on %s", p.Name, wp.Item, gd.name, id, npc.Name)
		return false
	}
	if npc.Dummy == NotDummy && procIntn(100) < npcSpellResistPct(p.Level, npc, wp.Resist, now) {
		nuke = gd.from
		log.Printf("Proc: %s's %q: its %s's nuke resisted by %s: %d", p.Name, wp.Item, gd.name, npc.Name, nuke)
	}
	w.broadcastNPCCastLocked(n, npc.ServerID, 0, wp.FX)
	log.Printf("Proc: %s's %q calls %s (id %d) on %s: its nuke %d", p.Name, wp.Item, gd.name, id, npc.Name, nuke)
	killed := w.spellHitLocked(p, sess, npc, nuke, numberProc)
	if killed || npc.Dead {
		w.gustGoLocked(p.ServerID, g)
	}
	return killed
}

// gustGoLocked takes the wielder's Gust out of the world. Must be called with the lock held.
func (w *World) gustGoLocked(owner EntityID, g *gustState) {
	if w.gusts[owner] == g {
		delete(w.gusts, owner)
	}
	if w.NPCs[g.npc.ServerID] == g.npc {
		w.removeNPCLocked(g.npc)
	}
	g.npc.Dead = true
}

// gustSystem lands each Gust's hits and sends it off after its last (the file's doc). Every
// tick; must be called with the lock held.
func (w *World) gustSystem(now time.Time) {
	for id, g := range w.gusts {
		p := g.owner
		t := w.NPCs[g.target]
		if w.Players[id] != p || p.IsDead() || t == nil || t.Dead || t.World != g.npc.World || p.World != g.npc.World {
			w.gustGoLocked(id, g)
			continue
		}
		if now.Before(g.next) {
			continue
		}
		g.left--
		g.next = now.Add(gustEvery)
		n := g.from + procIntn(g.to-g.from+1)
		g.npc.Facing = headingTo(t.X-g.npc.X, t.Z-g.npc.Z)
		w.broadcastNPCCastLocked(g.npc, t.ServerID, 0, fxDamage)
		log.Printf("Proc: %s's %s hits %s for %d (%d left)", p.Name, g.name, t.Name, n, g.left)
		killed := w.spellHitLocked(p, w.findSessionByEntityIDLocked(id), t, n, numberProc)
		if killed || t.Dead || g.left <= 0 {
			w.gustGoLocked(id, g)
		}
	}
}

// gustLeavingLocked is the wielder leaving the world: its Gust goes. Must be called with the
// lock held.
func (w *World) gustLeavingLocked(p *Player) {
	if g := w.gusts[p.ServerID]; g != nil && g.owner == p {
		w.gustGoLocked(p.ServerID, g)
	}
}
