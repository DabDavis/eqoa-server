package entity

import (
	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// pet.go — summoned pets: the creature a spell makes, which follows its
// owner and fights for it (F3 20261025-044023: "pet spells do not summon a
// pet").
//
// What CLIENT knows of a pet is two fields and two messages
// (claude-notes/pets-charm-client-20261021.md): 0x007E sets m_petId, an id
// as the state channels carry it (the session's object id here), 0x007F
// clears it and the pet's name, and the MemoryDump clears both too, so
// 0x007E goes again after every dump while the pet lives (PetDumped). The
// pet bar latches the name once off the pet's channel (bytes 116-139) and
// shows its hit points (byte 27).
//
// What the reference server did (harvests/sandstorm-spells-20261021/pets/
// kimura-summon-fire-elemental.json): a level 45 magician's Fire Elemental,
// a spell of level 44, came 1.5 s after its 8 s cast as a new creature
// named as the spell, level 44, model 0x8A416241, scale 1.2; 0x007E with its
// id at the landing, and 2 s later 0x1003 {"Fire Elemental", 0x60000000}:
// the non-collide list (VIClientPart38300, the ignore list's), so the owner
// walks through its own pet. Its channel: byte 142 3 (player-side: a
// steel-blue name, no melee at it, Tab skips it), 143 1, npc flags 0, the
// hands' attack types 1 and 5.
//
// Here:
//   - a summoning spell (spelltext.go's EffectSummon) lands as a pet named
//     as the spell, at the spell's level but never above the caster's (the
//     one pet recorded fits either), its body the most common among this
//     server's own NPCs of the spell's name, else of the creature its line
//     names, else of the name's last word after a possessive ("Pendril's
//     Animation": animation), else a stand-in by the caster's class; its hit
//     points and melee a creature's of its level. A second pet replaces the
//     first (0x007F first, so the bar takes the new name).
//   - it follows its owner a few units off, comes along through a teleport
//     or into another world, and fights in rounds as creatures do. Its hits
//     are its owner's (the 0x00DB names the owner as the attacker: a figure
//     the player did not deal is drawn over the player), and so are its
//     kills' XP. What it hits fights back at it.
//   - 0x0041 (the start menu's Pet entries and the quick chat): 1 passive
//     (fights only when told to), 2 defensive (also what attacks it or its
//     owner; a new pet's), 3 neutral (also what attacks it), 4 aggressive
//     (also what its owner fights), 5 dismiss (CLIENT asked first), 7 back
//     off, 8 attack the target named. 0 and 6 are no command. CLIENT shows
//     nothing for any of them, so each is answered in a line of text.
//   - it goes (0x007F, and its non-collide entry off) when dismissed, when it
//     dies and when its owner dies; with no word to anyone when its owner
//     leaves the world.

// petStance is a 0x0041 stance.
type petStance byte

const (
	petPassive    petStance = 1
	petDefensive  petStance = 2
	petNeutral    petStance = 3
	petAggressive petStance = 4
)

// The 0x0041 commands that are not stances.
const (
	petCmdDismiss = 5
	petCmdBackOff = 7
	petCmdAttack  = 8
)

// petNoCollideID is the id of a pet's entry on its owner's non-collide
// list: the reference server's, where an ignored player's entry counts up from 1.
const petNoCollideID uint32 = 0x60000000

const (
	petFollow      float32 = 3   // how far off its owner it stands
	petFollowStart float32 = 5   // how far its owner gets before it follows
	petCatchUp     float32 = 15  // farther, it runs half as fast again
	petLost        float32 = 100 // farther (a teleport), it is put beside its owner
	petLeash       float32 = 60  // a target farther than this from its owner is let go
	petReach       float32 = 4   // how near its target it fights from
	petAssist      float32 = 30  // how far round its owner it looks for a fight (petition 1134: "approximately 30 meters")
	petRunSpeed    float32 = 8.833333
	petCorpseTime          = 10 * time.Second
	petBackOffHold         = 6 * time.Second        // after a back off it takes no fight of its own
	petHitGrace            = 150 * time.Millisecond // a hit due this lately still lands on a new foe: a tick and a half
)

// An enchanter's pet taunts its target every third round it fights it (F3
// 20261025-174403, a GM: "Enchanter pets would taunt periodically. Maybe
// every 3 combat round. That taunt also did a small amount of damage, like
// a single melee hit relative to the pets level"): the target turns on the
// pet and takes one more of the pet's hits; Grand Animation's does 500
// (EQOA-Data's Animator: "Has 500 dmg taunt and dual hits"). The cadence is
// a GM's recollection, not a recording.
const (
	petTauntEvery       = 3
	grandAnimationTaunt = 500
)

// petState is one pet, kept by its owner's id.
type petState struct {
	owner     *Player
	npc       *NPC
	stance    petStance
	target    EntityID       // what it fights, 0 none
	told      uint32         // the object id the owner was last told (0x007E), 0 none
	modsMemo  effectModsMemo // petEffectsLocked's last sum of its effects (linecache.go)
	noCollide bool           // its non-collide entry is on the owner's list
	// letGo: it let go of what it fought since its last turn at a foe, its round going on (petFightLocked)
	letGo     bool
	heldUntil time.Time // a back off's: no fight of its own until then
	sent      EntityID  // what its owner last sent it at, 0 none (petroute.go)
	pressed   EntityID  // what it took from its owner's press of attack, until a fight there begins (petroute.go)
	last      time.Time // its last step
	// pvpTarget is the flagged player it goes for, 0 none (pvp.go)
	pvpTarget EntityID
	// taunts is whether it taunts every petTauntEvery rounds (an
	// enchanter's summoned pet), and rounds how many it has begun on its
	// target
	taunts bool
	rounds int
	// enchanter is whether an enchanter summoned it (its taunts keep all their threat: pettaunthate.go)
	enchanter bool
	// earth is whether it is a magician's earth pet (the "pet earth" template's: its taunts'
	// threat cut to 95%, pettaunthate.go)
	earth bool
	// tauntsFirst is whether it is a magician's earth pet, whose due taunt goes before its spells;
	// runAt the foe it is running in to and runSince when it set off (pettauntfirst.go)
	tauntsFirst bool
	runAt       EntityID
	runSince    time.Time
	// tapNext is when its life tap is up again (pettap.go)
	tapNext time.Time
	// running is whether a charmed pet runs to its master after a trip,
	// taking no target, until it is petCatchUp off (charm.go's run)
	running bool
	// kind is what it fights as (petrotation.go): ours, or one of the
	// necromancer's pets the reference server's were recorded as; tapIn the swings to
	// its next tap, specialIn to a spectre's next instant, specialAt when
	// the one lined up is due, fightStart when its fight's first swing came
	kind       petKind
	tapIn      int
	specialIn  int
	specialAt  time.Time
	fightStart time.Time
	// hitScale is what each melee hit of its is multiplied by (0 or 1:
	// nothing): a recorded kind's, so that the reference server's slower round deals
	// the damage a second its own round did (petrotation.go)
	hitScale float64
	// tmpl is the pettemplate row it fights by, nil for none (pettemplate.go)
	tmpl *petTemplate
	// spell is the summoning spell that made it, 0 for a charmed one: what a
	// restart summons it again by (keeppet.go)
	spell int
	// merc is the merc whose pet it is, nil for a player's own (mercpet.go)
	merc *mercState
	// stacks is whether a stacking charm took it (Cat Magnetism: stackcharm.go),
	// side whether it is kept beside its owner's pet (World.sidePets), not as it
	stacks, side bool
	// kindName is the name it was made under (petName's: the spell's, its
	// sheet's), which what it is goes by (Grand Animation's taunt, an item's
	// summoning) whatever its owner named it (petrename.go); renamed whether
	// its owner did; retellAt when its owner's pet bar is told it again, so
	// the bar takes the new name (petrename.go's retellPetLocked), zero none
	kindName string
	renamed  bool
	retellAt time.Time
}

// petOfLocked is the player's pet, alive, or nil.
func (w *World) petOfLocked(p *Player) *NPC {
	if ps := w.petStateLocked(p); ps != nil {
		return ps.npc
	}
	return nil
}

func (w *World) petStateLocked(p *Player) *petState {
	if p == nil {
		return nil
	}
	ps := w.pets[p.ServerID]
	if ps == nil || ps.owner != p || ps.npc.Dead {
		return nil
	}
	return ps
}

// PetOf is the player's pet's id, or 0.
func (w *World) PetOf(p *Player) EntityID {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if pet := w.petOfLocked(p); pet != nil {
		return pet.ServerID
	}
	return 0
}

// petLevel is a summoned pet's level: the spell's, never above the caster's
// (the reference server's one pet, a level 44 spell's from a caster of 45, was 44).
func petLevel(spellLevel, casterLevel int) int {
	l := spellLevel
	if l <= 0 || l > casterLevel {
		l = casterLevel
	}
	return max(l, 1)
}

// petBodyAliases are the creatures a pet whose spell names none in the world
// wears instead: the enchanter's Earthen Golem a granite golem's body,
// Ferrous Golem an iron golem's (ours: no NPC of either name exists, and the
// class's stand-in, an animation, is no golem). Its level and swing are still
// the spell's.
var petBodyAliases = map[string]string{
	"earthen golem": "granite golem",
	"ferrous golem": "iron golem",
	// Vampire Form's body: no NPC here is named "vampire", and the fledgling
	// vampires wear the vampires' body (vampire.go)
	"vampire": "fledgling vampire",
}

// petClassStandIn is the creature a class's pet is when nothing of its own
// name is in the world: a necromancer's skeleton, a magician's elementaling,
// an enchanter's animation, a wizard's familiar (Allakhazam's records of
// every Familiar and Guardian: "Summon Pet", Self Only; the lines "Summon
// Pet" and "Summons a pet" name no creature, so Minor and Arch Familiar and
// Arch Guardian made nothing until then: the test lanes' report of
// 2026-10-29), a shaman's spirit (the hundreds of NPC rows named for its
// pet spells, Companion, Feral, Vigilant and Frenzied Spirit, wear the
// wolves' bodies; its Spiritual Guard, Hunter, Slayer and Warrior and its
// epic name none), a shadow knight's skeleton (ours, the necromancer's: no
// record says what its Death Knight's Summon Servant was).
var petClassStandIn = map[int]string{
	3:  "skeleton",
	8:  "companion spirit",
	11: "skeleton",
	10: "earth elementaling",
	12: enchanterAnimation,
	13: "familiar",
}

const (
	classWarrior       = 0
	classMagician      = 10
	classEnchanter     = 12
	enchanterAnimation = "animation"
	// grandAnimation is the Animator's pet (EQOA-Data's enchanter master
	// class, Animator 2: "Level 54 pet, ubah tank. Has 500 dmg taunt and dual
	// hits"); no record of it is on this server yet.
	grandAnimation = "grand animation"
)

// petSwing is a summoned pet's own swing (npcSwingKind), when it has one:
// an enchanter's pet swings once a round whatever its level, as a caster
// does (Attack1), and Grand Animation twice (Attack2), as live EQOA's did
// (F3 20261025-164209, a GM: "enchanter pets should only single hit
// regardless of level with grand animation dual hitting"). Any other
// class's pet swings as a warrior of its level (newPet), four hits a round
// from level 35 with no shield (F3 pass 18, the user: "at level 35 and
// above melee/war classes quad attack, and many pets/mobs are missing
// that"): a pet took its template creature's npcclass row, and Return
// Home's made most of them casters (a skeleton, an elementaling).
func petSwing(class int, spell string) (fixed bool, kind int) {
	if class != classEnchanter {
		return false, 0
	}
	if petName(spell) == grandAnimation {
		return true, 4
	}
	return true, 0
}

// petName is a name as the pet records are matched: trimmed, any case.
func petName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// petSpellName is the name of the pet a summoning spell makes: the spell's,
// less a leading "Summon " ("Summon Stone Servant" makes a Stone Servant),
// which is the name its swing and taunt go by.
func petSpellName(spell string) string {
	s := strings.TrimSpace(spell)
	if len(s) > 7 && strings.EqualFold(s[:7], "summon ") {
		return strings.TrimSpace(s[7:])
	}
	return s
}

// petTemplateLocked is the NPC a pet of spell is made after: among this
// server's own NPCs (not pets, not a GM's copies) of each name in turn, the
// spell's, the creature its line names, the spell name's last word after a
// possessive, the class's stand-in, the most common body of the first that
// has any (the lowest id of those wearing it). Must be called with the lock
// held.
func (w *World) petTemplateLocked(spellName, lineName string, class int) *NPC {
	var names []string
	add := func(s string) {
		if s = petName(s); s != "" {
			for _, n := range names {
				if n == s {
					return
				}
			}
			names = append(names, s)
		}
	}
	add(spellName)
	add(petBodyAliases[petName(spellName)])
	add(lineName)
	if i := strings.Index(spellName, "'s "); i >= 0 {
		add(spellName[i+3:])
	}
	add(petClassStandIn[class])

	for _, n := range names {
		var npcs []*NPC
		w.eachNamedLocked(n, false, func(npc *NPC) { // npcfind.go
			if !npc.Temporary && npc.Owner == 0 && petName(npc.Name) == n {
				npcs = append(npcs, npc)
			}
		})
		if len(npcs) == 0 {
			continue
		}
		count := map[int64]int{}
		for _, npc := range npcs {
			count[npc.ModelID]++
		}
		sort.Slice(npcs, func(i, j int) bool {
			a, b := npcs[i], npcs[j]
			if count[a.ModelID] != count[b.ModelID] {
				return count[a.ModelID] > count[b.ModelID]
			}
			if a.ModelID != b.ModelID {
				return a.ModelID < b.ModelID
			}
			return a.ServerID < b.ServerID
		})
		return npcs[0]
	}
	return nil
}

// newPet is a pet of the template's body for owner, of the level and the
// spell's name, beside its owner. It is a GM's copy's kind of NPC (no row,
// no loot, its corpse gone after its time) owned by the player.
func newPet(t *NPC, id EntityID, owner *Player, name string, level int) *NPC {
	pet := *t
	pet.unshowLoot() // none of its body's spawn's loot (spawnlook.go)
	pet.lootAsk = nil
	pet.ServerID = id
	pet.Name = strings.TrimSpace(name)
	pet.NPCID = 0   // no merchant's wares, no corpse loot
	pet.NPCType = 0 // npc flags 0, as the reference server's summoned pet's
	pet.Faction = FactionFriendly
	pet.Level = level
	pet.Class = classWarrior // its swing a warrior's (petSwing has the enchanter's)
	pet.MaxHP = NPCMaxHP(level)
	pet.HP = pet.MaxHP
	pet.effMaxHP, pet.heldMaxHP = 0, 0
	pet.OffMod, pet.DefMod, pet.WeaponDamage = NPCOffMod(level), NPCDefMod(level), NPCWeaponDamage(level)
	if pet.PrimaryWeapon == 0 && pet.SecondaryWeapon == 0 {
		pet.PrimaryType, pet.SecondaryType = 1, 5 // the reference server's pet's hands
	}
	pet.World = owner.World
	pet.X, pet.Z = followSpotAt(owner.X, owner.Z, owner.Facing, followSlotAngle[slotPet], followRadius)
	pet.Y = owner.Y
	pet.Facing = headingTo(owner.X-pet.X, owner.Z-pet.Z)
	pet.SpawnX, pet.SpawnY, pet.SpawnZ, pet.SpawnFacing = pet.X, pet.Y, pet.Z, pet.Facing
	pet.Dead, pet.DeathTime = false, time.Time{}
	pet.Threats, pet.CurrentEnemy = nil, 0
	pet.LastCombat, pet.LastCombatTime = time.Time{}, time.Time{}
	pet.Effects = nil
	pet.Temporary = true
	pet.RespawnTime = petCorpseTime
	pet.CorpseDecay = petCorpseTime
	pet.Dummy, pet.DummyTarget = NotDummy, 0
	pet.HiddenUntil = time.Time{}
	pet.contentHeld = false
	pet.SpawnOnly = false // a body out of the world (spawnonly.go) is a pet in it
	pet.Owner = owner.ServerID
	pet.endRound()
	pet.RoundTarget = 0
	pet.stopMoving()
	// a pet fights by no class template (classtemplate.go), its body's
	// creature's or not
	pet.tmpl, pet.tbase, pet.tfight = nil, templateBase{}, nil
	pet.sheet, pet.petResists = nil, nil // the summoning spell supplies these
	pet.way = petWay{}
	pet.fslot = followSlotCache{}
	return &pet
}

// summonPetLocked is a summoning landing: the caster's new pet, the old one
// gone. Must be called with the lock held.
func (w *World) summonPetLocked(cs *castState, caster *Player, sess *session.Session, now time.Time) {
	ps := w.makePetLocked(&cs.spell, caster, caster, nil, now)
	if ps == nil {
		return
	}
	if old := w.pets[caster.ServerID]; old != nil && !w.sideStepLocked(old, caster, sess) { // a stacking charm's animal stays beside it (stackcharm.go)
		w.dismissPetLocked(old, sess, "", now)
	}
	pet := ps.npc
	w.putNPCLocked(pet)
	w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	if w.pets == nil {
		w.pets = make(map[EntityID]*petState)
	}
	w.pets[caster.ServerID] = ps
	w.duelNewPetLocked(caster.ServerID) // in its duel again, if the old one yielded (duel.go)
	if sess != nil {
		w.announcePetLocked(ps, sess)
	}
}

// makePetLocked makes the pet a summoning spell of caster's makes, beside
// caster, owned by owner (the caster itself; a merc's pet its merc's body
// casts, its merc's owner's: mercpet.go, ms its merc), neither in the world
// nor anyone's yet; nil when no creature gives it a body. Must be called with
// the lock held.
func (w *World) makePetLocked(spell *CastSpell, caster, owner *Player, ms *mercState, now time.Time) *petState {
	name := petSpellName(spell.Name)
	sheet := w.templates.sheets[spell.SpellID] // the workbook's numbers for it, nil none (petstats.go)
	var t *NPC
	if sheet != nil {
		t = w.petBodyLocked(sheet, spell.Name, spell.Def.Pet, caster.Class)
		if sheet.Name != "" {
			name = sheet.Name
		}
	} else {
		t = w.petTemplateLocked(spell.Name, spell.Def.Pet, caster.Class)
	}
	if t == nil {
		log.Printf("Pet: %s's %q: no creature of its name, its line's %q or its class's stand-in in this world: no pet",
			caster.Name, spell.Name, spell.Def.Pet)
		return nil
	}
	level := petLevel(spell.Level, caster.Level)
	if spell.Def.PetLevel > 0 {
		level = petLevel(spell.Def.PetLevel, caster.Level) // its line's "level N"
	}
	if sheet != nil && sheet.Level > 0 {
		level = petLevel(sheet.Level, caster.Level) // the workbook's
	}
	pet := newPet(t, w.allocFreeIDLocked(), caster, name, level)
	pet.Owner = owner.ServerID
	pet.mercPet = ms
	if slot := slotPet; w.ground != nil {
		// its slot, or the nearest of them it can walk to (followslot.go)
		if ms != nil {
			slot = slotMercPet
		}
		pet.X, pet.Y, pet.Z = w.followPlaceLocked(pet, caster, slot)
		pet.Facing = headingTo(caster.X-pet.X, caster.Z-pet.Z)
		pet.SpawnX, pet.SpawnY, pet.SpawnZ, pet.SpawnFacing = pet.X, pet.Y, pet.Z, pet.Facing
	}
	if sheet != nil {
		applyPetSheet(pet, sheet) // its body, weapons and numbers (petstats.go)
	}
	if ms == nil {
		w.putCMPetLookLocked(pet, caster, spell.SpellID) // a rank's look on it (cmpetlook.go)
	}
	pet.racialPet = w.racialSpellLocked(spell.SpellID) // racialpet.go
	w.applyBalanceLocked(pet)                          // a pet's hit points of its level (balance.go)
	petPowerLocked(pet)                                // and its power (npcregen.go)
	pet.SwingFixed, pet.SwingKind = petSwing(caster.Class, name)
	kind := petKindOf(caster.Class, spell.Name)
	hitScale := 1.0
	pt := w.petTemplateForLocked(spell)
	earth := caster.Class == classMagician && pt != nil && pt.tmpl != nil && pt.tmpl.Name == magicianEarthTemplate // pettaunthate.go
	ownSwing := false
	if sheet != nil {
		// its own spells, its template row's class and swing (petstats.go);
		// none of the recorded necromancer pets' rotation
		kind, ownSwing = petKindOurs, pt == nil
		pt = petSheetTemplate(sheet, spell, pt)
	}
	switch k, round, ok := petKindSwing(kind); {
	case pt != nil:
		fixed, swing := pet.SwingFixed, pet.SwingKind
		hitScale = w.applyPetTemplateLocked(pet, pt) // its class (pettemplate.go)
		if ownSwing {
			// no template row: pet.go's swing (an enchanter's once a round)
			pet.SwingFixed, pet.SwingKind, pet.SwingRound = fixed, swing, 0
		}
	case ok:
		was := petHitRate(pet)
		pet.SwingFixed, pet.SwingKind, pet.SwingRound = true, k, round // the reference server's (petrotation.go)
		hitScale = was / petHitRate(pet)                               // its damage a second kept
	}
	ps := &petState{owner: owner, npc: pet, stance: petSheetStance(sheet), last: now,
		taunts: caster.Class == classEnchanter && pt == nil, enchanter: caster.Class == classEnchanter, earth: earth, kind: kind, tauntsFirst: caster.Class == classMagician && (earth || sheet != nil && sheet.Element == "earth"), hitScale: hitScale, tmpl: pt, spell: spell.SpellID, merc: ms,
		kindName: petName(pet.Name)}
	if given := owner.PetNames[spell.SpellID]; ms == nil && given != "" {
		pet.Name, ps.renamed = given, true // the name its owner gave this spell's pet (petrename.go)
	}
	tmplName := "no template"
	if pt != nil {
		tmplName = fmt.Sprintf("template %q (class %d, swing %d)", pt.tmpl.Name, pet.Class, npcSwingKind(pet))
	}
	log.Printf("Pet: %s summons %q (%s's body, model %#x, size %.2f), level %d, %d HP, fights as %s (hits x%.2f), %s",
		caster.Name, pet.Name, t.Name, uint32(pet.ModelID), pet.Size, pet.Level, pet.MaxHP, kind, hitScale, tmplName)
	if sheet != nil {
		logPetSheet(pet, sheet)
	}
	return ps
}

// announcePetLocked tells the owner its pet's id (0x007E) when it has not
// been told this one, putting the pet on one of its channels first if it is
// not on one, and puts the pet on its non-collide list once.
func (w *World) announcePetLocked(ps *petState, sess *session.Session) {
	pet := ps.npc
	id := w.objectIDForEntityLocked(sess, pet.ServerID)
	if id == 0 {
		id = w.pinPetChannelLocked(sess, pet)
	}
	if id == 0 {
		return
	}
	if id != ps.told {
		sendSetPet(sess, id)
		ps.told = id
	}
	if !ps.noCollide {
		sendNoCollideAdd(sess, pet.Name, petNoCollideID)
		ps.noCollide = true
	}
}

// pinPetChannelLocked puts the pet on one of the session's entity slots now,
// as the visibility system would, a free one or the farthest entity's: the
// 0x007E that follows names the id it gets. It returns the id, 0 when the
// session has no slots.
func (w *World) pinPetChannelLocked(sess *session.Session, pet *NPC) uint32 {
	conn := sess.Connection()
	if conn == nil {
		return 0
	}
	vis := GetOrCreateVisibility(sess)
	vis.fit(conn)
	slot := -1
	for i, id := range vis.ChannelEntity {
		if id == 0 {
			slot = i
			break
		}
	}
	if slot < 0 {
		owner := w.sessionPlayerLocked(sess)
		var far float32 = -1
		for i, id := range vis.ChannelEntity {
			if d := w.distSqToLocked(owner, id); d > far {
				slot, far = i, d
			}
		}
		if slot < 0 {
			return 0
		}
		if state := conn.GetServerObject(slot + 1); state != nil {
			state.MarkRemoved()
		}
	}
	vis.nextObjectID++
	id := vis.nextObjectID
	vis.ChannelEntity[slot] = pet.ServerID
	vis.ChannelObjectID[slot] = id
	if state := conn.GetServerObject(slot + 1); state != nil {
		if data := w.serializeEntityForChannel(sess, pet.ServerID, id); data != nil {
			SetEntityState(state, data)
		}
	}
	return id
}

// distSqToLocked is an entity's squared distance on the ground from the
// player, the most a float holds when it is gone.
func (w *World) distSqToLocked(p *Player, id EntityID) float32 {
	var x, z float32
	if npc, ok := w.NPCs[id]; ok {
		x, z = npc.X, npc.Z
	} else if o, ok := w.Players[id]; ok {
		x, z = o.X, o.Z
	} else {
		return math.MaxFloat32
	}
	if p == nil {
		return 0
	}
	dx, dz := x-p.X, z-p.Z
	return dx*dx + dz*dz
}

// pinPetLocked puts the player's pet first among what its session is to see
// (visibilitySystem), wherever it is in the player's world: a pet the
// owner's view lets go comes back with a new id, and its bar would lose it
// until the next 0x007E.
func (w *World) pinPetLocked(p *Player, cands []entityDist) []entityDist {
	cands = pinLocked(cands, w.petOfLocked(p), p)
	for _, ms := range w.mercsOfLocked(p) {
		cands = pinLocked(cands, ms.npc, p) // its mercs (merc.go)
	}
	if fs := w.familiars[p.ServerID]; fs != nil && fs.owner == p {
		cands = pinLocked(cands, fs.npc, p) // its familiar (familiar.go)
	}
	return cands
}

// pinLocked puts n first among the candidates when it is in p's world.
func pinLocked(cands []entityDist, n *NPC, p *Player) []entityDist {
	if n == nil || n.World != p.World {
		return cands
	}
	for i := range cands {
		if cands[i].ID == n.ServerID {
			cands[i].DistSq = -1
			return cands
		}
	}
	return append(cands, entityDist{ID: n.ServerID, DistSq: -1, npc: n})
}

// dismissPetLocked takes the pet away: off every fight, out of the world
// (a dead one's corpse lies its time; a living one dies where it stands and
// goes once its death has played: petDiesLocked), and its owner told (0x007F,
// its non-collide entry off, text when there is any). sess is the owner's, or
// nil when it has none to tell. Must be called with the lock held.
func (w *World) dismissPetLocked(ps *petState, sess *session.Session, text string, now time.Time) {
	if ps.npc.Charm != nil {
		// a charmed creature is let go, not taken away (charm.go)
		w.releaseCharmLocked(ps, sess, text, false)
		return
	}
	pet := ps.npc
	if w.pets[ps.owner.ServerID] == ps {
		delete(w.pets, ps.owner.ServerID)
	}
	w.petBuffsGoLocked(ps)
	w.dropAggroLocked(pet.ServerID)
	if !pet.Dead {
		w.petDiesLocked(pet, now) // seen dying, then gone (petition 1398)
	}
	if sess != nil {
		sendClearPet(sess)
		if ps.noCollide {
			sendNoCollideRemove(sess, ps.noCollideID())
		}
		if text != "" {
			w.sendChatToSession(sess, text)
		}
	}
	log.Printf("Pet: %s's %q goes", ps.owner.Name, pet.Name)
}

// petLeftWorldLocked forgets a pet whose creature was taken out of the world
// from under it. Kept, it fought on unseen, and its owner's client, sent no
// more of it, ran it on forever the way it last went (Live petition 6174).
// Must be called with the lock held.
func (w *World) petLeftWorldLocked(ps *petState, sess *session.Session) {
	delete(w.pets, ps.owner.ServerID)
	w.petBuffsGoLocked(ps)
	w.dropAggroLocked(ps.npc.ServerID)
	if sess != nil {
		sendClearPet(sess)
		if ps.noCollide {
			sendNoCollideRemove(sess, ps.noCollideID())
		}
	}
	log.Printf("Pet: %s's %q (entity %d) was taken out of the world: forgotten", ps.owner.Name, ps.npc.Name, ps.npc.ServerID)
}

// petBuffsGoLocked takes off its owner the pet's buffs that last only while it is out
// (TemplateAbility.WhileOut: the Undead Servant's, petition 1805). Must be called with the
// lock held.
func (w *World) petBuffsGoLocked(ps *petState) {
	o := ps.owner
	abilities := ps.petAbilities()
	for i := range abilities {
		a := &abilities[i]
		if !a.WhileOut || a.Kind != database.AbilityBuff || a.TargetOr() != database.AbilityOnOwner {
			continue
		}
		s := a.spellFor(petSpellClass(a, ps.npc), ps.npc.Level)
		if s != nil && ps.merc != nil && ps.merc.npc != nil {
			if w.mercPetBuffGoesLocked(ps, s.SpellID) { // its merc's (mercpetowner.go)
				log.Printf("Pet: %s's %q goes, and its %q with it", o.Name, ps.npc.Name, s.Name)
			}
			continue
		}
		if s != nil && w.removeEffectLocked(o, s.SpellID) {
			log.Printf("Pet: %s's %q goes, and its %q with it", o.Name, ps.npc.Name, s.Name)
		}
	}
}

// petDismissedLies is how long the body of a pet that went alive lies dead
// before it goes: the longest death of CHAR.ESF's 536 bodies (play list slot
// 14) runs 4.0 s (the median 1.3 s; the Swarming Death's 1.0 s, a Fire
// Elemental's 1.5 s), and a second more for the channel to take the death to
// every client. A pet killed in a fight lies petCorpseTime, as before.
const petDismissedLies = 5 * time.Second

// petDiesLocked lays a pet that goes alive (dismissed, replaced by a new
// summoning, its owner gone or dead, a charm taking its place) down dead where
// it stands, as a killed creature's channel shows its death (byte 58 Die, 26 a
// corpse, health 0: serializeEntityDiscLocked), so CLIENT (UpdateCreatures'
// SetDeath) and vanilla play its death on everyone's screen; its body goes once
// that has played (petDismissedLies), as a Temporary NPC's corpse goes
// (corpseSystem). Until petition 1398 (Contintious: "whenever you dismiss a
// pet or recast a pet, the pet should show dying it currently just vanishes")
// it was taken out of the world at once. No one's kill: no experience, no
// faction, nothing on its corpse and no one to loot it (handlers/loot.go: a
// pet's). Must be called with the lock held.
func (w *World) petDiesLocked(pet *NPC, now time.Time) {
	pet.HP = 0
	w.killNPC(pet)
	pet.DeathTime = now // the tick's, as its corpse's time is counted by
	pet.CorpseDecay = petDismissedLies
	log.Printf("Pet: %q dies as it goes (its body for %v)", pet.Name, petDismissedLies)
}

// PetDumped is a MemoryDump sent to the session: it cleared the client's pet,
// so the next tick tells it again (or the familiar on the bar: familiar.go).
func (w *World) PetDumped(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if ps := w.petStateLocked(p); ps != nil {
		ps.told = 0
	}
	if fs := w.familiars[p.idOrZero()]; fs != nil && fs.owner == p {
		fs.told = 0
	}
	if p != nil {
		p.totemTold = 0 // the bar's totem told again (totem.go)
	}
}

// PetCommand is a 0x0041: the command byte, and for an attack the target as
// the client names it. Each is answered with a line; CLIENT itself refuses
// one with no pet (word 1021), which is answered the same here. With no pet
// it is the familiar's when that is on the pet bar (familiar.go: Dismiss Pet
// sends it away).
func (w *World) PetCommand(sess *session.Session, cmd byte, target uint32, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return
	}
	ps := w.petStateLocked(p)
	if ps == nil {
		if ts := w.totemOnBarLocked(p, sess); ts != nil {
			w.totemCommandLocked(ts, sess, cmd) // a totem on the bar (totem.go)
			return
		}
		if fs := w.familiarOnBarLocked(p); fs != nil {
			w.familiarCommandLocked(fs, sess, cmd)
			return
		}
		if cmd != 0 && cmd != 6 {
			w.sendChatToSession(sess, castNoPet)
		}
		return
	}
	pet := ps.npc
	switch cmd {
	case byte(petPassive), byte(petDefensive), byte(petNeutral), byte(petAggressive):
		if pet.sheet != nil && !pet.sheet.TakesStance(int(cmd)) {
			// a workbook pet takes its row's stances alone (petstats.go)
			w.sendChatToSession(sess, petStanceRefused[petStance(cmd)])
			return
		}
		ps.stance = petStance(cmd)
		if ps.stance == petPassive {
			w.petStandsDownLocked(ps) // its fight ends there and it comes back (petition 1483)
		}
		w.sendChatToSession(sess, w.petStanceSaysLocked(ps.stance))
	case petCmdDismiss:
		if pet.Charm != nil {
			// let go, it turns on its master (charm.go)
			w.releaseCharmLocked(ps, sess, "Your pet has been dismissed.", true)
			return
		}
		w.dismissPetLocked(ps, sess, "Your pet has been dismissed.", now)
	case petCmdBackOff:
		ps.target, ps.pvpTarget, ps.sent = 0, 0, 0
		ps.heldUntil = now.Add(petBackOffHold)
		ps.letGo = true                      // its round goes on: no swing at once for an attack after it
		w.sideBackOffLocked(p, ps.heldUntil) // the animal beside it too (stackcharm.go)
		w.sendChatToSession(sess, "Your pet backs off.")
	case petCmdAttack:
		switch pet.sheet.familiar() { // a wizard's familiar is told nothing (petition 1952), a duel's foe neither
		case familiarPlain:
			w.sendChatToSession(sess, petCannotAttack) // permanently passive
			return
		case familiarGuardian:
			w.sendChatToSession(sess, guardianOnlyDefends) // it fights what hits it or its master alone
			return
		}
		ent, ok := w.findEntityByObjectIDLocked(sess, target)
		if ok && (w.duelPetCommandLocked(ps, ent) || w.pvpPetCommandLocked(ps, ent)) { // its owner's duel opponent (duelfight.go), or a foe (pvp.go)
			w.sendChatToSession(sess, "Your pet attacks "+entityNameLocked(ent)+".")
			return
		}
		npc, isNPC := ent.(*NPC)
		if ok && isNPC && challengeBars(npc, p.ServerID) {
			if npc.challenge.player == p.ServerID {
				w.sendChatToSession(sess, MetalLineWait) // the countdown (metalmoogie.go, petition 1623)
				return
			}
			w.sendChatToSession(sess, fmt.Sprintf(duelLine(MetalLinePet, npc), npc.challenge.name)) // another's duel (metalmoogie.go)
			return
		}
		if !ok || !isNPC || !pet.petFights() || !petMayFight(pet, npc) {
			w.sendChatToSession(sess, petCannotAttack)
			return
		}
		if distXZ(p.X, p.Z, npc.X, npc.Z) > petLeash {
			w.sendColoredLocked(sess, petTargetTooFar, castRefusalRGB) // one it could fight, too far off (petition 1399): live's red line
			return
		}
		if w.walledOffLocked(p, pet, npc) {
			w.sendChatToSession(sess, petBehindWall) // a quest wall between (questwallfight.go, petition 2198)
			return
		}
		ps.target, ps.sent = npc.ServerID, npc.ServerID
		ps.heldUntil = time.Time{}
		w.sendChatToSession(sess, "Your pet attacks "+npc.Name+".")
	}
}

