package entity

import (
	"fmt"
	"strings"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Training points (eqoa.fandom.com's Formulas, "TPs per Level": 1-14 3 a
// level, 15-29 5, 30-44 9, 45-60 14), read as the points a level gives when
// it is LEFT: going from level l to l+1 gives l's bracket's, so reaching 2 to
// 15 gives 3 each, 16 to 30 5, 31 to 45 9, 46 to 60 14. SOE's live server
// agrees with that reading better than with "reaching level l gives l's":
// Corsten (level 60) and Lostologist (45), with no point unspent, have base
// stats 465 and 256 over their creation (60 a stat, the race's and class's
// bonuses, the 20 points the create screen gives); left, 462 and 252;
// reached, 473 and 263. A character also has the create screen's 20.

// CreationTrainingPoints are the points the create screen gives (characters'
// totalTP starts there).
const CreationTrainingPoints = 20

// TrainingPerLevel is what leaving level l gives.
func TrainingPerLevel(l int) int {
	switch {
	case l < 1 || l >= 60:
		return 0
	case l <= 14:
		return 3
	case l <= 29:
		return 5
	case l <= 44:
		return 9
	}
	return 14
}

// TrainingAtTop is what reaching level 60 gives over leaving 59 (the owner,
// 2026-11-21, from the guide audit): the brackets left 462 at 60 where the
// GameFAQs walkthrough's "485 Training Points ... from your character's
// creation to the moment you hit level 60" and Corsten's 465 over creation
// both say 465 (+ the create screen's 20).
const TrainingAtTop = 3

// TrainingPointsDue is every training point a character of that level has
// been given: the create screen's, each level's below it, and level 60's own.
func TrainingPointsDue(level int) int {
	n := CreationTrainingPoints
	for l := 1; l < min(level, 60); l++ {
		n += TrainingPerLevel(l)
	}
	if level >= 60 {
		n += TrainingAtTop
	}
	return n
}

// TopUpTraining is a character's training points made up to what its level
// is due, never twice for the same levels: total is every point it has been
// given (a lower level keeps what it had; a row holding none counts as having
// had the create screen's), unused the ones not spent. It gives the new
// unused and total and how many were given.
func TopUpTraining(level, unused, total int) (int, int, int) {
	have := max(total, CreationTrainingPoints)
	give := max(0, TrainingPointsDue(level)-have)
	return unused + give, have + give, give
}

// TopUpTrainingBonus is TopUpTraining for a character holding bonus points:
// training points an item gave it past its levels' (Player.BonusTP, table
// charbonustp; petition 1471's Tome of Heroic Training). They are in its
// total and no level's due, so the levels are made up as though it had none
// and the bonus stays on top: without this a level left after the gift gave
// that many fewer (the total already "held" them), and the gift was lost.
func TopUpTrainingBonus(level, unused, total, bonus int) (int, int, int) {
	bonus = max(bonus, 0)
	unused, total, give := TopUpTraining(level, unused, total-bonus)
	return unused, total + bonus, give
}

// TopUpTrainingPoints makes the player's training points up to its level's
// (TopUpTrainingBonus): how many were given.
func (p *Player) TopUpTrainingPoints() int {
	var give int
	p.UnusedTP, p.TotalTP, give = TopUpTrainingBonus(p.Level, p.UnusedTP, p.TotalTP, p.BonusTP)
	return give
}

// TrainingRoom is how many more training points the player's stats can take:
// what each of the seven bases has left under its cap (StatCaps: the level's
// and what its masteries raise it by). It is the cap on unspent training
// points this server knows: CLIENT has none (its m_p40 is a whole int, read
// zigzag, and its trainer prints it with %d) and neither had the server, but
// a point past what the stats can take can never be spent (FitTraining holds
// it back), so a gift that would pass it is refused (trainingGiftRefusal).
func (p *Player) TrainingRoom() int {
	base := [7]int{p.BaseStr, p.BaseSta, p.BaseAgi, p.BaseDex, p.BaseWis, p.BaseInt, p.BaseCha}
	room := 0
	for i, c := range p.StatCaps() {
		room += max(c-base[i], 0)
	}
	return room
}

// TrainingFullLine refuses an item's training points where its user's stats
// could not take them (ours): the item, how many it gives, how many the user
// holds unspent and how many its stats can still take.
const TrainingFullLine = "%s is kept: its %d training points would be more than your stats can still take (%d unspent, room for %d)."

// trainingGiftRefusal is why p may not be given gift training points by item,
// "" when it may (or none are given): with them its unspent points would pass
// TrainingRoom.
func trainingGiftRefusal(p *Player, gift int, item string) string {
	if gift <= 0 {
		return ""
	}
	if room := p.TrainingRoom(); p.UnusedTP+gift > room {
		return fmt.Sprintf(TrainingFullLine, strings.TrimSpace(item), gift, p.UnusedTP, room)
	}
	return ""
}

// giveBonusTraining gives the player n training points past its levels': unspent,
// in its total, and counted as no level's (BonusTP).
func (p *Player) giveBonusTraining(n int) {
	if n <= 0 {
		return
	}
	p.UnusedTP += n
	p.TotalTP += n
	p.BonusTP += n
}

// RestoreBonusTraining gives sess's player the bonus training points its row
// keeps (charbonustp), at the login.
func (w *World) RestoreBonusTraining(sess *session.Session, bonus int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.sessionPlayerLocked(sess); p != nil {
		p.BonusTP = max(bonus, 0)
	}
}

// LiveBonusTraining is a live player's unspent and total training points and
// how many of the total no level gave, for a save; false when it is not in the
// world.
func (w *World) LiveBonusTraining(id EntityID) (unused, total, bonus int, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p, found := w.Players[id]
	if !found {
		return 0, 0, 0, false
	}
	return p.UnusedTP, p.TotalTP, p.BonusTP, true
}

// SendTrainingPoints is 0x0036: a byte (1: sound 7) and the unspent training
// points (VIPlayer m_p40, the trainer's to spend), zigzag. CLIENT says "You
// have received more training points!" (word 625) when they rise.
func SendTrainingPoints(sess *session.Session, unused int) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeTrainingPoints)
	w := buffer.NewWriter(msg.Span())
	w.WriteUint16(uint16(protocol.OpcodeTrainingPoints))
	w.WriteByte(1)
	w.Write7BitEncodedInt64(int64(unused))
	msg.SetSize(w.Position())
	sess.Queue().AddWithSequence(msg)
}

