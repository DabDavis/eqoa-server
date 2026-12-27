package entity

import (
	"encoding/binary"
	"maps"
	"time"

	"github.com/eqoa/server/internal/cutscene"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

const introWaitLine = "The party is viewing the arena. Combat will open when everyone is ready."

// The hold belongs to the copy, while each viewer has its own load and playback clock.
// Ticket and membership are checked on every reply, including replies after a reconnect.
type dungeonIntro struct {
	Serial  uint32                 `json:"serial"`
	Seen    map[uint32]bool        `json:"seen,omitempty"`
	Viewers map[uint32]introViewer `json:"viewers,omitempty"`
}

type introViewer struct {
	Player   EntityID         `json:"player"`
	Session  uint32           `json:"session"`
	Endpoint uint32           `json:"endpoint"`
	Ticket   uint32           `json:"ticket"`
	owner    *session.Session // a takeover gets its own ticket. Kept sessions resume their reliable stream.
	Phase    byte             `json:"phase"` // 0 travelling, 1 waiting for the renderer, 3 playing
	Started  time.Time        `json:"started,omitzero"`
	Until    time.Time        `json:"until"`
}

func (d *dungeonIntro) snapshot() *dungeonIntro {
	if d.Serial == 0 {
		return nil
	}
	kept := &dungeonIntro{Serial: d.Serial, Seen: maps.Clone(d.Seen), Viewers: maps.Clone(d.Viewers)}
	for char, v := range kept.Viewers {
		v.owner = nil
		kept.Viewers[char] = v
	}
	return kept
}

func (w *World) HasDungeonIntros() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.dungeons.hasIntros
}

func (w *World) introHeldLocked(world uint8, inst uint32) bool {
	if !w.dungeons.hasIntros || inst == 0 {
		return false
	}
	in := w.dungeons.insts[inst]
	return in != nil && len(in.intro.Viewers) != 0 && w.dungeons.defs[in.def].World == world
}

func (w *World) introViewLocked(p *Player, now time.Time) (float32, float32) {
	if w.dungeons.hasIntros && p.Instance != 0 {
		if in := w.dungeons.insts[p.Instance]; in != nil && w.dungeons.defs[in.def].World == p.World {
			if v, ok := in.intro.Viewers[p.CharServerID]; ok && v.Phase == 3 {
				eye := w.dungeons.defs[in.def].Intro.EyeAt(now.Sub(v.Started).Milliseconds())
				return eye[0], eye[2]
			}
		}
	}
	return p.X, p.Z
}

func (w *World) introFightActiveLocked(in *dungeonInst) bool {
	if w.raidPullActiveLocked(in) {
		return true
	}
	on := false
	w.readHatersLocked(func(n *NPC) { // npcsets.go
		on = on || n.Instance == in.id && n.World == w.dungeons.defs[in.def].World && !n.Dead && (n.CurrentEnemy != 0 || len(n.Threats) != 0)
	})
	return on
}

// reserveDungeonIntroLocked reserves p's intro. again: an entry (the door, a summon, a raid's rez return) plays it
// even to one who has seen it, skippable as ever (the owner, 2026-12-10: "make it always show but skippable
// cutscene"); a login or reconnect into the instance (again false) plays it only to one who has not, so a dropped
// connection or a keep restart does not replay it to everyone standing in the arena. No intro starts during a pull
// (introFightActiveLocked); Seen still lets one who has seen it back in then (raidEntryRefusalLocked).
func (w *World) reserveDungeonIntroLocked(p *Player, in *dungeonInst, s *session.Session, now time.Time, again bool) {
	d := &in.intro
	if in.icetomb != nil && in.icetomb.rally != nil {
		return
	} // victory returns never replay the entrance
	if w.dungeons.defs[in.def].Intro == nil || (!again && d.Seen[p.CharServerID]) || p.visitsRaid(in.id) {
		return
	}
	if s == nil {
		s = w.findSessionByEntityIDLocked(p.ServerID)
	}
	if s == nil || !s.Cutscenes() {
		return
	}
	if old, exists := d.Viewers[p.CharServerID]; exists && old.belongsTo(s, p) {
		return
	}
	if w.introFightActiveLocked(in) {
		return
	}
	if d.Viewers == nil {
		d.Viewers = make(map[uint32]introViewer)
	}
	d.Serial++
	if d.Serial == 0 {
		d.Serial++
	}
	d.Viewers[p.CharServerID] = introViewer{Player: p.ServerID, Session: s.SessionID(), Endpoint: s.InstanceID(), Ticket: d.Serial, owner: s, Until: now.Add(2 * time.Minute)}
}

// Arm only after the transfer has been queued, including between two copies of the same world.
func (w *World) ArmDungeonIntro(s *session.Session) {
	if !s.Cutscenes() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(s)
	if p == nil || w.Players[p.ServerID] != p {
		return
	}
	in := w.dungeons.insts[p.Instance]
	if in == nil || w.dungeons.defs[in.def].World != p.World || p.IsDead() {
		return
	}
	w.armIntroLocked(s, p, in)
}

// CancelIntroTransfer releases a door reservation if it failed before placing the player.
func (w *World) CancelIntroTransfer(s *session.Session, id, ticket uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	in, p := w.dungeons.insts[id], w.sessionPlayerLocked(s)
	if in == nil || p == nil {
		return
	}
	v, ok := in.intro.Viewers[p.CharServerID]
	if ok && v.Ticket == ticket && v.Phase == 0 && v.belongsTo(s, p) {
		w.finishIntroLocked(in, p.CharServerID, false)
	}
}

