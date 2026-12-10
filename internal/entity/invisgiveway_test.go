package entity

import (
	"net"
	"strings"
	"testing"
	"time"
)

// A weaker invisibility cast on a friend takes the place of a stronger one of
// its line in the stronger's last invisGiveWayLeft, when it would last past it
// (jib board #1557: a level 8 Invisibility refused over the last 30 s of a
// Superior Invisibility); before that it is refused as any weaker buff of a
// line is. The control: a weaker one that would end sooner still does not take.
func TestAWeakerInvisibilityTakesOverAStrongerNearItsEnd(t *testing.T) {
	invisOf := func(id, level int, name, line string) CastSpell {
		return CastSpell{SpellID: id, DisplayIndex: id % 40, Level: level, Scope: 1, Name: name, Icon: uint32(id),
			CastTime: 2 * time.Second, PowerCost: 10, Range: 30, Def: ParseSpellNamed(name, line, "")}
	}
	strong := invisOf(1801, 51, "Superior Invisibility", "Target, invis, 2min")
	weak := invisOf(1802, 8, "Invisibility", "Target, invis, 5min")
	short := invisOf(1803, 5, "Lesser Invisibility", "Target, invis, 20sec")

	c := newCaster(t)
	sess2 := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 13), Port: 7000}, 3, 3, 3, 4, true)
	friend := &Player{ServerID: 1003, Name: "Friend", HP: 100, MaxHP: 100, X: 104, Y: 10, Z: 100}
	c.w.Players[friend.ServerID] = friend
	sess2.SetECSEntity(friend)
	sess2.SetCharacterInWorld(true)
	sess2.SetPlayerObjectID(0x22220002)
	GetOrCreateVisibility(c.sess).ChannelEntity[2] = friend.ServerID
	GetOrCreateVisibility(c.sess).ChannelObjectID[2] = 0x01312EA0
	on := func() []string {
		var out []string
		for _, e := range friend.Effects {
			out = append(out, e.Name)
		}
		return out
	}
	cast := func(sp CastSpell, at time.Duration) {
		t.Helper()
		c.p.Power = c.p.MaxPower
		if !c.w.StartCast(c.sess, sp, 0x01312EA0, c.at(at)) {
			t.Fatalf("%q did not begin: %x", sp.Name, c.sent())
		}
		c.tick(at + sp.CastTime + castLand)
	}

	cast(strong, 0)
	if got := on(); len(got) != 1 || got[0] != "Superior Invisibility" {
		t.Fatalf("the stronger: effects %v", got)
	}
	ends := friend.Effects[0].Until.Sub(c.at(0))

	// a minute left: refused, its caster told
	cast(weak, ends-time.Minute-weak.CastTime-castLand)
	if got := on(); len(got) != 1 || got[0] != "Superior Invisibility" {
		t.Fatalf("a weaker with a minute of the stronger left: effects %v", got)
	}
	if red := redLines(c.sess); len(red) == 0 || !strings.Contains(red[len(red)-1], "Superior Invisibility, which is stronger") {
		t.Errorf("the caster was not told: %q", red)
	}

	// its last 30 s, a weaker that ends sooner: refused
	cast(short, ends-25*time.Second-short.CastTime-castLand)
	if got := on(); len(got) != 1 || got[0] != "Superior Invisibility" {
		t.Fatalf("a weaker that ends sooner: effects %v", got)
	}

	// its last 30 s, a weaker that lasts past it: takes its place
	cast(weak, ends-20*time.Second-weak.CastTime-castLand)
	if got := on(); len(got) != 1 || got[0] != "Invisibility" {
		t.Fatalf("a weaker near the stronger's end: effects %v", got)
	}
	if !friend.Invisible() || !friend.Effects[0].Until.After(c.at(ends)) {
		t.Fatalf("the weaker: invisible %v, until %v (the stronger's end %v)", friend.Invisible(), friend.Effects[0].Until, c.at(ends))
	}
}
