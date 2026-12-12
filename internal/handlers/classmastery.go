package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The Class Mastery window (0x1401 in, 0x1402 out), CLIENT's
// VIClientPart4EC58 (decomp viclientpart4ec58.cpp) and its windows
// (viwndclassmastery*.cpp). Every request is answered with a reply that
// ends CLIENT's wait (m_pending: sub-ops 1, 2, 5, 6, 8 and 9): the window has
// no timeout, and a request left unanswered leaves it waiting with no way
// out, CLIENT sending nothing more meanwhile.
//
// The list and the ranks are this character's, from cmcatalog
// (entity/cmbuy.go). Until F3 pass 17 the server replayed one captured list
// for everyone (pcaps/ps2_main_capture.pcap #1711, reassembled wrongly: 43 of
// its 96 skills read, the rest another message's bytes) and sold nothing.

// 0x1401's first byte: CLIENT's requests, each followed by the server's token
// (raw: what the last reply or the MemoryDump gave) and, but for Open, an
// argument.
const (
	cmShare  = 0x01 // Select(percent): the mastery points window's share of experience, 0-100
	cmBuy    = 0x02 // Send02(skill): buy a mastery (the inspect window)
	cmRemove = 0x03 // Send03(skill): remove one
	cmOpen   = 0x04 // Open(): the list
	cmBrowse = 0x05 // Browse(skill): one skill's page
)

// 0x1402's first byte: the replies CLIENT's Recv1402 dispatches.
const (
	cmRespShare   = 0x01 // Recv01: token, share
	cmRespDone    = 0x02 // Recv02: token (ends the wait, changes nothing)
	cmRespPoints  = 0x03 // Recv03: unspent, spent (entity.SendMasteryPoints)
	cmRespBought  = 0x05 // Recv05: token, id, unspent, spent, speed, 29 stats, 7 cap bonuses, the known flags
	cmRespRemoved = 0x06 // Recv06: token, id, speed, 29 stats, 7 cap bonuses, the known flags
	cmRespList    = 0x08 // Recv08: token, the list (VICMSkill a rank)
	cmRespNode    = 0x09 // Recv09: token, one rank (VICMNode)
)

// The longest strings CLIENT keeps (ReadString skips a longer one whole):
// VICMSkill/VICMNode's names and title 64 wide characters, the text 256, an
// ability's and a mastery's line 64.
const (
	cmNameMax = 63
	cmTextMax = 255
	cmLineMax = 63
)

// masteryStore keeps a character's mastery points and the masteries it
// bought (database.SQLiteCharacterStore).
type masteryStore interface {
	SaveMastery(serverID uint32, m database.MasteryRow) error
	BuyCM(serverID uint32, o database.OwnedCM, m database.MasteryRow) error
	RemoveCMs(serverID uint32, ids []int, m database.MasteryRow) error
	RemoveSpellFromBook(serverID uint32, spellID int) (bool, error)
}

// cmBook is a character's spell book (database.SpellbookStore): what a
// mastery needs, and where the abilities it adds go.
type cmBook interface {
	GetCharacterSpells(serverID uint32) ([]database.CharSpellEntry, error)
	AddSpell(serverID uint32, spellID, order int) error
}

// ClassMasteryHandler answers 0x1401.
type ClassMasteryHandler struct {
	sessionManager *session.Manager
	gameWorld      *entity.World
	store          masteryStore
	book           cmBook
	// legacyMastery is whether a rank gives an ability's older form
	// (database.SpellbookStore.IsLegacyMastery, legacyforms.go): not sold where
	// the quality-of-life lock holds; nil, none does
	legacyMastery func(id int) (bool, error)
	// runs is each character's run of ranks asked and not yet answered
	// (cmrun.go), by its serverid; runSeq numbers their boxes
	runMu  sync.Mutex
	runSeq uint32
	runs   map[uint32]cmRunAsked
	// removals is each character's removal asked in the window and not yet
	// answered (cmRemoveAsk), by its serverid, under runMu
	removals map[uint32]cmRemoveAsked
}

// NewClassMasteryHandler creates a new class mastery handler.
func NewClassMasteryHandler(sessionMgr *session.Manager) *ClassMasteryHandler {
	return &ClassMasteryHandler{sessionManager: sessionMgr}
}

// SetGameWorld gives the handler the players' mastery points and ranks.
func (h *ClassMasteryHandler) SetGameWorld(gw *entity.World) {
	h.gameWorld = gw
}

// SetStore gives it where to keep them. Without one a change lasts until the
// logout's save (the points; the ranks bought are lost).
func (h *ClassMasteryHandler) SetStore(s masteryStore) {
	h.store = s
}

// SetSpellbook gives it the spell books (the abilities a mastery needs and
// adds). Without one no ability is needed or given.
func (h *ClassMasteryHandler) SetSpellbook(b cmBook) {
	h.book = b
}

// RegisterHandlers registers class mastery handlers with the registry.
func (h *ClassMasteryHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeClassMastery, h.HandleClassMastery)
}

