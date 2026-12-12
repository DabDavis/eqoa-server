package entity

import (
	"testing"
	"time"
)

func resumeGukEncounter(t *testing.T, before, after *dungeonsRig) (*dungeonInst, map[EntityID]EntityID) {
	t.Helper()
	k := roundTripKeptDungeons(t, before.w, before.now)
	ids, _ := after.w.RestoreDungeons(k)
	rejoinKeptDungeon(t, after.w, after.ps[0], before.ps[0])
	after.now = before.now.Add(30 * time.Second)
	after.w.DungeonsResumed(after.now)
	return after.w.dungeons.insts[after.ps[0].Instance], ids
}

func TestBuggupWaveSurvivesKeepRestart(t *testing.T) {
	r, in, b := startBuggupTest(t)
	f := in.buggup
	pet := r.w.NPCs[f.pet]
	pet.HP--
	fresh := gukWardRig(t, "heirloom")
	fresh.w.templates.sheets = r.w.templates.sheets
	// The fixture moves the boss to the pool room after opening the instance.
	row := fresh.w.NPCs[buggupRow]
	row.SpawnX, row.SpawnY, row.SpawnZ = b.SpawnX, b.SpawnY, b.SpawnZ
	got, ids := resumeGukEncounter(t, r, fresh)
	resume := got.buggup
	p := fresh.w.NPCs[resume.pet]
	b2 := fresh.w.NPCs[ids[b.ServerID]]
	if resume.phase != buggupWave || resume.waves != f.waves || resume.order != f.order || !b2.buggupShell || !b2.gukProtected {
		t.Fatalf("the active wave was reset: %+v", resume)
	}
	if p == nil || p.HP != pet.HP || p.sheet == nil || p.CurrentEnemy != fresh.ps[0].ServerID {
		t.Fatalf("the active summon did not resume: %+v", p)
	}
	if fresh.w.NPCs[resume.blockers[0]] == nil || len(resume.marks) != len(f.marks) ||
		!resume.impact.Equal(f.impact.Add(fresh.now.Sub(r.now))) {
		t.Fatal("the sealed room or its lane timing was lost")
	}
}

func TestShutakiMistSurvivesKeepRestart(t *testing.T) {
	r, in, b := shutakiRig(t, "heirloom")
	if !r.w.TalkShutaki(r.ps[0], b.ServerID) {
		t.Fatal("could not start the fight")
	}
	r.w.spellHitLocked(r.ps[0], r.ss[0], b, 5000, numberProc)
	f := in.shutaki
	r.now = f.start
	r.w.stepShutakiLocked(in, f.start)
	fresh := newShutakiRig(t, "heirloom")
	got, ids := resumeGukEncounter(t, r, fresh)
	resume := got.shutaki
	b2 := fresh.w.NPCs[ids[b.ServerID]]
	if b2.HP != b.HP || b2.MaxHP != b.MaxHP || !b2.shutakiMist || !b2.gukProtected || resume.quarters != f.quarters || resume.color != f.color {
		t.Fatalf("mist phase or boss health changed: %+v (%d/%d)", resume, b2.HP, b2.MaxHP)
	}
	if resume.party[fresh.ps[0].ServerID] == nil || fresh.w.NPCs[resume.fog[0].id] == nil ||
		!resume.next.Equal(f.next.Add(fresh.now.Sub(r.now))) {
		t.Fatal("mist actors, party or timer were lost")
	}
	fresh.w.stepShutakiLocked(got, resume.next.Add(-time.Millisecond))
	if resume.pulses != f.pulses {
		t.Fatal("mist damage came early after the hold")
	}
}

func TestHoptorGuardsSurviveKeepRestart(t *testing.T) {
	r, _, h, _ := ambushRig(t, "heirloom")
	r.w.spellHitLocked(r.ps[0], r.ss[0], h, h.MaxHP*5, numberProc)
	f := h.tfight.hoptor
	first, last := r.w.NPCs[f.guards[0]], r.w.NPCs[f.guards[1]]
	r.w.spellHitLocked(r.ps[0], r.ss[0], first, first.MaxHP*2, numberProc)
	last.HP--
	fresh := newAmbushRig(t, "heirloom")
	_, ids := resumeGukEncounter(t, r, fresh)
	got := fresh.w.NPCs[ids[h.ServerID]]
	if got.tfight == nil || got.tfight.hoptor == nil || !got.hoptorShielded() {
		t.Fatal("the guard phase was lost")
	}
	guard := fresh.w.NPCs[ids[last.ServerID]]
	if guard == nil || guard.HP != last.HP || guard.CurrentEnemy != fresh.ps[0].ServerID || !guard.hoptorGuard() {
		t.Fatalf("the surviving guard did not resume: %+v", guard)
	}
	if guard.shared(200) != 300 {
		t.Fatal("restored guard lost its damage scaling")
	}
	if n := fresh.w.NPCs[ids[first.ServerID]]; n != nil && !n.Dead {
		t.Fatal("the first guard revived")
	}
	fresh.w.spellHitLocked(fresh.ps[0], fresh.ss[0], guard, guard.MaxHP*2, numberProc)
	if got.hoptorShielded() || got.tfight.hoptor.phase != hoptorDuel {
		t.Fatal("defeating the remaining guard did not advance Hoptor's fight")
	}
}

func TestAssassinVanishSurvivesKeepRestart(t *testing.T) {
	r, in, _, a := ambushRig(t, "heirloom")
	r.w.putAtLocked(r.ps[0], a.World, a.X, a.Y, a.Z)
	r.w.spellHitLocked(r.ps[0], r.ss[0], a, a.MaxHP*2, numberProc)
	f := in.assassin
	if f == nil || f.reveal.IsZero() {
		t.Fatal("the assassin did not begin vanishing")
	}
	r.now = f.reveal.Add(-NPCRefreshHold)
	fresh := newAmbushRig(t, "heirloom")
	got, ids := resumeGukEncounter(t, r, fresh)
	f2, a2 := got.assassin, fresh.w.NPCs[ids[a.ServerID]]
	if f2 == nil || f2.waves != 1 || a2.HP != a.HP || a2.CurrentEnemy != fresh.ps[0].ServerID ||
		!f2.reveal.Equal(f.reveal.Add(fresh.now.Sub(r.now))) || a2.HiddenUntil.IsZero() {
		t.Fatal("the unfinished vanish lost its progress or its target")
	}
	fresh.w.stepAssassinLocked(got, f2.reveal)
	if len(f2.shadows) != 3 || !a2.HiddenUntil.IsZero() {
		t.Fatal("the resumed vanish did not reveal the assassin and its images")
	}
}
