package entity

import (
	"encoding/json"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// buffsave.go — a player's spell effects kept over a logout.
//
// The reference server keeps them, and their time runs only while the character is in
// the world (2026-10-21, claude-notes/casting-sandstorm-20261021.md §6):
// Rockskin and Nature's Wisdom, 30 minutes each, were still on a druid 54
// minutes after they were cast, about 5 of them spent online, and came back
// at the login with their stats (AC 150, WIS 87, max HP 536, max power 1025;
// the base fields unbuffed). A Minor Healing cast 1.5 s before a logout was
// on again at the next login, 40 s later, ticked at once and wore off 12.4 s
// after: its time had run some 10 s past the logout, as though the character
// stayed in the world that long. Here the time stops at the logout.
//
// What is kept is the effect as it landed (its ticks and stat changes worked
// out from its caster's stats then), what is left of it, and of its next tick.

// The flags a kept effect's row carries.
const (
	buffRoot = 1 << iota
	buffSnare
	buffSpeed
	buffInvis
)

// SavedEffects is a player's spell effects as they are kept, what is left of
// each now; ok is false when id is no player in the world.
func (w *World) SavedEffects(id EntityID, now time.Time) (rows []database.BuffRow, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.Players[id]
	if p == nil {
		return nil, false
	}
	return savedEffects(p, now), true
}

// savedMods is an effect's mods column: its stat changes and, beside them, a
// proc's damage (proc.go), which has no column of its own; a row kept before
// procs reads as none.
type savedMods struct {
	StatMods
	// Burned Hands and Resurrection Effects expire even while logged out.
	ExpiresAtMS int64 `json:",omitempty"`
	Proc        int   `json:",omitempty"`
	ProcMax     int   `json:",omitempty"`
	// a proc scaled by its bearer's stat, and a proc's cap (proc.go)
	ProcScale    Stat `json:",omitempty"`
	ProcScalePct int  `json:",omitempty"`
	ProcCap      int  `json:",omitempty"`
	// a proc for the undead alone; none on a row kept before
	ProcUndead bool `json:",omitempty"`
	// a proc buff's procs past the first (proc.go's MoreProc); none on a row
	// kept before (petition 5645)
	MoreProcs []MoreProc `json:",omitempty"`
	// an illusion's body and its scale (illusion.go); a row kept before
	// illusions reads as none
	Form     uint32  `json:",omitempty"`
	FormSize float32 `json:",omitempty"`
	// a were form's full figures (werescale.go); none on a row kept before:
	// its Mods are then taken as its full figures
	WereBase *StatMods `json:",omitempty"`
	// a workbook effect's rules (workbook.go) and its spell procs
	// (workbookmore.go); none on a row kept before
	Rules      *EffectRules `json:",omitempty"`
	ProcSpells []ProcSpell  `json:",omitempty"`
	// a heal over time's ticks left (hot.go); a row kept before reads as
	// none, an effect that ticks until it ends
	Ticks int `json:",omitempty"`
	// a heal over time's slot (hot.go); a row kept before reads as 0, a slot
	// of its own
	HoTSlot int `json:",omitempty"`
	// a damage shield or defensive proc (dshield.go); a row kept before
	// reads as none
	Shield *Shield `json:",omitempty"`
	// a ceiling on the maximum power (powercap.go); a row kept before reads
	// as none
	PowerCap *int `json:",omitempty"`
	// a beneficial spell's line and rank (buffline.go); a row kept before
	// reads as none
	Line string `json:",omitempty"`
	Rank int    `json:",omitempty"`
	// its spell's named set (exclusive.go); a row kept before reads as none
	Exclusive string `json:",omitempty"`
	// a meal's or a drink's rule (consumable.go); a row kept before reads as
	// none, the default rule
	Food *FoodRule `json:",omitempty"`
	// what each of its lasting parts puts on and whether it has ended
	// (parts.go): a part a hit, a cast or an action ended is gone from the
	// effect's own fields and marked so here, so a login brings it back on
	// no one; a row kept before reads as none (it ends whole, as then)
	Parts []*effectPart `json:",omitempty"`
	// how long a potion's has run (ActiveEffect.began); a row kept before
	// reads as none
	RanMS int64 `json:",omitempty"`
	// whose its ticks' figures are (numbertags.go): a proc's, a pet's, a
	// gift's; none, a spell of its caster's (a row kept before reads so)
	Figures castFigures `json:",omitempty"`
}

func savedEffects(p *Player, now time.Time) []database.BuffRow {
	// a pet's own buff ends with the logout (a keep restart carries it with
	// the pet: keeppet.go)
	return effectRows(p.Effects, now, func(e *ActiveEffect) bool { return !e.petBound })
}

// effectRows is the effects as they are kept, those keep takes (nil: all)
// that have time left and are no duel's harm or creature's poison.
func effectRows(effects []*ActiveEffect, now time.Time, keep func(*ActiveEffect) bool) []database.BuffRow {
	var rows []database.BuffRow
	for _, e := range effects {
		left := e.Until.Sub(now)
		if e.draughtTicksLeft() {
			left = max(left, time.Millisecond)
		}
		// a duel's harm ends with it (duel.go), a creature's poison with the logout; a were's
		// infection is its own row's, put on again at the login (wereinfect.go); a Sky
		// Twins line is the fight's, put on again while it lasts (skytwinsshow.go)
		if left <= 0 || e.duelFoe != 0 || e.npcFoe != 0 || infectionEffect(e.SpellID) || skyTwinsShowEffect(e.SpellID) || keep != nil && !keep(e) {
			continue
		}
		tick := int64(-1)
		if !e.NextTick.IsZero() && (e.HPTick != 0 || e.PowerTick != 0) {
			tick = max(0, e.NextTick.Sub(now).Milliseconds())
		}
		sm := savedMods{StatMods: e.Mods, Proc: e.Proc, ProcMax: e.ProcMax, ProcScale: e.ProcScale, ProcScalePct: e.ProcScalePct,
			ProcCap: e.ProcCap, ProcUndead: e.ProcUndead, Form: e.Form, FormSize: e.FormSize, Ticks: e.Ticks, HoTSlot: e.HoTSlot, Shield: e.Shield, Line: e.Line, Rank: e.Rank, Exclusive: e.Exclusive,
			Food: e.Food, Parts: e.parts, Figures: e.figures, WereBase: e.WereBase}
		if e.PowerCapped {
			top := e.PowerCap
			sm.PowerCap = &top
		}
		if e.Rules != (EffectRules{}) {
			r := e.Rules
			sm.Rules = &r
		}
		if e.SpellID == mythicBurnedHandsID || e.SpellID == resurrectionEffectsID {
			sm.ExpiresAtMS = e.Until.UnixMilli()
		}
		if _, potion := potionOfEffect(e.SpellID); potion && !e.began.IsZero() {
			sm.RanMS = max(now.Sub(e.began).Milliseconds(), 1)
		}
		sm.ProcSpells = e.ProcSpells
		sm.MoreProcs = e.MoreProcs
		mods, _ := json.Marshal(sm)
		flags := 0
		for _, f := range []struct {
			on  bool
			bit int
		}{{e.Root, buffRoot}, {e.Snare, buffSnare}, {e.Speed, buffSpeed}, {e.Invis, buffInvis}} {
			if f.on {
				flags |= f.bit
			}
		}
		rows = append(rows, database.BuffRow{SpellID: e.SpellID, Name: e.Name, Icon: e.Icon, Caster: uint32(e.Caster),
			LeftMS: left.Milliseconds(), TickMS: tick, HPTick: e.HPTick, PowerTick: e.PowerTick, Mods: string(mods), Flags: flags})
	}
	return rows
}

// RestoreEffects puts kept effects back on a session's player, their time
// running again from now, as it logs in; the stat and effects channels carry
// them from the next tick, and the world entry's 0x00F8 a speed one. It
// returns how many it put back.
func (w *World) RestoreEffects(sess *session.Session, rows []database.BuffRow, now time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return 0
	}
	n := 0
	for _, r := range rows {
		// a relic's buff only where heroic marks are on (heroicmarks.go)
		if r.LeftMS <= 0 || p.hasEffect(r.SpellID) || infectionEffect(r.SpellID) || !w.heroicMarks && heroicRelicBuff(r.SpellID) {
			continue
		}
		ae := effectFromRow(r, now)
		if !now.Before(ae.Until) || featureEffectLocked(p, ae) {
			continue
		}
		if IsWereForm(ae.Name) {
			ae.scaleWereForm(p.Level) // its stats by the level; a form kept before as full figures (werescale.go)
		}
		p.Effects = append(p.Effects, ae)
		// New casts already put weaker ticks before stronger ones. A legacy
		// save can have Faithful first and a weaker target tick after it.
		// Process the held tick first so it cannot also fire on the pulse
		// that spends the winner's last tick and clears its NextTick.
		if ae.HoTSlot == hotTargetSlot && ae.HPTick > 0 {
			j := len(p.Effects) - 1
			for i := j - 1; i >= 0; i-- {
				prev := p.Effects[i]
				if prev.HoTSlot != hotTargetSlot || prev.HPTick <= 0 {
					continue
				}
				if prev.HPTick <= ae.HPTick {
					break
				}
				p.Effects[i], p.Effects[j] = ae, prev
				j = i
			}
		}
		if ae.Name != "" && len(p.Buffs) < MaxEffects {
			p.Buffs = append(p.Buffs, BuffSlot{Icon: ae.Icon, Name: ae.Name})
		}
		n++
	}
	p.Mods = sumEffectMods(p.Effects)                 // buffline.go: a stat nested lines share counts once
	if top, ok := p.powerCap(); ok && p.Power > top { // powercap.go
		p.Power = max(top, 0)
	}
	if top, ok := p.hpCap(); ok && p.HP > top { // hpcap.go
		p.HP = top
	}
	p.StatsDirty = true
	return n
}

