package handlers

import (
	"fmt"
	"log"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// boardinvis.go — a town's announcement board offers Superior Invisibility (petition
// 1140, the GM's GM: "For all announcement boards that currently give boon and sow,
// when players talk to them also give it a dialogue option so they can optionally get a 10
// minute superior invisibility cast on them"). After the boon and the Spirit of the Wolf,
// the board asks; a yes lands the spell's own record on the player, as if it had cast it on
// itself, at no power and with no lockout. Any other answer, or the box closed, leaves it.
// The words are ours. A hostile act ends the invisibility as it ends any (invis.go).
//
// The same box offers the way back to where the player last died, while a rez's chance
// still holds that place (petition 1218: "Add to all signposts /
// announcement boards in town an additional option players can select to get a 0% XP
// resurrect that sends them back to the point they died at"): entity's TakeDeathPlace. A
// town's other signs ask it alone, of one who has a place to go back to; a road's do not. The
// box opens on its first answer, so none there is the way back: a player back after a while
// clicked through the sign's words and it, and died where they had died before (Live petition
// 8215).

// BoardInvisSpellID is Superior Invisibility's record (spellpattern, spelleffect),
// what a board offers unless the server names another (SetBoardInvisSpell).
const BoardInvisSpellID = 700685

var boardInvisSpellID atomic.Int64

// SetBoardInvisSpell sets the spell the boards offer (world.board_invis_spell,
// the server's start); 0, Superior Invisibility.
func SetBoardInvisSpell(id int) { boardInvisSpellID.Store(int64(max(0, id))) }

func boardInvisSpell() int {
	if id := int(boardInvisSpellID.Load()); id > 0 {
		return id
	}
	return BoardInvisSpellID
}

// boardBoxMark marks a board's question's id (beside the quests' 0x51 and a genie's 0x58).
const boardBoxMark = 0x59000000

// boardBox is a question put: its box's id, and which of its answers is the invisibility and
// which the way back (-1 none).
type boardBox struct {
	id          uint32
	invis, back int
}

// The board's question and its answers.
const (
	boardInvisQuestion = "The board also offers %s. Will you take it?"
	boardInvisYes      = "Yes, make me invisible"
	boardInvisNo       = "No, thank you"
	// with the way back beside it, and the way back alone (a town's sign's)
	boardBothQuestion = "The board also offers %s, or the way back to where you last died, with none of the lost experience."
	boardBackOption   = "Take me back to where I died"
	signBackQuestion  = "This can send you back to where you last died, with none of the lost experience. Will you go?"
	signBackYes       = "Yes, take me back"
)

// BoardInvisSpell is the spell's record as the World lands it.
func BoardInvisSpell(store *database.SpellbookStore) (entity.CastSpell, bool) {
	id := boardInvisSpell()
	sp, err := store.SpellPattern(id)
	if err != nil || sp == nil {
		log.Printf("Boards: the invisibility (%d): %v", id, err)
		return entity.CastSpell{}, false
	}
	row, ok, err := store.SpellEffectRow(id)
	if err != nil || !ok {
		log.Printf("Boards: the invisibility's effects (%d): %v", id, err)
		return entity.CastSpell{}, false
	}
	return entity.SpellOfRow(sp, 0, row.Line, row.Effects, row.FX), true
}

// SetBoardInvis gives the handler the board's offer: what reads its spell. Without one the boards
// offer nothing.
func (h *InteractHandler) SetBoardInvis(spell func() (entity.CastSpell, bool)) {
	h.boardMu.Lock()
	defer h.boardMu.Unlock()
	h.boardSpell = spell
	h.boardAsked = map[uint32]boardBox{}
}

// boardInvisWords names the board's spell and its time: "Superior Invisibility, for 10 minutes".
func boardInvisWords(s entity.CastSpell) string {
	d := s.Def.Duration
	if d <= 0 {
		return s.Name
	}
	n := int(d / time.Minute)
	if d%time.Minute == 30*time.Second && n > 0 {
		return fmt.Sprintf("%s, for %d and a half minutes", s.Name, n)
	}
	return fmt.Sprintf("%s, for %s", s.Name, minutesWords(d))
}

// minutesWords is d in whole minutes, rounded up: "1 minute", "42 minutes".
func minutesWords(d time.Duration) string {
	if n := int((d + time.Minute - 1) / time.Minute); n != 1 {
		return fmt.Sprintf("%d minutes", n)
	}
	return "1 minute"
}

// askBoardInvis asks the player, board for a board and otherwise a town's sign: the board's
// invisibility on a board that offers it, the way back when the player has a place to go back
// to, or nothing. One whose wait for another way back is not over (entity/boardreturn.go) is told
// what is left of it and offered none.
func (h *InteractHandler) askBoardInvis(sess *session.Session, p *entity.Player, board bool) {
	back := h.gameWorld != nil && h.gameWorld.DeathPlaceLive(sess, time.Now())
	if back {
		if wait := h.gameWorld.BoardReturnWait(sess, time.Now()); wait > 0 {
			back = false
			SendClientMessage(sess, "The way back to where you died opens to you again in "+minutesWords(wait)+".")
		}
	}
	h.boardMu.Lock()
	spell := h.boardSpell
	h.boardMu.Unlock()
	invis, words := false, ""
	if board && spell != nil {
		if s, found := spell(); found {
			invis, words = true, boardInvisWords(s)
		}
	}
	if !invis && !back {
		return
	}
	h.boardMu.Lock()
	question, options, box := fmt.Sprintf(boardInvisQuestion, words), []string{boardInvisYes, boardInvisNo}, boardBox{invis: 0, back: -1}
	switch {
	case invis && back:
		question, options, box = fmt.Sprintf(boardBothQuestion, words), []string{boardInvisYes, boardBackOption, boardInvisNo}, boardBox{invis: 0, back: 1}
	case back:
		question, options, box = signBackQuestion, []string{boardInvisNo, signBackYes}, boardBox{invis: -1, back: 1}
	}
	h.boardSeq++
	box.id = boardBoxMark | (h.boardSeq & 0xFFFFFF)
	if h.boardAsked == nil {
		h.boardAsked = map[uint32]boardBox{}
	}
	h.boardAsked[p.CharServerID] = box
	h.boardMu.Unlock()
	SendQuestPopupMulti(sess, box.id, question, options)
}

// answerBoardInvis is HandleDialogueOption's question for a board's box: its way back sends the
// player there, its invisibility lands the spell, each once, and any other answer does nothing.
// It reports whether the box was a board's (an old one does nothing).
func (h *InteractHandler) answerBoardInvis(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if box&0xFF000000 != boardBoxMark {
		return false
	}
	h.boardMu.Lock()
	asked, ok := h.boardAsked[p.CharServerID]
	ok = ok && asked.id == box
	if ok {
		delete(h.boardAsked, p.CharServerID)
	}
	spell := h.boardSpell
	h.boardMu.Unlock()
	if !ok || h.gameWorld == nil {
		return true
	}
	if int(option) == asked.back {
		if world, x, y, z, found := h.gameWorld.TakeDeathPlace(sess, time.Now()); found {
			h.travel(sess, p, entity.CoachDest{Name: "where it died", World: world, X: x, Y: y, Z: z, Facing: p.Facing})
		}
		return true
	}
	if int(option) != asked.invis || spell == nil {
		return true
	}
	if s, found := spell(); found {
		h.gameWorld.LandOnSelf(sess, s, time.Now())
	}
	return true
}
