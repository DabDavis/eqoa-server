package entity

import (
	"encoding/binary"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

const icetombAnnounceTime = 7 * time.Second

func (w *World) icetombQueenLineLocked(in *dungeonInst, line string) {
	world := w.dungeons.defs[in.def].World
	for _, p := range w.Players {
		if p.World != world || p.Instance != in.id || p.visitsRaid(in.id) {
			continue
		}
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
			if sess.DungeonAnnouncements() {
				sendDungeonAnnouncement(sess, world, in.id, icetombQueenName+": "+line)
			} else {
				w.sendColoredLocked(sess, icetombQueenName+": "+line, dungeonColour)
			}
		}
	}
}

func sendDungeonAnnouncement(s *session.Session, world uint8, inst uint32, text string) {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeCutscene))
	b = append(b, protocol.DungeonAnnounceLine, world)
	b = binary.LittleEndian.AppendUint32(b, inst)
	b = binary.LittleEndian.AppendUint16(b, uint16(icetombAnnounceTime/time.Millisecond))
	m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCutscene)
	m.SetData(append(b, text...))
	s.Queue().AddWithSequence(m)
}

func (w *World) stepIcetombQueenLocked(in *dungeonInst, b *NPC, now time.Time) {
	f, r := in.icetomb, in.icetomb.raid
	q := w.NPCs[r.queen]
	if q == nil || q.Dead {
		w.icetombKitTellLocked(in, "The Red Queen has fallen. The tomb resets.")
		w.icetombResetRaidLocked(in, b)
		return
	}
	route := f.config.Raid.QueenRoute
	switch r.stage {
	case icetombWalkToSeal:
		if !w.icetombRouteStepLocked(b, route[:1], &r.routeNext, NPCWalkSpeed, b.chaseStepDT(now)) {
			return
		}
		length, delay, fx, _ := npcRound(b)
		b.Facing = headingTo(f.config.Raid.RampSeal[0]-b.X, f.config.Raid.RampSeal[2]-b.Z)
		w.broadcastNPCSwingLocked(b, r.rampArt, uint32(delay/time.Millisecond), fx)
		r.stage, r.at = icetombBreakSeal, now.Add(length)
	case icetombBreakSeal:
		if !now.Before(r.at) {
			w.icetombBreakRampLocked(in)
			r.stage = icetombWalkToQueen
			b.chaseStepDT(now)
		}
	case icetombWalkToQueen:
		if !w.icetombRouteStepLocked(b, route, &r.routeNext, NPCWalkSpeed, b.chaseStepDT(now)) {
			return
		}
		b.Facing = headingTo(q.X-b.X, q.Z-b.Z)
		r.stage, r.at = icetombHealGrace, now.Add(icetombHealGraceTime)
		w.icetombQueenLineLocked(in, "Assist me heroes, I'll face him, keep me healed!")
	case icetombHealGrace:
		if now.Before(r.at) {
			return
		}
		b.castsAt, b.CurrentEnemy = q.ServerID, q.ServerID
		b.chase = chaseState{}
		w.wakeNPCLocked(b)
		_, delay, fx, hits := npcRound(b)
		b.RoundTarget, b.RoundStart, b.RoundHits = q.ServerID, now.Add(-hits[0]), 0
		w.npcSwingLocked(b, q.ServerID, uint32(delay/time.Millisecond), fx, now)
		r.stage, r.at = icetombQueenFight, now.Add(icetombQueenTime)
		// This tick's ordinary AI ran during grace. Start the first hit here;
		// all subsequent swings, crits and procs follow the regular NPC fight.
		w.npcFightNPCLocked(b, q, now)
	case icetombQueenFight:
		if now.Before(r.at) {
			return
		}
		w.icetombStopKingLocked(f, b, now)
		b.castsAt, b.chase = 0, chaseState{}
		delete(b.Threats, q.ServerID)
		for id := range b.Threats {
			p, n := w.Players[id], w.NPCs[id]
			if p != nil && !p.IsDead() && w.npcSharesLocked(b, p) ||
				n != nil && !n.Dead && n.Owner != 0 && w.npcsShareLocked(b, n) {
				continue
			}
			delete(b.Threats, id)
		}
		r.stage = icetombFinal
		b.HP = icetombHP(b, 30)
		w.retargetLocked(b)
		if b.CurrentEnemy == 0 {
			if living := w.raidPlayersLocked(b.World, in.id); len(living) != 0 {
				w.addThreatLocked(b, living[0].ServerID, 1)
			}
		}
		f.kit.nextBreath = now.Add(icetombFinalBreathEvery)
		w.icetombKitTellLocked(in, b.Name+": Enough, I'll take you all down with me instead.")
	}
}

func (w *World) icetombQueenLocked(n *NPC) *icetombRaidFight {
	in := w.dungeons.insts[n.Instance]
	if in != nil && in.icetomb != nil && in.icetomb.raid != nil && in.icetomb.raid.queen == n.ServerID {
		return in.icetomb.raid
	}
	return nil
}

func (w *World) icetombQueenEnemyLocked(n *NPC) EntityID {
	if in, ok := w.icetombBossLocked(n); ok && in.icetomb.raid != nil && in.icetomb.raid.stage == icetombQueenFight {
		return in.icetomb.raid.queen
	}
	return 0
}

func (r *icetombRaidFight) queenHealing() bool {
	return r.stage == icetombHealGrace || r.stage == icetombQueenFight
}

func icetombHealingSpell(d *SpellDef) bool {
	if d.Harmful {
		return false
	}
	for _, e := range d.Effects {
		if (e.Kind == EffectHP || e.Kind == EffectHPTick) && (e.Amount > 0 || e.AmountMax > 0) {
			return true
		}
	}
	return false
}

func (w *World) icetombHealQueenLocked(cs *castState, p *Player, sess *session.Session, q *NPC, now time.Time, r *icetombRaidFight) {
	if !r.queenHealing() || !w.npcSharesLocked(q, p) || p.visitsRaid(q.Instance) || !icetombHealingSpell(&cs.spell.Def) {
		return
	}
	direct, hot := 0, 0
	for _, e := range cs.spell.Def.Effects {
		switch e.Kind {
		case EffectHP:
			direct += max(0, spellAmount(e, p))
		case EffectHPTick:
			hot += max(0, spellAmountOf(e, p, cs.spell.SpellID))
		}
	}
	if direct = min(q.MaxHP-q.HP, direct); direct > 0 {
		q.HP += direct
		w.tellNPCHealOnLocked(sess, q, direct)
	}
	if hot == 0 {
		return
	}
	dur := cs.spell.Def.Duration
	if dur <= 0 {
		dur = tickDuration
	}
	ae := &ActiveEffect{Caster: p.ServerID, SpellID: cs.spell.SpellID, Name: cs.spell.Name, HPTick: hot,
		Until: now.Add(dur), NextTick: now, Ticks: cs.spell.Def.Ticks}
	for i, old := range q.Effects {
		if old.SpellID == ae.SpellID && old.Caster == p.ServerID {
			if old.NextTick.After(now) {
				ae.NextTick = old.NextTick
			}
			q.Effects = append(q.Effects[:i], q.Effects[i+1:]...)
			break
		}
	}
	q.Effects = append(q.Effects, ae)
	if w.affected == nil {
		w.affected = make(map[EntityID]*NPC)
	}
	w.affected[q.ServerID] = q
	w.tickNPCEffectLocked(q, ae, now)
}
