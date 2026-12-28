package handlers

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func seedHeroicMarkPrerequisites(t *testing.T, db *database.SQLiteDB) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO cmcatalog (id,name,mastery,rank,cost) VALUES (211, 'God Touched', 'God Touched', 1, 75), (141, 'Godborn', 'Godborn', 1, 100)`,
		`INSERT INTO spellpattern (spellid,abilitylvl,unk2,unk3,range,casttime,power,iconColor,icon,scope,recast,eqprequire,spellname,spelldesc)
		  VALUES (675,34,0,0,0,0,0,0,0,1,0,0,'Bait',''), (1608,34,0,0,0,0,0,0,0,1,0,0,'Bait','')`,
		`INSERT INTO spelleffect (spellid,line,fxdict,source,effects) VALUES
		  (675,'Target, Increase Hate by 594 ; Increase 16% based on STR',0,'test',
		  '{"v":1,"target_type":"Enemy","harmful":true,"effects":[{"kind":"hate","amount":594,"scale":"str","scale_pct":16}]}'),
		  (1608,'Target, Increase Hate by 594 ; Increase 11% based on STR',0,'test','')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHeroicMarksRaidLoot(t *testing.T) {
	for _, set := range database.HeroicMarkSets() {
		t.Run(set.Name, func(t *testing.T) { heroicMarksRaidLoot(t, &set) })
	}
}

// Without guaranteed marks every drop is a pick of any role.
func TestHeroicMarksWithoutGuarantees(t *testing.T) {
	r := newRaidLootRig(t, 1)
	seedHeroicMarkPrerequisites(t, r.f.db)
	if err := r.f.db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	set := database.HeroicMarksFor(entity.EncounterMythicSkyTwins)
	previous := set.DropsPerRole
	set.DropsPerRole = 0
	t.Cleanup(func() { set.DropsPerRole = previous })
	r.dice = []int{3, 3, 3, 3, 3}
	drops := r.f.h.rollHeroicMarks(set.Boss)
	if len(drops) != 5 || len(r.dice) != 0 {
		t.Fatalf("got %d drops with %d dice left, want 5 from five dice", len(drops), len(r.dice))
	}
	for _, drop := range drops {
		if drop.StackLeft != 1 || drop.Pattern.PatternID != set.Roles[3].MarkID {
			t.Fatalf("an identical drop was combined: %+v", drop)
		}
	}
}

func TestHeroicMarksFromTheInstanceCorpse(t *testing.T) {
	for _, set := range database.HeroicMarkSets() {
		rig, orders := mythicPortalRig, [][]string{{entity.MythicBossName}}
		if set.Boss == entity.EncounterMythicSkyTwins {
			rig, orders = skyTwinsPortalRig, [][]string{
				{entity.SkyTwinsTalonName, entity.SkyTwinsBulwarkName},
				{entity.SkyTwinsBulwarkName, entity.SkyTwinsTalonName},
			}
		}
		for _, names := range orders {
			t.Run(strings.Join(names, " then "), func(t *testing.T) { heroicMarksFromTheInstanceCorpse(t, &set, rig, names) })
		}
	}
}

func TestHeroicMarksMasterLooterSharesOneLockoutAcrossMarkTypes(t *testing.T) {
	r := newRaidLootRig(t, 2)
	seedHeroicMarkPrerequisites(t, r.f.db)
	if err := r.f.db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	h, npc := r.f.h, r.f.npc
	h.lootNow = h.raid.now
	seats := []entity.RaidSeat{{ServerID: r.p[0].CharServerID, Name: r.p[0].Name}, {ServerID: r.p[1].CharServerID, Name: r.p[1].Name}}
	h.startRaidLootLocked(h.loots(), npc, entity.KillCredit{NPCID: npc.ServerID, Died: npc.DeathTime,
		HeroicBoss: entity.EncounterMythicNagafen,
		Raid:       &entity.RaidKill{Group: 1, Rule: entity.LootMaster, Leader: seats[0], Seats: seats, Members: seats}})
	h.OpenCorpse(r.sess[0], npc)
	h.MasterAssign(r.sess[0], 0, 0, r.p[1].Name)
	h.MasterAssign(r.sess[0], 0, 0, r.p[1].Name) // a different mark now sits in slot zero
	if left := len(r.corpse().items); left != 7 {
		t.Fatalf("expected one assignment, %d marks left", left)
	}
	h.MasterAbandon(r.sess[0])
	h.closeLoot(r.sess[0])
	h.OpenCorpse(r.sess[1], npc)
	if err := h.HandleLootAll(r.sess[1], incoming(protocol.OpcodeLootTakeAll, nil)); err != nil {
		t.Fatal(err)
	}
	if left := len(r.corpse().items); left != 7 {
		t.Fatalf("changing to FFA let the locked player take another mark, %d left", left)
	}
}