// effectFromRow is a kept effect made again, its time running from now.
func effectFromRow(r database.BuffRow, now time.Time) *ActiveEffect {
	ae := &ActiveEffect{SpellID: r.SpellID, Name: r.Name, Icon: r.Icon, Caster: EntityID(r.Caster),
		Until: now.Add(time.Duration(r.LeftMS) * time.Millisecond), HPTick: r.HPTick, PowerTick: r.PowerTick,
		Root: r.Flags&buffRoot != 0, Snare: r.Flags&buffSnare != 0, Speed: r.Flags&buffSpeed != 0, Invis: r.Flags&buffInvis != 0}
	if r.TickMS >= 0 {
		ae.NextTick = now.Add(time.Duration(r.TickMS) * time.Millisecond)
	}
	if r.Mods != "" {
		var sm savedMods
		_ = json.Unmarshal([]byte(r.Mods), &sm)
		if sm.ExpiresAtMS != 0 {
			ae.Until = time.UnixMilli(sm.ExpiresAtMS)
		}
		if sm.RanMS > 0 {
			ae.began = now.Add(-time.Duration(sm.RanMS) * time.Millisecond)
		}
		ae.Mods, ae.Proc, ae.ProcMax = sm.StatMods, sm.Proc, sm.ProcMax
		ae.ProcScale, ae.ProcScalePct, ae.ProcCap = sm.ProcScale, sm.ProcScalePct, sm.ProcCap
		ae.ProcUndead = sm.ProcUndead
		ae.MoreProcs = sm.MoreProcs
		ae.Form, ae.FormSize = sm.Form, sm.FormSize
		ae.WereBase = sm.WereBase
		ae.Ticks = sm.Ticks
		ae.HoTSlot = sm.HoTSlot
		ae.Shield = sm.Shield
		ae.Line, ae.Rank, ae.Exclusive = sm.Line, sm.Rank, sm.Exclusive
		if sm.Rules != nil {
			ae.Rules = *sm.Rules
		}
		if sm.Food != nil {
			r := *sm.Food
			r.Since = now // its fights count from the login
			ae.Food = &r
		}
		ae.ProcSpells = sm.ProcSpells
		ae.parts = sm.Parts
		ae.figures = sm.Figures
		if sm.PowerCap != nil {
			ae.PowerCap, ae.PowerCapped = *sm.PowerCap, true
		}
	}
	// Old saves used the spell ID as a private slot. The player and pet
	// restore paths share this decoder. Keep the remaining tick schedule.
	if ae.SpellID == faithfulHealingID && ae.HPTick > 0 && (ae.HoTSlot == faithfulHealingID || ae.HoTSlot == 0) {
		ae.HoTSlot = hotTargetSlot
	}
	return ae
}

func (p *Player) hasEffect(spellID int) bool {
	for _, e := range p.Effects {
		if e.SpellID == spellID {
			return true
		}
	}
	return false
}

// PlayerSpeed is the session's player's run speed with its effects, for the
// world entry's 0x00F8; def with no player.
func (w *World) PlayerSpeed(sess *session.Session, def float32) float32 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if p := w.sessionPlayerLocked(sess); p != nil {
		return p.SpeedNow()
	}
	return def
}
