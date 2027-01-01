package entity

import (
	"fmt"
	"log"
	"math/rand"
	"strings"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// workbookmore.go — the rest of what EQOAEmu's spell workbook says, which the
// first reading kept as unsupported (the user, 2026-11-01: "lets add these").
// Each rule acts on a spell read from the workbook's effects (spelljson.go);
// where the workbook's legend gives the rule it is the legend's, else it is
// ours and says so.
//
//   - Procs that do more than hit or heal (a hate, a stat taken, a tick,
//     power): the proc casts them as a spell of its own, its bearer the
//     caster, at the proc's chance (an offensive one's, proc.go: by the
//     bearer's INT; a defensive one at every hit, the legend's "Defensive
//     procs have 100% proc rate on hit"), on the creature its bearer hits or
//     that hits its bearer, resisted as any workbook spell (workbook.go); its
//     effects for its bearer ("Self") on the bearer. A pet's do not fire yet.
//   - Melee resists (ours, on the legend's words: Pierce, Blunt, Slash and
//     Ranged Debuff are "Debuff to specific resist of enemy", and its known
//     issues have "Ranged" as pierce): a creature under a debuff of N takes
//     N% more from a player's melee of that kind, the weapon's attack type
//     deciding (1-2 slash, 3-4 and bare hands blunt, 5-6 and the ranged 7, 9
//     and 10 pierce), and resists that basis' spells the less, as an
//     element's debuff lowers its (npcResistKindPct).
//   - OFF Mods and DEF Mods (the legend: "Essentially increases relative
//     level of attacker over monster" and "of defender over monster"): the
//     bearer's melee counts its foe OFF levels lower (the defence offence.go
//     takes off a hit by the foe's level), and a creature's melee on the
//     bearer is a creature's of DEF levels lower (defence.go's roll by the
//     creature's level); a training dummy keeps its measured roll.
//   - HP Factors (the legend: "Increase to MAX hp based on your level (60 hp
//     at lvl 60)"): maximum hit points the factor times the level more.
//   - Pickpocket: a rogue's hand in a living creature's pockets takes tunar
//     by the creature's level (pickTake), an animal's too. It is its own coin:
//     what the creature's corpse holds (handlers/corpsecoins.go) is neither
//     raised nor lowered by it. A creature pays three picks a life, whoever
//     makes them: the whole, a half, a quarter (pickShares, the owner's,
//     2026-12-28), then it has nothing left until it spawns again (a restart
//     that keeps the creatures fills its pockets too). An account has a most it
//     can take in a day (picklimit.go). It picks
//     no creature more than pickReach levels above the ability's own. The
//     chance is the rogue's level against the creature's, no stat of its
//     (pickChancePct); caught, the creature fights, and the pick is not spent. An ability of two pickpockets (Rush, Quick Hands) makes
//     two picks. No item (the loot is rolled at the death, handlers/loot.go).
//   - Faction change (the workbook's FactionSet holds nothing; the effects
//     are the race illusions' and glamours'): a disguise, ours: while it
//     lasts no NPC of a faction attacks the bearer on sight by its standing
//     (aggro.go's faction rule), the creatures hostile by nature still do.
//   - Summon player (Call of the Hero): its caster's far group is asked, and
//     whoever accepts is brought beside it (callhero.go; until 2026-11-10 the
//     members in its range were brought, unasked, and no far one).
//   - Required equipment (the legend: "Spell must check equipped weapon types
//     before cast"): refused unless a hand holds one of the weapons it names
//     (1HS, 2HS, 1HB, 2HB, 1HP, 2HP, Range, Shield; None bare hands), in red
//     (ours: "You need a blunt weapon equipped to use Cleave.", equipRefusal),
//     no power spent, no lockout, the hands left as they are.
//   - Target types Animal and Summoned: refused at anything else, as a spell
//     for undead alone is (undead.go): an animal is wildlife (wildlife.go), a
//     summoned creature a pet, one that looks like a magician's or an
//     enchanter's pet or a gargoyle (summonedBodies, players' guides of 2006)
//     or one whose name's last word is a summoned kind's (summonedWords,
//     ours); "This spell only works on animals." and "... on summoned
//     creatures." (ours, the undead line's words).

// ProcSpell is one proc of a proc buff that casts more than a hit: what it
// does, how long what lasts of it lasts, its chance (0: an offensive proc's,
// by its bearer's INT), and whether a hit on the bearer sets it off.
type ProcSpell struct {
	Defense bool `json:",omitempty"`
	// Undead: it fires on undead creatures alone (the proc's own target type)
	Undead   bool          `json:",omitempty"`
	Effects  []SpellEffect `json:",omitempty"`
	Duration time.Duration `json:",omitempty"`
	Chance   int           `json:",omitempty"`
	// DebuffedPct is how many percent more its effects on the creature do (a
	// drain's take, and so its share) when the creature carries a lasting
	// harmful spell of the bearer's (procDebuffedMorePct), as a hit proc's:
	// Undead Servitude's drain (jibrish, 2026-12-07, board jib #1244 item 11).
	DebuffedPct int `json:",omitempty"`
	// FX is its own look at each proc (0 none), FXAt whom it plays on: none
	// named, its bearer where all it does is the bearer's (proclook.go)
	FX   uint32   `json:",omitempty"`
	FXAt procFXAt `json:",omitempty"`
}

// picks reports a pickpocket.
func (d *SpellDef) picks() bool {
	for _, e := range d.Effects {
		if e.Kind == EffectPickpocket {
			return true
		}
	}
	return false
}

// procSpellID is the id a proc's own spell lands under on a creature: its
// buff's negated and offset, so it neither takes the buff's place nor is
// taken for the buff.
func procSpellID(buff, i int) int { return -2_000_000 - buff*4 - i }

// procSpellsLocked fires the spell procs of effects (a player's own) on a creature: the
// offensive ones after one of its melee hits on it (defense false; effects the proc buffs that
// work at that hit: procpick.go), the defensive ones after the creature's hit on it. Must be
// called with the lock held.
func (w *World) procSpellsLocked(p *Player, sess *session.Session, effects []*ActiveEffect, npc *NPC, defense bool, now time.Time) {
	more := func(pct int) int { return procDebuffedMorePct(pct, npc, p.ServerID, now) }
	w.procSpellsOnLocked(p, sess, effects, defense, now, func() bool { return !npc.Dead }, func() bool { return w.undeadLocked(npc) }, more, npc.Name, npc.ServerID, func(cs *castState) {
		cs.targets = []EntityID{npc.ServerID}
		w.landOnNPCLocked(cs, p, sess, npc, now)
	})
}

// procSpellsOnLocked fires the spell procs of effects (p's own) of the kind at what standing and
// undead ask about (named name, for the log), land landing each: a creature (procSpellsLocked) or
// a duel's (duelprocs.go). more is the percent more a ProcSpell's DebuffedPct comes to on what it
// lands on (nil: none); foe is that side's id, for a look (proclook.go). Must be called with the lock held.
func (w *World) procSpellsOnLocked(p *Player, sess *session.Session, effects []*ActiveEffect, defense bool, now time.Time,
	standing, undead func() bool, more func(pct int) int, name string, foe EntityID, land func(*castState)) {
	for _, ae := range append([]*ActiveEffect(nil), effects...) {
		if !now.Before(ae.Until) {
			continue
		}
		for i, ps := range ae.ProcSpells {
			if ps.Defense != defense || !standing() || p.IsDead() || (ps.Undead && !undead()) || !now.Before(ae.Until) {
				continue
			}
			if !ps.Defense && ae.Rules.ProcTogether {
				if !ae.procTogether(p.StatNow, procIntn) {
					continue // a together effect's spell procs fire on its one roll a hit (proc.go)
				}
			} else {
				chance := ps.Chance
				if chance <= 0 {
					chance = procChancePct(p.StatNow(StatInt))
				}
				if procIntn(100) >= chance {
					continue
				}
			}
			var own, on []SpellEffect
			for _, e := range ps.Effects {
				if e.Self {
					own = append(own, e)
				} else {
					on = append(on, e)
				}
			}
			w.playerProcLookLocked(p, foe, ps.FX, ps.FXAt.onSelf(len(on) == 0))
			var lasts []SpellEffect
			for _, e := range own { // its share for its bearer
				switch n := spellAmount(e, p); e.Kind {
				case EffectHP:
					w.procHealLocked(p, sess, p, n)
				case EffectPower:
					p.Power = min(max(p.Power+n, 0), p.MaxPowerNow())
					p.StatsDirty = true
				case EffectHPTick, EffectPowerTick:
					e.Self = false // on its bearer as a spell's own target
					lasts = append(lasts, e)
				}
			}
			// a heal over time set off by a hit (Fervor's, Tribal Ward's "waits to
			// work till target is hit"): its own effect, under the proc's id, so
			// another hit renews it and never adds a second
			if len(lasts) > 0 {
				id := procSpellID(ae.SpellID, i)
				// its own heal-over-time slot, the proc's spell id (the owner,
				// 2026-11-28: "elder, faithful, bard heals should stack"): Tribal
				// Ward's heal (the shaman's Elder mastery) ticks beside every other
				// heal over time on its bearer, never held under a stronger one
				proc := CastSpell{SpellID: id, Name: ae.Name, Icon: ae.Icon, Level: p.Level,
					Def: SpellDef{Effects: lasts, Duration: ps.Duration, Workbook: true, Stack: procHoTSlot(id)}, figures: figuresProc}
				// a renewal by a later hit (or a landing over another heal over
				// time) keeps the running heal's next tick and lands nothing at
				// once, that tick once (placeHoTLocked; Live petition 5561, "Tribal
				// Ward is heal ticking twice", then 5643 for every heal, and since
				// 5964 no first tick lands twice)
				w.landOnPlayerLocked(&castState{spell: proc, caster: p.ServerID}, p, sess, p, now)
			}
			if defense {
				w.procUsedLocked(p, ae, now) // a once-only proc is spent (proconce.go)
			}
			if len(on) == 0 {
				continue
			}
			if m := 0; ps.DebuffedPct > 0 && more != nil {
				if m = more(ps.DebuffedPct); m > 0 {
					on = append([]SpellEffect(nil), on...) // the buff's own stay as they are
					for k := range on {
						on[k].Amount = on[k].Amount * (100 + m) / 100
						on[k].AmountMax = on[k].AmountMax * (100 + m) / 100
					}
				}
			}
			log.Printf("Proc: %s's %q casts on %s", p.Name, ae.Name, name)
			land(&castState{spell: CastSpell{SpellID: procSpellID(ae.SpellID, i), Name: ae.Name, Icon: ae.Icon, Level: p.Level,
				Scope: 1, Def: SpellDef{Effects: on, Duration: ps.Duration, Harmful: true, Workbook: true}, figures: figuresProc},
				caster: p.ServerID})
		}
	}
}

// meleeKindOf is the melee resist a weapon's attack type hits (the file's
// doc).
func meleeKindOf(attackType byte) Stat {
	switch attackType {
	case 1, 2:
		return StatSlash
	case 5, 6, 7, 9, 10:
		return StatPierce
	}
	return StatBlunt
}

// npcMeleeDebuffPct is how many percent more a creature takes from melee of
// a kind: its strongest debuff of that melee resist. attackType is the
// hitting weapon's (0 an ability's own pierce hit): the rogue's Rakish line
// raises only a one-handed piercer's hits (attack type 5), in either hand
// (the owner 2026-11-14: "raskish should only boost 1H pierce even if in
// offhand/mainhand"), not a two-handed piercer's or a ranged weapon's.
func npcMeleeDebuffPct(npc *NPC, kind Stat, attackType byte, now time.Time) int {
	most := 0
	for _, e := range npc.Effects {
		if !now.Before(e.Until) {
			continue
		}
		if kind == StatPierce && attackType != 0 && attackType != 5 && isRakish(e.Name) {
			continue
		}
		var v int
		switch kind {
		case StatPierce:
			v = e.Mods.Pierce
		case StatBlunt:
			v = e.Mods.Blunt
		case StatSlash:
			v = e.Mods.Slash
		}
		most = max(most, -v)
	}
	return most
}

// meleeDebuffed is a player's melee hit of n on a creature with its debuff
// of the kind of the weapon that made it (handType: hit its number in the
// round; a ranged weapon's when it is the ranged one that swings).
func meleeDebuffed(p *Player, hit int, npc *NPC, n int, now time.Time) int {
	t := p.handType(hit)
	if pct := npcMeleeDebuffPct(npc, meleeKindOf(t), t, now); pct > 0 {
		return n * (100 + pct) / 100
	}
	return n
}

// meleeArtDebuffed is a player's ability hit of n (negative) on a creature
// with that creature's melee resist debuff counted as a melee hit counts it
// (meleeDebuffed): one percent more for each point off the resist of the
// hit's kind, the strongest debuff on. The kind is the hit's resist when it
// is a melee one (pierce, slash, blunt; ranged is pierce); a backstab of no
// resist (Rush, Mug) goes by the weapon it swings, as its swing would.
// Petition 1738: Rakish Assault's 100 off pierce doubled the
// rogue's swings but not Assassinate, a backstab resisted by pierce; now
// every pierce, slash or blunt ability hit (the backstabs, Assassinate, the
// Rakish strikes, the knights' and warriors' slashing and crushing arts)
// grows with it. A hit with its own debuff_scale (Agony) keeps that.
func meleeArtDebuffed(d *SpellDef, e SpellEffect, p *Player, npc *NPC, n int, now time.Time) int {
	if n >= 0 || npc == nil || e.DebuffPct != 0 {
		return n
	}
	kind, t := StatNone, byte(0)
	switch e.Resist {
	case StatPierce, StatRanged:
		kind = StatPierce
		if e.Resist == StatRanged {
			t = 10 // a ranged ability's hit is no one-handed piercer's
		}
	case StatSlash, StatBlunt:
		kind = e.Resist
	case StatNone:
		if d != nil && d.Backstab && p != nil {
			t = p.heldType()
			kind = meleeKindOf(t)
		}
	}
	if kind == StatNone {
		return n
	}
	if pct := npcMeleeDebuffPct(npc, kind, t, now); pct > 0 {
		return n * (100 + pct) / 100
	}
	return n
}

// handType is the attack type of the weapon that made the player's hit, hit
// its number in the round (RoundHits, from 1), by the hands handProcLocked
// reads (weaponproc.go). An empty fist has type 0 (blunt).
// Petition 1557: Rakish's pierce debuff went by the main
// hand alone, so a slashing main hand with a piercer in the off hand had none
// of it; each hand's hits now go by that hand's weapon.
func (p *Player) handType(hit int) byte {
	g := &p.Gear
	if p.offHandHit(hit) {
		return byte(g.OffType)
	}
	return p.heldType()
}

// heldType is the attack type of the weapon it swings: the main hand's, or a ranged
// weapon's when it is the ranged one that swings (Gear.WeaponSlot 18).
func (p *Player) heldType() byte {
	if p.Gear.WeaponSlot == 18 {
		return byte(p.Gear.WeaponType)
	}
	return p.PrimaryType
}

// equipCodes are the workbook's weapon codes by the attack types that hold
// them (handlers' attack types: 1 and 2 slashing one- and two-handed, 3 and
// 4 crushing, 5 and 6 piercing, 7 a bow, 9 a crossbow, 10 thrown).
var equipCodes = map[string][]byte{"1HS": {1}, "2HS": {2}, "1HB": {3}, "2HB": {4}, "1HP": {5}, "2HP": {6},
	"RANGE": {7, 9, 10}, "RANGED": {7, 9, 10}}

// ReqEquipCodes is a spell's required equipment as equipFits reads it: its
// codes, upper case (1HS ... 2HP, RANGE, SHIELD, NONE, ANY), in its order.
func ReqEquipCodes(req string) []string {
	var out []string
	for _, tok := range strings.Split(strings.ToUpper(req), ",") {
		if tok = strings.TrimSpace(tok); tok != "" {
			out = append(out, tok)
		}
	}
	return out
}

// EquipCodeTypes is the attack types a weapon's code names (equipCodes):
// "1HS" 1, "RANGE" 7, 9 and 10; none for any other.
func EquipCodeTypes(code string) []byte { return equipCodes[code] }

// wantsRanged is whether a spell's required equipment names a ranged weapon
// (Range): the casts whose landing in melee reach gives back the hands a
// switch took off to take one up (cast.go handsBackLocked).
func wantsRanged(req string) bool {
	for _, code := range ReqEquipCodes(req) {
		if code == "RANGE" || code == "RANGED" {
			return true
		}
	}
	return false
}

// handEmpty is a hand with no weapon: nothing, or bare hands (11).
func handEmpty(t byte) bool { return t == 0 || t == 11 }

// equipFits reports whether the player's hands hold what a spell's required
// equipment names (any one of its codes).
func equipFits(p *Player, req string) bool {
	return HandsFit(req, p.PrimaryType, p.SecondaryType, p.Shield != 0)
}

// HandsFit reports whether hands holding weapons of these attack types (0 for
// none), and a shield or not, hold what a spell's required equipment names
// (any one of its codes): equipFits for hands not yet taken up, as Auto Weapon
// Swap looks at a weapon set before it takes it up (handlers/gearauto.go).
func HandsFit(req string, primary, secondary byte, shield bool) bool {
	for _, tok := range strings.Split(strings.ToUpper(req), ",") {
		switch tok = strings.TrimSpace(tok); tok {
		case "", "ANY":
			return true
		case "SHIELD":
			if shield {
				return true
			}
		case "NONE":
			if handEmpty(primary) && handEmpty(secondary) {
				return true
			}
		default:
			for _, t := range equipCodes[tok] {
				if primary == t || secondary == t {
					return true
				}
			}
		}
	}
	return false
}

// equipRefusal is a cast's refusal for its required equipment, "" when the
// hands hold it: the line names the spell and the weapons it takes, in words
// (equipWords). The server never puts them in the hands itself: a player
// takes them up by hand and casts again (the owner, 2026-11-15: "abilities
// are causing players to auto switch weapons, but should require players to
// switch manually to use those abilities if they dont have the correct
// weapon"; from 2026-11-01 until then handlers/handswitch.go switched them
// from the pack, petition 5161's Cleave taking a No Dachi off for a club).
// The one exception is the player's own choice: with vanilla's Auto Weapon
// Swap on, the first of its own weapon sets that holds them is taken up
// before the cast (handlers/gearauto.go), and this refuses only when none does.
func equipRefusal(p *Player, req, spell string) string {
	if equipFits(p, req) {
		return ""
	}
	log.Printf("Cast: %s's hands (%d, %d, shield %v) hold none of %q", p.Name, p.PrimaryType, p.SecondaryType, p.Shield != 0, req)
	return equipRefusalLine(req, spell)
}

// equipRefusalLine is the refusal's words (ours): "You need a blunt weapon
// equipped to use Cleave.", "You need empty hands to use Fists of Fury." for
// None, "the right weapon" for codes it does not know.
func equipRefusalLine(req, spell string) string {
	worn, bare := equipWords(req)
	if spell == "" {
		spell = "that"
	}
	var need string
	switch {
	case len(worn) == 0 && bare:
		need = "empty hands"
	case len(worn) == 0:
		need = "the right weapon equipped"
	default:
		need = orList(worn) + " equipped"
		if bare {
			need += " or empty hands"
		}
	}
	return "You need " + need + " to use " + spell + "."
}

// equipWords is a required equipment's weapons in words, in its order: a
// kind held in either grip one word ("a blunt weapon" for 1HB and 2HB), a
// grip's three kinds one ("a one-handed weapon"), all six "a melee weapon",
// Range "a ranged weapon", Shield "a shield"; bare is whether it names None.
func equipWords(req string) (words []string, bare bool) {
	has := map[string]bool{}
	var order []string
	for _, code := range ReqEquipCodes(req) {
		if code == "RANGED" {
			code = "RANGE"
		}
		if !has[code] {
			has[code] = true
			order = append(order, code)
		}
	}
	kinds := []struct{ letter, word string }{{"S", "slashing"}, {"B", "blunt"}, {"P", "piercing"}}
	all := func(codes ...string) bool {
		for _, c := range codes {
			if !has[c] {
				return false
			}
		}
		return true
	}
	done := map[string]bool{}
	add := func(w string, codes ...string) {
		words = append(words, w)
		for _, c := range codes {
			done[c] = true
		}
	}
	for _, code := range order {
		if done[code] {
			continue
		}
		switch code {
		case "NONE":
			bare, done[code] = true, true
			continue
		case "RANGE":
			add("a ranged weapon", code)
			continue
		case "SHIELD":
			add("a shield", code)
			continue
		}
		if len(code) != 3 || equipCodes[code] == nil {
			continue // not a weapon's code: no word
		}
		grip, kind := code[:2], code[2:]
		switch {
		case all("1HS", "2HS", "1HB", "2HB", "1HP", "2HP"):
			add("a melee weapon", "1HS", "2HS", "1HB", "2HB", "1HP", "2HP")
		case all(grip+"S", grip+"B", grip+"P"):
			w := "a one-handed weapon"
			if grip == "2H" {
				w = "a two-handed weapon"
			}
			add(w, grip+"S", grip+"B", grip+"P")
		default:
			var word string
			for _, k := range kinds {
				if k.letter == kind {
					word = k.word
				}
			}
			switch {
			case all("1H"+kind, "2H"+kind):
				add("a "+word+" weapon", "1H"+kind, "2H"+kind)
			case grip == "1H":
				add("a one-handed "+word+" weapon", code)
			default:
				add("a two-handed "+word+" weapon", code)
			}
		}
	}
	return words, bare
}

// orList joins words as a sentence does: "a, b or c".
func orList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

// The refusals of a spell for animals or for summoned creatures alone (ours,
// the undead line's words).
const (
	castNotAnimal   = "This spell only works on animals."
	castNotSummoned = "This spell only works on summoned creatures."
)

// summonedWords are the last words of a summoned creature's name (ours): the
// elementals and their kin, golems, animations, familiars.
var summonedWords = map[string]bool{"elemental": true, "elementaling": true, "elementalkin": true, "golem": true,
	"animation": true, "familiar": true, "servant": true, "minion": true, "phantasm": true, "construct": true}

// summonedBodies are the bodies a magician's or an enchanter's pet wears
// (petstats), and the gargoyles'. The magician guides of the EQOA QuestMasters
// (2006): Arcane Dismissal "works on anything that looks like a magician's pet,
// an enchanter's pet, or a gargoyle", and "at the high end it works on
// geomancers constructs, gargoyles, and moots", none of which its last word
// names here (construct of earth, gargoyle soldier, guardian of saftemoot).
var summonedBodies = map[uint32]bool{
	0x3787521F: true, 0x37875220: true, 0x37875221: true, // Elemental_Earth1-3
	0x8A41623F: true, 0x8A416240: true, 0x8A416241: true, // Elemental_Fire1-3
	0xB620381F: true, 0xB6203820: true, 0xB6203821: true, // Elemental_Air1-3
	0xE7155302: true, 0xE7155303: true, 0xE7155304: true, // Elemental_Water1-3
	0xD70BB417: true, 0x1EB3AAEC: true, // Genie_Badi, Genie_BadiLord
	0x2F4EA104: true, 0xDBDA1FE9: true, // Genie_Djinn, Genie_DjinnLord
	0xEBBC3236: true, 0xAA489CBB: true, // Genie_Efreet, Genie_EfreetLord
	0x64B20292: true, 0x90DCF1D7: true, // Genie_Ghillan, Genie_GhillanLord
	0xDC3B344D: true, 0xDC3B344E: true, 0xDC3B344F: true, 0xDC3B3450: true, // the animations
	0xEC6A0604: true, 0x14328B36: true, 0xED3970FB: true, // Clay, Stone and Iron Golem
	0x0021353C: true, 0x95B15892: true, // Blade Swarm, Storm of Blades
	0xB4D2D132: true, 0xAEC5D9F6: true, // the gargoyles, the mithril and icebound ones
}

// summonedLocked reports a summoned creature (the file's doc).
func (w *World) summonedLocked(npc *NPC) bool {
	if npc.Owner != 0 || summonedBodies[uint32(npc.ModelID)] {
		return true
	}
	f := strings.Fields(strings.ToLower(npc.Name))
	return len(f) > 0 && summonedWords[f[len(f)-1]]
}

// targetKindStartLocked refuses a spell for animals or summoned creatures
// alone at anything else, as the cast begins. Must be called with the lock
// held.
func (w *World) targetKindStartLocked(d *SpellDef, targets []EntityID) (refusal string, fizzle bool) {
	for _, id := range targets {
		npc := w.NPCs[id]
		if npc == nil {
			continue
		}
		switch d.TargetKind {
		case "animal":
			if _, wild := w.wildlifeLocked(npc); !wild {
				return castNotAnimal, true
			}
		case "summoned":
			if !w.summonedLocked(npc) {
				return castNotSummoned, true
			}
		}
	}
	return "", false
}

// Pickpocket's chances and words (the live game's took and caught lines, as filmed; the
// empty one is ours).
//
// The chance is ours: even at the creature's level, 2 a level either way. The live game's
// players were caught even by animals far below them (2 of a level 60 rogue's 10 picks outside
// Qeynos, film) and put the chance "like how likely you are to roll 70 or above" (2004), so
// pickLeast. pickMost is the owner's (2027-01-01). No stat counts: players who stripped to their base stats and raised
// each saw no difference (2004).
//
// pickReach is how far above its own level an ability picks: a level 35 rogue's Pilfer, level
// 29, worked up to about level 43 and was "out of level" above it (2004; that Pilfer of level
// 29 no longer picks what a rogue of 41 to 43 hunts is told too). The other abilities' is
// taken to be the same.
const (
	pickBase     = 50
	pickPerLevel = 2
	pickLeast    = 30
	pickMost     = 60
	pickReach    = 14

	pickTook   = "You pickpocketed %d tunar."
	pickCaught = "You have been caught trying to pick pockets!"
	pickEmpty  = "%s has nothing left to take."
	// the live game's, as its players quote it of a charm (2005)
	pickTooHigh = "Your target is out of level range for that ability."
)

// pickShares are what a creature's first, second and third pick pay, in percent.
var pickShares = [...]int{100, 50, 25}

// pickTake is what a pick takes from a creature of that level: 3 + 0.15 x the level
// squared, a quarter either way, times the pick's share, at least 1. A fit (ours) to what
// players of the live game had: 3-5 from the animals outside Qeynos (film of a level 60
// rogue), 250-400 from level 50 phantoms and 500-550 from level 56 kappa guards (2004),
// 500-600 a Heist (2004).
func pickTake(level, share int, roll func(int) int) int {
	level = max(level, 1)
	base := 300 + 15*level*level // in hundredths
	return max((base*(75+roll(51))*share+500_000)/1_000_000, 1)
}

// pocketsLocked reports a creature with pockets to pick: none on what a player or the
// server makes at will (a pet, a training dummy, a duel's stand-in, a corpse of nothing's),
// as none of their corpses holds a coin. Must be called with the lock held.
func (npc *NPC) pocketsLocked() bool {
	return npc.Owner == 0 && npc.petOf == 0 && npc.Dummy == NotDummy && npc.Level > 0 && !npc.duelist && !npc.DuelSpawn() && !npc.CorpseOfNothing()
}

// pickIntn is pickpocket's dice (a test's own).
var pickIntn = rand.Intn

// pickChancePct is a pickpocket's chance, in percent.
func pickChancePct(p *Player, npc *NPC) int {
	return min(max(pickBase+pickPerLevel*(p.Level-npc.Level), pickLeast), pickMost)
}

// pickBeyond reports a creature too high for a pickpocket of that ability's level (0: an
// ability of no level, which has no reach).
func pickBeyond(ability int, npc *NPC) bool {
	return ability > 0 && npc.Level > ability+pickReach
}

// onlyPicks reports a spell that does nothing but pickpocket.
func (d *SpellDef) onlyPicks() bool {
	for _, e := range d.Effects {
		if e.Kind != EffectPickpocket {
			return false
		}
	}
	return len(d.Effects) > 0
}

// pickStartLocked refuses a spell that only pickpockets at a creature beyond its reach, as
// the cast begins. One that also strikes (Mug) is cast, and its picks alone fail
// (pickpocketLocked). Must be called with the lock held.
func (w *World) pickStartLocked(spell *CastSpell, targets []EntityID) string {
	if !spell.Def.onlyPicks() {
		return ""
	}
	for _, id := range targets {
		if npc := w.NPCs[id]; npc != nil && pickBeyond(spell.Level, npc) {
			return pickTooHigh
		}
	}
	return ""
}

// PurseFunc saves a character's purse as it then is (handlers'): run on its own
// goroutine, never under the World's lock.
type PurseFunc func(p *Player)

// OnPurse sets the hook a change to a player's purse made here goes through.
func (w *World) OnPurse(fn PurseFunc) {
	w.mu.Lock()
	w.onPurse = fn
	w.mu.Unlock()
}

// pickpocketLocked is a pickpocket of an ability of that level landing on a
// creature. Must be called with the lock held.
func (w *World) pickpocketLocked(p *Player, sess *session.Session, npc *NPC, ability int, now time.Time) {
	say := func(format string, args ...any) {
		if sess != nil {
			w.sendColoredLocked(sess, fmt.Sprintf(format, args...), [3]byte{255, 255, 255})
		}
	}
	if pickBeyond(ability, npc) {
		say(pickTooHigh)
		return
	}
	if npc.picks >= len(pickShares) || !npc.pocketsLocked() {
		say(pickEmpty, npc.Name)
		return
	}
	left := w.pickLeftLocked(p, now) // picklimit.go: the day's limit
	if left <= 0 {
		say(pickDone)
		return
	}
	if pickIntn(100) >= pickChancePct(p, npc) {
		log.Printf("Pickpocket: %s is caught by %s", p.Name, npc.Name)
		say(pickCaught)
		w.updateAggro(npc, p.ServerID, 1)
		return
	}
	n := min(pickTake(npc.Level, pickShares[npc.picks], pickIntn), left)
	npc.picks++
	w.pickDay.took[pickAccount(p)] += n
	p.Tunar += n
	economy.Made(economy.Pickpocket, p.CharServerID, p.Name, n)
	log.Printf("Pickpocket: %s takes %d tunar from %s (%d now)", p.Name, n, npc.Name, p.Tunar)
	say(pickTook, n)
	if sess != nil {
		sendPurse(sess, p.Tunar)
	}
	if fn := w.onPurse; fn != nil {
		go fn(p)
	}
}

// sendPurse is 0x0052: the purse, its tunar (zigzag), as a merchant's.
func sendPurse(sess *session.Session, tunar int) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodePlayerTunar)
	wr := buffer.NewWriter(msg.Span())
	wr.WriteUint16(uint16(protocol.OpcodePlayerTunar))
	wr.Write7BitEncodedInt64(int64(tunar))
	msg.SetSize(wr.Position())
	sess.Queue().AddWithSequence(msg)
}