func TestHeroicMarksBoardAndChargedPort(t *testing.T) {
	heroicMarksAtOneBoard(t)
	for i, set := range database.HeroicMarkSets() {
		t.Run(set.Name, func(t *testing.T) { heroicMarksBoardAndChargedPort(t, byte(i), &set) })
	}
}

// Each of Nagafen's rings' questions fits its box, the one-a-character rule and
// what the ring does both in it.
func TestHeroicMarksRelicQuestionFits(t *testing.T) {
	set := database.HeroicMarksFor(entity.EncounterMythicNagafen)
	for i := range set.Roles {
		role := &set.Roles[i]
		ask := heroicRelicAsk(role)
		if ask != "Spend 5 marks? One per boss per character. "+role.RelicDescription || clipRunes(ask, questAskChars) != ask {
			t.Errorf("%s: %q is %d characters, the box shows %d", role.RelicName, ask, len([]rune(ask)), questAskChars)
		}
	}
}

func expectedHeroicMarkDrops(set *database.HeroicMarkSet, bonusRole int) []int {
	marks := make([]int, 0, 2*len(set.Roles))
	for _, role := range set.Roles {
		marks = append(marks, role.MarkID)
	}
	if set.Boss == entity.EncounterMythicNagafen {
		return append(marks, marks...)
	}
	return append(marks, set.Roles[bonusRole].MarkID)
}

func heroicMarksRaidLoot(t *testing.T, set *database.HeroicMarkSet) {
	r := newRaidLootRig(t, 4)
	seedHeroicMarkPrerequisites(t, r.f.db)
	if err := r.f.db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	seats := make([]entity.RaidSeat, len(r.p))
	for i, class := range []int{0, 1, 7, 10} {
		r.p[i].Class = class
		seats[i] = entity.RaidSeat{ServerID: r.p[i].CharServerID, Class: class, Name: r.p[i].Name, Level: 60}
	}
	r.dice = []int{0} // Steel if the boss has a random bonus mark
	ls := r.f.h.loots()
	npc := r.f.npc
	r.f.h.startRaidLootLocked(ls, npc, entity.KillCredit{NPCID: npc.ServerID, Died: npc.DeathTime, HeroicBoss: set.Boss,
		Raid: &entity.RaidKill{Group: 1, Rule: entity.LootNeedGreed, Leader: seats[0], Seats: seats, Members: seats}})
	c := ls.corpses[npc.ServerID]
	wantRolls := expectedHeroicMarkDrops(set, 0)
	if len(ls.rolls) != len(wantRolls) || len(c.items) != 0 || len(c.shares) != 0 {
		t.Fatalf("marks should be %d individual rolls, got %d rolls %d items %d shares", len(wantRolls), len(ls.rolls), len(c.items), len(c.shares))
	}
	dropped := make([]int, 0, len(ls.rolls))
	for _, roll := range ls.rolls {
		pattern := roll.item.rec.Pattern
		dropped = append(dropped, pattern.PatternID)
		if pattern.MaxStack != 99 || pattern.Trade != 1 || roll.item.rec.StackLeft != 1 {
			t.Fatalf("bad mark record: %+v", roll.item.rec)
		}
		for _, seat := range roll.seats {
			if want := set.RoleFor(seat.Class).MarkID == pattern.PatternID; seat.mayNeed != want {
				t.Errorf("class %d Need on %s = %t, want %t", seat.Class, pattern.ItemName, seat.mayNeed, want)
			}
		}
	}
	slices.Sort(dropped)
	slices.Sort(wantRolls)
	if !slices.Equal(dropped, wantRolls) {
		t.Errorf("rolled marks %v, want %v", dropped, wantRolls)
	}
	// Check every possible result of the bonus die against each boss's drops.
	for die := range set.Roles {
		r.dice = []int{die}
		drops := r.f.h.rollHeroicMarks(set.Boss)
		want := expectedHeroicMarkDrops(set, die)
		if len(drops) != len(want) {
			t.Fatalf("die %d: got %d drops, want %d", die, len(drops), len(want))
		}
		for i, drop := range drops {
			if drop.StackLeft != 1 || drop.Pattern.PatternID != want[i] {
				t.Errorf("die %d, drop %d: got mark %d x%d, want one %d", die, i, drop.Pattern.PatternID, drop.StackLeft, want[i])
			}
		}
	}
}

