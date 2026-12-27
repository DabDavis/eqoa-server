package entity

import (
	"errors"
	"log"
	"time"

	"github.com/eqoa/server/internal/session"
)

// Consume refusal reasons.
var (
	ErrConsumeNoPlayer = errors.New("no living player")
	ErrConsumeDueling  = errors.New("merchant food or drink in a duel")
	ErrConsumeCooling  = errors.New("food or drink used again too soon")
)

// consumable.go — food and drink (F3 20261025-172627, a GM's account of the
// live game): a grocer's food gives health over time and its drink power over
// time, for about a minute, more for higher-level food and drink, and either
// ends once its eater takes an aggressive action or is hit.
//
// Nothing here is measured but what the reference server showed of a use (lane-spellfx24,
// 2026-10-30: Elven Wine, Spiced Jerky, mine rations): the item taken, the
// player's own 0x00B1 of the eating-and-drinking visual (Consumed), the
// effect on 0x43 with the heal-over-time icon, and a drink drunk mid-fight
// (its owner's pet and a training dummy at it) giving its power on, +196 a
// tick, through the 13 s recorded. So a drink is taken in a fight and a
// fight does not end it; a meal keeps a GM's rule (ended by a fight; until
// 2026-12-03 refused in one too). The amount is the item's own HoT or PoT (itempattern, so a GM can
// change it; tools/stock_grocers.py sets each to the item's level), added to
// the six-second regen (regen.go) and so to the stat channel's HoT and PoT;
// the time is a GM's minute.
//
// An item with a foodeffect row (database/foodeffect.go; EQOAEmu's workbook,
// the import of 2026-11-01: "yes add the food too") lasts its row's time and
// ends as its row says: on any spell its eater casts (ends_on_cast, the
// workbook's DisspellOnCast) and in a fight (ends_on_contact, its
// DisspellOnContact: the meal's rule above, a drink's too then); a meal or drink with no row keeps the minute and
// the rules above. An item with both a HoT and a PoT (Blessed Fish) gives
// both from its one slot: a meal's (its description says what it is), so a
// drink beside it adds its own PoT and another meal replaces it whole.
//
// Since 2026-12-03 (the owner: "adjust the cast time of all food and drink,
// including whats on the genie, to 2 seconds and recast to 2 seconds. This
// buff should drop the moment someone commits a hostile act or receives
// one", then "lets do 1 second cast, 2 second recast that starts after the
// cast"): a use is a cast of ConsumeCastTime, the meal or drink
// on at its end, ConsumeCooldown from that end to the next use, and any
// hostile act given or taken ends every
// meal and drink at once (foodHostileLocked), the drink and a row's rule
// above notwithstanding.
//
// Since 2026-12-03 later (the owner: "its saying they cant use in combat
// which is wrong, they can, but the BUFF it gives AFTER the initial heal or
// mana tick dispels on any hostile inbound or outbound action"): a meal or a
// drink is taken in a fight or a duel as out of one (but store-bought food
// in a duel, ErrConsumeDueling), its cast runs through hostile acts, and its
// first tick of health and power lands at the cast's end; only the effect
// left on after that tick ends at the next hostile act (foodHostileLocked,
// consumableSystem).

// FoodEffectID and DrinkEffectID key the two effects among a player's
// spells': a new meal replaces the last, a drink the last drink, and a meal
// and a drink are on together. No spell has a negative id.
const (
	FoodEffectID  = -1001
	DrinkEffectID = -1002
)

// ConsumableDuration is how long a meal or a drink lasts (a GM: "about 1
// minute").
const ConsumableDuration = time.Minute

// ConsumeCooldown is the least time between a player's meal or drink taken
// and its next use of either, one for both and every item of either, counted
// from the end of the cast (the owner, 2026-12-03: "2 second recast that
// starts after the cast"; 1 s from the use from 2026-11-29, 500 ms from
// 2026-11-28): a use may begin ConsumeCastTime+ConsumeCooldown after the
// last. A cast stopped (store-bought food as a duel begins, or its eater's
// death) starts it at its own planned end. It
// is the server's alone; nothing is shown for it. A refused use starts none.
const ConsumeCooldown = 2 * time.Second

