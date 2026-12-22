package entity

import (
	"log"
	"math"
	"math/rand"
	"sort"
	"time"

	"github.com/eqoa/server/internal/database"
)

// balance.go — the game's balance, the GMs' to tune: tables balancelevel
// and balancecon (database/balance.go; the GM panel's "Balance by level"
// and "Balance by con", live). The reference server's measured formulas stay as they
// are (offence.go, defence.go, the players' stats); this scales what goes
// into a fight and what comes out of it, in one place:
//
//   - an NPC's hit points, by its level (applyBalanceLocked, at its spawn
//     and whenever the table changes);
//   - an NPC's melee hits, by its level and by its con on the one it hits
//     (a player or a pet): npcHitLocked; on a player, then the share its
//     class takes (balanceclass): npcHitPlayerLocked;
//   - what a player or a pet does to an NPC (melee, spells and their ticks,
//     procs, damage shields, a pet's hits, taunts and taps), by the NPC's
//     con on the attacker: takenLocked;
//   - a summoned pet's hit points and all its damage, by its owner's level,
//     and its fights con as its owner's would (balanceLevelOf): the spells'
//     pets lag their owners by up to thirteen levels at 60 (a magician's
//     last pet of its levels is Ghilan, 47), and a pet is its owner's
//     weapon. A charmed creature is still a creature: its own level's.
//   - a creature's heal out of a fight, by its level (RegenPct, npcregen.go);
//   - a necromancer's spectre's instant, how many of its own melee hits it
//     lands, by the pet's balance level (PetSpecialHits, petrotation.go);
//   - a root on an NPC, by its con on the root's caster: resisted at its
//     landing, freed by a hit (root.go);
//   - the combat arts' global cooldown, by the player's level (ArtCooldown):
//     an art (an ability with no cast time cast at a creature) started keeps
//     every other art from starting for that long; one sent in it is not
//     answered, as a cast sent while another is on (StartCast).
//
// The con is the NPC's level less its foe's (calcConColor's: 1-2 yellow, 3
// and more red). Training dummies are left as measured. Why the seed rows
// are what they are: claude-notes/balance-20261029.md, and the simulator
// that holds them to their targets (balancesim.go, balancesim_test.go).

// meleeIntn is the melee rolls' dice: a player's hit on an NPC, an NPC's
// on a player or a pet, a pet's on an NPC (a test's and the fight
// simulator's own, balancesim.go).
var meleeIntn = rand.Intn

// spellIntn is the dice of a spell's amount in its range (spellAmount).
var spellIntn = rand.Intn

// Balance is the tables, read.
type Balance struct {
	levels      []database.BalanceLevel // by level
	cons        []database.BalanceCon   // by diff
	classes     map[int]database.BalanceClass
	classLevels map[int][]database.BalanceClassLevel // by class, each by level
}

// NewBalance is a balance of these rows (any order); none changes nothing.
func NewBalance(levels []database.BalanceLevel, cons []database.BalanceCon) *Balance {
	b := &Balance{levels: append([]database.BalanceLevel(nil), levels...), cons: append([]database.BalanceCon(nil), cons...)}
	sort.Slice(b.levels, func(i, j int) bool { return b.levels[i].Level < b.levels[j].Level })
	sort.Slice(b.cons, func(i, j int) bool { return b.cons[i].Diff < b.cons[j].Diff })
	return b
}

// WithClasses is the balance with these class rows (balanceclass) in place
// of its own (its class and level rows kept).
func (b *Balance) WithClasses(rows []database.BalanceClass) *Balance {
	ls, cs := b.Rows()
	out := NewBalance(ls, cs)
	out.classes = map[int]database.BalanceClass{}
	for _, r := range rows {
		out.classes[r.Class] = r
	}
	if b != nil {
		out.classLevels = b.classLevels
	}
	return out
}

// WithClassLevels is the balance with these class and level rows
// (balanceclasslevel) in place of its own.
func (b *Balance) WithClassLevels(rows []database.BalanceClassLevel) *Balance {
	out := b.WithClasses(b.ClassRows())
	out.classLevels = map[int][]database.BalanceClassLevel{}
	for _, r := range rows {
		out.classLevels[r.Class] = append(out.classLevels[r.Class], r)
	}
	for _, rs := range out.classLevels {
		sort.Slice(rs, func(i, j int) bool { return rs[i].Level < rs[j].Level })
	}
	return out
}

