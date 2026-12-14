package entity

import (
	"encoding/json"
	"testing"
	"time"
)

func TestIcetombKingSummonsKiterIntoMelee(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, p, other := r.w, r.ps[0], r.ps[1]
	w.addThreatLocked(b, p.ServerID, 50)
	w.addThreatLocked(b, other.ServerID, 10)
	// Keep the player ahead of the moving King even after each chase step.
	for tick := 0; tick <= 51; tick++ {
		now := r.now.Add(time.Duration(tick) * 100 * time.Millisecond)
		w.PlaceRespawn(p.ServerID, b.X, b.Y, b.Z+20, b.World)
		w.aiSystem(now)
		w.stepIcetombRaidLocked(in, now)
		if tick <= 50 && len(w.gates.due) != 0 {
			t.Fatalf("summoned too early at %v", now.Sub(r.now))
		}
	}
	if len(w.gates.due) != 1 || w.gates.due[0].P != p || w.gates.due[0].Sess != r.ss[0] {
		t.Fatalf("want only the current target after five seconds, got %d travels", len(w.gates.due))
	}
	// Use the same destination and placement as the gate handler.
	tr := w.gates.due[0]
	w.gates.due = nil
	to := w.GateRingSpot(tr.To, tr.Ring)
	_, changed, ok := w.PlaceRespawn(p.ServerID, to.X, to.Y, to.Z, to.World)
	if !ok || changed || p.Instance != in.id || !inMeleeReach(b, p.X, p.Y, p.Z) || b.CurrentEnemy != p.ServerID {
		t.Fatal("summon lost the target or landed outside the King's melee reach")
	}
	before := p.HP
	for tick := 52; tick <= 90 && p.HP == before; tick++ {
		w.aiSystem(r.now.Add(time.Duration(tick) * 100 * time.Millisecond))
	}
	if p.HP >= before {
		t.Fatal("the King's normal melee never hit the summoned player")
	}
}

func TestIcetombKingSummonTiming(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, p, q := r.w, r.ps[0], r.ps[1]
	p.X, p.Y, p.Z = b.X+20, b.Y, b.Z
	q.X, q.Y, q.Z = b.X-20, b.Y, b.Z
	w.addThreatLocked(b, p.ServerID, 50)
	step := func(ms int, want *Player) {
		t.Helper()
		w.stepIcetombRaidLocked(in, r.now.Add(time.Duration(ms)*time.Millisecond))
		if want == nil {
			if len(w.gates.due) != 0 {
				t.Fatalf("unexpected summon at %dms", ms)
			}
			return
		}
		if len(w.gates.due) != 1 || w.gates.due[0].P != want {
			t.Fatalf("expected a summon of %s at %dms", want.Name, ms)
		}
		w.gates.due = nil
	}
	step(0, nil)
	p.X = b.X + npcReach(b)
	step(4900, nil) // back in melee, exactly at the boundary
	p.X = b.X + 20
	step(5100, nil)
	w.addThreatLocked(b, q.ServerID, 100)
	step(9900, nil) // a different player takes aggro
	step(14900, nil)
	step(14901, q)
	if !in.icetomb.kit.summon.Ready.Equal(r.now.Add(19901 * time.Millisecond)) {
		t.Fatal("cooldown must start at the actual summon")
	}
	w.addThreatLocked(b, p.ServerID, 200)
	step(15000, nil)
	step(19900, nil)
	step(20000, nil)
	step(20001, p)
	w.icetombResetRaidLocked(in, b)
	if in.icetomb.kit.summon != (icetombSummon{}) {
		t.Fatal("a wipe carried summon state into the next pull")
	}
}

func TestIcetombKingSummonInterrupted(t *testing.T) {
	for _, reason := range []string{"shield", "queen", "breath", "lost aggro", "pet", "dead", "visitor", "other copy", "travel", "loading"} {
		t.Run(reason, func(t *testing.T) {
			r, in, b := icetombRaidRig(t, 2)
			w, p, f := r.w, r.ps[0], in.icetomb
			p.X, p.Y, p.Z = b.X+20, b.Y, b.Z
			w.addThreatLocked(b, p.ServerID, 50)
			w.stepIcetombRaidLocked(in, r.now)
			now := r.now.Add(6 * time.Second)
			switch reason {
			case "shield":
				f.raid.stage = icetombShieldWest
			case "queen":
				f.raid.stage = icetombQueenFight
			case "breath":
				f.kit.pauseFrom, f.kit.pauseUntil = now, now.Add(time.Second)
			case "lost aggro":
				b.CurrentEnemy = 0
			case "pet":
				pet := &NPC{ServerID: w.allocFreeIDLocked(), World: b.World, Instance: in.id, HP: 100, Owner: p.ServerID}
				w.putNPCLocked(pet)
				b.CurrentEnemy = pet.ServerID
			case "dead":
				p.HP = 0
			case "visitor":
				p.raidVisit = in.id
			case "other copy":
				p.Instance++
			case "travel":
				w.gates.due = append(w.gates.due, GateTravel{P: p})
			case "loading":
				r.ss[0].HoldStateChannels(time.Minute)
			}
			pending := len(w.gates.due)
			w.stepIcetombRaidKitLocked(in, b, now)
			if len(w.gates.due) != pending || f.kit.summon != (icetombSummon{}) {
				t.Fatal("interrupted chase summoned a player or kept its timer")
			}
		})
	}
}

func TestIcetombKingSummonKeep(t *testing.T) {
	r, in, b := icetombRaidRig(t, 1)
	w, p := r.w, r.ps[0]
	p.X, p.Y, p.Z = b.X+20, b.Y, b.Z
	w.addThreatLocked(b, p.ServerID, 50)
	w.stepIcetombRaidLocked(in, r.now)
	w.stepIcetombRaidLocked(in, r.now.Add(6*time.Second))
	w.gates.due = nil
	w.stepIcetombRaidLocked(in, r.now.Add(7*time.Second))
	data, err := json.Marshal(w.keepIcetombLocked(in.icetomb, r.now.Add(9*time.Second)))
	if err != nil {
		t.Fatal(err)
	}
	var state keptIcetomb
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	r2, in2, b2 := icetombRaidRig(t, 1)
	p2 := r2.ps[0]
	p2.X, p2.Y, p2.Z = b2.X+20, b2.Y, b2.Z
	pause := 30 * time.Second
	r2.w.resumeIcetombLocked(in2, &state, nil, pause)
	s := in2.icetomb.kit.summon
	if s.TargetChar != p2.CharServerID || !s.Since.Equal(r.now.Add(pause+7*time.Second)) ||
		!s.Ready.Equal(r.now.Add(pause+11*time.Second)) {
		t.Fatalf("restart failed to pause the chase and cooldown: %+v", s)
	}
}
