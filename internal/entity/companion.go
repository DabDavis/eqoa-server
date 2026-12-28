package entity

import (
	"log"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/eqoa/server/internal/database"
)

// companion.go — a creature and its own pet fight as one (the owner, 2026-11-09:
// "the mobs that have pets dont protect them or attack they are treated as not
// pets").
//
// What ties a pet to an NPC owner on this server: nothing but the rows. No
// table links two NPCs (npcsocial helps by name and faction; campspawns groups
// a camp's kinds), no class template summons (templateKindTakes refuses a
// summoning, and the Charmable Mobs page's "these minions" are summoned by
// nothing here), and an NPC's Owner is only ever a player. What the rows hold
// (the production server's of 2026-11-09, 61,254 NPCs): 229 rows of 23 names a pet goes
// by (Companion Spirit 172, decaying minion 15, undead minion 10, spectral
// minion 5, Familiar 3, "Goran's pet", "Minion of Krrgar", "Servant of
// Vorin", ...), the captures and dumps they came from having caught a
// caster's pet beside it: 196 of them stand within 10 of a creature that is no
// pet (half within 1.7, nine in ten within 3.1), the other 33 alone. The
// owners so found are the casters the live game gave pets: goblin witch
// doctors, gnoll shamans and spiritists, hobgoblin oracles, froglok shamans
// with their Companion Spirits, necromancers with their minions.
//
// So the pairs are read off the rows at their spawns (linkCompanionsLocked,
// again whenever the world's NPCs change in number): an NPC whose name is a
// pet's (companionName) is the companion of the creature its name names
// ("<owner>'s pet", "Servant of <owner>": the name, or its first or last
// words, punctuation aside, companionNamesOwner) within companionNamedReach of
// its spawn, else of the nearest creature within companionReach of it on its
// floor (companionHeight); never one
// that is a pet itself, has the NPC bit (0x80: a merchant or a quest giver,
// who fights no one), is a training dummy, a spawn-only original or a GM's
// copy; and no kind a pet's word names that is no one's pet (companionNotPets).
// A GM trigger's resummon names a pair too ("Tunare calls Wrath of the Mother
// back": gmcompanions.go's SetTriggerCompanions), as a pet's name names its
// owner. A GM's copy of a creature brings copies of its companions, paired with
// it alone (gmcompanions.go).
// The live game's caster fought with its pet beside it, and now:
//   - the pet walks with its owner as it wanders (companionsFollowLocked,
//     2026-11-11), and does not wander of itself (movement.go's whyCompanion);
//   - a hostile act on either one (updateAggro: a hit, a spell, a resisted
//     charm) or either one noticing a player (aggro.go) brings the other into
//     the fight against the same foe (companionJoinLocked), whoever did it: a
//     player, or a player's pet (sent at its owner, as socialaggro.go sends its
//     helpers);
//   - the owner giving up and going home takes its pets home with it
//     (giveUpLocked);
//   - the owner's death takes its pets with it, each laid down dead where it
//     stands (masterdeath.go: its death played, its body gone a few seconds
//     later, a corpse of nothing; until 2026-11-10 gone at once with no death
//     seen), and its return brings them back with it (respawnNPCLocked).
// A pet charmed by a player is the player's while the charm holds and is no one
// else's companion (companionFighter); a player's pets and charmed creatures
// are never paired, and town guards' assist (socialaggro.go) is untouched.

// companionReach is how near a creature's spawn its unnamed pet spawns, and
// companionNamedReach how near one whose name names its owner. companionHeight
// is how far over or under it an unnamed pet may be: past it, it is on another
// floor and beside nobody there (Live petitions 7817, 7819; jibrish, 2026-12-28).
// Of the 26 pairs of the production server 23 stand within 1, one 5 apart, and
// two were 16 apart, a floor of a keep and of a mine between them.
const (
	companionReach      float32 = 4
	companionNamedReach float32 = 40
	companionHeight     float32 = 8
)

