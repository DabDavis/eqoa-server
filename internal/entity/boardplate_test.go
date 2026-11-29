package entity

import (
	"encoding/binary"
	"math"
	"testing"
)

// A papered board in view brings its plate on the next slot: under the board's
// name, where it stands, on the human's body at the size that puts its name
// half a unit over the board's top, not selectable, its skins hidden, nothing
// worn, never a fight's. A plain sign post brings none.
func TestAPaperedBoardBringsItsNamePlate(t *testing.T) {
	w, sess := slotsFixture(t, 0)
	board := &NPC{ServerID: 162678, Name: "Mercenary Recruitment", X: 1005, Y: 54, Z: 1000, Facing: 1.25, ModelID: int64(PaperedBoardBody),
		Size: 1, NPCType: 0x80, Level: 1, HP: 10, MaxHP: 10}
	sign := &NPC{ServerID: 645, Name: "signpost", X: 1006, Z: 1000, ModelID: 0x6A82352C, Size: 1, NPCType: 0x80, Level: 1, HP: 10, MaxHP: 10}
	for _, n := range []*NPC{board, sign} {
		w.NPCs[n.ServerID] = n
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	got := visible(w, sess)
	if len(got) != 3 {
		t.Fatalf("in view %v, want the board, its plate and the sign", got)
	}
	vs := GetOrCreateVisibility(sess)
	if vs.ChannelEntity[0] != board.ServerID || vs.ChannelEntity[1] != plateIDBase+board.ServerID || vs.ChannelEntity[2] != sign.ServerID {
		t.Fatalf("slots %v, want the board, its plate, the sign", vs.ChannelEntity[:3])
	}
	buf := w.serializeEntityForChannel(sess, vs.ChannelEntity[1], vs.ChannelObjectID[1])
	own := w.serializeEntityForChannel(sess, board.ServerID, vs.ChannelObjectID[1])
	if buf == nil || len(buf) != EntityStateSize {
		t.Fatalf("plate's channel %d bytes", len(buf))
	}
	name := string(buf[116 : 116+len(board.Name)])
	if name != board.Name || buf[116+len(board.Name)] != 0 {
		t.Errorf("plate named %q", name)
	}
	if model := binary.LittleEndian.Uint32(buf[28:32]); model != bodyHumanMale {
		t.Errorf("plate's body %#x, want the human's", model)
	}
	size := math.Float32frombits(binary.LittleEndian.Uint32(buf[36:40]))
	if top := size * humanPlate; math.Abs(float64(top-3.5)) > 1e-5 {
		t.Errorf("plate's size %v: its name at %v, want 3.5", size, top)
	}
	// the board's own place, facing, world, NPC bits and level
	for _, r := range [][2]int{{5, 18}, {140, 141}, {145, 147}} {
		for i := r[0]; i < r[1]; i++ {
			if buf[i] != own[i] {
				t.Errorf("byte %d: plate %#x, board %#x", i, buf[i], own[i])
			}
		}
	}
	if buf[26] != 0 || buf[154] != 1 || buf[143] != 0 || buf[27] != 255 {
		t.Errorf("plate: selectable byte %d, hidden %d, plate/fight %d, health %d; want 0, 1, 0, 255", buf[26], buf[154], buf[143], buf[27])
	}
	for i := 67; i < 79; i++ {
		if buf[i] != 0 {
			t.Errorf("plate holds something: byte %d = %#x", i, buf[i])
		}
	}
	for i := 93; i <= 98; i++ {
		if buf[i] != 0 {
			t.Errorf("plate wears armour set %d at byte %d", buf[i], i)
		}
	}
	// the plate holds still (plateLoco), its NPC keeps its own idle
	if buf[58] != plateLoco || own[58] != LocoStand {
		t.Errorf("locomotion: plate %d, board %d; want %d, %d", buf[58], own[58], plateLoco, LocoStand)
	}
	if own[26] != 1 || own[154] != 0 {
		t.Errorf("the board itself changed: selectable %d, hidden %d", own[26], own[154])
	}

	// a bigger board, a bigger plate; moved and renamed, the plate follows
	board.Size, board.X, board.Name = 2, 1004, "Real Estate Listings"
	buf = w.serializeEntityForChannel(sess, vs.ChannelEntity[1], vs.ChannelObjectID[1])
	if top := math.Float32frombits(binary.LittleEndian.Uint32(buf[36:40])) * humanPlate; math.Abs(float64(top-6.5)) > 1e-5 {
		t.Errorf("size 2 board's plate's name at %v, want 6.5", top)
	}
	if string(buf[116:116+len(board.Name)]) != board.Name {
		t.Errorf("renamed board's plate named %q", buf[116:140])
	}
	if x := int32(buf[6])<<16 | int32(buf[7])<<8 | int32(buf[8]); x != 1004*128 {
		t.Errorf("moved board's plate at x %v", float32(x)/128)
	}

	// the board out of view (another body): its plate goes with it
	board.ModelID = 0x70D898C6
	visible(w, sess)
	for _, id := range vs.ChannelEntity {
		if id >= plateIDBase {
			t.Errorf("a plate %#x in view of a board on a CSprite body", id)
		}
	}
	if w.plateBoardLocked(plateIDBase+board.ServerID) != nil {
		t.Error("a plate id still names a board with no plate")
	}
}

// A plate is no NPC of the world: none of World.NPCs or the spatial index, so
// nothing that walks them meets it.
func TestAPlateIsNoNPCOfTheWorld(t *testing.T) {
	w, sess := slotsFixture(t, 0)
	board := &NPC{ServerID: 163625, Name: "Mercenary Recruitment", X: 1005, Z: 1000, ModelID: int64(PaperedBoardBody), Size: 1, NPCType: 0x80, Level: 1, HP: 10, MaxHP: 10}
	w.NPCs[board.ServerID] = board
	w.SpatialIndex.Insert(board.ServerID, board.X, board.Z)
	visible(w, sess)
	if len(w.NPCs) != 1 {
		t.Errorf("%d NPCs, want the board alone", len(w.NPCs))
	}
	for _, id := range w.SpatialIndex.QueryRadius(1000, 1000, 50) {
		if id >= plateIDBase {
			t.Errorf("plate %#x in the spatial index", id)
		}
	}
	if w.plateBoardLocked(board.ServerID) != nil || w.plateBoardLocked(plateIDBase+999) != nil {
		t.Error("a board's own id, or a plate of no board, taken for a plate")
	}
}

// A keep restart keeps a plate on its slot as its board's: the client's
// entity there goes on being described under the same object id.
func TestAKeepRestartKeepsAPlate(t *testing.T) {
	w, sess := slotsFixture(t, 0)
	board := &NPC{ServerID: 162678, Name: "Mercenary Recruitment", X: 1005, Z: 1000, ModelID: int64(PaperedBoardBody), Size: 1, NPCType: 0x80, Level: 1, HP: 10, MaxHP: 10}
	w.NPCs[board.ServerID] = board
	w.SpatialIndex.Insert(board.ServerID, board.X, board.Z)
	visible(w, sess)
	k := w.KeepView(sess)
	if len(k.Slots) < 2 || k.Slots[1].Kind != "plate" || k.Slots[1].ID != uint32(board.ServerID) || k.Slots[1].Name != board.Name {
		t.Fatalf("kept slots %+v, want the board then its plate", k.Slots[:2])
	}
	obj := k.Slots[1].Object
	vs := GetOrCreateVisibility(sess)
	for i := range vs.ChannelEntity {
		vs.ChannelEntity[i], vs.ChannelObjectID[i] = 0, 0
	}
	if kept, gone := w.RestoreView(sess, k); kept != 2 || gone != 0 {
		t.Fatalf("restored %d kept, %d gone; want 2, 0", kept, gone)
	}
	if vs.ChannelEntity[1] != plateIDBase+board.ServerID || vs.ChannelObjectID[1] != obj {
		t.Errorf("slot 1 is %#x under %d, want the plate under %d", vs.ChannelEntity[1], vs.ChannelObjectID[1], obj)
	}
	// renamed over the restart: another board's, taken away
	board.Name = "Other"
	for i := range vs.ChannelEntity {
		vs.ChannelEntity[i], vs.ChannelObjectID[i] = 0, 0
	}
	if _, gone := w.RestoreView(sess, k); gone != 2 {
		t.Errorf("a renamed board's plate kept (gone %d)", gone)
	}
}

// A titled board brings its title after its plate: the same plate titleOver
// higher and titleBehind it, under the title in its colour, its name still on
// its own. To a camera before the board the name is the nearer of the two
// wherever their words meet, so it is the title a client drops. A keep
// restart keeps both. Its title taken off, or the board dead, it brings none; a
// board without one, and a titled NPC that is no board, bring what they did.
func TestATitledBoardBringsItsTitleToo(t *testing.T) {
	w, sess := slotsFixture(t, 0)
	board := &NPC{ServerID: 162678, Name: "Board of Memories", Title: "Find old friends", TitleColor: 2, X: 1005, Y: 54, Z: 1000, Facing: 1.25,
		ModelID: int64(PaperedBoardBody), Size: 1, NPCType: 0x80, Level: 1, HP: 10, MaxHP: 10}
	plain := &NPC{ServerID: 162679, Name: "Idea Contributors", X: 1006, Z: 1000, ModelID: int64(PaperedBoardBody), Size: 1, NPCType: 0x80, Level: 1, HP: 10, MaxHP: 10}
	person := &NPC{ServerID: 162680, Name: "Dabrish", Title: "XP/CM's", X: 1007, Z: 1000, ModelID: bodyHumanMale, Size: 1, NPCType: 0x80, Level: 1, HP: 10, MaxHP: 10}
	for _, n := range []*NPC{board, plain, person} {
		w.NPCs[n.ServerID] = n
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	visible(w, sess)
	vs := GetOrCreateVisibility(sess)
	want := []EntityID{board.ServerID, plateID(board), boardTitleID(board), plain.ServerID, plateID(plain), person.ServerID, plateID(person), 0}
	for i, id := range want {
		if vs.ChannelEntity[i] != id {
			t.Fatalf("slots %#x, want %#x", vs.ChannelEntity[:len(want)], want)
		}
	}
	plate := w.serializeEntityForChannel(sess, plateID(board), 7)
	title := w.serializeEntityForChannel(sess, boardTitleID(board), 7)
	named := func(b []byte, s string) bool { return string(b[116:116+len(s)]) == s && b[116+len(s)] == 0 }
	if !named(plate, board.Name) || !named(title, board.Title) {
		t.Errorf("named %q and %q", plate[116:140], title[116:140])
	}
	height := func(b []byte) float64 {
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b[36:40])) * humanPlate)
	}
	if p, ti := height(plate), height(title); math.Abs(p-3.5) > 1e-5 || math.Abs(ti-4.3) > 1e-5 {
		t.Errorf("the plate's name at %v, the title's at %v; want 3.5, 4.3", p, ti)
	}
	// where a client has it (three bytes a coordinate, 128 to the unit), its words at their height over the feet
	at := func(b []byte) (x, y, z float64) {
		c := func(i int) float64 { return float64(int32(b[i])<<16|int32(b[i+1])<<8|int32(b[i+2])) / 128 }
		return c(6), c(9) + height(b), c(12)
	}
	met := 0
	for _, facing := range []float64{0, math.Pi / 2, 1.25, -2.5} {
		board.Facing = float32(facing)
		px, py, pz := at(serializePlateID(plateID(board), 7, board))
		tx, ty, tz := at(serializePlateID(boardTitleID(board), 7, board))
		for away := 8.0; away <= 22; away += 2 {
			for up := 1.0; up <= 7; up++ { // the camera's height over the board's foot
				for side := -0.6; side <= 0.6; side += 0.3 { // and how far round it, in radians
					ex, ey, ez := px+away*math.Sin(facing+side), 54+up, pz+away*math.Cos(facing+side)
					far := func(x, y, z float64) float64 { return math.Sqrt((x-ex)*(x-ex) + (y-ey)*(y-ey) + (z-ez)*(z-ez)) }
					n, ti := far(px, py, pz), far(tx, ty, tz)
					// the gap between the two on a screen 960 high at a 55 degree view, their words 47 high:
					// from 60, with room to spare, they may meet
					gap := (ty - py) * (away / n) / n * 480 / math.Tan(55*math.Pi/360)
					if gap < 60 {
						met++
					}
					if gap < 60 && n >= ti {
						t.Errorf("facing %.2f, the camera %v off, %v up, %.1f round: the name %.3f away, the title %.3f", facing, away, up, side, n, ti)
					}
				}
			}
		}
	}
	if met == 0 {
		t.Error("the two never met: nothing was checked")
	}
	board.Facing = 1.25
	if title[26] != 0 || title[154] != 1 || title[142] != 3 || title[157] != 1 || plate[142] == 3 {
		t.Errorf("the title: selectable %d, hidden %d, colour %d %d; the plate's %d", title[26], title[154], title[142], title[157], plate[142])
	}

	k := w.KeepView(sess)
	clearView := func() {
		for i := range vs.ChannelEntity {
			vs.ChannelEntity[i], vs.ChannelObjectID[i] = 0, 0
		}
	}
	clearView()
	if kept, gone := w.RestoreView(sess, k); kept != 7 || gone != 0 || vs.ChannelEntity[1] != plateID(board) || vs.ChannelEntity[2] != boardTitleID(board) {
		t.Errorf("restored %d kept, %d gone: %#x", kept, gone, vs.ChannelEntity[:8])
	}
	board.Title = ""
	if w.plateBoardLocked(boardTitleID(board)) != nil || w.plateBoardLocked(plateID(board)) != board {
		t.Error("the title taken off: its plate alone")
	}
	clearView()
	if kept, gone := w.RestoreView(sess, k); kept != 6 || gone != 1 {
		t.Errorf("the title off, restored %d kept, %d gone", kept, gone)
	}
	board.Title, board.Dead = "Find old friends", true
	for _, id := range []EntityID{boardTitleID(board), boardTitleID(plain), boardTitleID(person), boardTitleIDBase + 999} {
		if w.plateBoardLocked(id) != nil {
			t.Errorf("%#x is a board's title", id)
		}
	}
}

