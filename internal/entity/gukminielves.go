package entity

import (
	"math"
	"time"

	"github.com/eqoa/server/internal/worlds"
)

type gukTerm string

const (
	blood        gukTerm = "Blood"
	steel        gukTerm = "Steel"
	GukBloodSeal         = "Seal of Blood"
	GukSteelSeal         = "Seal of Steel"
)

func (f *gukMini) prices() (hp, melee int) {
	hp, melee = 18, 45
	if f.Accepted == blood {
		hp = 30
	}
	if f.Accepted == steel {
		melee = 75
	}
	return
}

// A single hit cannot bypass either offer. Even a first hit made before
// hate is assigned stops at the first threshold. Only Talk spends a vote.
func (w *World) ambassadorTakesLocked(f *gukMini, n int, now time.Time) int {
	if f.gukPull == nil {
		w.pullGukMiniLocked(f, now)
	}
	if f.Phase == terms {
		return 0
	}
	if f.Offers >= 2 {
		return n
	}
	b := f.boss
	gate := max(1, b.MaxHP*(75-40*f.Offers)/100)
	if b.HP-n > gate {
		return n
	}
	f.begin(terms, now, 6)
	f.Offers++
	w.pauseGukMiniLocked(f)
	a, c, ok := w.gukPairLocked(b, gukSpot{24632, -13.88, 29003}, gukSpot{24637, -14.73, 29003})
	if !ok {
		// A cramped pull may have no six-unit axis. Try two nearby places.
		a, c = w.nearGukSpotLocked(npcSpot(b), b.Facing, 1.5), w.nearGukSpotLocked(npcSpot(b), b.Facing+math.Pi, 1.5)
	}
	w.showGukMarkLocked(f, "blood", GukBloodSeal, worlds.GukBlood, a, b.Facing, 1)
	w.showGukMarkLocked(f, "steel", GukSteelSeal, worlds.GukSteel, c, b.Facing, 1)
	hp, melee := f.prices()
	w.gukTellLocked(b, w.gukPartyLocked(b), "Your blood or my steel. Talk to a seal in 6s! Blood costs %d%% HP. Steel adds %d%% melee for 10s. Silence costs both at base price.", hp, melee)
	return max(0, b.HP-gate)
}

// TalkGukSeal resolves the first valid interaction while holding the same
// lock as a timeout. A stale channel, spectator or other party cannot vote.
func (w *World) TalkGukSeal(p *Player, id EntityID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := w.NPCs[id]
	if n == nil || n.gukProp == nil {
		return false
	}
	f := n.gukProp
	if f.gukPull == nil || f.Phase != terms || f.boss.Dead || f.boss.CurrentEnemy == 0 ||
		p == nil || w.Players[p.ServerID] != p || !w.gukMemberLocked(f.boss, p) || !InRange(p, n, InteractRange) || !w.seesCreatureLocked(p, n) {
		return false
	}
	party := w.gukPartyLocked(f.boss)
	if party.get(p.ServerID) == nil {
		return false
	}
	now := time.Now()
	if !now.Before(f.At) {
		w.settleGukTermsLocked(f, party, "", now)
		return true
	}
	switch id {
	case f.Marks["blood"].id:
		w.settleGukTermsLocked(f, party, blood, now)
	case f.Marks["steel"].id:
		w.settleGukTermsLocked(f, party, steel, now)
	default:
		return false
	}
	return true
}

func (w *World) settleGukTermsLocked(f *gukMini, party gukParty, choice gukTerm, now time.Time) {
	hp, melee := f.prices()
	switch choice {
	case blood:
		w.gukTellLocked(f.boss, party, "Blood accepted! Pay %d%% HP.", hp)
	case steel:
		w.gukTellLocked(f.boss, party, "Steel accepted! My blows gain %d%% for 10s.", melee)
	default:
		hp, melee = 18, 45
		w.gukTellLocked(f.boss, party, "No answer! Pay 18%% HP and face 45%% stronger blows for 10s.")
	}
	f.Accepted = choice
	if choice != steel {
		for _, p := range party {
			// A nonlethal price, not a mitigable hit or an item transaction.
			cost := min(p.HP-1, p.MaxHP*hp/100)
			if cost <= 0 {
				continue
			}
			p.HP -= cost
			p.StatsDirty = true
			p.LastCombatTime = now
			if w.SessionManager != nil {
				if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
					me := s.PlayerObjectID()
					w.sendDamageIndication(s, me, -cost, me, 0)
				}
			}
		}
	}
	if choice != blood {
		f.Steel, f.Empowered = melee, now.Add(10*time.Second)
	}
	w.finishGukCastLocked(f)
}

