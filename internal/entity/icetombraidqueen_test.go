package entity

import (
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/cutscene"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

func checkIcetombLines(t *testing.T, sess *session.Session, king *NPC, want ...string) {
	t.Helper()
	var lines []string
	for _, msg := range drain(sess) {
		if opOfMsg(msg) != protocol.OpcodeCutscene || len(msg) < 10 || msg[2] != protocol.DungeonAnnounceLine {
			continue
		}
		if msg[3] != king.World || binary.LittleEndian.Uint32(msg[4:]) != king.Instance || binary.LittleEndian.Uint16(msg[8:]) != 7000 {
			t.Fatalf("wrong world, instance or duration for announcement: %x", msg)
		}
		lines = append(lines, string(msg[10:]))
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("got announcements %q, want %q", lines, want)
	}
}

func TestIcetombRaidIntroAndLastWords(t *testing.T) {
	r, in, king := icetombRaidRig(t, 2)
	w := r.w
	scene, err := cutscene.Load("../../tools/cutscenes/icetomb.json")
	if err != nil {
		t.Fatal(err)
	}
	w.dungeons.defs[in.def].Intro = scene
	for i, s := range r.ss {
		s.AcceptCutscenes()
		s.AcceptDungeonAnnouncements()
		w.reserveDungeonIntroLocked(r.ps[i], in, s, r.now, true)
		w.ArmDungeonIntro(s)
	}
	a, b := r.ss[0], r.ss[1]
	skip := in.intro.Viewers[r.ps[0].CharServerID].Ticket
	watch := in.intro.Viewers[r.ps[1].CharServerID].Ticket
	w.DungeonIntroReply(b, 2, in.id, watch, r.now)
	checkIcetombLines(t, b, king)
	const plea = "The Red Queen: Help me heroes, he's got me locked in here"
	w.DungeonIntroReply(a, 4, in.id, skip, r.now)
	checkIcetombLines(t, a, king, plea)
	checkIcetombLines(t, b, king)
	end := r.now.Add(time.Duration(scene.Duration()) * time.Millisecond)
	w.DungeonIntroReply(b, 4, in.id, watch, end)
	w.DungeonIntroReply(b, 4, in.id, watch, end)
	checkIcetombLines(t, b, king, plea)
	checkIcetombLines(t, a, king)

	w.killNPC(king)
	w.encounterSystem(end.Add(time.Second))
	w.encounterSystem(end.Add(2 * time.Second))
	for _, s := range r.ss {
		checkIcetombLines(t, s, king, "The Named King: At last, I'll tell the world my name! It... it... it's....")
	}
}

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

	f.raid.stage = icetombShieldEast
	w.icetombShieldBreakLocked(in, king, r.now)
	checkIcetombLines(t, sess, king, king.Name+": Enough, I'll take your precious queen down myself")

	route := f.config.Raid.QueenRoute
	last := route[len(route)-1]
	king.X, king.Y, king.Z = last[0], last[1], last[2]
	f.raid.stage, f.raid.routeNext = icetombWalkToQueen, len(route)-1
	arrival := r.now.Add(icetombAnnounceTime)
	w.stepIcetombQueenLocked(in, king, arrival)
	checkIcetombLines(t, sess, king, icetombQueenName+": Assist me heroes, I'll face him, keep me healed!")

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
					facing != entrance.Facing || p.HP != p.MaxHPNow()/5 || p.Instance != in.id {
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