func heroicMarksFromTheInstanceCorpse(t *testing.T, set *database.HeroicMarkSet,
	rig func(*testing.T) (*portalRig, *entity.NPC, *entity.NPC), names []string) {
	lockout := time.Duration(set.LootLockoutHours) * time.Hour
	for _, mode := range []struct {
		name string
		need bool
	}{{"free for all", false}, {"raid need before greed", true}} {
		t.Run(mode.name, func(t *testing.T) {
			r, board, _ := rig(t)
			db, err := database.NewSQLite(filepath.Join(t.TempDir(), "corpse.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			seedHeroicMarkPrerequisites(t, db)
			if err := r.gw.LoadHeroicMarks(db); err != nil {
				t.Fatal(err)
			}
			r.pa.Level, r.pc.Level, r.pa.Class, r.pc.Class = 60, 60, 0, 1
			for _, p := range []*entity.Player{r.pa, r.pc} {
				if _, err := db.Exec(`INSERT INTO characters
					(serverid,charName,accountid,modelid,tclass,race,humType,level,haircolor,hairlength,hairstyle,faceoption,sex)
					VALUES (?, ?, 1, 0, ?, 0, 0, 60, 0, 0, 0, 0, 0)`, p.CharServerID, p.Name, p.Class); err != nil {
					t.Fatal(err)
				}
			}
			r.anna.SetInventoryList(newInvList(nil))
			r.cora.SetInventoryList(newInvList(nil))
			inv := database.NewInventoryStore(db)
			h := NewNPCWindowHandler(r.sm, inv)
			h.SetGameWorld(r.gw)
			// The loot window itself drains the pending death. FFA below also
			// runs the worker's drain explicitly before the window is opened.
			h.raids.once.Do(func() {})
			now := time.Now().Truncate(time.Millisecond)
			h.raid.now = func() time.Time { return now }
			h.lootNow = h.raid.now
			votes := 0
			h.raid.intn = func(n int) int {
				switch n {
				case 4:
					return 0 // the Sky Twins' bonus mark is Steel
				}
				votes++
				if votes%2 == 1 {
					return n - 1 // Greed
				}
				return 1 // Need wins despite the smaller roll
			}
			r.ih.heroicMarkInventory = inv
			r.group(t, r.anna, r.pa, r.cora, r.pc)
			if mode.need {
				r.gw.RaidInvite(r.anna, r.pb.Name, 0)
				r.gw.RaidLootRuleTo(r.anna, entity.LootNeedGreed)
				r.gw.SetRaidWindows(r.anna, true)
			} else {
				r.gw.GroupLootRule(r.anna, "ffa") // a group's own default is need before greed
			}
			r.talk(r.anna, board)
			heroicRaids.mu.Lock()
			box := heroicRaids.asked[r.pa.CharServerID].box
			heroicRaids.mu.Unlock()
			r.ih.answerHeroicRaids(r.anna, r.pa, box, 0)
			r.travel()
			inst := r.pa.InstanceKey()
			if inst == 0 || r.pc.InstanceKey() != inst {
				t.Fatalf("the party did not enter the same instance (%d)", inst)
			}
			var boss *entity.NPC
			var rolls []int
			var warned bool
			var corpseItems int64
			// the bosses die in order, each one's corpse opened before the
			// next falls: the last alone has marks
			for i, name := range names {
				if i > 0 {
					if len(rolls) != 0 || corpseItems > 0 || warned {
						t.Fatalf("%s's corpse had %d rolls and %d items (lockout warning %v)", boss.Name, len(rolls), corpseItems, warned)
					}
					h.closeLoot(r.anna)
				}
				boss = nil
				for _, n := range r.gw.NPCs {
					if n.Instance == inst && n.Name == name {
						boss = n
					}
				}
				if boss == nil || boss.World != r.pa.World {
					t.Fatalf("no %s in world %d instance %d: %+v", name, r.pa.World, inst, boss)
				}
				r.gw.UpdatePosition(r.pa.ServerID, boss.X, boss.Y, boss.Z+2, 0)
				r.gw.UpdatePosition(r.pc.ServerID, boss.X, boss.Y, boss.Z+3, 0)
				objectID := uint32(0x18001ABC + i)
				vis := entity.GetOrCreateVisibility(r.anna)
				vis.ChannelEntity[0], vis.ChannelObjectID[0] = boss.ServerID, objectID
				r.drain()
				if !r.gw.KillNPCNowBy(r.anna, boss.ServerID) {
					t.Fatal("could not exercise the actual instance's credited death")
				}
				if !mode.need {
					h.takeRaidKills()
				}
				if err := h.HandleLootCorpse(r.anna, incoming(protocol.OpcodeLootCorpse, u32b(objectID))); err != nil {
					t.Fatal(err)
				}
				rolls, warned, corpseItems = nil, false, -1
				for _, m := range r.anna.Queue().GetPending() {
					data := m.Data()
					switch opOf(data) {
					case protocol.OpcodeColoredChat:
						line, _ := readWideLine(data[2:])
						warned = warned || strings.Contains(line, fmt.Sprintf("%d-hour %s loot lockout", set.LootLockoutHours, set.Name))
					case protocol.OpcodeLoot:
						corpseItems = lootCount(t, data)
					case protocol.OpcodeRaidRoll:
						rolls = append(rolls, int(binary.LittleEndian.Uint32(data[2:])))
					}
				}
			}
			if !warned {
				t.Fatal("no loot lockout warning before choosing loot")
			}
			var marks []int
			for _, id := range rolls {
				marks = append(marks, h.loots().rolls[id].item.rec.Pattern.PatternID)
			}
			for _, item := range h.loots().corpses[boss.ServerID].items {
				marks = append(marks, item.Pattern.PatternID)
			}
			wantMarks := expectedHeroicMarkDrops(set, 0)
			if !slices.Equal(marks, wantMarks) {
				t.Fatalf("%s dropped marks %v, want %v", set.Name, marks, wantMarks)
			}
			until := map[uint32]time.Time{r.pa.CharServerID: now.Add(lockout), r.pc.CharServerID: now.Add(lockout)}
			if mode.need {
				if len(rolls) != set.DropCount || corpseItems > 0 {
					t.Fatalf("expected %d separate rolls and no freely lootable marks, got %v and %d", set.DropCount, rolls, corpseItems)
				}
				// Both Need bids on the Steel marks (the first and the fifth)
				// are in before either roll settles. The second award falls
				// through to Greed even though Need would win it.
				for _, id := range []int{rolls[0], rolls[4]} {
					h.RaidRollChoice(r.anna, id, rollNeed)
				}
				for _, id := range []int{rolls[0], rolls[4]} {
					h.RaidRollChoice(r.cora, id, rollGreed)
				}
				// Both are locked out now, so every bid passes, even a Need on
				// the bidder's own role's mark (Cora's Brawn).
				for i, id := range rolls[1:] {
					if id == rolls[4] {
						continue
					}
					h.RaidRollChoice(r.anna, id, rollGreed)
					if i == 0 {
						h.RaidRollChoice(r.cora, id, rollNeed)
					} else {
						h.RaidRollChoice(r.cora, id, rollGreed)
					}
				}
				if votes != 4 {
					t.Fatalf("expected bids only while eligible, got %d", votes)
				}
			} else {
				if len(rolls) != 0 || corpseItems != int64(set.DropCount) {
					t.Fatalf("expected %d marks in the corpse window, got %v and %d", set.DropCount, rolls, corpseItems)
				}
				takeAll := incoming(protocol.OpcodeLootTakeAll, nil)
				takeOne := incoming(protocol.OpcodeClientLoot, append(u32b(0), u32b(1)...))
				try := func(sess *session.Session, p *entity.Player, how func(*session.Session, *protocol.Message) error,
					msg *protocol.Message, want int) {
					t.Helper()
					if err := how(sess, msg); err != nil {
						t.Fatal(err)
					}
					if pack, err := inv.GetPackItems(p.CharServerID); err != nil || len(pack) != want {
						t.Fatalf("%s holds %d marks, want %d (%v)", p.Name, len(pack), want, err)
					}
				}
				// the first try warns, a double press does not answer it, and
				// neither does one long after
				r.drain()
				try(r.anna, r.pa, h.HandleLootAll, takeAll, 0)
				asked := false
				for _, m := range r.anna.Queue().GetPending() {
					if data := m.Data(); opOf(data) == protocol.OpcodeColoredChat {
						line, _ := readWideLine(data[2:])
						asked = asked || strings.Contains(line, "Loot it again")
					}
				}
				if !asked {
					t.Fatal("the first try at a mark said nothing of its lockout")
				}
				try(r.anna, r.pa, h.HandleLootAll, takeAll, 0)
				now = now.Add(lootLockoutAskFor + time.Second)
				try(r.anna, r.pa, h.HandleLootAll, takeAll, 0)
				now = now.Add(lootLockoutAskLeast)
				try(r.anna, r.pa, h.HandleLootAll, takeAll, 1)
				until[r.pa.CharServerID] = now.Add(lockout)
				now = now.Add(2 * time.Second)
				try(r.anna, r.pa, h.HandleLootItem, takeOne, 1)
				h.closeLoot(r.anna)
				if !h.OpenCorpse(r.cora, boss) {
					t.Fatal("eligible member could not open the corpse")
				}
				// the warning is each character's own
				try(r.cora, r.pc, h.HandleLootItem, takeOne, 0)
				now = now.Add(lootLockoutAskLeast)
				try(r.cora, r.pc, h.HandleLootItem, takeOne, 1)
				until[r.pc.CharServerID] = now.Add(lockout)
				now = now.Add(2 * time.Second)
				try(r.cora, r.pc, h.HandleLootAll, takeAll, 1)
			}
			if corpse := h.loots().corpses[boss.ServerID]; len(corpse.items) != set.DropCount-2 {
				t.Fatalf("expected %d marks left for other eligible players, got %d", set.DropCount-2, len(corpse.items))
			}
			for _, p := range []*entity.Player{r.pa, r.pc} {
				want := set.Roles[0].MarkName
				if p == r.pc && !mode.need {
					want = set.Roles[1].MarkName // the corpse's next, its first Steel taken
				}
				pack, err := inv.GetPackItems(p.CharServerID)
				if err != nil || len(pack) != 1 || pack[0].Pattern.ItemName != want || pack[0].StackLeft != 1 {
					t.Fatalf("%s should have one %s, got %+v (%v)", p.Name, want, pack, err)
				}
				lock := lootLockoutFor(pack[0].Pattern.PatternID)
				expires, err := inv.LootLockoutUntil(p.CharServerID, lock.Key)
				if err != nil || !expires.Equal(until[p.CharServerID]) {
					t.Fatalf("%s lockout expires at %v (%v)", p.Name, expires, err)
				}
			}
		})
	}
}

// heroicMarksAtOneBoard has the players' board spend every boss's marks, as it
// will once each raid is there.
func heroicMarksAtOneBoard(t *testing.T) {
	sets := database.HeroicMarkSets()
	for i := range sets {
		was := sets[i].Board
		sets[i].Board = HeroicRaidsName
		t.Cleanup(func() { sets[i].Board = was })
	}
}

// heroicMarksBoardAndChargedPort buys the rewards of the boss at its place on
// the board's list.
func heroicMarksBoardAndChargedPort(t *testing.T, at byte, set *database.HeroicMarkSet) {
	r, board, _ := mythicPortalRig(t)
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "marks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	seedHeroicMarkPrerequisites(t, db)
	if err := r.gw.LoadHeroicMarks(db); err != nil {
		t.Fatal(err)
	}
	if _, err := r.gw.LoadSpellGates(db); err != nil {
		t.Fatal(err)
	}
	inv := database.NewInventoryStore(db)
	r.ih.heroicMarkInventory = inv
	r.pa.Class, r.pa.Level = 7, 60
	if _, err := db.Exec(`INSERT INTO characters
		(serverid,charName,accountid,modelid,tclass,race,humType,level,haircolor,hairlength,hairstyle,faceoption,sex)
		VALUES (?, 'Anna', 1, 0, 7, 0, 0, 60, 0, 0, 0, 0, 0)`, r.pa.CharServerID); err != nil {
		t.Fatal(err)
	}
	role := set.RoleFor(r.pa.Class)
	if _, err := inv.AddCharItem(r.pa.CharServerID, role.MarkID, 4, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	pack, err := inv.GetPackItems(r.pa.CharServerID)
	if err != nil {
		t.Fatal(err)
	}
	r.anna.SetInventoryList(newInvList(pack))
	box := func() uint32 {
		heroicRaids.mu.Lock()
		defer heroicRaids.mu.Unlock()
		return heroicRaids.asked[r.pa.CharServerID].box
	}
	r.talk(r.anna, board)
	if got := askOf(t, r.msgs(r.anna)); !strings.HasSuffix(got, "|Mythic Lord Nagafen|Spend marks") {
		t.Fatal(got)
	}
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), 1)
	if got := askOf(t, r.msgs(r.anna)); !strings.HasSuffix(got, "|Lord Nagafen|Sky Twins|Leave") {
		t.Fatal(got)
	}
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), at)
	if got := askOf(t, r.msgs(r.anna)); !strings.Contains(got, "4 of "+role.MarkName) ||
		!strings.Contains(got, fmt.Sprintf("|Unlock %s (3 marks)|%s (5 marks)|%s (1 mark)|", set.Mastery.Name, role.RelicName, set.Teleport.Name)) {
		t.Fatal(got)
	}
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), 0)
	if got := askOf(t, r.msgs(r.anna)); !strings.Contains(got, fmt.Sprintf("%s costs %d mastery points", set.Mastery.Name, set.Mastery.Cost)) {
		t.Fatal(got)
	}
	old := box()
	r.ih.answerHeroicRaids(r.anna, r.pa, old, 0)
	r.ih.answerHeroicRaids(r.anna, r.pa, old, 0)
	if got := sessionInvList(r.anna).held(role.MarkID); got != 1 {
		t.Fatalf("remaining after buying unlock once: %d", got)
	}
	cm := NewClassMasteryHandler(r.sm)
	cm.SetGameWorld(r.gw)
	cm.SetStore(database.NewSQLiteCharacterStore(db))
	if unlocks := cm.cmKnowsOf(r.pa).HeroicUnlocks; !unlocks[set.Boss] || len(unlocks) != 1 || cm.cmKnowsOf(r.pc).HeroicUnlocks[set.Boss] {
		t.Fatal("mastery unlock was not the boss's and the character's alone")
	}
	r.talk(r.anna, board)
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), 1)
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), at)
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), 2)
	confirm := box()
	r.gw.UpdatePosition(r.pa.ServerID, 5100, 50, 5100, 0)
	r.ih.answerHeroicRaids(r.anna, r.pa, confirm, 0)
	if got := sessionInvList(r.anna).held(role.MarkID); got != 1 {
		t.Fatal("a confirmation from afar consumed marks")
	}
	r.gw.UpdatePosition(r.pa.ServerID, 5000, 50, 5000, 0)
	r.talk(r.anna, board)
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), 1)
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), at)
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), 2)
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), 0)
	pack, err = inv.GetPackItems(r.pa.CharServerID)
	if err != nil || len(pack) != 1 || pack[0].Pattern.PatternID != set.Teleport.ID || pack[0].Charges != 50 {
		t.Fatalf("stone purchase got %+v, %v", pack, err)
	}
	h := &EquipHandler{inventoryStore: inv, gameWorld: r.gw, spells: database.NewSpellbookStore(db)}
	now := time.Now()
	if !h.useItemSpell(r.anna, r.pa, 0, &pack[0], 0) {
		t.Fatal("the stone did not start a cast")
	}
	r.gw.Tick(now.Add(time.Second))
	if r.pa.World != 0 {
		t.Fatal("landed before two seconds")
	}
	r.gw.Tick(now.Add(3 * time.Second))
	to := set.Teleport
	if r.pa.World != uint8(to.World) || r.pa.X != to.X || r.pa.Y != to.Y || r.pa.Z != to.Z {
		t.Fatalf("stone landed world %d at (%g,%g,%g)", r.pa.World, r.pa.X, r.pa.Y, r.pa.Z)
	}
	if r.pc.World != 0 {
		t.Fatal("the stone teleported another character")
	}
	stone, err := inv.GetCharItem(r.pa.CharServerID, pack[0].ItemID)
	if err != nil || stone.Charges != 49 {
		t.Fatalf("after cast: %d charges, %v", stone.Charges, err)
	}
}

