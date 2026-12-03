package entity

import (
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	songOfAgesJSON = `{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":1800,"level":60,` +
		`"radius":30,"effects":[{"kind":"xp_bonus","amount":5}]}`
	whiteWolfJSON = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":900,"level":60,` +
		`"effects":[{"kind":"stat","stat":"str","amount":300},{"kind":"no_xp"}]}`
	spiritstoneJSON = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":15,"level":60,` +
		`"effects":[{"kind":"stat_set","stat":"maxhp","amount":1},{"kind":"invulnerable","mitigation":{"pct":100,"all":true}}]}`
)

// The Elephant Graveyard's stones' JSON reads whole: the Song of Ages' 5% for a group, the White
// Wolf's stop on experience beside its stats, the Spiritstone's 1 hit point beside its
// invulnerability; a maximum set to 0 (Spiritform's old "to 0") stays unread.
func TestStoneSpellJSONReads(t *testing.T) {
	d := SpellDefFrom("Song of Ages", "", "", songOfAgesJSON)
	if d.Target != TargetGroup || d.Duration != 30*time.Minute || len(d.Effects) != 1 || d.Effects[0].Kind != EffectXPBonus ||
		d.Effects[0].Amount != 5 || len(d.Unsupported) != 0 {
		t.Fatalf("Song of Ages: %+v, unsupported %q", d, d.Unsupported)
	}
	d = SpellDefFrom("Rune of the White Wolf", "", "", whiteWolfJSON)
	if len(d.Effects) != 2 || d.Effects[1].Kind != EffectNoXP || len(d.Unsupported) != 0 {
		t.Fatalf("White Wolf: %+v, unsupported %q", d.Effects, d.Unsupported)
	}
	d = SpellDefFrom("Spirit Venture", "", "", spiritstoneJSON)
	if len(d.Effects) != 2 || d.Effects[0].Kind != EffectHPCap || d.Effects[0].Amount != 1 || d.Effects[1].Kind != EffectMitigate ||
		len(d.Unsupported) != 0 {
		t.Fatalf("Spiritstone: %+v, unsupported %q", d.Effects, d.Unsupported)
	}
	d = SpellDefFrom("Old Spiritform", "", "", strings.Replace(spiritstoneJSON, `"amount":1}`, `"amount":0}`, 1))
	if d.Effects[0].Kind == EffectHPCap || len(d.Unsupported) != 1 {
		t.Fatalf("a maximum of 0: %+v, unsupported %q", d.Effects, d.Unsupported)
	}
}

// putOn lands a JSON spell's lasting part on p as a cast's does.
func putOn(w *World, p *Player, id int, name, effects string, now time.Time) {
	d := SpellDefFrom(name, "", "", effects)
	ae := lastingParts(&castState{spell: CastSpell{SpellID: id, Name: name, Def: d}}, p, now)
	w.mu.Lock()
	w.addEffectLocked(p, ae, now)
	w.mu.Unlock()
}

// While the Song of Ages is on, each award is 5% more, after a boon (a boon's 200 and the song's
// 5% are 210); kept over a logout; gone at its end. While the White Wolf's form is on, an award is
// nothing whatever else is on, the debt untouched, and the bearer told why; its end gives
// experience back.
func TestSpellExperienceBonusAndStop(t *testing.T) {
	k := newKillWorld(t, 30)
	p, sess := k.players[0], k.sess[0]
	start := time.Now()
	award := func(want int) {
		t.Helper()
		before := earned(p, 0)
		k.w.AwardXP(sess, p, 1000)
		if got := earned(p, 0) - before; got != want {
			t.Fatalf("1000 base XP paid %d, want %d", got, want)
		}
	}

	putOn(k.w, p, 760415, "Song of Ages", songOfAgesJSON, start)
	award(1050)
	k.w.SetBoon(Boon{Percent: 200, Duration: 4 * time.Hour})
	k.w.GiveBoon(sess, "Freeport", start)
	award(2100)
	if craft, ok := k.w.CraftView(sess); !ok || craft.XPPct != 210 || !strings.Contains(craft.XPTag, "Song of Ages +5%") {
		t.Fatalf("crafting XP %d %q", craft.XPPct, craft.XPTag)
	}

	rows, _ := k.w.SavedEffects(p.ServerID, start.Add(time.Minute))
	again := newKillWorld(t, 30)
	again.w.RestoreEffects(again.sess[0], rows, start.Add(time.Hour))
	again.w.AwardXP(again.sess[0], again.players[0], 1000)
	if got := earned(again.players[0], 0); got != 2100 { // the boon and the song, both kept
		t.Fatalf("after a login 1000 base XP paid %d, want 2100", got)
	}

	p.Debt = 500
	putOn(k.w, p, 760409, "Rune of the White Wolf", whiteWolfJSON, start)
	sess.Queue().GetPending()
	award(0)
	if p.Debt != 500 {
		t.Fatalf("the debt went to %d in the form", p.Debt)
	}
	lines, _ := sentOf(sess)
	if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "no experience while under Rune of the White Wolf") }) {
		t.Fatalf("told %q", lines)
	}

	// the form's end (15 minutes): experience again, the song still on
	k.w.mu.Lock()
	k.w.effectSystem(start.Add(16 * time.Minute))
	k.w.mu.Unlock()
	p.Debt = 0
	award(2100)
	// the song's end (30 minutes): the boon alone
	k.w.mu.Lock()
	k.w.effectSystem(start.Add(31 * time.Minute))
	k.w.mu.Unlock()
	award(2000)
}
