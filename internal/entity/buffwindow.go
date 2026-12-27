package entity

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"strconv"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// buffwindow.go — the buff window (a GM's petition 1761, 2026-11-12: "Give the
// buff window 2 horizontal bars for buffs on the player, and a third for buffs on their
// pet. Allow someone to mouse click off their buffs, and add a way for console to navigate
// to the buff bar and then use arrow keys to click off buffs, or check their name and
// remaining duration").
//
// CLIENT's effects window (VIWndInfluence) is channel 0x43: at most MaxEffects icons and
// names, no time left, and no way to take one off. A client that draws its own window
// (eqoa-rust-client-vanilla's `buffwnd`) answers the offer (protocol.OpcodeBuffWindow,
// handlers/buffwindow.go) and from then on, every buffWindowTicks, is sent the set
// (OpcodeBuffWindowData) when it changed: each of the player's effects that has a name and
// has not run out, in the order they went on (more than channel 0x43's eight: an effect past
// the eighth lands with no slot there, cast.go), then each slot of channel 0x43 no effect
// backs (a GM's #effect), then the pet's (petEffectSetLocked's), each with its time left,
// its name and whether the player may take it off. A removal (OpcodeBuffRemove,
// RemoveBuff) takes off a beneficial effect (beneficialEffect: what a creature's strip
// takes, a buff with its price, the Tester Pro's too) or the towns' Boon, as its time
// running out would, and never a harmful one or a slot no effect backs. A PS2 never answers,
// and is sent nothing: its window is channel 0x43's, as it was.

// BuffWindowPlayerMost and BuffWindowPetMost are the most of the player's and of its pet's
// effects a set carries: two rows of eight and one of eight, the client's window.
const (
	BuffWindowPlayerMost = 16
	BuffWindowPetMost    = 8
)

// buffWindowTicks is how often the system looks: half a second, as the pet's effects'.
const buffWindowTicks = 5

// Whose a buff window's line is.
const (
	BuffOnPlayer = 0
	BuffOnPet    = 1
)

// buffNoEnd is a line's time left when it has no end the server keeps (a #effect slot).
const buffNoEnd = math.MaxUint32

// noEndShown is the time left past which a line is shown with no end (buffNoEnd): a
// were form's, until dropped.
const noEndShown = 365 * 24 * time.Hour

// BuffWindowLine is one line of the set.
type BuffWindowLine struct {
	Whose     uint8
	Removable bool
	// ID is the effect's spell id, what a removal names (with Icon); 0 for a slot no
	// effect backs
	ID     uint32
	Icon   uint32
	LeftMS uint32
	Name   string
	// Stacks is a count the window draws on the icon (ActiveEffect.Stacks), 0
	// for none; at most BuffWindowStacksMost
	Stacks uint8
}

// BuffWindowStacksMost is the most stacks a line carries: flags' bits 1-7.
const BuffWindowStacksMost = 127

// SetBuffWindow makes sess's player's client be sent its buff window's set (on) or stop
// (off); on, the set goes out at the next pass whatever was sent before. False when sess
// has no player.
func (w *World) SetBuffWindow(sess *session.Session, on bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	p.BuffWindow = on
	p.buffWindowSent, p.buffWindowDue = "", on
	return true
}

