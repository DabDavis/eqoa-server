package entity

import (
	"fmt"
	"log"
	"math"
	"time"

	"github.com/eqoa/server/internal/database"
)

// groundcloud.go — a cloud a creature's area burst leaves on the ground (database.AbilityCloud; work
// board #706: a burst that "leaves a red cloud on the ground that keeps hurting anyone in it").
//
// When a templated creature's cast of the cloud's spell (SpellID) lands (templateSystem), a cloud is
// laid where the creature stands then. It stays there whatever the creature does after, for its life
// (TickFor; 0: database.DefaultCloudSeconds), and every tick (Every; 0: DefaultCloudEvery) from its
// laying, the first one tick after, it hits whoever is in it:
//   - each player within Radius of its centre across, and no more than Radius above or below, that
//     the creature's area spells take (areaTakesPlayerLocked: present, in its world and instance, not
//     across the water from it, a hidden or safe player only in its fight): Damage, cut by the
//     player's resist to Resist on the creature's template's dice, at the cap down to TickAtCap (0:
//     the server's own share there), in proportion between, as a sethp's damage over time is
//     (bossDoTAtCap); then the damage formula (dmgformula.go), a 0x00DB from the creature, a line,
//     and a death at nothing. No resist named: the whole of it.
//   - each pet or mercenary of a player in it that the creature shares a place with: what its area
//     spells' hits on one do (its resist on the pet's own rules), as its burst takes them too
//     (templateAreaLocked).
//
// One who steps out takes nothing; back in, the next tick hits it again. The cloud goes when its life
// is over, or at once when its creature dies, leaves the world (a hide, a despawn) or its fight by its
// template ends (it went home, or reset: endTemplateFight), whatever is left of its life. A second
// landing of the spell while the creature's cloud of that ability is up lays it again where the
// creature stands, its life from then. Its look is Count bodies (0: one) of Model at Size standing in
// it, one at its centre and the rest on a ring at 60% of its radius: Temporary NPCs with the NPC bit,
// never a target (monkeyChannel), on no hate list, noticed by no creature, carrying no template; none
// with no Model. A keep restart drops it (a cloud lives seconds).

// groundCloud is a cloud on the ground.
type groundCloud struct {
	npc    *NPC                      // its creature
	fight  *templateFight            // its creature's fight it was laid in (its end ends the cloud)
	a      *database.TemplateAbility // its ability (the creature's template's)
	world  uint8
	inst   uint32
	x, y   float32
	z      float32
	until  time.Time
	next   time.Time
	bodies []*NPC
}

// cloudBodyRing is the share of a cloud's radius its bodies past the first stand at.
const cloudBodyRing = 0.6

// cloudsOf is the clouds a template lays (nil for none).
func (t *ClassTemplate) cloudsOf() []database.TemplateAbility {
	if t == nil {
		return nil
	}
	return t.clouds
}

// isCloud is whether the NPC is a body standing in a cloud (never a target, never a fighter).
func (n *NPC) isCloud() bool { return n != nil && n.cloud != nil }

// cloudOnLandLocked lays npc's clouds that follow the spell of c, which has just landed (the file's
// doc). Must be called with the lock held.
func (w *World) cloudOnLandLocked(c *npcCast, now time.Time) {
	npc := c.npc
	cs := npc.tmpl.cloudsOf()
	for i := range cs {
		if cs[i].SpellID != c.spell.SpellID || npc.Dead || w.NPCs[npc.ServerID] != npc {
			continue
		}
		w.layCloudLocked(npc, &cs[i], now)
	}
}

