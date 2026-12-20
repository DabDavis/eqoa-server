package entity

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/session"
)

// familiar.go — familiars: a follower an item calls, which neither fights nor
// is fought and does one thing of its own (a GM's petition 1445,
// 2026-11-10: "On the genie heirloom vendor add a familiar pet people can buy.
// They can resummon the pet as much as they want, its a 2 second cast time on
// item use, however they can only have 1 familiar at a time. Familiars do not
// attack, and usually only sit there and do nothing even if attacked unless we
// program them otherwise. This particular one should share a model with the
// gnome tinker pet. He should be called "Healbot". He is immune to all
// resists, regens 2k health a tick. Does not generate agro or attack. All he
// does is when the player who summoned him falls below 75% health, he will
// cast an instant cast 600 hp heal. He will do this every 6 seconds until the
// player is above 75% health, depops when player dies or when dismissed. This
// pet will not heal the player if pvp flagged, or in a duel. Pet should have
// 100k health.").
//
// A familiar is data (table familiars, database/familiars.go: FamiliarDef):
// the item that calls it, its name, body and size, its hit points and what it
// regenerates each regen tick, the item's cast and visual, and its act: a heal
// of its owner of so much, below so much of its owner's hit points, at most so
// often (0: it does nothing). Healbot is the first row (tools/seed_familiars.py:
// the Invention's clockwork gnome, 0xFBABEB00, the gnome's tinker pet).
//
// The item's Use (handlers/familiar.go) is a cast through the World's own
// casting (CastSpell.Familiar, as the Rock of Freeport's travel): its cast
// time and visual to all who see its caster, no lockout and no 0x00CD (no
// ability of the book), landing castLand after its cast time with the
// familiar beside its caster, in place of one already out: one familiar a
// player, beside its pet and its merc. It follows its owner as a pet does and
// comes along through a teleport (never into capture the flag's arena: it
// waits outside, ctfaway.go), goes when its owner dies, logs out (not kept
// over a logout: the item calls it again) or dismisses it (/familiar dismiss,
// or Dismiss Pet: below), and is carried through a keep restart.
//
// It is on its owner's pet bar while the owner has no pet (jibrish,
// 2026-11-21: "add a way to dismiss healbot on heirloom, bind it to dismiss
// pet"): CLIENT sends a pet command (0x0041) only with m_petId set (word 1021
// otherwise, never sent), so the familiar is told as the pet (0x007E) whenever
// no pet is out (familiarBarLocked), and PetCommand takes a command with no pet
// as the familiar's: Dismiss Pet (5) sends it away, every other is answered
// that it does not fight. A pet's 0x007E takes the bar from it (a summoning, a
// charm), and once the pet goes (its 0x007F) the familiar is told again; it
// goes off the bar (0x007F) when it goes. It stays no pet: not on w.pets, so a
// summoning, a charm and a pet's spell go as with none out (the genie's rule,
// genie.go).
//
// It is never fought: an NPC with the NPC bit (npc flags 0x80, as the genie's,
// never owned) is no player's or pet's to attack, no guard's, no area spell's
// of a player or a creature (theirs reach players and pets alone), and nothing
// puts it on a creature's hate list (addThreatLocked refuses it: its heals add
// none, it never hits), so no creature takes it on and nothing harmful lands
// on it: that is the petition's "immune to all resists". It never attacks.
// Its heal is instant (no cast, no 0x00B1 time): its owner, below its
// HealBelow percent and in its reach, not flagged for PvP, in no duel and not
// in Mr. Moogie's challenge (ownfight.go), is
// healed its figure (at most what is missing), told as a heal from the
// familiar (0x00DB, a pet's figure: numbertags.go), and the next is HealEvery
// later at the soonest; at or above the percent it heals nothing.

// FamiliarDef is a familiar as table familiars has it.
type FamiliarDef struct {
	Item  int // the item record whose Use calls it
	Name  string
	Model uint32
	Size  float32
	HP    int
	// Regen is the hit points it regenerates each regen tick (RegenInterval),
	// in a fight or out of one
	Regen int
	// Cast is the item's cast and CastFX its visual (0: a buff's stand-in)
	Cast   time.Duration
	CastFX uint32
	// Heal is its heal on its owner (0: it heals nothing), HealBelow the
	// percent of its owner's hit points below which it heals, HealEvery the
	// least time between two heals and HealFX its visual (0: a heal's)
	Heal      int
	HealBelow int
	HealEvery time.Duration
	HealFX    uint32
	// ShowsInfo is whether a talk to it shows its level and its Class (its
	// name's npcclass row, Heirloom petition 3685: Mini Metal Moogie); false,
	// a talk shows nothing, as before
	ShowsInfo bool
	Class     int
	// Gift is a buff it keeps on its owner while it is out (table familiars'
	// gift, nil none): landed as it comes, landed again when it is off its
	// owner (familiarGiftEvery at the soonest), taken off as it goes, and never
	// kept over a logout (a pet's WhileOut buff's petBound). Heirloom petition
	// 5022: the Thexian Bonewing's, which as a pet took its owner's pet's place.
	Gift *CastSpell
}

