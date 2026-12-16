package entity

import (
	"log"
	"time"
)

// A merc's pact costs it hit points (the owner, 2026-12-03, Heirloom petition 3891: a necromancer merc's
// pacts healed for nothing). A player's pact pays its "... to Self" price once a cast, before
// its targets (lifetap.go landOnCasterLocked, payPriceLocked); a merc's cast lands through
// mercLandLocked with no Player caster, and the price, an effect marked Self, was dropped:
// landOnPlayerLocked handed it to healLocked as a negative heal, which heals nothing, and a
// merc or a pet skips Self effects.
//
// Now the merc pays the same figure (its own body's scale), less the same share of its own
// resist that each price names, as a player's (payPriceLocked: none, none taken; until
// 2026-12-16 always its arcane resist), on the player's line (resolvePlayerElemental's pact), once a cast, shown as a
// number over the merc to its owner. Unlike a player, it stops at 1 hit point: a merc never
// kills itself (the owner, 2026-12-03). And it does not choose a pact while its hit points are no more than
// the price (mercReady): a pact cast at 1 would only heal and cost nothing.

// mercPactPrice is the hit points a spell costs the merc that casts it: its effects marked
// Self that take hit points, at the merc body's scale, before any resist; 0 for none.
func mercPactPrice(ms *mercState, s *CastSpell) int {
	price := 0
	for _, e := range s.Def.Effects {
		if !e.Self || e.Kind != EffectHP {
			continue
		}
		if n := spellAmount(e, ms.body); n < 0 {
			price -= n
		}
	}
	return price
}

// mercAffordsPrice is whether the merc may choose s for its price: a spell with none always,
// a pact only while its hit points are above the price. A price its whole health could never pay
// is no pact but a sacrifice (the Doomseeker's Sacrifice, 20000 to Self: selfPriced, cast only at
// another, Heirloom petition 2277): it is chosen as before, and leaves the merc at 1.
func mercAffordsPrice(ms *mercState, s *CastSpell) bool {
	price := mercPactPrice(ms, s)
	return price <= 0 || price >= ms.npc.MaxHP || ms.npc.HP > price
}

// mercPactSpares is whether the merc may cast s for one of its own at share (that one's hit points over
// its most): a pact only while the merc, its price paid, keeps a share of its own no lower than that one's
// (Heirloom petition 4042: two necromancer mercs healed each other turn about with their pacts, each pact
// leaving its caster the lower, until both stood near 1). So the lower of the two is never made lower. A
// spell with no price, and a sacrifice (a price its whole health could never pay, mercAffordsPrice), always.
func mercPactSpares(ms *mercState, s *CastSpell, share float64) bool {
	price := mercPactPrice(ms, s)
	if price <= 0 || price >= ms.npc.MaxHP || ms.npc.MaxHP <= 0 {
		return true
	}
	return float64(ms.npc.HP-price) >= share*float64(ms.npc.MaxHP)
}

// mercPayPriceLocked takes a cast's price off the merc as its landing begins (mercLandLocked):
// each price's own resist's share off as a player's (payPriceLocked), never below 1 hit point, the
// figure over the merc to its owner. Must be called with the lock held.
func (w *World) mercPayPriceLocked(ms *mercState, s *CastSpell, now time.Time) {
	m := ms.npc
	n := mercPactPrice(ms, s)
	if n <= 0 || m.Dead {
		return
	}
	taken, share := 0, 0.0
	for _, e := range s.Def.Effects {
		if !e.Self || e.Kind != EffectHP {
			continue
		}
		p := spellAmount(e, ms.body)
		if p >= 0 {
			continue
		}
		resist := 0
		if st, ok := priceResist(e); ok {
			resist = ms.body.StatNow(st) // the price's own resist, as a player's (payPriceLocked)
		}
		res := resolvePlayerElemental(playerElem{d0: -p, resist: resist, pact: true, noFloor: true})
		taken += res.Taken
		share = max(share, res.Share)
	}
	res := elemResult{Taken: taken, Share: share}
	was := m.HP
	m.HP = max(m.HP-res.Taken, 1)
	lost := was - m.HP
	syncMercBody(ms)
	log.Printf("Merc: %s's %q costs %s %d of %d hit points (resist %.0f%%; HP %d/%d)",
		ms.owner.Name, s.Name, m.Name, lost, n, res.Share*100, m.HP, m.MaxHP)
	if lost <= 0 {
		return
	}
	if sess := w.findSessionByEntityIDLocked(ms.owner.ServerID); sess != nil {
		if me := sess.PlayerObjectID(); me != 0 {
			if oid := w.objectIDForEntityLocked(sess, m.ServerID); oid != 0 {
				w.sendDamageIndication(sess, me, -lost, oid, 0) // over the merc, untagged (npcHealFigureLocked's doc)
			}
		}
	}
}