// buffWindowSetLocked is p's set at now (the file's doc). Must be called with the lock
// held.
func (w *World) buffWindowSetLocked(p *Player, now time.Time) []BuffWindowLine {
	var out []BuffWindowLine
	left := func(e *ActiveEffect) uint32 {
		if e.Until.Sub(now) > noEndShown { // a were form's (illusion.go wereFormLasts)
			return buffNoEnd
		}
		return uint32(max(0, min(e.Until.Sub(now).Milliseconds(), buffNoEnd-1)))
	}
	backed := make([]bool, len(p.Buffs))
	mine := 0
	for _, e := range p.Effects {
		if e.Name == "" || !now.Before(e.Until) {
			continue
		}
		for j, b := range p.Buffs {
			if !backed[j] && b.Name == e.Name && b.Icon == e.Icon {
				backed[j] = true
				break
			}
		}
		if mine == BuffWindowPlayerMost && !pinnedEffect(e.SpellID) {
			continue
		}
		line := BuffWindowLine{Whose: BuffOnPlayer, Removable: bearerMayRemove(e), ID: uint32(e.SpellID), Icon: e.Icon, LeftMS: left(e), Name: petEffectName(e.Name),
			Stacks: uint8(min(max(e.Stacks, 0), BuffWindowStacksMost))}
		if mine == BuffWindowPlayerMost {
			// over the last line that is not pinned too
			for k := mine - 1; k >= 0; k-- {
				if !pinnedEffect(int(int32(out[k].ID))) {
					out[k] = line
					break
				}
			}
		} else {
			out = append(out, line)
			mine++
		}
	}
	for j, b := range p.Buffs {
		if backed[j] || mine == BuffWindowPlayerMost {
			continue
		}
		mine++
		out = append(out, BuffWindowLine{Whose: BuffOnPlayer, Icon: b.Icon, LeftMS: buffNoEnd, Name: petEffectName(b.Name)})
	}
	for i, e := range w.petEffectSetLocked(p, now) {
		if i == BuffWindowPetMost {
			break
		}
		out = append(out, BuffWindowLine{Whose: BuffOnPet, Removable: beneficialEffect(e), ID: uint32(e.SpellID), Icon: e.Icon, LeftMS: left(e), Name: petEffectName(e.Name)})
	}
	return out
}

// buffWindowKey is what makes a set: each line but its time left (less at every look), and
// each effect's end, so a set goes out only when an effect goes on, runs out, is cast again
// or is taken off, or the pet goes. It is added to b (keyRoom).
func buffWindowKey(b []byte, lines []BuffWindowLine, now time.Time) []byte {
	for _, l := range lines {
		end := int64(-1)
		if l.LeftMS != buffNoEnd {
			// to the second: the same end read at two looks rounds alike
			end = (now.UnixMilli() + int64(l.LeftMS) + 500) / 1000
		}
		b = append(strconv.AppendUint(b, uint64(l.Whose), 10), '|')
		b = append(strconv.AppendBool(b, l.Removable), '|')
		b = append(strconv.AppendUint(b, uint64(l.ID), 10), '|')
		b = append(strconv.AppendUint(b, uint64(l.Icon), 10), '|')
		b = append(strconv.AppendInt(b, end, 10), '|')
		b = append(strconv.AppendUint(b, uint64(l.Stacks), 10), '|')
		b = append(append(b, l.Name...), 0)
	}
	return b
}

// EncodeBuffWindow is OpcodeBuffWindowData's body: a u8 count, then each line's u8 whose
// (BuffOnPlayer, BuffOnPet), u8 flags (bit 0: the player may take it off; bits 1-7: its
// stacks, 0 for none, a client from before them reading bit 0 alone), u32 id, u32
// icon, u32 milliseconds left (0xFFFFFFFF: no end the server keeps) and its name (a u8
// byte count and UTF-8).
func EncodeBuffWindow(lines []BuffWindowLine) []byte {
	out := []byte{byte(len(lines))}
	for _, l := range lines {
		var flags byte
		if l.Removable {
			flags |= 1
		}
		flags |= min(l.Stacks, BuffWindowStacksMost) << 1
		out = append(out, l.Whose, flags)
		out = binary.LittleEndian.AppendUint32(out, l.ID)
		out = binary.LittleEndian.AppendUint32(out, l.Icon)
		out = binary.LittleEndian.AppendUint32(out, l.LeftMS)
		out = append(out, byte(len(l.Name)))
		out = append(out, l.Name...)
	}
	return out
}

// buffWindowSystem sends each client that asked its set when it changed, and at once after
// the ask. Every buffWindowTicks, after effectSystem and petSystem took off what ran out.
// Must be called with the lock held.
func (w *World) buffWindowSystem(now time.Time) {
	w.turnsSplitLocked(buffWindowTicks, func(s *session.Session, p *Player) { // on the tick's workers (tickpar.go)
		if p.BuffWindow {
			w.sendBuffWindowLocked(s, p, now, false)
		}
	})
}

