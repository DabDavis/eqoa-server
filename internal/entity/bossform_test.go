package entity

import (
	"encoding/binary"
	"testing"
	"time"
)

// A boss keeps its own body under the Transmutive Potion (the owner, 2026-12-19:
// "bosses cannot lose form"): its debuffs land, the rat's body does not, and the rat's
// icon is over its head while they last (bossform.go, npcoverhead.go). The control: the
// same creature not a boss turns into the rat and carries no icon.
func TestBossKeepsItsBodyUnderTheRatPotion(t *testing.T) {
	for _, boss := range []bool{true, false} {
		c := bodyRig(t)
		c.npc.listedRaidBoss = boss
		if r := c.use(t, transmuter(), c.npcO, 0); r != "" {
			t.Fatalf("boss %v: refused: %q", boss, r)
		}
		m, _ := npcBody(c.npc)
		if len(c.npc.Effects) != 1 {
			t.Fatalf("boss %v: %d effects, want the potion's", boss, len(c.npc.Effects))
		}
		ae := c.npc.Effects[0]
		if ae.Mods.Str >= 0 || ae.Mods.AC >= 0 {
			t.Errorf("boss %v: the debuffs did not land: %+v", boss, ae.Mods)
		}
		if boss {
			if m != testFleshBody {
				t.Errorf("the boss shows %#x, want its own %#x", m, testFleshBody)
			}
			if ae.Overhead != bossOverheadRat {
				t.Errorf("the boss's icon %#x, want the rat's %#x", ae.Overhead, bossOverheadRat)
			}
		} else {
			if m != testRatBody {
				t.Errorf("a creature not a boss shows %#x, want the rat's %#x", m, testRatBody)
			}
			if ae.Overhead != 0 {
				t.Errorf("a creature not a boss carries icon %#x", ae.Overhead)
			}
		}
	}
}

// A client that asked is sent the boss's rat icon by the id its channel carries, and
// the empty set once the potion has run out; one that did not ask is sent nothing.
func TestOverheadIconsGoToClientsThatAsk(t *testing.T) {
	c := bodyRig(t)
	c.npc.listedRaidBoss = true
	c.use(t, transmuter(), c.npcO, 0)
	c.w.mu.Lock()
	set := c.w.npcOverheadLocked(c.sess, c.t0)
	c.w.mu.Unlock()
	if len(set) != 1 || set[0].icon != bossOverheadRat {
		t.Fatalf("set %+v, want the boss's rat", set)
	}
	body := encodeNPCOverhead(set)
	if len(body) != 10 || body[0] != 1 || binary.LittleEndian.Uint32(body[1:5]) != set[0].id ||
		body[5] != 1 || binary.LittleEndian.Uint32(body[6:10]) != bossOverheadRat {
		t.Errorf("body % x", body)
	}
	c.tick(25 * time.Second)
	c.w.mu.Lock()
	after := c.w.npcOverheadLocked(c.sess, c.t0.Add(25*time.Second))
	c.w.mu.Unlock()
	if len(after) != 0 {
		t.Errorf("after the potion's 24 s: %+v", after)
	}
}
