package entity

import (
	"encoding/binary"
	"math"
	"regexp"
	"sync"
)

// boardplate.go — a bulletin board's name plate (the owner, 2026-11-12: "for
// the bulletin board lets add a nameplate above").
//
// CLIENT puts a name plate on a CSprite with a name node alone:
// VIClientPart06D00::Apply calls VICSprite::SetName only when the actor's
// sprite is of type 5, and SetName attaches the plate (a VINameSprite) at the
// CSprite's name node, doing nothing for one without (m_node[Name] == -1).
// No board has one: the papered bulletin board (PaperedBoardBody: Highpass's
// board, the Mercenary Recruitment boards', the Real Estate Listings', the
// PvP Events') is a SimpleSprite, and the towns' announcement boards stand on
// the sign post's CSprite (0x6A82352C) and the Guild Board and the Duel
// Tournament Board on 0x6DE5B2CC, both without a name node (read off CHAR.ESF
// 2026-11-12: node slots all -1 but the post's 4). No byte of the channel
// gives any of them one, so no flag on the board can.
//
// So each board in a player's view brings a second entity with it, its plate:
// a human's body (bodyHumanMale, whose plate stands humanPlate over its feet)
// under the board's name, with its skins hidden (byte 154 bit 0:
// VICreatureEntity::ApplyLook's SetSkinsVisible(0), which leaves held items, a
// helm and the name, and it holds none), not selectable (byte 26 bit 0 clear:
// CLIENT's target cycle and pick skip it, vanilla's too), standing on the
// board's spot at the size that puts its name plateAbove over the board's top.
// It is no NPC of the world: it is never in World.NPCs or the spatial index,
// so no system (aggro, combat, quests, the GM panel) ever sees it; the
// visibility system adds it after its board (visibilitySystem, plateDist) and serializes
// it from the board as it stands now (serializePlate), so a board moved,
// renamed, resized or out of view takes its plate with it.
//
// A board with a title (npctitle's: the Board of Memories' "Find old friends",
// the GM Jibrish, 2026-11-29) brings a third, its title's: the plate again,
// titleOver higher and titleBehind it, under the title and in its colour
// (boardTitleID). A board without one brings its name's alone.
//
// Both clients drop a plate whose words meet a nearer plate's on the screen
// (VINameSprite's RasterDeferred; vanilla's play.rs labels, unless its
// Overlapping Names shows them). Their words stay one size and the gap between
// two plates shrinks with distance, so far enough off the two always meet. At
// half a unit over the name and on its spot the title met it 10 units off, and
// was the nearer to a camera above it: the board's name went, and its
// neighbour's (a local client, 2026-11-29). So the title is high enough to
// clear the name nearly 16 units from the camera (words 47 pixels high in 960
// at a 55 degree view), and far enough behind that past there the name is the
// nearer one, and the title goes instead.
//
// A board is an NPC on the papered board, whatever its name, or one on
// another body without a name node (boardTops) named as a board
// (boardNamed): the sign post's other NPCs are signs, and 0x6DE5B2CC's are
// graves, a bookshelf, dig sites, which get none.

// PaperedBoardBody is the papered bulletin board's sprite (0x260EB42F,
// 638497839: a zone actor of 23 Tunaria zones, cmd/artbuild's ss-art.csf).
const PaperedBoardBody uint32 = 0x260EB42F

// boardTops is each board body's top over its feet at size 1, by its box: the
// papered board's 3.0 (board1111's measure), the sign post's 3.766 and
// 0x6DE5B2CC's 1.75 (their CSprite headers).
var boardTops = map[uint32]float32{PaperedBoardBody: 3.0, SignpostBody: 3.766, 0x6DE5B2CC: 1.75}

// boardNamed is a board by its name: "... Announcements" (and Surefall's
// "Anouncements"), "... Board", "... Listings", and the Memorial of the Fallen
// (the Hardcore characters' headstone in Freeport: handlers/memorial.go).
var boardNamed = regexp.MustCompile(`(?i)((\bann?ouncements?|\bboard|\blistings?)\s*$|^\s*memorial of the fallen\s*$)`)

// humanPlate is where the human's plate stands over its feet at size 1: its
// name node at rest (1.499) and the plate 0.6 over it (vanilla's, scaled with
// the body), read off CHAR.ESF's 0x70D898C6 through vanilla's CSprite.
const humanPlate float32 = 2.096