// layCloudLocked lays npc's cloud a where npc stands now, in place of one of the same it has up.
// Must be called with the lock held.
func (w *World) layCloudLocked(npc *NPC, a *database.TemplateAbility, now time.Time) *groundCloud {
	for _, g := range w.clouds {
		if g.npc == npc && g.a.SpellID == a.SpellID && g.a.Name == a.Name && g.a.Radius == a.Radius {
			w.cloudGoesLocked(g, "laid again")
			break
		}
	}
	g := &groundCloud{npc: npc, fight: npc.tfight, a: a, world: npc.World, inst: npc.Instance, x: npc.X, y: npc.Y, z: npc.Z,
		until: now.Add(time.Duration(a.CloudSecondsOr() * float64(time.Second))),
		next:  now.Add(time.Duration(a.CloudEveryOr() * float64(time.Second)))}
	if a.Model != 0 {
		count := max(a.Count, 1)
		for k := 0; k < count; k++ {
			x, z := g.x, g.z
			if k > 0 {
				ang := 2 * math.Pi * float64(k-1) / float64(count-1)
				r := float64(a.Radius) * cloudBodyRing
				x, z = g.x+float32(r*math.Cos(ang)), g.z+float32(r*math.Sin(ang))
			}
			g.bodies = append(g.bodies, w.cloudBodyLocked(g, x, z))
		}
	}
	w.clouds = append(w.clouds, g)
	log.Printf("Cloud: %s lays %q at (%.1f, %.1f, %.1f) in world %d: %d a tick (%s, %d at the cap) every %.1f s in %.0f for %.0f s, %d bodies",
		npc.Name, cloudName(a), g.x, g.y, g.z, g.world, a.Damage, a.Resist, a.TickAtCap, a.CloudEveryOr(), a.Radius, a.CloudSecondsOr(), len(g.bodies))
	return g
}

// cloudName is what a cloud's lines call it.
func cloudName(a *database.TemplateAbility) string {
	if a.Name != "" {
		return a.Name
	}
	return database.DefaultCloudName
}

// cloudBodyLocked stands one of g's bodies at (x, z), at the cloud's height. Must be called with the
// lock held.
func (w *World) cloudBodyLocked(g *groundCloud, x, z float32) *NPC {
	a := g.a
	size := float32(a.Size)
	if size <= 0 {
		size = 1
	}
	n := &NPC{ServerID: w.allocFreeIDLocked(), Name: cloudName(a), World: g.world, Instance: g.inst, Level: g.npc.Level,
		ModelID: int64(int32(a.Model)), Size: NPCSize(size), NPCType: 0x80, Faction: FactionFriendly, Temporary: true,
		RespawnTime: petCorpseTime, CorpseDecay: petCorpseTime, MaxHP: 1, HP: 1, noHeal: true, cloud: g}
	n.X, n.Y, n.Z = x, g.y, z
	n.SpawnX, n.SpawnY, n.SpawnZ = n.X, n.Y, n.Z
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	return n
}

// cloudGoesLocked takes cloud g out of the world: its bodies at once, no corpse. Must be called with
// the lock held.
func (w *World) cloudGoesLocked(g *groundCloud, why string) {
	for i, o := range w.clouds {
		if o == g {
			w.clouds = append(w.clouds[:i:i], w.clouds[i+1:]...)
			break
		}
	}
	for _, b := range g.bodies {
		if w.NPCs[b.ServerID] == b {
			w.removeNPCLocked(b)
		}
		b.Dead = true
	}
	g.bodies = nil
	log.Printf("Cloud: %s's %q goes (%s)", g.npc.Name, cloudName(g.a), why)
}

// cloudEndLocked is why cloud g ends now by its creature, "" while it stays. Must be called with the
// lock held.
func (w *World) cloudEndLocked(g *groundCloud, now time.Time) string {
	npc := g.npc
	switch {
	case npc.Dead:
		return "its creature died"
	case w.NPCs[npc.ServerID] != npc || npc.hiddenAt(now):
		return "its creature left the world"
	case npc.tfight != g.fight:
		return "its creature's fight ended"
	}
	return ""
}

// groundCloudSystem ends the clouds whose creature is over, ticks the ones due (a tick at its life's
// last moment too: a life of 15 s at 2.5 s is six ticks) and ends the ones whose life is over (the
// file's doc). Every tick; must be called with the lock held.
func (w *World) groundCloudSystem(now time.Time) {
	if len(w.clouds) == 0 {
		return
	}
	for _, g := range append([]*groundCloud(nil), w.clouds...) {
		if why := w.cloudEndLocked(g, now); why != "" {
			w.cloudGoesLocked(g, why)
			continue
		}
		for !now.Before(g.next) && !g.until.Before(g.next) {
			g.next = g.next.Add(time.Duration(g.a.CloudEveryOr() * float64(time.Second)))
			w.cloudTickLocked(g, now)
		}
		if !now.Before(g.until) {
			w.cloudGoesLocked(g, "its time is over")
		}
	}
}