// HandleClassMastery handles 0x1401: a sub-op byte, the token (u32) and its
// argument (u32). EVERY request is answered.
func (h *ClassMasteryHandler) HandleClassMastery(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 5 {
		log.Printf("ClassMastery: short payload (%d bytes) from %s", len(data), sess.RemoteAddr())
		return nil
	}
	sub := data[0]
	token := binary.LittleEndian.Uint32(data[1:5])
	var arg uint32
	if len(data) >= 9 {
		arg = binary.LittleEndian.Uint32(data[5:9])
	}

	// the replies in order, the first of them the one that ends the wait
	var replies [][]byte
	one := func(b []byte) {
		if b != nil {
			replies = append(replies, b)
		}
	}
	switch sub {
	case cmShare:
		one(cmShareReply(token, h.setShare(sess, int(int32(arg)))))
	case cmOpen:
		one(h.list(sess, token))
	case cmBrowse:
		one(h.browse(sess, token, int(int32(arg))))
	case cmBuy:
		replies = h.buy(sess, token, int(int32(arg)))
	case cmRemove:
		ask := h.askRemove(sess, int(int32(arg)))
		defer ask() // after the window's wait is ended
	default:
		log.Printf("ClassMastery: unknown sub-op %#x (%#x) from %s", sub, arg, sess.RemoteAddr())
	}
	if len(replies) == 0 {
		replies = [][]byte{cmDone(token)}
	}
	for _, r := range replies {
		queueReliable(sess, protocol.OpcodeClassMasteryServer, r)
	}
	return nil
}

// cmShareReply is Recv01: the token and the share now.
func cmShareReply(token uint32, share int) []byte {
	return build(protocol.OpcodeClassMasteryServer, 2+9, func(w *buffer.Writer) {
		w.WriteByte(cmRespShare)
		w.WriteUint32(token)
		w.WriteUint32(uint32(share))
	})
}

// cmDone is Recv02: the token alone.
func cmDone(token uint32) []byte {
	return build(protocol.OpcodeClassMasteryServer, 2+5, func(w *buffer.Writer) {
		w.WriteByte(cmRespDone)
		w.WriteUint32(token)
	})
}

// cmBig builds a reply that may be long (a class's list runs past 10 KB; the
// queue fragments it).
func cmBig(fill func(w *buffer.Writer)) []byte {
	buf := make([]byte, 65536)
	w := buffer.NewWriter(buf)
	w.WriteUint16(uint16(protocol.OpcodeClassMasteryServer))
	fill(w)
	return buf[:w.Position()]
}

// writeWide is VIMemStream::ReadString(unsigned short *, MaxBytes): a u32
// count of wide characters, then them, cut to max.
func writeWide(w *buffer.Writer, s string, max int) {
	r := []rune(s)
	if len(r) > max {
		r = r[:max]
	}
	w.WriteUint32(uint32(len(r)))
	for _, c := range r {
		if c > 0xFFFF {
			c = '?'
		}
		w.WriteUint16(uint16(c))
	}
}

// writeCMSkill is one VICMSkill (VICMSkill::Read): its key (the id), owned,
// known, the id, its parent's key, the category, the cost, the name.
func writeCMSkill(w *buffer.Writer, e entity.CMEntry) {
	w.Write7BitEncodedInt64(int64(e.ID))
	w.WriteByte(b2u8(e.Owned))
	w.WriteByte(b2u8(e.Known))
	w.Write7BitEncodedInt64(int64(e.ID))
	w.Write7BitEncodedInt64(int64(e.Parent))
	w.WriteByte(byte(e.Category))
	w.Write7BitEncodedInt64(int64(e.Cost))
	writeWide(w, e.Name, cmNameMax)
}