// ClassLevelRows is the balance's class and level rows, by class and level.
func (b *Balance) ClassLevelRows() []database.BalanceClassLevel {
	if b == nil {
		return nil
	}
	var out []database.BalanceClassLevel
	for _, rs := range b.classLevels {
		out = append(out, rs...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Class != out[j].Class {
			return out[i].Class < out[j].Class
		}
		return out[i].Level < out[j].Level
	})
	return out
}

// classLevelPct is a column of balanceclasslevel for the class at the
// level: its row's, the line between its rows, the end row's past them; 100
// for a class with none.
func (b *Balance) classLevelPct(class, level int, col func(database.BalanceClassLevel) float64) float64 {
	if b == nil {
		return 100
	}
	rs := b.classLevels[class]
	if len(rs) == 0 && IsCustomClass(class) {
		rs = b.classLevels[LikeClass(class)] // a class of classdefs with no rows of its own: its like class's
	}
	if len(rs) == 0 {
		return 100
	}
	i := sort.Search(len(rs), func(i int) bool { return rs[i].Level >= level })
	switch {
	case i == len(rs):
		return col(rs[len(rs)-1])
	case rs[i].Level == level || i == 0:
		return col(rs[i])
	}
	a, c := rs[i-1], rs[i]
	return between(level, a.Level, c.Level, col(a), col(c))
}

// MeleeTakenPctAt is the share of an NPC's melee hit a player of the class
// and level takes: balanceclass's figure times balanceclasslevel's at the
// level.
func (b *Balance) MeleeTakenPctAt(class, level int) float64 {
	return b.MeleeTakenPct(class) * b.classLevelPct(class, level, func(r database.BalanceClassLevel) float64 { return r.MeleeTakenPct }) / 100
}

// PetHPPctAt is the share of balancelevel's pet hit points a summoned pet of
// an owner of the class and level has (balanceclasslevel's pet_hp_pct).
func (b *Balance) PetHPPctAt(class, level int) float64 {
	return b.classLevelPct(class, level, func(r database.BalanceClassLevel) float64 { return r.PetHPPct })
}

// DealtPctAt is the share of a player's own damage that lands on an NPC for
// a player of the class and level, after the con's (balanceclasslevel's
// dealt_pct).
func (b *Balance) DealtPctAt(class, level int) float64 {
	return b.classLevelPct(class, level, database.BalanceClassLevel.Dealt)
}

// MeleeDealtPctAt is the share of a player's own melee (its auto-attack's
// hits) that lands on an NPC for a player of the class and level, times
// DealtPctAt's (balanceclasslevel's melee_dealt_pct).
func (b *Balance) MeleeDealtPctAt(class, level int) float64 {
	return b.classLevelPct(class, level, database.BalanceClassLevel.MeleeDealt)
}

// Rows is the balance's rows, by level and by diff (none for a nil balance).
func (b *Balance) Rows() ([]database.BalanceLevel, []database.BalanceCon) {
	if b == nil {
		return nil, nil
	}
	return append([]database.BalanceLevel(nil), b.levels...), append([]database.BalanceCon(nil), b.cons...)
}

// ClassRows is the balance's class rows, by class.
func (b *Balance) ClassRows() []database.BalanceClass {
	if b == nil {
		return nil
	}
	var out []database.BalanceClass
	for _, r := range b.classes {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Class < out[j].Class })
	return out
}

// MeleeTakenPct is the share of an NPC's melee hit a player of the class
// takes (balanceclass), 100 with no row.
func (b *Balance) MeleeTakenPct(class int) float64 {
	if b == nil {
		return 100
	}
	if r, ok := b.classes[class]; ok {
		return r.MeleeTakenPct
	}
	if r, ok := b.classes[LikeClass(class)]; ok && IsCustomClass(class) {
		return r.MeleeTakenPct
	}
	return 100
}

// curve is the line through points (x, y) at x: between two points the
// straight line, past the ends the end's (as the tables read).
func curve(points [][2]float64, x float64) float64 {
	if len(points) == 0 {
		return 0
	}
	sort.Slice(points, func(i, j int) bool { return points[i][0] < points[j][0] })
	if x <= points[0][0] {
		return points[0][1]
	}
	for i := 1; i < len(points); i++ {
		if a, c := points[i-1], points[i]; x <= c[0] {
			if c[0] == a[0] {
				return c[1]
			}
			return a[1] + (c[1]-a[1])*(x-a[0])/(c[0]-a[0])
		}
	}
	return points[len(points)-1][1]
}