// disguisedLocked is whether p is under a disguise no faction attacks on sight
// and every city takes in (disguisefloor.go): Master of Disguise's, or a form's
// that is no race's (a Brownie's). A race glamour or illusion only shows its
// race's standings (racefaction.go), so a camp that hates that race too
// attacks (the owner, 2026-12-26, petition 7305: a gnome in Glamour: Erudite
// walked the camp of Nasehir who hate both). Must be called with the lock held.
func (w *World) disguisedLocked(p *Player, now time.Time) bool {
	for _, e := range p.Effects {
		if e.Rules.Disguise && now.Before(e.Until) && !w.givesRaceRegardLocked(e, p.Sex) {
			return true
		}
	}
	return false
}

// npcMeleeRollFor is a creature's melee roll on a player: a creature's of
// its level, with its own OFF mods, less the player's DEF mods (the file's
// doc), a dummy's measured.
func npcMeleeRollFor(npc *NPC, p *Player) meleeRoll {
	if def := p.meleeDefMod(); def != 0 && npc.Dummy == NotDummy {
		r := creatureRoll(max(npc.attackLevel()-def, 1)).withMods(npc.creatureMods()) // its effects' STR and DEX (pet.go)
		r.Level = npc.Level                                                           // its con on the player is its own level's (offsetShare)
		return r
	}
	return npcMeleeRoll(npc)
}