// petStandsDownLocked ends whatever the pet fights as it is made passive: its
// target let go, its round ended, out of its owner's duel or PvP fight until
// told to attack again, so that petSystem's next turn takes it back to its
// owner, where it stands (a magician's petition 1483: "Pet Passive
// doesn't stop the pet from fighting. It should stop fighting and run back to
// the owner and stand there until it's told to fight"). Until then the stance
// only kept a pet from taking a fight up: the one it had went on to the death.
// Unlike a back off it holds nothing: an attack command (0x0041 8) sends it
// out again at once, and what it fought may follow it back (npcFightPetLocked).
// Must be called with the lock held.
func (w *World) petStandsDownLocked(ps *petState) {
	ps.target, ps.pvpTarget, ps.sent = 0, 0, 0
	ps.letGo = true
	if d := w.duelOnLocked(ps.owner.ServerID); d != nil && d.pets[ps.owner.ServerID] {
		d.pets[ps.owner.ServerID] = false // the duel's pet, until an attack command (duelfight.go)
	}
}

// The attack command's refusals: a target the pet may not fight at all (none,
// a player, an unattackable creature, another's pet or duel, a pet that fights
// nothing), and one it may but too far from its owner to go for (petLeash). The
// magician a player's petition 1399 had the second say the first's line ("Should
// read "Target is out of range." Or something like that"). The far one is the
// live game's, in red (filmed: an enchanter's Pendril's Animation sent at a
// creature too far off, three times; board 843). petCannotAttack is ours: CLIENT
// has no line for a pet's (its word 723 "Out of range." is a ranged weapon's,
// and the reference server's red "Out of range." a cast's, castOutOfRange), nor
// does a recording.
const (
	petCannotAttack = "Your pet cannot attack that."
	// guardianOnlyDefends answers an attack command to a wizard's guardian (petition 1952)
	guardianOnlyDefends = "Your guardian only defends: it fights what strikes it or you."
	petTargetTooFar     = "Master, that enemy is too far away."
	// mercTargetTooFar is a mercenary's (ours: no live mercenaries), the
	// pet's old line
	mercTargetTooFar = "Your target is too far away."
)

