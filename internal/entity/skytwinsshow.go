package entity

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// skytwinsshow.go — what each raider sees of the Sky Twins' bonuses, sides and
// stacks (the owner, 2026-12-06, after a play test: "It wasnt clear which side
// was red or blue", "it wasn't clear how many stacks they had, we need this to
// display for everyone on their debuffs with a stacking icon", and of the
// distance and health bonuses, "Yes, add them").
//
// Every raider in the instance carries effects of the fight's, in its effects
// window as any debuff:
//   - from the pull, the distance bonus both twins deal and take (made again
//     each skyTwinsShowBonusEvery, as the next one): "Twins 12
//     apart: +21% dmg", from the first death "Distance locked: +21% dmg";
//   - while a twin leads in health, its bonus now: "Bulwark health lead: +37%",
//     from the first death the survivor's "Bulwark lead locked: +60%";
//   - from the split on (skytwinssides.go), its own side: "You stand on RED" or
//     "You stand on BLUE", in its colour's icon, changed as it crosses the line;
//   - from the twins' return, each living twin's: "Talon on RED: 3 stacks", its
//     colour's icon, the count drawn on the icon too by a client that draws its
//     own buff window (BuffWindowLine.Stacks). A twin moved off the colour it
//     stood on at the last check, with stacks to lose, reads "Talon on BLUE: 3,
//     clearing" until the check takes them.
//
// A colour shown changes once its bearer is skyTwinsShowSlack past the line, so
// one standing on it does not flicker. The sides' lines run out at the next
// check (at the twins' return before it), so a client with timers counts down
// to it; the bonuses' show no end. They are harmful, nothing cures them or takes
// them off, and none is kept over a logout (skyTwinsShowEffect). All come off at
// a reset (from every player, one just gone too), at the win, and from a raider
// who leaves the instance; a dead raider is given them again once alive.
const (
	skyTwinsShowSideID     = -1015 // beside mythicBurnedHandsID
	skyTwinsShowTalonID    = -1016 // Talon's; Bulwark's is the next
	skyTwinsShowDistanceID = -1018
	skyTwinsShowHealthID   = -1019
	skyTwinsShowSlack      = 1.0
	// skyTwinsShowOver is how long past its check a line lasts, so the check
	// renews it before it runs out.
	skyTwinsShowOver = 500 * time.Millisecond
	// skyTwinsShowBonusEvery is how often the bonuses' lines are made again:
	// the distance changes at nearly every step, and each change sends every
	// raider's effects again. The damage itself takes them at each hit.
	skyTwinsShowBonusEvery = 500 * time.Millisecond
)

// skyTwinsSideIcon is each colour's icon: Flame Arrow's fire for red, Frost
// Arrow's frost for blue (UI.CSF DictIDs, as their spells' records give them).
var skyTwinsSideIcon = [2]uint32{0x31782B37, 0x7C84475E}

// The bonuses' icons: Spirit of the Wolf's for the distance, the healing
// spells' for the health lead.
const (
	skyTwinsDistanceIcon uint32 = 0x260ECB59
	skyTwinsHealthIcon   uint32 = 0x828563AF
)

var skyTwinsShowColour = [2]string{"RED", "BLUE"}

var skyTwinsShortNames = [2]string{"Talon", "Bulwark"}

// skyTwinsShowEffect reports one of the lines this file puts on raiders.
func skyTwinsShowEffect(spellID int) bool {
	return spellID >= skyTwinsShowHealthID && spellID <= skyTwinsShowSideID
}

// pinnedEffect reports an effect a raid keeps in sight when the effects window
// is full (SerializeBuffUpdate, buffWindowSetLocked): Nagafen's burned hands and
// these lines.
func pinnedEffect(spellID int) bool {
	return spellID == mythicBurnedHandsID || skyTwinsShowEffect(spellID)
}

// shownSide is the colour to show for something at (x, z) that was shown was
// (-1: none yet): the other colour only once skyTwinsShowSlack past the line.
func (ph *skyTwinsPhase) shownSide(x, z float32, was int) int {
	d := (x-ph.midX)*ph.dirX + (z-ph.midZ)*ph.dirZ
	switch {
	case d <= -skyTwinsShowSlack:
		return sideRed
	case d >= skyTwinsShowSlack:
		return sideBlue
	case was == sideRed || was == sideBlue:
		return was
	}
	return ph.sideOf(x, z)
}

