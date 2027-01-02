package entity

import (
	"log"
	"math/bits"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// illusion.go — illusions: a spell that shows its bearer in another body.
//
// A GM's F3 20261025-173245: "Illusion: <race>" turns the caster into that
// race's player body, whatever is targeted, its own features carried over
// (hair style 3 in pink stays hair style 3 in pink on the troll);
// "Glamour: <race>" does the same and adds its line's stats, cast on the
// caster or a member of its group; "Illusion: Clay Golem" and the like take
// that creature's body. They end at their duration, or with Remove Illusion
// (True Form for a druid), and are kept over a logout as every effect is
// (buffsave.go).
//
// What a body is on the wire: the entity channel's model id (bytes 28-31)
// and scale (36-39), nothing else. CLIENT dresses a player body from the
// body's own race and sex (VICSpriteCust: the face from $Race[race][face]
// [sex] of the CSprite), with the hair and face numbers the channel carries
// for the bearer, so a race's body needs only its model: the bearer's sex
// picks which of the race's two (charactermodel). A creature's body is the
// most common one this server's NPCs of that name wear, at their size. The
// lines' "Faction Change" is not done: nothing here makes a creature's
// regard depend on the body it sees.
//
// The workbook gives an illusion by its sprite (spelljson.go, read the other
// way round: spriteBody); a race's body by sprite is still the bearer's own
// sex's of that race. An item's use may give one too (potion.go): a drink
// shows its drinker in its body as a spell's illusion does, and a thrown
// potion's goes on the creature it hits for its time (NPC.Body).

// FormKind is whom an illusion spell lands on.
type FormKind int

const (
	FormNone  FormKind = iota
	FormSelf           // "Illusion: X", "X Form": the caster, whatever is targeted (an "Illusion: X" of target scope: illusionTargetsLocked)
	FormGroup          // "Glamour: X": the caster or a member of its group; the whole group of a group spell (scope 2, castTargetsLocked)
	FormEnd            // "Remove Illusion", "True Form": the caster's own body back
)

// illusionDuration is how long an illusion lasts when its line gives no
// time (Illusion: Rat, Mouse Form, which have none): the lists' usual for
// illusions, ten minutes. Ours, not measured.
const illusionDuration = 10 * time.Minute

// wereFormLasts is a were form's time (the owner, 2026-11-20: "were forms seem to
// wear off a lot sooner than I remember them", then "until dropped"): no end the
// player meets, so it goes as any form does (death, True Form, a click off, a cure);
// the buff window shows it with no time (buffwindow.go, past noEndShown).
const wereFormLasts = 10 * 365 * 24 * time.Hour

// illusionTime is how long an illusion by this name lasts when its line gives no
// time: a were form's until dropped (wereFormLasts), any other's illusionDuration.
func illusionTime(name string) time.Duration {
	if IsWereForm(name) {
		return wereFormLasts
	}
	return illusionDuration
}

// castNotInGroup refuses a glamour or an illusion at someone outside the
// caster's group, in red as the other refusals. The words are ours: no
// recording has one.
const castNotInGroup = "Target is not in your group."

// illusionRaces are the player races an illusion's name may give, on the
// network enum (Human 0 ... Ogre 9), "delf" as the lists spell Dark Elf.
var illusionRaces = map[string]int{
	"human": 0, "elf": 1, "dark elf": 2, "delf": 2, "gnome": 3, "dwarf": 4,
	"troll": 5, "barbarian": 6, "halfling": 7, "erudite": 8, "ogre": 9,
}

// readIllusion reads an illusion out of a spell's name: "Illusion: Troll",
// "Glamour: Elf", "Mouse Form" (when its description assumes the form:
// "Assume the form of a mouse.", "CM: Illusion"; "grants the power of the
// beast without changing your form" does not), and the ends, "Remove
// Illusion" and "True Form". The lines' "Troll form" and "Form" clauses say
// the same and are no longer counted unread.
func (d *SpellDef) readIllusion(name, desc string) {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.TrimSpace(strings.TrimSuffix(n, "+"))
	ds := strings.ToLower(desc)
	switch {
	case strings.HasPrefix(n, "illusion:"):
		d.Form, d.FormKind = strings.TrimSpace(strings.TrimPrefix(n, "illusion:")), FormSelf
		d.IllusionNamed = true
	case strings.HasPrefix(n, "glamour:"):
		d.Form, d.FormKind = strings.TrimSpace(strings.TrimPrefix(n, "glamour:")), FormGroup
	case n == "remove illusion" || n == "true form":
		d.FormKind = FormEnd
	case strings.HasSuffix(n, " form") && !strings.Contains(ds, "without changing") &&
		(strings.Contains(ds, "assume the form") || strings.Contains(ds, "illusion")):
		d.Form, d.FormKind = strings.TrimSpace(strings.TrimSuffix(n, " form")), FormSelf
	default:
		return
	}
	d.Target = TargetSelf
	d.Harmful = false
	unread := d.Unread[:0]
	for _, u := range d.Unread {
		if u != "form" && !strings.HasSuffix(u, " form") && !strings.Contains(u, "natural form") {
			unread = append(unread, u)
		}
	}
	d.Unread = unread
	if d.FormKind == FormEnd {
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectEndIllusion})
		d.Duration = 0
		return
	}
	if d.Form == "" {
		d.FormKind = FormNone
		return
	}
	d.Effects = append(d.Effects, SpellEffect{Kind: EffectIllusion})
	if d.Duration <= 0 {
		d.Duration = illusionTime(name)
	}
}

