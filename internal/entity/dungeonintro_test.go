package entity

import (
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/cutscene"
	"github.com/eqoa/server/internal/session"
)

func introRig(t *testing.T, n int) *dungeonsRig {
	r := newDungeons(t, n)
	defs := dungeonsTestDefs()
	defs[0].Intro = &cutscene.Scene{Version: 1, Title: "Test", TitleAt: 400, Frames: []cutscene.Frame{
		{Eye: cutscene.Point{1000, 54, 1150}, Look: cutscene.Point{1000, 53, 1100}},
		{At: 1000, Eye: cutscene.Point{950, 55, 951}, Look: cutscene.Point{990, 51, 950}},
	}}
	r.w.SetDungeons(true, 14, defs, DungeonSettings{})
	r.w.dungeons.clock = func() time.Time { return r.now }
	return r
}

func TestDungeonIntroIndependentLoadsAndPullGate(t *testing.T) {
	r := introRig(t, 4)
	w := r.w
	r.group(r.ps[0], r.ps[1], r.ps[2])
	for _, i := range []int{0, 1} {
		r.ss[i].AcceptCutscenes()
	}
	for i := range r.ss {
		if why, ok := w.DungeonEnter(r.ss[i], "guk", r.now); !ok {
			t.Fatal(why)
		}
	}
	p, q := r.ps[0], r.ps[1]
	in := w.dungeons.insts[p.Instance]
	other := r.ps[3].Instance
	if len(in.intro.Viewers) != 2 || w.introHeldLocked(14, other) || w.introHeldLocked(0, in.id) {
		t.Fatal("wrong participants or instance scope")
	}
	r.land()
	for _, s := range r.ss {
		w.ArmDungeonIntro(s)
	}
	a, b := in.intro.Viewers[p.CharServerID], in.intro.Viewers[q.CharServerID]
	if a.Phase != 1 || b.Phase != 1 || a.Ticket == b.Ticket {
		t.Fatal("each entrant needs a separate load ticket")
	}
	w.DungeonIntroReply(r.ss[0], 2, in.id, a.Ticket, r.now)
	w.DungeonIntroReply(r.ss[0], 2, in.id, a.Ticket, r.now.Add(time.Millisecond*400))
	if in.intro.Viewers[q.CharServerID].Phase != 1 || !in.intro.Viewers[p.CharServerID].Started.Equal(r.now) {
		t.Fatal("one ready/repeated load changed another clock or replayed the shot")
	}
	if x, z := w.introViewLocked(p, r.now.Add(time.Second)); x != 950 || z != 951 || p.X != 1000 || p.Z != 1150 {
		t.Fatal("camera interest should move, the body should stand")
	}
	w.DungeonIntroReply(r.ss[0], 4, in.id, b.Ticket, r.now)
	w.DungeonIntroReply(r.ss[1], 4, other, b.Ticket, r.now)
	if len(in.intro.Viewers) != 2 {
		t.Fatal("a foreign ticket cleared a viewer")
	}
	w.DungeonIntroReply(r.ss[0], 4, in.id, a.Ticket, r.now)
	n := r.copies(in.id)["froglok vis knight"]
	const target = uint32(0x01000001)
	vis := GetOrCreateVisibility(r.ss[2])
	vis.ChannelEntity[0], vis.ChannelObjectID[0] = n.ServerID, target
	if len(in.intro.Viewers) != 1 || !w.introHeldLocked(14, in.id) {
		t.Fatal("first finisher opened the pull")
	}
	if introNear(w, in.id, p.X, p.Z) {
		t.Fatal("approaching the fight fired its proximity trigger")
	}
	w.mu.Lock()
	if w.threatensLocked(n, p) || w.engageLocked(r.ss[2], r.ps[2], target, Swing{}, r.now) {
		t.Fatal("a player can pull while a slower client loads")
	}
	if _, why := w.castTargetsLocked(r.ss[0], p, &CastSpell{Def: SpellDef{Harmful: true}}, 0); why != introWaitLine {
		t.Fatal("harmful cast was accepted")
	}
	w.addThreatLocked(n, p.ServerID, 10)
	pet := &NPC{World: 14, Instance: in.id}
	if w.npcsShareLocked(pet, n) || n.CurrentEnemy != 0 {
		t.Fatal("followers or enemy proximity pulled")
	}
	if k, h := w.mercHitTookAsLocked(&mercState{}, n, 100, numberMelee, hitClassOf(numberMelee), r.now); k || h != 0 {
		t.Fatal("mercenary hit landed")
	}
	if k, h := w.petHitTookAsLocked(&petState{}, n, 100, r.now, true, numberMelee, hitClassOf(numberMelee)); k || h != 0 {
		t.Fatal("pet hit landed")
	}
	w.mu.Unlock()
	w.DungeonIntroReply(r.ss[1], 2, in.id, b.Ticket, r.now.Add(5*time.Second))
	w.DungeonIntroReply(r.ss[1], 4, in.id, b.Ticket, r.now.Add(6*time.Second))
	if w.introHeldLocked(14, in.id) || !introNear(w, in.id, p.X, p.Z) {
		t.Fatal("final completion must reopen the fight")
	}
	w.mu.Lock()
	w.addThreatLocked(n, p.ServerID, 10)
	normal := n.CurrentEnemy != 0 && w.npcsShareLocked(pet, n) && w.engageLocked(r.ss[2], r.ps[2], target, Swing{}, r.now)
	w.mu.Unlock()
	if !normal {
		t.Fatal("normal combat did not resume")
	}
	w.ArmDungeonIntro(r.ss[0])
	if _, ok := w.DungeonEnter(r.ss[0], "guk", r.now); !ok || len(in.intro.Viewers) != 0 {
		t.Fatal("repeat entry replayed")
	}
}

