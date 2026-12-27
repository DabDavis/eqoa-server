package entity

import (
	"encoding/binary"
	"fmt"
	"sync/atomic"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// pieceaura.go: an aura on a worn piece (the owner, 2026-11-13: Mr. Moogie's
// aura "can be a template to make any model have particle effects ... not just
// a template for whole models, but even pieces of armor like bracers only if
// that piece has aura. or only a breastplate etc. and they can have their own
// aura color each"; claude-notes/auras-20261113.md).
//
// Table itemaura (database/itemaura.go) names an aura for an item record; a
// character wearing the item shows it on that piece. A client that draws this
// server's armour (ArmorChannel's 225 bytes) and asked for the pieces' auras
// too (bit 3 of its answer to the live look's offer, handlers/livelook.go) is
// sent, after the trims, seven pieces' auras (PieceAuraSize each, in
// AuraPieces' order): 295 bytes on every channel it has, a creature's and a
// bare player's all none. It tells the formats apart by the channel's length;
// SetEntityState moves the buffer's length, and the XOR delta runs over the
// shorter of the two (session.StateUpdateData), so a change of format is a
// change like any other. A PS2 and every other client are sent what they were.
// An NPC of an npcs row wears no item records (its armour is the row's sets):
// its aura is its name's (npctint.go, layout 3). A mercenary is dressed in
// item records (handlers/merc.go), and its pieces show theirs as a player's.

// The worn pieces an aura can be on, in the channel's order: the armour slots
// as the dyes number them (database.DyeChest ... DyeHelm), then the robe. The
// same order as the hidden parts' bits (HideChest ... HideRobe).
const (
	AuraChest = iota
	AuraBracer
	AuraGloves
	AuraLegs
	AuraBoots
	AuraHelm
	AuraRobe
	AuraPieces
)

// AuraBody is the eighth aura (database.CharAuraBody): a character's own body
// and underclothes, which every worn piece covers (charaura alone; the
// owner, 2026-11-13: "a wholebody just applies it to body and underclothes,
// armor will cover it up"). AuraCape is the ninth (database.CharAuraCape),
// the worn cape's (capes.go's slot; the owner, 2026-11-14: "also cannot
// apply aura to capes yet"): after the body's, so every index before it
// stays. AuraMainHand and AuraOffHand are the tenth and eleventh
// (database.CharAuraMainHand, CharAuraOffHand): the item held in each hand
// (the off hand's on a shield held there too), charaura alone, of kind
// particles or epic (database.AuraEpic: an epic weapon's own glow, sheen and
// particles on whatever the hand holds; the owner, 2026-11-14: "give zaeires
// equipped weapons the necro's tainted aura from the epic sickle"). AuraSlots
// counts them.
const (
	AuraBody     = AuraPieces
	AuraCape     = AuraPieces + 1
	AuraMainHand = AuraPieces + 2
	AuraOffHand  = AuraPieces + 3
	AuraSlots    = AuraPieces + 4
)

// AuraMainHand2 and AuraOffHand2 are the held items' second auras (the
// owner, 2026-11-16: "also give icing death the sword of virtue aura blue and
// also the freezing so we can have 2 auras now"): the held item's itemaura
// row's second (color2, kind2, source2, nodes2), of a hand's kinds, after the
// hands' first auras on the channel to a client that asked for them
// (session.SecondAura, the live look's answer bit 7). A character's own hand
// aura (charaura 9/10) takes the hand's place whole: no second then. AuraWire
// counts every aura the channel can carry. A character's hand row may carry a
// second aura of its own (charaura's color2 ... nodes2, 2026-11-16: a GM's
// sword "will keep the red aura it has and stack the twinkle"), sent here as
// the item's second would be.
const (
	AuraMainHand2 = AuraSlots
	AuraOffHand2  = AuraSlots + 1
	AuraHelmHat   = AuraSlots + 2
	AuraWire      = AuraSlots + 3
)

// AuraHelmHat is the helm's hat (database.AuraHat: the character's own,
// charaura slot 5, or else the worn helm record's itemaura) when it stacks
// with another aura on the helm (the owner, 2026-11-16: "when i put /aura on
// dusts turban turns it into a cloth cap"): the hat here, the helm's other
// aura (a shell, particles, a trim, a circlet) in AuraHelm, which the client
// draws on the hat. Sent after the hands' seconds to a client that asked for
// it (session.HatAura, the live look's answer bit 8, HatAuraChannel); every
// channel before it carries the hat in the helm's place instead
// (foldHelmHat), so an older client draws the hat, never its fallback helm.
// A hat alone goes here too (the helm's place empty).

// PieceAuraSize is one piece's aura on the channel: r, g, b, a, a u8 kind, a
// u32 source DictID little-endian, a u8 node count; all zero none.
const PieceAuraSize = 10

// AuraStateSize is the channel to a client that draws the pieces' auras: the
// live channel, the trims, then the seven pieces' auras.
const AuraStateSize = ArmorStateSize + AuraPieces*PieceAuraSize

// BodyAuraStateSize is the channel to a client that draws the body's aura
// too (session.BodyAura, the live look's answer bit 4): the seven pieces'
// auras, then the body's. A client that asked for the pieces alone is sent
// AuraStateSize, as before.
const BodyAuraStateSize = AuraStateSize + PieceAuraSize

// CapeAuraStateSize is the channel to a client that draws the cape's aura
// too (session.CapeAura, the live look's answer bit 5): the body's channel,
// then the cape's aura. A client that asked for the body's alone is sent
// BodyAuraStateSize, as before.
const CapeAuraStateSize = BodyAuraStateSize + PieceAuraSize

// HandAuraStateSize is the channel to a client that draws the held items'
// auras too (session.HandAura, the live look's answer bit 6): the cape's
// channel, then the main hand's aura and the off hand's (335 bytes). A
// client that asked for the cape's alone is sent CapeAuraStateSize, as
// before.
const HandAuraStateSize = CapeAuraStateSize + 2*PieceAuraSize

// SecondAuraStateSize is the channel to a client that draws the held items'
// second auras too (session.SecondAura, the live look's answer bit 7): the
// hands' channel, then the main hand's second aura and the off hand's (355
// bytes). A client that asked for the hands' alone is sent
// HandAuraStateSize, as before.
const SecondAuraStateSize = HandAuraStateSize + 2*PieceAuraSize

// HatAuraStateSize is the channel to a client that draws the helm's hat apart
// from the helm's aura (session.HatAura, the live look's answer bit 8): the
// seconds' channel, then the helm's hat (AuraHelmHat; 365 bytes). A client
// that asked for the seconds alone is sent SecondAuraStateSize, the hat in the
// helm's place.
const HatAuraStateSize = SecondAuraStateSize + PieceAuraSize

// PieceAuras is a wearer's auras by piece, then its body's (AuraBody), its
// cape's (AuraCape), its hands' (AuraMainHand, AuraOffHand) and its hands'
// second (AuraMainHand2, AuraOffHand2); the zero value is none.
type PieceAuras [AuraWire]database.ItemAura

// putPieceAuras appends n of the auras (the seven pieces', the body's with n
// AuraBody+1, the cape's with n AuraCape+1, the hands' with n AuraSlots; a
// nil: none).
func putPieceAuras(out []byte, a *PieceAuras, n int) []byte {
	for i := 0; i < n; i++ {
		var p database.ItemAura
		if a != nil {
			p = a[i]
		}
		out = binary.BigEndian.AppendUint32(out, p.Color)
		out = append(out, p.Kind)
		out = binary.LittleEndian.AppendUint32(out, p.Source)
		out = append(out, p.Nodes)
	}
	return out
}

// AuraChannel is ArmorChannel with the pieces' auras after it: a client that
// draws them's.
func AuraChannel(disc []byte, d *Dyes, a *PieceAuras) []byte {
	return auraChannel(nil, disc, d, a)
}

func auraChannel(to, disc []byte, d *Dyes, a *PieceAuras) []byte {
	return putPieceAuras(armorChannel(to, disc, d, PieceAuraSize*AuraPieces), foldHelmHat(a), AuraPieces)
}

// BodyAuraChannel is AuraChannel with the body's aura after the pieces': a
// client that draws it's.
func BodyAuraChannel(disc []byte, d *Dyes, a *PieceAuras) []byte {
	return bodyAuraChannel(nil, disc, d, a)
}

func bodyAuraChannel(to, disc []byte, d *Dyes, a *PieceAuras) []byte {
	return putPieceAuras(armorChannel(to, disc, d, PieceAuraSize*(AuraBody+1)), foldHelmHat(a), AuraBody+1)
}

// CapeAuraChannel is BodyAuraChannel with the cape's aura after the body's:
// a client that draws it's.
func CapeAuraChannel(disc []byte, d *Dyes, a *PieceAuras) []byte {
	return capeAuraChannel(nil, disc, d, a)
}

func capeAuraChannel(to, disc []byte, d *Dyes, a *PieceAuras) []byte {
	return putPieceAuras(armorChannel(to, disc, d, PieceAuraSize*(AuraCape+1)), foldHelmHat(a), AuraCape+1)
}

// HandAuraChannel is CapeAuraChannel with the hands' auras after the cape's
// (the main hand's, then the off hand's): a client that draws them's.
func HandAuraChannel(disc []byte, d *Dyes, a *PieceAuras) []byte {
	return handAuraChannel(nil, disc, d, a)
}

func handAuraChannel(to, disc []byte, d *Dyes, a *PieceAuras) []byte {
	return putPieceAuras(armorChannel(to, disc, d, PieceAuraSize*AuraSlots), foldHelmHat(a), AuraSlots)
}

// SecondAuraChannel is HandAuraChannel with the hands' second auras after
// the hands' (the main hand's, then the off hand's): a client that draws
// them's.
func SecondAuraChannel(disc []byte, d *Dyes, a *PieceAuras) []byte {
	return secondAuraChannel(nil, disc, d, a)
}

func secondAuraChannel(to, disc []byte, d *Dyes, a *PieceAuras) []byte {
	return putPieceAuras(armorChannel(to, disc, d, PieceAuraSize*AuraHelmHat), foldHelmHat(a), AuraHelmHat)
}

// HatAuraChannel is SecondAuraChannel with the helm's hat after the seconds
// (AuraHelmHat), the helm's other aura in its place: a client that draws a
// hat with an aura on it's.
func HatAuraChannel(disc []byte, d *Dyes, a *PieceAuras) []byte {
	return hatAuraChannel(nil, disc, d, a)
}

func hatAuraChannel(to, disc []byte, d *Dyes, a *PieceAuras) []byte {
	return putPieceAuras(armorChannel(to, disc, d, PieceAuraSize*AuraWire), a, AuraWire)
}

// foldHelmHat is a for a channel with no place for the helm's hat
// (AuraHelmHat): the hat in the helm's place, over the helm's other aura (the
// hat drawn, not the helm's fallback look; the other aura not). Nil, or no
// hat: a as it is.
func foldHelmHat(a *PieceAuras) *PieceAuras {
	if a == nil || a[AuraHelmHat].Kind != database.AuraHat {
		return a
	}
	f := *a
	f[AuraHelm], f[AuraHelmHat] = f[AuraHelmHat], database.ItemAura{}
	return &f
}

// ForViewerAuras is ForViewer with the wearer's pieces' auras (nil: none),
// which go after the trims to a client that asked for them.
func ForViewerAuras(sess *session.Session, disc []byte, d *Dyes, a *PieceAuras) []byte {
	return forViewerAuras(nil, sess, disc, d, a)
}

// forViewerAuras is ForViewerAuras made in the scratch buffer to
// (liveChannel).
func forViewerAuras(to []byte, sess *session.Session, disc []byte, d *Dyes, a *PieceAuras) []byte {
	if sess != nil && sess.PieceAuras() && len(disc) == EntityStateSize {
		if sess.HatAura() {
			return hatAuraChannel(to, disc, d, a)
		}
		if sess.SecondAura() {
			return secondAuraChannel(to, disc, d, a)
		}
		if sess.HandAura() {
			return handAuraChannel(to, disc, d, a)
		}
		if sess.CapeAura() {
			return capeAuraChannel(to, disc, d, a)
		}
		if sess.BodyAura() {
			return bodyAuraChannel(to, disc, d, a)
		}
		return auraChannel(to, disc, d, a)
	}
	return forViewer(to, sess, disc, d)
}

// itemAuraState is the world's itemaura rows, by patternid; swapped whole.
type itemAuraState struct {
	by atomic.Pointer[map[int]database.ItemAura]
	// second is the rows' second auras (a held item's), by patternid
	second atomic.Pointer[map[int]database.ItemAura]
	// chars is charaura's rows, by whose (database.CharAuraKey)
	chars atomic.Pointer[map[database.CharAuraKey][database.CharAuraSlots]database.ItemAura]
	// chars2 is charaura's hand rows' second auras, by whose ([0] the main
	// hand's, [1] the off hand's)
	chars2 atomic.Pointer[map[database.CharAuraKey][2]database.ItemAura]
}

// SetInstanceAuras sets the item copies' own auras and tags (table
// instanceaura, as database.InstanceAuras reads it): each aura shows at the
// next tick, each tag on the next record sent. The rows live in the
// database package's cache (database.SetInstanceAuraCache), which a copy's
// carry to a new row moves at once.
func (w *World) SetInstanceAuras(by map[int]database.InstanceAura) {
	database.SetInstanceAuraCache(by)
}

// instanceAura is a held copy's own aura row (false none, or one that draws
// no aura: a tag alone).
func (w *World) instanceAura(itemID int) (database.InstanceAura, bool) {
	a, ok := database.InstanceAuraHeld(itemID)
	return a, ok && a.Shows()
}

// SetCharSecondAuras sets the characters' own hands' second auras
// (database.CharSecondAuras): each shows at the next tick.
func (w *World) SetCharSecondAuras(by map[database.CharAuraKey][2]database.ItemAura) {
	m := make(map[database.CharAuraKey][2]database.ItemAura, len(by))
	for k, v := range by {
		m[k] = v
	}
	w.itemAuras.chars2.Store(&m)
}

// charSecondAuras is whose own hands' second auras, nil none.
func (w *World) charSecondAuras(k database.CharAuraKey) *[2]database.ItemAura {
	m := w.itemAuras.chars2.Load()
	if m == nil || k.CharID == 0 {
		return nil
	}
	if a, ok := (*m)[k]; ok {
		return &a
	}
	return nil
}

// SetCharAuras sets the characters' own auras (table charaura, as
// database.CharAuras reads it): each shows at the next tick.
func (w *World) SetCharAuras(by map[database.CharAuraKey][database.CharAuraSlots]database.ItemAura) {
	m := make(map[database.CharAuraKey][database.CharAuraSlots]database.ItemAura, len(by))
	for k, v := range by {
		m[k] = v
	}
	w.itemAuras.chars.Store(&m)
}

// CharAuraOf is whose own aura on charaura slot (zero none).
func (w *World) CharAuraOf(k database.CharAuraKey, slot int) database.ItemAura {
	if a := w.charAuras(k); a != nil && slot >= 0 && slot < database.CharAuraSlots {
		return a[slot]
	}
	return database.ItemAura{}
}

// charAuras is whose own auras, nil none.
func (w *World) charAuras(k database.CharAuraKey) *[database.CharAuraSlots]database.ItemAura {
	m := w.itemAuras.chars.Load()
	if m == nil || k.CharID == 0 {
		return nil
	}
	if a, ok := (*m)[k]; ok {
		return &a
	}
	return nil
}

// SetItemAuras sets the items' auras (table itemaura, as database.ItemAuras
// reads it). Every channel is serialized again each tick, so each wearer's
// pieces show the new ones at the next.
func (w *World) SetItemAuras(by map[int]database.ItemAura) {
	m := make(map[int]database.ItemAura, len(by))
	for k, v := range by {
		m[k] = v
	}
	w.itemAuras.by.Store(&m)
}

// SetItemSecondAuras sets the held items' second auras (database.
// ItemSecondAuras): each shows at the next tick.
func (w *World) SetItemSecondAuras(by map[int]database.ItemAura) {
	m := make(map[int]database.ItemAura, len(by))
	for k, v := range by {
		m[k] = v
	}
	w.itemAuras.second.Store(&m)
}

// LoadItemAuras reads table itemaura into the world: at the start and after a
// GM's edit. It reports how many items have an aura.
func (w *World) LoadItemAuras(db *database.SQLiteDB) (int, error) {
	by, err := db.ItemAuras()
	if err != nil {
		return 0, fmt.Errorf("itemaura: %w", err)
	}
	w.SetItemAuras(by)
	// and the held items' second auras (itemaura's color2 ... nodes2)
	second, err := db.ItemSecondAuras()
	if err != nil {
		return len(by), fmt.Errorf("itemaura's second auras: %w", err)
	}
	w.SetItemSecondAuras(second)
	// and the characters' own (charaura.go), which the same edits reload
	chars, err := db.CharAuras()
	if err != nil {
		return len(by), fmt.Errorf("charaura: %w", err)
	}
	w.SetCharAuras(chars)
	// and their hands' second auras (charaura's color2 ... nodes2)
	chars2, err := db.CharSecondAuras()
	if err != nil {
		return len(by), fmt.Errorf("charaura's second auras: %w", err)
	}
	w.SetCharSecondAuras(chars2)
	// and the item copies' own (instanceaura.go), the same edits reload
	inst, err := db.InstanceAuras()
	if err != nil {
		return len(by), fmt.Errorf("instanceaura: %w", err)
	}
	w.SetInstanceAuras(inst)
	return len(by), nil
}

// ItemAuraCount is how many items the world holds an aura for.
func (w *World) ItemAuraCount() int {
	if m := w.itemAuras.by.Load(); m != nil {
		return len(*m)
	}
	return 0
}

// PieceAurasOf is the auras a player's worn pieces show (nil when none
// does): each worn piece's item's (Player.WornPieces), a hidden piece's none
// (a helm on a body with its own, ownhelm.go, too).
func (w *World) PieceAurasOf(p *Player) *PieceAuras {
	if p == nil {
		return nil
	}
	k := database.CharAuraKey{CharID: p.CharServerID}
	out := w.pieceAuras(&p.WornPieces, &p.WornItems, p.WornMask, p.ShownHiddenParts(), w.charAuras(k), w.charSecondAuras(k))
	return w.illusionAuras(p, out)
}

// illusionAuras is a's auras with the body's in an icing (database.AuraIcing)
// while p's body shown is the toy illusion of an item whose itemaura is one
// (the Gingerbread Man: its white eyes, smile and buttons on the clay golem),
// in place of whatever body aura p has: the icing belongs to the illusion's
// body, and goes with it. One whose itemaura is a hat (database.AuraHat) wears
// it as a worn hat is (AuraHelmHat), in place of any hat p has, whatever p
// hides: Santa's Elf's green and red Santa Hat (the owner, 2026-12-15: "the
// santas elf illusion should wear the green and red hat"), in the outfit's helm
// and helm trim colours. a itself otherwise (nil stays nil).
func (w *World) illusionAuras(p *Player, a *PieceAuras) *PieceAuras {
	pid, ok := p.shownOutfitItem()
	if !ok {
		return a
	}
	m := w.itemAuras.by.Load()
	if m == nil {
		return a
	}
	look, ok := (*m)[pid]
	if !ok || look.Kind != database.AuraIcing && look.Kind != database.AuraHat {
		return a
	}
	var out PieceAuras
	if a != nil {
		out = *a
	}
	if look.Kind == database.AuraHat {
		out[AuraHelmHat] = look
	} else {
		out[AuraBody] = look
	}
	return &out
}

// NPCPieceAurasOf is the auras an NPC dressed in item records shows (a
// mercenary, in its heirlooms: MercLook.WornPieces); nil for every other.
func (w *World) NPCPieceAurasOf(n *NPC) *PieceAuras {
	if n == nil {
		return nil
	}
	if n.dungeonLook != nil {
		return &n.dungeonLook.auras
	}
	if n.hoptorGuard() {
		return &hoptorSwordGlow
	}
	var own *[database.CharAuraSlots]database.ItemAura
	var own2 *[2]database.ItemAura
	if k, ok := n.MercAuraKey(); ok {
		own, own2 = w.charAuras(k), w.charSecondAuras(k)
	}
	return w.pieceAuras(&n.WornPieces, &n.WornItems, n.WornMask, n.HiddenParts, own, own2)
}

// MercAuraKey is a mercenary's key in charaura: its owner's character and its
// hire slot; false for every other NPC.
func (n *NPC) MercAuraKey() (database.CharAuraKey, bool) {
	if !n.isMerc() || n.merc.owner == nil || n.merc.owner.CharServerID == 0 {
		return database.CharAuraKey{}, false
	}
	return database.CharAuraKey{CharID: n.merc.owner.CharServerID, Merc: n.merc.slot}, true
}

// pieceAuras is a wearer's auras: each worn piece (not hidden) its own aura
// (own, charaura's) or else its item's (itemaura), the worn cape (AuraCape,
// not hidden: HideCape) the same, its body's own aura whatever it wears
// (the client hides it under the pieces), and its hands' own (charaura
// alone) whatever they hold: the client draws a hand's on the item held
// there, nothing on an empty hand (or one whose look is hidden, which the
// channel sends empty). A hand's own row (its first aura or its second,
// own2: [0] the main hand's, [1] the off hand's) takes the held item's
// place whole: both of the item's auras give way to both of the row's.
//
// A hand's precedence: the character's own row (charaura 9/10), then the
// held COPY's own (instanceaura, by items: the copy's itemid in each hand),
// then the held item's record's (itemaura). Each takes the hand's place
// whole, its first and its second: a copy's aura shows on whoever holds that
// copy, and on no other copy of the item.
func (w *World) pieceAuras(pieces *[AuraSlots]int, items *[AuraSlots]int, mask uint16, hidden uint16, own *[database.CharAuraSlots]database.ItemAura, own2 *[2]database.ItemAura) *PieceAuras {
	if w == nil {
		return nil
	}
	m := w.itemAuras.by.Load()
	m2 := w.itemAuras.second.Load()
	var out PieceAuras
	any := false
	for i := 0; i < AuraSlots; i++ {
		if ownOnly(i) || mask&(1<<i) == 0 || hidden&auraHides(i) != 0 {
			continue
		}
		// the String of Lights (database.AuraLights) on the worn cape is the
		// toy itself: it shows over the character's own cape aura (charaura
		// 8), which would hide it (the owner, 2026-11-18: "for [a GM] the string
		// of lights does not look like the christmas lights": a GM's own red
		// cape aura took the slot, so his client was never told of the lights)
		if i == AuraCape && m != nil {
			if a, ok := (*m)[pieces[i]]; ok && a.Kind == database.AuraLights {
				out[i], any = a, true
				continue
			}
		}
		if own != nil && own[i].Shows() {
			out[i], any = own[i], true
			continue
		}
		if m == nil {
			continue
		}
		if a, ok := (*m)[pieces[i]]; ok {
			if (a.Kind == database.AuraCirclet || a.Kind == database.AuraHat) && i != AuraHelm || a.Kind == database.AuraEpic || a.Kind == database.AuraEnergy ||
				a.Kind == database.AuraStripes || a.Kind == database.AuraLights && i != AuraCape || a.Kind == database.AuraIcing {
				continue // a circlet or a hat is a helm's alone, epic, energy and stripes a held item's, lights a cape's, icing an illusion's body's (database.ValidItemAura)
			}
			out[i], any = a, true
		}
	}
	for _, i := range [...]int{AuraBody, AuraMainHand, AuraOffHand} {
		if i != AuraBody && own2 != nil && own2[i-AuraMainHand].SecondShows() {
			// the character's own second on this hand: its row whole
			out[i-AuraMainHand+AuraMainHand2], any = own2[i-AuraMainHand], true
			if own != nil && own[i].Shows() {
				out[i] = own[i]
			}
			continue
		}
		if own != nil && own[i].Shows() {
			out[i], any = own[i], true
			continue
		}
		// the held copy's own (instanceaura): its row whole
		if i != AuraBody && items != nil && mask&(1<<i) != 0 {
			if ia, ok := w.instanceAura(items[i]); ok {
				if ia.First.SecondShows() {
					out[i] = ia.First
				}
				if ia.Second.SecondShows() {
					out[i-AuraMainHand+AuraMainHand2] = ia.Second
				}
				any = true
				continue
			}
		}
		// a held item's own aura (itemaura on its record: the Heirloom Shield
		// of Twisted Virtue's energy skin), of a hand's kinds alone
		if i != AuraBody && m != nil && mask&(1<<i) != 0 {
			if a, ok := (*m)[pieces[i]]; ok && database.HandAuraKind(int64(a.Kind)) {
				out[i], any = a, true
			}
		}
		// and its second (a held item's alone: AuraMainHand2, AuraOffHand2)
		if i != AuraBody && m2 != nil && mask&(1<<i) != 0 {
			if a, ok := (*m2)[pieces[i]]; ok && a.SecondShows() {
				out[i-AuraMainHand+AuraMainHand2], any = a, true
			}
		}
	}
	// a circlet on the head (database.AuraCirclet) whatever is worn there or
	// hidden: the client draws it while no helm is drawn
	if own != nil && own[AuraHelm].Kind == database.AuraCirclet {
		out[AuraHelm], any = own[AuraHelm], true
	}
	// a hat another body has built in (database.AuraHat): the character's own
	// (charaura 5) whatever is worn there or hidden, else the worn helm
	// record's (itemaura, not hidden); it goes in AuraHelmHat and the helm's
	// other aura (a GM's shell on it, say) stays in AuraHelm: they stack, the
	// other drawn on the hat (the owner, 2026-11-16: "when i put /aura on dusts
	// turban turns it into a cloth cap")
	var hat database.ItemAura
	if own != nil && own[AuraHelm].Kind == database.AuraHat {
		hat = own[AuraHelm]
	} else if m != nil && mask&(1<<AuraHelm) != 0 && hidden&auraHides(AuraHelm) == 0 {
		if a, ok := (*m)[pieces[AuraHelm]]; ok && a.Kind == database.AuraHat {
			hat = a
		}
	}
	if hat.Kind == database.AuraHat {
		if out[AuraHelm].Kind == database.AuraHat {
			out[AuraHelm] = database.ItemAura{}
		}
		out[AuraHelmHat], any = hat, true
	}
	if !any {
		return nil
	}
	made := out // out itself is not returned, which would make one for every wearer of nothing too
	return &made
}

// ownOnly reports whether aura slot i is a character's own alone (charaura),
// whatever it wears: the body's and the hands'.
func ownOnly(i int) bool {
	return i == AuraBody || i == AuraMainHand || i == AuraOffHand
}

// auraHides is the hidden part (Player.HiddenParts) that hides piece i's
// aura: the pieces' bits are in their order (HideChest ... HideRobe), the
// cape's is HideCape.
func auraHides(i int) uint16 {
	if i == AuraCape {
		return HideCape
	}
	return 1 << i
}

// SetWornPiece records the item worn on an aura's piece (handlers' wornLook),
// the cape's (AuraCape) and the held items' (AuraMainHand, AuraOffHand: a held
// item's own aura) too; the body (AuraBody) is no piece.
func (p *Player) SetWornPiece(piece, patternID int) {
	if piece < 0 || piece >= AuraSlots || piece == AuraBody {
		return
	}
	p.WornPieces[piece] = patternID
	p.WornMask |= 1 << piece
}
