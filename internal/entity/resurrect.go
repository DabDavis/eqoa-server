package entity

import (
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// resurrect.go — the resurrection spells: a rez gives back its printed share
// of the experience debt its target's latest death added, once per death
// (a GM's review, F3 pass 19), when its target accepts it.
//
// The lines are EQOA-Data's (Information/databases/spells), as spelleffect
// holds them: "Target, Ressurect Player: restore 20% experience debt" (the
// cleric's Revive to Reviviscence, the druid's Renew and Nature's Renewal,
// the necromancer's Reanimate), "Ressurect Player: restore 60% experience
// debt" (Reclamation, with no target word), "Self, Ressurect Player: restore
// 20% experience debt" (the paladin's Faith's Revival to Faith's Renewal,
// whose mastery EQOA-Data calls "Self-rez") and "Target, 80% REZ" (the
// Exorcist's Divine Revival). readResurrect reads any clause holding a
// resurrection's word and one percentage.
//
// What the live game did, as eqoa.fandom.com's lists of Cleric, Druid,
// Shaman and Necromancer Spells word it: a rez "may only be cast on a target
// who is in a group with you, and only if they have died recently (the spell
// fizzles otherwise). If it is succesful, they will be prompted to choose to
// be teleported back to the spot they were last killed, and a portion of
// their experience debt will be removed. XP debt can only be removed this way
// once after every death." And: "XP debt is removed when the spell is cast,
// regardless of whether or not the player chooses to return to their place
// of death." Not here: a player declined the prompt because he was not ready,
// and lost the rez, its share taken at the cast and a second rez told "no
// experience to recover" (jibrish, 2026-12-07: "The xp debt removal AND the
// travel should only apply on confirmation. Its not just a trip back, it
// should if OUT OF LINE OF SITE OF THE REZZER send you back when accepted, and
// if in line of site rez you on top of the casters head briefly. In order to
// prevent abuse, make it so the rez window they get offered always specifies
// which one they are getting."). Here:
//
//   - a death at any level (playerDiedLocked, deathdebt.go) keeps what it added
//     to the debt, and where it happened, as the character's chance of a rez
//     (Player.Rez). A later death takes its place and ends any offer of the
//     earlier's, so the earlier one's debt and place are past recovering
//     (petition 1130: "One rez per death, if they die again they
//     lose the ability to get rez'd from the previous death. Only the latest rez
//     death location is saved");
//   - a rez at a player, dead (the 15 s before its respawn) or released,
//     found and in range as castTargetsLocked finds any player, only makes an
//     offer (offerRezLocked): nothing comes off the debt, no one moves, and
//     the chance is kept. Its caster's power is spent as it lands, as any
//     spell's. The offer is one of three kinds (RezKind), judged as the rez
//     lands, by its caster's line of sight to its target where it stands or
//     lies (rezSeesLocked: sight.go's two lines at a man's heights, either
//     clear, in the same world and instance; a world whose collision is not
//     loaded hides no one): in sight, here beside the caster; out of it, back
//     to where the target died; out of it with no place left (a town board's
//     way back taken: TakeDeathPlace), where the target stands. It is not
//     judged again at the answer: the offer says what its Yes does;
//   - the offer is CLIENT's prompt, 0x00D3's resurrect form, whose words are
//     the client's own (WORDS.TXT 611, "wants to resurrect you, do you
//     accept?") after the 63 bytes of a name the server sends; the kind goes
//     there, before the caster's name (RezPrompt: "Back to where you died:
//     Gnolie wants to resurrect you, do you accept?"), so the box itself says
//     which it is on a PS2 and on vanilla alike. A line in the chat says it in
//     full with the share it gives back, and the caster is told which kind it
//     offered;
//   - if the raid refuses a return, the offer closes but the original
//     chance and debt remain for another attempt, including on a self rez;
//   - otherwise its Yes in its time (TakeRezReturn) takes the spell's share of the
//     chance off the debt, at most what is still owed, judged as the offer was
//     made (a chance whose 30 minutes ran out while the box was up still
//     counts), and spends the chance: 0x00D9 with the new debt and a line to
//     the target, a line to the caster. Then the target, brought back to life
//     first when it lies dead, goes where the offer said: back to where it
//     died, the same way back as before; or set down over its caster where the
//     caster stands then, rezAbove over its feet, to drop beside it (where it
//     stood as it cast when it has left that world); or nowhere;
//   - its No, or no answer in RezOfferFor, leaves the chance as it was: a
//     later rez offers again. The target is told its chance stays open, the
//     caster that it was declined;
//   - one offer at a time (jibrish kept it, 2026-12-07): a rez at a target
//     with an offer waiting, a self rez's box among them, is refused as it
//     begins (the fizzle and a red line, no power), and one that lands on such
//     a target has spent its power, its caster told. A later rez cannot change
//     a box the target is about to answer;
//   - a rez on its own caster (a paladin's "Self" line, Faith's Revival to
//     Faith's Renewal, which lands on its caster whatever is targeted, as a
//     self spell does; or any rez cast at oneself) asks its caster instead
//     (jibrish, 2026-12-07: "Offer way back OR stay, paladins choice"): a
//     question box (0x0034, which a PS2 shows with its answers labelled; the
//     duels' sender, duelwire.go) with "Go back to where I died" and "Stay
//     here" (offerRezChoiceLocked). Either answer takes its share and spends
//     the chance; the first leads back to the body as a town board's way back
//     does (TakeRezChoice; handlers travel it). The box closed by its player,
//     or left unanswered for RezOfferFor, keeps the chance, as a No does; one
//     CLIENT closed itself as it came (a menu up: a 255 within
//     rezChoiceDeclinedWithin) is no answer, and handlers send it again. With
//     no place left to go back to (a town board's way back taken) there is
//     nothing to choose: its share comes off as it lands. With neither a share
//     nor a place it is refused as it begins, as any rez;
//   - a target with nothing to recover is refused as the cast begins, as an
//     undead-only spell is (undead.go): a fizzle, a red line, no power, no
//     lockout. A rez that finds nothing when it lands (another rez's offer
//     taken first, the chance's time ran out, the debt was paid) has spent its
//     power, as a heal on someone whole has, and the caster is told so. One
//     whose target died again before it landed offers its share of that newer
//     death's debt, the latest.
//
// Ours, as no record says otherwise:
//
//   - a chance counts for RezWindow, 30 minutes of the character's time in
//     the world: the lists' "died recently" gives no figure. The time stops at
//     a logout, as a spell effect's does (buffsave.go), so a lost connection
//     just after a death does not lose it;
//   - a rez offers even with no debt to give back, the way back alone
//     (petitions 1051, 1130). A rez has no level to it (petition 1130:
//     "including level 60 res on level 1");
//   - the offer waits RezOfferFor, and every MemoryDump in that time (a
//     respawn's above all, which closes CLIENT's prompt) shows it again, its
//     kind and its time left as they were (Live petition 5665: RezOfferDumped);
//   - the target need not be in the caster's group, as the user chose: any
//     player in range;
//   - the share is rounded to the nearest point of experience, at most 100%;
//   - the words of the lines told, of the kinds and of the refusals.

// RezWindow is how long after a death a rez still counts: 30 minutes of the
// character's time in the world (ours).
const RezWindow = 30 * time.Minute

// castNoRez is the refusal of a rez at a target with nothing to recover
// (ours), and what the caster is told when a rez lands on nothing.
const castNoRez = "%s has no experience to recover."

// castNoRezLate is castNoRez's line when the latest death left debt a rez could
// have given back but its chance's RezWindow has run out (Live petition 5414: a
// rez 45 minutes after the death read as "no experience to recover").
const castNoRezLate = "%s died too long ago: a resurrection gives back experience only within 30 minutes of a death."

// noRezLine is the line for a rez at t that finds nothing to recover now.
func noRezLine(t *Player, now time.Time) string {
	if t.Rez.Debt > 0 && t.Debt > 0 && !t.Rez.Until.IsZero() && !t.Rez.live(now) {
		return fmt.Sprintf(castNoRezLate, t.Name)
	}
	return fmt.Sprintf(castNoRez, t.Name)
}

// castNoRezFallen is the refusal of a rez at a fallen Hardcore character
// (hardcore.go; ours).
const castNoRezFallen = "%s was a Hardcore character and has fallen for good: no resurrection can bring them back."

// The refusal of a rez at a target whose offer still waits for its answer
// (one offer at a time; ours), and its caster's own.
const (
	castRezWaiting     = "%s already has a resurrection offered, waiting for their answer."
	castRezWaitingSelf = "You already have a resurrection offered: answer it first."
)

// rezWaitingLine is the line for a rez by p at t, whose offer still waits.
func rezWaitingLine(p, t *Player) string {
	if p == t {
		return castRezWaitingSelf
	}
	return fmt.Sprintf(castRezWaiting, t.Name)
}

// RezChance is what a resurrection may still give back: the debt the
// character's latest death added, until when. The zero RezChance is none.
type RezChance struct {
	Debt  int
	Until time.Time
	// Placed and the place are where the death was (petition 1051): a rez in
	// the chance's time offers its target the way back there, debt or none.
	// Kept with the chance over a logout and a restart (table charrez; petition
	// 1130, a GM: "Only the latest rez death location is saved").
	Placed   bool
	World    uint8
	X, Y, Z  float32
	Instance uint32
}

// live reports whether the chance still counts at now: a debt to give back
// or a place to go back to.
func (c RezChance) live(now time.Time) bool {
	return (c.Debt > 0 || c.Placed) && now.Before(c.Until)
}

// returns reports whether a rez still offers the way back to the body.
func (c RezChance) returns(now time.Time) bool {
	return c.Placed && now.Before(c.Until)
}

// RezKind is what a rez's Yes does besides its share (the file's doc; jibrish,
// 2026-12-07), judged as the rez lands.
type RezKind uint8

const (
	// RezBack: back to where the target died, out of its caster's sight.
	RezBack RezKind = iota
	// RezHere: set down over its caster, in its sight.
	RezHere
	// RezStay: where the target stands, out of its caster's sight with no
	// place left to go back to (a town board's way back taken).
	RezStay
)

// RezReturn is a rez's offer, waiting for the target's answer to CLIENT's
// prompt (0x00D3's resurrect form; its Yes is 0x00D4 1) until Until. The
// place is where its Yes leads: where the target died (RezBack), where its
// caster stood as it cast (RezHere: where the caster stands at the Yes, while
// it is still in that world and instance), where the target stood (RezStay).
// Caster is the caster's name, kept to show the prompt again (RezOfferDumped).
type RezReturn struct {
	World    uint8
	X, Y, Z  float32
	Instance uint32
	Until    time.Time
	Caster   string
	Kind     RezKind
	// CasterID finds the caster at the Yes; Spell and Pct are the rez's name
	// and its share of the latest death's debt; At is when it landed, the time
	// the chance is judged at (rezAmount).
	CasterID EntityID
	Spell    string
	Pct      int
	At       time.Time
	// Choice marks a self rez's question (offerRezChoiceLocked): Box is its
	// 0x0034's id, Asked when it last went, Told whether its player has been
	// told to close a menu to answer it. Its place is where its caster died.
	Choice bool
	Box    uint32
	Asked  time.Time
	Told   bool
}

// waiting reports whether the offer still waits for its answer at now.
func (r RezReturn) waiting(now time.Time) bool {
	return !r.Until.IsZero() && now.Before(r.Until)
}

// RezOfferFor is how long a rez's offer waits for its answer (ours).
const RezOfferFor = 2 * time.Minute

// rezAbove is how far over its caster's feet a rez in its sight sets its
// target down (jibrish, 2026-12-07: "rez you on top of the casters head
// briefly"): a body is the walk's capsule, 2 tall (sight.go), so its feet are
// at the top of the caster's head and it drops beside it. Under anything lower
// over the caster (Roofs: a tunnel's ceiling) it is set down at the caster's
// own height.
const rezAbove float32 = 2

// rezPromptRoom is what CLIENT's prompt takes of the text before its own
// words: Msg00D3's ReadString(name, 64), 63 bytes (handlers' buildSummonPrompt).
const rezPromptRoom = 63

// rezKindLead opens the prompt with its kind (jibrish, 2026-12-07: "make it so
// the rez window they get offered always specifies which one they are
// getting"; the words ours), and rezKindWhere and rezKindCaster say it in the
// lines to the target and to the caster.
var (
	rezKindLead   = [...]string{RezBack: "Back to where you died: ", RezHere: "Here, beside the caster: ", RezStay: "Where you stand: "}
	rezKindWhere  = [...]string{RezBack: "back to where you died", RezHere: "here at their side", RezStay: "where you stand"}
	rezKindCaster = [...]string{RezBack: "back to where they died", RezHere: "here at your side", RezStay: "where they stand"}
)

// The lines of an offer and its answer (ours).
const (
	rezOfferLine     = "%s offers to resurrect you %s, giving back %d of your experience debt. Yes takes it; No keeps your chance for a later rez."
	rezOfferNoDebt   = "%s offers to resurrect you %s, with no experience debt to give back. Yes takes it; No keeps your chance for a later rez."
	rezOfferedLine   = "Your %s offers %s a resurrection %s."
	rezDeclinedLine  = "You decline %s's resurrection. Your chance of one stays open for %d more minutes."
	rezDeclinedShort = "You decline %s's resurrection."
	rezDeclinedTold  = "%s declines your resurrection."
	rezOfferPassed   = "That offer of a resurrection has passed."
)

// rezChoiceBoxMark marks a self rez's question's id (0x0034's u32, echoed by
// 0x0035), beside the duels' 0x53 and handlers' marks (Call of the Hero's
// 0x63 and the rest).
const rezChoiceBoxMark = 0x67000000

// IsRezChoiceBox reports a 0x0035's id as a self rez's question's.
func IsRezChoiceBox(id uint32) bool { return id&0xFF000000 == rezChoiceBoxMark }

// RezChoiceBoxMark is rezChoiceBoxMark, for handlers' check of every box's mark
// (boxmarks_test.go).
func RezChoiceBoxMark() uint32 { return rezChoiceBoxMark }

// rezChoiceDeclinedWithin is how soon a closed box counts as one CLIENT closed
// itself (Msg0034: a box that comes while a menu is up is answered 255 at
// once) rather than one its player closed: handlers' genieDeclinedWithin.
const rezChoiceDeclinedWithin = 1500 * time.Millisecond

// A self rez's question and its answers, in the box's order, and its lines
// (ours).
const (
	rezChoiceAsk     = "Your %s gives back %d of your experience debt. Go back to where you died, or stay here?"
	rezChoiceAskNone = "Your %s has no experience debt to give back. Go back to where you died, or stay here?"
	rezChoiceBack    = "Go back to where I died"
	rezChoiceStay    = "Stay here"
	rezChoiceMenuUp  = "Your %s asks where to take you: close your menu to choose."
	rezChoiceClosed  = "You close your %s's choice. Your chance of a resurrection stays open for %d more minutes."
	rezChoiceShut    = "You close your %s's choice."
)

// RezChoice is what a self rez's answer did (TakeRezChoice), for handlers.
type RezChoice uint8

const (
	RezChoiceNone     RezChoice = iota // no such question waiting: nothing (a late answer told so)
	RezChoseBack                       // its share given: to the place returned
	RezChoseStay                       // its share given: no one moves
	RezChoiceDeclined                  // closed by its player: the chance kept
	RezChoiceMenuUp                    // closed by CLIENT as it came: no answer, to be asked again
)

// RezPrompt is the text CLIENT's resurrect prompt shows before its own words
// ("wants to resurrect you, do you accept?") for an offer of kind k by caster:
// the kind first, then the name, cut to fit rezPromptRoom with the kind whole.
// It ends in a space: Msg00D3 widens its own " " into a one-unit buffer
// (str8to16 with a size of 2), which holds only the terminator, so the name
// and the word run together on a PS2 (decomp viclient.cpp, vistring.cpp; the
// vanilla client joins them the same).
func RezPrompt(caster string, k RezKind) string {
	if int(k) >= len(rezKindLead) {
		k = RezBack
	}
	lead := rezKindLead[k]
	if room := rezPromptRoom - len(lead) - 1; len(caster) > room {
		caster = caster[:room]
	}
	return lead + caster + " "
}

// RezOfferFunc shows a player a rez's offer: CLIENT's prompt, prompt the text
// before its own words (RezPrompt; handlers: SendSummonPrompt). It runs under
// the World's lock and must not call back into the World.
type RezOfferFunc func(sess *session.Session, prompt string)

// OnRezOffer sets the hook that shows a rez's offer.
func (w *World) OnRezOffer(fn RezOfferFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rezOffer = fn
}

// reRezWord is a resurrection's word in a clause, whole: the lists'
// "Ressurect" (sic), "resurrect", "resurrection", "rez", "rezz".
var reRezWord = regexp.MustCompile(`\b(?:res+ur+ect\w*|rezz?)\b`)

// rePercent is a percentage in a clause.
var rePercent = regexp.MustCompile(`(\d+)\s*%`)

// rezShareOf reads a clause as a resurrection: its word and its one
// percentage ("ressurect player: restore 20% experience debt", "80% rez").
func rezShareOf(clause string) (int, bool) {
	if !reRezWord.MatchString(clause) {
		return 0, false
	}
	m := rePercent.FindAllStringSubmatch(clause, -1)
	if len(m) != 1 {
		return 0, false
	}
	n, _ := strconv.Atoi(m[0][1])
	return min(n, 100), n > 0
}

// readResurrect makes a resurrection (EffectResurrect, its Amount the share
// in percent) of the clause the line's reader left unread (ParseSpellText).
func (d *SpellDef) readResurrect() {
	var rest []string
	for _, u := range d.Unread {
		if pct, ok := rezShareOf(u); ok && d.Resurrects() == 0 {
			d.Effects = append(d.Effects, SpellEffect{Kind: EffectResurrect, Amount: pct, AmountMax: pct})
			continue
		}
		rest = append(rest, u)
	}
	d.Unread = rest
}

// Resurrects is the share, in percent, of the latest death's debt the spell
// gives back; 0 for a spell that is no resurrection.
func (d *SpellDef) Resurrects() int {
	for _, e := range d.Effects {
		if e.Kind == EffectResurrect {
			return e.Amount
		}
	}
	return 0
}

// noteRezChance keeps what a death added to the debt, and where it happened, as
// the character's chance of a rez: the latest death's alone, so an offer still
// waiting on the earlier one's way back ends with it (playerDiedLocked).
func (p *Player) noteRezChance(debt int, now time.Time) {
	p.Rez = RezChance{Debt: max(debt, 0), Until: now.Add(RezWindow), Placed: true, World: p.World,
		X: p.X, Y: p.Y, Z: p.Z, Instance: p.Instance}
	p.RezReturn = RezReturn{}
}

// rezAmount is what a rez of pct percent gives t back, its chance judged at
// now: its share of the latest death's debt, at most what t still owes; 0 for
// nothing to recover.
func rezAmount(t *Player, pct int, now time.Time) int {
	if pct <= 0 || !t.Rez.live(now) {
		return 0
	}
	n := (t.Rez.Debt*min(pct, 100) + 50) / 100
	return max(0, min(n, t.Debt))
}

// rezDue reports a rez of pct having something to do for t at now: a share to
// give back, or a way back to the body.
func rezDue(t *Player, pct int, now time.Time) bool {
	return rezAmount(t, pct, now) > 0 || t.Rez.returns(now)
}

// rezNamesAnotherLocked reports a rez's own targets naming a player other than
// its caster. The workbook gives nearly every rez a group's scope at an endless
// radius where its record and its line say a target, and an area of a group's
// starts from its caster (areaStartLocked), so until 2026-11-06 every such rez cast
// at someone landed on its caster, and on the group's others with no rez in it:
// no debt came off anyone (petition 1128: "rez does not work i think it my be self
// casting?"). Cast at someone, it is that one's alone. Must be called with the
// lock held.
func (w *World) rezNamesAnotherLocked(targets []EntityID, p *Player) bool {
	for _, id := range targets {
		if id != p.ServerID && w.Players[id] != nil {
			return true
		}
	}
	return false
}

// rezGroupNearLocked is the others of a group's rez cast at its caster, or a self
// spell's of a group's scope: the members of its group within r in its world, dead
// or alive, with something for it to do: a share of debt, or a way back to the body;
// none with an offer still waiting (one at a time). Must be called with the lock held.
func (w *World) rezGroupNearLocked(p *Player, pct int, r float32, now time.Time) []areaNear {
	var out []areaNear
	for _, m := range w.groupMembersLocked(p) {
		if m == p || !SamePlace(m, p) || m.RezReturn.waiting(now) || (rezAmount(m, pct, now) <= 0 && !m.Rez.returns(now)) {
			continue
		}
		if d := dist3(m.X, m.Y, m.Z, p.X, p.Y, p.Z); d <= r {
			out = append(out, areaNear{m.ServerID, d})
		}
	}
	return out
}

// rezStartLocked checks a rez as it begins (StartCast): when no target has
// anything to recover, nor the caster's group for a group's rez cast at its
// caster, the refusal's line, and a fizzle (the lists' "the spell fizzles
// otherwise"). A pet is no player: it has nothing to recover. Must be called with
// the lock held.
func (w *World) rezStartLocked(p *Player, spell *CastSpell, targets []EntityID, now time.Time) (refusal string, fizzle bool) {
	d := &spell.Def
	pct := d.Resurrects()
	if a := &spell.Area; a.Centre != AreaNone && (spell.Scope == 2 || d.Target == TargetGroup) && !w.rezNamesAnotherLocked(targets, p) &&
		len(w.rezGroupNearLocked(p, pct, a.radiusFor(false), now)) > 0 {
		return "", false
	}
	name, line := "", ""
	for _, id := range targets {
		if t := w.Players[id]; t != nil {
			if t.Fallen { // a fallen Hardcore character (hardcore.go)
				return fmt.Sprintf(castNoRezFallen, t.Name), true
			}
			if t.RezReturn.waiting(now) { // one offer at a time (the file's doc)
				return rezWaitingLine(p, t), true
			}
			if rezDue(t, pct, now) {
				return "", false
			}
			if name == "" {
				name, line = t.Name, noRezLine(t, now)
			}
		} else if npc := w.NPCs[id]; npc != nil && name == "" {
			name = strings.TrimSpace(npc.Name)
		}
	}
	if line != "" {
		return line, true
	}
	if name == "" {
		name = "Your target"
	}
	return fmt.Sprintf(castNoRez, name), true
}

// rezLandLocked is a rez landing on t, dead or alive: an offer to another
// (offerRezLocked), its own caster's choice (offerRezChoiceLocked), nothing
// taken otherwise (the file's doc). A spell that is no rez does nothing here. Must
// be called with the lock held.
func (w *World) rezLandLocked(cs *castState, caster *Player, casterSess *session.Session, t *Player, now time.Time) {
	pct := cs.spell.Def.Resurrects()
	if pct <= 0 {
		return
	}
	if t.Fallen { // a fallen Hardcore character: nothing brings it back (hardcore.go)
		t.Rez, t.RezReturn = RezChance{}, RezReturn{}
		if casterSess != nil {
			w.sendColoredLocked(casterSess, fmt.Sprintf(castNoRezFallen, t.Name), castRefusalRGB)
		}
		return
	}
	if t.RezReturn.waiting(now) { // another's offer landed first: one at a time
		log.Printf("Rez: %s's %q lands on %s, whose offer from %s still waits", caster.Name, cs.spell.Name, t.Name, t.RezReturn.Caster)
		if casterSess != nil {
			w.sendColoredLocked(casterSess, rezWaitingLine(caster, t), castRefusalRGB)
		}
		return
	}
	if !rezDue(t, pct, now) {
		log.Printf("Rez: %s's %q lands on %s with nothing to recover (chance %d, live %v; %d owed)",
			caster.Name, cs.spell.Name, t.Name, t.Rez.Debt, t.Rez.live(now), t.Debt)
		if casterSess != nil {
			w.sendColoredLocked(casterSess, noRezLine(t, now), castRefusalRGB)
		}
		return
	}
	if t == caster { // its caster's choice, or its share at once with no place left
		if t.Rez.returns(now) && casterSess != nil {
			w.offerRezChoiceLocked(casterSess, t, cs.spell.Name, pct, now)
			return
		}
		w.rezGiveLocked(t, caster.Name, caster.ServerID, cs.spell.Name, pct, now, now)
		return
	}
	w.offerRezLocked(caster, t, cs.spell.Name, pct, now)
}

// Resurrection Effects uses Revive's icon. A second return refreshes the same
// effect. An automatic respawn at bind never goes through this path.
const resurrectionEffectsID = -1026

func (w *World) applyRezEffectsLocked(p *Player, now time.Time) {
	w.addEffectLocked(p, &ActiveEffect{
		SpellID: resurrectionEffectsID, Name: "Resurrection Effects", Icon: 0xfb4355df,
		Until: now.Add(2 * time.Minute),
		Rules: EffectRules{Harm: true, NoCure: true, Kept: true},
	}, now)
	p.setRezVitals()
}

// rezGiveLocked judges the debt share at the time of the offer. The two
// minutes start when the spell is taken, even with no debt left.
func (w *World) rezGiveLocked(t *Player, caster string, casterID EntityID, spell string, pct int, offered, now time.Time) {
	w.applyRezEffectsLocked(t, now)
	n := rezAmount(t, pct, offered)
	added := t.Rez.Debt
	t.Debt -= n
	t.Rez = RezChance{}
	if n <= 0 {
		return
	}
	left := fmt.Sprintf(" (%d left).", t.Debt)
	if t.Debt == 0 {
		left = ", and it is paid off."
	}
	own := t.ServerID == casterID
	if ts := w.findSessionByEntityIDLocked(t.ServerID); ts != nil {
		sendExpDebt(ts, t.Debt)
		if own {
			w.sendChatToSession(ts, fmt.Sprintf("Your %s took %d off your experience debt%s", spell, n, left))
		} else {
			w.sendChatToSession(ts, fmt.Sprintf("%s's %s took %d off your experience debt%s", caster, spell, n, left))
		}
	}
	if c := w.Players[casterID]; c != nil && !own && c.Name == caster {
		if cs := w.findSessionByEntityIDLocked(casterID); cs != nil {
			w.sendChatToSession(cs, fmt.Sprintf("Your %s took %d off %s's experience debt.", spell, n, t.Name))
		}
	}
	log.Printf("Rez: %s's %q (%d%%) takes %d off %s's debt, of the %d its last death added (%d owed now; dead %v)",
		caster, spell, pct, n, t.Name, added, t.Debt, t.IsDead())
}

// rezSeesLocked reports a rez's caster seeing its target where it stands or
// lies, as the rez lands (the file's doc): the same world and instance, and
// sight.go's line of sight between them (playerSeesLocked: a man's head and
// waist at both ends, either clear). Must be called with the lock held.
func (w *World) rezSeesLocked(caster, t *Player) bool {
	return SamePlace(caster, t) && w.playerSeesLocked(caster, t)
}

// SavedRez is a player's chance of a rez as table charrez keeps it, what is
// left of its time now (a zero row: none); ok is false when id is no player
// in the world.
func (w *World) SavedRez(id EntityID, now time.Time) (database.RezRow, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.Players[id]
	if p == nil {
		return database.RezRow{}, false
	}
	if !p.Rez.live(now) {
		return database.RezRow{}, true
	}
	c := p.Rez
	return database.RezRow{Debt: c.Debt, LeftMS: c.Until.Sub(now).Milliseconds(), Placed: c.Placed, World: c.World,
		X: c.X, Y: c.Y, Z: c.Z, Instance: c.Instance}, true
}

// RestoreRez puts a kept chance of a rez back on the session's player at its
// login, its time running again from now. It reports whether one counts.
func (w *World) RestoreRez(sess *session.Session, row database.RezRow, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	p.Rez = RezChance{}
	if (row.Debt > 0 || row.Placed) && row.LeftMS > 0 {
		p.Rez = RezChance{Debt: row.Debt, Until: now.Add(time.Duration(row.LeftMS) * time.Millisecond),
			Placed: row.Placed, World: row.World, X: row.X, Y: row.Y, Z: row.Z, Instance: row.Instance}
	}
	return p.Rez.live(now)
}

// RezOf is what a rez may still give back a share of (the debt the player's
// latest death added) and for how much longer; 0 for none (a GM's #debt).
func (w *World) RezOf(id EntityID, now time.Time) (debt int, left time.Duration, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.Players[id]
	if p == nil {
		return 0, 0, false
	}
	if !p.Rez.live(now) {
		return 0, 0, true
	}
	return p.Rez.Debt, p.Rez.Until.Sub(now), true
}

// offerRezLocked offers a rez's target its share and its kind (the file's
// doc; petition 1051: "Even if the character has no debt to clear, they
// should still get the popup to get back to where they last died IF eligible
// to rez"): the kind judged now by its caster's sight, a line to the target
// saying it in full and CLIENT's resurrect prompt naming it (OnRezOffer's
// hook), a line to the caster, its answer waited for RezOfferFor. Nothing is
// taken and the chance is kept. Must be called with the lock held.
func (w *World) offerRezLocked(caster, t *Player, spell string, pct int, now time.Time) {
	o := RezReturn{Until: now.Add(RezOfferFor), Caster: caster.Name, CasterID: caster.ServerID, Spell: spell, Pct: pct, At: now}
	switch c := t.Rez; {
	case w.rezSeesLocked(caster, t):
		o.Kind, o.World, o.X, o.Y, o.Z, o.Instance = RezHere, caster.World, caster.X, caster.Y, caster.Z, caster.Instance
	case c.returns(now):
		o.Kind, o.World, o.X, o.Y, o.Z, o.Instance = RezBack, c.World, c.X, c.Y, c.Z, c.Instance
	default:
		o.Kind, o.World, o.X, o.Y, o.Z, o.Instance = RezStay, t.World, t.X, t.Y, t.Z, t.Instance
	}
	t.RezReturn = o
	n := rezAmount(t, pct, now)
	if ts := w.findSessionByEntityIDLocked(t.ServerID); ts != nil {
		line := fmt.Sprintf(rezOfferNoDebt, caster.Name, rezKindWhere[o.Kind])
		if n > 0 {
			line = fmt.Sprintf(rezOfferLine, caster.Name, rezKindWhere[o.Kind], n)
		}
		w.sendChatToSession(ts, line)
		if w.rezOffer != nil {
			w.rezOffer(ts, RezPrompt(caster.Name, o.Kind))
		}
	}
	if cs := w.findSessionByEntityIDLocked(caster.ServerID); cs != nil {
		w.sendChatToSession(cs, fmt.Sprintf(rezOfferedLine, spell, t.Name, rezKindCaster[o.Kind]))
	}
	log.Printf("Rez: %s's %q offers %s %d of its debt, %s: (%.1f, %.1f, %.1f) world %d",
		caster.Name, spell, t.Name, n, rezKindCaster[o.Kind], o.X, o.Y, o.Z, o.World)
}

// reofferRezReturnLocked shows t its rez's offer again, still waiting, by its
// kind and its caster's name: CLIENT's prompt once more, its time left as it
// was (an offer waits RezOfferFor from the rez that made it, never longer).
// Must be called with the lock held.
func (w *World) reofferRezReturnLocked(t *Player, now time.Time) {
	r := &t.RezReturn
	if w.rezOffer != nil {
		if ts := w.findSessionByEntityIDLocked(t.ServerID); ts != nil {
			w.rezOffer(ts, RezPrompt(r.Caster, r.Kind))
		}
	}
	log.Printf("Rez: %s's offer (kind %d, (%.1f, %.1f, %.1f) world %d) shown to %s again (%s left)",
		r.Caster, r.Kind, r.X, r.Y, r.Z, r.World, t.Name, r.Until.Sub(now).Round(time.Second))
}

// offerRezChoiceLocked asks a self rez's caster where its share takes it (the
// file's doc): its question waits RezOfferFor, as an offer does, its place the
// death's. Nothing is taken and the chance is kept. Must be called with the
// lock held.
func (w *World) offerRezChoiceLocked(sess *session.Session, p *Player, spell string, pct int, now time.Time) {
	w.rezBox = (w.rezBox + 1) & 0x00FFFFFF
	if w.rezBox == 0 {
		w.rezBox = 1
	}
	c := p.Rez
	p.RezReturn = RezReturn{Kind: RezBack, World: c.World, X: c.X, Y: c.Y, Z: c.Z, Instance: c.Instance, Until: now.Add(RezOfferFor),
		Caster: p.Name, CasterID: p.ServerID, Spell: spell, Pct: pct, At: now, Choice: true, Box: rezChoiceBoxMark | w.rezBox}
	w.askRezChoiceLocked(sess, p, now)
	log.Printf("Rez: %s's own %q asks it: back to (%.1f, %.1f, %.1f) world %d, or stay; %d of its debt", p.Name, spell,
		c.X, c.Y, c.Z, c.World, rezAmount(p, pct, now))
}

// askRezChoiceLocked sends p its self rez's question (duelwire.go's 0x0034,
// as handlers' buildQuestPopupMulti writes it): its share in the question,
// back first, stay second. Must be called with the lock held.
func (w *World) askRezChoiceLocked(sess *session.Session, p *Player, now time.Time) {
	r := &p.RezReturn
	r.Asked = now
	q := fmt.Sprintf(rezChoiceAskNone, r.Spell)
	if n := rezAmount(p, r.Pct, r.At); n > 0 {
		q = fmt.Sprintf(rezChoiceAsk, r.Spell, n)
	}
	w.sendDuelBoxLocked(sess, r.Box, q, []string{rezChoiceBack, rezChoiceStay})
}

// ReshowRezChoice sends the session's player its self rez's question box
// again, while it still waits (handlers: one CLIENT closed as it came, a menu
// up).
func (w *World) ReshowRezChoice(sess *session.Session, box uint32, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.Fallen || !p.RezReturn.Choice || p.RezReturn.Box != box || !p.RezReturn.waiting(now) {
		return
	}
	w.askRezChoiceLocked(sess, p, now)
}

// TakeRezChoice is the session's player's answer (0x0035) to its self rez's
// question box (the file's doc): option 0, back to where it died, its share
// given and the place returned for handlers to travel it; 1, stay, its share
// given; 255 its box closed, the chance kept (RezChoiceDeclined), or no answer
// when CLIENT closed it as it came (RezChoiceMenuUp: the player told once, to
// be asked again). A question no longer waiting does nothing, and its player
// is told so. A refused raid return keeps the chance for a new attempt.
func (w *World) TakeRezChoice(sess *session.Session, box uint32, option byte, now time.Time) (world uint8, x, y, z float32, did RezChoice) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.Fallen {
		return 0, 0, 0, 0, RezChoiceNone
	}
	r := p.RezReturn
	if !r.Choice || r.Box != box || !r.waiting(now) {
		if option != 255 {
			w.sendChatToSession(sess, rezOfferPassed)
		}
		return 0, 0, 0, 0, RezChoiceNone
	}
	switch option {
	case 0, 1:
	case 255:
		if now.Sub(r.Asked) < rezChoiceDeclinedWithin {
			if !r.Told {
				p.RezReturn.Told = true
				w.sendChatToSession(sess, fmt.Sprintf(rezChoiceMenuUp, r.Spell))
			}
			return 0, 0, 0, 0, RezChoiceMenuUp
		}
		p.RezReturn = RezReturn{}
		w.rezDeclinedLocked(sess, p, r, now)
		return 0, 0, 0, 0, RezChoiceDeclined
	default:
		return 0, 0, 0, 0, RezChoiceNone
	}
	p.RezReturn = RezReturn{}
	back := option == 0
	if back && !w.reserveRaidReturnLocked(sess, p, r.World, r.Instance) {
		return 0, 0, 0, 0, RezChoiceNone
	}
	w.rezGiveLocked(p, p.Name, p.ServerID, r.Spell, r.Pct, r.At, now)
	if !back {
		log.Printf("Rez: %s answers its own %q: stays", p.Name, r.Spell)
		return 0, 0, 0, 0, RezChoseStay
	}
	log.Printf("Rez: %s answers its own %q: back to (%.1f, %.1f, %.1f) world %d", p.Name, r.Spell, r.X, r.Y, r.Z, r.World)
	return r.World, r.X, r.Y, r.Z, RezChoseBack
}