func b2u8(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// cmKnowsOf is what the character's ranks' prerequisites read outside the
// World (entity.CMKnows): the spells in its book, by id, and the quests it has
// finished and those in the game (the quest engine's: the stat-boost quests
// open the stat-boost lines, cmcatalog.require_quests).
func (h *ClassMasteryHandler) cmKnowsOf(p *entity.Player) entity.CMKnows {
	k := entity.CMKnows{Book: map[int]bool{}}
	if p == nil {
		return k
	}
	if q := Quests(); q != nil {
		k.Quests, k.QuestNames = q.FinishedBy(p.CharServerID), q.InGame()
	}
	if h.gameWorld.HeroicMarksEnabled() {
		if s, ok := h.store.(interface {
			HeroicMasteryUnlocks(uint32) (map[string]bool, error)
		}); ok {
			var err error
			k.HeroicUnlocks, err = s.HeroicMasteryUnlocks(p.CharServerID)
			if err != nil {
				log.Printf("ClassMastery: %s's heroic unlocks: %v", p.Name, err)
			}
		}
	}
	if h.book == nil {
		return k
	}
	book, err := h.book.GetCharacterSpells(p.CharServerID)
	if err != nil {
		log.Printf("ClassMastery: %s's book: %v", p.Name, err)
		return k
	}
	for _, e := range book {
		k.Book[e.Pattern.SpellID] = true
	}
	return k
}

// list is Recv08: the token and every rank the character is offered.
func (h *ClassMasteryHandler) list(sess *session.Session, token uint32) []byte {
	if h.gameWorld == nil {
		return nil
	}
	p := h.gameWorld.SessionPlayer(sess)
	entries := h.gameWorld.CMList(sess, h.cmKnowsOf(p))
	log.Printf("ClassMastery: list of %d masteries to %s", len(entries), sess.RemoteAddr())
	return cmListReply(token, entries)
}

// cmListReply is Recv08 of entries.
func cmListReply(token uint32, entries []entity.CMEntry) []byte {
	return cmBig(func(w *buffer.Writer) {
		w.WriteByte(cmRespList)
		w.WriteUint32(token)
		w.WriteUint32(uint32(len(entries)))
		for _, e := range entries {
			writeCMSkill(w, e)
		}
	})
}

// browse is Recv09: one rank (VICMNode::Read), or Recv02 for a rank the
// character is not offered.
func (h *ClassMasteryHandler) browse(sess *session.Session, token uint32, id int) []byte {
	if h.gameWorld == nil {
		return nil
	}
	p := h.gameWorld.SessionPlayer(sess)
	n, ok := h.gameWorld.CMNodeOf(sess, id, h.cmKnowsOf(p))
	if !ok {
		SendErrorMessage(sess, "That mastery is not offered to you.")
		return nil
	}
	return cmBig(func(w *buffer.Writer) {
		w.WriteByte(cmRespNode)
		w.WriteUint32(token)
		writeCMNode(w, n)
	})
}

// writeCMNode is one VICMNode (VICMNode::Read): the key, owned, known, the id
// buy and remove send, the parent's key, the category, the level, two ints
// (m_x14: the cost, which no window shows; m_x18: the points spent it needs),
// the base stats it needs (STR..CHA), the name, the rank (m_xB8, unshown),
// the title (the inspect window's "Inspect: %S"), the text (its first page),
// the stats it modifies (slot, value), its abilities (the inspect window
// lists a 1 under "Adds Abilities" and a 0 under "Removes Abilities"; the
// requirements window lists the 0s as needed), and the masteries it needs.
func writeCMNode(w *buffer.Writer, n entity.CMNode) {
	w.Write7BitEncodedInt64(int64(n.ID))
	w.WriteByte(b2u8(n.Owned))
	w.WriteByte(b2u8(n.Known))
	w.Write7BitEncodedInt64(int64(n.ID))
	w.Write7BitEncodedInt64(int64(n.Parent))
	w.WriteByte(byte(n.Category))
	w.WriteByte(byte(min(max(n.Level, 0), 255)))
	w.Write7BitEncodedInt64(int64(n.Cost))
	w.Write7BitEncodedInt64(int64(n.Spent))
	for _, v := range n.MinStats {
		w.Write7BitEncodedInt64(int64(v))
	}
	writeWide(w, n.Name, cmNameMax)
	w.Write7BitEncodedInt64(int64(n.Rank))
	writeWide(w, n.Title, cmNameMax)
	writeWide(w, n.Text, cmTextMax)
	w.Write7BitEncodedInt64(int64(len(n.Mods)))
	for _, m := range n.Mods {
		w.WriteByte(byte(m.Slot))
		w.Write7BitEncodedInt64(int64(m.Value))
	}
	w.Write7BitEncodedInt64(int64(len(n.Abilities)))
	for _, a := range n.Abilities {
		writeWide(w, a.Text, cmLineMax)
		w.WriteByte(b2u8(a.Add))
	}
	w.Write7BitEncodedInt64(int64(len(n.Masteries)))
	for _, m := range n.Masteries {
		writeWide(w, m, cmLineMax)
	}
}

// A run of Recv05/Recv06 (a reset, a template: one a rank) carries the known
// flags in its last message alone (flagsLastOf). CLIENT's ReadFlags sets the flag
// of each entry it is given and touches no other, so an empty list changes
// nothing, and the last message's whole list leaves every flag as one each
// would have. Each list is 8 bytes an entry, 2,016 of a message's 2,023 with
// 252 masteries: a GM's 58-rank reset at 03:41:55 UTC 2026-11-09 was 116
// fragments, which went out at a fragment a tick ahead of everything queued
// after it (chat, a target's con), and is now 58 small messages and one of
// 2 KB.
func flagsLastOf(i, n int, list []entity.CMEntry) []entity.CMEntry {
	if i == n-1 {
		return list
	}
	return nil
}

// writeCMState is what Recv05 and Recv06 read after the points: the run
// speed (raw; CLIENT sets it), the 29 stats the masteries give and the 7
// m_bonus, each stat's cap less the highest (entity.Player.TrainerBonuses),
// zigzag, then the known flag of every rank listed (a raw count and raw (id,
// flag) pairs: ReadFlags).
func writeCMState(w *buffer.Writer, st entity.CMState, list []entity.CMEntry) {
	w.WriteUint32(math.Float32bits(st.Speed))
	for _, v := range st.Stats {
		w.Write7BitEncodedInt64(int64(v))
	}
	for _, v := range st.Bonuses {
		w.Write7BitEncodedInt64(int64(v))
	}
	w.WriteUint32(uint32(len(list)))
	for _, e := range list {
		w.WriteUint32(uint32(e.ID))
		w.WriteUint32(uint32(b2u8(e.Known)))
	}
}

// buy is a purchase (sub-op 2): Recv05 when bought (after the whole list
// again when its parent keys changed: listAgain), else the refusal in red and
// Recv02.
func (h *ClassMasteryHandler) buy(sess *session.Session, token uint32, id int) [][]byte {
	if h.gameWorld == nil {
		return nil
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	before := h.gameWorld.CMList(sess, h.cmKnowsOf(p))
	res := h.buyRank(sess, p, id)
	if res.Refusal != "" {
		SendErrorMessage(sess, res.Refusal)
		return nil
	}
	SendColoredChat(sess, fmt.Sprintf("You have bought %s for %d mastery points.", res.Rank.Name, res.Paid), 255, 255, 0)
	h.rankBought(sess, p, res)
	list := h.gameWorld.CMList(sess, h.cmKnowsOf(p))
	return append(h.listAgain(token, before, list), cmBoughtReply(token, res, list))
}

// buyRank is one purchase of rank id for the session's player, the window's
// (buy) and a run's (cmrun.go) alike: an older form's rank refused where the
// quality-of-life lock holds, then the World's purchase (its rules, its cost,
// the stats again: entity.World.BuyCM), kept in the character's rows. A
// refusal is logged and given back (res.Refusal), not said.
func (h *ClassMasteryHandler) buyRank(sess *session.Session, p *entity.Player, id int) entity.CMResult {
	if why := h.legacyRefusal(sess, id); why != "" {
		log.Printf("ClassMastery: %s buying %d refused: %s", p.Name, id, why)
		return entity.CMResult{Refusal: why}
	}
	res := h.gameWorld.BuyCM(sess, id, h.cmKnowsOf(p))
	if res.Refusal != "" {
		log.Printf("ClassMastery: %s buying %d refused: %s", p.Name, id, res.Refusal)
		return res
	}
	if h.store != nil {
		if err := h.store.BuyCM(p.CharServerID, database.OwnedCM{ID: id, Cost: res.Paid}, MasteryRow(res.Mastery)); err != nil {
			log.Printf("ClassMastery: %s's purchase of %s not kept: %v", p.Name, res.Rank.Name, err)
		}
	}
	return res
}

// rankBought is what a rank bought (buyRank) does to the book, the window's
// and a run's alike: the abilities it gives in, those it replaces out, and
// which of them it took kept (cmtaken.go).
func (h *ClassMasteryHandler) rankBought(sess *session.Session, p *entity.Player, res entity.CMResult) {
	gives, takes := res.Rank.BookChange()
	h.giveAbilities(sess, p, gives)
	_, took := h.takeAbilitiesIDs(sess, p.CharServerID, takes)
	h.noteTaken(p.CharServerID, []*entity.CMRank{res.Rank}, took) // cmtaken.go
}

// cmBoughtReply is Recv05 of a rank bought: the token, its id, the points after
// it, the masteries' stats and the known flags of list.
func cmBoughtReply(token uint32, res entity.CMResult, list []entity.CMEntry) []byte {
	return cmBig(func(w *buffer.Writer) {
		w.WriteByte(cmRespBought)
		w.WriteUint32(token)
		w.WriteUint32(uint32(res.Rank.ID))
		w.WriteUint32(uint32(res.Mastery.Points))
		w.WriteUint32(uint32(res.Mastery.Spent))
		writeCMState(w, res.State, list)
	})
}

// legacyRefusalLine is the refusal of an older form's rank where the
// quality-of-life lock holds (legacyforms.go).
const legacyRefusalLine = "Legacy forms are not offered to this character."

// legacyRefusal is why the session may not buy rank id, "" when it may: an
// older form's rank where the quality-of-life lock holds (legacyforms.go).
func (h *ClassMasteryHandler) legacyRefusal(sess *session.Session, id int) string {
	if h.legacyMastery == nil || QoLOnFor(sess) {
		return ""
	}
	if is, err := h.legacyMastery(id); err != nil {
		log.Printf("ClassMastery: is %d an older form's rank: %v", id, err)
	} else if is {
		return legacyRefusalLine
	}
	return ""
}

// listAgain is Recv08 with list, when list's parent keys are not before's (the
// keys the window sorted by: what it was last sent), else nothing. CLIENT
// keeps the keys of the list it opened with through a purchase or a removal
// (Recv05 and Recv06 bring the flags alone), and the keys of a master class's
// abilities change with the class's state (entity.World.cmListParentsLocked):
// one locked at the opening is listed in a chain, rank after rank, so when a
// purchase in the same window made it buyable (a racial bought, the points
// spent passing its 500) and it was bought, its first ability alone showed
// and the second only once the first was bought (the owner, 2026-11-11, of
// Transcendent: "it only unlocks the 2nd MCA if you buy the first one"). The
// list goes BEFORE the reply: ReadList ends the wait as Recv05 does, and the
// window sorts again (SelectCategory) at the first frame with no wait, which
// then has the new list whether or not the reply came in the same frame; the
// reply after it only sets the flags and the stats. The list is read whole
// (its pool made anew), so it never goes after the window has sorted the old
// one: the window keeps pointers into it.
func (h *ClassMasteryHandler) listAgain(token uint32, before, list []entity.CMEntry) [][]byte {
	if sameParents(before, list) {
		return nil
	}
	return [][]byte{cmListReply(token, list)}
}

// sameParents is whether a and b list the same ranks, in order, under the
// same parent keys.
func sameParents(a, b []entity.CMEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Parent != b[i].Parent {
			return false
		}
	}
	return true
}

// A removal is asked a second time (jib board #1564, jibrish 2026-12-10: "We'll
// add a second confirmation before a CM is removed"): the window's own confirm
// says nothing of the points, and a removed rank gives none back (refunds
// could be used to respec in the wild and reset cooldowns), so players took
// one off expecting them. The window's removal (sub-op 3) is answered Recv02,
// which ends its wait and changes nothing, then a question box (0x0034, as
// /mastery's run asks) names the rank and says its points are not refunded;
// its Yes removes it (remove: the window's replies, token 0, as a template's
// removals are told), any other answer keeps it. A removal the rules refuse is
// refused at once, as before, with no box.

// cmRemoveBoxMark marks a removal's question's id (boxmarks_test.go).
const cmRemoveBoxMark = 0x7C000000

// A removal's words (ours). A question holds 127 characters, an answer 63.
const (
	cmRemoveAsk      = "Remove %s? Its %d mastery points will NOT be refunded: they are gone, to be earned again."
	cmRemoveAskShort = "Remove this mastery? Its %d mastery points will NOT be refunded: they are gone, to be earned again."
	cmRemoveYes      = "Yes, remove it"
	cmRemoveNo       = "No, keep it"
	cmRemoveKept     = "%s kept: nothing removed."
)

// cmRemoveAsked is a removal asked and not yet answered: its box and rank.
type cmRemoveAsked struct {
	box uint32
	id  int
}

// askRemove is the window's removal (sub-op 3): refused at once by the rules
// (RemoveCM's, entity.CMRemoval), else asked in a question box. The window's
// wait is ended by Recv02 (HandleClassMastery: no reply); the box goes after
// it, sent by the func it returns.
func (h *ClassMasteryHandler) askRemove(sess *session.Session, id int) func() {
	nothing := func() {}
	if h.gameWorld == nil {
		return nothing
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil {
		return nothing
	}
	res := h.gameWorld.CMRemoval(sess, id)
	if res.Refusal != "" {
		log.Printf("ClassMastery: %s removing %d refused: %s", p.Name, id, res.Refusal)
		SendErrorMessage(sess, res.Refusal)
		return nothing
	}
	name := fmt.Sprintf("mastery %d", id)
	if res.Rank != nil {
		name = res.Rank.Name
	}
	q := fmt.Sprintf(cmRemoveAsk, name, res.Paid)
	if utf8.RuneCountInString(q) > questAskChars {
		q = fmt.Sprintf(cmRemoveAskShort, res.Paid)
	}
	h.runMu.Lock()
	h.runSeq++
	box := cmRemoveBoxMark | (h.runSeq & 0xFFFFFF)
	if h.removals == nil {
		h.removals = map[uint32]cmRemoveAsked{}
	}
	h.removals[p.CharServerID] = cmRemoveAsked{box: box, id: id}
	h.runMu.Unlock()
	log.Printf("ClassMastery: %s asked to confirm removing %s (%d points not refunded)", p.Name, name, res.Paid)
	return func() { SendQuestPopupMulti(sess, box, q, []string{cmRemoveYes, cmRemoveNo}) }
}

// IsCMRemoveBox reports a removal's box id.
func IsCMRemoveBox(id uint32) bool { return id&0xFF000000 == cmRemoveBoxMark }

// AnswerRemove is HandleDialogueOption's for a removal's box: its Yes removes
// the rank (remove), any other answer keeps it. It reports whether the box was
// a removal's; an old one does nothing.
func (h *ClassMasteryHandler) AnswerRemove(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if !IsCMRemoveBox(box) {
		return false
	}
	if h == nil || p == nil || h.gameWorld == nil {
		return true
	}
	h.runMu.Lock()
	a, ok := h.removals[p.CharServerID]
	if ok && a.box == box {
		delete(h.removals, p.CharServerID)
	}
	h.runMu.Unlock()
	if !ok || a.box != box {
		return true
	}
	if option != 0 {
		name := fmt.Sprintf("Mastery %d", a.id)
		if r := h.gameWorld.CMRankByID(a.id); r != nil {
			name = r.Name
		}
		SendClientMessage(sess, fmt.Sprintf(cmRemoveKept, name))
		return true
	}
	for _, r := range h.remove(sess, 0, a.id) {
		queueReliable(sess, protocol.OpcodeClassMasteryServer, r)
	}
	return true
}

// remove is a removal once confirmed (AnswerRemove): Recv06 and the points
// (Recv03, which Recv06 does not carry: the spent ones fewer, the unspent as
// they were, as a removal gives nothing back, so CLIENT announces no points
// earned) when removed, else the refusal in red (a rank another bought since
// the question needs) and nothing.
func (h *ClassMasteryHandler) remove(sess *session.Session, token uint32, id int) [][]byte {
	if h.gameWorld == nil {
		return nil
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	before := h.gameWorld.CMList(sess, h.cmKnowsOf(p))
	res := h.gameWorld.RemoveCM(sess, id)
	if res.Refusal != "" {
		log.Printf("ClassMastery: %s removing %d refused: %s", p.Name, id, res.Refusal)
		SendErrorMessage(sess, res.Refusal)
		return nil
	}
	if h.store != nil {
		if err := h.store.RemoveCMs(p.CharServerID, res.Removed, MasteryRow(res.Mastery)); err != nil {
			log.Printf("ClassMastery: %s's removal of %d not kept: %v", p.Name, id, err)
		}
	}
	name := fmt.Sprintf("mastery %d", id)
	if res.Rank != nil {
		name = res.Rank.Name
		h.takeAbilities(sess, p, res.TakeOut) // what the ranks kept give or replace stays (entity's cmRemovalBookLocked)
		// what it replaced, back as far as it took it (cmtaken.go)
		h.giveAbilities(sess, p, h.heldBack(p.CharServerID, res.Removed, res.GiveBack))
	}
	SendColoredChat(sess, fmt.Sprintf("You have removed %s: its %d mastery points are gone, to be earned again.", name, res.Paid), 255, 255, 0)
	list := h.gameWorld.CMList(sess, h.cmKnowsOf(p))
	removed := cmBig(func(w *buffer.Writer) {
		w.WriteByte(cmRespRemoved)
		w.WriteUint32(token)
		w.WriteUint32(uint32(id))
		writeCMState(w, res.State, list)
	})
	return append(h.listAgain(token, before, list), removed, cmPoints(res.Mastery))
}

// cmPoints is Recv03: the points unspent and spent (entity.SendMasteryPoints'
// message).
func cmPoints(m entity.Mastery) []byte {
	return build(protocol.OpcodeClassMasteryServer, 2+9, func(w *buffer.Writer) {
		w.WriteByte(cmRespPoints)
		w.WriteUint32(uint32(m.Points))
		w.WriteUint32(uint32(m.Spent))
	})
}

// giveAbilities puts a mastery's abilities in the book, live (0x00B3, "You
// have gained a new ability.", as a scribed scroll's), those it holds already
// or whose spell was not found left.
func (h *ClassMasteryHandler) giveAbilities(sess *session.Session, p *entity.Player, abilities []entity.CMAbility) {
	h.giveAbilitiesTo(sess, p.CharServerID, p.Name, abilities)
}

// giveAbilitiesTo is giveAbilities for a character by its serverid, told to
// its client when sess is not nil (else kept for its next login).
func (h *ClassMasteryHandler) giveAbilitiesTo(sess *session.Session, serverID uint32, name string, abilities []entity.CMAbility) {
	if h.book == nil {
		return
	}
	defer lockBook(serverID)() // booklock.go: one change to a book at a time
	for _, a := range abilities {
		if a.SpellID <= 0 {
			continue
		}
		book, err := h.book.GetCharacterSpells(serverID)
		if err != nil {
			return
		}
		known := false
		for _, e := range book {
			if e.Pattern.SpellID == a.SpellID {
				known = true
				break
			}
		}
		if known {
			continue
		}
		if displayRun(book, 1) >= 252 { // the book's display indices end at 252
			if sess != nil {
				SendErrorMessage(sess, fmt.Sprintf("Your spell book is full: %s was not added.", a.Name))
			}
			return
		}
		if err := h.book.AddSpell(serverID, a.SpellID, displayRun(book, 1)); err != nil {
			log.Printf("ClassMastery: %s's %s not added: %v", name, a.Name, err)
			continue
		}
		if sess == nil {
			continue
		}
		if book, err = h.book.GetCharacterSpells(serverID); err == nil {
			for i := range book {
				if book[i].Pattern.SpellID == a.SpellID {
					SendAbilityAdd(sess, 0, true, &book[i])
					if h.gameWorld != nil { // its lockout (a shared recast too) shown on its new button
						h.gameWorld.BookLockoutsMoved(sess, nil, map[int]int{a.SpellID: book[i].AddedOrder}, time.Now())
					}
					break
				}
			}
		}
	}
}

// takeAbilities takes a mastery's replaced abilities out of the book (takeAbilitiesFrom).
func (h *ClassMasteryHandler) takeAbilities(sess *session.Session, p *entity.Player, abilities []entity.CMAbility) {
	h.takeAbilitiesFrom(sess, p.CharServerID, abilities)
}

// takeAbilitiesFrom takes abilities out of a character's book, and when sess
// is not nil out of its client's at once (0x00B8 by the display index the
// book gave it); one the book holds at an index of 252 or more (no index of
// its own) the client shows gone at the next login, as it says.
func (h *ClassMasteryHandler) takeAbilitiesFrom(sess *session.Session, serverID uint32, abilities []entity.CMAbility) []string {
	gone, _ := h.takeAbilitiesIDs(sess, serverID, abilities)
	return gone
}

// takeAbilitiesIDs is takeAbilitiesFrom, also giving the ids of the spells it took (those
// the book held). An ability with stand-ins (remove_spells "a|b": entity.CMAbility.Alts) is
// taken in whichever of its spells the book holds: a rank whose requirement an Ascended spell
// meets in its base's place takes that one out as it would the base (Warlock's Wiggling
// Fingers and the Ascended Fingers, the owner's ruling of 2026-12-02: "ascended can upgrade to
// wiggling"), and noteTaken keeps which, so the rank's removal gives back what was used.
func (h *ClassMasteryHandler) takeAbilitiesIDs(sess *session.Session, serverID uint32, abilities []entity.CMAbility) ([]string, []int) {
	if h.store == nil {
		return nil, nil
	}
	defer lockBook(serverID)() // booklock.go: one change to a book at a time
	index := map[int]int{}     // spell -> display index, the book's before the change
	if h.book != nil {
		if book, err := h.book.GetCharacterSpells(serverID); err == nil {
			for _, e := range book {
				index[e.Pattern.SpellID] = e.AddedOrder
			}
		}
	}
	var gone, later []string
	var ids []int
	for _, a := range abilities {
		if a.SpellID <= 0 {
			continue
		}
		named := false // its name once, whichever of its spells went
		for _, id := range append([]int{a.SpellID}, a.Alts...) {
			if id <= 0 {
				continue
			}
			ok, err := h.store.RemoveSpellFromBook(serverID, id)
			if err != nil {
				log.Printf("ClassMastery: character %d's %s (spell %d) not taken out: %v", serverID, a.Name, id, err)
				continue
			}
			if !ok {
				continue
			}
			if !named {
				gone = append(gone, a.Name)
			}
			ids = append(ids, id)
			if i, known := index[id]; sess != nil && known && i < 252 {
				SendAbilityRemove(sess, i)
			} else if !named {
				later = append(later, a.Name)
			}
			named = true
		}
	}
	if sess != nil && len(later) > 0 {
		SendColoredChat(sess, strings.Join(later, ", ")+" will be gone from your book at your next login.", 255, 255, 0)
	}
	if sess != nil && h.gameWorld != nil { // their lockouts kept, shown on nothing (entity/bookchange.go)
		h.gameWorld.BookLockoutsMoved(sess, ids, nil, time.Now())
	}
	return gone, ids
}

// setShare keeps the player's share of experience going to mastery points
// (CLIENT clamps it to 0-100 before sending, and so does this): the share
// now.
func (h *ClassMasteryHandler) setShare(sess *session.Session, pct int) int {
	pct = max(0, min(100, pct))
	if h.gameWorld == nil {
		return pct
	}
	m, ok := h.gameWorld.SetMasteryPercent(sess, pct)
	if !ok {
		return pct
	}
	if p := h.gameWorld.SessionPlayer(sess); p != nil && h.store != nil {
		if err := h.store.SaveMastery(p.CharServerID, MasteryRow(m)); err != nil {
			log.Printf("ClassMastery: %s's share of %d%% not kept: %v", p.Name, m.Percent, err)
		}
	}
	log.Printf("ClassMastery: %s gives %d%% of experience to masteries", sess.RemoteAddr(), m.Percent)
	// the bar now: at 100% (or the cap) the way to the next mastery point, else
	// the level's (entity.Player.BarXP; petition 1271)
	if level, bar, ok := h.gameWorld.LevelBar(sess); ok {
		SendGrantXP(sess, level, int64(bar))
	}
	return m.Percent
}

// MasteryRow is a player's mastery points as charmastery keeps them.
func MasteryRow(m entity.Mastery) database.MasteryRow {
	return database.MasteryRow{Points: m.Points, Spent: m.Spent, Percent: m.Percent, XP: m.XP}
}

// PlayerMastery is a charmastery row as the player holds it.
func PlayerMastery(r database.MasteryRow) entity.Mastery {
	return entity.Mastery{Points: r.Points, Spent: r.Spent, Percent: r.Percent, XP: r.XP}
}

// GMLines is #cm: the masteries of the player the GM targets, else the GM's
// own, with their points and what they give.
func (h *ClassMasteryHandler) GMLines(sess *session.Session, objectID uint32) []string {
	if h.gameWorld == nil {
		return []string{"#cm: no world"}
	}
	who := h.gameWorld.CMSubject(sess, objectID)
	lines := h.gameWorld.CMLines(who)
	if len(lines) == 0 {
		return []string{"#cm: not in the world"}
	}
	return append(lines, h.gameWorld.CMSummary())
}

// MasteryResetText is what a character whose masteries were reset is told:
// SOE's live CLIENT's word 1885, which no code of that client shows (its
// server sent it as a line).
const MasteryResetText = "Your Mastery points have been reset"

// GMReset is #cmreset: every mastery of the player the GM targets (else the
// GM's own) taken away and what they cost given back (ResetOnline). What is
// said to the GM.
func (h *ClassMasteryHandler) GMReset(sess *session.Session, objectID uint32) string {
	if h.gameWorld == nil {
		return "#cmreset: no world"
	}
	return h.ResetOnline(h.gameWorld.CMSubject(sess, objectID))
}

// cmReset is what a mastery reset of a character in the world did
// (resetMasteries).
type cmReset struct {
	name    string         // the player's
	ranks   int            // the ranks taken away
	points  int            // the points given back
	mastery entity.Mastery // its points after
	refusal string         // why nothing was done: no world, not in it
	notKept error          // done in the game, not kept in its rows
}

// ResetOnline takes every mastery of the player of session who away and gives
// back what they cost, takes out the abilities they added and gives back
// those they replaced, keeps it, and tells its client as the disc's reads a
// removal: Recv06 a rank (0x1402 sub-op 6, the stats the masteries left), then
// the points (sub-op 3: CLIENT tells of the points come back), and the line
// MasteryResetText. What is said to the GM.
func (h *ClassMasteryHandler) ResetOnline(who *session.Session) string {
	r := h.resetMasteries(who)
	switch {
	case r.refusal != "":
		return "Mastery reset: " + r.refusal
	case r.ranks == 0:
		return fmt.Sprintf("%s has no masteries: %s", r.name, entity.MasteryLine(r.mastery))
	case r.notKept != nil:
		return fmt.Sprintf("%s's masteries were reset but not kept: %v", r.name, r.notKept)
	}
	return fmt.Sprintf("%s: %d masteries taken away, %d points back: %s", r.name, r.ranks, r.points, entity.MasteryLine(r.mastery))
}

// resetMasteries is ResetOnline's work, for the GM's commands and a
// rehabilitator's reset (rehab.go) alike: what it did.
func (h *ClassMasteryHandler) resetMasteries(who *session.Session) cmReset {
	if h.gameWorld == nil {
		return cmReset{refusal: "no world"}
	}
	p := h.gameWorld.SessionPlayer(who)
	if p == nil {
		return cmReset{refusal: "not in the world"}
	}
	res := h.gameWorld.ResetCMs(who)
	if res.Refusal != "" {
		return cmReset{name: p.Name, refusal: res.Refusal}
	}
	out := cmReset{name: p.Name, ranks: len(res.Removed), points: res.Paid, mastery: res.Mastery}
	if len(res.Removed) == 0 && res.Paid == 0 {
		return out
	}
	// (no rank but points back: those spent on no rank held, kept and sent
	// all the same; Heirloom petition 4101's second report)
	if err := h.keepRemoved(who, p, res); err != nil {
		log.Printf("GM: the mastery reset of '%s' not kept: %v", p.Name, err)
		out.notKept = err
		return out
	}
	SendColoredChat(who, MasteryResetText, 255, 255, 0)
	log.Printf("GM: masteries of '%s' reset, %d ranks, %d points back (%s)", p.Name, len(res.Removed), res.Paid, entity.MasteryLine(res.Mastery))
	return out
}

// keepRemoved keeps ranks the game took from the player of session who and
// gave back what they cost (res: a reset's, or the ranks a training reset
// left without their stats, entity.TakeBackTraining), and tells its client as
// the disc's reads a removal: their rows gone and the points kept, the
// abilities they added out of the book and those they replaced back, Recv06 a
// rank (0x1402 sub-op 6, the stats the masteries left), then the points
// (sub-op 3). The error is the rows not kept (nothing else done then).
func (h *ClassMasteryHandler) keepRemoved(who *session.Session, p *entity.Player, res entity.CMResult) error {
	if h.store != nil {
		if err := h.store.RemoveCMs(p.CharServerID, res.Removed, MasteryRow(res.Mastery)); err != nil {
			return err
		}
	}
	list := h.gameWorld.CMList(who, h.cmKnowsOf(p))
	gone, back := entity.CMRemovalBook(h.ranksOf(res.Removed), nil) // the ranks as one (entity.CMRemovalBook)
	h.takeAbilities(who, p, gone)
	h.giveAbilities(who, p, h.heldBack(p.CharServerID, res.Removed, back)) // cmtaken.go
	for i, id := range res.Removed {
		flags := flagsLastOf(i, len(res.Removed), list)
		queueReliable(who, protocol.OpcodeClassMasteryServer, cmBig(func(w *buffer.Writer) {
			w.WriteByte(cmRespRemoved)
			w.WriteUint32(0)
			w.WriteUint32(uint32(id))
			writeCMState(w, res.State, flags)
		}))
	}
	queueReliable(who, protocol.OpcodeClassMasteryServer, cmPoints(res.Mastery))
	return nil
}

// ranksOf is the catalog's ranks of the ids (one it lacks left out).
func (h *ClassMasteryHandler) ranksOf(ids []int) []*entity.CMRank {
	var out []*entity.CMRank
	for _, id := range ids {
		if r := h.gameWorld.CMRankByID(id); r != nil {
			out = append(out, r)
		}
	}
	return out
}

// cmLoader reads a character's mastery points and ranks off its rows
// (database.SQLiteCharacterStore): a reset of a character out of the world.
type cmLoader interface {
	LoadMastery(serverID uint32) (database.MasteryRow, error)
	LoadOwnedCMs(serverID uint32) ([]database.OwnedCM, error)
}

// ResetOffline is ResetOnline for a character out of the world, on its rows
// alone: its ranks (charcms) gone, what they cost back in charmastery, the
// abilities they added out of its book and those they replaced back, all of
// it there at its next login. What is said to the GM.
func (h *ClassMasteryHandler) ResetOffline(serverID uint32, name string) string {
	l, ok := h.store.(cmLoader)
	if h.store == nil || !ok {
		return "Mastery reset: this server keeps no masteries"
	}
	m, err := l.LoadMastery(serverID)
	if err != nil {
		return fmt.Sprintf("Mastery reset of %s: %v", name, err)
	}
	owned, err := l.LoadOwnedCMs(serverID)
	if err != nil {
		return fmt.Sprintf("Mastery reset of %s: %v", name, err)
	}
	if len(owned) == 0 && m.Spent <= 0 {
		return fmt.Sprintf("%s has no masteries: %s", name, entity.MasteryLine(PlayerMastery(m)))
	}
	var ids []int
	back := 0
	for _, o := range owned {
		ids = append(ids, o.ID)
		back += o.Cost
	}
	// points spent on no rank held come back too (as ResetCMs; petition 4101)
	back = max(back, m.Spent)
	m.Points += back
	m.Spent = 0
	if err := h.store.RemoveCMs(serverID, ids, m); err != nil {
		log.Printf("GM: the mastery reset of '%s' (offline) not kept: %v", name, err)
		return fmt.Sprintf("%s's masteries not reset: %v", name, err)
	}
	if h.gameWorld != nil {
		out, back := entity.CMRemovalBook(h.ranksOf(ids), nil) // the ranks as one (entity.CMRemovalBook)
		h.takeAbilitiesFrom(nil, serverID, out)
		h.giveAbilitiesTo(nil, serverID, name, h.heldBack(serverID, ids, back)) // cmtaken.go
	}
	log.Printf("GM: masteries of '%s' (offline) reset, %d ranks, %d points back (%s)", name, len(ids), back, entity.MasteryLine(PlayerMastery(m)))
	return fmt.Sprintf("%s (not in the world: at the next login): %d masteries taken away, %d points back: %s",
		name, len(ids), back, entity.MasteryLine(PlayerMastery(m)))
}

// RemoveAbility takes the ability text names (its spell id, or its name: one
// the book holds of that name, else the only one whose name begins so) out of
// a character's book, and out of its client's at once when sess is not nil.
// What is said to the GM, and whether it was taken.
func (h *ClassMasteryHandler) RemoveAbility(sess *session.Session, serverID uint32, name, text string) (string, bool) {
	if h.book == nil || h.store == nil {
		return "Remove ability: this server keeps no spell books", false
	}
	book, err := h.book.GetCharacterSpells(serverID)
	if err != nil {
		return fmt.Sprintf("Remove ability: %s's book: %v", name, err), false
	}
	e, why := findAbility(book, text)
	if e == nil {
		return fmt.Sprintf("%s: %s", name, why), false
	}
	spell := e.Pattern.SpellName
	if spell == "" {
		spell = fmt.Sprintf("spell %d", e.Pattern.SpellID)
	}
	gone := h.takeAbilitiesFrom(sess, serverID, []entity.CMAbility{{Name: spell, SpellID: e.Pattern.SpellID}})
	if len(gone) == 0 {
		return fmt.Sprintf("%s's %s was not taken out", name, spell), false
	}
	log.Printf("GM: %s (%d) taken out of %s's book", spell, e.Pattern.SpellID, name)
	if sess == nil {
		return fmt.Sprintf("%s (%d) taken out of %s's book (not in the world: gone at the next login)", spell, e.Pattern.SpellID, name), true
	}
	return fmt.Sprintf("%s (%d) taken out of %s's book", spell, e.Pattern.SpellID, name), true
}

// findAbility is the book's entry text names: its spell id, its name (any
// case), else the only entry whose name begins with it; nil and why when none
// or several are.
func findAbility(book []database.CharSpellEntry, text string) (*database.CharSpellEntry, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, "no ability named"
	}
	if id, err := strconv.Atoi(text); err == nil {
		for i := range book {
			if book[i].Pattern.SpellID == id {
				return &book[i], ""
			}
		}
	}
	for i := range book {
		if strings.EqualFold(book[i].Pattern.SpellName, text) {
			return &book[i], ""
		}
	}
	var begins []int
	for i := range book {
		if strings.HasPrefix(strings.ToLower(book[i].Pattern.SpellName), strings.ToLower(text)) {
			begins = append(begins, i)
		}
	}
	switch len(begins) {
	case 1:
		return &book[begins[0]], ""
	case 0:
		return nil, fmt.Sprintf("no ability %q in the book", text)
	}
	var names []string
	for _, i := range begins {
		names = append(names, book[i].Pattern.SpellName)
	}
	sort.Strings(names)
	if len(names) > 8 {
		names = append(names[:8], "...")
	}
	return nil, fmt.Sprintf("%q is several abilities: %s", text, strings.Join(names, ", "))
}