// sendBuffWindowLocked sends p's set to s when it changed, or whatever it is when force.
func (w *World) sendBuffWindowLocked(s *session.Session, p *Player, now time.Time, force bool) {
	lines := w.buffWindowSetLocked(p, now)
	var room [keyRoom]byte
	key := buffWindowKey(room[:0], lines, now)
	if !force && !p.buffWindowDue && string(key) == p.buffWindowSent {
		return
	}
	p.buffWindowSent, p.buffWindowDue = string(key), false
	body := EncodeBuffWindow(lines)
	sendGroupMsg(s, protocol.OpcodeBuffWindowData, func(b *buffer.Writer) { b.WriteBytes(body) })
}

// RemoveBuff takes the effect of spell id with icon off sess's player (whose BuffOnPlayer)
// or its pet (BuffOnPet), as the player asked from its buff window, when it is beneficial
// (beneficialEffect): on the player as its time running out ends it (removeEffectLocked:
// its slot off channel 0x43, the stats summed again, its speed, body or invisibility
// gone); on the pet off its effects, its maximum hit points taken back (stripPetLocked's
// way). The player is told in a line either way, and a client that asked is sent its set
// at once. It reports whether one was taken off.
func (w *World) RemoveBuff(sess *session.Session, whose uint8, id, icon uint32) bool {
	return w.RemoveBuffAt(sess, whose, id, icon, time.Now())
}

// RemoveBuffAt is RemoveBuff at now.
func (w *World) RemoveBuffAt(sess *session.Session, whose uint8, id, icon uint32, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	ok, line := w.removeBuffLocked(p, whose, id, icon, now)
	if line != "" {
		w.sendChatToSession(sess, line)
	}
	if p.BuffWindow {
		w.sendBuffWindowLocked(sess, p, now, true)
	}
	return ok
}

// bearerMayRemove is whether a player may take the effect off itself: what a strip takes
// (beneficialEffect), and the towns' Boon, which a strip leaves.
func bearerMayRemove(e *ActiveEffect) bool {
	return e.SpellID == BoonEffectID || beneficialEffect(e)
}

// removeBuffLocked is RemoveBuff's rule: whether it was taken off, and the line to tell.
func (w *World) removeBuffLocked(p *Player, whose uint8, id, icon uint32, now time.Time) (bool, string) {
	find := func(fx []*ActiveEffect) *ActiveEffect {
		for _, e := range fx {
			if uint32(e.SpellID) == id && e.Icon == icon && e.Name != "" && now.Before(e.Until) {
				return e
			}
		}
		return nil
	}
	switch whose {
	case BuffOnPlayer:
		e := find(p.Effects)
		if e == nil || id == 0 {
			return false, "" // gone already (ran out as it was asked): the set says so
		}
		if !bearerMayRemove(e) {
			return false, fmt.Sprintf("%s cannot be removed.", e.Name)
		}
		if p.IsDead() || !w.removeEffectLocked(p, e.SpellID) {
			return false, ""
		}
		log.Printf("BuffWindow: %s took %q off (spell %d)", p.Name, e.Name, e.SpellID)
		return true, fmt.Sprintf("You remove %s.", e.Name)
	case BuffOnPet:
		pet := w.petOfLocked(p)
		if pet == nil {
			return false, ""
		}
		e := find(pet.Effects)
		if e == nil || id == 0 {
			return false, ""
		}
		if !beneficialEffect(e) {
			return false, fmt.Sprintf("%s cannot be removed from %s.", e.Name, pet.Name)
		}
		keep := pet.Effects[:0]
		for _, x := range pet.Effects {
			if x != e {
				keep = append(keep, x)
			}
		}
		pet.Effects = keep
		pet.syncEffectMaxHP()
		log.Printf("BuffWindow: %s took %q off its pet %s (spell %d)", p.Name, e.Name, pet.Name, e.SpellID)
		return true, fmt.Sprintf("You remove %s from %s.", e.Name, pet.Name)
	}
	return false, ""
}
