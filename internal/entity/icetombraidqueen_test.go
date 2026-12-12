package entity

import (
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
)

func TestIcetombQueenDialogueAndPunch(t *testing.T) {
	r, in, king := icetombRaidRig(t, 1)
	w, f := r.w, in.icetomb
	queen, sess := w.NPCs[f.raid.queen], r.ss[0]
	sess.AcceptCutscenes()
	sess.AcceptDungeonAnnouncements()
	vis := GetOrCreateVisibility(sess)
	vis.ChannelEntity[1], vis.ChannelObjectID[1] = queen.ServerID, 71
	vis.ChannelEntity[2], vis.ChannelObjectID[2] = king.ServerID, 72
	drain(sess)

	announcements := func() []string {
		var lines []string
		for _, msg := range drain(sess) {
			if opOfMsg(msg) != protocol.OpcodeCutscene || len(msg) < 10 || msg[2] != protocol.DungeonAnnounceLine {
				continue
			}
			if msg[3] != king.World || binary.LittleEndian.Uint32(msg[4:]) != in.id {
				t.Fatalf("announcement sent to the wrong world or instance: %x", msg)
			}
			lines = append(lines, string(msg[10:]))
		}
		return lines
	}
	f.raid.stage = icetombShieldEast
	w.icetombShieldBreakLocked(in, king, r.now)
	if got := announcements(); !slices.Equal(got, []string{king.Name + ": Enough, I'll take your precious queen down myself"}) {
		t.Fatalf("at the east shield break, got %q", got)
	}

	route := f.config.Raid.QueenRoute
	last := route[len(route)-1]
	king.X, king.Y, king.Z = last[0], last[1], last[2]
	f.raid.stage, f.raid.routeNext = icetombWalkToQueen, len(route)-1
	arrival := r.now.Add(icetombAnnounceTime)
	w.stepIcetombQueenLocked(in, king, arrival)
	if got := announcements(); !slices.Equal(got, []string{icetombQueenName + ": Assist me heroes, I'll face him, keep me healed!"}) {
		t.Fatalf("when the King reaches the Queen, got %q", got)
	}

	punches := func() int {
		var count int
		for _, cast := range castsIn(drain(sess)) {
			if cast.caster != 71 {
				continue
			}
			if cast.target != 72 || cast.fx != HashResourceID("Attack1") {
				t.Fatalf("expected the Queen's punch to target the King: %+v", cast)
			}
			count++
		}
		return count
	}
	fight := arrival.Add(icetombHealGraceTime)
	w.stepIcetombQueenLocked(in, king, fight.Add(-time.Millisecond))
	if punches() != 0 {
		t.Fatal("the Queen punched before her healing grace ended")
	}
	kingHP := king.HP
	for _, tick := range []struct {
		after time.Duration
		want  int
	}{{0, 1}, {time.Second, 0}, {SwingDelay(0), 1}} {
		w.stepIcetombQueenLocked(in, king, fight.Add(tick.after))
		if count := punches(); count != tick.want {
			t.Fatalf("at %s, got %d punches, want %d", tick.after, count, tick.want)
		}
	}
	if king.HP != kingHP || queen.CurrentEnemy != 0 || len(queen.Threats) != 0 {
		t.Fatal("the Queen's animation changed combat state")
	}
}

func TestIcetombQueenFailureReturnsParty(t *testing.T) {
	for _, wipe := range []bool{false, true} {
		name := "Queen falls"
		if wipe {
			name = "party wipes"
		}
		t.Run(name, func(t *testing.T) {
			r, in, king := icetombRaidRig(t, 4)
			w, f := r.w, in.icetomb
			queen := w.NPCs[f.raid.queen]
			living, dead, visitor, other := r.ps[0], r.ps[1], r.ps[2], r.ps[3]
			for _, p := range r.ps {
				w.putAtLocked(p, king.World, queen.X, queen.Y, queen.Z)
			}
			visitor.raidVisit = in.id
			other.Instance++
			dead.HP, dead.DiedAt = 0, r.now
			if wipe {
				living.HP, living.DiedAt = 0, r.now
			} else {
				queen.HP, queen.Dead = 0, true
			}
			f.started, f.raid.stage = true, icetombQueenFight
			w.icetombBreakRampLocked(in)
			king.HP = icetombHP(king, 30)
			w.stepIcetombRaidLocked(in, r.now)
			w.stepIcetombRaidLocked(in, r.now.Add(time.Millisecond))

			entrance := w.dungeons.defs[in.def].Entrance
			arrivals := r.land()
			if wipe && len(arrivals) != 0 {
				t.Fatal("dead players were sent a living player's teleport")
			}
			if !wipe && (len(arrivals) != 1 || arrivals[0].P != living ||
				arrivals[0].To.World != king.World || arrivals[0].To.X != entrance.X ||
				arrivals[0].To.Y != entrance.Y || arrivals[0].To.Z != entrance.Z ||
				!arrivals[0].HasFacing || arrivals[0].Facing != entrance.Facing || living.Instance != in.id) {
				t.Fatalf("expected a single return to this instance's entrance: %+v", arrivals)
			}
			pending := w.playerRespawnSystem(r.now.Add(PlayerRespawnDelay))
			want := 1
			if wipe {
				want++
			}
			if len(pending) != want {
				t.Fatalf("got %d normal respawns, want %d", len(pending), want)
			}
			for _, respawn := range pending {
				p := respawn.p
				to, facing, ok := w.TakeIcetombRespawn(p.ServerID)
				if !ok || to.World != king.World || to.X != entrance.X || to.Y != entrance.Y || to.Z != entrance.Z ||
					facing != entrance.Facing || p.HP != p.MaxHP || p.Instance != in.id {
					t.Fatalf("respawn should remain in the instance at its entrance: %+v, %v", to, ok)
				}
				if _, _, again := w.TakeIcetombRespawn(p.ServerID); again {
					t.Fatal("the respawn override was used twice")
				}
			}
			if f.started || f.raid.stage != icetombOpening || len(f.raid.ramp) == 0 ||
				king.HP != king.MaxHP || queen.Dead || queen.HP != queen.MaxHP {
				t.Fatal("the encounter did not reset after the failure")
			}
		})
	}
}
