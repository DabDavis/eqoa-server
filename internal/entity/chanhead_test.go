package entity

import (
	"reflect"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/eqoa/server/internal/database"
)

// A creature whose head says it is as it was is not made again, one that walked
// has its place alone written, and anything else makes its part whole
// (chancache.go's headSaysLocked). Every other test of this package's checks each
// channel against a record made afresh at every pass's end (chanViewCheck); these
// hold that the short ways are taken, that they are left again for each thing that
// must, and what a head is.

// headScene is a viewer and one creature on its channels, ticked by hand: the
// channels' pass alone.
type headScene struct {
	t *testing.T
	r *mercRig
	n *NPC
	k *chanKept
}

func newHeadScene(t *testing.T) *headScene {
	t.Helper()
	was := chanViewCheck
	chanViewCheck = false // the scenes write on a kept part to see whether it is made again
	t.Cleanup(func() { chanViewCheck = was })
	r := newMercRig(t)
	h := &headScene{t: t, r: r, n: r.creature("a quiet creature", 20, 6)}
	r.w.TickCount = VisibilityTickInterval*(r.w.TickCount/VisibilityTickInterval+1) - 1 // the view's pass due
	r.w.Tick(r.at(100 * time.Millisecond))
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	h.k = r.w.chanCache.at[h.n.ServerID]
	if h.k == nil || h.k.ver == 0 {
		t.Fatal("the creature is on no channel")
	}
	return h
}

// pass is the channels' pass, of a tick whose turn it is not to make the
// creature's part whole (whole: of one whose turn it is).
func (h *headScene) pass(whole bool) {
	h.t.Helper()
	w := h.r.w
	w.mu.Lock()
	defer w.mu.Unlock()
	for w.TickCount++; ((w.TickCount+uint64(h.n.ServerID))%wholeEvery == 0) != whole; w.TickCount++ {
	}
	w.entityChannelSyncSystem()
}

// mark writes on a byte of the kept record no walk changes, its name's third
// letter, which a part made whole puts right.
func (h *headScene) mark() { h.k.e.base[118] = '#' }

func (h *headScene) marked() bool { return h.k.e.base[118] == '#' }

func TestStandingCreatureIsNotMadeAgain(t *testing.T) {
	h := newHeadScene(t)
	h.pass(false)
	if h.k.npc != h.n {
		t.Fatal("a creature nobody fights is not shown by its head alone")
	}
	h.mark()
	ver := h.k.ver
	for i := 0; i < 10; i++ {
		h.pass(false)
	}
	if !h.marked() || h.k.ver != ver {
		t.Fatalf("standing, its part was made again (version %d, was %d)", h.k.ver, ver)
	}
	h.pass(true) // one pass in wholeEvery makes it whole whatever its head says
	if h.marked() || h.k.ver == ver {
		t.Fatal("its part was not made whole in its turn")
	}
}

func TestWalkingCreatureHasItsPlaceAloneWritten(t *testing.T) {
	h := newHeadScene(t)
	h.pass(false)
	h.mark()
	h.k.hat[118+4] = '#' // the live look's: the name four bytes on or not, a byte no walk writes
	hat := h.k.hat[118+4]
	for i := 0; i < 5; i++ {
		ver := h.k.ver
		h.n.X, h.n.Z, h.n.Facing, h.n.Loco = h.n.X+0.5, h.n.Z-0.25, h.n.Facing+0.2, LocoWalk
		h.n.VelX, h.n.VelY, h.n.VelZ = 5, 1, -2.5
		h.pass(false)
		if !h.marked() || h.k.hat[118+4] != hat {
			t.Fatal("walking, its part was made whole")
		}
		if h.k.ver == ver {
			t.Fatal("it walked under the version it stood in")
		}
		want := putNPCUpdate(make([]byte, EntityStateSize), 0, h.n)
		for _, b := range [][]byte{h.k.e.base[:], h.k.hat} {
			if string(b[5:18]) != string(want[5:18]) || string(b[40:43]) != string(want[40:43]) || b[58] != want[58] {
				t.Fatalf("its place is %x %x %x, made afresh %x %x %x", b[5:18], b[40:43], b[58], want[5:18], want[40:43], want[58])
			}
			// CLIENT's own order and scale: 128/21 of a unit a second, x, height, z
			if v := [3]byte(b[40:43]); v != [3]byte{velocityToByte(5), velocityToByte(1), velocityToByte(-2.5)} {
				t.Fatalf("its velocity is sent as %v", v)
			}
		}
	}
	// less than its record's 1/128: no byte differs, no version
	ver := h.k.ver
	h.n.X = float32(int32(h.n.X*128)) / 128
	h.pass(false)
	ver = h.k.ver
	h.n.X += 0.001
	h.pass(false)
	if h.k.ver != ver {
		t.Fatal("a step no byte of its record shows made a version")
	}
	// and as it stands still again it is left alone
	h.n.VelX, h.n.Loco = 0, LocoStand
	h.pass(false)
	ver = h.k.ver
	h.pass(false)
	if h.k.ver != ver || !h.marked() {
		t.Fatal("standing again, it was made again")
	}
}

