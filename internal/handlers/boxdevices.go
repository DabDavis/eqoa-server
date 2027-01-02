package handlers

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// boxdevices.go — who plays several characters, told by the device and not by
// the address (jibrish, 2027-01-01: "we have MANY people connecting from the
// same IP, devices is critical"). It only watches: the rules (boxing.go) still
// go by the connection, and nothing here is done or told to a player.
//
// The client is offered OpcodeDevice at the world's entry; ours answers with
// 16 random bytes it made once and keeps with its settings (a page in its
// browser's storage). They say nothing of the machine or its player. Only a
// hash of them is kept, on the session and in no table. A PS2, an emulator
// and an older client send none.
//
//   - one player, for sure: the characters of one account, and those of one
//     device. An exempt account is joined to others by neither (two people at
//     one computer).
//   - a party: several such, on one address, that stand together and also
//     fight together or came together (boxPair.together). It is a family
//     playing together, or one player on several devices, and a GM's to look
//     at: nothing tells the two apart.
//
// A device's id can be thrown away or made up, and one person may have two
// computers, or a page beside the desktop client: each counts as a device.

// deviceBytes is the length of the id a client sends.
const deviceBytes = 16

// deviceTag is a fixed tag that ends both messages.
var deviceTag = [8]byte{0x99, 0xE4, 0x0B, 0x34, 0x88, 0x87, 0x97, 0x2D}

// SendDeviceOffer asks the session's client for its device. A PS2 ignores it.
func SendDeviceOffer(sess *session.Session) {
	queueReliable(sess, protocol.OpcodeDevice, build(protocol.OpcodeDevice, 6+len(deviceTag), func(w *buffer.Writer) {
		w.WriteUint32(1)
		w.WriteBytes(deviceTag[:])
	}))
}

// deviceOf reads a client's answer, a u32 version (1), its 16 bytes and the tag
// (not looked at), as the device is kept: 16 hex digits of a hash. "" when it does not read, or is all
// the one byte (no id).
func deviceOf(data []byte) string {
	if len(data) < 4+deviceBytes || binary.LittleEndian.Uint32(data) != 1 {
		return ""
	}
	id := data[4 : 4+deviceBytes]
	same := true
	for _, b := range id {
		same = same && b == id[0]
	}
	if same {
		return ""
	}
	h := sha256.Sum256(append([]byte("eqoa device\x00"), id...))
	return hex.EncodeToString(h[:8])
}

func (h *SupportHandler) handleDevice(sess *session.Session, msg *protocol.Message) error {
	if d := deviceOf(msg.Data()); d != "" {
		sess.SetDevice(d)
	}
	return nil
}

// boxDevicePlayers groups the characters by the player behind them, for sure:
// one account's, and one device's.
func boxDevicePlayers(all []BoxedCharacter, exempt map[int]string) [][]BoxedCharacter {
	return boxGroup(all, func(c BoxedCharacter) []string {
		keys := []string{fmt.Sprint("account ", c.Account)}
		if _, free := exempt[c.Account]; !free && c.Device != "" {
			keys = append(keys, "device "+c.Device)
		}
		return keys
	})
}

const (
	// boxNear is how far apart two characters that stand together are at most.
	boxNear = 60.0
	// boxCameWithin is how close their logins are when they came together.
	boxCameWithin = time.Minute
	// boxSettle is how long after the watch began a login says nothing: a
	// restart brings everyone back at once, a family too.
	boxSettle = 5 * time.Minute
	// boxPairSeen is how many passes two are watched before anything is said
	// of them (ten minutes), and boxFightSeen how many of a fight.
	boxPairSeen  = int(10 * time.Minute / boxingEvery)
	boxFightSeen = int(time.Minute / boxingEvery)
)

// boxPair is what was seen of two characters on one address.
type boxPair struct {
	seen, near, fight, same int // passes: both there, standing together, either fighting, both the same creature
	came                    bool
}

// together is whether the two play side by side: near each other four passes in
// five, and on the same creature in half the fights, or logged in together.
func (p *boxPair) together() bool {
	return p.seen >= boxPairSeen && p.near*5 >= p.seen*4 &&
		(p.came || p.fight >= boxFightSeen && p.same*2 >= p.fight)
}

// boxWatch keeps what the characters on one address do, while they are there.
type boxWatch struct {
	began time.Time
	came  map[uint32]time.Time // zero: there before the watch had settled (boxSettle)
	pairs map[[2]uint32]*boxPair
}

func pairKey(a, b uint32) [2]uint32 { return [2]uint32{min(a, b), max(a, b)} }

