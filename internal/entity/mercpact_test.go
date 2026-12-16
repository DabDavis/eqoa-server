package entity

import (
	"testing"
	"time"
)

// the owner, 2026-12-03, Heirloom petition 3891: a necromancer merc's pact cost it nothing. Now it pays a
// player's price (twice the heal, less its own arcane resist's share), once a cast, shown over
// the merc to its owner; it stops at 1 hit point; and it does not choose a pact while its hit
// points are no more than the price.
func TestAMercsPactCostsItHitPoints(t *testing.T) {
	pact := bookSpell(882, "Gloom Pact", 1, 2*time.Second, 19*time.Second, 20,
		"Target, Increase Hitpoints by 25, Decrease Hitpoints by 50 to Self")
	for i := range pact.Def.Effects {
		if pact.Def.Effects[i].Self {
			pact.Def.Effects[i].Resist = StatAR // its workbook row's "resist":"ar" (payPriceLocked: a price's own resist)
		}
	}
	r := newMercRig(t)
	ms := r.hireSlot(1, r.kit(11, 0, 0, pact))
	m := ms.npc
	vs := GetOrCreateVisibility(r.sess)
	vs.ChannelEntity[1], vs.ChannelObjectID[1] = m.ServerID, 0x01312E77
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	now := r.at(time.Second)
	land := func() {
		drain(r.sess)
		r.w.mercLandLocked(&mercCast{ms: ms, life: ms.life, spell: pact, target: r.p.ServerID}, now)
	}

	// at no arcane resist: the owner healed 25, the merc down 50, the figure over the merc
	r.p.HP = r.p.MaxHP - 100
	m.HP = m.MaxHP
	syncMercBody(ms)
	ms.body.ArcaneR = 0
	owner, full := r.p.HP, m.HP
	land()
	if r.p.HP != owner+25 || m.HP != full-50 || ms.body.HP != m.HP {
		t.Fatalf("the pact: owner %d -> %d (want +25), merc %d -> %d (want -50, body %d)", owner, r.p.HP, full, m.HP, ms.body.HP)
	}
	var shown bool
	for _, f := range damageIndications(drainAfter(r)) {
		if f[1] == -50 && f[2] == 0x01312E77 {
			shown = true
		}
	}
	if !shown {
		t.Error("no -50 over the merc to its owner")
	}

	// its own arcane resist takes the player's share off
	ms.body.ArcaneR = 210
	want := resolvePlayerElemental(playerElem{d0: 50, resist: ms.body.StatNow(StatAR), pact: true, noFloor: true}).Taken
	m.HP = m.MaxHP
	syncMercBody(ms)
	land()
	if want >= 50 || m.HP != m.MaxHP-want {
		t.Errorf("at arcane resist %d: merc lost %d, want %d (less than 50)", ms.body.StatNow(StatAR), m.MaxHP-m.HP, want)
	}
	// a price that names no resist of its own is taken whole, whatever the arcane resist
	for i := range pact.Def.Effects {
		pact.Def.Effects[i].Resist = StatNone
	}
	m.HP = m.MaxHP
	syncMercBody(ms)
	land()
	if m.HP != m.MaxHP-50 {
		t.Errorf("no resist of its own, at arcane resist 210: merc lost %d, want 50", m.MaxHP-m.HP)
	}
	for i := range pact.Def.Effects {
		if pact.Def.Effects[i].Self {
			pact.Def.Effects[i].Resist = StatAR
		}
	}
	ms.body.ArcaneR = 0

	// a price it cannot pay leaves it at 1, alive
	m.HP = 20
	syncMercBody(ms)
	land()
	if m.HP != 1 || m.Dead {
		t.Errorf("a price past its hit points: HP %d dead %v, want 1 and alive", m.HP, m.Dead)
	}

	// and it does not choose a pact while its hit points are no more than the price
	for _, tt := range []struct {
		hp   int
		want bool
	}{{1, false}, {50, false}, {51, true}} {
		m.HP, m.Power = tt.hp, m.MaxPower
		syncMercBody(ms)
		if got := ms.mercReady(&pact, now.Add(time.Hour)); got != tt.want {
			t.Errorf("at %d HP: may cast the pact %v, want %v", tt.hp, got, tt.want)
		}
	}
	plain := bookSpell(883, "Minor Healing", 1, 2*time.Second, 3*time.Second, 20, "Target, Increase Hitpoints by 25")
	m.HP = 1
	syncMercBody(ms)
	if !ms.mercReady(&plain, now.Add(time.Hour)) {
		t.Error("a heal with no price refused at 1 HP")
	}

	// a sacrifice (the Doomseeker's, a price past its whole health) is no pact: still chosen, and
	// it leaves the merc at 1
	s := sacrifice()
	m.HP, m.Power = m.MaxHP/2, m.MaxPower
	syncMercBody(ms)
	if !ms.mercReady(&s, now.Add(time.Hour)) {
		t.Error("Sacrifice refused for its price")
	}
	r.w.mercLandLocked(&mercCast{ms: ms, life: ms.life, spell: s, target: r.p.ServerID}, now)
	if m.HP != 1 || m.Dead {
		t.Errorf("after Sacrifice: HP %d dead %v, want 1 and alive", m.HP, m.Dead)
	}
}

// drainAfter is the owner's queue now.
func drainAfter(r *mercRig) [][]byte { return drain(r.sess) }

// Heirloom petition 4042: two necromancer mercs healed each other turn about with their pacts until both
// stood near 1. A merc pacts a mate only while, its price paid, it keeps a share no lower than the mate's.
func TestAMercsPactSparesItself(t *testing.T) {
	pact := bookSpell(882, "Gloom Pact", 1, 2*time.Second, 19*time.Second, 20,
		"Target, Increase Hitpoints by 25, Decrease Hitpoints by 50 to Self")
	r := newMercRig(t)
	a := r.hireSlot(1, r.kit(11, 0, 0, pact))
	k2 := r.kit(11, 0, 0, pact)
	k2.Name = "Ormon"
	b := r.hireSlot(2, k2)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	price := mercPactPrice(a, &pact)
	if price <= 0 {
		t.Fatalf("the pact's price %d", price)
	}
	a.npc.Power, b.npc.Power = a.npc.MaxPower, b.npc.MaxPower
	b.npc.HP = b.npc.MaxHP / 10 // its mate low
	for _, c := range []struct {
		name string
		hp   int
		want bool
	}{
		{"whole: it pacts its mate", a.npc.MaxHP, true},
		{"left exactly at its mate's share", b.npc.HP*a.npc.MaxHP/b.npc.MaxHP + price, true},
		{"left below its mate's share: no pact", b.npc.HP*a.npc.MaxHP/b.npc.MaxHP + price - 1, false},
	} {
		a.npc.HP = c.hp
		syncMercBody(a)
		delete(a.ready, pact.SpellID)
		got := r.w.mercHealTurnLocked(a, r.at(time.Duration(c.hp)*time.Hour))
		if got != c.want {
			t.Errorf("%s (HP %d of %d, price %d, mate at %d of %d): cast %v, want %v", c.name, c.hp, a.npc.MaxHP, price,
				b.npc.HP, b.npc.MaxHP, got, c.want)
		}
	}
}