// LiveTrainingPoints is a live player's unspent and total training points,
// for a save; false when it is not in the world.
func (w *World) LiveTrainingPoints(id EntityID) (unused, total int, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p, found := w.Players[id]
	if !found {
		return 0, 0, false
	}
	return p.UnusedTP, p.TotalTP, true
}

// TakeBackTraining undoes the training of an online character (a GM's
// training reset, handlers/gmresets.go, and a rehabilitator's): each stat's
// base lowered by the points it had taken (spent, STR..CHA, as the character's
// tp columns held them: its base is its race's and class's plus those), never
// below its race's and class's (what its next login makes of the columns at 0,
// should a hand's edit of them have left the game's base behind), the points
// added to its unspent ones, the masteries the base left no longer holds up
// taken away and what they cost given back (statlapse.go: lapsed, nothing for
// none; the caller keeps them and tells the client), the stats, maxima, hit
// points and power worked out again and the stat channel sent again. It gives
// the unspent points before and after and the total; false when the character
// is not in the world.
func (w *World) TakeBackTraining(serverID uint32, spent [7]int) (before, after, total int, lapsed CMResult, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.playerByCharacterLocked(serverID)
	if p == nil {
		return 0, 0, 0, CMResult{}, false
	}
	base := trainingTakenBase(p, spent)
	lapses := w.trainingLapsesLocked(p, base) // on the base before it is lowered
	p.BaseStr, p.BaseSta, p.BaseAgi, p.BaseDex, p.BaseWis, p.BaseInt, p.BaseCha =
		base[0], base[1], base[2], base[3], base[4], base[5], base[6]
	refund := 0
	for _, v := range spent {
		refund += v
	}
	before = p.UnusedTP
	p.UnusedTP += refund
	p.TotalTP = max(p.TotalTP, p.UnusedTP)
	lapsed = w.takeLapsedCMsLocked(p, lapses)
	p.RecalcStats(false)
	p.StatsDirty = true
	return before, p.UnusedTP, p.TotalTP, lapsed, true
}