// RezOfferDumped shows the session's player its rez's offer again after a
// MemoryDump, while the offer still waits (Live petition 5665, a player:
// "when sent rez before left where i died was sent rez and when got back to
// spiritmaster was unable to get rez"). A rez landing in the 15 s before the
// respawn puts CLIENT's prompt up (0x00D3, Msg00D3: VIWndGame::Prompt, mode
// 14), and the respawn's dump took it down unanswered: Msg000D's
// m_wndGame->SetMode(1) hides every window, m_mbox among them, and sends no
// 0x00D4 (decomp viclient.cpp, Msg000D; vanilla's world entry the same,
// set_mode_0 and windows_closed_by_dump). The offer stayed here, waiting for
// an answer the player had no box to give, and the rez had spent the chance,
// so a second rez was refused. Called with the dump queued: CLIENT reads its
// reliable messages in order and Msg000D loads another world before it
// returns (EnterWorld's LoadWorld and StreamFillCache), so this 0x00D3 is read
// with the new world in and puts the box up over it; vanilla closes its
// windows on the dump's event and keeps the next one's box through its
// loading screen. The offer's time is left as it was. A Yes's own dump finds
// no offer (TakeRezReturn spent it), and a fallen Hardcore character has none.
func (w *World) RezOfferDumped(sess *session.Session, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.Fallen || !p.RezReturn.waiting(now) {
		return
	}
	if p.RezReturn.Choice { // a self rez's question box, which the dump closed too
		w.askRezChoiceLocked(sess, p, now)
		return
	}
	w.reofferRezReturnLocked(p, now)
}

