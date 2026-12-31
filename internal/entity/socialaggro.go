package entity

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/database"
)

// NPCs coming to the help of their own (F3 20261025-215440, a GM: "When a mob
// is attacked and it is on the same faction as another mob, IF it is social,
// it should assist the attacked monster. All guards of a town qualify for
// this, but not all mobs are social so we will have to specify as we go. The
// social radius should be about spell casting distance ... It should only
// trigger when you do damage or an aggressive act to the guard - so if you
// have existing agro on a monster on the same faction, run by another, the
// other wont assist unless they see you hit them.")
//
// When a player, or a player's pet, hits an NPC or does it another hostile act
// (updateAggro: a melee hit, a spell's damage or its landing, a hate clause, a
// resisted charm, each damage tick), every social NPC of the same faction
// standing within its social radius of it, in its world, joins the fight
// against the attacker (the pet itself) as a hit of its own would start one (addThreatLocked:
// the chase, the leash and the way home are the fight's). Every hit calls them
// again, so one that walks up late joins at the next hit it is near; a player
// who only runs past them with a fight on is left alone.
//
// What is social, and which faction: table npcsocial, by NPC name (the GM
// panel's "Social NPCs", live): social 1 and its faction (any name: a faction
// of the factions table or a group of the GM's own). An attacked NPC is of its
// own row's faction and of every faction its kill lowers where it spawned
// (factionhits, or a factionhitareas row for its place: the factions a kill of
// it changes, hitsAt), so only the NPCs that help need a row; one with none
// helps no one. A helper whose row names no faction helps the one its kill
// lowers most where it spawned, so one name in two camps helps each camp's own.
// tools/seed_npc_social.py writes the towns' guards, each town's under its
// guard faction (The Freeport Militia, The Highpass Guard, The Qeynos Guard)
// or, where the town has none, "Guards of <town>". Town guards help their
// own guards and citizens within normal aggro range, including against wildlife.
//
// Chosen, as no capture holds a creature helping another:
//   - "sight" is a radius in the same world and a line of sight (sight.go) to
//     the one attacked or its attacker, so a guard behind a house, or on the
//     floor above, sees no hit; a fight just round a trunk or a post it notices
//     (seesRoundLocked, Live petition 7680);
//   - the radius: 10 unless its row says (the owner, 2026-11-26, petition 3234:
//     "should be only within 10"; it was 30, a spell's usual range, and pulled
//     a camp's far side onto a single pull);
//   - a helper already fighting, on its way home after a fight, dead, hidden,
//     a pet or a charmed creature, a dummy, or with the NPC bit (0x80: it
//     attacks no one, aggro.go) does not come; nor does anyone for a pet;
//   - a pet's hit sends them at the pet, a merc's at the merc: whoever struck
//     (the owner, 2026-12-27: "They should go to the pet first"). Its owner
//     comes into it as in any fight with a pet: by a hit or a heal of their
//     own, or when the pet is gone (pethate.go). A familiar draws no hate
//     (familiar.go), so its hit still sends them at its owner;
//   - a damage tick whose caster has left the world or run past npcGiveUp
//     calls no one (goneFromLocked): every helper would give up at once and be
//     called again at the next tick;
//   - their joining calls no one else: the next hit on one of them does;
//   - a GM's #aggro off counts for nothing here: the GM attacked.

// DefaultSocialRadius is how near an attacked NPC a social one must stand to
// come to its help when its row says nothing: 10, the owner's (2026-11-26,
// petition 3234), was 30. A creature's kin heal reads it too (kinheal.go).
const DefaultSocialRadius float32 = 10

// SocialRule is a GM's word on the NPCs of one name (table npcsocial):
// whether they come to the help of their faction, the faction they are of,
// and how near (0: DefaultSocialRadius).
type SocialRule struct {
	Social  bool
	Faction string
	Radius  float32
}