// A corpse moved (put on the floor) lies as it lay: its record's legs are a
// corpse's, not its walk's, so its part is made whole.
func TestACorpseMovedStillLies(t *testing.T) {
	h := newHeadScene(t)
	h.n.HP, h.n.Dead = 0, true
	h.pass(false)
	if h.k.npc != h.n || h.k.e.base[58] != 0x0e {
		t.Fatalf("a corpse: told by its head %v, its animation %d", h.k.npc == h.n, h.k.e.base[58])
	}
	ver := h.k.ver
	h.n.Y -= 0.5
	h.pass(false)
	if h.k.ver == ver || h.k.e.base[58] != 0x0e || h.k.hat[58] != 0x0e {
		t.Fatalf("moved, a corpse's animation is %d and %d (version %d, was %d)", h.k.e.base[58], h.k.hat[58], h.k.ver, ver)
	}
}

// Whatever changes of a creature but its place makes its part whole, and what
// makes it more than its head keeps it from being told by it.
func TestAnyOtherChangeMakesThePartWhole(t *testing.T) {
	other := &NPC{ServerID: 77, Name: "another"}
	for _, c := range []struct {
		what string
		do   func(h *headScene)
		more bool // than its head from here on
	}{
		{"hurt", func(h *headScene) { h.n.HP -= 5 }, false},
		{"a level", func(h *headScene) { h.n.Level++ }, false},
		{"a name", func(h *headScene) { h.n.Name = "a loud creature" }, false},
		{"a weapon", func(h *headScene) { h.n.PrimaryWeapon = 0x1234 }, false},
		{"a tint", func(h *headScene) { h.n.Tint = 4 }, false},
		{"its hands' rule", func(h *headScene) { h.n.swing = npcSwingSet{set: true, primary: 3, secondary: -1} }, false},
		{"no longer to be selected", func(h *headScene) { h.n.NoSelect = true }, false},
		{"dead, and moved", func(h *headScene) { h.n.HP, h.n.Dead, h.n.X = 0, true, h.n.X+1 }, false},
		{"another under its id", func(h *headScene) {
			n := *h.n
			n.Name = "a new creature"
			h.r.w.putNPCLocked(&n)
		}, false},
		{"gone from the world", func(h *headScene) { h.r.w.dropNPCLocked(h.n) }, true},
		{"a table of dyes", func(h *headScene) {
			was := npcDyes.Load()
			h.t.Cleanup(func() { npcDyes.Store(was) })
			npcDyes.Store(&map[string]*Dyes{"a quiet creature": {database.DyeChest: 0xC8301EFF}})
		}, false},
		{"a table of robes", func(h *headScene) {
			was := npcDyeRobes.Load()
			h.t.Cleanup(func() { npcDyeRobes.Store(was) })
			npcDyeRobes.Store(&map[string]byte{"a quiet creature": 2})
		}, false},
		{"a table of bodies' edges", func(h *headScene) {
			was := modelRadii.Load()
			h.t.Cleanup(func() { modelRadii.Store(was) })
			SetModelRadii(map[uint32]float32{uint32(h.n.ModelID): 9})
		}, false},
		{"a table of decorations", func(h *headScene) {
			h.r.w.decorLights.art.Store(&map[string]database.DecorArt{"a quiet creature": {Model: 5}})
		}, false},
		{"an owner", func(h *headScene) { h.n.Owner = h.r.p.ServerID }, true},
		{"an enemy", func(h *headScene) { h.n.CurrentEnemy = h.r.p.ServerID }, true},
		{"a dummy", func(h *headScene) { h.n.Dummy = NotDummy + 1 }, true},
		{"an effect", func(h *headScene) { h.n.Effects = []*ActiveEffect{{Form: 7}} }, true},
		{"a worn piece", func(h *headScene) { h.n.WornMask = 1 }, true},
		{"an art", func(h *headScene) { h.n.Art = 9 }, true},
		{"a ward", func(h *headScene) { h.n.gukProtected = true }, true},
		{"another's image", func(h *headScene) { h.n.shadowOf = other }, true},
		{"a recipe's look", func(h *headScene) { h.n.dungeonLook = &dungeonActorLook{} }, true},
		{"a challenge", func(h *headScene) { h.n.challenge = &npcChallenge{} }, true},
		{"a siege", func(h *headScene) { h.n.siege = &npcSiege{} }, true},
		{"a summons", func(h *headScene) { h.n.add = &addTie{by: other} }, true},
	} {
		t.Run(c.what, func(t *testing.T) {
			h := newHeadScene(t)
			h.pass(false)
			h.mark()
			h.r.w.mu.Lock()
			c.do(h)
			h.r.w.mu.Unlock()
			h.pass(false)
			if h.marked() {
				t.Fatal("its part was not made whole")
			}
			if more := h.k.npc == nil; more != c.more {
				t.Fatalf("told by its head alone after it: %v", !more)
			}
			if !c.more { // told by its head: the next pass leaves it alone
				h.mark()
				h.pass(false)
				if !h.marked() {
					t.Fatal("as it was, its part was made again")
				}
			}
		})
	}
}