// ConsumeCastTime is how long a meal or a drink takes (the owner, 2026-12-03:
// "1 second cast", every meal and drink, the genie's rations too): its use begins
// a cast of this time at the eater (0x00B1, the eating visual: Consumed), and
// the meal or drink is on at its end (mealCastSystem), in a fight too: a
// hostile act does not stop it.
const ConsumeCastTime = time.Second

// mealCast is a meal or a drink being taken: begun at begun, on at lands.
type mealCast struct {
	c     Consumable
	begun time.Time
	lands time.Time
}

// The lines a meal or a drink stopped before its cast ended says (ours).
const (
	eatingStopped   = "You stop eating."
	drinkingStopped = "You stop drinking."
)

// Consumable is a meal or a drink being taken: its item's name and icon, as
// the effects channel shows them, and its HoT (a meal) or PoT (a drink); Also
// the other of the two an item has both of (a meal's PoT, a drink's HoT).
// Duration and Rule are its foodeffect row's: 0 and nil without one.
type Consumable struct {
	Drink    bool
	Name     string
	Icon     uint32
	Amount   int
	Also     int
	Duration time.Duration
	Rule     *FoodRule
	// Ration is a plain ration's (handlers/consume.go): its HoT and PoT are
	// its eater's, RationRestore's, in place of Amount and Also
	Ration bool
	// Merchant stock cannot be used in duels. A genie meal restores 80%.
	Merchant bool
	Genie    bool
}

// RationShare is the share of its eater's most health and power a ration
// gives each regen tick: a tenth (ours; the user, 2026-11-06: "scale with
// level, and doesnt take too long to restore"), so with the regen's own
// fiftieth an empty bar is full within the meal's minute.
const RationShare = 10

// RationRestore is what a ration gives its eater a tick: a tenth of its most
// health and of its most power with its effects (MaxHPNow, MaxPowerNow), at
// least its level each; no power to one that has none (a warrior). Must be
// called with the lock held.
func RationRestore(p *Player) (hot, pot int) {
	hot = max(p.MaxHPNow()/RationShare, p.Level, 1)
	if most := p.MaxPowerNow(); most > 0 {
		pot = max(most/RationShare, p.Level)
	}
	return hot, pot
}

// FoodRule is what ends a meal or a drink, as its item's foodeffect row
// says: a spell its eater casts, a fight. Since is when it was taken (a
// fight from then on ends it); a rule kept over a logout starts again at the
// login. Merchant marks an effect that ends on duel acceptance.
type FoodRule struct {
	EndsOnCast    bool      `json:",omitempty"`
	EndsOnContact bool      `json:",omitempty"`
	Merchant      bool      `json:",omitempty"`
	Since         time.Time `json:"-"`
}

// endsInFight is whether a fight ends it: its row's word, else a meal's rule.
func (c Consumable) endsInFight() bool {
	if c.Rule != nil {
		return c.Rule.EndsOnContact
	}
	return !c.Drink
}

func (c Consumable) effectID() int {
	if c.Drink {
		return DrinkEffectID
	}
	return FoodEffectID
}

// Consume begins the session's player's meal or drink: a cast of
// ConsumeCastTime, at whose end (mealCastSystem) it is on for
// ConsumableDuration, its effect replacing the last of its kind. It refuses
// use by an absent or dead player, merchant food or drink during a duel, and
// any during the last one's cast or within ConsumeCooldown of its end. A
// fight refuses none (the owner, 2026-12-03 later: "they can").
// The handler takes the item and plays the cast (Consumed) once it begins.
func (w *World) Consume(sess *session.Session, c Consumable, now time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() {
		return ErrConsumeNoPlayer
	}
	if c.Merchant && w.duelingLocked(p.ServerID) {
		return ErrConsumeDueling
	}
	if now.Before(p.consumeReady) {
		return ErrConsumeCooling
	}
	// the recast runs from the cast's end (landMealLocked sets it again
	// from the moment it lands); a stopped cast's from its planned end
	p.consumeReady = now.Add(ConsumeCastTime + ConsumeCooldown)
	p.eating = &mealCast{c: c, begun: now, lands: now.Add(ConsumeCastTime)}
	log.Printf("Consume: %s begins %q (%v)", p.Name, c.Name, ConsumeCastTime)
	return nil
}