// petStanceRefused is the line for a stance a workbook pet does not take.
var petStanceRefused = map[petStance]string{
	petPassive:    "Your pet cannot be passive.",
	petDefensive:  "Your pet cannot be defensive.",
	petNeutral:    "Your pet cannot be neutral.",
	petAggressive: "Your pet cannot be aggressive.",
}

var petStanceWords = map[petStance]string{
	petPassive:    "Your pet is passive: it fights only when told to.",
	petDefensive:  "Your pet is defensive: it fights what attacks you or it.",
	petNeutral:    "Your pet is neutral: it fights what attacks it.",
	petAggressive: "Your pet is aggressive: it fights what you fight, and what attacks you, it or your group.",
}

// petMayFight is whether a pet may take on the creature: alive, in its world,
// attackable (not npc flags 0x80, as CLIENT's own test) and nobody's pet.
func petMayFight(pet, npc *NPC) bool {
	return npc != nil && npc != pet && !npc.Dead && npc.gukProp == nil && npc.World == pet.World && npc.NPCType&0x80 == 0 && npc.Owner == 0 &&
		!challengeBars(npc, pet.Owner) && // another's duel (metalmoogie.go)
		!moogieSpares(npc, moogiePlayer(pet), time.Now()) // Mr. Moogie, only for its master's consent (moogie.go)
}