// skyTwinsShowLine is one line for a raider.
type skyTwinsShowLine struct {
	id     int
	name   string
	icon   uint32
	stacks int
	caster EntityID
	until  time.Time
}

// skyTwinsSignedPct is a bonus as a whole signed percentage: "+21%", "-26%".
func skyTwinsSignedPct(bonus float64) string {
	return fmt.Sprintf("%+d%%", int(math.Round(bonus*100)))
}

// skyTwinsBonusLinesLocked are the lines of the distance and health bonuses
// now, every raider's alike. Must be called with the lock held.
func (w *World) skyTwinsBonusLinesLocked(f *skyTwinsFight, now time.Time) []skyTwinsShowLine {
	noEnd := now.Add(noEndShown + time.Hour) // shown with no end (buffwindow.go)
	var lines []skyTwinsShowLine
	locked := f.defeated[0] || f.defeated[1]
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	switch {
	case locked && !(f.defeated[0] && f.defeated[1]):
		lines = append(lines, skyTwinsShowLine{id: skyTwinsShowDistanceID, name: "Distance locked: " + skyTwinsSignedPct(f.locked) + " dmg",
			icon: skyTwinsDistanceIcon, caster: f.bosses[0], until: noEnd})
	case !locked && talon != nil && bulwark != nil && !talon.Dead && !bulwark.Dead:
		d := distXZ(talon.X, talon.Z, bulwark.X, bulwark.Z)
		lines = append(lines, skyTwinsShowLine{id: skyTwinsShowDistanceID,
			name: fmt.Sprintf("Twins %d apart: %s dmg", int(math.Round(float64(d))), skyTwinsSignedPct(skyTwinsDistanceBonus(talon, bulwark))),
			icon: skyTwinsDistanceIcon, caster: f.bosses[0], until: noEnd})
	}
	for i := range 2 {
		bonus := w.skyTwinsHealthBonusLocked(f, i)
		if bonus <= 0 || f.defeated[i] {
			continue
		}
		name := fmt.Sprintf("%s health lead: %s", skyTwinsShortNames[i], skyTwinsSignedPct(bonus))
		if locked {
			name = fmt.Sprintf("%s lead locked: %s", skyTwinsShortNames[i], skyTwinsSignedPct(bonus))
		}
		lines = append(lines, skyTwinsShowLine{id: skyTwinsShowHealthID, name: name, icon: skyTwinsHealthIcon, caster: f.bosses[0], until: noEnd})
	}
	return lines
}

