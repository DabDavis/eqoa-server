package entity

import (
	"testing"
	"time"
)

func (r *miniRig) offer(t *testing.T, gate int) (EntityID, EntityID) {
	t.Helper()
	r.w.spellHitLocked(r.ps[0], r.ss[0], r.b, 3*r.b.MaxHP, numberSpell)
	if r.b.HP != gate || r.f.Phase != terms || !r.b.gukPaused(r.now) {
		t.Fatalf("gate %d, got %d %+v", gate, r.b.HP, r.f.gukPull)
	}
	if got := r.w.npcTakesLocked(r.b, 99999, r.now); got != 0 {
		t.Fatal("hit bypassed offer")
	}
	for i, key := range []string{"blood", "steel"} {
		m := r.f.Marks[key]
		if n := r.w.NPCs[m.id]; n == nil || n.NoSelect || n.NPCType&0x80 == 0 {
			t.Fatal("seal not Talk only")
		}
		r.at(i, m.Spot)
	}
	return r.f.Marks["blood"].id, r.f.Marks["steel"].id
}

func TestGukMiniTermsFirstHitAndPrices(t *testing.T) {
	for _, choice := range []gukTerm{blood, steel, ""} {
		t.Run(string(choice), func(t *testing.T) {
			r := openMini(t, ambassadorRow, 2) // threshold before any hate
			r.now = time.Now()
			r.ps[1].HP = 100
			for i, hp := range []int{7500, 3500} {
				a, b := r.offer(t, hp)
				f := r.f
				if f.At.Sub(f.Started) != 6*time.Second || f.Offers != i+1 {
					t.Fatal("wrong offer cadence")
				}
				switch choice {
				case blood:
					if !r.w.TalkGukSeal(r.ps[0], a) || r.ps[0].HP != []int{8200, 5200}[i] || r.ps[1].HP != 1 || r.w.TalkGukSeal(r.ps[1], b) {
						t.Fatal("bad blood price, lethal or voted twice")
					}
				case steel:
					if !r.w.TalkGukSeal(r.ps[1], b) || r.ps[0].HP != 10000 || r.w.gukMeleeLocked(r.b, 100, r.now) != []int{145, 175}[i] || r.w.gukMeleeLocked(r.b, 100, f.Empowered) != 100 {
						t.Fatal("wrong steel price or expiry")
					}
				default:
					r.due()
					if r.ps[0].HP != 10000-(i+1)*1800 || f.Accepted != "" || f.Steel != 45 {
						t.Fatal("timeout repeated a surcharge")
					}
				}
				r.noMarks(t)
			}
			if got := r.w.npcTakesLocked(r.b, 5000, r.now); got != 5000 {
				t.Fatal("third offer")
			}
		})
	}
}

func TestGukMiniTermsRace(t *testing.T) {
	r := fightMini(t, ambassadorRow, 3)
	a, b := r.offer(t, 7500)
	r.ps[2].raidVisit = r.in.id
	if r.w.TalkGukSeal(r.ps[2], a) {
		t.Fatal("spectator voted")
	}
	r.put(0, 0, 20)
	if r.w.TalkGukSeal(r.ps[0], a) {
		t.Fatal("out of range vote")
	}
	r.at(0, r.f.Marks["blood"].Spot)
	start, done := make(chan struct{}), make(chan bool, 2)
	go func() { <-start; done <- r.w.TalkGukSeal(r.ps[0], a) }()
	go func() { <-start; done <- r.w.TalkGukSeal(r.ps[1], b) }()
	close(start)
	if (<-done) == (<-done) {
		t.Fatal("need exactly one winner")
	}
	if (r.ps[0].HP == 8200) == (r.f.Steel == 45) || r.ps[2].HP != 10000 {
		t.Fatal("both prices, no price or visitor charged")
	}
	r.noMarks(t)
}

func TestGukMiniBlackglassFever(t *testing.T) {
	r := fightMini(t, maerikRow, 3)
	f := r.f
	r.next()
	if f.Target != r.ps[1].ServerID || f.Partner != r.ps[0].ServerID || f.At.Sub(r.now) != 3*time.Second {
		t.Fatal("bad initial roles")
	}
	r.step(2 * time.Second)
	if f.Phase != vial {
		t.Fatal("cured before the crack")
	}
	r.due()
	if r.ps[0].HP != 7500 || r.ps[2].HP != 7500 || r.ps[1].HP != 10000 || f.Phase != idleGuk {
		t.Fatal("early meeting evaded splash")
	}
	r.next()
	if f.Target != r.ps[0].ServerID || f.Partner != r.ps[1].ServerID {
		t.Fatal("roles did not switch")
	}
	r.put(0, 0, 10)
	r.due()
	if f.Phase != fever || r.ps[0].HP != 7500 {
		t.Fatal("tick on crack")
	}
	r.due()
	if r.ps[0].HP != 6800 {
		t.Fatal("no poison")
	}
	r.put(1, 0, 8)
	r.step(time.Millisecond)
	r.noMarks(t)
	if f.Phase != idleGuk {
		t.Fatal("meeting did not cure")
	}
	r.next()
	r.ps[0].HP = 50
	r.due()
	if !r.ps[0].IsDead() || f.Marks["cure"] == nil || f.Marks["cure"].Spot.distance(playerSpot(r.ps[1])) > 3 {
		t.Fatal("no accessible cure after fatal splash")
	}
	r.at(1, f.Marks["cure"].Spot)
	r.step(time.Millisecond)
	r.noMarks(t)
}

func TestGukMiniSoloFeverAndDepartures(t *testing.T) {
	r := fightMini(t, maerikRow, 1)
	r.next()
	r.due()
	if r.f.Marks["cure"] == nil {
		t.Fatal("no solo cure")
	}
	for i := 0; i < 5; i++ {
		r.due()
	}
	if r.ps[0].HP != 6500 || r.f.Phase != idleGuk {
		t.Fatal("poison did not end at five ticks")
	}
	r = fightMini(t, maerikRow, 2)
	r.next()
	r.put(0, 0, 12)
	r.due()
	r.ps[0].Instance++
	r.step(time.Millisecond)
	if r.f.Marks["cure"] == nil {
		t.Fatal("no fallback after bearer leaves")
	}
	r.ps[1].HP = 0
	r.step(time.Millisecond)
	r.noMarks(t)
}
