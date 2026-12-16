package entity

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"
)

// The original world-14 spawn rows, never names or a shared class template.
// A zero first delay means a health trigger, not a timer on zone entry.
const (
	mugwerpRow     EntityID = 165988
	vahkRow        EntityID = 166029
	trubRow        EntityID = 165977
	gnawtoothRow   EntityID = 166188
	ambassadorRow  EntityID = 166215
	maerikRow      EntityID = 166217
	templarRow     EntityID = 165956
	wardenRow      EntityID = 166057
	captainRow     EntityID = 166083
	invokerRow     EntityID = 166084
	cabalisRow     EntityID = 166051
	channelerRow   EntityID = 166186
	gathererRow    EntityID = 166164
	devoutRow      EntityID = 166167
	executionerRow EntityID = 166239
)

type gukTiming struct{ first, repeat int }

var gukTimers = map[EntityID]gukTiming{
	mugwerpRow: {8, 18}, vahkRow: {10, 16}, trubRow: {8, 16}, gukAgraRow: {7, 14},
	gnawtoothRow: {10, 18}, ambassadorRow: {}, maerikRow: {8, 18},
	templarRow: {14, 14}, wardenRow: {18, 18}, captainRow: {18, 18}, invokerRow: {14, 14},
	cabalisRow: {16, 16}, channelerRow: {15, 15}, gathererRow: {18, 18}, devoutRow: {15, 15},
	executionerRow: {0, 20},
}

// Only the original copies get this binding. Grave and knight identity belong
// to the instance, not to a pull. No creature is cloned or resurrected here.
type gukMini struct {
	boss    *NPC
	knights [2]EntityID
	grave   gukSpot
	buried  bool
	*gukPull
}

// Next is measured from the actual tell. At is the next transition within
// this cast. Each new phase starts on the tick that announces it. A stall
// can never eat a warning or land several damage ticks in one update.
type gukPull struct {
	Next, At, Started time.Time
	Phase             gukPhase
	Target, Partner   EntityID
	Origin            gukSpot
	Heading           float32
	Marks             map[string]*gukMark
	Effects           map[EntityID]gukEffect
	Stagger, Exposed  time.Time

	Grounded                int
	Broken                  bool // Trub has already staggered this formation
	Rescuers                map[EntityID]time.Time
	Offers                  int
	Accepted                gukTerm
	Steel                   int
	Empowered               time.Time
	Rally                   []EntityID
	LastCarrier, LastBearer EntityID
	Count                   int // beats, skulls, or remaining pulses
	Check, Shield           int
	Steps                   map[EntityID]gukStep
}

type gukPhase string

const (
	idleGuk      gukPhase = ""
	thunderOne   gukPhase = "first strike"
	thunderTwo   gukPhase = "second strike"
	maskPet      gukPhase = "servant"
	maskBoss     gukPhase = "master"
	formation    gukPhase = "formation"
	backMark     gukPhase = "back"
	biteWindup   gukPhase = "bite"
	deathRoll    gukPhase = "roll"
	terms        gukPhase = "terms"
	vial         gukPhase = "vial"
	fever        gukPhase = "fever"
	shieldTurn   gukPhase = "shield"
	shackles     gukPhase = "shackles"
	threeBeats   gukPhase = "drum"
	jadeFirst    gukPhase = "jade"
	jadeSecond   gukPhase = "echo"
	staffRaised  gukPhase = "staff"
	skulls       gukPhase = "skulls"
	stolenBreath gukPhase = "drain"
	quickHarvest gukPhase = "harvest"
	spores       gukPhase = "spores"
	stillness    gukPhase = "stillness"
	verdict      gukPhase = "verdict"
)

func (w *World) openGukMinisLocked(in *dungeonInst) {
	var knights [2]EntityID
	for _, id := range in.npcs {
		b := w.NPCs[id]
		if b == nil || !b.gukTest || b.World != 14 || b.Instance != in.id || b.stepPlaced || b.Owner != 0 || b.petOf != 0 || b.Dead {
			continue
		}
		switch b.CopyOf {
		case 165973:
			knights[0] = id
		case 165976:
			knights[1] = id
		}
		if _, ok := gukTimers[b.CopyOf]; !ok {
			continue
		}
		f := &gukMini{boss: b}
		b.gukMini = f
		in.gukMinis = append(in.gukMinis, f)
	}
	for _, f := range in.gukMinis {
		if f.boss.CopyOf == trubRow {
			f.knights = knights
		}
	}
}

