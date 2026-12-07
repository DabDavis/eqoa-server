package entity

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
)

// petstats.go — a summoned pet of the workbook's numbers (table petstats,
// database/petstats.go; the user's choice of 2026-11-01 for EQOAEmu's spell
// workbook: "Workbook wins, re-fit", then "workbook wins on all" and "the
// correct pet models are in the worksheet": its body and weapons over
// whatever this server's NPCs, aliases and stand-ins gave the pet, GMs'
// included). A summoning spell with a petstats row makes its pet out of the
// row:
//
//   - its body the row's (the template NPC its size and colours come from
//     one of this server's NPCs wearing that body, else the one pet.go would
//     have picked), its weapons the row's models with their kinds' attack
//     types on its hands, its name and level the row's (the level never
//     above its caster's);
//   - its hit points the row's in place of its level's, the balance's pet
//     columns on top as on any pet (balance.go: a re-fit's to tune), its
//     power, and its HoT (scaled as its hit points are) and PoT a tick;
//   - its armour, AGI and archetype take off a creature's hits on it as a
//     player's do (defence.go), its resists a creature's spells; its melee a
//     player's of its type with the row's weapon (offence.go: STR the top,
//     DEX the bottom), its off hand every other hit of a round;
//   - what it casts, the row's abilities (its own spells pinned by id,
//     through pettemplate.go's machinery), in place of its pet template's
//     (keep_template: those after them); the template row's class, swing,
//     melee proc and timed special (its crit) it keeps (the user's of
//     2026-10-30: the water pet a cleric, the earth a tank that quads, a
//     necromancer's pet a warrior's round), and with no
//     template row it swings as pet.go has it (an enchanter's once a round,
//     Grand Animation twice);
//   - the stances it takes are the row's ("Passive" alone: it fights only
//     when told to), and a non-combat pet (the workbook's contraptions and
//     swamp friends) fights nothing at all;
//   - none of petrotation.go's recorded necromancer rounds, openers and
//     instants, nor pettap.go's tap: its spells are the workbook's.
//
// A pet with no row is what it always was.

// petSheet is a petstats row as the world summons by it: its row, and its
// abilities with the spells they pin.
type petSheet struct {
	database.PetStats
	abilities []templateAbility
	arch      archetype
	problems  []string
}

// petSheetArch is the archetype a pet's type fights and defends as: a
// player's of it (no type, and a non-combat pet, a tank's: a pet's as
// pet.go had it).
func petSheetArch(typ string) archetype {
	switch typ {
	case database.PetTypeMelee:
		return archMelee
	case database.PetTypePriest:
		return archPriest
	case database.PetTypeCaster:
		return archCaster
	}
	return archTank
}

// pinnedTemplateSpell is the spell an ability pins, by id or by name.
func pinnedTemplateSpell(db *database.SQLiteDB, a database.TemplateAbility) (database.TemplateSpell, bool, error) {
	if a.SpellID != 0 {
		return db.TemplateSpellByID(a.SpellID)
	}
	return db.TemplateSpellNamed(a.Spell)
}

// pinWords is what an ability pins, for a problem's line.
func pinWords(a database.TemplateAbility) string {
	if a.SpellID != 0 {
		return fmt.Sprintf("no spell %d", a.SpellID)
	}
	return fmt.Sprintf("no spell named %q", a.Spell)
}