// WithLevelColumn is the balance with one column of its level table made the
// line through points (level, value): rows are added at the points' levels
// (their other columns the table's there), and every row's column is set
// (cmd/balancesim's -try flags: rows tried before they are written).
func (b *Balance) WithLevelColumn(points [][2]float64, set func(*database.BalanceLevel, float64)) *Balance {
	ls, cs := b.Rows()
	have := map[int]bool{}
	for _, r := range ls {
		have[r.Level] = true
	}
	for _, p := range points {
		if l := int(p[0]); !have[l] {
			have[l] = true
			ls = append(ls, b.Level(l))
		}
	}
	for i := range ls {
		set(&ls[i], curve(points, float64(ls[i].Level)))
	}
	return NewBalance(ls, cs).WithClasses(b.ClassRows()).WithClassLevels(b.ClassLevelRows())
}

// WithConColumn is WithLevelColumn for the con table: one column of it made
// the line through points (diff, value).
func (b *Balance) WithConColumn(points [][2]float64, set func(*database.BalanceCon, float64)) *Balance {
	ls, cs := b.Rows()
	have := map[int]bool{}
	for _, r := range cs {
		have[r.Diff] = true
	}
	for _, p := range points {
		if d := int(p[0]); !have[d] {
			have[d] = true
			cs = append(cs, b.Con(d))
		}
	}
	for i := range cs {
		set(&cs[i], curve(points, float64(cs[i].Diff)))
	}
	return NewBalance(ls, cs).WithClasses(b.ClassRows()).WithClassLevels(b.ClassLevelRows())
}

// SeedBalance is the seed rows' balance (database.BalanceSeedLevels and
// BalanceSeedCons): what a database made today starts with.
func SeedBalance() *Balance {
	return NewBalance(database.BalanceSeedLevels, database.BalanceSeedCons).WithClasses(database.BalanceSeedClasses).
		WithClassLevels(database.BalanceSeedClassLevels)
}

// between is the line through (x0, y0) and (x1, y1) at x.
func between(x, x0, x1 int, y0, y1 float64) float64 {
	if x1 == x0 {
		return y0
	}
	return y0 + (y1-y0)*float64(x-x0)/float64(x1-x0)
}

// Level is the level table at an NPC's level: its row's, or the line
// between the rows on either side, or the nearest end's; every percent 100
// with no rows.
func (b *Balance) Level(level int) database.BalanceLevel {
	out := database.BalanceLevel{Level: level, HPPct: 100, DamagePct: 100, ConPct: 100, PetHPPct: 100, PetDamagePct: 100,
		RegenPct: npcCalmHealPct, PetSpecialHits: database.BalancePetSpecialHitsDefault, PlayerMeleePct: 100}
	if b == nil || len(b.levels) == 0 {
		return out
	}
	rows := b.levels
	i := sort.Search(len(rows), func(i int) bool { return rows[i].Level >= level })
	switch {
	case i == len(rows):
		out = rows[len(rows)-1]
	case rows[i].Level == level || i == 0:
		out = rows[i]
	default:
		a, c := rows[i-1], rows[i]
		out.HPPct = between(level, a.Level, c.Level, a.HPPct, c.HPPct)
		out.DamagePct = between(level, a.Level, c.Level, a.DamagePct, c.DamagePct)
		out.ConPct = between(level, a.Level, c.Level, a.ConPct, c.ConPct)
		out.PetHPPct = between(level, a.Level, c.Level, a.PetHPPct, c.PetHPPct)
		out.PetDamagePct = between(level, a.Level, c.Level, a.PetDamagePct, c.PetDamagePct)
		out.ArtCooldownMS = between(level, a.Level, c.Level, a.ArtCooldownMS, c.ArtCooldownMS)
		out.RegenPct = between(level, a.Level, c.Level, a.RegenPct, c.RegenPct)
		out.PetSpecialHits = between(level, a.Level, c.Level, a.PetSpecialHits, c.PetSpecialHits)
		out.PlayerMeleePct = between(level, a.Level, c.Level, a.PlayerMelee(), c.PlayerMelee())
	}
	out.Level = level
	return out
}

// PlayerMeleePctAt is the share of a player's own melee (its auto-attack's
// hits) that lands on an NPC of the level (balancelevel's player_melee_pct).
func (b *Balance) PlayerMeleePctAt(level int) float64 {
	return b.Level(level).PlayerMelee()
}