// look is one pass over everyone in the world.
func (w *boxWatch) look(now time.Time, all []BoxedCharacter) {
	if w.came == nil {
		w.began, w.came, w.pairs = now, map[uint32]time.Time{}, map[[2]uint32]*boxPair{}
	}
	here, at := map[uint32]bool{}, map[string][]BoxedCharacter{}
	for _, c := range all {
		here[c.Character] = true
		if _, ok := w.came[c.Character]; !ok {
			var t time.Time
			if now.Sub(w.began) >= boxSettle {
				t = now
			}
			w.came[c.Character] = t
		}
		if c.addr != "" {
			at[c.addr] = append(at[c.addr], c)
		}
	}
	for c := range w.came {
		if !here[c] {
			delete(w.came, c)
		}
	}
	for k := range w.pairs {
		if !here[k[0]] || !here[k[1]] {
			delete(w.pairs, k)
		}
	}
	for _, cs := range at {
		for i, a := range cs {
			for _, b := range cs[i+1:] {
				if a.Account == b.Account || a.Device != "" && a.Device == b.Device {
					continue // one player's already
				}
				k := pairKey(a.Character, b.Character)
				p := w.pairs[k]
				if p == nil {
					ta, tb := w.came[a.Character], w.came[b.Character]
					p = &boxPair{came: !ta.IsZero() && !tb.IsZero() && ta.Sub(tb).Abs() <= boxCameWithin}
					w.pairs[k] = p
				}
				p.seen++
				if a.World == b.World && math.Hypot(a.X-b.X, a.Z-b.Z) <= boxNear {
					p.near++
				}
				if a.Fighting != "" || b.Fighting != "" {
					p.fight++
					if a.Fighting == b.Fighting {
						p.same++
					}
				}
			}
		}
	}
}

// BoxParty is several players on one address who play side by side.
type BoxParty struct {
	Players [][]BoxedCharacter
}

// parties joins the players whose characters play side by side. An exempt account's
// is joined to no one.
func (w *boxWatch) parties(players [][]BoxedCharacter, exempt map[int]string) []BoxParty {
	of := map[uint32]int{}
	for i, p := range players {
		for _, c := range p {
			if _, free := exempt[c.Account]; !free {
				of[c.Character] = i
			}
		}
	}
	parent := make([]int, len(players))
	for i := range parent {
		parent[i] = i
	}
	root := func(i int) int {
		for parent[i] != i {
			i = parent[i]
		}
		return i
	}
	for k, p := range w.pairs {
		a, okA := of[k[0]]
		b, okB := of[k[1]]
		if okA && okB && p.together() {
			a, b = root(a), root(b)
			parent[max(a, b)] = min(a, b)
		}
	}
	by := map[int][][]BoxedCharacter{}
	for i, p := range players {
		by[root(i)] = append(by[root(i)], p)
	}
	var out []BoxParty
	for i := range players { // in the players' order
		if len(by[i]) > 1 {
			out = append(out, BoxParty{by[i]})
		}
	}
	return out
}

// BoxDevices is who plays several characters, by the device.
type BoxDevices struct {
	Players  [][]BoxedCharacter // one player's each, for sure, the most characters first
	Parties  []BoxParty
	NoDevice int // characters whose client sent none: known by their account alone
	All      int
}

// Sizes is how many have one, two, three, four, and five or more characters.
func (d BoxDevices) Sizes() (n [5]int) {
	for _, g := range d.Players {
		n[min(len(g), len(n))-1]++
	}
	return n
}

// Devices is who is in the world now, by the device; the staff only with
// staffToo.
func (b *Boxing) Devices(staffToo bool) (d BoxDevices, err error) {
	exempt, err := b.db.BoxExempt()
	if err != nil {
		return d, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	all := b.characters(staffToo)
	d.All = len(all)
	for _, c := range all {
		if c.Device == "" {
			d.NoDevice++
		}
	}
	d.Players = boxDevicePlayers(all, exempt)
	d.Parties = b.watch.parties(d.Players, exempt)
	return d, nil
}

// look watches who plays together, whether there is a rule or not.
func (b *Boxing) look(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.watch.look(now, b.characters(true))
}

// sayDevices is the minute's line, beside the "Boxes:" one, which goes by the
// connection: the two are compared before anything goes by the device.
func (b *Boxing) sayDevices() {
	d, err := b.Devices(true)
	if err != nil {
		log.Printf("Boxing: the devices: %v", err)
		return
	}
	n := d.Sizes()
	log.Printf("Box devices: %d single, %d dual, %d tri, %d quad, %d five or more; %d parties on several devices; %d of %d characters sent a device",
		n[0], n[1], n[2], n[3], n[4], len(d.Parties), d.All-d.NoDevice, d.All)
}