// DeathPlaceLive reports whether the session's player, alive, may still go back
// to where it last died: a rez's chance with its place left.
func (w *World) DeathPlaceLive(sess *session.Session, now time.Time) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	return p != nil && !p.IsDead() && !p.respawnPending() && p.Rez.returns(now)
}

// TakeDeathPlace is the way back a town's board or sign gives (petition 1218,
// a GM: "a 0% XP resurrect that sends them back to the point they
// died at", "so if you die and ... no clerics on you can still get back"; the
// words handlers/boardinvis.go's): where the player died, one trip, the place
// spent as a rez's offer spends it. The trip gives the same HP and power as
// a rez spell but leaves debt intact for a later spell. ok is false with no
// place, the player dead, or its wait since the last not over (boardreturn.go).
func (w *World) TakeDeathPlace(sess *session.Session, now time.Time) (world uint8, x, y, z float32, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() || p.respawnPending() || p.Fallen || !p.Rez.returns(now) || w.boardReturnWaitLocked(p, now) > 0 {
		return 0, 0, 0, 0, false
	}
	c := p.Rez
	if !w.reserveRaidReturnLocked(sess, p, c.World, c.Instance) {
		return 0, 0, 0, 0, false
	}
	p.Rez.Placed = false
	p.RezReturn = RezReturn{}
	w.applyRezEffectsLocked(p, now)
	w.boardReturnTakenLocked(p, now)
	log.Printf("Rez: %s takes a board's way back to (%.1f, %.1f, %.1f) world %d (debt %d, no share given)", p.Name, c.X, c.Y, c.Z, c.World, p.Debt)
	return c.World, c.X, c.Y, c.Z, true
}