func (w *World) pullGukMiniLocked(f *gukMini, now time.Time) {
	if f.gukPull != nil || f.boss.Dead || f.boss.Owner != 0 {
		return
	}
	f.gukPull = &gukPull{Next: now.Add(time.Duration(gukTimers[f.boss.CopyOf].first) * time.Second)}
	if f.boss.CopyOf == trubRow {
		for _, id := range f.knights {
			if k := w.gukKnightLocked(f, id); k != nil && k.Owner == 0 {
				w.joinAddLocked(k, f.boss)
			}
		}
	}
}

func (w *World) stepGukMinisLocked(in *dungeonInst, now time.Time) {
	for _, f := range in.gukMinis {
		b := f.boss
		if w.NPCs[b.ServerID] != b || b.Dead || b.Owner != 0 {
			w.endGukMiniLocked(f)
			continue
		}
		if b.CurrentEnemy == 0 {
			if f.gukPull != nil && !w.gukSurvivorLocked(b) {
				w.giveUpLocked(b)
			} else {
				w.endGukMiniLocked(f)
			}
			continue
		}
		if f.gukPull == nil {
			w.pullGukMiniLocked(f, now)
		}
		if len(f.Rally) != 0 && !now.Before(f.Empowered) {
			w.clearGukRallyLocked(f)
		}
		w.trimGukEffectsLocked(f, now)
		party := w.gukPartyLocked(b)
		if len(party) == 0 {
			// A corner can break sight without ending combat. Never resolve
			// a pending hit on an absent party or carry a job into a repull.
			if !w.gukSurvivorLocked(b) {
				w.giveUpLocked(b)
				continue
			}
		}
		if f.Phase == idleGuk {
			if len(party) == 0 || now.Before(f.Next) || b.CopyOf == ambassadorRow {
				continue
			}
			w.warnGukMiniLocked(f, party, now)
			continue
		}
		switch b.CopyOf {
		case mugwerpRow, vahkRow:
			w.stepGukCasterLocked(f, party, now)
		case trubRow, gukAgraRow, gnawtoothRow:
			w.stepGukHallLocked(f, party, now)
		case ambassadorRow, maerikRow:
			w.stepGukElfLocked(f, party, now)
		default:
			w.stepGukMoveLocked(f, party, now)
		}
	}
}

func (w *World) warnGukMiniLocked(f *gukMini, party gukParty, now time.Time) {
	switch f.boss.CopyOf {
	case mugwerpRow, vahkRow:
		w.warnGukCasterLocked(f, party, now)
	case trubRow, gukAgraRow, gnawtoothRow:
		w.warnGukHallLocked(f, party, now)
	case maerikRow:
		w.throwVialLocked(f, party, now)
	default:
		w.warnGukMoveLocked(f, party, now)
	}
	if f.Phase != idleGuk {
		f.Next = now.Add(time.Duration(gukTimers[f.boss.CopyOf].repeat) * time.Second)
	}
}

func (f *gukMini) begin(phase gukPhase, now time.Time, seconds int) {
	f.Phase, f.Started, f.At = phase, now, now.Add(time.Duration(seconds)*time.Second)
}

func (w *World) finishGukCastLocked(f *gukMini) {
	if f.Phase == formation {
		w.braceKnightsLocked(f, false)
	}
	if f.Phase == shackles || f.Phase == deathRoll {
		w.clearGukEffectLocked(f, f.Target)
	}
	w.clearGukMarksLocked(f)
	f.Phase, f.At, f.Started = idleGuk, time.Time{}, time.Time{}
	f.Target, f.Partner, f.Rescuers = 0, 0, nil
	f.Check, f.Count, f.Grounded, f.Broken, f.Steps = 0, 0, 0, false, nil
}

