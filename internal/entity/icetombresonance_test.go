package entity

import "testing"

func TestIcetombOneRoomPerShield(t *testing.T) {
	var fight icetombResonance
	if fight.doorBroken(icetombWest) || fight.doorBroken(icetombEast) || fight.claim(icetombWest, 17) {
		t.Fatal("both doors start closed and neither chest grants a relic")
	}
	if damage, shield := fight.capHit(1000, 1000, 900); damage != 300 || !shield {
		t.Fatalf("first hit granted %d damage with shield=%t, want 300 and a shield", damage, shield)
	}
	if !fight.doorBroken(icetombWest) || fight.doorBroken(icetombEast) || fight.claim(icetombEast, 18) ||
		!fight.claim(icetombWest, 17) || fight.claim(icetombWest, 18) {
		t.Fatal("the west chest alone should admit one bearer")
	}
	if damage, shield := fight.capHit(700, 1000, 900); damage != 0 || shield {
		t.Fatalf("immune boss accepted %d damage or raised the shield again (%t)", damage, shield)
	}
	for hit := 1; hit <= 8; hit++ {
		if procced, broken := fight.strike(17, 4); !procced || broken != (hit == 8) {
			t.Fatalf("quad hit %d: procced=%t, shield broken=%t", hit, procced, broken)
		}
	}
	if fight.claim(icetombWest, 17) || fight.doorBroken(icetombEast) {
		t.Fatal("the first relic is spent and the second room must wait for 35 percent")
	}
	if damage, shield := fight.capHit(700, 1000, 900); damage != 350 || !shield {
		t.Fatalf("second hit granted %d damage with shield=%t, want 350 and a shield", damage, shield)
	}
	if !fight.doorBroken(icetombEast) || fight.claim(icetombWest, 17) || !fight.claim(icetombEast, 18) {
		t.Fatal("the east chest alone should grant the second relic")
	}
	for hit := 1; hit <= 6; hit++ {
		if procced, broken := fight.strike(18, 2); !procced || broken != (hit == 6) {
			t.Fatalf("double hit %d: procced=%t, shield broken=%t", hit, procced, broken)
		}
	}
	if damage, shield := fight.capHit(350, 1000, 900); damage != 900 || shield {
		t.Fatal("after the second shield the boss should be killable")
	}
}

func TestIcetombReplacementBearerKeepsProgress(t *testing.T) {
	var fight icetombResonance
	fight.capHit(800, 1000, 100)
	if !fight.claim(icetombWest, 17) {
		t.Fatal("could not claim first sword")
	}
	if procced, broken := fight.strike(17, 1); !procced || broken {
		t.Fatal("one single swing should proc and leave the shield up")
	}
	if !fight.release(17) || !fight.claim(icetombWest, 18) {
		t.Fatal("the next player should be able to pick up the released sword")
	}
	if procced, _ := fight.strike(17, 1); procced {
		t.Fatal("the previous bearer lost the right to proc")
	}
	for hit := 2; hit <= 4; hit++ {
		if procced, broken := fight.strike(18, 1); !procced || broken != (hit == 4) {
			t.Fatalf("single hit %d: procced=%t, shield broken=%t", hit, procced, broken)
		}
	}
}
