package entity

import (
	"testing"
	"time"
)

// werehunter_test.go — the owner, 2026-12-10 (board 1627): a werehunter that sees a
// player in a were form stops at its casting range, reveals it, says "I see who
// you really are <name>", and attacks five seconds later unless the form was
// dropped meanwhile; once a minute at most.

// huntTick runs the werehunters for one 100 ms tick at f.now, then moves the
// clock on.
func (f *aggroFix) huntTick() {
	f.w.mu.Lock()
	f.w.TickCount++
	f.w.werehunterSystem(f.now)
	f.w.mu.Unlock()
	f.now = f.now.Add(100 * time.Millisecond)
}

// huntFor runs the werehunters for d.
func (f *aggroFix) huntFor(d time.Duration) {
	for end := f.now.Add(d); f.now.Before(end); {
		f.huntTick()
	}
}

func (f *aggroFix) wolfwere() {
	f.p.Effects = append(f.p.Effects, &ActiveEffect{SpellID: 901824, Name: "Wolfwere", Form: 0x1234, Until: f.now.Add(time.Hour)})
}

func (f *aggroFix) dropForm() {
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	f.w.endFormsLocked(f.p)
}

func TestAWerehunterRevealsAWereAndAttacksFiveSecondsLater(t *testing.T) {
	f := newAggroFix(t, 34)
	f.wolfwere()
	h := f.npc(4101, "Werehunter", 37, humanBody, 1050, 1000) // 50 off
	f.huntFor(time.Second)
	if !h.wereHunting() {
		t.Fatal("a werehunter 50 from a player in a were form did not go after it")
	}
	f.huntFor(4 * time.Second)
	if d := distXZ(h.X, h.Z, f.p.X, f.p.Z); d > WereHuntRange+0.5 || d < WereHuntRange-2 {
		t.Errorf("the werehunter stopped %.1f from the player, want its casting range %.0f", d, WereHuntRange)
	}
	if !f.p.wereRevealed() {
		t.Fatal("the player was not revealed")
	}
	if f.attacks(h) {
		t.Fatal("the werehunter attacked before its five seconds")
	}
	f.huntFor(WereHuntWait + 500*time.Millisecond)
	if !f.attacks(h) {
		t.Fatal("the werehunter did not attack the were five seconds after revealing it")
	}
	if !h.chase.on || h.chase.fromX != 1050 {
		t.Errorf("its fight's home is (%.0f), want where its hunt began (1050)", h.chase.fromX)
	}
}

func TestRemoveIllusionInTimeSendsTheWerehunterBack(t *testing.T) {
	f := newAggroFix(t, 34)
	f.wolfwere()
	h := f.npc(4102, "Werehunter", 37, humanBody, 1020, 1000) // within its range already
	f.huntFor(2 * time.Second)
	if !f.p.wereRevealed() {
		t.Fatal("the player was not revealed")
	}
	f.dropForm() // Remove Illusion within the five seconds
	f.huntFor(WereHuntWait + time.Second)
	if f.attacks(h) || h.wereHunting() {
		t.Fatal("the werehunter attacked a player who dropped the form in time")
	}
	// on its cooldown: the form again within the minute draws nothing
	f.wolfwere()
	f.huntFor(20 * time.Second)
	if h.wereHunting() || f.attacks(h) {
		t.Error("the werehunter hunted again within its minute")
	}
	f.huntFor(WereHuntEvery)
	if !h.wereHunting() && !f.attacks(h) {
		t.Error("the werehunter never hunted again after its minute")
	}
}