// landMealLocked puts the player's meal or drink being taken on it now: its
// first tick at once (petition 1942), in a fight or a duel too, the rest
// with the regen (paused while it fights, foodfight.go) until a hostile act
// ends it. Must be called with the lock held.
func (w *World) landMealLocked(p *Player, now time.Time) {
	m := p.eating
	p.eating = nil
	if m == nil || p.IsDead() {
		return
	}
	p.consumeReady = now.Add(ConsumeCooldown) // the recast from the cast's end
	c := m.c
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	d := c.Duration
	if d <= 0 {
		d = ConsumableDuration
	}
	if c.Ration {
		c.Amount, c.Also = RationRestore(p)
	}
	if c.Genie && !c.Drink {
		c.Amount, c.Also = c.Amount*4/5, c.Also*4/5
	}
	ae := &ActiveEffect{SpellID: c.effectID(), Name: c.Name, Icon: c.Icon, Caster: p.ServerID, Until: now.Add(d)}
	if c.Drink {
		ae.Mods.PoT, ae.Mods.HoT = c.Amount, c.Also
	} else {
		ae.Mods.HoT, ae.Mods.PoT = c.Amount, c.Also
	}
	if c.Rule != nil || c.Merchant {
		r := FoodRule{EndsOnContact: c.endsInFight(), Since: now, Merchant: c.Merchant}
		if c.Rule != nil {
			r.EndsOnCast = c.Rule.EndsOnCast
		}
		ae.Food = &r
	}
	w.addEffectLocked(p, ae, now)
	// its first tick lands in a fight as out of one (the owner, 2026-12-03
	// later: "the BUFF it gives AFTER the initial heal or mana tick dispels")
	firstHoT := max(ae.Mods.HoT, 0)
	if firstHoT > 0 || ae.Mods.PoT > 0 { // its first tick at once (petition 1942)
		p.HP = min(p.HP+firstHoT, max(p.HP, p.MaxHPNow()))
		w.healHateLocked(p.ServerID, p.ServerID, firstHoT)
		p.Power = min(p.Power+max(ae.Mods.PoT, 0), max(p.Power, p.MaxPowerNow()))
		p.StatsDirty = true
	}
	if firstHoT > 0 && sess != nil { // its first tick's figure (hotfigures.go, petition 2688)
		w.dpsWorthLocked(0, func() {
			w.sendDamageIndication(sess, sess.PlayerObjectID(), firstHoT, sess.PlayerObjectID(), numberHoT)
		}) // food is no healer's (dpsheal.go)
	}
	log.Printf("Consume: %s has %q (HoT %d, PoT %d for %v)", p.Name, c.Name, ae.Mods.HoT, ae.Mods.PoT, d)
}

// mealCastSystem puts on each meal or drink whose cast has run, a fight
// notwithstanding, and stops store-bought food or drink a duel came to
// first. Every tick; must be called with the lock held.
func (w *World) mealCastSystem(now time.Time) {
	for _, p := range w.Players {
		m := p.eating
		if m == nil {
			continue
		}
		if p.IsDead() {
			p.eating = nil
			continue
		}
		if m.c.Merchant && w.duelingLocked(p.ServerID) {
			w.stopEatingLocked(p, "a duel")
			continue
		}
		if !now.Before(m.lands) {
			w.landMealLocked(p, now)
		}
	}
}

// stopEatingLocked ends the player's meal or drink being taken, unlanded,
// and tells it so. The item stays taken, as a spell's power stays spent.
// Must be called with the lock held.
func (w *World) stopEatingLocked(p *Player, why string) {
	m := p.eating
	if m == nil {
		return
	}
	p.eating = nil
	line := eatingStopped
	if m.c.Drink {
		line = drinkingStopped
	}
	if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
		w.sendColoredLocked(sess, line, castRefusalRGB)
	}
	log.Printf("Consume: %s's %q stopped before it was taken: %s", p.Name, m.c.Name, why)
}