// familiarGiftEvery is the least time between two landings of a familiar's
// gift on its owner (a lapsed or dispelled one comes again), as a pet's
// owner buff waits its next ability turn (ours).
const familiarGiftEvery = 6 * time.Second

// familiarState is one familiar, kept by its owner's id.
type familiarState struct {
	owner     *Player
	npc       *NPC
	def       FamiliarDef
	nextHeal  time.Time
	last      time.Time
	noCollide bool
	// showsInfo is whether a talk to it is answered with its level and class
	// (FamiliarShowsInfo; FamiliarDef.ShowsInfo)
	showsInfo bool
	// told is the object id its owner's client was told as its pet (0x007E:
	// familiarBarLocked), 0 none: a pet's on the bar, or not yet
	told uint32
	// petOut is whether its owner had a pet out at its last look, and barFrom
	// when it may take the bar again once that pet went (familiarBarGrace)
	petOut  bool
	barFrom time.Time
	// nextGift is when its gift may land on its owner again (familiarGiftEvery)
	nextGift time.Time
}

// familiarBarGrace is how long the familiar keeps off its owner's pet bar
// after a pet goes (Heirloom petition 2791: "Healbot interferes with the auto
// cast of a pet when it dies. I believe the game thinks the healbot is a pet
// and won't recast the real pet automatically"): a client sees a pet by its
// pet bar (vanilla's auto-cast summons one when m_petId is clear), and Healbot
// told as the pet the moment the pet died filled it again. In this time the
// auto-cast's summoning lands (a pet's 0x007E takes the bar); with none, the
// familiar takes it after. Ours.
const familiarBarGrace = 30 * time.Second

// The familiar's answers to a pet command (ours).
const (
	familiarDismissed = "You dismiss %s."
	familiarNoFight   = "%s does not fight."
)

// familiarCastID is a familiar item's cast's id: no spell's, no effect's (the
// Rock of Freeport's cast is -1005).
const familiarCastID = -1006

// familiarNoCollideID is a familiar's entry on its owner's non-collide list,
// after the pet's and the merc's.
const familiarNoCollideID uint32 = petNoCollideID + 2

// familiarReach is how far from its owner a familiar's heal reaches (its
// owner is petLost away at most before it is put beside it again).
const familiarReach float32 = 30

// FamiliarCast is the cast an item of a familiar's begins (its Use): its
// cast time and visual on its caster alone, the familiar called as it lands.
func FamiliarCast(d FamiliarDef) CastSpell {
	fx := d.CastFX
	if fx == 0 {
		fx = fxBuff
	}
	def := d
	return CastSpell{SpellID: familiarCastID, Name: d.Name, CastTime: d.Cast, FX: fx, Familiar: &def}
}

// isFamiliarIDLocked reports a familiar's entity id, or a monkey's
// (monkeys.go), neither of which draws hate (addThreatLocked's refusal).
// Must be called with the lock held.
func (w *World) isFamiliarIDLocked(id EntityID) bool {
	if len(w.familiars) == 0 && len(w.monkeys) == 0 && len(w.plushies) == 0 && len(w.totems) == 0 && len(w.clouds) == 0 {
		return false
	}
	n := w.NPCs[id]
	return n.isFamiliar() || n.isMonkey() || n.isTotem() || n.isCloud()
}