// raceSex keys a players' race body: the race on the network enum, the sex
// (0 male, 1 female), as charactermodel does.
type raceSex struct{ race, sex int }

// SetRaceModels names each player race's two bodies (charactermodel's race,
// sex and model), the bodies a race's illusion shows.
func (w *World) SetRaceModels(models map[[2]int]uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.raceModels = make(map[raceSex]uint32, len(models))
	for k, m := range models {
		w.raceModels[raceSex{k[0], k[1]}] = m
	}
}

// illusionBodyLocked is the body an illusion of form shows a bearer of sex in:
// a race's for that sex, at that race's players' size (racesize.go), or a
// creature's at its size. ok is false when this server has none.
func (w *World) illusionBodyLocked(form string, sex int) (model uint32, size float32, ok bool) {
	if race, isRace := illusionRaces[form]; isRace {
		m := w.raceModels[raceSex{race, sex}]
		return m, w.raceSizeLocked(race), m != 0
	}
	words := strings.Fields(form)
	last := ""
	if len(words) > 1 {
		last = words[len(words)-1]
	}
	// the creature of the form's name, else of its last word ("feral rat":
	// a rat), the most common body among this server's own NPCs of it
	if t := w.petTemplateLocked(form, last, -1); t != nil && t.ModelID != 0 {
		return uint32(t.ModelID), t.Size, true
	}
	return 0, 0, false
}

// Body is the model and scale the player is shown with: the newest
// illusion's (its body, at the creature's size or the player's own), else
// its own, as bigger or smaller as its effects make it (EffectSize: Mr.
// Moogie's Duelist's Favor, half again as big). A were form on a player who
// keeps its own body (wereownbody.go) shows none.
func (p *Player) Body() (model uint32, size float32) {
	if p.deadModel != 0 && p.respawnPending() { // the body it fell in, until it rises (respawn.go)
		return p.deadModel, p.deadSize
	}
	model, size = p.ownBody()
	return model, size * p.grown()
}

// GrowMost and GrowLeast bound what effects make a body's scale (Player.grown).
const (
	GrowMost  float32 = 4
	GrowLeast float32 = 0.1
)

// grown is what the player's effects make its body's scale: each EffectSize's
// share in turn (+50: half again), between GrowLeast and GrowMost; 1 with none.
func (p *Player) grown() float32 {
	g := float32(1)
	for _, e := range p.Effects {
		if e.Rules.Grow != 0 {
			g *= 1 + float32(e.Rules.Grow)/100
		}
	}
	return min(max(g, GrowLeast), GrowMost)
}

// shownIllusion is the illusion whose body the player shows, nil for none: a
// revealed were's power first (werepower.go), then the newest.
func (p *Player) shownIllusion() *ActiveEffect {
	var shown *ActiveEffect
	for i := len(p.Effects) - 1; i >= 0; i-- {
		e := p.Effects[i]
		if !p.shownForm(e) {
			continue
		}
		if IsWerePower(e.Name) {
			return e
		}
		if shown == nil {
			shown = e
		}
	}
	return shown
}