// companionFollowAt is the most a pet keeps off its owner as it walks with it
// (companionsFollowLocked): its place beside it at the spawns, nearer when
// that was further; companionCatchUp is how far behind it hurries, half as
// fast again, as a player's pet does (followslot.go's followLocked).
const (
	companionFollowAt float32 = 3
	companionCatchUp  float32 = 8
)

// companionNotPets are the kinds a pet's word names that are no one's pet
// (database.NPCClassKey's keys): Zaoran Plateau's Blood Thirsty Minion camps
// (tools/guidegaps/zp-minions.json: "the new Blood Thirsty Minion camps", a
// creature of their own, 20 rows standing in fives with no caster near), and
// a village's animal (Qeynos hills' "village pet" among the farmers). Read as
// pets, they were the owner's "pets not connected to their master"
// (2026-11-11): a third of the 60 the log counted with none. And Mistmoore's
// glyphed familiars, a kind the guides of 2006 have one clear from a room
// (QuestMasters id312 and GameFAQs: "Clear the room of the glyphed familiars").
var companionNotPets = map[string]bool{
	"blood thirsty minion": true,
	"glyphed familiar":     true,
	"village pet":          true,
}

// companionWords are the words a pet's name ends in (any case; "primal spirit": the
// clan kolbok mystics' pets, petition 2654). "servant"
// only names an owner's ("Moogie's Servant", "Servant of Vorin": the
// companionOwnerName forms): alone it is a kind of creature here (dark
// servants, slith tar servants, tower servants, 70 rows mostly standing alone).
var companionWords = regexp.MustCompile(`(?i)(^|[\s'])(pet|minion|familiar|thrall|companion spirit|primal spirit)$`)

// companionOwnerName is the owner a pet's name names: "Goran's pet" Goran,
// "Minion of Krrgar" Krrgar, "" for none.
var companionOwnerName = regexp.MustCompile(`(?i)^(?:(.+)'s (?:pet|minion|familiar|servant|thrall)|(?:pet|minion|familiar|servant|thrall) of (.+))$`)

// companionKinds are the kinds whose every creature is a caster's pet though
// no word of its name says so, by the word its owners' names end in
// (database.NPCClassKey's keys): Guk's Mummified Guardians, the necromancers'
// (a player's petition 1832, 2026-11-12, "same with the Necs and their pets":
// 47 rows, most within 2 of a froglok or ghoul necromancer, a few 6 to 7.4
// off one, so they find their owner as a named pet does, companionNamedReach).
var companionKinds = map[string]string{
	"mummified guardian": "necromancer",
	"elder spirit":       "shaman",
}

// companionOwnerOnly are the companionKinds whose creature is a pet only beside
// an owner its kind's word names (no nearest creature in its stead): Guk's elder
// spirits are its shamans' (Heirloom petition 2291, 2026-11-17, "Elder
// Spirits in Guk Instance are lootable and should not be since they are pets":
// each of the four stands 1.5 to 1.8 off a froglok yun or guk shaman, or within
// 16 of one), while the Tower of Phantoms' two elder spirits stand among its
// spirits with no shaman near, creatures of their own (their robe, 1599).
var companionOwnerOnly = map[string]bool{
	"elder spirit": true,
}

