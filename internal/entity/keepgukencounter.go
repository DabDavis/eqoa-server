package entity

import (
	"slices"
	"time"
)

type keptBuggup struct {
	Phase             buggupPhase
	Player            keptDungeonRef
	Pet               EntityID
	Order             [4]int
	Waves             int
	Due, Impact, Next time.Time
	Beam              [4]float32
	Reach             float32
	Hits              int
	FX                uint32
	Marks             []EntityID
	Seals             [2][2]EntityID
	Blockers          [2]EntityID
}

func (w *World) keepBuggupLocked(f *buggupTrial) *keptBuggup {
	if f == nil || f.phase == buggupIdle {
		return nil
	}
	return &keptBuggup{Phase: f.phase, Player: w.keepDungeonRefLocked(f.player), Pet: f.pet, Order: f.order,
		Waves: f.waves, Due: f.due, Impact: f.impact, Next: f.nextCast, Beam: keepMythicBeam(f.beam), Reach: f.reach,
		Hits: f.hits, FX: f.fx, Marks: slices.Clone(f.marks), Seals: f.seals, Blockers: f.blockers}
}

func (w *World) restoreBuggupLocked(b *NPC, k *keptBuggup, ids map[EntityID]EntityID, pause time.Duration) *buggupTrial {
	f := &buggupTrial{boss: b.ServerID}
	if k == nil {
		b.setGukProtection(true)
		return f
	}
	f.phase, f.player, f.pet = k.Phase, w.dungeonRefLocked(k.Player, ids), ids[k.Pet]
	f.order, f.waves, f.due, f.impact, f.nextCast = k.Order, k.Waves, k.Due, k.Impact, k.Next
	f.beam, f.reach, f.hits, f.fx = restoreMythicBeam(k.Beam), k.Reach, k.Hits, k.FX
	f.marks = remapDungeonActors(ids, k.Marks)
	for i, row := range k.Seals {
		f.seals[i] = [2]EntityID{ids[row[0]], ids[row[1]]}
		f.blockers[i] = ids[k.Blockers[i]]
	}
	shiftDungeonTimes(pause, &f.due, &f.impact, &f.nextCast)
	b.setGukProtection(f.phase != buggupFighting)
	b.buggupShell = f.phase == buggupWave || f.phase == buggupWaiting
	if f.phase == buggupWalking {
		w.buggupWalkLocked(b)
	}
	return f
}

type keptShutaki struct {
	Party         []uint32
	Props         []EntityID
	Floors        [len(shutakiBeds)]EntityID
	Fog           []keptShutakiFog
	OriginX       float32
	Color, Pulses int
	Start, Next   time.Time
	Mist          bool
}

type keptShutakiFog struct {
	ID   EntityID
	X, Z float32
	Next time.Time
}

func (w *World) keepShutakiLocked(f *shutakiFight) *keptShutaki {
	if f == nil || f.party == nil {
		return nil
	}
	b := w.NPCs[f.boss]
	if b == nil || b.Dead {
		return nil
	}
	k := &keptShutaki{Props: slices.Clone(f.props), Floors: f.floors, OriginX: f.originX, Color: f.color,
		Pulses: f.pulses, Start: f.start, Next: f.next, Mist: b.shutakiMist}
	for _, p := range f.party {
		k.Party = append(k.Party, p.CharServerID)
	}
	slices.Sort(k.Party)
	for _, fog := range f.fog {
		k.Fog = append(k.Fog, keptShutakiFog{fog.id, fog.x, fog.z, fog.nextCloud})
	}
	return k
}

func (w *World) restoreShutakiLocked(b *NPC, k *keptShutaki, ids map[EntityID]EntityID, pause time.Duration) *shutakiFight {
	f := &shutakiFight{boss: b.ServerID}
	if k == nil {
		b.setGukProtection(true)
		return f
	}
	f.party = make(map[EntityID]*Player, len(k.Party))
	for _, char := range k.Party {
		if p := w.playerByCharLocked(char); p != nil && w.npcSharesLocked(b, p) {
			f.party[p.ServerID] = p
		}
	}
	f.props = remapDungeonActors(ids, k.Props)
	for i, id := range k.Floors {
		f.floors[i] = ids[id]
	}
	f.originX, f.color, f.pulses, f.start, f.next = k.OriginX, k.Color, k.Pulses, k.Start, k.Next
	if k.Mist && f.originX == 0 { // Older saves omitted the fog origin.
		f.originX = max(shutakiWest, min(b.X, shutakiEast))
	}
	shiftDungeonTimes(pause, &f.start, &f.next)
	for _, fog := range k.Fog {
		m := mistPoint{id: ids[fog.ID], x: fog.X, z: fog.Z, nextCloud: fog.Next}
		shiftDungeonTimes(pause, &m.nextCloud)
		f.fog = append(f.fog, m)
	}
	b.shutakiMist = k.Mist
	b.setGukProtection(k.Mist)
	return f
}