// meleeOffMod is the levels the player's melee counts its foe lower by: its
// effects' OFF mods and its masteries' OFF MOD (cmbuy.go's passives, a master
// class's tag and abilities). Until 2026-12-16 a mastery's OFF and DEF MOD
// only showed (statsreport.go) and reached the damage formula's own
// variables (dmgformula.go a_cm_offmod), which keep them apart from the
// effects' (a_offmod), so nothing there counts them twice.
func (p *Player) meleeOffMod() int {
	return p.Mods.OffMod + p.CMEffects[cmSlotOff]
}

// meleeDefMod is the levels a creature's melee on the player counts lower by:
// its effects' DEF mods and its masteries' DEF MOD (meleeOffMod).
func (p *Player) meleeDefMod() int {
	return p.Mods.DefMod + p.CMEffects[cmSlotDef]
}

// attackLevel is the level a creature's melee rolls as: its own, moved by
// its effects' OFF mods (a debuff's negative lowers it), as a player's OFF
// mods move its own melee; never below 1. Until 2026-12-16 an OFF or DEF mod
// on a creature reached only the damage formula (dmgformula.go
// d_effect_offmod), so Expose's DEF mod did nothing. Nothing for a pet: its
// effects count through effectMods.
func (n *NPC) attackLevel() int {
	return max(n.Level+n.creatureMods().OffMod, 1)
}