// companionPetKinds are the kinds whose every creature is a pet though no word of its name says so, with no owner's
// word: each the pet of the creature beside it (companionReach), as an unnamed pet's. Feral Spirits are the creature
// shamans' (petition 1846, 2026-11-12, "All feral spirits in Runneye instance our neutral and not
// aggressive": npcaggro had them as players' pets; of 157 rows, 100 stand within 5 of a gnoll, goblin or Tae Ew
// shaman, an oracle, a seer, a mystic or a spiritmaster, the rest alone).
//
// Howling Death is a necromancer's (ticket 2009, 2026-11-13, "Guk instance - Howling Death isn't tethered to
// Rubik and is neutral faced"): all six rows stand 0.7 to 2.05 off their owner (Rubbip in Guk and his instance copy,
// Lothaxe, Amandon, two ambassadors).
//
// And the other pets' names the seed's npcaggro rows named in the instances (the coordinator, 2026-11-13, after ticket
// 2009), each the pet of the creature beside it as it stands in the open world: Kindred Spirits (151 rows, most 1-3 off
// an orc augur or prophet, a spiritfeather aviak, a snowfist, Freezeblood, baga or gnoll mystic, a goblin seer or shaman,
// a Tae Ew shaman), Fire Elementals (3, each 1.1-1.6 off a mage or Lord Usael), Decaying and Wilting Flesh (by lesser
// ghouls) and Swarming Bones (by its froglok bonecaster).
//
// Ancient Death is a necromancer's too, as Howling Death is (Heirloom petition 2505, 2026-11-20, "In the Warrens
// instance, Ancient Death isn't tethered to Minion of Krrgar"): the open world's stands 1.6 off Necromancer Warpheus,
// the Warrens' 1.87 off the clan kolbok mystic whose pet Minion of Krrgar is (no Krrgar near: the nearest creature's),
// so the three fight as one. The fire elementals' smaller kinds are their casters' as the Fire Elementals are (Live
// petition 5369, 2026-11-20, the Nasehir camp south of Freeport: "his fire elemental isn't tethered to him"): the
// Fire Elementaling 1.41 off Nasehir Kresni, the two Fire Elementalkin 1.7 off a skeleton scholar and 1.78 off a
// Gal`Saris magician.
//
// Frenzied Spirits are the creature shamans' too (Heirloom petition 2736, 2026-11-23, a Clan Kolbok camp: "pets
// that do not aggro when their master does; pets are not tied to master mob"): of the 98 rows, most stand 0.1 to 4
// off a clan kolbok shaman or mystic, a Tendora-Buki ispusar, a kappa or grizz shaman, a ratman spiritist or a
// prophet of Rolfron; the rest alone, no one's.
//
// Vigilant Spirits are the creature shamans' too (Heirloom petition 2871, 2026-11-24, the Atesh-Ah camp on Odus:
// "the spiritists aren't actually summoning their vigilant spirits ... the spirits are not hostile and only attack
// when they or another spirit are attacked"; Vigilant Spirit is the shaman's pet spell): of the 135 rows, 86 stand
// within 4 of a creature, most 0.3 to 2 off a Tae Ew hierophant, an Atesh-Ah spiritist or embalmer, an ice goblin
// or lizardman shaman, or a skullseer; the rest (Permafrost's, petition 1493's npcsocial row) alone, no one's.
var companionPetKinds = map[string]bool{
	"frenzied spirit":   true,
	"vigilant spirit":   true,
	"feral spirit":      true,
	"howling death":     true,
	"ancient death":     true,
	"kindred spirit":    true,
	"fire elemental":    true,
	"fire elementaling": true,
	"fire elementalkin": true,
	"decaying flesh":    true,
	"wilting flesh":     true,
	"swarming bones":    true,
}

// companionName is whether an NPC's name is a pet's.
func companionName(name string) bool {
	name = strings.TrimSpace(name)
	key := database.NPCClassKey(name)
	if companionNotPets[key] {
		return false
	}
	if companionKinds[key] != "" || companionPetKinds[key] {
		return true
	}
	return companionWords.MatchString(name) || companionOwnerName.MatchString(name)
}

// companionFold is a name as companionNamesOwner compares it: lower case, its
// letters and digits alone, one space between its words ("Tal'Thir" and
// "Tal Thir" alike).
func companionFold(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
			continue
		}
		space = true
	}
	return b.String()
}

// companionNamesOwner is whether a pet's name's owner (named, from
// companionOwnerName) is the creature called owner: the same name, or its
// first or last words ("Servant of Vorin" High Priest Vorin's, "maiden's
// servant" the Dawn Maiden's, "Minion of Vhi'zan" Vhi'zan Kaah's), punctuation
// aside ("Servant of Tal Thir" Tal'Thir's).
func companionNamesOwner(named, owner string) bool {
	n, o := companionFold(named), companionFold(owner)
	if n == "" || o == "" {
		return false
	}
	return n == o || strings.HasPrefix(o, n+" ") || strings.HasSuffix(o, " "+n)
}