// TakeRezReturn is the session's player's answer to a rez's offer, the offer
// taken either way (the file's doc). A No, or a Yes past its time, leaves the
// chance as it was, and the player is told. A Yes in its time gives the rez's
// share off the debt and spends the chance (rezGiveLocked), and returns where
// the offer leads, the player brought back to life there first when it lies
// dead. ok is false with no offer, a No, or nowhere to go: a Yes to stay
// where it stands, or a raid's seat refused (the chance kept for a retry).
func (w *World) TakeRezReturn(sess *session.Session, yes bool, now time.Time) (world uint8, x, y, z float32, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return 0, 0, 0, 0, false
	}
	r := p.RezReturn
	if r.Choice { // a self rez's question is its box's to answer (TakeRezChoice)
		return 0, 0, 0, 0, false
	}
	p.RezReturn = RezReturn{}
	if p.Fallen || r.Until.IsZero() { // a fallen Hardcore character (hardcore.go), or no offer
		return 0, 0, 0, 0, false
	}
	if !now.Before(r.Until) {
		if yes {
			w.sendChatToSession(sess, rezOfferPassed)
		}
		return 0, 0, 0, 0, false
	}
	if !yes {
		w.rezDeclinedLocked(sess, p, r, now)
		return 0, 0, 0, 0, false
	}
	at := r.At
	if at.IsZero() {
		at = now
	}
	world, x, y, z = w.rezPlaceLocked(p, r)
	move := r.Kind != RezStay || p.respawnPending() // one dead with nowhere to go rises where it lies
	if move && !w.reserveRaidReturnLocked(sess, p, world, r.Instance) {
		return 0, 0, 0, 0, false
	}
	if p.respawnPending() {
		w.endDeathLocked(p)
	}
	w.rezGiveLocked(p, r.Caster, r.CasterID, r.Spell, r.Pct, at, now)
	if !move {
		log.Printf("Rez: %s takes %s's offer where it stands", p.Name, r.Caster)
		return 0, 0, 0, 0, false
	}
	log.Printf("Rez: %s takes %s's offer, %s: (%.1f, %.1f, %.1f) world %d", p.Name, r.Caster, rezKindCaster[r.Kind], x, y, z, world)
	return world, x, y, z, true
}