// inCloud is whether (x, y, z) stands in cloud g: within its radius across, and as far up or down.
func (g *groundCloud) inCloud(x, y, z float32) bool {
	r := float32(g.a.Radius)
	if dy := y - g.y; dy > r || dy < -r {
		return false
	}
	return distXZ(x, z, g.x, g.z) <= r
}

// cloudTickLocked is one tick of cloud g on everyone in it (the file's doc). Must be called with the
// lock held.
func (w *World) cloudTickLocked(g *groundCloud, now time.Time) {
	npc, a := g.npc, g.a
	name := cloudName(a)
	resist := shieldResistStat(a.Resist)
	atCap := bossDoTAtCap(&database.TemplateAbility{Tick: a.Damage, TickAtCap: a.TickAtCap})
	for _, p := range w.Players {
		if p.World != g.world || p.IsDead() || p.HP <= 0 || p.respawnPending() ||
			!g.inCloud(p.X, p.Y, p.Z) || !w.areaTakesPlayerLocked(npc, p) {
			continue
		}
		res := elemResult{Taken: a.Damage, Real: float64(a.Damage), How: ResistFailed}
		if resist != StatNone {
			res = resolvePlayerElemental(playerElem{d0: a.Damage, resist: p.StatNow(resist), tmpl: npc.tmpl, atCap: atCap})
		}
		taken := w.formulaDamage(res.Taken, dmgIn{src: srcNPC, kind: dkDoT, an: npc, dp: p, raw: a.Damage, resist: resist}) // dmgformula.go
		w.damagePlayerFromNPCLocked(npc, p, taken)
		p.StatsDirty = true
		p.LastCombatTime = now
		w.breakInvisLocked(p, "a hit") // invis.go
		sess := w.findSessionByEntityIDLocked(p.ServerID)
		if sess != nil {
			from := w.objectIDForEntityLocked(sess, npc.ServerID)
			if from == 0 {
				from = sess.PlayerObjectID()
			}
			w.sendDamageIndication(sess, from, -taken, sess.PlayerObjectID(), 0)
			line := fmt.Sprintf("%s's %s hits you for %d.", npc.Name, name, taken)
			if resist != StatNone {
				line = fmt.Sprintf("%s's %s hits you for %d (%s).", npc.Name, name, taken, resistWords(res.Share, res.How))
			}
			w.sendChatToSession(sess, line)
		}
		log.Printf("Cloud: %s's %q hits %s for %d of %d (resist %.0f%%; HP %d/%d)", npc.Name, name, p.Name, taken, a.Damage,
			res.Share*100, p.HP, p.MaxHPNow())
		if p.HP <= 0 {
			w.playerDiedLocked(sess, p, now)
			if p.IsDead() {
				w.killedPlayerLocked(npc, p)
			}
		}
	}
	for _, pet := range w.ownedLocked() { // npcfind.go
		if pet.Dead || pet.World != g.world || !w.npcsShareLocked(pet, npc) || !g.inCloud(pet.X, pet.Y, pet.Z) {
			continue
		}
		hit := a.Damage
		if resist != StatNone {
			hit, _ = pet.petElementalHit(resist, hit, now, 1)
		}
		if hit <= 0 {
			continue
		}
		pet.HP = w.dpsTakeHPLocked(pet, hit)
		pet.LastCombatTime = now
		log.Printf("Cloud: %s's %q hits the pet %q for %d (HP %d/%d)", npc.Name, name, pet.Name, hit, pet.HP, pet.MaxHP)
		if pet.HP == 0 {
			w.killNPC(pet)
			w.dropAggroLocked(pet.ServerID)
		}
	}
}
