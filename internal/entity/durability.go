package entity

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"sync"

	"github.com/eqoa/server/internal/session"
)

// durability.go — worn items wear in combat, and an item's condition sets
// what it gives (jibrish, 2026-12-07: "build it", the gear wear and repair
// change).
//
// What the era says (SOE's New Player Guide, its FAQ, Prima's Frontiers
// guide, the players of 2003-05): every item has hit points (itempattern.maxhp)
// and its own now (charinventory.remainHP); armour wears when a creature's
// melee lands on its wearer, a weapon as it lands its own hits; magic, death
// and duels wear nothing; an item's DUR (itempattern.duration, CLIENT's
// m_durability, shown as DUR: N) is how seldom it takes wear, 50 the average
// and 100 never; at full hit points an item gives all it lists and less as
// they fall, and one worn out "barely functions" but is never lost; a
// blacksmith mends it for its value times what it has lost (blacksmith.go in
// handlers, CLIENT's GetInvItemRepairCost). CLIENT wears nothing itself: the
// server tells it each item's hit points (0x0060), and its lists mark one
// below a quarter with an X.
//
// No source gives how much a hit takes. The figures here are ours, fitted to
// the era's reports of how long a set lasted and what repairs cost:
//
//   - A creature's melee hit of D (what landed, after armour) on a player: each
//     worn item that wears, with chance (100 - DUR) / 100, loses
//     round(rate x sqrt(D) x its place's weight) (armourWeight).
//   - The player's hit of D that lands on a creature: the hand that landed it
//     (the main weapon, the off hand's every second hit, a bow's shot),
//     with chance (100 - DUR) / 100, loses round(rate x sqrt(D)).
//   - Never: a GM, duels and other players' hits, spells, damage shields,
//     training dummies, a death.
//
// What it gives (ItemWorth): every stat, AC, HP, power, resist, HoT and PoT
// an item lists, and a weapon's DMG, whole down to 90% of its hit points,
// then less in a straight line to 80% at the X (CLIENT's mark below 25%), a
// tenth once X'd, and nothing worn out. Procs keep working. A penalty an item
// lists (a stat below 0) stays whole.
//
// Hit points 0 on a row with a maximum is a row whose hit points were never
// set (some old rows hold it), which the server has always counted whole, so
// wear takes an item no lower than 1 (wearFloor), and an item at 1 is worn
// out: it gives nothing until it is mended.
//
// The World keeps the worn items' hit points while they are worn (Gear.Pieces)
// and writes those that changed through the handlers' hook (OnItemWear) at
// most once a second a player, as it leaves, and at a save of everyone.

// WearRule is the shard's wear (config world.item_wear*): On lets combat wear
// items; Armour and Weapon are the rates (0: the defaults). An item's
// condition counts with wear off too: off, nothing wears.
type WearRule struct {
	On             bool
	Armour, Weapon float64
}

// The rates, ours: fitted to the era's players' reports (a tank's armour X'd
// in one to two hours of grinding, belts and earrings first, rings and helms
// seldom; a damage dealer's weapons X'd about when the tank's armour is).
const (
	wearArmourRate = 1.64
	wearWeaponRate = 0.92
)

func (r WearRule) armour() float64 {
	if r.Armour > 0 {
		return r.Armour
	}
	return wearArmourRate
}

func (r WearRule) weapon() float64 {
	if r.Weapon > 0 {
		return r.Weapon
	}
	return wearWeaponRate
}

func (r WearRule) String() string {
	if !r.On {
		return "item wear: off"
	}
	return fmt.Sprintf("item wear: on (armour %g, weapons %g a root of the damage)", r.armour(), r.weapon())
}

// SetWear sets the shard's wear.
func (w *World) SetWear(r WearRule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wear.rule = r
}

// Wear is the shard's wear.
func (w *World) Wear() WearRule {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.wear.rule
}

// The worth of an item's condition (jibrish, 2026-12-07: whole to 90%, 80% just
// above the X, "the X should take it to 10%, and 0 should take it to 0"): whole
// down to wearWholeAt, in a straight line to wearAtX at the X (CLIENT's mark
// below wearXAt), wearXd once X'd, nothing worn out (ItemCondition 0).
const (
	wearWholeAt = 0.90
	wearXAt     = 0.25
	wearAtX     = 0.80
	wearXd      = 0.10
)

// wearFloor is the fewest hit points wear leaves an item, which is worn out
// (a row's 0 is one never set: the file's doc).
const wearFloor = 1

// ItemCondition is an item's hit points over their most, 0 to 1: 1 for an
// item with no maximum, and for a row of 0 (never set; the file's doc); 0 for
// one worn out (wearFloor).
func ItemCondition(hp, maxHP int) float64 {
	switch {
	case maxHP <= 0 || hp <= 0 || hp >= maxHP:
		return 1
	case hp <= wearFloor:
		return 0
	}
	return float64(hp) / float64(maxHP)
}