func distXZ(ax, az, bx, bz float32) float32 {
	dx, dz := ax-bx, az-bz
	return float32(math.Sqrt(float64(dx*dx + dz*dz)))
}

// petSystem moves and fights every pet, tells each owner its pet's id when
// that changed, ticks the pet's spells, and takes away a pet whose owner is
// gone or dead, or which died. Every tick; must be called with the lock
// held.
func (w *World) petSystem(now time.Time) {
	// A hit can land on either side of the pets' turn in the world tick.
	// Keep it through the next turn, including the side pets that run after this one.
	for pair, tick := range w.petDamage {
		if w.TickCount-tick > 1 {
			delete(w.petDamage, pair)
		}
	}
	w.petCastSystemLocked(now) // the templated pets' casts landing (pettemplate.go)
	for id, ps := range w.pets {
		owner, pet := ps.owner, ps.npc
		if w.Players[id] != owner {
			// logged out, or logged in again as a new player: nobody to tell
			w.dismissPetLocked(ps, nil, "", now)
			continue
		}
		sess := w.findSessionByEntityIDLocked(id)
		if w.NPCs[pet.ServerID] != pet {
			w.petLeftWorldLocked(ps, sess)
			continue
		}
		if pet.Dead {
			w.dismissPetLocked(ps, sess, "Your pet has died.", now)
			continue
		}
		if owner.IsDead() || owner.respawnPending() {
			w.dismissPetLocked(ps, sess, "", now)
			continue
		}
		if h := pet.Charm; h != nil && !h.until.IsZero() && !now.Before(h.until) {
			w.releaseCharmLocked(ps, sess, charmWornOff, true) // charm.go
			continue
		}
		if pet.Charm != nil && charmOutOfReach(pet, owner) {
			// its master past charmRunRange or in another world, every tick
			// whatever it is doing: let go where it stands (home at once past
			// its grace: charm.go's check)
			w.releaseCharmLocked(ps, sess, charmWornOff, false)
			continue
		}
		dt := float32(now.Sub(ps.last).Seconds())
		ps.last = now
		dt = min(max(dt, 0), 0.5)
		if !ps.retellAt.IsZero() && !now.Before(ps.retellAt) {
			w.retellPetLocked(ps, sess) // a new name onto its owner's pet bar (petrename.go)
		}

		w.petEffectsLocked(ps, now)
		if pet.World != owner.World || distXZ(pet.X, pet.Z, owner.X, owner.Z) > petLost {
			if pet.Charm != nil {
				// a trip of its master's within charmRunRange: a charmed one
				// is not carried, it runs to its master (charm.go's run)
				ps.running = true
			} else {
				// a teleport, another world, a coach: a summoned pet comes
				// along at once (a trip never carries a charmed one)
				oldX, oldZ := pet.X, pet.Z
				pet.World = owner.World
				pet.X, pet.Y, pet.Z = w.followPlaceLocked(pet, owner, slotPet)
				w.petPlacedLocked(pet, owner.Y) // the water where it lands, not where it was (petition 8642)
				pet.stopMoving()
				ps.target = 0
				pet.endRound()
				w.SpatialIndex.Update(pet.ServerID, oldX, oldZ, pet.X, pet.Z)
			}
		}
		if w.charmRunTurnLocked(ps, owner.X, owner.Y, owner.Z, dt) { // charm.go: no fight, no target while it runs
			if sess != nil {
				w.announcePetLocked(ps, sess)
			}
			continue
		}
		w.petChooseTargetLocked(ps, now)
		if w.duelPetLocked(ps, dt, now) || w.pvpPetLocked(ps, dt, now) { // its owner's duel (duelfight.go), or a foe (pvp.go)
			if sess != nil {
				w.announcePetLocked(ps, sess)
			}
			continue
		}
		if t := w.NPCs[ps.target]; ps.target != 0 && t != nil {
			w.petFightLocked(ps, t, dt, now)
		} else {
			ps.target = 0
			pet.fightStuck = time.Time{}                // out of its fight: the next one's stall is timed afresh
			if !w.petTemplateTurnLocked(ps, nil, now) { // its heals and buffs while it follows (pettemplate.go)
				w.petFollowLocked(ps, dt, now)
			} else {
				pet.stopMoving()
			}
		}
		if sess != nil {
			w.announcePetLocked(ps, sess)
		}
	}
}

// petFollowLocked keeps the pet petFollow off its owner: it follows once the
// owner is petFollowStart away, at the owner's speed (half as fast again
// once petCatchUp behind), and stands when there.
func (w *World) petFollowLocked(ps *petState, dt float32, now time.Time) {
	w.petFollowSlotLocked(ps.npc, ps.owner, slotPet, dt, now) // followslot.go: its slot, at its owner's right (followstuck.go: unstuck)
}

// petPace is the run a follower of owner's moves at: its owner's, and under a
// movement buff of its own (Velocity, Spirit of the Wolf) no less than that
// buff's run, the player's own (cast.go's SpeedNow at rate 100). Never less
// than its owner's.
func (n *NPC) petPace(owner *Player, now time.Time) float32 {
	pace := owner.SpeedNow()
	for _, e := range n.Effects {
		if e.Speed && now.Before(e.Until) {
			return max(pace, RunSpeed*speedBuff)
		}
	}
	return pace
}

// petStepLocked steps the pet toward (x, z), its floor looked for from
// toward's height (its owner's or its target's: a floor they went down to, a
// cave under the hill it stands on), else, where the ground at its place has
// none that low, from its own height. Looked for at its target's height
// alone, a pet on a hill sent at a creature below stood inside the hill at
// the creature's height until the slope came down to it (the user,
// 2026-10-31: "when i was sending jedds pet skeleton to attack mobs, it would
// glitch under the hill i was on then run at the mob"). A floor placed on
// the ground at toward's height (a bridge's deck, a house's floor, a stair:
// the walls files', placedFloor) is taken over the terrain under it: the
// terrain's alone, a pet following its owner over a bridge walked the river
// bed under it (the user, 2026-11-01: "Jedds pet skeleton collision made it
// stand under the bridge"). Must be called with the lock held.
func (w *World) petStepLocked(pet *NPC, x, z, toward, speed, dt float32) {
	own := pet.Y
	pet.Y = toward
	x0, z0 := pet.X, pet.Z
	w.stepNPCToward(pet, x, z, speed, dt)
	if pet.Charm != nil && pet.X == x0 && pet.Z == z0 && (x != x0 || z != z0) {
		// a charmed creature is grounded as a creature (groundnpc.go): at a
		// target's height well under the slope it stands on, no floor under
		// it and the ground over it, its step was refused as one into the
		// ground, every tick, and it stood where it was sent from (Heirloom
		// petition 4936, 2026-12-19: "Charmed pet does not move when sent to
		// attack", "it is random": a toxic breath on the bank, the scout 14
		// down it). Stepped again from its own height, it walks down to it.
		pet.Y = own
		w.stepNPCToward(pet, x, z, speed, dt)
	}
	// where it was summoned is no spawn: a pet summoned on a bridge or a
	// house's floor looks for its floor as one summoned on the terrain does
	// (groundNPCLocked would keep it at its summoning height 10 off it, then
	// put it on the terrain under it); one summoned in the water keeps the
	// water's rule
	// (a charmed creature of the water keeps its own; a player's pet, summoned in the water or not, swims as below:
	// petition 1842, 2026-11-12, "Pets don't swim, they either walk on the surface or walk on the bottom")
	if w.ground == nil || (pet.Charm != nil && !w.spawnOnGroundLocked(pet) && w.spawnInWaterLocked(pet)) {
		return
	}
	y, ok := w.ground.Floor(pet.World, pet.X, toward, pet.Z)
	if deck, placed := w.placedFloorLocked(pet.World, pet.X, toward, pet.Z); placed && (!ok || deck > y) {
		y, ok = deck, true
	}
	// and the deck it walks on goes on under it, though its owner stands
	// lower: on the land at a bridge's end, under the deck's crest, a pet
	// still on the deck looked only from its owner's feet, found the river's
	// bed under the deck and swam there (2026-11-01, the same report)
	if deck, on := w.deckUnderLocked(pet.World, pet.X, own, pet.Z); on && (!ok || deck > y) {
		y, ok = deck, true
	}
	if ok {
		pet.Y = y
	} else if y, ok := w.ground.Floor(pet.World, pet.X, own, pet.Z); ok {
		pet.Y = y
	} else {
		pet.Y = own
	}
	// in deep water it swims at the surface (water.go), and its animation is
	// the floor's it stands on now: stepNPCToward grounds a pet on the
	// terrain alone and plays a swim there, so over a river a pet on a
	// bridge's deck swam on the deck (the user, 2026-11-01: "the hulking
	// bones pet is on the bridge ,but swimming in mid air. seems to trigger
	// at where the bridge meets the land")
	pet.Loco = locoIn(pet.Loco, w.petSwimLocked(pet, toward), speed)
}

// petSwimLocked is swimLocked for a pet just set on its floor: in water deeper than it can wade it swims, not at the
// surface alone but at the height it heads for (its owner's or its target's, toward), as deep as that and no deeper
// than its floor, its feet at most swimDepth under the surface (petition 1842, 2026-11-12: "Pets don't swim,
// they either walk on the surface or walk on the bottom"). A charmed creature of the land swims so too: it had kept
// to the surface, over a target deep under it, and its target came up to it (Heirloom petition 4936, 2026-12-19:
// "the TB sent on mob in water will make mob go to top of water instead of the TB going straight to the mob"); one
// of the water keeps its own depth (petStepLocked returns before this). Must be called with the lock held.
func (w *World) petSwimLocked(pet *NPC, toward float32) bool {
	floor := pet.Y
	if !w.swimLocked(pet) {
		return false
	}
	if pet.Owner != 0 {
		pet.Y = min(pet.Y, max(toward, floor))
	}
	return true
}

// petPlacedLocked judges the water where a pet is put rather than walked (a
// teleport, unsticking), from the floor under it as a step does: in deep water
// it swims there at the height toward, and anywhere else it stays as put. Must
// be called with the lock held.
func (w *World) petPlacedLocked(pet *NPC, toward float32) {
	put := pet.Y
	if w.ground != nil {
		if y, ok := w.ground.Floor(pet.World, pet.X, toward, pet.Z); ok {
			pet.Y = y
		}
	}
	if !w.petSwimLocked(pet, toward) {
		pet.Y = put
	}
}

// locoIn is a move's animation for a body in the water or out of it: a walk
// or a run in it a swim and standing in it treading water, a swim out of it
// the walk or the run by its speed and a tread standing.
func locoIn(l byte, swims bool, speed float32) byte {
	switch {
	case swims && (l == LocoWalk || l == LocoRun):
		return LocoSwim
	case swims && l == LocoStand:
		return LocoTread
	case !swims && l == LocoSwim && speed >= NPCRunFrom:
		return LocoRun
	case !swims && l == LocoSwim:
		return LocoWalk
	case !swims && l == LocoTread:
		return LocoStand
	}
	return l
}