type keptAssassin struct {
	Boss               EntityID
	Waves              int
	Reveal, NextPoison time.Time
	Poisons            [4]int
	PoisonIndex        int
	Shadows            []EntityID
}

func keepAssassin(f *assassinFight) *keptAssassin {
	if f == nil || f.boss.Dead {
		return nil
	}
	k := &keptAssassin{Boss: f.boss.ServerID, Waves: f.waves, Reveal: f.reveal, NextPoison: f.nextPoison,
		Poisons: f.poisons, PoisonIndex: f.poisonIndex}
	for _, n := range f.shadows {
		k.Shadows = append(k.Shadows, n.ServerID)
	}
	return k
}

func (w *World) restoreAssassinLocked(in *dungeonInst, k *keptAssassin, ids map[EntityID]EntityID, pause time.Duration) {
	if k == nil {
		return
	}
	b := w.NPCs[ids[k.Boss]]
	if b == nil || b.Dead {
		return
	}
	f := &assassinFight{boss: b, waves: k.Waves, reveal: k.Reveal, nextPoison: k.NextPoison, poisons: k.Poisons,
		poisonIndex: k.PoisonIndex, smoke: make(map[*NPC]assassinPuff)}
	shiftDungeonTimes(pause, &f.reveal, &f.nextPoison)
	if !f.reveal.IsZero() {
		b.HiddenUntil = f.reveal.Add(time.Second)
	}
	for _, id := range k.Shadows {
		if n := w.NPCs[ids[id]]; n != nil && !n.Dead {
			f.shadows = append(f.shadows, n)
		}
	}
	in.assassin = f
}

type keptHoptor struct {
	Phase    hoptorPhase
	Guards   [2]EntityID
	Assassin EntityID
	Shield   bool
}

type keptChareek struct {
	Announced, Pending, CalledAgra bool
	Waves                          int
	Used                           [len(chareekLandings)]bool
}

func keepHoptor(n *NPC, f *hoptorFight) *keptHoptor {
	if f == nil {
		return nil
	}
	return &keptHoptor{f.phase, f.guards, f.assassin, n.gukProtected}
}

func keepChareek(f *chareekFight) *keptChareek {
	if f == nil {
		return nil
	}
	return &keptChareek{f.announced, f.pending, f.calledAgra, f.waves, f.used}
}

func (w *World) restoreGukTemplateLocked(n *NPC, k *keptDungeonTemplate, ids map[EntityID]EntityID) {
	if h := k.Hoptor; h != nil && w.isHoptorLocked(n) {
		n.fight().hoptor = &hoptorFight{h.Phase, [2]EntityID{ids[h.Guards[0]], ids[h.Guards[1]]}, ids[h.Assassin]}
		n.setGukProtection(h.Shield)
	}
	if c := k.Chareek; c != nil && w.isChareekLocked(n) {
		n.fight().chareek = &chareekFight{c.Announced, c.Pending, c.CalledAgra, c.Waves, c.Used}
	}
}

func (w *World) restoreGukEncountersLocked(in *dungeonInst, k *KeptDungeonInst, ids map[EntityID]EntityID, pause time.Duration) {
	if !w.gukWardEnabled || w.dungeons.defs[in.def].Key != gukTestKey || w.dungeons.defs[in.def].World != 14 {
		return
	}
	for _, id := range in.npcs {
		b := w.NPCs[id]
		if b == nil || b.Dead || b.stepPlaced {
			continue
		}
		switch b.CopyOf {
		case buggupRow:
			in.buggup = w.restoreBuggupLocked(b, k.Buggup, ids, pause)
		case shutakiRow:
			in.shutaki = w.restoreShutakiLocked(b, k.Shutaki, ids, pause)
		}
	}
	w.restoreAssassinLocked(in, k.Assassin, ids, pause)
	w.openGukMinisLocked(in)
	w.restoreGukMinisLocked(k.GukMinis, ids, pause)
}
