package handlers

import (
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Two clients see different ids for the same talker and its quest copy.
// Neither client has opted in to the quest tracker.
func TestDefectorQuestTarget(t *testing.T) {
	const name = "Akessan Defector"
	w := entity.NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	talk := &entity.NPC{ServerID: 2001, Name: name, NPCType: 0x80, HP: 100, MaxHP: 100, X: 100, Z: 100}
	talk.SpawnX, talk.SpawnZ = talk.X, talk.Z
	w.NPCs[talk.ServerID] = talk
	ev := database.QuestEvent{On: database.EventDone, Do: database.EventSpawn, NPC: name, Hostile: true, Group: true}
	qu := &database.Quest{ID: 42, Steps: []database.QuestStep{
		{Step: 11, Kind: database.StepTalk, Target: name, Events: []database.QuestEvent{ev}},
		{Step: 12, Kind: database.StepLoot, Target: name},
	}}
	sessions := map[uint32]*session.Session{}
	q := &QuestEngine{gw: w, chars: map[uint32]*questChar{}, playerOf: w.SessionPlayer,
		sessionOf: func(id uint32) *session.Session { return sessions[id] }}
	q.cat.byID = map[int]*database.Quest{qu.ID: qu}
	join := func(id, obj uint32) *entity.Player {
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7000 + int(id)}, id, 1, 1, 2, true)
		p := &entity.Player{ServerID: entity.EntityID(1000 + id), CharServerID: id, HP: 100, MaxHP: 100, X: 101, Z: 100, TargetObjectID: obj}
		w.Players[p.ServerID], sessions[id] = p, s
		s.SetECSEntity(p)
		s.SetPlayerObjectID(50000 + id)
		s.SetCharacterInWorld(true)
		view := entity.GetOrCreateVisibility(s)
		view.ChannelEntity[0], view.ChannelObjectID[0] = talk.ServerID, obj
		q.chars[id] = &questChar{serverID: id, quests: map[int]*database.CharQuest{qu.ID: {QuestID: qu.ID, Step: 12}}}
		return p
	}
	owner, mate := join(1, 100001), join(2, 100002)
	other := join(3, 100003) // unrelated player on the same step
	q.mates = func(p *entity.Player) []*entity.Player {
		if p == owner || p == mate {
			return []*entity.Player{owner, mate}
		}
		return nil
	}
	see := func(id uint32, n entity.EntityID, obj uint32) {
		v := entity.GetOrCreateVisibility(sessions[id])
		v.ChannelEntity[1], v.ChannelObjectID[1] = n, obj
	}
	expect := func(id, want uint32) {
		t.Helper()
		var got []uint32
		for _, m := range sessions[id].Queue().GetPending() {
			data := m.Data()
			if len(data) == 6 && binary.LittleEndian.Uint16(data) == uint16(protocol.OpcodeAssistTarget) {
				got = append(got, binary.LittleEndian.Uint32(data[2:]))
			}
		}
		if len(got) == 0 && want == 0 {
			return
		}
		if len(got) != 1 || got[0] != want {
			t.Fatalf("player %d: target requests %v, want %d", id, got, want)
		}
	}
	q.spawnLocked(owner, q.chars[1], qu, 12, ev, false, spawnSlot{})
	if len(q.spawns[1]) != 1 {
		t.Fatal("missing quest spawn")
	}
	foe := q.spawns[1][0].id
	q.syncProgress()
	expect(1, 0) // no usable id yet
	see(1, foe, 100002)
	see(2, foe, 100001)
	see(3, foe, 100004)
	q.chars[2].quests[qu.ID].Step = 11
	q.syncProgress()
	expect(1, 100002)
	expect(2, 0)
	expect(3, 0)
	q.chars[2].quests[qu.ID].Step = 12
	q.spawns[1][0].group = false
	q.syncProgress()
	expect(2, 0) // private encounter
	q.spawns[1][0].group = true
	q.syncProgress()
	expect(1, 0) // no second request even if the first target update is delayed
	expect(2, 100001)
	expect(3, 0)
	// A lost body gives a fresh encounter. Only the player still on the
	// talker switches, even if the other player later reselects the talker.
	if _, ok := w.DespawnNPC(foe); !ok {
		t.Fatal("despawn failed")
	}
	q.chars[3].quests[qu.ID].Step = 13
	q.chars[2].quests[qu.ID].Step = 11
	q.respawnLost()
	q.chars[2].quests[qu.ID].Step = 12
	raised := q.spawns[1]
	retry := raised[len(raised)-1].id
	if retry == foe {
		t.Fatal("the quest did not replace the lost copy")
	}
	see(1, retry, 100005)
	see(2, retry, 100006)
	w.SetTarget(mate.ServerID, entity.NoAssist)
	q.syncProgress()
	expect(1, 100005)
	expect(2, 0)
	w.SetTarget(mate.ServerID, 100002)
	q.syncProgress()
	expect(1, 0)
	expect(2, 0)
	swing := entity.Swing{Reach: 10, Delay: time.Second}
	if w.EngageAttack(sessions[1], 100001, swing, time.Now()) || !w.EngageAttack(sessions[1], 100005, swing, time.Now()) {
		t.Fatal("the original must stay protected and the selected copy must accept a direct attack")
	}
	// Two separate encounters join a group. The third player has no
	// unambiguous shared target, even with both opponents in view.
	q.chars[3].quests[qu.ID].Step = 12
	q.spawnLocked(other, q.chars[3], qu, 12, ev, false, spawnSlot{})
	if len(q.spawns[3]) != 1 {
		t.Fatal("missing independent encounter")
	}
	second := q.spawns[3][0].id
	see(3, second, 100009)
	v := entity.GetOrCreateVisibility(sessions[2])
	v.ChannelEntity[2], v.ChannelObjectID[2] = second, 100010
	q.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{owner, mate, other} }
	q.syncProgress()
	expect(1, 0)
	expect(2, 0)
	expect(3, 100009)
}