// The tick's workers show a titled board as one thread does, to the byte (splitBoth), its title and its name in
// several viewers' slots, as the title is changed, taken off and given again.
func TestATitledBoardInASplitPass(t *testing.T) {
	c := newChanScene(t)
	w := c.r.w
	board := &NPC{ServerID: 990001, Name: "Board of Memories", Title: "Find old friends", TitleColor: 2, X: c.r.p.X + 0.5, Y: c.r.p.Y, Z: c.r.p.Z,
		World: c.r.p.World, ModelID: int64(PaperedBoardBody), Size: 1, NPCType: 0x80, Level: 1, HP: 10, MaxHP: 10}
	w.mu.Lock()
	w.putNPCLocked(board)
	w.SpatialIndex.Insert(board.ServerID, board.X, board.Z)
	w.mu.Unlock()
	for step, title := range []string{"Find old friends", "Find old friends", "Old friends", "", "", "Find old friends"} {
		w.mu.Lock()
		board.Title = title
		w.mu.Unlock()
		splitBoth(t, w, c.viewers, true, "cached: "+title)
		splitBoth(t, w, c.viewers, false, "alone: "+title)
		names, titles := 0, 0
		for _, s := range c.viewers {
			for _, id := range GetOrCreateVisibility(s).ChannelEntity {
				switch id {
				case plateID(board):
					names++
				case boardTitleID(board):
					titles++
				}
			}
		}
		if want := title != ""; names < 4 || want && titles < 4 || !want && titles != 0 {
			t.Errorf("step %d (%q): %d of %d viewers see its name, %d its title", step, title, names, len(c.viewers), titles)
		}
		c.tick()
	}
}