// supportGround is a Ground that knows every surface, what is placed on the
// terrain too (internal/ground's Support: the highest floor looking up
// within a span of heights).
type supportGround interface {
	Support(world uint8, x, y, z, up, down float32) (float32, bool)
}

// How far over and under a height a pet looks for a floor placed there: a
// stair's step over its owner's feet (not a table's top or a bridge's rail),
// and a few units under them.
const (
	petDeckUp   float32 = 0.5
	petDeckDown float32 = 4
)

// placedFloorLocked is the highest floor at (x, z) from petDeckDown under y
// to petDeckUp over it, the terrain's or anything's placed on it; false with
// a ground that knows only the terrain, or none there. Must be called with
// the lock held.
func (w *World) placedFloorLocked(world uint8, x, y, z float32) (float32, bool) {
	s, ok := w.ground.(supportGround)
	if !ok {
		return 0, false
	}
	return s.Support(world, x, y, z, petDeckUp, petDeckDown)
}

// deckGround is a Ground that tells what is placed on the terrain apart
// from it (internal/ground's PlacedSupport).
type deckGround interface {
	PlacedSupport(world uint8, x, y, z, up, down float32) (float32, bool)
}

// deckUnderLocked is the highest floor placed on the terrain (never the
// terrain's own) at (x, z) from petDeckDown under y to petDeckUp over it, y
// the pet's own height: the deck it walks on, going on under it; false with
// a ground that cannot tell, or none there. Must be called with the lock
// held.
func (w *World) deckUnderLocked(world uint8, x, y, z float32) (float32, bool) {
	p, ok := w.ground.(deckGround)
	if !ok {
		return 0, false
	}
	return p.PlacedSupport(world, x, y, z, petDeckUp, petDeckDown)
}

// petKeepsFightLocked reports whether a pet keeps fighting t, a target it has:
// one it may fight, not walled off from its owner, and its owner not past the
// pet break distance (petLost) from the pet. The send range (petLeash) is for
// taking a target on, not for keeping one: Live petition 5865 (jibrish,
// 2026-12-06): "Pets should stay where they were if in combat until told
// otherwise until a player hits the pet break distance" (it ran back once its
// owner was petLeash from the target).
func (w *World) petKeepsFightLocked(owner *Player, pet, t *NPC) bool {
	return petMayFight(pet, t) && distXZ(owner.X, owner.Z, pet.X, pet.Z) <= petLost && !w.walledOffLocked(owner, pet, t)
}

// petChooseTargetLocked lets go of a target that is gone, dead or its owner
// past the pet break distance (petKeepsFightLocked), and gives a pet without one what its stance takes on:
// the nearest creature fighting it (neutral, defensive, aggressive), or
// fighting or fought by its owner's group (defensive, aggressive: its owner,
// another player of the group or another's pet; the user, 2026-11-07: "group
// members pets should attack if on defensive or offensive if a group
// member(or their pets) attacks or is attacked"), or what its owner fights
// or has hurt (aggressive). With world.defensive_pets_wait a defensive pet
// takes on what has damaged it or one of them, and nothing else (petwait.go).
func (w *World) petChooseTargetLocked(ps *petState, now time.Time) {
	owner, pet := ps.owner, ps.npc
	if ps.target != 0 {
		t := w.NPCs[ps.target]
		if t == nil || !w.petKeepsFightLocked(owner, pet, t) || w.petTurnsBackLocked(ps, t) {
			ps.target = 0
			ps.letGo = true
		} else {
			return
		}
	}
	ps.sent, ps.pressed = 0, 0 // no target, so no order stands: what it takes by itself from here on was not sent at
	if ps.stance == petPassive || now.Before(ps.heldUntil) || !pet.petFights() {
		return
	}
	if pet.sheet.familiar() == familiarGuardian {
		w.guardianChooseLocked(ps) // only what hits it or its master (petition 1952)
		return
	}
	if ps.stance == petAggressive {
		if t := w.NPCs[owner.AttackTarget]; owner.Attacking() && petMayFight(pet, t) && !w.walledOffLocked(owner, pet, t) {
			ps.target, ps.pressed = t.ServerID, t.ServerID // petroute.go: not turned back before its fight begins
			return
		}
	}
	// whom it is called to, of the creatures in a fight round its owner (petfoes.go)
	best := w.petNearestFoeLocked(ps, func(npc *NPC) bool {
		if ps.stance == petDefensive && w.petsWait {
			return w.hurtPetsSideLocked(ps, npc) // only what has hurt one of them (petwait.go)
		}
		if npc.CurrentEnemy == pet.ServerID {
			return true
		}
		if ps.stance != petNeutral && // defensive or aggressive: the group's fights
			(npc.CurrentEnemy == owner.ServerID || fightsGroupMate(w, owner, npc) ||
				w.petAssistsGroupMateLocked(ps, npc) || groupPetsFight(w, ps, npc)) {
			return true
		}
		return ps.stance == petAggressive && (npc.struckBy(owner.ServerID) || w.petAssistsDamageLocked(ps, owner, npc))
	})
	if best != nil {
		ps.target = best.ServerID
	}
}

// guardianChooseLocked is a wizard's guardian's choice of a fight (petition 1952: the
// mastery's familiar attacks "when hit only"): out of passive, the nearest creature in
// reach fighting the guardian itself or its master, nothing else (no group's fight, no
// fight of its master's own choosing). Must be called with the lock held.
func (w *World) guardianChooseLocked(ps *petState) {
	owner, pet := ps.owner, ps.npc
	best := w.petNearestFoeLocked(ps, func(npc *NPC) bool {
		if w.petsWait {
			return len(npc.Threats) > 0 && (npc.hurt[pet.ServerID] || npc.hurt[owner.ServerID]) // petwait.go
		}
		return npc.CurrentEnemy == pet.ServerID || npc.CurrentEnemy == owner.ServerID
	})
	if best != nil {
		ps.target = best.ServerID
	}
}

// fightsGroupMate reports a creature fighting a player of the owner's group
// (petition 1132: "When a pets stance is set to aggressive if any players
// in the players group take damage, the pet should attack the mob hitting them"; a
// defensive pet's too since 2026-11-07). The creature must be within petAssist of
// the owner, as any the pet looks for. Must be called with the lock held.
func fightsGroupMate(w *World, owner *Player, npc *NPC) bool {
	if owner.GroupID == 0 {
		return false
	}
	m := w.Players[npc.CurrentEnemy]
	return m != nil && m.GroupID == owner.GroupID
}

// groupPetsFight reports a creature fighting another pet of the owner's group, or one
// such a pet fights (petition 1227: "pets should attack when other pets in the
// group attack/get hit. Pets in a group should be treated the same way as players in the
// group"): an aggressive or defensive pet's, as fightsGroupMate is for the group's
// players. Must be called with the lock held.
func groupPetsFight(w *World, ps *petState, npc *NPC) bool {
	owner := ps.owner
	if owner.GroupID == 0 {
		return false
	}
	g := w.groups[owner.GroupID]
	if g == nil {
		return false
	}
	for _, id := range g.Members {
		for _, mate := range []*petState{w.pets[id], w.sidePets[id]} { // and the animals beside them (stackcharm.go)
			if mate == nil || mate == ps || mate.npc == nil || mate.npc.Dead {
				continue
			}
			if npc.CurrentEnemy == mate.npc.ServerID ||
				mate.target == npc.ServerID && !w.petTurnsBackLocked(mate, npc) { // petroute.go
				return true
			}
		}
	}
	return false
}

// Defensive and aggressive pets assist a groupmate's auto-attack or threat.
// An aggressive pet also answers an actual hit in either direction, even
// when the mob stays on someone else and the groupmate has no threat.
func (w *World) petAssistsGroupMateLocked(ps *petState, npc *NPC) bool {
	owner := ps.owner
	if owner.GroupID == 0 {
		return false
	}
	g := w.groups[owner.GroupID]
	if g == nil {
		return false
	}
	for _, id := range g.Members {
		m := w.Players[id]
		if m == nil || m == owner {
			continue
		}
		if w.petAssistsDamageLocked(ps, m, npc) {
			return true // the hit may have killed the groupmate
		}
		if m.IsDead() {
			continue
		}
		if m.Attacking() && m.AttackTarget == npc.ServerID {
			return true
		}
		if npc.struckBy(m.ServerID) {
			return true // not for a heal alone, of someone it fights (healonly.go)
		}
	}
	return false
}

// petMeleeBlockedLocked keeps a grounded pet from swinging through another
// floor or the wall between adjacent rooms, even during a route retry delay.
func (w *World) petMeleeBlockedLocked(pet, target *NPC) bool {
	return w.petRoutesLocked(pet, target.X, target.Y, target.Z) &&
		(absf(target.Y-pet.Y) > routeLevel ||
			!w.inSightLocked(pet.World, pet.X, pet.Y, pet.Z, target.X, target.Y, target.Z))
}

// petFightLocked takes the pet to its target and fights it in rounds there.
func (w *World) petFightLocked(ps *petState, t *NPC, dt float32, now time.Time) {
	pet := ps.npc
	d := distXZ(pet.X, pet.Z, t.X, t.Z)
	if d > petReach || w.petMeleeBlockedLocked(pet, t) {
		if w.petFarTurnLocked(ps, t, now) { // its spells from wherever they reach (pettemplate.go)
			pet.stopMoving()
			pet.Facing = headingTo(t.X-pet.X, t.Z-pet.Z)
			return
		}
		x, z := pet.X, pet.Z
		if d > petReach {
			x = t.X + (pet.X-t.X)/d*(petReach-1)
			z = t.Z + (pet.Z-t.Z)/d*(petReach-1)
		}
		w.movePetLocked(pet, t.ServerID, x, z, t.X, t.Y, t.Z, max(pet.petPace(ps.owner, now), petRunSpeed), dt, now, true)
		w.fightUnstuckLocked(ps, t, now) // followstuck.go: left on another floor than its fight and its owner
		return
	}
	pet.fightStuck = time.Time{}
	ps.runAt = 0 // in reach: its next chase holds its spells again (pettauntfirst.go)
	pet.stopMoving()
	pet.Facing = headingTo(t.X-pet.X, t.Z-pet.Z)
	if w.petTemplateTurnLocked(ps, t, now) { // its template's abilities: casting, no melee (pettemplate.go)
		return
	}
	if t.Dead || w.NPCs[t.ServerID] != t || ps.target != t.ServerID {
		return // its taunt killed it
	}
	if ps.kind == petKindOurs && pet.sheet == nil && w.petTapLocked(ps, t, now) { // a necromancer's pet's life tap (pettap.go)
		return
	}
	length, delay, fx, hits := npcRound(pet)
	if ps.letGo || pet.RoundTarget != t.ServerID {
		// its round goes on through a back off, a kill or a change of target (as a
		// creature's: turnRoundLocked), so that no order gives it a swing before its
		// time; what fell due meanwhile is lost, but a hit of this very tick
		ps.letGo = false
		pet.loseDueHits(now.Add(-petHitGrace))
		pet.roundTurned = !pet.RoundStart.IsZero()
	}
	if pet.RoundTarget != t.ServerID {
		pet.RoundTarget = t.ServerID
		ps.rounds = 0
		ps.specialAt, ps.fightStart = time.Time{}, time.Time{}
	}
	if pet.RoundStart.IsZero() || !now.Before(pet.RoundStart.Add(length)) {
		next := pet.RoundStart.Add(length)
		if pet.RoundStart.IsZero() || pet.roundTurned || now.Sub(next) >= length {
			next = now
		}
		pet.RoundStart, pet.RoundHits, pet.roundTurned = next, 0, false
		breakNPCInvis(pet, "a swing") // a pet that fights is seen (invis.go)
		// a recorded kind's spell of the round goes first, as the reference server's
		// did, in the swing's moment (petrotation.go)
		if ps.kind != petKindOurs && w.petRoundSpellLocked(ps, t, ps.rounds+1, now) {
			return
		}
		w.broadcastNPCSwingLocked(pet, t.ServerID, uint32(delay/time.Millisecond), fx)
		ps.rounds++
		// every hit's procs as the round begins, before its hits (roundprocs.go)
		if w.petRoundProcsLocked(ps, t, len(hits), now) {
			return
		}
		w.petSpecialAfterSwingLocked(ps, now)
		if ps.taunts && ps.rounds%petTauntEvery == 0 && w.petTauntLocked(ps, t, now) {
			return
		}
	}
	if w.petSpecialDueLocked(ps, t, now) { // a spectre's instant (petrotation.go)
		return
	}
	if w.petTemplateSpecialLocked(ps, t, now) { // a charm template's crit (pettemplate.go)
		return
	}
	if w.petTemplateKickLocked(ps, t, now) { // its template's kick (pettemplate.go)
		return
	}
	for pet.RoundHits < len(hits) && !now.Before(pet.RoundStart.Add(hits[pet.RoundHits])) {
		pet.RoundHits++
		if w.petHitLocked(ps, t, now) {
			return
		}
	}
}