// ItemXd is whether an item of hp hit points of maxHP is under the X (CLIENT's
// mark below wearXAt of its most), worn out too; never one of no maximum or a
// row never set (ItemCondition 1).
func ItemXd(hp, maxHP int) bool { return ItemCondition(hp, maxHP) < wearXAt }

// ItemWorth is what share of what it lists an item of condition c gives.
func ItemWorth(c float64) float64 {
	switch {
	case c >= wearWholeAt:
		return 1
	case c >= wearXAt:
		return wearAtX + (1-wearAtX)*(c-wearXAt)/(wearWholeAt-wearXAt)
	case c > 0:
		return wearXd
	}
	return 0
}

// worthStep is ItemWorth in whole percents: the stats are summed again when an
// item's step changes.
func worthStep(c float64) int { return int(math.Round(ItemWorth(c) * 100)) }

// armourWeight is how much of a creature's hit an item worn at the equip slot
// (charinventory.equiploc) takes (ours, shaped by the era's reports: shields
// much faster than armour of the same DUR; belts, bracers and earrings first;
// rings late; helms all but never). 0: it never wears from hits (the hands'
// slots wear as weapons; an item held, the bait).
func armourWeight(equipLoc int) float64 {
	switch equipLoc {
	case 17: // shield
		return 2
	case 5, 21, 12, 8, 11: // chest, robe, legs, bracers, belt
		return 1
	case 1, 2, 3: // hands, earrings
		return 0.75
	case 4, 6, 7, 13: // neck, bracelets, feet
		return 0.5
	case 9, 10: // rings
		return 0.25
	case 0: // head
		return 0.1
	}
	return 0
}

// wearDURUnset is the DUR an item of none (0) wears at: the era's average.
const wearDURUnset = 50

// ItemStat is one stat an item lists, by CLIENT's stat id (Gear.Add).
type ItemStat struct{ ID, V int }

// WornPiece is one worn item: its row, where it is worn, its hit points now
// and most, its DUR and what it lists. dirty: hit points the hook has not
// written yet.
type WornPiece struct {
	ItemID, EquipLoc int
	HP, MaxHP, Dur   int
	Stats            []ItemStat
	dirty            bool
}

// NewWornPiece is a worn item of a row's figures, its stats sorted by id.
func NewWornPiece(itemID, equipLoc, hp, maxHP, dur int, stats map[int]int) WornPiece {
	pc := WornPiece{ItemID: itemID, EquipLoc: equipLoc, HP: hp, MaxHP: maxHP, Dur: dur}
	for id, v := range stats {
		pc.Stats = append(pc.Stats, ItemStat{id, v})
	}
	sort.Slice(pc.Stats, func(i, j int) bool { return pc.Stats[i].ID < pc.Stats[j].ID })
	return pc
}

// condition is its ItemCondition.
func (pc *WornPiece) condition() float64 { return ItemCondition(pc.HP, pc.MaxHP) }

// wears is whether it can wear: a maximum and a DUR below 100.
func (pc *WornPiece) wears() bool { return pc.MaxHP > 0 && pc.Dur < 100 }

// takes rolls its DUR: whether this use wears it.
func (pc *WornPiece) takes(intn func(int) int) bool {
	dur := pc.Dur
	if dur <= 0 {
		dur = wearDURUnset
	}
	return dur < 100 && intn(100) < 100-dur
}

// lose takes n of its hit points, to wearFloor at the least (a row of 0 or
// above its most starts from its most). It reports whether its worth's step
// changed.
func (pc *WornPiece) lose(n int) bool {
	if n <= 0 || !pc.wears() {
		return false
	}
	hp := pc.HP
	if hp <= 0 || hp > pc.MaxHP {
		hp = pc.MaxHP
	}
	next := max(hp-n, wearFloor)
	if next == pc.HP {
		return false
	}
	before := worthStep(pc.condition())
	pc.HP, pc.dirty = next, true
	return worthStep(pc.condition()) != before
}