// companionFighter is whether an NPC takes part in a pair at all: a creature
// of its own (no player's pet, no charm), that fights (no NPC bit, no dummy),
// and is of a row (no GM's copy, no spawn-only original) or a dungeon
// instance's copy of one (dungeons.go: a player's petition 1832, 2026-11-12,
// "shamans aren't tied to their pets" in Guk's instance; a copy pairs with the
// copies of its own instance alone, linkCompanionsLocked's cell).
//
// A GM's spawn (SpawnGMCopy) takes part too, but only in the pair its spawning
// made (gmCompanionOf: gmcompanions.go), never one read off the spawns.
//
// A pet a creature summoned (creaturepets.go: petOf) takes part too, in the pair its making made alone.
func companionFighter(n *NPC) bool {
	return n != nil && n.Owner == 0 && n.Charm == nil && n.NPCType&0x80 == 0 && n.Dummy == NotDummy &&
		(!n.Temporary || n.Instance != 0 || n.GMSpawn || n.petOf != 0) && !n.SpawnOnly
}

// companionPetRuleLocked is whether a creature called name is a pet by its name
// (companionName, or a GM trigger's resummon: gmcompanions.go), the owner's name
// its name (or the trigger) names ("" none), and whether it is a pet only beside
// that owner (companionOwnerOnly; a trigger's always). Must be called with the
// lock held.
func (w *World) companionPetRuleLocked(name string) (pet bool, named string, ownerOnly bool) {
	// a name's answer once (companionRules; dropped when the triggers' pets
	// change): its expressions over every creature's name were most of a
	// relink, Live's roam turns of 300-600 ms on each (2026-11-18)
	if r, ok := w.companionRules[name]; ok {
		return r.pet, r.named, r.ownerOnly
	}
	pet, named, ownerOnly = w.companionPetRuleUncachedLocked(name)
	if w.companionRules == nil {
		w.companionRules = map[string]companionRule{}
	}
	w.companionRules[name] = companionRule{pet, named, ownerOnly}
	return pet, named, ownerOnly
}

// companionRule is companionPetRuleLocked's answer for a name.
type companionRule struct {
	pet       bool
	named     string
	ownerOnly bool
}

// companionPetRuleUncachedLocked is companionPetRuleLocked's answer, worked out.
func (w *World) companionPetRuleUncachedLocked(name string) (pet bool, named string, ownerOnly bool) {
	key := database.NPCClassKey(name)
	if by := w.triggerPets[key]; by != "" {
		return true, by, true
	}
	if !companionName(name) {
		return false, "", false
	}
	if m := companionOwnerName.FindStringSubmatch(strings.TrimSpace(name)); m != nil {
		named = strings.TrimSpace(m[1] + m[2])
	} else if k := companionKinds[key]; k != "" {
		named = k
	}
	return true, named, companionOwnerOnly[key]
}

// companionScore is how good an owner o is for pet (lower better), false when it
// is none: the owner its name names within companionNamedReach before any other,
// else (unless ownerOnly) the nearest within companionReach on its floor
// (companionHeight).
func companionScore(pet, o *NPC, named string, ownerOnly bool) (float32, bool) {
	d := distXZ(pet.SpawnX, pet.SpawnZ, o.SpawnX, o.SpawnZ)
	switch {
	case named != "" && d <= companionNamedReach && companionNamesOwner(named, o.Name):
		return d - companionNamedReach - companionReach, true
	case d <= companionReach && !ownerOnly && absf(pet.SpawnY-o.SpawnY) <= companionHeight:
		return d, true
	}
	return 0, false
}