// ArtCooldown is the combat arts' global cooldown for a player of the level
// (balancelevel's art_cooldown_ms, by the player's level): how long after
// one art starts before another may (isArt). None with no rows.
func (b *Balance) ArtCooldown(level int) time.Duration {
	if b == nil || len(b.levels) == 0 {
		return 0
	}
	return time.Duration(math.Round(b.Level(level).ArtCooldownMS)) * time.Millisecond
}

// RegenPct is what a creature of the level heals at each heal out of a fight
// (npcregen.go: 10 s after it, then every 6 s), a percent of its maximum:
// npcCalmHealPct (20) with no rows.
func (b *Balance) RegenPct(level int) float64 {
	return b.Level(level).RegenPct
}

// PetSpecialHits is how many of its own melee hits a spectre of that balance
// level lands with its instant (petrotation.go): 3 with no rows.
func (b *Balance) PetSpecialHits(level int) float64 {
	return b.Level(level).PetSpecialHits
}

// isArt is whether a spell is a combat art for the global cooldown: an
// ability with no cast time cast at a creature (a Kick, a Bash, a strike). One
// paid for with an item is held by its stack instead (petition 1036: "the
// recast should be instant on agony but there is quite the delay between each
// dagger thrown"; Agony and its Rogue's Daggers are the only such today).
func isArt(s *CastSpell) bool {
	return s.CastTime <= 0 && s.Def.Harmful && s.Def.Reagent == ""
}

// Con is the con table at a level difference (the NPC's less its foe's), as
// Level reads the level table.
func (b *Balance) Con(diff int) database.BalanceCon {
	out := database.BalanceCon{Diff: diff, DamagePct: 100, TakenPct: 100}
	if b == nil || len(b.cons) == 0 {
		return out
	}
	rows := b.cons
	i := sort.Search(len(rows), func(i int) bool { return rows[i].Diff >= diff })
	switch {
	case i == len(rows):
		out = rows[len(rows)-1]
	case rows[i].Diff == diff || i == 0:
		out = rows[i]
	default:
		a, c := rows[i-1], rows[i]
		out.DamagePct = between(diff, a.Diff, c.Diff, a.DamagePct, c.DamagePct)
		out.TakenPct = between(diff, a.Diff, c.Diff, a.TakenPct, c.TakenPct)
		out.RootResistPct = between(diff, a.Diff, c.Diff, a.RootResistPct, c.RootResistPct)
		out.RootBreakPct = between(diff, a.Diff, c.Diff, a.RootBreakPct, c.RootBreakPct)
	}
	out.Diff = diff
	return out
}

// pct is n times p percent, rounded, at least 1 when n is.
func pct(n int, p float64) int {
	if n <= 0 || p == 100 {
		return n
	}
	return max(int(math.Round(float64(n)*p/100)), 1)
}

// NPCMaxHP is an NPC's hit points at its level under the balance.
func (b *Balance) NPCMaxHP(level int) int {
	return pct(NPCMaxHP(level), b.Level(level).HPPct)
}

// PetMaxHP is a summoned pet's of its level.
func (b *Balance) PetMaxHP(level int) int {
	return pct(NPCMaxHP(level), b.Level(level).PetHPPct)
}

// SetBalance puts a balance in place (nil: none) and gives every NPC the hit
// points it makes for its level, each keeping its share of them.
func (w *World) SetBalance(b *Balance) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.balance = b
	for _, npc := range w.NPCs {
		w.rebalanceLocked(npc)
	}
}

// LoadBalance reads the tables into the world (SetBalance): how many rows
// the level and con tables have.
func (w *World) LoadBalance(db *database.SQLiteDB) (levels, cons int, err error) {
	ls, err := db.BalanceLevels()
	if err != nil {
		return 0, 0, err
	}
	cs, err := db.BalanceCons()
	if err != nil {
		return 0, 0, err
	}
	cls, err := db.BalanceClasses()
	if err != nil {
		return 0, 0, err
	}
	cll, err := db.BalanceClassLevels()
	if err != nil {
		return 0, 0, err
	}
	w.SetBalance(NewBalance(ls, cs).WithClasses(cls).WithClassLevels(cll))
	log.Printf("Balance: %d level rows, %d con rows, %d class rows, %d class and level rows", len(ls), len(cs), len(cls), len(cll))
	return len(ls), len(cs), nil
}

// balanced is whether the balance acts on the NPC: not a training dummy
// (dummy.go), whose fights are the reference server's as measured.
func balanced(npc *NPC) bool { return npc != nil && npc.Dummy == NotDummy && npc.siege == nil } // a siege's hit points are its settings' (siege.go)

