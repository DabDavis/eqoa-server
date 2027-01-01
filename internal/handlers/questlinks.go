package handlers

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"

	"github.com/eqoa/server/internal/entity"
)

// Quest links in chat (petition 8916; the owner, 2027-01-01): a journal line
// linked as an item is (itemlinks.go). The client knows its quests only by
// their journal lines, so the link names one by its line's checksum, which no
// change of the journal can point at another quest.
const (
	// itemLinkListQuest is OpcodeItemLinkSay's list for the quest journal.
	itemLinkListQuest byte = 2
	// questLinkNameMost and questLinkDetailMost are the most UTF-16 units of a
	// quest link record's name and text.
	questLinkNameMost   = 127
	questLinkDetailMost = 511
	// questLineBytes is the room a journal line is sent in (0x007C, the
	// MemoryDump's quests): the client has at most 127 units of it.
	questLineBytes = 256
)

// questLineKey is a journal line's key in a link: the CRC-32 (IEEE) of its
// UTF-16LE units, as the client has them.
func questLineKey(line string) uint32 {
	u := wideUnits(line, questLineBytes)
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return crc32.ChecksumIEEE(b)
}

// LinkedQuest is the player's quest under way whose journal line has the key,
// as a link to it says it: its name, and its level, giver and line. ok is false
// for a line that is no quest of the journal's now (a pointer's among them).
func (q *QuestEngine) LinkedQuest(p *entity.Player, key uint32) (id int, name, detail string, ok bool) {
	if q == nil || p == nil {
		return 0, "", "", false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	for i, cq := range c.active() {
		if i >= len(c.shown) {
			break
		}
		if questLineKey(c.shown[i]) != key {
			continue
		}
		qu := q.cat.byID[cq.QuestID]
		if qu == nil || qu.Name == "" {
			break
		}
		detail = fmt.Sprintf("Level %d quest from %s. %s", qu.MinLevel, qu.Giver, c.shown[i])
		return qu.ID, qu.Name, detail, true
	}
	return 0, "", "", false
}

// questSource is the link of the sender's journal quest with the key, nil for
// none.
func (h *ChatHandler) questSource(player *entity.Player, key uint32) *linkSource {
	q := Quests()
	if q == nil || h.links == nil {
		return nil
	}
	id, name, detail, ok := q.LinkedQuest(player, key)
	if !ok {
		return nil
	}
	if name = consoleLine(name, itemNameMost); name == "" {
		return nil
	}
	return &linkSource{links: h.links, owner: player.CharServerID, who: player.Name, quest: id, name: name, detail: detail}
}
