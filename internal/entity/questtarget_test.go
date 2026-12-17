package entity

import "testing"

func TestQuestCopyTargetCast(t *testing.T) {
	a := newAssistWorld(t)
	p, talker := a.a, a.orc
	p.HP, p.CharServerID, p.TargetObjectID = 100, 7, aOrc
	talker.NPCType = 0x80
	id, _, ok := a.w.SpawnForQuest(talker.Name, p, true)
	if !ok {
		t.Fatal("no hostile copy")
	}
	view := GetOrCreateVisibility(a.asker)
	view.ChannelEntity[2] = id
	spell := &CastSpell{Scope: 1, Range: 50, Def: SpellDef{Harmful: true}}
	if _, why := a.w.castTargetsLocked(a.asker, p, spell, aOrc); why != castFriendly {
		t.Fatalf("original: %q", why)
	}
	to := a.w.QuestCopyTarget(a.asker, 7, id)
	if to != aRat {
		t.Fatalf("object %d, want %d", to, aRat)
	}
	if targets, why := a.w.castTargetsLocked(a.asker, p, spell, to); why != "" || len(targets) != 1 || targets[0] != id {
		t.Fatalf("cast at the selected copy: %v %q", targets, why)
	}
	if p.TargetObjectID != aOrc || talker.NPCType != 0x80 {
		t.Fatal("changed the server target before the client replied or removed protection")
	}
}

func TestQuestCopyTargetGuards(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Player, *NPC, *NPC)
	}{
		{"other target", func(p *Player, _, _ *NPC) { p.TargetObjectID = aLeader }},
		{"different original", func(_ *Player, _, n *NPC) { n.CopyOf++ }},
		{"protected copy", func(_ *Player, _, n *NPC) { n.NPCType = 0x80 }},
		{"corpse", func(_ *Player, _, n *NPC) { n.Dead = true }},
		{"unselectable", func(_ *Player, _, n *NPC) { n.NoSelect = true }},
		{"other world", func(_ *Player, _, n *NPC) { n.World++ }},
		{"other spawn", func(_ *Player, _, n *NPC) { n.QuestSpawn = false }},
		{"different session character", func(p *Player, _, _ *NPC) { p.CharServerID++ }},
		{"original attackable", func(_ *Player, n, _ *NPC) { n.NPCType = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAssistWorld(t)
			a.a.HP, a.a.CharServerID, a.a.TargetObjectID = 100, 7, aOrc
			a.orc.NPCType = 0x80
			a.rat.Temporary, a.rat.QuestSpawn, a.rat.CopyOf = true, true, a.orc.ServerID
			tc.change(a.a, a.orc, a.rat)
			if to := a.w.QuestCopyTarget(a.asker, 7, a.rat.ServerID); to != NoAssist {
				t.Fatalf("targeted %d", to)
			}
		})
	}
}