// loadPetSheets reads petstats: each row and its abilities' spells
// (LoadClassTemplates, at the start and after a GM's edit). A row the world
// cannot use is left out, a problem saying why.
func loadPetSheets(db *database.SQLiteDB) (map[int]*petSheet, []string, error) {
	rows, bad, err := db.PetStatsRows()
	if err != nil {
		return nil, nil, fmt.Errorf("petstats: %w", err)
	}
	var problems []string
	for _, b := range bad {
		problems = append(problems, "petstats "+b+" (its pets as before)")
	}
	ids := make([]int, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	out := make(map[int]*petSheet, len(rows))
	for _, id := range ids {
		row := rows[id]
		s := &petSheet{PetStats: row, arch: petSheetArch(row.Type)}
		for i, ra := range row.Abilities {
			a := templateAbility{TemplateAbility: ra,
				every: time.Duration(ra.Every * float64(time.Second)), first: time.Duration(ra.First * float64(time.Second))}
			if ra.SpellID != 0 || ra.Spell != "" {
				ts, ok, err := pinnedTemplateSpell(db, ra)
				if err != nil {
					return nil, nil, fmt.Errorf("petstats %d: %w", id, err)
				}
				if ok {
					a.pinned = templateSpellOf(ts)
				} else {
					s.problems = append(s.problems, fmt.Sprintf("ability %d: %s (it casts nothing)", i+1, pinWords(ra)))
				}
			} else if ra.Kind != database.AbilityTaunt && !(ra.Kind == database.AbilityHeal && ra.HealPct > 0) {
				s.problems = append(s.problems, fmt.Sprintf("ability %d: pins no spell (it casts nothing)", i+1))
			}
			s.abilities = append(s.abilities, a)
		}
		for _, p := range s.problems {
			problems = append(problems, fmt.Sprintf("petstats %d (%s) %s", id, row.Name, p))
		}
		out[id] = s
	}
	return out, problems, nil
}

// petBodyLocked is the NPC a workbook pet is made after: of this server's
// own NPCs wearing its body (not pets, not a GM's copies) at a person's size
// (petSizeLeast to petSizeMost), the most common size's, the lowest id; a
// body worn only bigger or smaller, the commonest wearer at the body's own
// scale, 1; else the one pet.go would have picked, its body put on (a body
// no NPC wears: the disc has it); nil when there is neither. Taken from
// every wearer, Hulking Bones wore the skeletal giants' body at their 2.2
// (the user, 2026-11-01: "hulking bones scale is too big"). Must be called
// with the lock held.
func (w *World) petBodyLocked(s *petSheet, spellName, lineName string, class int) *NPC {
	if s.Model != 0 {
		var wearing, sized []*NPC
		for _, npc := range w.NPCs {
			if !npc.Temporary && npc.Owner == 0 && uint32(npc.ModelID) == s.Model {
				wearing = append(wearing, npc)
				if npc.Size >= petSizeLeast && npc.Size <= petSizeMost {
					sized = append(sized, npc)
				}
			}
		}
		rescale := len(sized) == 0
		if !rescale {
			wearing = sized
		}
		if len(wearing) > 0 {
			sizes := map[float32]int{}
			for _, npc := range wearing {
				sizes[npc.Size]++
			}
			sort.Slice(wearing, func(i, j int) bool {
				a, b := wearing[i], wearing[j]
				if sizes[a.Size] != sizes[b.Size] {
					return sizes[a.Size] > sizes[b.Size]
				}
				return a.ServerID < b.ServerID
			})
			if rescale {
				body := *wearing[0]
				body.Size = 1
				return &body
			}
			return wearing[0]
		}
	}
	t := w.petTemplateLocked(spellName, lineName, class)
	if t == nil && s.Model != 0 {
		// no creature of its name or its line's, and no stand-in of its
		// caster's class: the row's body alone, a person's size (as a
		// familiar is made, familiar.go). A racial pet any class summons
		// (the Mermaid's Water Elementaling, tools/mermaid_pets_20261113.py:
		// no NPC wears its body or has its name) was no pet but to a
		// magician, whose stand-in an elementaling is
		return &NPC{ModelID: int64(s.Model), Size: 1}
	}
	if t == nil || s.Model == 0 {
		return t
	}
	body := *t
	body.ModelID = int64(s.Model)
	body.Size = 1
	body.PrimaryWeapon, body.SecondaryWeapon, body.Shield = 0, 0, 0
	body.lootAsk, body.lootShown, body.lootWithout = nil, 0, 0 // none of its spawn's loot (spawnlook.go)
	return &body
}

// A workbook pet takes the size its body's wearers have within a person's
// (ours): not a giant's that wears the same body (the skeletal giants' 2.2),
// nor a creature's shrunk below it.
const (
	petSizeLeast float32 = 0.75
	petSizeMost  float32 = 1.5
)

// applyPetSheet makes a new pet the row's: its body, weapons and their
// hands, its numbers for the balance and the fights (the file's doc).
func applyPetSheet(pet *NPC, s *petSheet) {
	pet.sheet = s
	if s.Model != 0 {
		pet.ModelID = int64(s.Model)
	}
	// the row's weapons, none where it names none, and no shield (the
	// workbook gives a pet two hands: a shield would make a creature's
	// Attack3 of its swing from 35, rounds.go)
	pet.PrimaryWeapon, pet.SecondaryWeapon, pet.Shield = int(s.PrimaryModel), int(s.SecondaryModel), 0
	if t := database.PetWeaponTypes[s.Wpn1Type]; t != 0 {
		pet.PrimaryType, pet.SecondaryType = t, attackTypeEmptyHand
		// a two-handed weapon's other hand holds nothing (its swing the
		// two-handed one); the second weapon's damage still takes every
		// other hit (petHitDamage)
		if t2 := database.PetWeaponTypes[s.Wpn2Type]; t2 != 0 && s.Wpn2Dmg > 0 && !database.PetTwoHanded(t) {
			pet.SecondaryType = t2
		}
		if database.PetTwoHanded(t) {
			pet.SecondaryWeapon = 0
		}
	}
	pet.OffMod, pet.DefMod = s.OffMod, s.DefMod
	if s.Wpn1Dmg > 0 {
		pet.WeaponDamage = s.Wpn1Dmg
	}
	if s.Size > 0 { // the row's own scale over its body's wearers' (petition 1283)
		pet.Size = s.Size
	}
}

// attackTypeEmptyHand is CLIENT's attack type of a hand that holds nothing.
const attackTypeEmptyHand byte = 11

// petBaseHP is a summoned pet's hit points before the balance's pet columns:
// its row's, else its level's.
func (n *NPC) petBaseHP() int {
	if n.sheet != nil && n.sheet.HP > 0 {
		return n.sheet.HP
	}
	return NPCMaxHP(n.Level)
}

// petStat is a workbook pet's stat with what its effects add, within its
// row's maximum for it; 0 for a pet with no row.
func (n *NPC) petStat(st Stat) int {
	s := n.sheet
	if s == nil {
		return 0
	}
	m := n.effectMods()
	base, add, top := 0, 0, 0
	switch st {
	case StatStr:
		base, add, top = s.Str, m.Str, s.StrMax
	case StatSta:
		base, add, top = s.Sta, m.Sta, s.StaMax
	case StatAgi:
		base, add, top = s.Agi, m.Agi, s.AgiMax
	case StatDex:
		base, add, top = s.Dex, m.Dex, s.DexMax
	case StatWis:
		base, add, top = s.Wis, m.Wis, s.WisMax
	case StatInt:
		base, add, top = s.Int, m.Int, s.IntMax
	case StatCha:
		base, add, top = s.Cha, m.Cha, s.ChaMax
	case StatAC:
		base, add = s.AC, m.AC
	case StatFR:
		base, add = s.FR, m.FR
	case StatCR:
		base, add = s.CR, m.CR
	case StatLR:
		base, add = s.LR, m.LR
	case StatPR:
		base, add = s.PR, m.PR
	case StatDR:
		base, add = s.DR, m.DR
	case StatAR:
		base, add = s.AR, m.AR
	}
	v := max(base+add, 0)
	if top > 0 {
		v = min(v, top)
	}
	return v
}

// sheetMeleeHit is a workbook pet's melee hit on a creature: a player's of
// its archetype with the row's weapon (offence.go's lines, the weapon whole:
// a pet's never wears), its STR and DEX what its row and effects give
// (petStat), its off hand's weapon on every other hit of a round when it
// has one. ok false for a pet with no weapon damage (petMeleeHit's
// creature roll).
func sheetMeleeHit(pet, t *NPC, intn func(int) int) (hit int, ok bool) {
	s := pet.sheet
	if s == nil || s.Wpn1Dmg <= 0 {
		return 0, false
	}
	dmg := s.Wpn1Dmg
	if s.Wpn2Dmg > 0 && pet.RoundHits%2 == 0 && pet.RoundHits > 0 {
		dmg = s.Wpn2Dmg // RoundHits counts the hit landing: its 2nd, 4th
	}
	d := float64(dmg)
	a := measuredArchs[s.arch]
	str, dex := float64(pet.petStat(StatStr)), float64(pet.petStat(StatDex))
	def := a.Defence*targetDefence(t) + t.creatureDefence(pet.Level) // its effects' AC and AGI (pet.go)
	high := int(math.Round(offHighD*d + offHighSTR*str + a.High - def))
	low := min(int(math.Round(a.LowShare*(offLowD+offLowDEX*dex)*d+a.Low-def)), high)
	floor := int(math.Floor(offFloorD*d + offFloorSTR*str))
	n := low
	if high > low {
		n += intn(high - low + 1)
	}
	return t.meleeTaken(max(n, floor, 1)), true // as the target's class template takes it (classtemplate.go)
}

// sheetHitOn is a creature's hit on a workbook pet: its roll on a player of
// the pet's archetype, the row's AC and AGI with its effects' (defence.go's
// hitOn).
func sheetHitOn(npc, pet *NPC, intn func(int) int) int {
	r := npcMeleeRoll(npc)
	a := pet.sheet.arch
	top := int(math.Round(r.Top - r.ACSlope*float64(pet.petStat(StatAC)) - agiSlope[a]*float64(pet.petStat(StatAgi)) + archOffset[a]))
	hit := top - r.Width + intn(r.Width+1)
	return max(hit, r.Floor, 1)
}

// sheetFigure is a workbook pet's spell's figure: each hit or heal of its
// effects rolled, plus its scale's share of the pet's stat ("Increase 15%
// based on STR": the workbook's Modifier and Percentage), within its cap, at
// the ability's percent; and the drained share of the hits.
func sheetFigure(pet *NPC, effects []SpellEffect, pct int, heal bool) (n, drained int) {
	for _, e := range effects {
		if e.Kind != EffectHP || e.Self {
			continue
		}
		if heal && (e.Amount <= 0 || e.Drain != DrainNone) || !heal && e.Amount >= 0 {
			continue
		}
		v := rollAmount(e)
		if e.Scale != StatNone && e.ScalePct != 0 {
			share := int(math.Round(float64(pet.petStat(e.Scale)) * float64(e.ScalePct) / 100))
			if v < 0 {
				v -= share
			} else {
				v += share
			}
		}
		v = capAmount(v, e.Cap)
		if v < 0 {
			v = -v
		}
		v = int(math.Round(float64(v) * float64(pct) / 100))
		n += v
		if e.Drain != DrainNone {
			drained += v
		}
	}
	return n, drained
}

// petSheetTemplate is the pet template a workbook pet fights by: its
// summoning's pettemplate row's class, swing and round (base; none: it keeps
// pet.go's warrior class and swing), its melee proc (petition 1388: the
// Swarming Deaths' own template's) and its timed special, the pet's crit
// (petition 1450, the magician Manifest's Badi Elder: "crit should be every
// 30 secs. Crit recommendation 2k": special_every and its kin, as a charm
// template's crit is cast, petTemplateSpecialLocked; until then a workbook
// pet left its template's special out), no share of its hit points, a melee
// hit on it or its own (the row's numbers are its own: its own melee share is
// the row's melee_pct, Live petition 5555), and the row's
// abilities, then the base's when the row keeps them, at most
// MaxTemplateAbilities.
func petSheetTemplate(s *petSheet, spell *CastSpell, base *petTemplate) *petTemplate {
	melee := s.MeleePct
	if melee <= 0 {
		melee = 100
	}
	ct := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "workbook pet " + s.SheetPetID, Class: -1,
		HPPct: 100, TakenPct: 100, MeleePct: melee}}
	row := database.PetTemplate{Spell: database.TemplateKey(spell.Name), Template: ct.Name, SwingClass: -1, Swing: -1}
	ct.abilities = append(ct.abilities, s.abilities...)
	if base != nil {
		ct.Class = base.tmpl.Class
		ct.ProcChance, ct.ProcDamage, ct.ProcName, ct.ProcResist = base.tmpl.ProcChance, base.tmpl.ProcDamage, base.tmpl.ProcName,
			base.tmpl.ProcResist
		// the timed special (a pet's crit), not special_chance: the kick by
		// chance in a round is a creature's alone
		b := &base.tmpl.ClassTemplate
		ct.Special, ct.SpecialFX, ct.SpecialDamage, ct.SpecialFixed = b.Special, b.SpecialFX, b.SpecialDamage, b.SpecialFixed
		ct.SpecialEvery, ct.SpecialFirst, ct.SpecialJitter, ct.SpecialFrom = b.SpecialEvery, b.SpecialFirst, b.SpecialJitter,
			b.SpecialFrom
		ct.Name = base.tmpl.Name + " (workbook pet " + s.SheetPetID + ")"
		row.Weapon, row.SwingClass, row.Swing, row.RoundMS = base.Weapon, base.SwingClass, base.Swing, base.RoundMS
		if s.KeepTemplate {
			ct.abilities = append(ct.abilities, base.tmpl.abilities...)
		}
	}
	if len(ct.abilities) > database.MaxTemplateAbilities {
		ct.abilities = ct.abilities[:database.MaxTemplateAbilities]
	}
	row.Template = ct.Name
	return &petTemplate{PetTemplate: row, tmpl: ct}
}