// petTauntLocked is the pet's taunt: its target's hate for it put above
// everyone else's, so it turns on the pet, and one more of the pet's hits
// (Grand Animation's grandAnimationTaunt). It reports a kill.
func (w *World) petTauntLocked(ps *petState, t *NPC, now time.Time) bool {
	pet := ps.npc
	if w.petSparesTankLocked(ps, t) { // a grouped tank keeps it (pettaunttank.go)
		return false
	}
	defer w.petTauntHateCutLocked(ps, t)() // an earth pet's taunt: 95% of its threat (pettaunthate.go)
	w.petTauntHateLocked(pet, t, false)    // the top of its hate and a margin, or its hate added (tauntadd.go)
	n := petMeleeHit(pet, t, meleeIntn)
	if ps.madeAs() == grandAnimation {
		n = grandAnimationTaunt
	}
	log.Printf("Pet: %s's %q taunts %s (round %d)", ps.owner.Name, pet.Name, t.Name, ps.rounds)
	w.showPetTauntLocked(pet, t.ServerID)
	pet.LastCombatTime = now
	return w.petDamageAsLocked(ps, t, n, now, numberSpell, hitMelee) // an ability's hit (numbertags.go): a strike
}

// petTauntFX is the visual a pet's taunt shows on its target: the Taunt
// spells' (spelleffect.fxdict of Taunt, Provoke and their kin). A taunt of
// hate alone showed nothing at all (the user, 2026-11-08: "i am not seeing the
// taunt fire though it may be").
const petTauntFX uint32 = 3483244074

// showPetTauntLocked shows everyone who sees the pet its taunt on target
// (0x00B1, as a creature's spell). Must be called with the lock held.
func (w *World) showPetTauntLocked(pet *NPC, target EntityID) {
	w.broadcastNPCSwingLocked(pet, target, 0, petTauntFX)
}

// petHitLocked is one of the pet's hits on its target; its template's proc
// (pettemplate.go) and its effects' procs (proc.go) are its round's, rolled at
// the round's start (petRoundProcsLocked). It reports a kill.
func (w *World) petHitLocked(ps *petState, t *NPC, now time.Time) bool {
	ps.npc.LastCombatTime = now
	if ps.npc.Charm != nil {
		// a charmed creature hits at its own strength, as a creature hits a
		// creature (charmedHitLocked), its charm template's melee_pct on it
		if w.petLandHitLocked(ps, t, ps.meleeOut(w.charmedHitLocked(ps.npc, t, meleeIntn)), now, false, numberMelee) {
			return true
		}
		// its procs were the round's, at its start (roundprocs.go)
		if w.petMarkHitLocked(ps, t, now) {
			return true
		}
		return w.creatureShieldOnPetLocked(ps, t, now)
	}
	n := petMeleeHit(ps.npc, t, meleeIntn)
	if ps.hitScale > 0 && ps.hitScale != 1 {
		n = int(math.Round(float64(n) * ps.hitScale)) // a recorded kind's (petrotation.go)
	}
	n = ps.meleeOut(n) // its template's melee_pct (pettemplate.go)
	if w.petDamageLocked(ps, t, n, now, numberMelee) {
		return true
	}
	// its procs were the round's, rolled at its start (roundprocs.go); a damage mark on its target (markhit.go)
	if w.petMarkHitLocked(ps, t, now) {
		return true
	}
	return w.creatureShieldOnPetLocked(ps, t, now) // creatureshield.go
}

// charmedHitLocked is a charmed creature's melee hit on a creature at its own
// strength ("they can stay mob strength", the user, 2026-11-02), as a creature
// hits a creature (guards.go's npcHitNPCLocked): a roll of its level, with
// what its effects add to its STR and DEX (its master's buffs), on a tank of
// the foe's level (npcHitOnPet's AC ten a level and AGI its level, with what
// the foe's own effects add), its level's damage share and its con's on the
// foe (npcHitLocked), as the foe's template takes it. Not the foe's con on
// it: a creature's hit takes none.
func (w *World) charmedHitLocked(pet, t *NPC, intn func(int) int) int {
	r := creatureRoll(pet.Level).withMods(pet.effectMods())
	m := t.creatureMods()
	top := int(math.Round(r.Top - r.ACSlope*float64(10*t.Level+m.AC) - agiSlope[archTank]*float64(t.Level+m.Agi)))
	hit := top - r.Width + intn(r.Width+1)
	return t.meleeTaken(w.npcHitLocked(pet, t.Level, max(hit, r.Floor, 1)))
}

// petDamageLocked is n of the pet's damage on its target, its owner's: the
// figure to the owner as the owner's (0x00DB, what made it kind, told as its
// pet's: numbertags.go), the target's hate for the pet, and on a kill the
// owner's XP and faction hits. It reports a kill.
func (w *World) petDamageLocked(ps *petState, t *NPC, n int, now time.Time, kind numberKind) bool {
	return w.petLandHitAsLocked(ps, t, n, now, true, kind, hitClassOf(kind))
}

// petDamageAsLocked is petDamageLocked of a hit on the side class (hitClass): an
// ability's strike told as a spell's figure is melee (deathhold.go).
func (w *World) petDamageAsLocked(ps *petState, t *NPC, n int, now time.Time, kind numberKind, class hitClass) bool {
	return w.petLandHitAsLocked(ps, t, n, now, true, kind, class)
}

// petLandHitLocked is petDamageLocked, balanced or landing as it is (a
// templated pet's taunt of a fixed figure: pettemplate.go).
func (w *World) petLandHitLocked(ps *petState, t *NPC, n int, now time.Time, balanced bool, kind numberKind) bool {
	return w.petLandHitAsLocked(ps, t, n, now, balanced, kind, hitClassOf(kind))
}

// petLandHitAsLocked is petLandHitLocked of a hit on the side class.
func (w *World) petLandHitAsLocked(ps *petState, t *NPC, n int, now time.Time, balanced bool, kind numberKind, class hitClass) bool {
	killed, _ := w.petHitTookAsLocked(ps, t, n, now, balanced, kind, class)
	return killed
}

// petHitTookLocked is petLandHitLocked's hit. It reports the damage too, not
// cut to the hit points left (tapTake).
func (w *World) petHitTookLocked(ps *petState, t *NPC, n int, now time.Time, balanced bool, kind numberKind) (killed bool, took int) {
	return w.petHitTookAsLocked(ps, t, n, now, balanced, kind, hitClassOf(kind))
}

// petHitTookAsLocked is petHitTookLocked of a hit on the side class.
func (w *World) petHitTookAsLocked(ps *petState, t *NPC, n int, now time.Time, balanced bool, kind numberKind, class hitClass) (killed bool, took int) {
	owner, pet := ps.owner, ps.npc
	if w.introHeldLocked(t.World, t.Instance) || w.npcsApartLocked(pet, t) {
		return false, 0 // across the water's edge: its melee, spells and their ticks lost (water.go)
	}
	sess := w.findSessionByEntityIDLocked(owner.ServerID)
	tell := func() {
		tid := uint32(0)
		if sess != nil {
			tid = w.objectIDForEntityLocked(sess, t.ServerID)
		}
		if tid == 0 || ps.kind != petKindOurs {
			// the reference server told its necromancer's zombie's, mummy's and
			// spectre's owner no hit of theirs (petrotation.go), and no client
			// is told a hit on what it does not hold (its owner gone, or the
			// target past its view's slots or out of its reach): the damage
			// meters count them all the same (dpsmeter.go's dpsUntoldLocked)
			w.dpsPetAddLocked(ps, dpsDamage, n) // a merc's own pet's: its merc's line (dpsmerc.go)
			return
		}
		told := kind.byPet()
		if dpsMercOfPet(ps) != 0 {
			told = kind.byMercPet() // a merc's own pet's, to the client alone (numbertags.go)
		}
		w.dpsByPetLocked(ps, func() {
			w.sendDamageIndicationAs(sess, sess.PlayerObjectID(), -n, tid, kind.byPet(), told)
		}) // a merc's own pet's: its merc's line (dpsmerc.go)
	}
	raw := n
	if balanced {
		n = w.petDealtLocked(pet, t, n) // balance.go (a dummy's as it is: unbalanced)
	}
	// the operator's formula for the hit's kind (dmgformula.go: pet_melee, pet_spell, ...)
	if pet.Charm != nil && kind == numberMelee {
		n = w.formulaByCharmed(pet, t, n, owner) // a creature's own strength (petformula.go)
	} else {
		n = w.formulaDamage(n, dmgIn{src: srcPet, kind: dmgKindOf(kind), an: pet, dn: t, owner: owner, raw: raw})
	}
	n = w.mercRoleDamage(ps.merc, n)
	if t.Dummy != NotDummy {
		// told, taken off nothing; the dummy's hate is the pet's (dummy.go)
		tell()
		w.dummyEngagedLocked(t, pet.ServerID, n, now)
		return false, n
	}
	if t.duelHeld() {
		return false, 0 // a Metal Moogie's countdown: nothing lands (metalmoogie.go, petition 1623)
	}
	if t.gukMini != nil {
		n = t.gukMini.followerHit(pet, n, kind, now)
	}
	n = w.npcTakesAsLocked(t, n, now, class)       // nothing while held at 1 (deathhold.go)
	w.tallyPetDamageLocked(t, owner, min(n, t.HP)) // killcredit.go: the owner's
	t.HP = max(t.HP-n, 0)
	tell()
	w.markHealPetLocked(pet, t, now) // markheal.go: a mark on it heals the pet
	w.updateAggro(t, pet.ServerID, n)
	w.rootBreakLocked(t, w.balanceLevelOf(pet)) // root.go
	log.Printf("Pet: %s's %q hit %s for %d (HP %d/%d)", owner.Name, pet.Name, t.Name, n, t.HP, t.MaxHP)
	if t.HP > 0 {
		w.hitLandedLocked(t, n, sess, pet.ServerID) // its heal at every hit that lands, its ward's answer (hitheal.go, ward.go)
		return false, n
	}
	t.Effects = nil
	w.killNPC(t)
	w.awardNPCKillLocked(sess, owner, t)
	if owner.AttackTarget == t.ServerID {
		owner.disengage()
	}
	if ps.target == t.ServerID {
		// its fight over; a kill of another (its damage over time left on
		// one it fought before, an area spell's others) leaves its fight on
		ps.target = 0
		ps.letGo = true
	}
	return true, n
}

// petMeleeHit is a pet's hit on a creature: a creature's roll of the pet's
// level (defence.go), its top less the target's defence as a tank's is
// (offence.go), never under the floor; what its effects add to its STR and
// DEX move the roll as a tank's do (offence.go's lines: STR the top and the
// floor, DEX the bottom, by petDexShare of the roll's width). Not measured:
// no pet's hits were recorded.
func petMeleeHit(pet, t *NPC, intn func(int) int) int {
	if hit, ok := sheetMeleeHit(pet, t, intn); ok {
		return hit // a workbook pet's weapon (petstats.go)
	}
	r := creatureRoll(pet.Level)
	m := pet.effectMods()
	def := t.meleeDefenceAt(0) + t.creatureDefence(pet.Level) // its effects' DEF mods, AC and AGI
	top := int(math.Round(r.Top - def))
	low := top - r.Width
	floor := r.Floor
	if m.Str != 0 || m.Dex != 0 {
		str := float64(m.Str)
		top = int(math.Round(r.Top - def + offHighSTR*str))
		low = min(low+int(math.Round(petDexShare*float64(m.Dex)*float64(r.Width))), top)
		floor += int(math.Floor(offFloorSTR * str))
	}
	hit := low + intn(top-low+1)
	return t.meleeTaken(max(hit, floor, 1)) // as the target's class template takes it (classtemplate.go)
}