// "Spend marks" asks whose: each boss opens its own shop, whose "Back" comes
// back to it. Any answer that is not a boss, or not of the open box, does
// nothing. With one boss its shop opens at once.
func TestHeroicMarksBossMenu(t *testing.T) {
	heroicMarksAtOneBoard(t)
	r, board, _ := mythicPortalRig(t)
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "menu.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	seedHeroicMarkPrerequisites(t, db)
	if err := r.gw.LoadHeroicMarks(db); err != nil {
		t.Fatal(err)
	}
	r.ih.heroicMarkInventory = database.NewInventoryStore(db)
	r.pa.Class, r.pa.Level = 10, 60
	r.anna.SetInventoryList(newInvList(nil))
	sets := database.HeroicMarkSets()
	box := func() uint32 {
		heroicRaids.mu.Lock()
		defer heroicRaids.mu.Unlock()
		return heroicRaids.asked[r.pa.CharServerID].box
	}
	// answer is what she is told at an answer to a box
	answer := func(box uint32, option byte) []string {
		r.drain()
		r.ih.answerHeroicRaids(r.anna, r.pa, box, option)
		return r.msgs(r.anna)
	}
	menu := func() uint32 {
		t.Helper()
		r.talk(r.anna, board)
		if got := askOf(t, answer(box(), 1)); !strings.HasSuffix(got, "|Lord Nagafen|Sky Twins|Leave") {
			t.Fatal(got)
		}
		return box()
	}
	shop := func(got []string, set int) {
		t.Helper()
		if ask, mark := askOf(t, got), sets[set].RoleFor(10).MarkName; !strings.Contains(ask, "0 of "+mark) {
			t.Fatalf("%s's shop: %q", sets[set].Name, ask)
		}
	}
	silent := func(what string, got []string) {
		t.Helper()
		if len(got) != 0 {
			t.Fatalf("%s: %q", what, got)
		}
	}
	for set := range sets {
		shop(answer(menu(), byte(set)), set)
		relic := sets[set].RoleFor(10)
		got := answer(box(), 1)
		if ask := askOf(t, got); !strings.HasSuffix(ask, "|Spend marks|Back") {
			t.Fatal(ask)
		}
		// a question the box cuts is said in full in the chat; one that fits is not
		if full := heroicRelicAsk(relic); hasMsg(got, "colour:"+full) != (clipRunes(full, questAskChars) != full) {
			t.Fatalf("%s's question %q (%d characters, the box shows %d): %q", relic.RelicName, full, len([]rune(full)), questAskChars, got)
		}
		shop(answer(box(), 1), set)
		silent("the shop's Leave", answer(box(), 3))
	}
	for _, option := range []byte{2, 3, 200, 255} {
		silent(fmt.Sprintf("the menu's answer %d", option), answer(menu(), option))
	}
	used := menu()
	shop(answer(used, 1), 1)
	silent("a box answered twice", answer(used, 0))
	stale := menu()
	current := menu()
	silent("a box since replaced", answer(stale, 0))
	shop(answer(current, 0), 0)

	open := menu()
	r.gw.UpdatePosition(r.pa.ServerID, 5100, 50, 5100, 0)
	if got := answer(open, 1); len(got) != 1 || got[0] != "colour:"+heroicRaidsTooFar {
		t.Fatalf("the menu answered from afar: %q", got)
	}
	r.gw.UpdatePosition(r.pa.ServerID, 5000, 50, 5000, 0)
	for _, reach := range []func() uint32{
		func() uint32 { return menu() },
		func() uint32 { r.talk(r.anna, board); return box() },
	} {
		open, option := reach(), byte(1)
		r.pa.Relive = &entity.ReliveState{}
		silent("in a Relive", answer(open, option))
		r.pa.Relive = nil
	}

	r.drain()
	r.ih.heroicMarkBosses(r.anna, r.pa, board.ServerID, sets[:1])
	shop(r.msgs(r.anna), 0)
}