// summoned is whether the NPC is a summoned pet (a charmed creature is not).
func summoned(npc *NPC) bool { return npc.Owner != 0 && npc.Charm == nil }

// balanceLevelOf is the level the balance takes an NPC at: a summoned pet's
// owner's (while the owner is in the world), anything else its own.
func (w *World) balanceLevelOf(npc *NPC) int {
	if summoned(npc) {
		if o := w.petMasterLocked(npc); o != nil {
			return o.Level
		}
	}
	return npc.Level
}

// applyBalanceLocked gives an NPC the hit points the balance gives its level
// (a summoned pet its pet's of its owner's level: the base its own level's),
// whole: at its spawn (applyNPCSettingsLocked) or its summoning.
func (w *World) applyBalanceLocked(npc *NPC) {
	if !balanced(npc) || npc.add != nil && npc.add.pct > 0 {
		return // an add of a share keeps its share of its creature's hit points (summon.go)
	}
	if npc.isMerc() {
		syncMercBody(npc.merc) // a player's maxima of its body (merc.go)
		npc.HP = npc.MaxHP
		return
	}
	if summoned(npc) {
		// its level's, or a workbook pet's own (petstats.go)
		npc.MaxHP = pct(npc.petBaseHP(), w.balance.Level(w.balanceLevelOf(npc)).PetHPPct)
		if o := w.petMasterLocked(npc); o != nil && !npc.racialPet {
			// its owner's class and level's share of it (balanceclasslevel);
			// a racial ability's pet none (racialpet.go)
			npc.MaxHP = pct(npc.MaxHP, w.balance.PetHPPctAt(o.Class, o.Level))
		}
	} else {
		npc.MaxHP = w.balance.NPCMaxHP(npc.Level)
		if t := npc.tmpl; t != nil {
			// its class template's hit points on the balance's
			// (classtemplate.go keeps its base in tbase)
			npc.tbase.maxHP = npc.MaxHP
			npc.MaxHP = max(1, int(math.Round(float64(npc.MaxHP)*float64(t.HPPct)/100)))
		}
	}
	// its effects' maximum on its new hit points (pet.go)
	npc.effMaxHP, npc.heldMaxHP = 0, 0
	npc.MaxHP = npc.gukTestMaxHP(npc.turkeyHP(npc.MaxHP))
	npc.syncEffectMaxHP()
	npc.HP = npc.MaxHP
}

// rebalanceLocked is applyBalanceLocked keeping the NPC's share of its hit
// points (a table changed under a fight; a corpse stays at 0).
func (w *World) rebalanceLocked(npc *NPC) {
	if !balanced(npc) || npc.MaxHP <= 0 {
		return
	}
	share := float64(npc.HP) / float64(npc.MaxHP)
	w.applyBalanceLocked(npc)
	if npc.Dead {
		npc.HP = 0
		return
	}
	npc.HP = max(int(math.Round(share*float64(npc.MaxHP))), min(1, npc.HP))
}

// ConAt is the con table at a diff as an NPC of the level takes it: its
// level's con_pct of the way from 100 to the table's percents.
func (b *Balance) ConAt(level, diff int) database.BalanceCon {
	c := b.Con(diff)
	share := b.Level(level).ConPct / 100
	c.DamagePct = 100 + (c.DamagePct-100)*share
	c.TakenPct = 100 + (c.TakenPct-100)*share
	return c
}

// npcHitLocked is an NPC's melee hit of n on a foe of the level: times its
// level's damage and its con's on that foe.
func (w *World) npcHitLocked(npc *NPC, foeLevel, n int) int {
	if !balanced(npc) {
		return n
	}
	b := w.balance
	return pct(pct(n, b.Level(npc.Level).DamagePct), b.ConAt(npc.Level, npc.Level-foeLevel).DamagePct)
}

// npcHitPlayerLocked is an NPC's melee hit of n on a player: npcHitLocked's,
// then the share the player's class takes at its level (balanceclass and
// balanceclasslevel).
func (w *World) npcHitPlayerLocked(npc *NPC, p *Player, n int) int {
	if npc.k1000Melee() && npc.Level < p.Level {
		n = pct(n, w.balance.Level(npc.Level).DamagePct) // K1000 has the level's advantage, not the con (k1000.go)
	} else {
		n = w.npcHitLocked(npc, p.Level, n)
	}
	if !balanced(npc) {
		return n
	}
	return pct(n, w.balance.MeleeTakenPctAt(p.Class, p.Level))
}