// petDexShare is what a point of DEX raises the bottom of a pet's roll by, a
// share of the roll's width: a tank's (offence.go: the bottom's DEX term over
// the width a weapon's D gives the roll, the top's share of D less the
// bottom's), as a pet's roll has no weapon. 0.16% a point: 50 DEX lifts the
// bottom 8% of the way to the top.
var petDexShare = offenceArchs[archTank].LowShare * offLowDEX / (offHighD - offenceArchs[archTank].LowShare*offLowD)

// npcHitOnPet is a creature's hit on a pet: its roll on a tank of the pet's
// level, its AC NPCDefMod's estimate (ten a level) and its AGI its level,
// each with what its effects add (its own buffs and its owner's: the earth
// pet's skin and AGI lines, pettemplate.go), as a player's AC and AGI take
// off a creature's top (defence.go).
func npcHitOnPet(npc, pet *NPC, intn func(int) int) int {
	if pet.isMerc() {
		return mercHitOn(npc, pet, intn) // a player's AC and AGI (mercfight.go)
	}
	if pet.sheet != nil {
		return sheetHitOn(npc, pet, intn) // a workbook pet's armour and archetype (petstats.go)
	}
	r := npcMeleeRoll(npc)
	m := pet.effectMods()
	top := int(math.Round(r.Top - r.ACSlope*float64(10*pet.Level+m.AC) - agiSlope[archTank]*float64(pet.Level+m.Agi)))
	hit := top - r.Width + intn(r.Width+1)
	return max(hit, r.Floor, 1)
}

// creatureMods is what a creature's effects add to its stats in its fights,
// as a pet's do: the debuffs players and their pets put on it (the user,
// 2026-11-01: "yes make player debuffs count too"; until then a creature
// fought by its level alone, and an AC, STR, DEX or AGI debuff on one did
// nothing) and the buffs a charmed creature kept when it went free ("make
// the released mob's buffs count in its fights too"), each until it runs
// out, only the best of a line (bestOfLine). STR and DEX move its rolls as
// a pet's effects move its own (meleeRoll.withMods: on players, pets and
// guards), AC and AGI the hits on it as a player's take off a creature's
// (creatureDefence), a maximum its
// maximum hit points (syncEffectMaxHP); its resists were counted already
// (workbook.go's npcResistKindPct). STA, WIS, INT and CHA do not change its
// ordinary melee or HP; Touch of Cazic uses INT. Nothing for a pet: its effects
// count through effectMods.
func (n *NPC) creatureMods() StatMods {
	return n.creatureModsAt(time.Time{})
}

// creatureModsAt ignores expired effects at now. A zero time uses the effects
// as stored, for callers that rely on the effect system to expire them.
func (n *NPC) creatureModsAt(now time.Time) StatMods {
	var m StatMods
	if n.Owner != 0 {
		return m
	}
	for i, e := range n.Effects {
		if (!now.IsZero() && !now.Before(e.Until)) || !n.bestOfLine(i, now) {
			continue
		}
		m.sum(e.Mods)
	}
	return m
}

// bestOfLine is whether the NPC's i-th effect is the best of its line on it
// (the highest rank; of one rank the stronger, its stat changes' negatives
// the larger; then the first of equals), as only the best of a line counts
// on a player (buffline.go): two ranks of a debuff's line on a creature count
// as the higher. An effect of no line always counts.
func (n *NPC) bestOfLine(i int, now time.Time) bool {
	e := n.Effects[i]
	if e.Line == "" {
		return true
	}
	for j, o := range n.Effects {
		if j == i || (!now.IsZero() && !now.Before(o.Until)) || !sameLine(o.Line, e.Line) {
			continue
		}
		if o.Rank != e.Rank {
			if o.Rank > e.Rank {
				return false
			}
			continue
		}
		if so, se := debuffWeight(o.Mods), debuffWeight(e.Mods); so != se {
			if so > se {
				return false
			}
			continue
		}
		if j < i {
			return false
		}
	}
	return true
}

// debuffWeight is how much m takes off: the sum of its negative stat changes,
// as a positive figure.
func debuffWeight(m StatMods) int {
	n := 0
	for st := Stat(1); int(st) < len(statLineNames)-1; st++ {
		if st == StatRanged {
			continue // Pierce's (get): counted as itself
		}
		n += max(-m.get(st), 0)
	}
	return n
}

// creatureDefence is what a creature's AC and AGI effects take off an
// attacker's roll on it (an AC debuff: a negative, the roll higher): as a
// player's take off a creature's top (defence.go: the creature line's AC
// slope at the attacker's level, a tank's per point of AGI). Ours: no record
// of a creature's armour against a player exists.
func (n *NPC) creatureDefence(attackerLevel int) float64 {
	m := n.creatureMods()
	if m.AC == 0 && m.Agi == 0 {
		return 0
	}
	return creatureRoll(attackerLevel).ACSlope*float64(m.AC) + agiSlope[archTank]*float64(m.Agi)
}

// effectMods is what the NPC's effects add to its stats: a pet's own buffs
// and those cast on it, which its fights take (npcHitOnPet, petMeleeHit); a
// creature's are creatureMods.
func (n *NPC) effectMods() StatMods {
	// Group spells also land on pets. Resolve shared stats as on the owner.
	return sumEffectMods(n.Effects)
}

// petEnemyLocked is the pet a creature's current enemy is, when it is a pet
// it can still fight; nil otherwise.
func (w *World) petEnemyLocked(npc *NPC) *NPC {
	pet := w.NPCs[npc.CurrentEnemy]
	if pet == nil || pet.Owner == 0 || pet.Dead || pet.World != npc.World {
		return nil
	}
	return pet
}

// npcFightPetLocked is a creature's round on a pet, as on a player
// (npcRoundLocked): its swing to everyone who sees it, then its hits; the
// pet dies at 0 (petSystem takes it away). Out of its reach it runs at the
// pet as at a player (chaseLocked), so a pet backed off to its owner brings
// the creature along to the group (a player's petition 1280, 2026-11-08:
// "pets are dropping agro when you use pet back off command to bring mob to
// group": a pet more than 10 off was dropped at once); past its leash, or
// with the pet in another world, it gives up and goes home as from a player.
func (w *World) npcFightPetLocked(npc, pet *NPC, now time.Time) {
	npc.chase.forRoute(pet.ServerID)
	in, giveUp := w.chaseLocked(npc, pet.X, pet.Y, pet.Z, pet.VelX, pet.VelZ, now)
	if giveUp || pet.World != npc.World {
		if !w.turnFromGoneLocked(npc) { // as from a player (aiSystem)
			w.giveUpLocked(npc)
		}
		return
	}
	if !in {
		npc.loseDueHits(now) // closing in: no hit lands from out of reach
		if npc.tmpl != nil {
			w.templateFarTurnLocked(npc, pet.ServerID, now) // its casts from afar (classtemplate.go)
		}
		return
	}
	// in reach its moving and turning are the chase's, as at a player: it
	// closes in and then stands, its channel's run ended with its steps (the
	// rubberbanding of F3 20261031-061313, a run kept while it stood, cannot
	// come back: chaseLocked stops it when it stands)
	w.turnRoundLocked(npc, pet.ServerID) // its round goes on at a new enemy (rounds.go)
	if npc.tmpl != nil {
		w.templateTurnLocked(npc, pet.ServerID, now) // its casts at the pet; its rounds go on beside one (classtemplate.go)
	}
	if npc.tmpl != nil {
		defer func() {
			if !pet.Dead && !npc.Dead && npc.CurrentEnemy == pet.ServerID {
				w.templateSpecialLocked(npc, pet.ServerID, now) // its kick
			}
		}()
	}
	// its crit first, then its round, as at a player (rounds.go, critround.go)
	w.npcRoundAtLocked(npc, pet.ServerID, now, func() bool { return w.npcMeleeOnPetLocked(npc, pet, 100, false, now) })
}

// npcMeleeOnPetLocked is one melee hit of the creature's on a pet or a mercenary, at pct percent of
// its figure (100: as it is); ramp marks an area rampage's hit (arearampage.go), which rampages no
// further. It reports the fight with the pet over for this round: the pet dead, or a proc's or a
// shield's answer having ended it. Must be called with the lock held.
func (w *World) npcMeleeOnPetLocked(npc, pet *NPC, pct int, ramp bool, now time.Time) bool {
	if w.npcHitApartLocked(npc, pet.World, pet.X, pet.Y, pet.Z) {
		return false // across the water's edge (water.go)
	}
	src := npc.figures()                                                                                        // an add's are its creature's (summon.go)
	n := npc.shared(w.npcHitLocked(src, w.balanceLevelOf(pet), src.meleeOut(npcHitOnPet(src, pet, meleeIntn)))) // balance.go, then its class template
	n = w.petTakenLocked(pet, n)                                                                                // the pet's template's taken_pct (pettemplate.go)
	if fixed := npc.meleeFixed(); fixed > 0 {
		n = fixed // its template's fixed melee (melee_fixed), through any armour
	} else {
		n = w.formulaOnPet(npc, pet, n) // the operator's npc_melee, when its file covers pets (petformula.go)
	}
	n = w.icetombStackedLocked(npc, w.skyTwinsMeleeLocked(npc, n))
	n = w.gukMeleeLocked(npc, n, now)
	n = rampagePct(n, pct)                    // an area rampage's share (arearampage.go)
	n = w.mitigatePetMeleeLocked(pet, n, now) // its rune or stoneskin (workbook.go)
	w.npcHurtsPetLocked(npc, pet, n)
	pet.LastCombatTime = now
	log.Printf("Pet: %s hit the pet %q for %d (HP %d/%d)", npc.Name, pet.Name, n, pet.HP, pet.MaxHP)
	npc.meleeLanded(n, now) // unreached.go
	if !ramp {
		w.rampageLocked(npc, pet.ServerID, n, now) // an enraged creature's share on the second of its list (enrage.go)
	}
	if pet.HP == 0 {
		w.killNPC(pet)
		w.dropAggroLocked(pet.ServerID)
		log.Printf("Pet: %q killed by %s", pet.Name, npc.Name)
		return true
	}
	if w.creatureProcOnPetLocked(npc, pet, now) { // a template's melee proc (creatureshield.go)
		return true
	}
	w.bearerDefenceProcsLocked(pet, npc, now) // its heals and spell procs set off by a hit (npcprocs.go)
	return w.petShieldsLocked(pet, npc, now)  // its damage shield and defensive procs (dshield.go)
}

// retargetLocked turns a creature to its highest threat left, or to none.
func (w *World) retargetLocked(npc *NPC) {
	npc.CurrentEnemy = w.pickEnemyLocked(npc) // a preferred foe first (prefer.go)
	w.wakeNPCLocked(npc)                      // its next enemy, or its fight to put away (npcsets.go)
}