// linkCompanionsLocked reads the pairs off the NPCs' spawns (the file's doc),
// when the world's NPCs changed in number since it last did. It asks the NPCs
// that may be pets (every copy, and the rows called by a pet's name) and those
// spawning round each, found where they are filed (npcfind.go), not every NPC
// in the world, which was 17 ms of the turn after each one that came or went.
// Must be called with the lock held.
func (w *World) linkCompanionsLocked() {
	if w.companionsAt == len(w.NPCs) && w.companionOf != nil {
		return
	}
	w.companionsAt = len(w.NPCs)
	w.companionOf = map[EntityID]EntityID{}
	w.companions = map[EntityID][]EntityID{}
	for _, n := range w.paired { // the pairs before, whatever became of their NPCs
		n.petPaired, n.ownsPets = false, false
	}
	clear(w.paired)
	w.paired = w.paired[:0]
	w.syncNPCFindLocked()
	var pets []*NPC
	others := w.companionScratch[:0] // the other fighters among the copies: an instance's creatures
	for _, n := range w.find.copies {
		if !companionFighter(n) {
			continue
		}
		if n.petOf != 0 {
			// a pet its owner summoned: its owner's, no other (creaturepets.go)
			if o := w.NPCs[n.petOf]; o != nil && companionFighter(o) {
				w.pairLocked(n, o)
			}
			continue
		}
		if n.GMSpawn {
			// a GM's spawn: the pair its spawning made, no other (gmcompanions.go)
			if o := w.NPCs[n.gmCompanionOf]; n.gmCompanionOf != 0 && o != nil && o.GMSpawn && companionFighter(o) {
				w.pairLocked(n, o)
			}
			continue
		}
		if pet, _, _ := w.companionPetRuleLocked(n.Name); pet {
			pets = append(pets, n)
			continue
		}
		others = append(others, n)
	}
	for _, n := range w.petRowsLocked() {
		if companionFighter(n) {
			pets = append(pets, n)
		}
	}
	// the copies in the cells a pet looks in (its own and the eight round it):
	// the rest are never asked, and the rows are filed by theirs
	type cell struct {
		spawnCell
		world uint8
		inst  uint32
	}
	near := map[cell]bool{}
	for _, pet := range pets {
		if len(others) == 0 || pet.Instance == 0 {
			continue // a copy that fights is an instance's (companionFighter)
		}
		c := spawnCellAt(pet.SpawnX, pet.SpawnZ)
		for dx := int32(-1); dx <= 1; dx++ {
			for dz := int32(-1); dz <= 1; dz++ {
				near[cell{spawnCell{c.x + dx, c.z + dz}, pet.World, pet.Instance}] = true
			}
		}
	}
	grid := map[cell][]*NPC{}
	if len(near) > 0 {
		for _, n := range others {
			if c := (cell{spawnCellAt(n.SpawnX, n.SpawnZ), n.World, n.Instance}); near[c] {
				grid[c] = append(grid[c], n)
			}
		}
	}
	clear(others) // no NPC kept alive by the scratch
	w.companionScratch = others[:0]
	for _, pet := range pets {
		_, named, ownerOnly := w.companionPetRuleLocked(pet.Name)
		reach := companionReach // how far companionScore can find its owner
		if named != "" {
			reach = companionNamedReach
		}
		var owner *NPC
		best := float32(math.MaxFloat32)
		c := spawnCellAt(pet.SpawnX, pet.SpawnZ)
		for dx := int32(-1); dx <= 1; dx++ {
			for dz := int32(-1); dz <= 1; dz++ {
				at := spawnCell{c.x + dx, c.z + dz}
				for _, o := range w.find.cells[at] {
					if o.World != pet.World || o.Instance != pet.Instance || distXZ(pet.SpawnX, pet.SpawnZ, o.SpawnX, o.SpawnZ) > reach ||
						!companionFighter(o) || w.find.pets[o.ServerID] != nil {
						continue
					}
					if score, ok := companionScore(pet, o, named, ownerOnly); ok && score < best {
						owner, best = o, score
					}
				}
				for _, o := range grid[cell{at, pet.World, pet.Instance}] {
					if score, ok := companionScore(pet, o, named, ownerOnly); ok && score < best {
						owner, best = o, score
					}
				}
			}
		}
		if owner != nil {
			w.pairLocked(pet, owner)
		}
	}
	log.Printf("Companions: %d creatures' pets beside them, of %d NPCs named as pets", len(w.companionOf), len(pets))
}