// skyTwinsShowLocked keeps each raider's lines (the file's doc), and takes
// them off where they no longer belong. Must be called with the lock held.
func (w *World) skyTwinsShowLocked(in *dungeonInst, f *skyTwinsFight, now time.Time) {
	ph := &f.phase
	on := f.active && !f.completed
	if !on && !ph.showing {
		return // nothing on anyone to take off
	}
	ph.showing = on
	world := w.dungeons.defs[in.def].World
	var lines []skyTwinsShowLine
	sides := on && ph.sides
	var until time.Time
	if on {
		if !now.Before(f.bonusNext) {
			f.bonusLines, f.bonusNext = w.skyTwinsBonusLinesLocked(f, now), now.Add(skyTwinsShowBonusEvery)
		}
		lines = slices.Clone(f.bonusLines)
	}
	if sides {
		until = ph.nextStack
		if !ph.wake.IsZero() {
			until = ph.wake
		}
		until = until.Add(skyTwinsShowOver)
		for i := range 2 {
			n := w.skyTwinLocked(f, i)
			if n == nil || n.Dead || f.defeated[i] || ph.stage[i] != twinBack {
				ph.shown[i] = -1
				continue
			}
			side := ph.shownSide(n.X, n.Z, ph.shown[i])
			ph.shown[i] = side
			name := fmt.Sprintf("%s on %s: %d stacks", skyTwinsShortNames[i], skyTwinsShowColour[side], ph.stacks[i])
			switch {
			case ph.stacks[i] > 0 && side != ph.side[i]:
				name = fmt.Sprintf("%s on %s: %d, clearing", skyTwinsShortNames[i], skyTwinsShowColour[side], ph.stacks[i])
			case ph.stacks[i] == 1:
				name = fmt.Sprintf("%s on %s: 1 stack", skyTwinsShortNames[i], skyTwinsShowColour[side])
			}
			lines = append(lines, skyTwinsShowLine{id: skyTwinsShowTalonID - i, name: name, icon: skyTwinsSideIcon[side], stacks: ph.stacks[i],
				caster: f.bosses[i], until: until})
		}
	}
	for _, p := range w.Players {
		here := on && p.World == world && p.Instance == in.id
		if !here {
			if ph.raider != nil {
				delete(ph.raider, p.ServerID)
			}
			w.skyTwinsLinesOffLocked(p, f)
			continue
		}
		if p.IsDead() || p.respawnPending() {
			continue
		}
		mine := lines
		if sides {
			if ph.raider == nil {
				ph.raider = map[EntityID]int{}
			}
			was, seen := ph.raider[p.ServerID]
			if !seen {
				was = -1
			}
			side := ph.shownSide(p.X, p.Z, was)
			ph.raider[p.ServerID] = side
			mine = append(slices.Clip(lines), skyTwinsShowLine{id: skyTwinsShowSideID, name: "You stand on " + skyTwinsShowColour[side],
				icon: skyTwinsSideIcon[side], caster: f.bosses[0], until: until})
		}
		for id := skyTwinsShowSideID; id >= skyTwinsShowHealthID; id-- {
			if k := slices.IndexFunc(mine, func(l skyTwinsShowLine) bool { return l.id == id }); k >= 0 {
				w.skyTwinsShowPutLocked(p, mine[k], now)
			} else if e := skyTwinsShownLine(p, id); e != nil && slices.Contains(f.bosses[:], e.Caster) {
				w.removeEffectLocked(p, id)
			}
		}
	}
}

// skyTwinsShownLine is p's line id, nil when it has none.
func skyTwinsShownLine(p *Player, id int) *ActiveEffect {
	for _, e := range p.Effects {
		if e.SpellID == id {
			return e
		}
	}
	return nil
}

// skyTwinsLinesOffLocked takes this fight's lines off p; a raider of another
// instance keeps its own. Must be called with the lock held.
func (w *World) skyTwinsLinesOffLocked(p *Player, f *skyTwinsFight) {
	for k := len(p.Effects) - 1; k >= 0; k-- {
		if k >= len(p.Effects) {
			continue
		}
		if e := p.Effects[k]; skyTwinsShowEffect(e.SpellID) && slices.Contains(f.bosses[:], e.Caster) {
			w.removeEffectLocked(p, e.SpellID)
		}
	}
}

// skyTwinsShowOffLocked takes this fight's lines off every player, before a
// reset forgets them. Must be called with the lock held.
func (w *World) skyTwinsShowOffLocked(f *skyTwinsFight) {
	for _, p := range w.Players {
		w.skyTwinsLinesOffLocked(p, f)
	}
	f.phase.showing = false
}

// skyTwinsShowPutLocked puts line on p, or changes the one it has in its place,
// so a line keeps its slot in the effects window as its count changes. Must be
// called with the lock held.
func (w *World) skyTwinsShowPutLocked(p *Player, line skyTwinsShowLine, now time.Time) {
	for _, e := range p.Effects {
		if e.SpellID != line.id {
			continue
		}
		if e.Name != line.name || e.Icon != line.icon {
			for j, b := range p.Buffs {
				if b.Name == e.Name && b.Icon == e.Icon {
					p.Buffs[j] = BuffSlot{Icon: line.icon, Name: line.name}
					break
				}
			}
			p.StatsDirty = true // the effects channel again (statesync.go)
		}
		e.Name, e.Icon, e.Stacks, e.Caster, e.Until = line.name, line.icon, line.stacks, line.caster, line.until
		return
	}
	w.addEffectLocked(p, &ActiveEffect{SpellID: line.id, Name: line.name, Icon: line.icon, Stacks: line.stacks,
		Caster: line.caster, Until: line.until, Rules: EffectRules{Harm: true, NoCure: true}}, now)
}