// petSheetStance is a new workbook pet's stance: defensive when it takes
// that, else the first of its row's (passive alone: it fights only when
// told to).
func petSheetStance(s *petSheet) petStance {
	if s == nil || s.TakesStance(int(petDefensive)) {
		return petDefensive
	}
	for st := petPassive; st <= petAggressive; st++ {
		if s.TakesStance(int(st)) {
			return st
		}
	}
	return petPassive
}

// petFights is whether the pet takes a fight at all: not a workbook
// non-combat pet's, nor a wizard's familiar (petition 1952), nor a row's that
// never attacks (petstats.never_attacks: told to or not, its type's defence
// kept).
func (n *NPC) petFights() bool {
	return n.sheet == nil || n.sheet.Type != database.PetTypeNonCombat && n.sheet.familiar() != familiarPlain && !n.sheet.NeverAttacks
}

// A wizard's familiar as petition 1952 has it (a GM, 2026-11-13: "Only the CM
// upgraded version of wizard familiars should attack when hit only. The default spell
// summoned familiar was permanently passive"): the familiar line's pets (Minor, Lesser,
// Greater, Elder and Arch Familiar, the Gargoyle Familiar: their rows' stances passive
// alone) fight nothing, told or not; the guardians the masteries make of them (Guardian
// Familiar 1-5's Lesser to Arch Guardian, the Gargoyle Guardian) fight only a creature
// hitting them or their master (petChooseTargetLocked), never when told to, never in
// another's fight. Told by their rows' names, the familiar line's own words.
const (
	familiarNone     = iota // any other pet
	familiarPlain           // the spell's familiar: permanently passive
	familiarGuardian        // the mastery's guardian: defends when hit
)