// ownBody is Body before what effects make its scale.
func (p *Player) ownBody() (model uint32, size float32) {
	if p.GMForm != 0 { // a GM's Change Sprite (gmchannel.go)
		if p.GMFormSize > 0 {
			return p.GMForm, p.GMFormSize
		}
		return p.GMForm, p.Size
	}
	if e := p.shownIllusion(); e != nil {
		if e.FormSize > 0 {
			return e.Form, e.FormSize
		}
		return e.Form, p.Size
	}
	if p.ArmorBody != 0 { // its race's body for its armour (armorbody.go)
		return p.ArmorBody, p.Size
	}
	// its own body, at its race's size; a body it chose of its race's options
	// at that body's size against the race's own (raceoptions.go)
	return uint32(p.ModelID), p.Size * OptionBodySize(p.Race, uint32(p.ModelID))
}

// endIllusionsLocked takes every illusion off a player but keep's (a spell
// id, 0 none), reporting whether one went.
func (w *World) endIllusionsLocked(t *Player, keep int) bool {
	return w.endIllusionsKeepingLocked(t, keep, false)
}

// endFormsLocked is Remove Illusion and True Form: every illusion off, but a
// buff that carries more than its body (Leopard's Elegance: DEX, WIS and CHA
// with a leopard's look) loses only the body and keeps the rest to its time,
// so the look is the bearer's choice (petition 2106, 2026-11-14).
// A were form and a Wisp's Raiment still go whole, and so does a form that
// holds its bearer in place (the druid's Spirit Form: STA, armour and power
// with a tree's body, rooted): its gifts are the price of the hold, and kept
// without the body they were kept without the hold too, which the next
// illusion, finding no body on it, never took off (Heirloom petition 5013:
// "Spirit Form keeps my character rooted even after using Remove Illusion or
// changing to another form").
func (w *World) endFormsLocked(t *Player) bool {
	return w.endIllusionsKeepingLocked(t, 0, true)
}

// carriesMore is whether an illusion's effect does more than show a body.
func (e *ActiveEffect) carriesMore() bool {
	return e.Mods.gives() || e.HPTick > 0 || e.PowerTick > 0 || e.Speed || e.Invis || e.Proc != 0 ||
		e.Shield != nil || e.Rules.SpeedPct > 0
}

func (w *World) endIllusionsKeepingLocked(t *Player, keep int, keepBuffs bool) bool {
	gone := false
	for _, e := range append([]*ActiveEffect(nil), t.Effects...) {
		if keepBuffs && e.Form != 0 && !e.Rules.Raiment && !IsWereForm(e.Name) && !e.Root && e.carriesMore() {
			e.Form, e.FormSize = 0, 0
			t.StatsDirty = true
			log.Printf("Cast: %q on %s: its body is gone, its buff kept", e.Name, t.Name)
			gone = true
			continue
		}
		if (e.Form != 0 || e.Rules.Raiment) && e.SpellID != keep { // a Wisp's Raiment a form too (wispform.go)
			w.removeEffectLocked(t, e.SpellID)
			log.Printf("Cast: %q ends on %s: the illusion is gone", e.Name, t.Name)
			gone = true
		}
	}
	return gone
}

// raceBodyLocked is, when model is one of the players' race bodies
// (charactermodel), that race's body for a bearer of sex: the workbook's
// sprites give the male body of each race (every Glamour and race Illusion,
// the Creative Mix Potion's ogre), and an illusion of a race is its bearer's
// own sex's body, as one by the race's name is.
func (w *World) raceBodyLocked(model uint32, sex int) (body uint32, race int, ok bool) {
	for k, m := range w.raceModels {
		if m == model {
			if b := w.raceModels[raceSex{k.race, sex}]; b != 0 {
				return b, k.race, true
			}
			return model, k.race, true
		}
	}
	return model, 0, false
}

// femaleFormBodies is, by an illusion's body, the body a female bearer of it
// takes instead, at that body's race's size: a form whose creature has a
// body of one sex alone. Vampire Form's fledgling vampire is a man's body
// (the owner, petition 5107: a female vampire wears the body Vampire
// Tserrina wears, the human woman's). A body not here is everyone's.
var femaleFormBodies = map[uint32]uint32{
	bodyFledglingVampire: bodyHumanFemale,
	// the lionwere line's one body (every lion and lioness were of the disc
	// wears it, Lionesswere too): a female were wears the four-legged
	// lioness Feral and Sabretooth Lioness Form show (Heirloom petition
	// 3462; the owner, 2026-11-28: "yes to the lioness body for female lion
	// forms")
	bodyLionwere: bodyLionessForm,
}

