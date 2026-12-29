package handlers

import (
	"math"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// levelGround is level ground at one height in every world.
type levelGround float32

func (g levelGround) Floor(uint8, float32, float32, float32) (float32, bool) { return float32(g), true }
func (g levelGround) Stand(uint8, float32, float32, float32) (float32, bool, bool, bool) {
	return float32(g), false, false, true
}
func (g levelGround) Support(_ uint8, _, y, _, up, down float32) (float32, bool) {
	return float32(g), float32(g) <= y+up && float32(g) >= y-down
}
func (levelGround) Blocked(uint8, float32, float32, float32, float32, float32, float32) (string, bool) {
	return "", false
}
func (levelGround) Knows(uint8) bool { return true }

// standOn puts a player who isn't at the keys on (x, y, z) of world, as a login does: under the world's lock, for the
// quests' own worker reads the players meanwhile.
func standOn(w *entity.World, world uint8, x, y, z float32) *entity.Player {
	return w.CreatePlayer(nil, &database.CharacterRecord{ServerID: 88001, CharName: "Stander", Level: 20, World: int(world), X: x, Y: y, Z: z})
}

// Whatever sets a player down in a place somebody stands on sets it down beside them: Return Home and a death, a
// travel NPC's trip, a quest's teleport, a GM trigger's, a resurrection. The control of each: the place itself with
// nobody on it.
func TestEveryTripLandsBesideWhoeverStandsThere(t *testing.T) {
	for _, taken := range []bool{false, true} {
		name := "free"
		if taken {
			name = "taken"
		}
		// check: the trip meant for (x, z) of w's world put p there, or beside, and told its client the same place
		check := func(t *testing.T, p *entity.Player, x, z float32) {
			t.Helper()
			d := math.Hypot(float64(p.X-x), float64(p.Z-z))
			if !taken && d > 0.01 {
				t.Errorf("landed %.2f off a free place", d)
			}
			if taken && (d < 1.2 || d > 3) {
				t.Errorf("landed %.2f from whoever stands there", d)
			}
		}
		t.Run("home "+name, func(t *testing.T) {
			tw := newTalkWorld(t, 23594, 6304)
			tw.w.SetGround(levelGround(32.6))
			tw.w.SetBind(tw.p.ServerID, entity.Bind{Set: true, World: 0, X: 23597, Y: 32.6, Z: 6300, By: "Spiritmaster Savi"})
			if taken {
				standOn(tw.w, 0, 23597, 32.6, 6300)
			}
			(&CharacterHandler{gameWorld: tw.w}).gatePlayer(tw.s, tw.p)
			check(t, tw.p, 23597, 6300)
			if x, z, _, ok := teleported(tw.s); !ok || x != tw.p.X || z != tw.p.Z {
				t.Errorf("the client was sent to (%.2f, %.2f) (%v), the player stands at (%.2f, %.2f)", x, z, ok, tw.p.X, tw.p.Z)
			}
		})
		t.Run("a travel NPC "+name, func(t *testing.T) {
			r, _, tp := teleRig(t)
			r.gw.SetGround(levelGround(61.62))
			if taken {
				standOn(r.gw, 0, 4860, 61.62, 4765)
			}
			pickPath(t, r, tp, "Raids", "Tunaria and the Isle of Dread", "Lady Vox, Permafrost (60)")
			check(t, r.pa, 4860, 4765)
		})
		t.Run("a quest "+name, func(t *testing.T) {
			f := newQuestFixture(t)
			f.tw.w.SetGround(levelGround(60))
			f.exec(`INSERT INTO quests (questid, name, enabled, giver, events) VALUES (90, 'Away', 1, 'Malsis',
				'[{"on":"accept","do":"teleport","world":0,"x":25500,"y":60,"z":15800}]')`)
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (90, 1, 'talk', 'Malsis', 'Talk.')`)
			f.qe.Reload()
			if taken {
				standOn(f.tw.w, 0, 25500, 60, 15800)
			}
			if _, err := f.qe.SetCharacterQuest(f.sid, 90, QuestGive, 0); err != nil {
				t.Fatal(err)
			}
			check(t, f.tw.p, 25500, 15800)
		})
		t.Run("a trigger "+name, func(t *testing.T) {
			w := newTrigWorld(t)
			w.gw.SetGround(levelGround(50))
			if taken {
				standOn(w.gw, 0, 24000, 50, 14000)
			}
			w.set(20, "Port", "near", 50, `[{"do":"teleport","world":0,"x":24000,"y":50,"z":14000}]`)
			if _, err := w.fire(20); err != nil {
				t.Fatal(err)
			}
			check(t, w.gp, 24000, 14000)
			// and the next of those moved beside the first
			o := w.gw.SessionPlayer(w.ps)
			if d := math.Hypot(float64(o.X-w.gp.X), float64(o.Z-w.gp.Z)); d < 1.2 || d > 4 {
				t.Errorf("the second landed %.2f from the first", d)
			}
		})
		t.Run("a resurrection "+name, func(t *testing.T) {
			f := newRespawnFixture(t, 3, 4768, 100, 4500)
			f.w.SetGround(levelGround(104))
			now := time.Now()
			f.p.Debt = 10000
			f.p.Rez = entity.RezChance{Debt: 10000, Until: now.Add(10 * time.Minute), Placed: true, World: 3, X: 4768, Y: 100, Z: 4500}
			caster := &entity.Player{ServerID: 9002, CharServerID: 43, Name: "Sloth", Level: 50, HP: 900, MaxHP: 900, Size: 1, World: 3, X: 4791, Y: 104, Z: 4511}
			f.w.Players[caster.ServerID] = caster
			if taken { // over whom it is offered; else the caster's own place is known to nobody's client
				f.w.SpatialIndex.Insert(caster.ServerID, caster.X, caster.Z)
			}
			f.p.RezReturn = entity.RezReturn{Kind: entity.RezHere, World: 3, X: 4790, Y: 104, Z: 4510, Until: now.Add(time.Minute), Caster: "Sloth",
				CasterID: caster.ServerID, Spell: "Revive", Pct: 20, At: now}
			m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeSummonAnswer)
			m.SetData([]byte{1})
			if err := f.h.handleRezAnswer(f.sess, m); err != nil {
				t.Fatal(err)
			}
			check(t, f.p, caster.X, caster.Z)
		})
	}
}

// A group's portal (a wizard's) sets its members down side by side and beside whoever stands at its place, none on
// another's head.
func TestAGroupsPortalLandsSideBySide(t *testing.T) {
	s := newWizardBook(t, true).scene(t)
	g := s.gates["sslathis portal"]
	s.c.gw.SetGround(levelGround(g.Y))
	stander := standOn(s.c.gw, g.World, g.X, g.Y, g.Z)
	near, mid := s.join("Near", 3), s.join("Mid", 6)
	s.group(near, mid)
	var id int
	for _, sp := range wizardTeleports {
		if sp.name == "Sslathis Portal" {
			id = sp.id
		}
	}
	s.learn(id, 1)
	s.cast(1, id)
	ps := []*entity.Player{stander, s.wiz.p, near.p, mid.p}
	for i, p := range ps {
		if d := math.Hypot(float64(p.X-g.X), float64(p.Z-g.Z)); d > 6 {
			t.Errorf("%s stands %.1f from the portal's place", p.Name, d)
		}
		for _, o := range ps[:i] {
			if d := math.Hypot(float64(p.X-o.X), float64(p.Z-o.Z)); d < 1.2 {
				t.Errorf("%s landed %.2f from %s", p.Name, d, o.Name)
			}
		}
	}
}