// npcSocialState is the world's social rules by NPC name (database.NPCClassKey:
// any case, as npcaggro's) and the farthest any helper comes from.
type npcSocialState struct {
	rules map[string]SocialRule
	reach float32
	// gen counts the rule sets (0: none yet): who is a town guard is looked
	// at again when it changes (guards.go)
	gen uint32
}

// ruleFor is the rule for the NPCs of a name, in any case.
func (s *npcSocialState) ruleFor(name string) (SocialRule, bool) {
	r, ok := s.rules[database.NPCClassKey(name)]
	return r, ok
}

// socialFactionLocked is the faction an NPC helps: its row's, else the one
// its kill lowers most where it spawned (factionhits, or factionhitareas'
// row for its place: the faction a kill changes, hitsAt), equals by the
// faction's name; "" none. A name shared by two camps (a gnoll of one name
// in Blackburrow and among the Gnolls of Tunaria) is of each camp's own
// faction, when an area row says so and its npcsocial row names no faction.
// Must be called with the lock held.
func (w *World) socialFactionLocked(npc *NPC) string {
	if r, ok := w.npcSocial.ruleFor(npc.Name); ok && r.Faction != "" {
		return r.Faction
	}
	return w.factions.worstAt(npc)
}

// ofFactionLocked reports an NPC of the faction for the social pull: its
// row's, or any its kill lowers where it spawned (hitsAt). Must be called
// with the lock held.
func (w *World) ofFactionLocked(npc *NPC, faction string) bool {
	if r, ok := w.npcSocial.ruleFor(npc.Name); ok && r.Faction == faction {
		return true
	}
	return faction != "" && w.factions.lowersAt(npc, faction)
}

// socialEnemyLocked is whom the NPCs that help go for after a hit by
// attackerID: a living player, or a player's living pet or merc itself (a
// familiar's owner); 0 for anyone else (the file's doc). Must be called with
// the lock held.
func (w *World) socialEnemyLocked(attackerID EntityID) EntityID {
	if p := w.Players[attackerID]; p != nil {
		if p.IsDead() {
			return 0
		}
		return attackerID
	}
	pet := w.NPCs[attackerID]
	if pet == nil {
		return 0
	}
	if p := w.Players[pet.Owner]; p == nil || p.IsDead() {
		return 0
	}
	if pet.Dead || w.isFamiliarIDLocked(attackerID) {
		return pet.Owner
	}
	return attackerID
}

// helperLocked reports a social NPC free to come to victim's help: the
// file's doc's exclusions, its faction victim's, and victim within its
// radius. Must be called with the lock held.
func (w *World) helperLocked(helper, victim *NPC, now time.Time) bool {
	r, ok := w.npcSocial.ruleFor(helper.Name)
	if !ok || !r.Social || helper == victim {
		return false
	}
	if helper.Dead || helper.Owner != 0 || helper.Dummy != NotDummy || helper.NPCType&0x80 != 0 || helper.challenge != nil ||
		!w.npcsShareLocked(helper, victim) || helper.CurrentEnemy != 0 || helper.chase.returning ||
		helper.hiddenAt(now) || helper.lulledAt(now) {
		return false
	}
	faction := w.socialFactionLocked(helper)
	if faction == "" {
		return false
	}
	radius := r.Radius
	if w.townGuardLocked(helper) {
		if helper.SpawnOnly || !w.guardAllyLocked(victim, faction, w.npcFactionLocked(victim)) {
			return false
		}
		radius = w.aggroRadiusLocked(helper)
	} else if !w.ofFactionLocked(victim, faction) {
		return false
	} else if radius <= 0 {
		radius = DefaultSocialRadius
	}
	dx, dy, dz := helper.X-victim.X, helper.Y-victim.Y, helper.Z-victim.Z
	return dx*dx+dy*dy+dz*dz <= radius*radius
}