// Something else under one boss's id leaves every boss's marks off.
func TestHeroicMarksStayOffAtAConflict(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "conflict.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	seedHeroicMarkPrerequisites(t, db)
	if _, err := db.Exec(`INSERT INTO cmcatalog (id,name,mastery) VALUES (29141,'Brawn 9','Brawn')`); err != nil {
		t.Fatal(err)
	}
	gw := entity.NewWorld()
	if err := gw.LoadHeroicMarks(db); err == nil || gw.HeroicMarksEnabled() {
		t.Fatalf("the marks are on (%v) over another mastery: %v", gw.HeroicMarksEnabled(), err)
	}
}

// A lockout of one boss's loot leaves the other's free, and each boss's second
// mark is refused.
func TestHeroicMarkLockoutsAreEachBossesOwn(t *testing.T) {
	r := newRaidLootRig(t, 2)
	seedHeroicMarkPrerequisites(t, r.f.db)
	if err := r.f.db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	h, npc := r.f.h, r.f.npc
	h.lootNow = h.raid.now
	seats := []entity.RaidSeat{{ServerID: r.p[0].CharServerID, Name: r.p[0].Name}, {ServerID: r.p[1].CharServerID, Name: r.p[1].Name}}
	locked := func(i int, set database.HeroicMarkSet) bool {
		t.Helper()
		until, err := h.inv.LootLockoutUntil(r.p[i].CharServerID, lootLockoutFor(set.Roles[0].MarkID).Key)
		if err != nil {
			t.Fatal(err)
		}
		return until.Equal(r.now.Add(time.Duration(set.LootLockoutHours) * time.Hour).Truncate(time.Millisecond))
	}
	assign := func(to, left int) {
		t.Helper()
		h.MasterAssign(r.sess[0], 0, 0, r.p[to].Name)
		if got := len(r.corpse().items); got != left {
			t.Fatalf("a mark to %s leaves %d, want %d", r.p[to].Name, got, left)
		}
	}
	sets := database.HeroicMarkSets()
	for i, set := range sets {
		npc.DeathTime = npc.DeathTime.Add(time.Second)
		// one die for each random mark past the guaranteed ones: none for
		// Nagafen's eight, one for the twins' fifth
		r.dice = make([]int, set.DropCount-set.DropsPerRole*len(set.Roles))
		h.startRaidLootLocked(h.loots(), npc, entity.KillCredit{NPCID: npc.ServerID, Died: npc.DeathTime, HeroicBoss: set.Boss,
			Raid: &entity.RaidKill{Group: 1, Rule: entity.LootMaster, Leader: seats[0], Seats: seats, Members: seats}})
		h.OpenCorpse(r.sess[0], npc)
		if locked(1, set) {
			t.Fatalf("%s's loot is locked by another boss's", set.Name)
		}
		assign(1, set.DropCount-1)
		assign(1, set.DropCount-1) // this boss's second
		if i == 1 {
			assign(0, set.DropCount-2) // free to one locked by neither
		}
		if !locked(1, sets[0]) || locked(1, sets[1]) != (i == 1) || locked(0, sets[0]) || locked(0, sets[1]) != (i == 1) {
			t.Fatalf("after %s the lockouts are %v %v and %v %v", set.Name, locked(0, sets[0]), locked(0, sets[1]), locked(1, sets[0]), locked(1, sets[1]))
		}
		h.closeLoot(r.sess[0])
	}
}