// summonFamiliarLocked is a familiar item's cast landing: the familiar beside
// its caster, in place of any it has out. sess is the caster's, or nil. Must
// be called with the lock held.
func (w *World) summonFamiliarLocked(p *Player, sess *session.Session, d *FamiliarDef, now time.Time) {
	if p.IsDead() || p.respawnPending() {
		return
	}
	if w.ctfKeepsOutLocked(p) {
		w.ctfFamiliarWaitsLocked(p, sess, *d, 1) // not in the arena: it comes when its owner leaves (ctfaway.go)
		return
	}
	if old := w.familiars[p.ServerID]; old != nil {
		w.familiarGoesLocked(old, sess)
	}
	id := w.allocFreeIDLocked()
	n := &NPC{ServerID: id, Name: d.Name, World: p.World, Level: p.Level, ModelID: int64(d.Model), Size: NPCSize(d.Size),
		NPCType: 0x80, Faction: FactionFriendly, Temporary: true, RespawnTime: petCorpseTime, CorpseDecay: petCorpseTime,
		MaxHP: max(d.HP, 1), HP: max(d.HP, 1)}
	n.X, n.Y, n.Z = w.followPlaceLocked(n, p, slotFamiliar)
	n.Facing = headingTo(p.X-n.X, p.Z-n.Z)
	n.SpawnX, n.SpawnY, n.SpawnZ, n.SpawnFacing = n.X, n.Y, n.Z, n.Facing
	fs := &familiarState{owner: p, npc: n, def: *d, last: now}
	if d.ShowsInfo {
		n.Class, fs.showsInfo = d.Class, true // its level and class to a talk (FamiliarShowsInfo)
	}
	n.familiar = fs
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	if w.familiars == nil {
		w.familiars = make(map[EntityID]*familiarState)
	}
	w.familiars[p.ServerID] = fs
	w.familiarTellLocked(fs, sess)
	w.familiarBarLocked(fs, sess, now)
	w.familiarGiftLocked(fs, sess, now)
	log.Printf("Familiar: %s calls %q (body %#x, size %.2f): %d HP, %d a tick, heals %d below %d%% every %v",
		p.Name, n.Name, d.Model, n.Size, n.MaxHP, d.Regen, d.Heal, d.HealBelow, d.HealEvery)
}

// RestoreFamiliar calls the session's player's familiar back with no cast (a
// keep restart carrying it: keepmerc.go), its hit points' share kept. It
// reports false with no player in the world.
func (w *World) RestoreFamiliar(sess *session.Session, d FamiliarDef, hpShare float64, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() || p.respawnPending() {
		return false
	}
	if w.ctfKeepsOutLocked(p) {
		w.ctfFamiliarWaitsLocked(p, sess, d, hpShare) // it waits outside the arena (ctfaway.go)
		return false
	}
	w.summonFamiliarLocked(p, nil, &d, now)
	fs := w.familiars[p.ServerID]
	if fs == nil {
		return false
	}
	fs.npc.HP = keptShare(hpShare, fs.npc.MaxHP)
	return true
}

// familiarGoesLocked takes the familiar out of the world at once, off its
// owner's pet bar when it is there (0x007F; never a pet's) and off its
// non-collide list (sess, the owner's, or nil). Must be called with the lock
// held.
func (w *World) familiarGoesLocked(fs *familiarState, sess *session.Session) {
	n := fs.npc
	if w.familiars[fs.owner.ServerID] == fs {
		delete(w.familiars, fs.owner.ServerID)
	}
	if sess != nil && fs.told != 0 && w.pets[fs.owner.ServerID] == nil && w.newestTotemLocked(fs.owner) == nil {
		sendClearPet(sess)
	}
	fs.told = 0
	if g := fs.def.Gift; g != nil && w.removeEffectLocked(fs.owner, g.SpellID) {
		log.Printf("Familiar: %s's %q goes, and its %q with it", fs.owner.Name, n.Name, g.Name)
	}
	if sess != nil && fs.noCollide {
		sendNoCollideRemove(sess, familiarNoCollideID)
	}
	if w.NPCs[n.ServerID] == n {
		w.removeNPCLocked(n)
	}
	n.Dead = true
	log.Printf("Familiar: %s's %q goes", fs.owner.Name, n.Name)
}

// familiarTellLocked puts the familiar on its owner's non-collide list once,
// as a pet's (0x1003).
func (w *World) familiarTellLocked(fs *familiarState, sess *session.Session) {
	if sess == nil || fs.noCollide {
		return
	}
	sendNoCollideAdd(sess, fs.npc.Name, familiarNoCollideID)
	fs.noCollide = true
}