// plateAbove is how far over a board's top its name is.
const plateAbove float32 = 0.5

// plateIDBase puts a plate's entity id far past every NPC row and allocated
// id (an entity id, never sent: the client knows it by its object id): a
// board's plate is plateIDBase + the board's id.
const plateIDBase EntityID = 0x6F000000

// boardTitleIDBase is plateIDBase's for a titled board's title.
const boardTitleIDBase EntityID = 0x6E000000

// titleOver and titleBehind are how far a board's title is over its name and
// behind it (the file's doc).
const (
	titleOver   float32 = 0.8
	titleBehind float32 = 0.35
)

// hasPlate reports whether n is a board shown with a plate: named, alive, a
// board by its body as it is drawn now (and its name, off the papered board).
func (n *NPC) hasPlate() bool {
	if n == nil || n.Name == "" || n.Dead {
		return false
	}
	if n.isBoard() {
		return true
	}
	return n.Title != "" // a title over its name (npctitle.go)
}

// isBoard reports n a board (hasPlate's): its plate shows its own name.
func (n *NPC) isBoard() bool {
	model, _ := n.Body()
	if _, ok := boardTops[model]; !ok {
		return false
	}
	return model == PaperedBoardBody || boardName(n.Name)
}

// boardName is boardNamed.MatchString(name), each name's answer kept (a
// sign post's NPCs are asked at every view and channel pass: the regexp was
// a twentieth of the view's time on the Live shard's copy, 2026-11-20). At
// most maxBoardNames are kept, so names made without end (a GM's, a pet's)
// cannot grow it.
func boardName(name string) bool {
	boardNames.RLock()
	b, ok := boardNames.m[name]
	boardNames.RUnlock()
	if ok {
		return b
	}
	b = boardNamed.MatchString(name)
	boardNames.Lock()
	if len(boardNames.m) < maxBoardNames {
		boardNames.m[name] = b
	}
	boardNames.Unlock()
	return b
}

var boardNames = struct {
	sync.RWMutex
	m map[string]bool
}{m: map[string]bool{}}

const maxBoardNames = 1 << 16

// plateSize is the size of board's plate body: its name plateAbove over the
// board's top, at the board's size.
func plateSize(board *NPC) float32 {
	model, size := board.Body()
	if size <= 0 {
		size = 1
	}
	return (boardTops[model]*size + plateAbove) / humanPlate
}

// plateID is the id of n's plate.
func plateID(n *NPC) EntityID { return plateIDBase + n.ServerID }

// boardTitleID is the id of n's title over its name's plate.
func boardTitleID(n *NPC) EntityID { return boardTitleIDBase + n.ServerID }

// isBoardTitleID is whether id is a board's title's.
func isBoardTitleID(id EntityID) bool { return id >= boardTitleIDBase && id < plateIDBase }

// hasBoardTitle reports whether n is a board shown with a title over its name.
func (n *NPC) hasBoardTitle() bool { return n.hasPlate() && n.Title != "" && n.isBoard() }

// plateBoardLocked is the board whose plate (or title) id is id, nil when id
// is none of a board that has one. Must be called with the lock held.
func (w *World) plateBoardLocked(id EntityID) *NPC {
	if isBoardTitleID(id) {
		if n := w.NPCs[id-boardTitleIDBase]; n.hasBoardTitle() {
			return n
		}
		return nil
	}
	if id < plateIDBase {
		return nil
	}
	n, ok := w.NPCs[id-plateIDBase]
	if !ok || !n.hasPlate() {
		return nil
	}
	return n
}

// plateDist is the candidate of n's plate, n at distSq: just past its board.
func plateDist(n *NPC, distSq float32) entityDist {
	return entityDist{ID: plateID(n), DistSq: math.Nextafter32(distSq, math.MaxFloat32)}
}

// boardTitleDist is the candidate of n's title, just past its plate.
func boardTitleDist(n *NPC, distSq float32) entityDist {
	return entityDist{ID: boardTitleID(n), DistSq: math.Nextafter32(plateDist(n, distSq).DistSq, math.MaxFloat32)}
}