// A relic is no ring but a Use (database.installHeroicRelic): worn nowhere,
// never spent, its Use puts on its user an hour of its effect, a buff kept over
// a logout. The twins' buff works over Nagafen's, whichever came first; another
// role's relic is refused; a server without heroic marks neither gives nor
// brings back the buff.
func TestHeroicRelicsAreUsesThatBuffForAnHour(t *testing.T) {
	sets := database.HeroicMarkSets()
	for _, class := range []int{0, 1, 7, 10} {
		f := newScribeFixture(t)
		seedHeroicMarkPrerequisites(t, f.db)
		world := func(marks bool) *entity.World {
			w := entity.NewWorld()
			w.SessionManager = session.NewManager()
			if marks {
				if err := w.LoadHeroicMarks(f.db); err != nil {
					t.Fatal(err)
				}
			}
			w.Players[f.player.ServerID] = f.player
			f.sess.SetECSEntity(f.player)
			f.h.gameWorld = w
			return w
		}
		w := world(true)
		f.player.Class, f.player.Level, f.player.HP, f.player.MaxHP = class, 60, 1000, 1000
		other := sets[0].Roles[(slices.IndexFunc(sets[0].Roles, func(r database.HeroicRole) bool { return r.Matches(class) })+1)%4]
		for _, id := range []int{sets[0].RoleFor(class).RelicID, sets[1].RoleFor(class).RelicID, other.RelicID} {
			f.own(id, 1)
		}
		f.loadList()
		key := map[int]uint32{}
		for i, r := range f.rowsOf() {
			key[r.Pattern.PatternID] = uint32(i)
			if r.Pattern.EquipSlot != -1 || r.Pattern.ProcAnim != database.ItemTypeGem || r.Pattern.Lore != 1 {
				t.Fatalf("%s is worn in %d, type %d, lore %d: want a Use", r.Pattern.ItemName, r.Pattern.EquipSlot, r.Pattern.ProcAnim, r.Pattern.Lore)
			}
		}
		now := time.Now()
		use := func(set int, role *database.HeroicRole) [][]byte {
			t.Helper()
			f.player.Casting = nil
			sent := f.use(key[role.RelicID])
			now = now.Add(time.Second)
			w.Tick(now)
			rows := f.rowsOf()
			if len(rows) != 3 || slices.ContainsFunc(rows, func(r database.CharInventoryEntry) bool { return r.EquipLoc >= 0 }) {
				t.Fatalf("class %d, %s: the items are %+v; want all 3 kept, none worn", class, role.RelicName, rows)
			}
			return sent
		}
		works := func(what, element string) {
			t.Helper()
			var spells []int
			for _, e := range f.player.Effects {
				if _, _, ok := database.HeroicRelicOfBuff(e.SpellID); ok {
					spells = append(spells, e.SpellID)
					if left := e.Until.Sub(now); left < 59*time.Minute || left > time.Hour {
						t.Errorf("class %d, %s: %q has %v left, want an hour", class, what, e.Name, left)
					}
				}
			}
			if role, got := database.HeroicRelicFor(class, spells); got != element || (element != "") != role.Matches(class) {
				t.Fatalf("class %d, %s: %q's %s relic works (buffs %v), want %q's", class, what, got, role.Name, spells, element)
			}
		}
		works("none used", "")
		use(1, &other)
		works("another role's", "")
		use(0, sets[0].RoleFor(class))
		works("Nagafen's", "fire")
		use(1, sets[1].RoleFor(class))
		works("the twins' beside it", "lightning")
		use(0, sets[0].RoleFor(class))
		works("Nagafen's again", "lightning")

		// a logout keeps them; a server without marks drops them at the login, one with them brings them back
		rows, _ := w.SavedEffects(f.player.ServerID, now)
		f.player.Effects, f.player.Buffs = nil, nil
		world(false).RestoreEffects(f.sess, rows, now)
		works("logged in where marks are off", "")
		w = world(true)
		w.RestoreEffects(f.sess, rows, now)
		works("logged in again", "lightning")

		f.player.Effects, f.player.Buffs = nil, nil
		w = world(false)
		if sent := use(0, sets[0].RoleFor(class)); !bytes.Contains(bytes.Join(sent, nil), wideLine(fmt.Sprintf("The %s does nothing here.", sets[0].RoleFor(class).RelicName))) {
			t.Errorf("class %d, marks off: %q", class, sent)
		}
		works("used where marks are off", "")
	}
}

// wideLine is a line as the client's wide text has it.
func wideLine(line string) []byte {
	var out []byte
	for _, c := range line {
		out = append(out, byte(c), 0)
	}
	return out
}
