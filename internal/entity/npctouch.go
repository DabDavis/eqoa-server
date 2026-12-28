package entity

import (
	"hash/maphash"
	"sync/atomic"
	"unsafe"
)

// npctouch.go: the NPCs a pass is about to read, asked of memory many at once.
//
// A world holds 60,000 NPCs of two and a half kilobytes, and a tick's passes read
// some thousands of them, all over the heap: nearly every first read of one waits
// for memory. The processor has a score of reads in flight at once, but only of
// what it can see coming: in a pass that finishes one creature before the next,
// each creature's lines are waited for in turn. So a pass takes a run of
// creatures, reads a word of each line it will need of all of them, with nothing
// between the reads, and only then does its work, every line there already.
// Measured on the live server's processor (2026-12-28: records of an NPC's size,
// 60,000 of them, 9,000 read a round): 340 ns a creature waiting for the nineteen
// lines its look then lay on, 175 with the same laid side by side (npc.go), 105
// with those asked for ahead.
//
// The reads must be real ones, their sum used, or the compiler drops them: a pass
// adds them up and hands the sum to touched. They change nothing and are read of
// NPCs the pass's own worker reads anyway, under the same lock.

// npcLine is a line of the processor's cache, the unit memory is read by.
const npcLine = 64

// npcCell is an NPC in LoadNPCs' one array of them, each beginning on a line of
// its own whatever an NPC's size.
type npcCell struct {
	NPC
	_ [npcLine - unsafe.Sizeof(NPC{})%npcLine]byte
}

var touchedSum atomic.Uint64

// touched is where a run's sum goes. It is never ^0, so nothing is written, but
// the compiler cannot know that.
func touched(sum uint64) {
	if sum == ^uint64(0) {
		touchedSum.Store(sum)
	}
}

// lookLines reads a word of each line of n its look to the clients is made of
// (putNPCUpdate, fillChanEntryLocked, plainLocked): its first nine, the last of
// them restLine's.
func (n *NPC) lookLines() uint64 {
	return uint64(n.World) + uint64(uint8(n.NPCType)) + uint64(uint8(n.reachOverride)) + uint64(uint8(n.Level)) +
		uint64(uint8(uintptr(unsafe.Pointer(n.merc)))) + uint64(uint8(n.Shield)) + uint64(uint8(n.Face)) + uint64(n.Dummy) + n.restLine()
}

// restLine reads a word of the line that says whether n rests from its wander
// (NPC.resting): its velocity and its rest.
func (n *NPC) restLine() uint64 { return uint64(n.Loco) }

// roamLines reads a word of each line of n its wander reads past restLine
// (roamAloneLocked): its place, its fight, its spawn, its walk's kind and its
// chase's flags.
func (n *NPC) roamLines() uint64 {
	return uint64(n.World) + uint64(uint8(n.NPCType)) + uint64(uint8(n.CurrentEnemy)) + uint64(uint8(n.Level)) +
		uint64(uint8(uintptr(unsafe.Pointer(n.merc)))) + uint64(n.Dummy) + uint64(uint8(n.SpawnFacing)) + uint64(uint8(n.moveKind.id)) +
		uint64(uint8(n.roamPass)) + uint64(uint8(n.gmCompanionOf))
}

// An NPC's head is its record from its start to its Loco: its place, its body,
// its name, its health, what it holds and wears, who it fights and whose it is
// (npc.go's first lines). Two sums over it tell whether any of that has changed
// since a pass last read it, without reading it field by field: walkSum of what
// its walk changes, bodySum of the rest (some 60 ns for the two on the live
// server's processor, 2026-12-28). A head that is as it was to the bit says
// nothing of what a pointer in it leads to, so it goes for an NPC whose look
// reads through none of them (headOnly).
const (
	bodyFrom = unsafe.Offsetof(NPC{}.Owner) // past its place
	walkFrom = unsafe.Offsetof(NPC{}.VelX)  // past its body: its velocity and its legs' animation
	headEnd  = unsafe.Offsetof(NPC{}.Loco) + unsafe.Sizeof(NPC{}.Loco)
)

var headSeed = maphash.MakeSeed()

// headBytes is n's record from byte from to byte to.
func (n *NPC) headBytes(from, to uintptr) []byte {
	return unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(n), from)), to-from)
}

// walkSum is the sum of what n's walk changes: its place and its facing, its
// velocity and its legs' animation.
func (n *NPC) walkSum() uint64 {
	return maphash.Bytes(headSeed, n.headBytes(unsafe.Offsetof(n.X), bodyFrom))*0x9E3779B97F4A7C15 +
		maphash.Bytes(headSeed, n.headBytes(walkFrom, headEnd))
}

// bodySum is the sum of n's head without that and without its id.
func (n *NPC) bodySum() uint64 { return maphash.Bytes(headSeed, n.headBytes(bodyFrom, walkFrom)) }

// headOnly reports that n's record to its viewers is its head's and nothing
// else's: nobody owns it, it fights and aims at nobody, and there is on it no
// effect, no worn piece, no recipe's look, no challenge, siege, summons or
// mercenary, all of which its record reads of somebody or something else. Every
// word it asks is in the head, so an NPC whose head is as it was is still so.
func (n *NPC) headOnly() bool {
	return n.Owner == 0 && n.CurrentEnemy == 0 && n.Dummy == NotDummy && len(n.Effects) == 0 && n.WornMask == 0 && n.Art == 0 &&
		!n.gukProtected && n.shadowOf == nil && n.dungeonLook == nil && n.challenge == nil && n.siege == nil && n.add == nil && n.merc == nil
}
