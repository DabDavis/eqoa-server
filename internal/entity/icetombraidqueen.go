package entity

import (
	"encoding/binary"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

const (
	icetombAnnounceTime    = 7 * time.Second
	icetombQueenPlea       = "Help me heroes, he's got me locked in here"
	icetombQueenStepsOut   = "He's too much for me... I must rest. It's all up to you now, heroes!"
	icetombKingLastWords   = "At last, I'll tell the world my name! It... it... it's...."
	icetombQueenWardColour = 0x3060FFFF // /aura's blue
)

// icetombQueenWard is her ward: a blue shell over every piece and the body.
func icetombQueenWard() PieceAuras {
	var a PieceAuras
	shell := database.ItemAura{Kind: database.AuraShell, Color: icetombQueenWardColour}
	for slot := range AuraPieces {
		a[slot] = shell
	}
	a[AuraBody] = shell
	return a
}

// icetombQueenLookLocked dresses the Queen for the fight's stage: her ward
// once she has stepped out (the final phase), else the recipe's look. Every
// tick, so a reset and a keep restart come right by themselves.
func (w *World) icetombQueenLookLocked(in *dungeonInst) {
	r := in.icetomb.raid
	q := w.NPCs[r.queen]
	if q == nil || q.dungeonLook == nil {
		return
	}
	var want PieceAuras
	if r.stage == icetombFinal {
		want = icetombQueenWard()
	} else {
		for _, a := range w.dungeons.defs[in.def].Scenery {
			if strings.EqualFold(strings.TrimSpace(a.Name), icetombQueenName) {
				for slot, aura := range a.Auras {
					want[slot] = aura
				}
			}
		}
	}
	q.dungeonLook.auras = want
}

func (w *World) icetombQueenLineLocked(in *dungeonInst, line string) {
	w.icetombRaidLineLocked(in, icetombQueenName, line)
}

func (w *World) icetombRaidLineLocked(in *dungeonInst, speaker, line string) {
	world := w.dungeons.defs[in.def].World
	text := speaker + ": " + line
	for _, p := range w.Players {
		if p.World != world || p.Instance != in.id || p.visitsRaid(in.id) {
			continue
		}
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
			w.sendIcetombLineLocked(sess, world, in.id, text)
		}
	}
}

func (w *World) sendIcetombLineLocked(s *session.Session, world uint8, inst uint32, text string) {
	if s.DungeonAnnouncements() {
		sendDungeonAnnouncement(s, world, inst, text)
	} else {
		w.sendColoredLocked(s, text, dungeonColour)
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
		w.icetombFailQueenLocked(in, b, "The Red Queen has fallen. The tomb resets.")
		return
	}
	route := f.config.Raid.QueenRoute
	switch r.stage {
	case icetombWalkToSeal:
		if !w.icetombRouteStepLocked(b, route[:1], &r.routeNext, b.chaseSpeed(), b.chaseStepDT(now)) {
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
		if !w.icetombRouteStepLocked(b, route, &r.routeNext, b.chaseSpeed(), b.chaseStepDT(now)) {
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
		if q.Dead {
			w.icetombFailQueenLocked(in, b, "The Red Queen has fallen. The tomb resets.")
			return
		}
		fallthrough
	case icetombQueenFight:
		if now.Before(r.at) {
			if !now.Before(r.queenPunchAt) {
				delay := SwingDelay(0) // Attack1, the Queen's unarmed swing.
				w.broadcastNPCSwingLocked(q, b.ServerID, uint32(delay/time.Millisecond), HashResourceID("Attack1"))
				r.queenPunchAt = now.Add(delay)
			}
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
		// She steps out behind a ward: her reason, over the HUD, then his.
		w.icetombQueenLineLocked(in, icetombQueenStepsOut)
		w.icetombQueenLookLocked(in)
		w.icetombKitTellLocked(in, b.Name+": Enough, I'll take you all down with me instead.")
	}
}

func (w *World) icetombFailQueenLocked(in *dungeonInst, b *NPC, line string) {
	w.icetombKitTellLocked(in, line)
	d := &w.dungeons.defs[in.def]
	e := d.Entrance
	to := GateSpot{World: d.World, X: e.X, Y: e.Y, Z: e.Z, Place: d.Name + " entrance"}
	for _, p := range w.Players {
		if p.World != d.World || p.Instance != in.id || p.visitsRaid(in.id) || p.Fallen {
			continue
		}
		if p.respawnPending() {
			// The normal respawn sends the client the packet that ends its death screen.
			p.icetombRespawn = in.id
			continue
		}
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil && !p.IsDead() {
			w.gates.due = append(w.gates.due, GateTravel{Sess: sess, P: p, To: to,
				Spell: "Icetomb reset", Facing: e.Facing, HasFacing: true})
		}
	}
	w.icetombResetRaidLocked(in, b)
}

// TakeIcetombRespawn returns the victory landing or a failed Queen phase's entrance.
func (w *World) TakeIcetombRespawn(id EntityID) (GateSpot, float32, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.Players[id]
	if p == nil || p.icetombRespawn == 0 {
		return GateSpot{}, 0, false
	}
	if rally := w.icetombVictoryRespawnLocked(p); rally != nil {
		p.icetombRespawn = 0
		return rally.land, p.Facing, true
	}
	in := w.dungeons.insts[p.icetombRespawn]
	p.icetombRespawn = 0
	if in == nil || p.Instance != in.id {
		return GateSpot{}, 0, false
	}
	d := &w.dungeons.defs[in.def]
	e := d.Entrance
	return GateSpot{World: d.World, X: e.X, Y: e.Y, Z: e.Z, Place: d.Name + " entrance"}, e.Facing, true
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