func TestDungeonIntroIsolatedCopiesAndReconnect(t *testing.T) {
	r := introRig(t, 2)
	w := r.w
	for _, s := range r.ss {
		s.AcceptCutscenes()
		if why, ok := w.DungeonEnter(s, "guk", r.now); !ok {
			t.Fatal(why)
		}
	}
	a, b := w.dungeons.insts[r.ps[0].Instance], w.dungeons.insts[r.ps[1].Instance]
	if a.id == b.id || !w.introHeldLocked(14, a.id) || !w.introHeldLocked(14, b.id) {
		t.Fatal("each party reserves its own copy")
	}
	char := r.ps[0].CharServerID
	first := a.intro.Viewers[char]
	r.land()
	w.DungeonIntroLogin(r.ss[0], false, r.now)
	if a.intro.Viewers[char].Phase != 0 {
		t.Fatal("a repeated offer armed a pending teleport")
	}
	w.ArmDungeonIntro(r.ss[0])
	w.ArmDungeonIntro(r.ss[1])
	w.DungeonIntroReply(r.ss[0], 2, a.id, first.Ticket, r.now)
	// Reproduce a kept viewer whose new connection has no reliable queue.
	kept := a.intro.snapshot()
	a.intro = *kept
	mgr := session.NewManager()
	fresh := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 5, 0, 2), Port: 9101}, r.ss[0].InstanceID(), r.ss[0].SessionID(), 1, 2, true)
	fresh.SetECSEntity(r.ps[0])
	fresh.SetCharacterInWorld(true)
	w.DungeonIntroLogin(fresh, fresh.AcceptCutscenes(), r.now)
	newView := a.intro.Viewers[char]
	if newView.Ticket == first.Ticket || newView.Phase != 1 {
		t.Fatal("replacement did not get a fresh camera")
	}
	w.DungeonIntroReply(r.ss[0], 4, a.id, first.Ticket, r.now)
	if !w.introHeldLocked(14, a.id) {
		t.Fatal("old completion released new connection")
	}
	w.DungeonIntroReply(fresh, 2, a.id, newView.Ticket, r.now)
	w.DungeonIntroReply(fresh, 4, a.id, newView.Ticket, r.now)
	if w.introHeldLocked(14, a.id) || !w.introHeldLocked(14, b.id) {
		t.Fatal("release crossed instances")
	}
	w.tickIntroLocked(b, r.now.Add(121*time.Second))
	if w.introHeldLocked(14, b.id) {
		t.Fatal("a missing renderer held the copy indefinitely")
	}
}