// inertPointers is what of a head leads elsewhere though a creature's look is
// told by the head alone: words whose text never changes under them, and ties its
// record reads nothing through. One not here must be asked for by headOnly.
var inertPointers = []string{
	"Name", "Title", "Race", "RobeStyle", "key", // words
	"HiddenUntil", // its time's zone
	"gukProp", "tmpl", "tfight", "monkey", "totem", "cloud",
}

// askedPointers is what of a head headOnly wants empty.
var askedPointers = []string{"Effects", "shadowOf", "dungeonLook", "challenge", "siege", "add", "merc"}

// A creature's record is its head's: nothing past the head changes a byte of it,
// every word of the head but its id changes one of its two sums, its place the
// walk's and all else the body's, and each pointer in the head is one headOnly wants empty or one known to be read
// through by nobody.
func TestNPCHeadIsItsLook(t *testing.T) {
	r := newMercRig(t)
	n := r.creature("a quiet creature", 20, 6)
	n.Race, n.RobeStyle, n.Title = "4", "2", "the Quiet"
	w := r.w
	record := func() string {
		var e chanEntry
		w.fillChanEntryLocked(&e, n.ServerID)
		dyes, auras := "", ""
		if e.dyes != nil {
			dyes = string(unsafe.Slice((*byte)(unsafe.Pointer(e.dyes)), unsafe.Sizeof(*e.dyes)))
		}
		if e.auras != nil {
			auras = "auras"
		}
		return string(e.base[:]) + dyes + auras + map[bool]string{true: "plain"}[e.plain] + map[bool]string{true: "aims"}[e.target != nil]
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	was := record() // and its class key kept
	if !n.headOnly() {
		t.Fatal("a quiet creature is more than its head")
	}
	place := []string{"X", "Y", "Z", "Facing", "VelX", "VelY", "VelZ", "Loco"}
	typ := reflect.TypeOf(NPC{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.Type.Size() == 0 {
			continue
		}
		mem := unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(n), f.Offset)), f.Type.Size())
		saved := slices.Clone(mem)
		body, walk := n.bodySum(), n.walkSum()
		in := f.Offset < headEnd
		if in && leads(f.Type) && !slices.Contains(inertPointers, f.Name) && !slices.Contains(askedPointers, f.Name) {
			t.Errorf("%s is in an NPC's head and leads elsewhere: does its record read through it? (inertPointers, headOnly)", f.Name)
		}
		if in {
			// a bit of its first byte: a sum, not a record, is made of it
			mem[0] ^= 1
			walks := slices.Contains(place, f.Name)
			if got := n.walkSum() != walk; got != walks {
				t.Errorf("%s changed: the walk's sum changed %v", f.Name, got)
			}
			if got := n.bodySum() != body; got == walks && f.Name != "ServerID" {
				t.Errorf("%s changed: the body's sum changed %v", f.Name, got)
			}
			copy(mem, saved)
			continue
		}
		if f.Name == "Threats" || f.Type.Kind() == reflect.Map {
			continue // a map's word cannot be made up; nil and not is all a record could read
		}
		if leads(f.Type) && f.Type.Kind() != reflect.Pointer {
			continue // a slice or a struct of pointers past the head: its plain parts are tried by the structs' own fields below
		}
		if f.Type.Kind() == reflect.Pointer {
			*(*unsafe.Pointer)(unsafe.Pointer(&mem[0])) = reflect.New(f.Type.Elem()).UnsafePointer()
		} else {
			for j := range mem {
				mem[j] ^= 1
			}
		}
		if record() != was {
			t.Errorf("%s, past an NPC's head, changed its record", f.Name)
		}
		copy(mem, saved)
	}
	if record() != was {
		t.Fatal("the creature was not put back")
	}
}

// leads reports a type that holds a pointer.
func leads(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface, reflect.Func, reflect.Chan, reflect.String, reflect.UnsafePointer:
		return true
	case reflect.Array:
		return leads(t.Elem())
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if leads(t.Field(i).Type) {
				return true
			}
		}
	}
	return false
}