// SumPieces puts the worn items' stats into the sums, each positive one at
// its item's worth (rounded), and the swinging weapon's condition into
// WeaponCond. A Gear made without pieces (a simulation's, a test's) is left as
// it is.
func (g *Gear) SumPieces() {
	if len(g.Pieces) == 0 {
		return
	}
	g.Str, g.Sta, g.Agi, g.Dex, g.Wis, g.Int, g.Cha = 0, 0, 0, 0, 0, 0, 0
	g.MaxHP, g.MaxPower, g.AC = 0, 0, 0
	g.PR, g.DR, g.FR, g.CR, g.LR, g.AR = 0, 0, 0, 0, 0, 0
	g.PoTItems, g.HoTItems = nil, nil
	g.WeaponCond = 1
	for i := range g.Pieces {
		pc := &g.Pieces[i]
		worth := ItemWorth(pc.condition())
		for _, s := range pc.Stats {
			v := s.V
			if v > 0 && worth < 1 {
				v = int(math.Round(float64(v) * worth))
			}
			g.Add(s.ID, v)
		}
		if g.WeaponItem != 0 && pc.ItemID == g.WeaponItem {
			g.WeaponCond = pc.condition()
		}
	}
}

// ItemHP is a worn item's hit points to write (OnItemWear), and its most (0:
// not known, an item taken off before its hit points were written).
type ItemHP struct{ ItemID, HP, MaxHP int }

// ItemWearFunc writes the character's items' hit points and tells its client
// (sess nil: it has left), called off the World's lock, one call at a time.
type ItemWearFunc func(sess *session.Session, charServerID uint32, items []ItemHP)

// OnItemWear sets the hook that writes worn items' hit points.
func (w *World) OnItemWear(fn ItemWearFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wear.fn = fn
}

// wearState is the World's: the rule, the hook, the one flush at a time and
// the random source (rand.Intn; tests set their own).
type wearState struct {
	rule  WearRule
	fn    ItemWearFunc
	flush sync.Mutex
	intn  func(int) int
}

func (s *wearState) roll(n int) int {
	if s.intn != nil {
		return s.intn(n)
	}
	return rand.Intn(n)
}

// playerWear is a player's: dirty, a worn item's hit points not yet written;
// queued, a write on its way; gone, items taken off before theirs were written.
type playerWear struct {
	dirty, queued bool
	gone          map[int]int
}

// wearFlushEvery is how many ticks apart a player's changed items are written
// and told (1 s).
const wearFlushEvery = 10

// wearsLocked is whether p's gear wears now: a player's in the world (never
// a merc's body, a player of its kit whose gear its handlers set: merc.go). Must
// be called with the lock held.
func (w *World) wearsLocked(p *Player) bool {
	return w.wear.rule.On && !p.GM && !p.IsDead() && w.Players[p.ServerID] == p
}

// wearArmourLocked wears p's worn items for a creature's melee hit of dmg that
// landed. Must be called with the lock held.
func (w *World) wearArmourLocked(p *Player, dmg int) {
	if dmg <= 0 || !w.wearsLocked(p) {
		return
	}
	root, resum := math.Sqrt(float64(dmg)), false
	for i := range p.Gear.Pieces {
		pc := &p.Gear.Pieces[i]
		wt := armourWeight(pc.EquipLoc)
		if wt == 0 || !pc.wears() || !pc.takes(w.wear.roll) {
			continue
		}
		if pc.lose(int(math.Round(w.wear.rule.armour() * root * wt))) {
			resum = true
		}
		p.wear.dirty = p.wear.dirty || pc.dirty
	}
	if resum {
		w.gearChangedLocked(p)
	}
}

// wearWeaponLocked wears the hand that landed p's hit of dmg on a creature:
// its round's hit-th (handProcLocked's hands: the off hand's every second hit
// with a weapon there and none two-handed; a bow's shot the bow, which is then
// the swinging weapon). Must be called with the lock held.
func (w *World) wearWeaponLocked(p *Player, hit, dmg int) {
	if dmg <= 0 || !w.wearsLocked(p) {
		return
	}
	g := &p.Gear
	id := g.WeaponItem
	if g.OffArmed && !g.WeaponTwoHanded && hit > 0 && hit%2 == 0 {
		id = g.OffItem
	}
	if id == 0 {
		return
	}
	for i := range g.Pieces {
		pc := &g.Pieces[i]
		if pc.ItemID != id {
			continue
		}
		if !pc.wears() || !pc.takes(w.wear.roll) {
			return
		}
		resum := pc.lose(int(math.Round(w.wear.rule.weapon() * math.Sqrt(float64(dmg)))))
		p.wear.dirty = p.wear.dirty || pc.dirty
		if resum {
			w.gearChangedLocked(p)
		}
		return
	}
}

// gearChangedLocked sums p's gear again from its pieces and sends its stats
// at the next tick. Must be called with the lock held.
func (w *World) gearChangedLocked(p *Player) {
	p.Gear.SumPieces()
	p.RecalcStats(false)
	p.StatsDirty = true
}