func introNear(w *World, id uint32, x, z float32) bool {
	for _, n := range w.InstancesNearAt(14, x, 50, z, 10, 10) {
		if n == id {
			return true
		}
	}
	return false
}

func TestDungeonIntroDisconnectExpiryAndKeep(t *testing.T) {
	r := introRig(t, 2)
	r.group(r.ps...)
	w := r.w
	for _, s := range r.ss {
		s.AcceptCutscenes()
		if why, ok := w.DungeonEnter(s, "guk", r.now); !ok {
			t.Fatal(why)
		}
	}
	r.land()
	in := w.dungeons.insts[r.ps[0].Instance]
	for _, s := range r.ss {
		w.ArmDungeonIntro(s)
	}
	a := in.intro.Viewers[r.ps[0].CharServerID]
	w.DungeonIntroReply(r.ss[0], 2, in.id, a.Ticket, r.now)
	k := w.KeepDungeons(r.now)
	if k == nil || len(in.intro.Viewers) != 2 {
		t.Fatal("no keep snapshot")
	}
	w.RemovePlayerBySession(r.ss[1])
	if len(in.intro.Viewers) != 1 {
		t.Fatal("disconnected player still holds the party")
	}
	w.tickIntroLocked(in, r.now.Add(time.Minute))
	if w.introHeldLocked(14, in.id) {
		t.Fatal("abandoned playback held the party indefinitely")
	}
	restored := introRig(t, 0)
	restored.w.RestoreDungeons(k)
	kept := restored.w.dungeons.insts[in.id]
	if kept == nil || len(kept.intro.Viewers) != 2 || kept.intro.Viewers[r.ps[0].CharServerID].Ticket != a.Ticket {
		t.Fatal("keep lost or aliased the hold")
	}
}

// The owner, 2026-12-10: "make it always show but skippable cutscene". An entry plays the intro again to one who
// has seen it; a reconnect into the instance does not.
func TestDungeonIntroReplaysOnEveryEntryNotOnReconnect(t *testing.T) {
	r := introRig(t, 1)
	w := r.w
	s, p := r.ss[0], r.ps[0]
	s.AcceptCutscenes()
	if why, ok := w.DungeonEnter(s, "guk", r.now); !ok {
		t.Fatal(why)
	}
	in := w.dungeons.insts[p.Instance]
	r.land()
	w.ArmDungeonIntro(s)
	v := in.intro.Viewers[p.CharServerID]
	w.DungeonIntroReply(s, 2, in.id, v.Ticket, r.now)
	w.DungeonIntroReply(s, 4, in.id, v.Ticket, r.now.Add(time.Second)) // skipped
	if len(in.intro.Viewers) != 0 || !in.intro.Seen[p.CharServerID] {
		t.Fatal("the skip did not finish the intro")
	}
	w.DungeonIntroLogin(s, true, r.now.Add(2*time.Second))
	if len(in.intro.Viewers) != 0 {
		t.Fatal("a reconnect replayed the intro")
	}
	if why, ok := w.DungeonEnter(s, "guk", r.now.Add(3*time.Second)); !ok {
		t.Fatal(why)
	}
	again, ok := in.intro.Viewers[p.CharServerID]
	if !ok || again.Ticket == v.Ticket {
		t.Fatal("a second entry did not play the intro again")
	}
	r.land()
	w.ArmDungeonIntro(s)
	w.DungeonIntroReply(s, 4, in.id, again.Ticket, r.now.Add(4*time.Second))
	if len(in.intro.Viewers) != 0 {
		t.Fatal("the replay could not be skipped")
	}
}