// familiar is which of a wizard's familiars the row is (familiarNone for any other).
func (s *petSheet) familiar() int {
	if s == nil {
		return familiarNone
	}
	words := strings.Fields(strings.ToLower(s.Name))
	if len(words) == 0 || len(words) > 2 {
		return familiarNone
	}
	switch words[len(words)-1] {
	case "familiar":
		return familiarPlain
	case "guardian":
		if s.Element == "arcane" { // the wizard's (no other pet row is an arcane guardian)
			return familiarGuardian
		}
	}
	return familiarNone
}

// petResistShare is the share of a creature's spell of the element a
// workbook pet resists (elemental.go, on the player's line: its figures are a player's), 0 for any other.
func (n *NPC) petResistShare(element Stat) float64 {
	if n.isMerc() {
		// a player's resists of its heirlooms and buffs (merc.go)
		if element == StatNone {
			element = StatAR
		}
		share, _ := playerResistShareNow(n.merc.body.StatNow(element), nil) // elemental.go: the player's line
		return share
	}
	if n.sheet == nil {
		return 0
	}
	if element == StatNone {
		element = StatAR
	}
	share, _ := playerResistShareNow(n.petStat(element), nil) // elemental.go: a pet's figures are on the player's line
	return share
}

// petElementalHit resolves one incoming hit and the share resisted (also
// used for a tap). A charmed Recluse uses the wild mob calculation, including
// debuffs. Other pets retain their usual rounding floor for this type of hit.
func (n *NPC) petElementalHit(element Stat, damage int, now time.Time, floor int) (int, float64) {
	if t := n.charmResists(); t != nil {
		pct := t.effectiveResistPct(n, element, now)
		return -creatureHitAtResist(-damage, pct), float64(pct) / 100
	}
	share := n.petResistShare(element)
	if damage > 0 && share != 0 { // below 0: a lowered resist adds (elemental.go)
		damage = max(floor, int(math.Round(float64(damage)*(1-share))))
	}
	return damage, share
}