// femaleFormOwnSize is the female bodies of femaleFormBodies worn at the
// form's own size (a creature's body, as Feral Lioness Form shows it at its
// bearer's), not at a race's: the lioness.
var femaleFormOwnSize = map[uint32]bool{bodyLionessForm: true}

// bodyLionwere is the lionwere line's body (the werelions' and lionweres'
// npcs.modelid; the workbook's sprite 0xD5BC72DA read the other way round);
// bodyLionessForm the lioness Feral Lioness Form (901811) shows (its sprite
// 0x03BF1406 read the other way round).
const (
	bodyLionwere    = 0xDA72BCD5
	bodyLionessForm = 0x0614BF03
)

// SetVampireFemaleBody is world.vampire_female_body: the body a female
// vampire wears in Vampire Form. 0 keeps femaleFormBodies' (the human woman's).
func (w *World) SetVampireFemaleBody(model uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.vampireFemaleBody = model
}

// bodyFledglingVampire is the fledgling vampires' body (CHAR.ESF's DictID;
// the workbook's sprite 0x83801BCE read the other way round), Vampire Form's
// (vampire.go).
const bodyFledglingVampire = 0xCE1B8083

// femaleFormBodyLocked is, for a female bearer (sex 1) of an illusion of
// model, the body femaleFormBodies gives it and that body's race; ok is false
// for a male bearer and for a body every bearer wears.
func (w *World) femaleFormBodyLocked(model uint32, sex int) (body uint32, race int, ok bool) {
	if sex != 1 {
		return model, 0, false
	}
	b, has := femaleFormBodies[model]
	if !has {
		return model, 0, false
	}
	if model == bodyFledglingVampire && w.vampireFemaleBody != 0 {
		b = w.vampireFemaleBody // world.vampire_female_body
	}
	if _, race, isRace := w.raceBodyLocked(b, sex); isRace {
		return b, race, true
	}
	return b, 0, true // a human's when charactermodel names none (racesize: the human's is PlayerSize's)
}

// landIllusionLocked gives an illusion's lasting effect its body and takes
// any other illusion off its bearer first (a new illusion replaces the
// old). An illusion of a body this server lacks lands as its stats alone.
func (w *World) landIllusionLocked(cs *castState, t *Player, ae *ActiveEffect) {
	d := &cs.spell.Def
	w.makeRoomForIllusionLocked(t, &cs.spell) // werepower.go: a were's power and a look alone stand together
	model, size, ok := w.illusionBodyLocked(d.Form, t.Sex)
	if d.FormModel != 0 {
		// the workbook's sprite (spelljson.go) or an item's body (potion.go):
		// its body, at the bearer's size unless its name's body says
		// another; a race's body the bearer's sex's of that race, at the
		// race's size
		model, ok = discOrderLocked(cs.spell.Name, d.FormModel), true
		if b, race, isRace := w.raceBodyLocked(model, t.Sex); isRace {
			model, size = b, w.raceSizeLocked(race)
		}
	}
	if !ok {
		log.Printf("Cast: %q on %s: no body of %q on this server: no illusion", cs.spell.Name, t.Name, d.Form)
		return
	}
	if !onDisc(model) {
		log.Printf("Cast: %q on %s: the disc has no body %#x: no illusion", cs.spell.Name, t.Name, model)
		return
	}
	if d.FormSize > 0 { // its line's own size for the body ("Body Size 4.05": spelltext.go)
		size = d.FormSize
	}
	if b, race, female := w.femaleFormBodyLocked(model, t.Sex); female && onDisc(b) {
		// a woman's body for a form of a man's (Vampire Form), at its race's
		// size; a creature's (the lioness) at the form's own
		model = b
		if !femaleFormOwnSize[b] {
			size = w.raceSizeLocked(race)
		}
	}
	ae.Form, ae.FormSize = model, size
	log.Printf("Cast: %q shows %s as %q (model %#x, size %.2f)", cs.spell.Name, t.Name, d.Form, model, size)
}

// onDisc is whether the disc has a body of model, as far as the server knows
// the disc's bodies (reach.go's table, cmd/modelbake's <worlds>/models.txt):
// a body it lacks is shown on no one (a GM's mistyped body, a sprite read the
// wrong way round), and without the table every body is taken as given.
func onDisc(model uint32) bool {
	m := modelRadii.Load()
	if m == nil || len(*m) == 0 {
		return true
	}
	_, ok := (*m)[model]
	return ok
}