// meleeDefenceAt is what a creature takes off a tank's roll on it
// (targetDefence) for an attacker whose OFF mods count it off levels lower:
// its level moved by its effects' DEF mods less off. A dummy keeps its
// measured defence (targetDefenceAt).
func (n *NPC) meleeDefenceAt(off int) float64 {
	return targetDefenceAt(n, n.Level+n.creatureMods().DefMod-off)
}

// isRakish is whether an effect is one of the rogue's Rakish line's
// (Rakish Lunge, Jab, Strike, Thrust, Assault).
func isRakish(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "rakish ")
}

// npcDefenseHealsLocked fires the heals set off by a hit (a defensive proc's
// heal over time on its bearer: Tribal Ward's "waits to work till target is
// hit", Fervor's) on a pet or a merc a creature just hit, as
// procSpellsOnLocked does on a player (Heirloom petition 3364: "Tribal Ward
// Shaman MC spell doesn't seem to be triggering on mercs"; until then a
// pet's or a merc's effects' defensive procs answered with damage alone,
// dshield.go). The chance is the proc's own, else its caster's INT's
// (procChancePct), the base one with its caster gone; the heal lands as its
// caster's, under the proc's id, so another hit renews it and never adds a
// second. Must be called with the lock held.
func (w *World) npcDefenseHealsLocked(n *NPC, now time.Time) { w.npcDefenseHealsAtLocked(n, nil, now) }