// petSheetRegen is a workbook pet's tick (npcregen.go's petRegen): its row's
// HoT, scaled as the balance scaled its hit points, and PoT; a 50th of each
// maximum where its row gives none; and what its effects add to each, as any
// other pet's (petRegen). Until 2026-11-13 a workbook pet's tick took none of
// its effects' HoT and PoT, so a buff of them (Guided Meditation's) on a
// summoned pet did nothing.
func (n *NPC) petSheetRegen() {
	s := n.sheet
	hot, pot := max(1, n.MaxHP/50), max(1, n.MaxPower/50)
	if s.HoT > 0 {
		hot = s.HoT
		if base := n.petBaseHP(); base > 0 && n.MaxHP != base {
			hot = max(1, int(math.Round(float64(s.HoT)*float64(n.MaxHP)/float64(base))))
		}
	}
	if s.PoT > 0 {
		pot = s.PoT
	}
	m := n.effectMods()
	hot += max(m.HoT, 0)
	pot += max(m.PoT, 0)
	if n.HP > 0 && n.HP < n.MaxHP {
		n.HP = min(n.HP+hot, n.MaxHP)
	}
	if n.MaxPower > 0 && n.Power < n.MaxPower {
		n.Power = min(n.Power+pot, n.MaxPower)
	}
}

// petSheetSummaryLocked is the workbook's pets for the server's log
// (ClassTemplateSummary).
func (w *World) petSheetSummaryLocked() string {
	n := 0
	for _, s := range w.templates.sheets {
		n += len(s.abilities)
	}
	return fmt.Sprintf("%d summonings make a pet of its petstats row (%d abilities)", len(w.templates.sheets), n)
}

// logPetSheet is a workbook pet's summoning, for the log.
func logPetSheet(pet *NPC, s *petSheet) {
	log.Printf("Pet: %q is workbook pet %s (%s): body %#x, AC %d, STR %d DEX %d AGI %d, weapons %d %s / %d %s, %d abilities",
		pet.Name, s.SheetPetID, s.Type, uint32(pet.ModelID), s.AC, s.Str, s.Dex, s.Agi, s.Wpn1Dmg, s.Wpn1Type, s.Wpn2Dmg,
		s.Wpn2Type, len(s.abilities))
}