func (w *World) armIntroLocked(s *session.Session, p *Player, in *dungeonInst) {
	v, ok := in.intro.Viewers[p.CharServerID]
	if !ok || v.Phase != 0 || !v.belongsTo(s, p) {
		return
	}
	v.Phase = 1
	in.intro.Viewers[p.CharServerID] = v
	if track := w.dungeons.defs[in.def].Music; track != "" && !in.encounterDone() {
		// Queue the hint before arming so the client has it before it can answer ready.
		sendArenaMusic(s, arenaMusicPreloadKind, in.id, v.Ticket, p.World, track)
	}
	sendIntro(s, 1, in.id, v.Ticket, p.World, nil)
}

// A login into an existing instance can negotiate after placement. A prior
// session's request cannot be completed by a different player's connection.
func (w *World) DungeonIntroLogin(s *session.Session, firstOffer bool, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.sessionPlayerLocked(s); p != nil && w.Players[p.ServerID] == p && !p.IsDead() {
		if in := w.dungeons.insts[p.Instance]; in != nil && w.dungeons.defs[in.def].World == p.World {
			// A pending door transfer will arm after its teleport. An old load or a
			// repeated capability offer on this connection must not arm it early.
			if old, ok := in.intro.Viewers[p.CharServerID]; ok && old.belongsTo(s, p) {
				if old.owner != nil || !firstOffer {
					return
				}
				// A fresh connection can reuse endpoint IDs after a keep restart.
				delete(in.intro.Viewers, p.CharServerID)
			}
			w.reserveDungeonIntroLocked(p, in, s, now, false)
			if !w.travelDueLocked(p) {
				w.armIntroLocked(s, p, in)
			}
		}
	}
}

func (v introViewer) belongsTo(s *session.Session, p *Player) bool {
	return v.Player == p.ServerID && v.Session == s.SessionID() && v.Endpoint == s.InstanceID() && (v.owner == nil || v.owner == s)
}

func sendIntro(s *session.Session, kind byte, inst, ticket uint32, world uint8, scene *cutscene.Scene) {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeCutscene))
	b = append(b, kind)
	b = binary.LittleEndian.AppendUint32(b, inst)
	b = binary.LittleEndian.AppendUint32(b, ticket)
	if kind == 1 {
		b = append(b, world)
	}
	if scene != nil {
		b = scene.Append(b)
	}
	m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCutscene)
	m.SetData(b)
	s.Queue().AddWithSequence(m)
}

func (w *World) DungeonIntroReply(s *session.Session, kind byte, id, ticket uint32, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(s)
	in := w.dungeons.insts[id]
	if in == nil || p == nil || w.Players[p.ServerID] != p || p.Instance != id || w.dungeons.defs[in.def].World != p.World || !s.Cutscenes() {
		return
	}
	v, ok := in.intro.Viewers[p.CharServerID]
	if !ok || v.Ticket != ticket || !v.belongsTo(s, p) || !now.Before(v.Until) {
		return
	}
	switch {
	case kind == 2 && v.Phase == 1 && !p.IsDead():
		scene := w.dungeons.defs[in.def].Intro
		v.Phase = 3
		v.Started = now
		v.Until = now.Add(time.Duration(scene.Duration())*time.Millisecond + 15*time.Second)
		in.intro.Viewers[p.CharServerID] = v
		w.syncArenaMusicLocked(p, s)
		sendIntro(s, 3, id, ticket, p.World, scene)
	case kind == 4 && (v.Phase == 3 || v.Phase == 1):
		w.finishIntroLocked(in, p.CharServerID, true)
		// Each viewer finishes or skips independently. Others may still be watching.
		if f := in.icetomb; f != nil && f.raid != nil && !f.done && !p.IsDead() && !p.visitsRaid(id) {
			w.sendIcetombLineLocked(s, p.World, id, icetombQueenName+": "+icetombQueenPlea)
		}
		if len(in.intro.Viewers) > 0 {
			w.sendColoredLocked(s, introWaitLine, dungeonColour)
		}
	}
}

func (w *World) finishIntroLocked(in *dungeonInst, char uint32, seen bool) {
	if _, ok := in.intro.Viewers[char]; !ok {
		return
	}
	delete(in.intro.Viewers, char)
	if seen {
		if in.intro.Seen == nil {
			in.intro.Seen = make(map[uint32]bool)
		}
		in.intro.Seen[char] = true
	}
	if len(in.intro.Viewers) == 0 {
		w.dungeonTellLocked(in.id, w.dungeons.defs[in.def].World, "The party is ready. Combat is open.", dungeonColour)
	}
}

func (w *World) dropIntroViewerLocked(p *Player) {
	if in := w.dungeons.insts[p.Instance]; in != nil {
		w.finishIntroLocked(in, p.CharServerID, false)
	}
}

func (w *World) tickIntroLocked(in *dungeonInst, now time.Time) {
	for char, v := range in.intro.Viewers {
		p := w.Players[v.Player]
		expired := !now.Before(v.Until)
		if !expired && p != nil && p.Instance == in.id && !p.IsDead() && (v.Phase == 0 || p.World == w.dungeons.defs[in.def].World) {
			continue
		}
		if s := w.findSessionByEntityIDLocked(v.Player); s != nil && v.Phase != 0 {
			sendIntro(s, 5, in.id, v.Ticket, 0, nil)
		}
		w.finishIntroLocked(in, char, expired || v.Phase == 3)
	}
}