func TestOnlyWerehuntersHuntAndOnlyWeres(t *testing.T) {
	f := newAggroFix(t, 34)
	h := f.npc(4103, "Werehunter", 37, humanBody, 1020, 1000)
	bear := f.npc(4104, "Guard Miller", 37, humanBody, 1000, 1020)
	f.huntFor(8 * time.Second)
	if h.wereHunting() || f.attacks(h) || f.p.wereRevealed() {
		t.Error("a werehunter went after a player in no were form")
	}
	f.p.Effects = append(f.p.Effects, &ActiveEffect{SpellID: 4000, Name: "Illusion: Troll", Form: 0x99})
	f.huntFor(8 * time.Second)
	if h.wereHunting() || f.attacks(h) {
		t.Error("a werehunter went after an illusion that is no were form")
	}
	f.wolfwere()
	f.huntFor(8 * time.Second)
	if bear.wereHunting() || f.attacks(bear) {
		t.Error("an NPC that is no werehunter went after a were")
	}
	for _, name := range []string{"Djivan Mertshak", "Herman Forrestor", "werehunter scout"} {
		if !f.w.isWerehunterLocked(&NPC{Name: name}) {
			t.Errorf("%s is not a werehunter", name)
		}
	}
}

func TestAWerehunterWithTheNPCBitFightsAndIsAnNPCAgainAfter(t *testing.T) {
	f := newAggroFix(t, 34)
	f.wolfwere()
	h := f.npc(4105, "Djivan Mertshak", 45, humanBody, 1020, 1000)
	h.NPCType = 0x80
	f.huntFor(8 * time.Second)
	if !f.attacks(h) {
		t.Fatal("the quest giver werehunter did not attack")
	}
	if h.NPCType&0x80 != 0 {
		t.Error("the werehunter kept its NPC bit in its fight: the player could not fight back")
	}
	// its fight over and home
	h.Threats, h.CurrentEnemy = nil, 0
	h.chase = chaseState{}
	f.huntTick()
	if h.NPCType&0x80 == 0 {
		t.Error("the werehunter's NPC bit was not given back after its fight")
	}
}

func TestRevealShowsAWereFormKeptOffTheBody(t *testing.T) {
	p := &Player{WereOwnBody: true}
	e := &ActiveEffect{Name: "Wolfwere", Form: 0x1234}
	p.Effects = []*ActiveEffect{e}
	if p.shownForm(e) {
		t.Fatal("a were form under its mastery shows its body before any reveal")
	}
	p.Effects = append(p.Effects, &ActiveEffect{SpellID: WereRevealSpellID, Name: "Revealed"})
	if !p.shownForm(e) {
		t.Error("a revealed were form under its mastery still hides its body")
	}
}

// Petition 7166: a coach is a safe spot. A were at a coachman is left alone
// until it steps away from the coach.
func TestAWerehunterLeavesAWereAtACoachAlone(t *testing.T) {
	f := newAggroFix(t, 34)
	f.wolfwere()
	f.npc(4110, "Coachman Testin", 10, humanBody, 1000, 1005) // 5 from the player
	h := f.npc(4111, "Werehunter", 37, humanBody, 1050, 1000) // 50 off
	f.huntFor(3 * time.Second)
	if h.wereHunting() || f.p.wereRevealed() {
		t.Fatal("a werehunter went after a were standing at a coach")
	}
	f.w.mu.Lock()
	f.p.X, f.p.Z = 1030, 970 // 39 from the coachman, 36 from the werehunter
	f.w.mu.Unlock()
	f.huntFor(2 * time.Second)
	if !h.wereHunting() {
		t.Fatal("a werehunter ignored a were away from the coach")
	}
}

// Petition 7169: a werehunter shows its red face to a were form, which it
// attacks on sight, and only to one.
func TestAWerehunterShowsAWereItsRedFace(t *testing.T) {
	f := newAggroFix(t, 34)
	h := f.npc(4112, "Werehunter", 37, humanBody, 1050, 1000)
	if got := f.w.TargetFace(f.p, h); got == FaceHostile {
		t.Fatalf("face %d to a player in its own form, want no red", got)
	}
	f.wolfwere()
	if got := f.w.TargetFace(f.p, h); got != FaceHostile {
		t.Fatalf("face %d to a were, want the red %d", got, FaceHostile)
	}
}