func (w *World) endGukMiniLocked(f *gukMini) {
	if f == nil || f.gukPull == nil {
		return
	}
	w.finishGukCastLocked(f)
	for id := range f.Effects {
		w.clearGukEffectLocked(f, id)
	}
	w.clearGukRallyLocked(f)
	f.gukPull = nil
}

func (w *World) gukMiniDeathLocked(n *NPC) {
	n.gukBraced, n.gukRally = false, nil
	if n.petOf != 0 && n.CopyOf == mummyRow {
		if b := w.NPCs[n.petOf]; b != nil && b.gukMini != nil && b.CopyOf == vahkRow && n.Instance == b.Instance {
			b.gukMini.grave, b.gukMini.buried = npcSpot(n), true
		}
	}
	w.endGukMiniLocked(n.gukMini)
}

type gukSpot struct{ X, Y, Z float32 }

func npcSpot(n *NPC) gukSpot       { return gukSpot{n.X, n.Y, n.Z} }
func playerSpot(p *Player) gukSpot { return gukSpot{p.X, p.Y, p.Z} }
func (s gukSpot) ahead(h, d float32) gukSpot {
	x, z := math.Sincos(float64(h))
	return gukSpot{s.X + float32(x)*d, s.Y, s.Z + float32(z)*d}
}
func (s gukSpot) distance(t gukSpot) float32 {
	return float32(math.Hypot(float64(t.X-s.X), float64(t.Z-s.Z)))
}
func (s gukSpot) forward(t gukSpot, heading float32) float32 {
	x, z := math.Sincos(float64(heading))
	return (t.X-s.X)*float32(x) + (t.Z-s.Z)*float32(z)
}

func (w *World) gukNearLocked(s, t gukSpot, r float32) bool {
	return absf(s.Y-t.Y) <= 3 && s.distance(t) <= r && w.inSightLocked(14, s.X, s.Y, s.Z, t.X, t.Y, t.Z)
}

const gukRoomReach = 24

type gukParty []*Player

func (party gukParty) get(id EntityID) *Player {
	for _, p := range party {
		if p.ServerID == id && !p.IsDead() && !p.respawnPending() {
			return p
		}
	}
	return nil
}
func (party gukParty) pick(avoid EntityID) *Player {
	for _, p := range party {
		if p.ServerID != avoid {
			return p
		}
	}
	return party[0]
}
func (party gukParty) farthest(b *NPC) *Player {
	return slices.MaxFunc(party, func(a, c *Player) int {
		return cmp.Compare(npcSpot(b).distance(playerSpot(a)), npcSpot(b).distance(playerSpot(c)))
	})
}

func (w *World) gukMemberLocked(b *NPC, p *Player) bool {
	return p != nil && p.World == b.World && p.Instance == b.Instance && !p.visitsRaid(b.Instance) && w.presentLocked(p)
}
func (w *World) gukSurvivorLocked(b *NPC) bool {
	for _, p := range w.Players {
		if w.gukMemberLocked(b, p) {
			return true
		}
	}
	return false
}
func (w *World) gukPartyLocked(b *NPC) gukParty {
	var party gukParty
	for _, p := range w.Players {
		if w.gukMemberLocked(b, p) && w.gukNearLocked(npcSpot(b), playerSpot(p), gukRoomReach) {
			party = append(party, p)
		}
	}
	// Stable tie breaking, including equally near bite victims and rescuers.
	slices.SortFunc(party, func(a, b *Player) int { return cmp.Compare(a.ServerID, b.ServerID) })
	return party
}

func (w *World) gukTellLocked(b *NPC, party gukParty, format string, args ...any) {
	if w.SessionManager == nil {
		return
	}
	line := b.Name + ": " + fmt.Sprintf(format, args...)
	for _, p := range party {
		if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
			w.sendChatToSession(s, line)
		}
	}
}

func (w *World) gukHurtLocked(b *NPC, p *Player, pct int, name string, now time.Time) {
	if !w.gukMemberLocked(b, p) {
		return
	}
	w.mythicHurtPlayerLocked(b, p, max(1, p.MaxHP*pct/100), name+" hits you for %d.", now)
}
