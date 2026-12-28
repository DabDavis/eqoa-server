package handlers

import (
	"log"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// handleUseSkill is 0x0032, Send0032 (viclient.cpp 15416): the ability
// stamp, the hotbar slot (VIAbility's m_slot, not its display index) and the
// target as the client has it, 0xFFFFFFFF for none; vanilla's Auto Weapon
// Swap adds a byte after it (gearauto.go), which a PS2 never sends. CLIENT
// checks nothing before sending one (no power, lockout, range or scope test
// anywhere), so the World does it all (entity/cast.go). A slot with no spell
// on it is let go unanswered.
func (h *SpellbookHandler) handleUseSkill(sess *session.Session, msg *protocol.Message) error {
	if h.gameWorld == nil || h.store == nil {
		return nil
	}
	data := msg.Data()
	if len(data) < 9 {
		log.Printf("Cast: a 0x0032 of %d bytes", len(data))
		return nil
	}
	r := buffer.NewReader(data)
	_, _ = r.ReadUint32() // the stamp
	slot, _ := r.ReadByte()
	target, _ := r.ReadUint32()
	// vanilla's one byte after the target alone: the reference server's live S2
	// puts an 11-byte record of the pad there, which no patch of ours sends
	auto := len(data) == 10 && data[9]&useSkillAutoSwap != 0
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	book, err := h.store.Book(p.CharServerID) // only read here
	if err != nil {
		log.Printf("Cast: %s's book: %v", p.Name, err)
		return nil
	}
	var e *database.CharSpellEntry
	for i := range book {
		if book[i].OnHotBar != 0 && book[i].WhereOnHotBar == int(slot) {
			e = &book[i]
			break
		}
	}
	if e == nil {
		log.Printf("Cast: %s has nothing on bar slot %d", p.Name, slot)
		return nil
	}
	// an older form of the ability its mastery gives (legacyforms.go): the legacy
	// spell cast in its place, from the same place in the book
	cast := h.legacyFormOf(sess, p, e)
	row, _, err := h.store.SpellEffectRow(cast.Pattern.SpellID)
	if err != nil {
		log.Printf("Cast: %q's effect: %v", cast.Pattern.SpellName, err)
	}
	spell := h.areaOf(castSpellRow(cast, row)) // spellarea.go
	h.recastGroupOf(&spell, book)              // its recast group's spells (entity/recastgroup.go)
	if spell.Def.Reagent == "" || spell.Def.ReagentCount <= 0 {
		h.autoSwapFor(sess, p, &spell, target, auto)
		spell.NoAmmo = h.ammoWanting(sess, p, &spell)
		h.gameWorld.StartCast(sess, spell, target, time.Now())
		return nil
	}
	// a cast that costs items (the vampires' Units of Blood, reagent.go):
	// refused without them, and they are taken only when it begins
	held, ok := h.reagentRows(sess, p, &spell)
	if !ok {
		return nil
	}
	h.autoSwapFor(sess, p, &spell, target, auto)
	spell.NoAmmo = h.ammoWanting(sess, p, &spell)
	if h.gameWorld.StartCast(sess, spell, target, time.Now()) {
		h.takeReagent(sess, p, held, spell.Def.ReagentCount)
	}
	return nil
}

// autoSwapFor takes up the weapon set an art's required equipment wants
// (gearauto.go) when the player asked for Auto Weapon Swap (auto) and that
// alone would refuse the art (entity's CastWantsHands). Any other cast keeps
// its hands, and StartCast answers it as before.
func (h *SpellbookHandler) autoSwapFor(sess *session.Session, p *entity.Player, spell *entity.CastSpell, target uint32, auto bool) {
	if !auto || h.autoSet == nil || spell.Def.ReqEquip == "" || !h.gameWorld.CastWantsHands(sess, *spell, target, time.Now()) {
		return
	}
	h.autoSet(sess, p, spell.Def.ReqEquip)
}

// ammoWanting is the kind of ammunition the art shoots (entity.ArtAmmo, of the
// weapon in hand after any swap) when the pack holds none of it, counted as an
// auto-attack's is (ammoHeld); else 0. A pack that cannot be read refuses
// nothing.
func (h *SpellbookHandler) ammoWanting(sess *session.Session, p *entity.Player, spell *entity.CastSpell) int {
	kind := entity.ArtAmmo(p, &spell.Def)
	if kind == 0 || h.inv == nil {
		return 0
	}
	rows, err := h.inv.HandRows(p.CharServerID)
	if err != nil {
		log.Printf("Cast: %s's ammunition: %v", p.Name, err)
		return 0
	}
	if ammoHeld(sessionInvList(sess), rows, kind) > 0 {
		return 0
	}
	return kind
}

// recastGroupOf gives the cast its recast group (table spellrecastgroup) and the
// spells of it with their places in book (-1 for one the book lacks): casting
// one locks out every one (entity/recastgroup.go, ticket 2011).
func (h *SpellbookHandler) recastGroupOf(spell *entity.CastSpell, book []database.CharSpellEntry) {
	grp, ids, err := h.store.RecastGroup(spell.SpellID)
	if err != nil {
		log.Printf("Cast: %q's recast group: %v", spell.Name, err)
		return
	}
	if grp == "" {
		return
	}
	spell.RecastGroup = grp
	for _, id := range ids {
		at := -1
		for i := range book {
			if book[i].Pattern.SpellID == id {
				at = book[i].AddedOrder
				break
			}
		}
		spell.GroupMates = append(spell.GroupMates, entity.GroupMate{SpellID: id, DisplayIndex: at})
	}
}

// castSpell is a book entry as the World casts it. The record gives cast
// time and recast in seconds (the reference server's: Minor Healing's 2 and 1 are a
// 3300 ms lockout), the front icon the effects channel shows, the range as
// writeAbilityRecord sends it; its line is read with its name, which says
// what an illusion is (entity/illusion.go) and gives a line where the
// database has none.
func castSpell(e *database.CharSpellEntry, line string, fx uint32) entity.CastSpell {
	return entity.SpellOf(&e.Pattern, e.AddedOrder, line, fx) // a templated NPC's spells are made so too
}

// castSpellRow is castSpell with the spell's whole spelleffect row: its
// workbook effects, when it has any, are what it does (entity/spelljson.go).
func castSpellRow(e *database.CharSpellEntry, row database.SpellEffectRow) entity.CastSpell {
	return entity.SpellOfRow(&e.Pattern, e.AddedOrder, row.Line, row.Effects, row.FX)
}

// gatePlayer is the World's gate hook (entity/cast.go): Return Home's
// landing, the player's home (homeOf: where a spiritmaster bound it, else
// where every login starts), reached by a teleport, as #goto moves a player
// (the player is alive: no dump).
func (h *CharacterHandler) gatePlayer(sess *session.Session, p *entity.Player) {
	gw := h.gameWorld
	if gw == nil || sess == nil || p == nil {
		return
	}
	x, dy, z, world, via, found := homeOf(gw, sess, p.ServerID)
	if !found {
		log.Printf("Gate: no home for %s; it stays", p.Name)
		return
	}
	snap, ok := gw.PlayerSnapshot(p.ServerID)
	if !ok {
		return
	}
	worldChanged := snap.World != world
	p.World = world
	gw.UpdatePosition(p.ServerID, x, dy, z, snap.Facing)
	sendTeleportGM(sess, x, dy, z, snap.Facing, world)
	beginWorldLoad(sess, worldChanged)
	log.Printf("Gate: %s home to %s (%.1f, %.1f, %.1f) world=%d", p.Name, via, x, dy, z, world)
}