// takenLocked is n of damage on an NPC from an attacker of the level: times
// what the NPC's con on that attacker lets through.
func (w *World) takenLocked(npc *NPC, attackerLevel, n int) int {
	if !balanced(npc) {
		return n
	}
	return pct(n, w.balance.ConAt(npc.Level, npc.Level-attackerLevel).TakenPct)
}

// dealtLocked is n of a player's own damage on an NPC (its melee, its spells
// and their ticks, procs and damage shields): takenLocked's at its level,
// then the share its class lands at its level (balanceclasslevel's
// dealt_pct).
func (w *World) dealtLocked(npc *NPC, p *Player, n int) int {
	n = w.takenLocked(npc, p.Level, n)
	if !balanced(npc) {
		return n
	}
	return pct(n, w.balance.DealtPctAt(p.Class, p.Level))
}

// spellDealtLocked is dealtLocked for n of a player's spell's damage on an
// NPC (its hit, its tick, a tap's take): a master class's ability takes the
// con's share alone, not its class's (masterClassSpellLocked). The audit of
// the master classes (jibrish, 2026-12-16: "Go with live if film for sure"):
// a level 60 Slayer filmed in 2009 landed Infernal Bond's plain figures,
// where the shadow knight's dealt_pct (130 from level 41) made them 30%
// larger here; every master class's ability hit so for a class above 100.
func (w *World) spellDealtLocked(npc *NPC, p *Player, n, spellID int) int {
	if !w.masterClassSpellLocked(spellID) {
		return w.dealtLocked(npc, p, n)
	}
	return w.takenLocked(npc, p.Level, n)
}

// masterClassSpellLocked reports whether a spell is a master class's own
// ability: a classspells row says a master class gets it (database.GotBy,
// World.spellRanks), or a master class's rank in cmcatalog adds it (the
// racial and archetype master classes' tags and abilities, whose rows may
// say only "eqoa-data"). Must be called with the lock held.
func (w *World) masterClassSpellLocked(id int) bool {
	if id == 0 {
		return false
	}
	if w.spellRanks[id].Master {
		return true
	}
	return w.cms != nil && w.cms.master[id]
}

// meleeDealtLocked is n of a player's own melee hit on an NPC (its
// auto-attack's): dealtLocked's, then the share of a player's melee that
// lands on an NPC of its level (balancelevel's player_melee_pct) times the
// share its class's melee lands at the player's level (balanceclasslevel's
// melee_dealt_pct); the user, 2026-11-04: at levels 1-10 the creatures' hit
// points and the players' melee on them lower, the healers' and casters'
// melee more. The share is rounded by chance (pctByChance), so it holds on
// average for a low level's small hits too.
func (w *World) meleeDealtLocked(npc *NPC, p *Player, n int, intn func(int) int) int {
	n = w.dealtLocked(npc, p, n)
	if !balanced(npc) {
		return n
	}
	return pctByChance(n, w.balance.PlayerMeleePctAt(npc.Level)*w.balance.MeleeDealtPctAt(p.Class, p.Level)/100, intn)
}

// pctByChance is n times p percent rounded up by the odds of its fraction (a
// hit of 2 at 75% lands 1 half the time and 2 the other half), where pct
// rounds to the nearest (at 75% a hit of 2 keeps all of it, one of 3 loses a
// third): the share holds on average whatever the hits' size. At least 1
// when n is; intn is the dice (meleeIntn), drawn only for a fraction.
func pctByChance(n int, p float64, intn func(int) int) int {
	if n <= 0 || p == 100 {
		return n
	}
	x := float64(n) * p / 100
	f := math.Floor(x)
	if frac := x - f; frac > 0 && float64(intn(1<<20)) < frac*(1<<20) {
		f++
	}
	return max(int(f), 1)
}

// petDealtLocked is n of a pet's damage on an NPC: a summoned pet's times its
// owner's level's pet damage (a charmed creature's own, an NPC's: none),
// then as takenLocked at the pet's balance level (balanceLevelOf).
func (w *World) petDealtLocked(pet, npc *NPC, n int) int {
	if !balanced(npc) {
		return n
	}
	lvl := w.balanceLevelOf(pet)
	if summoned(pet) {
		n = pct(n, w.balance.Level(lvl).PetDamagePct)
	}
	return w.takenLocked(npc, lvl, n)
}