// serializePlateID is the channel under objectID of board's plate, or of its
// title, as id says (plateBoardLocked's).
func serializePlateID(id EntityID, objectID uint32, board *NPC) []byte {
	return putPlateID(make([]byte, EntityStateSize), id, objectID, board)
}

// putPlateID is serializePlateID into buf, EntityStateSize bytes of zeros,
// and returns it. The plate as an NPC stays on the stack: every sign's plate is
// written at every tick it is in someone's view (fillChanEntryLocked).
func putPlateID(buf []byte, id EntityID, objectID uint32, board *NPC) []byte {
	if isBoardTitleID(id) {
		return putBoardTitle(buf, objectID, board)
	}
	return putPlate(buf, objectID, board)
}

// putBoardTitle is the channel of a titled board's title: its name's
// plate, titleOver higher and titleBehind it, under the title in the title's
// colour.
func putBoardTitle(buf []byte, objectID uint32, board *NPC) []byte {
	var p NPC
	p.asPlateOf(board)
	p.ServerID, p.Name = boardTitleID(board), board.Title
	p.Size += titleOver / humanPlate
	p.X -= titleBehind * float32(math.Sin(float64(board.Facing)))
	p.Z -= titleBehind * float32(math.Cos(float64(board.Facing)))
	return titleColored(putPlateBytes(buf, objectID, &p), board.TitleColor)
}

// serializePlate is the channel of board's plate under objectID: the
// board's own (its place, facing, world, name, NPC bits), on the human's
// body at plateSize, with nothing worn or held, its
// skins hidden and not selectable.
func serializePlate(objectID uint32, board *NPC) []byte {
	return putPlate(make([]byte, EntityStateSize), objectID, board)
}

// putPlate is serializePlate into buf, EntityStateSize bytes of zeros, and
// returns it.
func putPlate(buf []byte, objectID uint32, board *NPC) []byte {
	if !board.isBoard() {
		return putTitlePlate(buf, objectID, board) // npctitle.go
	}
	var p NPC
	p.asPlateOf(board)
	return putPlateBytes(buf, objectID, &p)
}

// asPlateOf makes p, an NPC of nothing, a board's plate.
func (p *NPC) asPlateOf(board *NPC) {
	p.ServerID, p.Name = plateID(board), board.Name
	p.X, p.Y, p.Z = board.X, board.Y, board.Z
	p.Facing, p.World = board.Facing, board.World
	p.ModelID, p.Size = bodyHumanMale, plateSize(board)
	p.NPCType, p.Level, p.Race = board.NPCType, board.Level, "0"
}

// plateLoco is a plate's locomotion (byte 58), which holds its body still
// (the owner, 2026-11-12: "the bulletin board name plates move with the
// invisible idle of the placeholder"). CLIENT's name plate hangs on the
// body's name node (VICSprite::SetName's Attach), so it rides the body's
// animation: the idle (0) breathes, and every 20-40 s SetAnimation swaps in
// the fidget (15), so the plate swayed and bobbed. Slot 63 is no slot of the
// human's or of any NPC body sampled: VICSprite::SetDefaultEntries fills it
// with the idle at sync 1, played once, and UpdateCreatures' SetLocomotion of
// the same state every frame never restarts it (SetAnimation: the same id
// with a play is done), so the body holds the idle's last frame from then on.
// Measured through vanilla's port (bit for bit the decomp's), the human's
// name node stands at 2.096 (humanPlate, as at rest) and moves by nothing
// once its one play ends (1.85 s); on the idle the human's swings 0.30 x
// 0.22 across and 0.044 up and down. 55 bodies (the 40 most used NPC bodies
// and the 20 player bodies) all stand still on 63 within 3 s.
const plateLoco byte = 63

// putPlateBytes is p's channel as a plate, into buf (EntityStateSize bytes of
// zeros): not selectable, never a fight's, its skins hidden, nothing held,
// holding still (plateLoco).
func putPlateBytes(buf []byte, objectID uint32, p *NPC) []byte {
	putNPCUpdate(buf, objectID, p)
	buf[26] = 0 // not selectable (CLIENT's VIEntity +0x18 bit 0)
	buf[58] = plateLoco
	buf[143] = 0 // never a fight's
	buf[154] = 1 // skins hidden: the name alone shows
	binary.LittleEndian.PutUint32(buf[59:63], 0)
	return buf
}