func (w *World) stepGukElfLocked(f *gukMini, party gukParty, now time.Time) {
	if f.Phase == terms {
		if !now.Before(f.At) {
			w.settleGukTermsLocked(f, party, "", now)
		}
		return
	}
	w.stepFeverLocked(f, party, now)
}

func (w *World) nearGukSpotLocked(s gukSpot, h, r float32) gukSpot {
	for _, d := range [...]float32{r, r / 2} {
		for i := 0; i < 8; i++ {
			if at, ok := w.gukFloorSpotLocked(s, s.ahead(h+float32(i)*math.Pi/4, d)); ok {
				return at
			}
		}
	}
	return s
}

func (w *World) throwVialLocked(f *gukMini, party gukParty, now time.Time) {
	p := party.get(f.LastBearer)
	if p == nil {
		p = party.pick(f.boss.CurrentEnemy)
	}
	f.Target, f.Partner = p.ServerID, 0
	if len(party) > 1 {
		q := party.get(f.LastCarrier)
		if q == nil || q == p {
			q = party.pick(p.ServerID)
		}
		f.Partner = q.ServerID
		w.gukTellLocked(f.boss, party, "%s carries Blackglass! Stay over 3m apart for 3s. %s, bring the antidote AFTER it breaks!", p.Name, q.Name)
	} else {
		w.gukTellLocked(f.boss, party, "%s, the vial breaks in 3s! Step onto the cross after it cracks.", p.Name)
	}
	f.LastCarrier, f.LastBearer = f.Target, f.Partner
	f.begin(vial, now, 3)
	w.stepFeverLocked(f, party, now)
}

func (w *World) stepFeverLocked(f *gukMini, party gukParty, now time.Time) {
	p := party.get(f.Target)
	if p == nil {
		w.finishGukCastLocked(f)
		return
	}
	s := playerSpot(p)
	q := party.get(f.Partner)
	if q == nil {
		w.dropGukMarkLocked(f, "bearer")
		f.Partner = 0
	} else {
		w.showGukMarkLocked(f, "bearer", "Antidote", worlds.GukCure, playerSpot(q), 0, .8)
	}
	if f.Phase == vial {
		if now.Before(f.At) {
			w.showGukMarkLocked(f, "carrier", "Blackglass Fever", worlds.GukVial, s, p.Facing, 1)
			return
		}
		// Resolve the splash before checking for a cure. It can kill the
		// antidote bearer, in which case a ground cure is needed immediately.
		for _, a := range party {
			if a != p && w.gukNearLocked(s, playerSpot(a), 3) {
				w.gukHurtLocked(f.boss, a, 25, "Shattering glass", now)
			}
		}
		f.begin(fever, now, 1)
		f.Count = 5
		w.dropGukMarkLocked(f, "carrier")
		w.gukTellLocked(f.boss, party, "The glass breaks! Cure %s now.", p.Name)
		q = party.get(f.Partner)
	}
	if q != nil {
		w.showGukMarkLocked(f, "carrier", "Cure me", worlds.GukCure, s, 0, 1.2)
		if w.gukNearLocked(s, playerSpot(q), 2) {
			w.gukTellLocked(f.boss, party, "%s cures %s!", q.Name, p.Name)
			w.finishGukCastLocked(f)
			return
		}
	} else {
		f.Partner = 0
		w.dropGukMarkLocked(f, "bearer")
		w.dropGukMarkLocked(f, "carrier")
		if f.Marks["cure"] == nil {
			spot := w.nearGukSpotLocked(s, p.Facing, 2.5)
			w.showGukMarkLocked(f, "cure", "Antidote", worlds.GukCure, spot, 0, 1)
			w.gukTellLocked(f.boss, party, "%s, step onto the green cross!", p.Name)
		}
		if w.gukNearLocked(s, f.Marks["cure"].Spot, 1) {
			w.finishGukCastLocked(f)
			return
		}
	}
	if now.Before(f.At) {
		return
	}
	w.gukHurtLocked(f.boss, p, 7, "Blackglass Fever", now)
	f.Count--
	if f.Count == 0 || p.IsDead() {
		w.finishGukCastLocked(f)
		return
	}
	f.At = now.Add(time.Second)
}