// familiarBarLocked puts the familiar on its owner's pet bar (0x007E) while
// the owner has no pet, so that CLIENT's pet commands reach it (the file's
// doc): told again when its id changed (a MemoryDump or a new login cleared
// it: PetDumped, takeover.go; a pet's 0x007E took the bar), on one of the
// session's entity slots first if it is not on one, as a pet's
// (announcePetLocked). With a pet out (one on w.pets, alive or not yet taken
// away: its own 0x007E and 0x007F are the bar's) it tells nothing and marks
// itself off the bar. Must be called with the lock held.
func (w *World) familiarBarLocked(fs *familiarState, sess *session.Session, now time.Time) {
	if w.pets[fs.owner.ServerID] != nil || w.newestTotemLocked(fs.owner) != nil {
		// a pet, else a totem, holds the bar (totem.go: the owner's order)
		fs.told, fs.petOut = 0, true
		return
	}
	if fs.petOut { // the pet went: the bar stays clear a while (familiarBarGrace)
		fs.petOut, fs.barFrom = false, now.Add(familiarBarGrace)
	}
	if sess == nil || now.Before(fs.barFrom) {
		return
	}
	id := w.objectIDForEntityLocked(sess, fs.npc.ServerID)
	if id == 0 {
		id = w.pinPetChannelLocked(sess, fs.npc)
	}
	if id != 0 && id != fs.told {
		sendSetPet(sess, id)
		fs.told = id
	}
}

// familiarOnBarLocked is p's familiar when its client has it as its pet
// (familiarBarLocked), nil otherwise. Must be called with the lock held.
func (w *World) familiarOnBarLocked(p *Player) *familiarState {
	fs := w.familiars[p.idOrZero()]
	if p == nil || fs == nil || fs.owner != p || fs.told == 0 || fs.npc.Dead {
		return nil
	}
	return fs
}

// familiarCommandLocked is a pet command (0x0041) to the familiar on its
// owner's pet bar: Dismiss Pet (5) sends it away, as /familiar dismiss; 0 and
// 6 are no command; any other (a stance, back off, attack) is answered that
// it does not fight. Must be called with the lock held.
func (w *World) familiarCommandLocked(fs *familiarState, sess *session.Session, cmd byte) {
	switch cmd {
	case 0, 6:
	case petCmdDismiss:
		name := fs.npc.Name
		w.familiarGoesLocked(fs, sess)
		w.sendChatToSession(sess, fmt.Sprintf(familiarDismissed, name))
	default:
		w.sendChatToSession(sess, fmt.Sprintf(familiarNoFight, fs.npc.Name))
	}
}

// DismissFamiliar sends the session's player's familiar away. It reports its
// name, false for none out.
func (w *World) DismissFamiliar(sess *session.Session) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	fs := w.familiars[p.idOrZero()]
	if p == nil {
		return "", false
	}
	if fs == nil || fs.owner != p {
		return w.ctfDismissAwayLocked(p, 0, false) // one waiting outside the arena (ctfaway.go)
	}
	name := fs.npc.Name
	w.familiarGoesLocked(fs, sess)
	return name, true
}

// FamiliarOf is the session's player's familiar's name and item, false for
// none out.
func (w *World) FamiliarOf(sess *session.Session) (name string, item int, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	fs := w.familiars[p.idOrZero()]
	if p == nil || fs == nil || fs.owner != p {
		return "", 0, false
	}
	return fs.npc.Name, fs.def.Item, true
}

// familiarLeavingLocked is the owner leaving the world: its familiar goes
// (not kept over a logout). Must be called with the lock held.
func (w *World) familiarLeavingLocked(p *Player) {
	if fs := w.familiars[p.ServerID]; fs != nil && fs.owner == p {
		w.familiarGoesLocked(fs, nil)
	}
}

// familiarSystem moves every familiar with its owner, regenerates it and does
// its act; a familiar whose owner is gone or dead goes. Every tick; must be
// called with the lock held.
func (w *World) familiarSystem(now time.Time) {
	if len(w.familiars) == 0 {
		return
	}
	regen := w.TickCount%uint64(RegenInterval/(100*time.Millisecond)) == 0
	for id, fs := range w.familiars {
		owner, n := fs.owner, fs.npc
		if w.Players[id] != owner || w.NPCs[n.ServerID] != n {
			w.familiarGoesLocked(fs, nil) // its owner logged out or in again, or a GM took it
			continue
		}
		sess := w.findSessionByEntityIDLocked(id)
		if owner.IsDead() || owner.respawnPending() || n.Dead {
			w.familiarGoesLocked(fs, sess) // the petition's "depops when player dies"
			continue
		}
		if w.ctfKeepsOutLocked(owner) {
			w.ctfSendAwayLocked(owner, now) // its owner in the arena: it waits outside (ctfaway.go)
			continue
		}
		dt := float32(now.Sub(fs.last).Seconds())
		fs.last = now
		dt = min(max(dt, 0), 0.5)
		if regen && fs.def.Regen > 0 && n.HP < n.MaxHP {
			n.HP = min(n.HP+fs.def.Regen, n.MaxHP)
		}
		if n.World != owner.World || distXZ(n.X, n.Z, owner.X, owner.Z) > petLost {
			oldX, oldZ := n.X, n.Z
			n.World = owner.World
			n.X, n.Y, n.Z = w.followPlaceLocked(n, owner, slotFamiliar)
			n.stopMoving()
			w.SpatialIndex.Update(n.ServerID, oldX, oldZ, n.X, n.Z)
		} else {
			w.followLocked(n, owner, slotFamiliar, dt, now)
		}
		n.Level = owner.Level
		w.familiarActLocked(fs, sess, now)
		w.familiarGiftLocked(fs, sess, now)
		w.familiarTellLocked(fs, sess)
		w.familiarBarLocked(fs, sess, now)
	}
}