// pairLocked makes pet owner's: the maps, and each NPC's own word of it
// (NPC.petPaired, ownsPets), which the wander goes by. Must be called with the
// lock held.
func (w *World) pairLocked(pet, owner *NPC) {
	w.companionOf[pet.ServerID] = owner.ServerID
	w.companions[owner.ServerID] = append(w.companions[owner.ServerID], pet.ServerID)
	pet.petPaired, owner.ownsPets = true, true
	w.paired = append(w.paired, pet, owner)
}

// walkedByOwnerLocked reports npc a creature's own pet, whom its owner's wander
// moves: companionOf's answer, off the NPC itself (the wander asks it of every
// creature near a player every tick). Between a change of the pairs and their next
// look nobody is one, as companionOf holds nothing then. Must be called with the
// lock held.
func (w *World) walkedByOwnerLocked(npc *NPC) bool { return npc.petPaired && w.companionOf != nil }

// companionMasterLocked is the creature npc is the pet of (the pairs, linkCompanionsLocked), nil for none.
// Must be called with the lock held.
func (w *World) companionMasterLocked(npc *NPC) *NPC {
	if !companionFighter(npc) {
		return nil
	}
	w.linkCompanionsLocked()
	o, ok := w.companionOf[npc.ServerID]
	if !ok {
		return nil
	}
	if m := w.NPCs[o]; m != nil && companionFighter(m) {
		return m
	}
	return nil
}

// companionPartnersLocked is every NPC fighting as one with npc: its pets, or
// its owner and the owner's other pets; none when it is in no pair. Must be
// called with the lock held.
func (w *World) companionPartnersLocked(npc *NPC) []*NPC {
	w.linkCompanionsLocked()
	owner := npc.ServerID
	if o, ok := w.companionOf[npc.ServerID]; ok {
		owner = o
	}
	ids := append([]EntityID{owner}, w.companions[owner]...)
	if len(ids) == 1 {
		return nil
	}
	var out []*NPC
	for _, id := range ids {
		if n := w.NPCs[id]; id != npc.ServerID && n != nil && companionFighter(n) {
			out = append(out, n)
		}
	}
	return out
}

// companionJoinLocked brings npc's partners into its fight against attacker
// (a player, or a player's pet itself), each alive, in its world and
// not already fighting that one. Must be called with the lock held.
func (w *World) companionJoinLocked(npc *NPC, attackerID EntityID) {
	if !companionFighter(npc) {
		return
	}
	enemy := w.socialEnemyLocked(attackerID)
	if enemy == 0 {
		return
	}
	for _, p := range w.companionPartnersLocked(npc) {
		if p.Dead || p.World != npc.World || p.Threats[enemy] > 0 {
			continue
		}
		w.addThreatLocked(p, enemy, 1)
		log.Printf("Companions: %s joins %s against %s", p.Name, npc.Name, w.entityNameLocked(enemy))
	}
}

// companionsHomeLocked takes an owner's pets home with it when it gives up a
// fight. Must be called with the lock held.
func (w *World) companionsHomeLocked(owner *NPC) {
	w.linkCompanionsLocked()
	if !companionFighter(owner) || w.companions[owner.ServerID] == nil {
		return
	}
	for _, id := range w.companions[owner.ServerID] {
		if p := w.NPCs[id]; p != nil && companionFighter(p) && !p.Dead && (p.CurrentEnemy != 0 || len(p.Threats) > 0) {
			w.giveUpLocked(p)
		}
	}
}

// companionsDieLocked lays an owner's living pets down dead with it when it
// dies (masterdeath.go's killWithMasterLocked: their deaths played, their
// bodies gone a few seconds later, their respawn time running from then). Must
// be called with the lock held.
func (w *World) companionsDieLocked(owner *NPC, now time.Time) {
	w.linkCompanionsLocked()
	if w.companions[owner.ServerID] == nil || owner.Owner != 0 || owner.Charm != nil {
		return
	}
	for _, id := range w.companions[owner.ServerID] {
		p := w.NPCs[id]
		if p == nil || p.Dead || !companionFighter(p) {
			continue
		}
		w.killWithMasterLocked(p, now)
		log.Printf("Companions: %s dies with %s", p.Name, owner.Name)
	}
}

