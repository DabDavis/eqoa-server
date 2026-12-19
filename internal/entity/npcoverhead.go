package entity

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// npcoverhead.go — icons over creatures' heads, for every player whose client draws them
// (protocol.OpcodeNPCOverhead): a boss under a form it kept (bossform.go) carries the rat's
// icon. The server offers them at world entry (handlers/npcoverhead.go), the client
// answers 1, and from then on, in the debuff icons' pass (npcDebuffsSystem), it is sent
// the set when it changed: each living creature on the client's slots with an effect that
// has an Overhead icon, by the id its channel carries. Unlike the Debuff Icons these are
// everyone's to see, whoever put the effect on. A PS2 never asks, and is sent none.

// npcOverheadMost is the most creatures a set carries (a u8 count).
const npcOverheadMost = 255

// npcOverhead is one creature's icon: the id the client's channel carries and the icon.
type npcOverhead struct {
	id   uint32
	icon uint32
}

// SetNPCOverhead makes sess's player's client be sent the icons over creatures' heads (on)
// or stop (off); on, the set goes out at the next pass whatever was sent before. False
// when sess has no player.
func (w *World) SetNPCOverhead(sess *session.Session, on bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	p.NPCOverhead = on
	p.npcOverheadSent, p.npcOverheadDue = "", on
	return true
}

// npcOverheadIcon is the icon over n at now: its latest lasting effect's with one, 0 none.
func npcOverheadIcon(n *NPC, now time.Time) uint32 {
	var icon uint32
	for _, e := range n.Effects {
		if e != nil && e.Overhead != 0 && now.Before(e.Until) {
			icon = e.Overhead
		}
	}
	return icon
}

// npcOverheadLocked is the set sess's client is sent: each living creature with an effect
// on it (w.affected) carrying an icon, on the client's slots, by id. Must be called with
// the lock held.
func (w *World) npcOverheadLocked(sess *session.Session, now time.Time) []npcOverhead {
	var out []npcOverhead
	for id, n := range w.affected {
		if n == nil || n.Dead || len(n.Effects) == 0 || w.NPCs[id] != n {
			continue
		}
		icon := npcOverheadIcon(n, now)
		if icon == 0 {
			continue
		}
		oid := w.objectIDForEntityLocked(sess, id)
		if oid == 0 {
			continue // not on the client's slots: it draws no plate for it
		}
		out = append(out, npcOverhead{id: oid, icon: icon})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	if len(out) > npcOverheadMost {
		out = out[:npcOverheadMost]
	}
	return out
}

// encodeNPCOverhead is OpcodeNPCOverheadData's body: a u8 count, then each creature's u32
// id, u8 kind of icon and u32 icon.
func encodeNPCOverhead(set []npcOverhead) []byte {
	out := []byte{byte(len(set))}
	for _, c := range set {
		out = binary.LittleEndian.AppendUint32(out, c.id)
		out = append(out, protocol.NPCOverheadItemIcon)
		out = binary.LittleEndian.AppendUint32(out, c.icon)
	}
	return out
}

// npcOverheadKey is what makes a set.
func npcOverheadKey(set []npcOverhead) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d;", len(set))
	for _, c := range set {
		fmt.Fprintf(&b, "%d:%d;", c.id, c.icon)
	}
	return b.String()
}

// npcOverheadViewLocked sends p's client the icons over the creatures it draws when they
// changed, and at once after its ask. Must be called with the lock held.
func (w *World) npcOverheadViewLocked(s *session.Session, p *Player, now time.Time) {
	set := w.npcOverheadLocked(s, now)
	key := npcOverheadKey(set)
	if !p.npcOverheadDue && key == p.npcOverheadSent {
		return
	}
	p.npcOverheadSent, p.npcOverheadDue = key, false
	body := encodeNPCOverhead(set)
	sendGroupMsg(s, protocol.OpcodeNPCOverheadData, func(b *buffer.Writer) { b.WriteBytes(body) })
}