// mergeWearLocked gives the pieces of p's new gear (made from its rows) the
// hit points p's worn items hold that are not written yet, and keeps those of
// the items taken off for the next write. Must be called with the lock held.
func (w *World) mergeWearLocked(p *Player, g *Gear) {
	held := make(map[int]WornPiece)
	for _, pc := range p.Gear.Pieces {
		if pc.dirty {
			held[pc.ItemID] = pc
		}
	}
	if len(held) == 0 && len(p.wear.gone) == 0 {
		return
	}
	merged := false
	for i := range g.Pieces {
		n := &g.Pieces[i]
		if o, ok := held[n.ItemID]; ok {
			n.HP, n.dirty, merged = o.HP, true, true
			delete(held, n.ItemID)
		} else if hp, ok := p.wear.gone[n.ItemID]; ok {
			n.HP, n.dirty, merged = hp, true, true
			delete(p.wear.gone, n.ItemID)
		}
	}
	for id, o := range held {
		if p.wear.gone == nil {
			p.wear.gone = make(map[int]int)
		}
		p.wear.gone[id] = o.HP
	}
	p.wear.dirty = merged || len(p.wear.gone) > 0
	if merged {
		g.SumPieces()
	}
}

// takeWearLocked is p's items' hit points not yet written, now taken. Must be
// called with the lock held.
func takeWearLocked(p *Player) []ItemHP {
	var out []ItemHP
	for i := range p.Gear.Pieces {
		pc := &p.Gear.Pieces[i]
		if pc.dirty {
			out = append(out, ItemHP{pc.ItemID, pc.HP, pc.MaxHP})
			pc.dirty = false
		}
	}
	for id, hp := range p.wear.gone {
		out = append(out, ItemHP{ItemID: id, HP: hp})
	}
	p.wear.gone, p.wear.dirty = nil, false
	return out
}

// wearFlushSystem sends each player's changed items to the hook, at most once
// a second a player. Must be called with the lock held.
func (w *World) wearFlushSystem() {
	if w.TickCount%wearFlushEvery != 0 || w.wear.fn == nil {
		return
	}
	for _, p := range w.Players {
		if p.wear.dirty && !p.wear.queued {
			p.wear.queued = true
			go w.FlushWear(p.ServerID)
		}
	}
}

// FlushWear writes the player's changed items now (a repair and a change of
// gear read the rows after it).
func (w *World) FlushWear(id EntityID) {
	w.wear.flush.Lock()
	defer w.wear.flush.Unlock()
	w.mu.Lock()
	p, ok := w.Players[id]
	if !ok {
		w.mu.Unlock()
		return
	}
	p.wear.queued = false
	items := takeWearLocked(p)
	fn, char := w.wear.fn, p.CharServerID
	if fn == nil || len(items) == 0 {
		w.mu.Unlock()
		return
	}
	sess := w.wearSessionLocked(id)
	w.mu.Unlock()
	fn(sess, char, items)
}

// wearSessionLocked is the player's session to tell, nil for none. Must be
// called with the lock held.
func (w *World) wearSessionLocked(id EntityID) *session.Session {
	if w.SessionManager == nil {
		return nil
	}
	return w.findSessionByEntityIDLocked(id)
}

// FlushWearOf writes a player's changed items as it leaves the world (an
// OnPlayerLeaving hook: no longer the World's, so no tick touches it).
func (w *World) FlushWearOf(p *Player) {
	w.wear.flush.Lock()
	defer w.wear.flush.Unlock()
	w.mu.Lock()
	items := takeWearLocked(p)
	fn := w.wear.fn
	w.mu.Unlock()
	if fn != nil && len(items) > 0 {
		fn(nil, p.CharServerID, items)
	}
}

// FlushAllWear writes every player's changed items (a save of everyone, as at
// a restart or a shutdown).
func (w *World) FlushAllWear() {
	type batch struct {
		sess  *session.Session
		char  uint32
		items []ItemHP
	}
	w.wear.flush.Lock()
	defer w.wear.flush.Unlock()
	w.mu.Lock()
	var all []batch
	for id, p := range w.Players {
		if items := takeWearLocked(p); len(items) > 0 {
			all = append(all, batch{w.wearSessionLocked(id), p.CharServerID, items})
		}
	}
	fn := w.wear.fn
	w.mu.Unlock()
	if fn == nil {
		return
	}
	for _, b := range all {
		fn(b.sess, b.char, b.items)
	}
}

// SetWornItemHP sets a worn item's hit points as its row now holds them (a
// repair), and its stats with them.
func (w *World) SetWornItemHP(id EntityID, itemID, hp int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.Players[id]
	if !ok {
		return
	}
	delete(p.wear.gone, itemID)
	for i := range p.Gear.Pieces {
		pc := &p.Gear.Pieces[i]
		if pc.ItemID == itemID {
			pc.HP, pc.dirty = hp, false
			w.gearChangedLocked(p)
			return
		}
	}
}