// foodHostileLocked is a hostile act the player commits or receives (the
// owner, 2026-12-03: "This buff should drop the moment someone commits a
// hostile act or receives one"): every meal and drink on it ends at once,
// whatever its row or kind. One being taken runs on, its first tick still to
// land at its cast's end (the owner, 2026-12-03 later). Called where the act
// happens (a harmful cast begun, its own swing or throw, a hit or harmful
// spell taken); consumableSystem catches any other within a tick. Must be
// called with the lock held.
func (w *World) foodHostileLocked(p *Player, why string) {
	if p == nil {
		return
	}
	for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
		if ae.SpellID == FoodEffectID || ae.SpellID == DrinkEffectID {
			w.removeEffectLocked(p, ae.SpellID)
			log.Printf("Consume: %s's %q ends: %s", p.Name, ae.Name, why)
		}
	}
}

// endMerchantFoodLocked removes vendor effects when the duel is accepted.
func (w *World) endMerchantFoodLocked(p *Player) {
	for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
		if ae.Food != nil && ae.Food.Merchant {
			w.removeEffectLocked(p, ae.SpellID)
		}
	}
}

// endFoodOnCastLocked ends the eater's meal and drink whose rule says a spell
// cast ends it (FoodRule.EndsOnCast), as the cast begins (cast.go). Must be
// called with the lock held.
func (w *World) endFoodOnCastLocked(p *Player) {
	for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
		if (ae.SpellID == FoodEffectID || ae.SpellID == DrinkEffectID) && ae.Food != nil && ae.Food.EndsOnCast {
			w.removeEffectLocked(p, ae.SpellID)
			log.Printf("Consume: %s's %q ends with a cast", p.Name, ae.Name)
		}
	}
}

// foodRunsThroughFights keeps meals and drinks through a fight: false, and
// never set but by a test. Since 2026-12-03 every meal and drink ends at its
// eater's first hostile act, given or taken (foodHostileLocked), whatever its
// kind or foodeffect row: a drink no longer runs on, nor a row's
// ends_on_contact 0.
var foodRunsThroughFights = false

// consumableSystem puts on the meals and drinks whose cast has run
// (mealCastSystem), then ends every meal and drink whose eater has made or
// taken a hostile act since it was taken and no hook ended it at once: a fight
// marked since (LastCombatTime: its swing or harmful spell landing, a
// creature's or a dummy's hit on it). The attack engaged is none: a press at a
// foe out of reach swings at nothing, as for the wolf and for invisibility
// (attack.go), and ended the drink all the same until 2026-12-27 (Slagbreath
// petition 7618: "when opening a corpse it breaks the mage created drinks", the
// press meant for the corpse gone to a goblin 35 off). Its swing ends them by
// ownHitLocked. Every tick; must be called with the lock held.
func (w *World) consumableSystem(now time.Time) {
	w.mealCastSystem(now)
	if foodRunsThroughFights {
		return
	}
	for _, p := range w.Players {
		for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
			if ae.SpellID != FoodEffectID && ae.SpellID != DrinkEffectID {
				continue
			}
			since := ae.Until.Add(-ConsumableDuration)
			if ae.Food != nil {
				since = ae.Food.Since
			}
			if !p.LastCombatTime.After(since) {
				continue
			}
			w.removeEffectLocked(p, ae.SpellID)
			log.Printf("Consume: %s's %q ends in a fight", p.Name, ae.Name)
		}
	}
}

// fxConsumed is the visual the reference server played on whoever ate or drank (Elven
// Wine, Spiced Jerky, mine rations): the player's own 0x00B1 at itself, cast
// 0 there (here ConsumeCastTime, the owner's 1 s, 2026-12-03), in the moment
// the item was taken, to it and to those around, as a cast is. The effect's own events (SPELLFX.CSF) play the cheer (SetAction 61,
// claude-notes/anim-slot-semantics.md), a sound and its particles: no other
// message carries them.
const fxConsumed uint32 = 0xCF84F260

// Consumed plays the eating-and-drinking visual on the session's player, a
// cast of ConsumeCastTime.
func (w *World) Consumed(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.sessionPlayerLocked(sess); p != nil && !p.IsDead() {
		w.broadcastCastLocked(p, p.ServerID, ConsumeCastTime, fxConsumed)
	}
}