// companionsBackLocked brings back an owner's pets that went with it, as it
// comes back itself: one that died with it, its body lying yet or gone, or
// one whose corpse went. Must be called with the lock held.
func (w *World) companionsBackLocked(owner *NPC) {
	for _, id := range w.companions[owner.ServerID] {
		if p := w.NPCs[id]; p != nil && p.Dead && (p.withMaster || !p.CorpseGone.IsZero()) && companionFighter(p) {
			w.respawnNPCLocked(p)
		}
	}
}

// companionAwaitsOwnerLocked is whether a dead creature's own pet waits for its owner to come back before it
// does (corpseSystem): its owner dead, it returns with it (companionsBackLocked) and never alone. Heirloom
// petitions 2905/2907 (2026-11-24, Guk's froglok tal shamans: "companion spirits are not being summoned by froglok
// tal shamans and are not attacking with them"): a Companion Spirit killed beside its shaman (by the same blows,
// so no death with its master) came back on its own respawn 95 s later while the shaman lay dead, and stood alone
// on its spawn, no one's to fight with; a pet killed first did the same. An owner alive (the pet killed alone),
// gone, or no creature's pet at all: the pet's own respawn, as ever. Must be called with the lock held.
func (w *World) companionAwaitsOwnerLocked(pet *NPC) bool {
	if !companionFighter(pet) {
		return false
	}
	w.linkCompanionsLocked()
	o, ok := w.companionOf[pet.ServerID]
	if !ok {
		return false
	}
	m := w.NPCs[o]
	return m != nil && companionFighter(m) && m.Dead
}

// companionsFollowLocked walks an owner's pets with it as it wanders (the
// owner, 2026-11-11: "there are many pets not connected to their master"): a
// Companion Spirit stood on its spawn while its hobgoblin oracle wandered up
// to 70 off, 26 pairs of the 178 so. Each living pet of its own, in its
// world, out of any fight, not rooted, makes for its place beside the owner
// (its spawn's offset from the owner's, at most companionFollowAt), at the
// owner's pace or half as fast again once companionCatchUp behind, and stands
// there. Called after each step of the owner's wander (roam.go); a pet does
// not wander of itself (movement.go's whyCompanion). Must be called with the
// lock held.
func (w *World) companionsFollowLocked(owner *NPC, now time.Time) {
	ids := w.companions[owner.ServerID]
	if len(ids) == 0 || !companionFighter(owner) {
		return
	}
	for _, id := range ids {
		pet := w.NPCs[id]
		if pet == nil || !companionFighter(pet) {
			continue
		}
		dt := float32(0.05)
		if !pet.roam.last.IsZero() {
			dt = min(float32(now.Sub(pet.roam.last).Seconds()), 0.5) // a stalled tick does not jump it
		}
		pet.roam.last = now
		if pet.Dead || pet.World != owner.World || pet.CurrentEnemy != 0 || len(pet.Threats) > 0 ||
			pet.chase.on || pet.chase.returning || pet.DummyTarget != 0 || pet.rooted(now) || pet.hiddenAt(now) {
			continue // its fight, its way home, its root: its own
		}
		ox, oz := pet.SpawnX-owner.SpawnX, pet.SpawnZ-owner.SpawnZ
		if l := float32(math.Sqrt(float64(ox*ox + oz*oz))); l > companionFollowAt {
			ox, oz = ox*companionFollowAt/l, oz*companionFollowAt/l
		}
		x, z := owner.X+ox, owner.Z+oz
		d := distXZ(pet.X, pet.Z, x, z)
		if d < 0.5 {
			if pet.moving() {
				pet.stopMoving()
			}
			continue
		}
		speed := NPCWalkSpeed * owner.snareFactor(now)
		if d > companionCatchUp {
			speed *= 1.5
		}
		speed *= pet.snareFactor(now)
		w.stepNPCToward(pet, x, z, speed, dt)
	}
}