// discOrderLocked is an illusion's body as the disc's DictID: model when the
// disc has it, else model read the other way round when the disc has that.
// The two orders are one trap: a workbook sprite (spelleffect.effects) is
// written byte-reversed against npcs.modelid and is turned round as it is read
// (spelljson.go spriteBody), while itemeffect.body, a proc's body and every
// panel look column are the disc's order. A sprite typed in the disc's order
// (petition 2301: Form of the Predator's 0xF23F517F, a GM's edit, showed no
// wolf) or a body typed as a sprite (the owner, 2026-11-22: "some models got
// swaped by endianess for illusions") came out reversed, a body no CSprite
// has, and the illusion showed nothing. No disc body is another's reversal
// (worlds/models.txt, 569 of them), so either order names one body; the turn
// is logged so the row can be put right. Without the disc's table the model
// is taken as given (onDisc).
func discOrderLocked(spell string, model uint32) uint32 {
	if onDisc(model) {
		return model
	}
	if r := bits.ReverseBytes32(model); onDisc(r) {
		log.Printf("Cast: %q: body %#08x is not on the disc but %#08x, its bytes the other way round, is: shown as that (its row has the other byte order)", spell, model, r)
		return r
	}
	return model
}

// Body is the model and scale a creature is shown with: the newest illusion
// on it (a thrown potion's, potion.go), at its body's size or the creature's
// own, else its own; a corpse its own. Only the look changes: its reach, its
// aggro and its voice still go by its own body (ModelID).
func (n *NPC) Body() (model uint32, size float32) {
	if !n.Dead {
		for i := len(n.Effects) - 1; i >= 0; i-- {
			if e := n.Effects[i]; e.Form != 0 {
				if e.FormSize > 0 {
					return e.Form, e.FormSize
				}
				return e.Form, n.Size
			}
		}
	}
	return uint32(n.ModelID), n.Size
}

// hasIllusion is whether the spell shows what it lands on in another body.
func (d *SpellDef) hasIllusion() bool {
	for _, e := range d.Effects {
		if e.Kind == EffectIllusion {
			return true
		}
	}
	return false
}

// landNPCIllusionLocked gives an illusion that lands on a creature (a thrown
// potion's body: the Transmutive Potion's albino rat, 2026-11-01) its
// lasting effect's body: by its name as a player's is, a race's of the sex
// of the creature's own body (charactermodel; a creature's male), or the
// body itself (FormModel) at the size this server's NPCs wearing it have,
// else the creature's own. Seen by everyone who sees the creature (its
// channel's model and scale, statesync.go); it goes with the effect, at its
// end, at the creature's death (a corpse is its own body) and respawn, and
// when a GM's edit makes it again (UpsertNPC, ReloadNPCs; a copy of it, a
// quest's spawn, is made with no effect: devspawn.go).
func (w *World) landNPCIllusionLocked(cs *castState, npc *NPC, ae *ActiveEffect) {
	d := &cs.spell.Def
	sex := w.modelSex[uint32(npc.ModelID)]
	model, size, ok := w.illusionBodyLocked(d.Form, sex)
	if d.FormModel != 0 {
		model, ok, size = discOrderLocked(cs.spell.Name, d.FormModel), true, 0
		if b, _, isRace := w.raceBodyLocked(model, sex); isRace {
			model = b // at the creature's own size: NPCs keep their rows' sizes (racesize.go)
		} else {
			size = w.bodySizeLocked(model)
		}
	}
	if !ok {
		log.Printf("Cast: %q on %s: no body of %q on this server: no illusion", cs.spell.Name, npc.Name, d.Form)
		return
	}
	if !onDisc(model) {
		log.Printf("Cast: %q on %s: the disc has no body %#x: no illusion", cs.spell.Name, npc.Name, model)
		return
	}
	if d.FormSize > 0 { // its line's own size for the body (spelltext.go)
		size = d.FormSize
	}
	if b, _, female := w.femaleFormBodyLocked(model, sex); female && onDisc(b) {
		model, size = b, 0 // a woman's body for a form of a man's, at the creature's own size (racesize.go)
	}
	ae.Form, ae.FormSize = model, size
	log.Printf("Cast: %q shows %s as model %#x", cs.spell.Name, npc.Name, model)
}

