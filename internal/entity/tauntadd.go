package entity

import "fmt"

// tauntadd.go — the server's taunt rule, an admin's setting (world.player_taunt_add_pct: the GM
// panel's settings, update_settings, /tauntadd in the game), each server's own.
//
// 0, the default: taunts as they were. A player's taunt raises its caster to the top of the
// creature's hate and holds it there (taunt.go, taunthold.go); a pet's puts the pet over the top by
// a margin and turns the creature to it (pettemplate.go petTopHateLocked, pettauntmargin.go); a
// mercenary's tops and holds (merccast.go).
//
// From PlayerTauntAddMin to PlayerTauntAddMax: a taunt only adds hate, that percent of what it
// would have added, and the creature fights whoever has the most (pickEnemyLocked):
//   - a player's taunt (tauntHateLocked): its hate as before (the record's figure, tauntEffectPct),
//     then the setting, then a tank's share (playerTauntHatePct); no raise to the top, no floor
//     (playerTauntFloor), no hold;
//   - a pet's (petTauntHateLocked): a fixed figure for the pet's level (petTauntAddAmount), as a
//     player's taunt's hate, then the setting; no tank's share, no margin, no turn. Its hit, its
//     cuts (pettaunthate.go) and when it taunts are as they were;
//   - a mercenary's: as a player's taunt of its class with its record's figure; no raise, no hold.
//
// Whom the creature fights then: a preferred foe first (prefer.go), then the highest hate; of equal
// ones, its current enemy while it still stands, else the lowest id. A hold or a lead (taunthold.go)
// set before is not counted, and nothing sets one. What is not a taunt is as it was: damage, heals,
// hate cutters, a resisted taunt's 1, a negative hate, procs, dummies and challenges. Changing the
// setting keeps every hate already built up: later taunts and choices go by the new value.

// The setting's range above 0, in percent.
const (
	PlayerTauntAddMin = 100
	PlayerTauntAddMax = 300
)

// CheckPlayerTauntAddPct is what the setting may be: 0, or a whole percent from PlayerTauntAddMin
// to PlayerTauntAddMax.
func CheckPlayerTauntAddPct(pct int) error {
	if pct == 0 || pct >= PlayerTauntAddMin && pct <= PlayerTauntAddMax {
		return nil
	}
	return fmt.Errorf("player_taunt_add_pct is 0 (taunts raise and hold) or %d to %d (the percent a taunt adds)",
		PlayerTauntAddMin, PlayerTauntAddMax)
}

// SetPlayerTauntAddPct sets the server's taunt rule (the file's doc); a value out of range is
// refused and nothing changes. A change clears every creature's taunt hold, so none set before it
// counts after it, either way; the hate stays.
func (w *World) SetPlayerTauntAddPct(pct int) error {
	if err := CheckPlayerTauntAddPct(pct); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if pct != w.tauntAddPct {
		// a hold or lead set under the old value counts under neither (taunthold.go)
		for _, n := range w.NPCs {
			n.taunt = tauntHold{}
		}
	}
	w.tauntAddPct = pct
	return nil
}

// PlayerTauntAddPct is the server's taunt rule now (0: the raise and the hold).
func (w *World) PlayerTauntAddPct() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.tauntAddPct
}

// petTauntAddSteps are a pet's taunt's figures above 0, by the pet's level: each from its level
// on. They are the player taunts' figures (Taunt, Provoke, Bait, Incite, Goad) with a strength of
// 300, fixed here.
var petTauntAddSteps = [...]struct{ from, amount int }{
	{0, 154}, {24, 525}, {34, 642}, {44, 790}, {55, 1002},
}

// petTauntAddAmount is a pet's taunt's figure at level; second, a pet's second taunt of its
// abilities, the step below its level's (never below the first step).
func petTauntAddAmount(level int, second bool) int {
	i := 0
	for j, s := range petTauntAddSteps {
		if level >= s.from {
			i = j
		}
	}
	if second && i > 0 {
		i--
	}
	return petTauntAddSteps[i].amount
}

// petTauntHateLocked is a pet's taunt's hate on t (pet.go petTauntLocked, pettemplate.go
// petTemplateTauntLocked): at 0, the top of its hate and a margin (petTopHateLocked); above, its
// level's figure added (the file's doc), whom t fights chosen as any hate chooses it. A dummy and a
// challenge keep their own rules. second is a pet's second taunt; hateAdd is the ability's hate_add
// (database.TemplateAbility.HateAdd), onto the margin at 0 and onto the figure above it, before the
// record's and the setting's percents. Must be called with the lock held.
func (w *World) petTauntHateLocked(pet, t *NPC, second bool, hateAdd int) {
	add := w.tauntAddPct // once a taunt
	if add == 0 || t.Dummy != NotDummy || t.challenge != nil {
		w.petTopHateAddLocked(pet, t, int64(hateAdd))
		return
	}
	w.addThreatLocked(t, pet.ServerID, int(pctOf(int64(playerTauntHate(petTauntAddAmount(pet.Level, second)+hateAdd)), add)))
}

// petAbilityHateLocked adds a pet's harmful spell's hate_add on t once a cast
// that landed on it (database.TemplateAbility.HateAdd): a foe with a hate
// list, not a training dummy or a Metal Moogie (their hate is their own), on
// top of the hate its damage or debuff gives. Must be called with the lock held.
func (w *World) petAbilityHateLocked(ps *petState, t *NPC, add int) {
	if add <= 0 || t == nil || t.Dead || t.Dummy != NotDummy || t.challenge != nil {
		return
	}
	w.addThreatLocked(t, ps.npc.ServerID, add)
}

// highestHateLocked is whom npc fights of its hate list above 0 (the file's doc): its highest
// hate; of equal ones its current enemy while it stands (tauntHolderStandsLocked), else the lowest
// id; 0 for none above 0. Must be called with the lock held.
func (w *World) highestHateLocked(npc *NPC) EntityID {
	var top int64
	var out EntityID
	for id, t := range npc.Threats {
		if t > top || t == top && t > 0 && id < out {
			top, out = t, id
		}
	}
	if cur := npc.CurrentEnemy; out != 0 && cur != 0 && cur != out && npc.Threats[cur] == top &&
		w.tauntHolderStandsLocked(npc, cur) {
		return cur
	}
	return out
}