// npcDefenseHealsAtLocked is npcDefenseHealsLocked with the creature that hit n
// (nil: not known), whom a heal's look may play on (proclook.go).
func (w *World) npcDefenseHealsAtLocked(n, attacker *NPC, now time.Time) {
	var foe EntityID
	if attacker != nil {
		foe = attacker.ServerID
	}
	if n == nil || n.Dead || len(n.Effects) == 0 {
		return
	}
	for _, ae := range append([]*ActiveEffect(nil), n.Effects...) {
		if !now.Before(ae.Until) || len(ae.ProcSpells) == 0 {
			continue
		}
		caster := w.Players[ae.Caster]
		if caster == nil {
			continue // its heal's amounts are its caster's (spellAmount)
		}
		for i, ps := range ae.ProcSpells {
			if !ps.Defense || ps.Undead || n.Dead {
				continue
			}
			var lasts []SpellEffect
			for _, e := range ps.Effects {
				if e.Self && (e.Kind == EffectHPTick || e.Kind == EffectPowerTick) {
					e.Self = false // on its bearer as a spell's own target
					lasts = append(lasts, e)
				}
			}
			if len(lasts) == 0 {
				continue
			}
			chance := ps.Chance
			if chance <= 0 {
				chance = procChancePct(caster.StatNow(StatInt))
			}
			if procIntn(100) >= chance {
				continue
			}
			w.npcProcLookLocked(n, foe, ps.FX, ps.FXAt.onSelf(true))
			proc := CastSpell{SpellID: procSpellID(ae.SpellID, i), Name: ae.Name, Icon: ae.Icon, Level: caster.Level,
				Def: SpellDef{Effects: lasts, Duration: ps.Duration, Workbook: true}, figures: figuresProc}
			w.landOnPetLocked(&castState{spell: proc, caster: caster.ServerID}, caster, w.findSessionByEntityIDLocked(caster.ServerID), n, now)
		}
	}
}

// procHoTSlot is a hit-set-off heal over time's own slot (hot.go's hotSlot reads a workbook stack type): its proc
// spell id made positive (procSpellID is below -2,000,000), clear of the workbook's stack types (1-4) and of every
// spell's own (Marr's Blessing's 760121).
func procHoTSlot(procID int) int { return -procID }