// Which NPCs are boards with a plate: the papered board whatever its name; on
// the sign post and the grave's body (no name node either) one named as a
// board; nothing else on them, and no CSprite with a name node of its own.
func TestWhichBoardsHaveAPlate(t *testing.T) {
	for _, c := range []struct {
		name  string
		model uint32
		size  float32
		want  bool
		top   float32 // its name's height over its feet
	}{
		{"Mercenary Recruitment", PaperedBoardBody, 1, true, 3.5},
		{"Real Estate Listings", PaperedBoardBody, 1, true, 3.5},
		{"PvP Events", PaperedBoardBody, 1, true, 3.5},
		{"Bug Finder Leaderboard", PaperedBoardBody, 1, true, 3.5},
		{"Freeport Announcements", SignpostBody, 1, true, 4.266},
		{"Surefall Anouncements", SignpostBody, 1, true, 4.266},
		{"Guild Board", 0x6DE5B2CC, 0.3, true, 1.025},
		{"Duel Tournament Board", 0x6DE5B2CC, 0.5, true, 1.375},
		{"signpost", SignpostBody, 1, false, 0},
		{"Akessan Bridge", SignpostBody, 1, false, 0},
		{"cursed grave", 0x6DE5B2CC, 1, false, 0},
		{"Bookshelf", 0x6DE5B2CC, 0.3, false, 0},
		{"Herald Moonbright", bodyHumanMale, 1, false, 0},
		{"Guild Board", bodyHumanMale, 1, false, 0},
		{"", PaperedBoardBody, 1, false, 0},
	} {
		n := &NPC{Name: c.name, ModelID: int64(c.model), Size: c.size}
		if got := n.hasPlate(); got != c.want {
			t.Errorf("%q on %#x: plate %v, want %v", c.name, c.model, got, c.want)
		}
		if c.want {
			if top := plateSize(n) * humanPlate; math.Abs(float64(top-c.top)) > 1e-4 {
				t.Errorf("%q: name at %v, want %v", c.name, top, c.top)
			}
		}
	}
	dead := &NPC{Name: "Mercenary Recruitment", ModelID: int64(PaperedBoardBody), Dead: true}
	if dead.hasPlate() {
		t.Error("a dead board has a plate")
	}
	// an illusion's body is the one drawn: a board shown as a human has none
	ill := &NPC{Name: "Mercenary Recruitment", ModelID: int64(PaperedBoardBody), Size: 1, Effects: []*ActiveEffect{{Form: bodyHumanMale}}}
	if ill.hasPlate() {
		t.Error("a board in a human's illusion has a plate")
	}
}