// rezPlaceLocked is where p's Yes to offer r leads: where it died (RezBack);
// over its caster (RezHere), where the caster stands now while it is in the
// world and instance it cast in, else where it stood as it cast, rezAbove over
// its feet unless something lower is over it (Roofs); where p is (RezStay).
// Must be called with the lock held.
func (w *World) rezPlaceLocked(p *Player, r RezReturn) (world uint8, x, y, z float32) {
	switch r.Kind {
	case RezStay:
		return p.World, p.X, p.Y, p.Z
	case RezHere:
		world, x, y, z = r.World, r.X, r.Y, r.Z
		if c := w.Players[r.CasterID]; c != nil && c.Name == r.Caster && c.World == r.World && c.Instance == r.Instance {
			x, y, z = c.X, c.Y, c.Z
		}
		// over the caster's feet (from 1, as a vampire's shade looks) to the
		// top of the body set down over it
		if roofs, ok := w.ground.(Roofs); ok && roofs.Roof(world, x, y+1, y+rezAbove+2, z) {
			return world, x, y, z
		}
		return world, x, y + rezAbove, z
	}
	return r.World, r.X, r.Y, r.Z
}

// rezDeclinedLocked is a No to offer r, or a self rez's box closed: the chance
// kept, p told so, another caster told. Must be called with the lock held.
func (w *World) rezDeclinedLocked(sess *session.Session, p *Player, r RezReturn, now time.Time) {
	short, long, name := rezDeclinedShort, rezDeclinedLine, r.Caster
	if r.Choice {
		short, long, name = rezChoiceShut, rezChoiceClosed, r.Spell
	}
	line := fmt.Sprintf(short, name)
	if p.Rez.live(now) {
		left := int((p.Rez.Until.Sub(now) + time.Minute - 1) / time.Minute)
		line = fmt.Sprintf(long, name, left)
	}
	w.sendChatToSession(sess, line)
	if c := w.Players[r.CasterID]; c != nil && c.Name == r.Caster && c != p {
		if cs := w.findSessionByEntityIDLocked(c.ServerID); cs != nil {
			w.sendChatToSession(cs, fmt.Sprintf(rezDeclinedTold, p.Name))
		}
	}
	log.Printf("Rez: %s declines %s's offer; its chance kept (%d, live %v)", p.Name, r.Caster, p.Rez.Debt, p.Rez.live(now))
}