// bodySizeLocked is the size this server's own NPCs wearing model have (the
// most common, the smaller of a tie; not a GM's copy or a pet), 0 when none
// wears it.
func (w *World) bodySizeLocked(model uint32) float32 {
	count := map[float32]int{}
	w.eachRowWearingLocked(model, func(n *NPC) { // npcfind.go
		if n.Temporary || n.Owner != 0 || uint32(n.ModelID) != model || n.Size <= 0 {
			return
		}
		count[n.Size]++
	})
	best, most := float32(0), 0
	for s, k := range count {
		if k > most || (k == most && s < best) {
			best, most = s, k
		}
	}
	return best
}

// groupedWith reports t in p's group, or raid (one group here).
func groupedWith(p, t *Player) bool { return p.GroupID != 0 && t.GroupID == p.GroupID }

// formLeftGroupLocked reports a form for its caster's group (a glamour, or an
// "Illusion: X" of target scope) landing on a player no longer in it, and tells
// its caster so: one who left during the cast gets nothing. Must be called with
// the lock held.
func (w *World) formLeftGroupLocked(cs *castState, caster *Player, casterSess *session.Session, t *Player) bool {
	d := &cs.spell.Def
	if cs.spell.Scope != 1 || d.FormKind != FormGroup && !d.IllusionNamed || t == caster || groupedWith(caster, t) {
		return false
	}
	if casterSess != nil {
		w.sendColoredLocked(casterSess, castNotInGroup, castRefusalRGB)
	}
	log.Printf("Cast: %s's %q lands on %s, out of its group by now: nothing given", caster.Name, cs.spell.Name, t.Name)
	return true
}

// glamourTargetsLocked is whom a glamour lands on: the caster when it names
// no one or itself, a member of the caster's group in its range, else no
// one, with the line refusing it.
func (w *World) glamourTargetsLocked(sess *session.Session, p *Player, spell *CastSpell, targetObjectID uint32) ([]EntityID, string) {
	if targetObjectID == 0 || targetObjectID == 0xFFFFFFFF || targetObjectID == sess.PlayerObjectID() {
		return []EntityID{p.ServerID}, ""
	}
	ent, ok := w.findEntityByObjectIDLocked(sess, targetObjectID)
	if !ok {
		return []EntityID{p.ServerID}, ""
	}
	t, isPlayer := ent.(*Player)
	if !isPlayer || t.IsDead() {
		return nil, castNotInGroup
	}
	if t == p {
		return []EntityID{p.ServerID}, ""
	}
	if !groupedWith(p, t) {
		return nil, castNotInGroup
	}
	if t.World != p.World || outOfRange(p, t.X, t.Y, t.Z, spell.Range) {
		return nil, castOutOfRange
	}
	return []EntityID{t.ServerID}, ""
}

// illusionTargetsLocked is whom an "Illusion: <form>" spell of target scope
// (1, the spell window's "Cast: Target") lands on: the chosen member of the
// caster's group, a living one the caster can reach and see, its body by that
// player's own sex; the caster when nothing, itself, a creature or a dead
// player is targeted, as a helpful spell needs a friend; no one, with the line
// refusing it, at a player outside the group, as a glamour (the owner,
// 2026-11-18, Live petition 5253: "Make them targetable", then on any player;
// the owner, 2026-12-30: "illusions that are targetable can only be cast on
// group members"). A Hardcore character's aid rule still applies at the
// landing (hcrules.go). "X Form" spells and illusions of self scope stay the
// caster's.
func (w *World) illusionTargetsLocked(sess *session.Session, p *Player, spell *CastSpell, targetObjectID uint32) ([]EntityID, string) {
	if targetObjectID == 0 || targetObjectID == 0xFFFFFFFF || targetObjectID == sess.PlayerObjectID() {
		return []EntityID{p.ServerID}, ""
	}
	ent, ok := w.findEntityByObjectIDLocked(sess, targetObjectID)
	if !ok {
		return []EntityID{p.ServerID}, ""
	}
	t, isPlayer := ent.(*Player)
	if !isPlayer || t == p || t.IsDead() {
		return []EntityID{p.ServerID}, ""
	}
	if !groupedWith(p, t) {
		return nil, castNotInGroup
	}
	if t.World != p.World || outOfRange(p, t.X, t.Y, t.Z, spell.Range) {
		return nil, refuseOutOfRange(p, spell, t.Name, t.X, t.Y, t.Z, spell.Range)
	}
	if !w.helpSeenLocked(p, &spell.Def, t.World, t.X, t.Y, t.Z, false) { // sight.go
		return nil, castNotSeen
	}
	return []EntityID{t.ServerID}, ""
}