// familiarGiftLocked lands the familiar's gift (FamiliarDef.Gift) on its
// owner when it is not on it, at most every familiarGiftEvery, as a pet's
// buff of its owner lands (pettemplate.go: its figures the pet's), bound to
// the familiar: it goes as the familiar goes (familiarGoesLocked) and is never
// kept over a logout. sess is the owner's, or nil. Must be called with the
// lock held.
func (w *World) familiarGiftLocked(fs *familiarState, sess *session.Session, now time.Time) {
	g, o := fs.def.Gift, fs.owner
	if g == nil || o.IsDead() || now.Before(fs.nextGift) || buffOn(o.Effects, g) {
		return
	}
	fs.nextGift = now.Add(familiarGiftEvery)
	cs := &castState{spell: *g, caster: o.ServerID, targets: []EntityID{o.ServerID}}
	cs.spell.figures = figuresPet
	w.landOnPlayerLocked(cs, o, sess, o, now)
	for _, e := range o.Effects {
		if e.SpellID == g.SpellID {
			e.petBound = true
		}
	}
	log.Printf("Familiar: %s's %q gives its owner %q", o.Name, fs.npc.Name, g.Name)
}

// familiarActLocked is the familiar's heal of its owner, when one is due (the
// file's doc). Must be called with the lock held.
func (w *World) familiarActLocked(fs *familiarState, sess *session.Session, now time.Time) {
	d, o, n := &fs.def, fs.owner, fs.npc
	if d.Heal <= 0 || now.Before(fs.nextHeal) {
		return
	}
	top := o.MaxHPNow()
	if top <= 0 || o.HP <= 0 || o.HP*100 >= top*d.HealBelow {
		return
	}
	if w.ownFightLocked(o) {
		return // no help in a fight that is its owner's alone (ownfight.go)
	}
	if n.World != o.World || dist3(n.X, n.Y, n.Z, o.X, o.Y, o.Z) > familiarReach {
		return
	}
	if !w.npcSeesLocked(n, o.World, o.X, o.Y, o.Z) {
		return // out of its sight: it waits, due (sight.go)
	}
	heal := min(d.Heal, top-o.HP)
	o.HP += heal
	o.StatsDirty = true
	fs.nextHeal = now.Add(d.HealEvery)
	fx := d.HealFX
	if fx == 0 {
		fx = fxHeal
	}
	w.broadcastNPCCastLocked(n, o.ServerID, 0, fx)
	if sess != nil {
		if fid := w.objectIDForEntityLocked(sess, n.ServerID); fid != 0 {
			w.dpsWorthLocked(heal, func() { w.sendDamageIndication(sess, fid, d.Heal, sess.PlayerObjectID(), numberHeal.byPet()) }) // whole: what it was worth (cast.go's healLocked, petition 2016); the meter's (dpsheal.go)
		}
	}
	log.Printf("Familiar: %s's %q heals it for %d (HP %d/%d)", o.Name, n.Name, heal, o.HP, top)
}

// FamiliarLine is a familiar's figures for a line (the handlers' /familiar).
func FamiliarLine(d FamiliarDef) string {
	if d.Gift != nil && d.Heal <= 0 {
		return fmt.Sprintf("%s gives you %s while it is out.", d.Name, d.Gift.Name)
	}
	if d.Heal <= 0 {
		return fmt.Sprintf("%s follows you and does nothing else.", d.Name)
	}
	return fmt.Sprintf("%s heals you %d whenever you are below %d%% of your hit points, every %v at most.", d.Name, d.Heal, d.HealBelow,
		d.HealEvery.Round(time.Second))
}

// FamiliarShowsInfo reports a familiar whose level and class a talk to it is
// answered with, as a monster's name and level are (handlers' mobinfo.go): one
// its definition gives a class (FamiliarDef.ShowsInfo, the data's switch: a
// familiar with none shows nothing, as before). Its level is its owner's.
func (n *NPC) FamiliarShowsInfo() bool {
	return n.isFamiliar() && n.familiar.showsInfo
}