// helperSeesLocked reports a helper with a line of sight (sight.go) to the one
// attacked or to its attacker, or one with the fight just round something in
// the way (seesRoundLocked). Must be called with the lock held.
func (w *World) helperSeesLocked(helper, victim *NPC, enemy EntityID) bool {
	if w.inSightLocked(helper.World, helper.X, helper.Y, helper.Z, victim.X, victim.Y, victim.Z) {
		return true
	}
	if c := w.NPCs[enemy]; c != nil {
		if w.npcsShareLocked(helper, c) && w.inSightLocked(helper.World, helper.X, helper.Y, helper.Z, c.X, c.Y, c.Z) {
			return true
		}
	} else if p := w.Players[enemy]; p != nil && w.npcSharesLocked(helper, p) &&
		w.inSightLocked(helper.World, helper.X, helper.Y, helper.Z, p.X, p.Y, p.Z) {
		return true
	}
	return w.seesRoundLocked(helper, victim)
}

// How a helper notices a fight just round something in the way (seesRoundLocked):
// at most helpRoundNear off, by a place helpRoundSide to either side of the
// middle between the two.
const (
	helpRoundNear         = DefaultSocialRadius
	helpRoundSide float32 = 4
)

// seesRoundLocked reports victim's fight close to helper and only just hidden
// from it, by a trunk, a post or a rock: a place a few steps to the side of the
// straight line sees them both. Live petition 7680 (2026-12-28): three level 48
// pickclaws stand round a tree in Tunaria (16667, 14193), 4.4 off each other
// with its trunk, 4 across, between them. A magician's pets struck one for three
// seconds and neither of the others stirred, for each saw neither the one struck
// nor the pets behind the trunk; both saw the magician further off, so the
// magician's own spell sent them there and not at the pets. A wall longer than
// the way round, a floor and a closed room hide a fight as they did. Must be
// called with the lock held.
func (w *World) seesRoundLocked(helper, victim *NPC) bool {
	dx, dz := victim.X-helper.X, victim.Z-helper.Z
	d := distXZ(helper.X, helper.Z, victim.X, victim.Z)
	if d == 0 || dist3(helper.X, helper.Y, helper.Z, victim.X, victim.Y, victim.Z) > helpRoundNear {
		return false
	}
	x, y, z := (helper.X+victim.X)/2, (helper.Y+victim.Y)/2, (helper.Z+victim.Z)/2
	for _, side := range [2]float32{helpRoundSide, -helpRoundSide} {
		sx, sz := x-dz/d*side, z+dx/d*side
		if w.inSightLocked(helper.World, helper.X, helper.Y, helper.Z, sx, y, sz) &&
			w.inSightLocked(helper.World, sx, y, sz, victim.X, victim.Y, victim.Z) {
			return true
		}
	}
	return false
}

// socialAssistLocked is a hit on victim by attackerID seen by the social NPCs
// of its faction near it: each free one joins the fight (the file's doc). Must
// be called with the lock held.
func (w *World) socialAssistLocked(victim *NPC, attackerID EntityID) {
	if len(w.npcSocial.rules) == 0 || w.SpatialIndex == nil || victim.Owner != 0 || victim.Dummy != NotDummy || w.socialQuiet {
		return
	}
	enemy := w.socialEnemyLocked(attackerID)
	var creature *NPC
	if enemy == 0 {
		creature = w.NPCs[attackerID]
		if creature == nil || creature.Owner != 0 || !w.npcsShareLocked(creature, victim) {
			return
		}
		enemy = attackerID
	}
	now := time.Now()
	w.syncGuardsLocked()
	// Include the positive edge of the spatial index. helperLocked
	// enforces each helper's own range in all three dimensions.
	reach := max(w.npcSocial.reach, w.sets.guardReach)
	for _, id := range w.SpatialIndex.QueryRadius(victim.X, victim.Z, reach+1) {
		helper := w.NPCs[id]
		if helper == nil || !w.helperLocked(helper, victim, now) {
			continue
		}
		if creature != nil && (!w.townGuardLocked(helper) || !w.guardsPreyLocked(helper, creature, now)) {
			continue
		}
		if !w.helperSeesLocked(helper, victim, enemy) {
			continue
		}
		if creature != nil {
			w.guardEngageLocked(helper, creature)
		} else {
			w.addThreatLocked(helper, enemy, 1)
			helper.petPulled = helper.petPulled || victim.petPulled // petpull.go
		}
		log.Printf("Social: %s comes to the help of %s against %s (%.1f off, %s)",
			helper.Name, victim.Name, w.entityNameLocked(enemy),
			dist3(helper.X, helper.Y, helper.Z, victim.X, victim.Y, victim.Z), w.socialFactionLocked(helper))
	}
}