// landOnPetLocked is a beneficial spell on a pet: a heal now, and what lasts
// kept on it as the best of its line (putOnPetLocked; its heals tick in
// petEffectsLocked, its AC, AGI, STR and DEX count in its fights: pet.go's
// npcHitOnPet and petMeleeHit; its other stats a pet does not use).
func (w *World) landOnPetLocked(cs *castState, caster *Player, casterSess *session.Session, pet *NPC, now time.Time) {
	w.mercCallHelpLocked(caster, pet.ServerID, pet.World, pet.X, pet.Z) // a help on one fought calls the caster's mercs (merccall.go)
	cs = heroicHealCast(cs, caster)                                     // heroicmarks.go
	cs = cs.forBearer(false)                                            // its caster's parts alone are not a pet's (cast.go)
	// a spell that raises the maximum heals after the raise, as on a player
	// (landOnPlayerLocked), or a pet at full health would get none of it
	raises := cs.spell.Def.RaisesMaxHP()
	heal := func() {
		for _, e := range cs.spell.Def.Effects {
			if e.Kind != EffectHP {
				continue
			}
			switch n := spellAmount(e, caster); {
			case n > 0:
				// told whole at full health too (healLocked: petition 2016)
				was := pet.HP
				pet.HP = min(pet.HP+n, pet.MaxHP)
				w.healHateLocked(caster.ServerID, pet.ServerID, n)
				w.dpsWorthLocked(pet.HP-was, func() { w.tellAmountLocked(caster, casterSess, pet.ServerID, n, cs.spell.healKind()) }) // dpsheal.go
			case n < 0 && !e.Self && !pet.Dead:
				// its owner's blast on it (the alchemist's Destroy
				// Contraption, -20000: until 2026-11-01 a friendly spell's
				// hit on a pet was dropped and the contraption stood)
				pet.HP = max(pet.HP+n, 0)
				w.tellAmountLocked(caster, casterSess, pet.ServerID, n, cs.spell.hitKind())
				if pet.HP == 0 {
					log.Printf("Cast: %s's %q destroys the pet %q", caster.Name, cs.spell.Name, pet.Name)
					w.killNPC(pet)
				}
			}
		}
	}
	if !raises {
		heal()
	}
	// power given now (an enchanter's Power Boon, Jet, Surge: the wiki's
	// charmed tree that nukes again "as soon as it has a little bit more
	// power"), into the pet's own pool (charm.go, npcregen.go)
	for _, e := range cs.spell.Def.Effects {
		if e.Kind == EffectPower && !e.Self && pet.MaxPower > 0 {
			if n := spellAmount(e, caster); n > 0 && pet.Power < pet.MaxPower {
				was := pet.Power
				pet.Power = min(pet.Power+n, pet.MaxPower)
				w.dpsPowerByLocked(caster, pet.ServerID, pet.Power-was) // the meter's power given (dpsheal.go)
				if cs.spell.figures != figuresProc {
					w.noteBuffedLocked(caster.ServerID, pet.ServerID) // fightshare.go
				}
			}
		}
	}
	if ae := lasting(cs, caster, now); ae != nil {
		if ae.HPTick > 0 {
			ae.HoTSlot = hotSlot(&cs.spell) // its slot, as on a player (hot.go)
		}
		if ae.HPTick > 0 && !w.placePetHoTLocked(pet, ae, now) { // hot.go: a recast takes over the running one's tick
			log.Printf("Cast: %s's %q does not take on the pet %q: a stronger heal over time ticks", caster.Name, cs.spell.Name, pet.Name)
		} else if over := putOnPetLocked(pet, &cs.spell, ae); over != nil {
			log.Printf("Cast: %s's %q (rank %d) does not take on the pet %q: %q (rank %d) is on, line %s",
				caster.Name, cs.spell.Name, ae.Rank, pet.Name, over.Name, over.Rank, ae.Line)
			if casterSess != nil {
				w.sendColoredLocked(casterSess, fmt.Sprintf(lineStronger, pet.Name, over.Name), castRefusalRGB)
			}
		} else if cs.spell.figures != figuresProc {
			w.noteBuffedLocked(caster.ServerID, pet.ServerID) // fightshare.go
		}
		pet.syncEffectMaxHP()
	}
	if raises {
		heal()
	}
	log.Printf("Cast: %s's %q lands on the pet %q (%d/%d HP, %d effects)", caster.Name, cs.spell.Name, pet.Name, pet.HP, pet.MaxHP, len(pet.Effects))
}

// A pet's maximum hit points take its effects (the user, 2026-11-01, of the
// shaman's Avatar: "a one time max hp buff and massive stat buff"; until
// then a pet's maximum took none, so Avatar on a pet only healed it): MaxHP
// is its own (the balance's, its template's) plus what its effects add,
// effMaxHP. A raise's heal comes after it (landOnPetLocked); an effect's end
// takes its raise back within the pet's tick (petEffectsLocked), whatever
// took the effect off, its hit points kept within the lower maximum; the
// balance setting a pet's hit points again keeps the raise
// (applyBalanceLocked). A charmed creature set free keeps its effects and
// their raise until each runs out (the user, 2026-11-01: "is charm
// breaks/release the mob retains all buffs until they expire": charm.go's
// releaseCharmLocked puts it on the creatures' effects, effectSystem, which
// takes the raise back as they end); a creature's maximum takes its effects
// as a pet's does, a player's debuff on it too (creatureMods); a respawn is
// a new life, without them.

// effectsMaxHP is what the NPC's effects add to its maximum hit points: each
// effect's maximum and its hit point factor at the NPC's level, as a
// player's (MaxHPNow).
func (n *NPC) effectsMaxHP() int { return n.maxHPOf(n.effectMods()) }

// maxHPOf is effectsMaxHP of its effects as already summed.
func (n *NPC) maxHPOf(m StatMods) int { return m.MaxHP + m.HPFactor*n.Level }

// syncEffectMaxHP moves the NPC's maximum hit points by what its effects add
// now against what they added, its hit points kept within it.
func (n *NPC) syncEffectMaxHP() { n.setEffectMaxHP(n.effectsMaxHP()) }

// setEffectMaxHP is syncEffectMaxHP with what its effects add already summed,
// less what a ceiling on it takes (petCap).
func (n *NPC) setEffectMaxHP(add int) {
	top := n.ownMaxHP() + add
	held := 0
	if c, ok := n.petCap(); ok {
		held = max(top-c, 0)
	}
	if add == n.effMaxHP && held == n.heldMaxHP {
		return
	}
	n.MaxHP = max(top-held, 1)
	n.effMaxHP, n.heldMaxHP = add, held
	n.HP = min(n.HP, n.MaxHP)
}

// ownMaxHP is the NPC's maximum hit points without what its effects add or a
// ceiling takes.
func (n *NPC) ownMaxHP() int { return n.MaxHP - n.effMaxHP + n.heldMaxHP }

// petCap is the ceiling a sethp with cap_pets holds the NPC's maximum under,
// and whether one does.
func (n *NPC) petCap() (int, bool) {
	for _, e := range n.Effects {
		if e.SpellID == setHPCapSpellID && e.Rules.HPCapped {
			return max(e.Rules.HPCap, 1), true
		}
	}
	return 0, false
}

// dropEffectMaxHP takes back what the NPC's effects added to its maximum (a
// respawn: its effects gone with its life).
func (n *NPC) dropEffectMaxHP() {
	if n.effMaxHP == 0 && n.heldMaxHP == 0 {
		return
	}
	n.MaxHP = max(n.ownMaxHP(), 1)
	n.effMaxHP, n.heldMaxHP = 0, 0
	n.HP = min(n.HP, n.MaxHP)
}

// putOnPetLocked keeps a beneficial spell's lasting effect on a pet, only the
// best of its line counting as on a player (buffline.go), now that a pet's
// stats count: under an effect of its line of a higher rank, or of a nested
// line that covers it, it does not take (that effect given back); else it
// takes off what it would take off a player (lineDrops: its line's lower
// ranks, a nested line it covers) and an earlier cast of the same spell, and
// goes on (the same rule as a player's since 2026-11-12: a merc's Blessing
// and Minor Blessing, its Ice and Lightning Ward, had all stayed on it).
func putOnPetLocked(pet *NPC, spell *CastSpell, ae *ActiveEffect) (over *ActiveEffect) {
	ae.Line, ae.Rank, ae.Exclusive = EffectLine(spell), lineRank(spell), spell.Def.Exclusive
	if e := lineVerdict(pet.Effects, ae); e != nil && !mayGoUnder(pet.Effects, ae) { // one that outlasts it waits under it (buffwait.go)
		return e // as on a player (buffline.go): a higher rank, a nested line that covers it
	}
	drop := lineDrops(pet.Effects, ae)
	left := pet.Effects[:0]
	for _, e := range pet.Effects {
		if e.SpellID != ae.SpellID && !slices.Contains(drop, e.SpellID) {
			left = append(left, e)
		}
	}
	for i := len(left); i < len(pet.Effects); i++ {
		pet.Effects[i] = nil
	}
	pet.Effects = append(left, ae)
	return nil
}

// petEffectsLocked takes off a pet's effects that are over and runs their
// heals' ticks.
func (w *World) petEffectsLocked(ps *petState, now time.Time) {
	pet := ps.npc
	left := pet.Effects[:0]
	for _, ae := range pet.Effects {
		if !now.Before(ae.Until) || !endTimedPartsOnNPC(pet, ae, now) { // a part's own time (parts.go)
			continue
		}
		left = append(left, ae)
		if ae.HPTick <= 0 && ae.PowerTick <= 0 || ae.NextTick.IsZero() || now.Before(ae.NextTick) {
			continue
		}
		if npcHoTHeld(pet, ae, now) { // a stronger heal of its slot ticks: this one waits (hot.go)
			ae.NextTick = w.nextRegularTick(ae.NextTick, now)
			continue
		}
		ae.NextTick = ae.NextTick.Add(effectTick)
		n, pw := ae.HPTick, ae.PowerTick // once a tick, the first too (hot.go's doc, jibrish 2026-12-08)
		if n > 0 {
			was := pet.HP
			pet.HP = min(pet.HP+n, pet.MaxHP)
			w.healHateLocked(w.hotHaterLocked(ae, pet.ServerID), pet.ServerID, n)   // the pet's own (hothate.go)
			w.noteBuffedLocked(ae.Caster, pet.ServerID)                             // its caster took part all the same (fightshare.go)
			w.dpsWorthLocked(pet.HP-was, func() { w.tellNPCHoTLocked(pet, ae, n) }) // hotfigures.go; the meter's, what it restored (dpsheal.go)
		}
		if pw > 0 && pet.MaxPower > 0 && pet.Power < pet.MaxPower {
			was := pet.Power
			pet.Power = min(pet.Power+pw, pet.MaxPower)              // its power over time (charm.go: what its master gives it)
			w.dpsPowerLocked(ae.Caster, pet.ServerID, pet.Power-was) // dpsheal.go
		}
	}
	pet.Effects = left
	// a raise that ended (or went another way) taken back: syncEffectMaxHP,
	// summed again only when an effect changed (linecache.go)
	pet.setEffectMaxHP(pet.maxHPOf(ps.modsMemo.sum(pet.Effects)))
}

// sendSetPet is 0x007E: the pet's id, one raw u32 into m_petId.
func sendSetPet(sess *session.Session, id uint32) {
	sendGroupMsg(sess, protocol.OpcodeSetPet, func(b *buffer.Writer) { b.WriteUint32(id) })
}

// sendClearPet is 0x007F, no payload: m_petId -1, the pet's name cleared.
func sendClearPet(sess *session.Session) {
	sendGroupMsg(sess, protocol.OpcodeClearPet, func(*buffer.Writer) {})
}

// sendNoCollideAdd is 0x1003: one {name, id} onto the non-collide list.
func sendNoCollideAdd(sess *session.Session, name string, id uint32) {
	sendGroupMsg(sess, protocol.OpcodeNoCollideAdd, func(b *buffer.Writer) {
		writeName8(b, name)
		b.WriteUint32(id)
	})
}

// sendNoCollideRemove is 0x1004: the entry of that id off it.
func sendNoCollideRemove(sess *session.Session, id uint32) {
	sendGroupMsg(sess, protocol.OpcodeNoCollideRemove, func(b *buffer.Writer) { b.WriteUint32(id) })
}

// ItemSummon is what a summoning item's use came to (SummonByItem).
type ItemSummon int

const (
	ItemSummonNone ItemSummon = iota // no player, a dead one, or no body for the pet
	ItemSummoned
	ItemPetOut     // the item's own pet is out already
	ItemPetResting // not before notBefore
)

// PetName is the name of the session's player's pet out, false for none (handlers/itemspell.go's lines).
func (w *World) PetName(sess *session.Session) (string, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return "", false
	}
	ps := w.pets[p.ServerID]
	if ps == nil || ps.npc == nil || ps.npc.Dead {
		return "", false
	}
	if ps.renamed {
		return ps.npc.Name, true // the name its owner gave it (petrename.go)
	}
	return petName(ps.npc.Name), true
}

// SummonByItem brings a summoning spell's pet as an item's use, with no cast
// (handlers/guenhwyvar.go): as the spell's landing does (summonPetLocked), a
// pet of another kind replaced. The item's own pet out, or the time before
// notBefore, brings nothing.
func (w *World) SummonByItem(sess *session.Session, spell CastSpell, now, notBefore time.Time) ItemSummon {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() || p.respawnPending() {
		return ItemSummonNone
	}
	name := petSpellName(spell.Name)
	if s := w.templates.sheets[spell.SpellID]; s != nil && s.Name != "" {
		name = s.Name
	}
	if old := w.pets[p.ServerID]; old != nil && old.npc != nil && !old.npc.Dead && old.madeAs() == petName(name) {
		return ItemPetOut
	}
	if now.Before(notBefore) {
		return ItemPetResting
	}
	w.summonPetLocked(&castState{spell: spell, caster: p.ServerID}, p, sess, now)
	if ps := w.pets[p.ServerID]; ps == nil || ps.npc == nil || ps.madeAs() != petName(name) {
		return ItemSummonNone
	}
	return ItemSummoned
}