// goneFromLocked reports a caster no longer by npc: in another world or
// instance, or past where a creature gives a fight up (npcGiveUp). Must be
// called with the lock held.
func (w *World) goneFromLocked(npc *NPC, p *Player) bool {
	return !w.npcSharesLocked(npc, p) || distXZ(npc.X, npc.Z, p.X, p.Z) > npcGiveUp
}

// foeGoneLocked is goneFromLocked for anyone a creature may hate: a player, a
// pet or another creature; one who has left the game is gone too. Must be
// called with the lock held.
func (w *World) foeGoneLocked(npc *NPC, id EntityID) bool {
	if p := w.Players[id]; p != nil {
		return w.goneFromLocked(npc, p)
	}
	n := w.NPCs[id]
	return n == nil || !w.npcsShareLocked(npc, n) || distXZ(npc.X, npc.Z, n.X, n.Z) > npcGiveUp
}

// entityNameLocked is a player's or an NPC's name, for the log.
func (w *World) entityNameLocked(id EntityID) string {
	if p, ok := w.Players[id]; ok {
		return p.Name
	}
	if n, ok := w.NPCs[id]; ok {
		return n.Name
	}
	return fmt.Sprintf("entity %d", id)
}

// SetSocialRules sets the GMs' rules by NPC name (table npcsocial): at the
// start and when a GM edits one. A rule is for its name in any case; of two
// spellings' rules the one that never helps wins, as npcaggro's peaceful one
// does (aggro.go).
func (w *World) SetSocialRules(rules map[string]SocialRule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	keyed := make(map[string]SocialRule, len(rules))
	for name, r := range rules {
		k := database.NPCClassKey(name)
		if o, dup := keyed[k]; dup && !o.Social && r.Social {
			continue
		}
		keyed[k] = r
	}
	w.npcSocial.rules = keyed
	w.npcSocial.gen++
	w.npcSocial.reach = DefaultSocialRadius
	for _, r := range keyed {
		if r.Social && r.Radius > w.npcSocial.reach {
			w.npcSocial.reach = r.Radius
		}
	}
}

// LoadSocialRules reads table npcsocial (database.NPCSocialRules) into the
// world: at the start and after a GM's edit. Call it without the database
// held. It reports how many NPC names help.
func (w *World) LoadSocialRules(db *database.SQLiteDB) (int, error) {
	rows, err := db.NPCSocialRules()
	if err != nil {
		return 0, fmt.Errorf("npcsocial: %w", err)
	}
	rules := make(map[string]SocialRule, len(rows))
	social := 0
	for _, r := range rows {
		rules[r.Name] = SocialRule{Social: r.Social, Faction: r.Faction, Radius: float32(r.Radius)}
		if r.Social {
			social++
		}
	}
	w.SetSocialRules(rules)
	return social, nil
}

// SocialRuleFor is the GMs' rule for the NPCs of a name, if there is one.
func (w *World) SocialRuleFor(name string) (SocialRule, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.npcSocial.ruleFor(name)
}

// SocialSummary is a line for the server's start: how many NPC names come to
// the help of their faction.
func (w *World) SocialSummary() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	n := 0
	for _, r := range w.npcSocial.rules {
		if r.Social {
			n++
		}
	}
	if n == 0 {
		return "no NPC comes to another's help (npcsocial has no social row)"
	}
	return fmt.Sprintf("%d NPC names come to the help of their faction within %.0f (npcsocial)", n, DefaultSocialRadius)
}
