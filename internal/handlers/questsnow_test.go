package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
)

func snowVillageRig(t *testing.T) *skyRig {
	t.Helper()
	r := newSkyRig(t)
	q := Quests()
	q.ConfigureSnowChain("live")
	key := r.keys["Rain Key 2"]
	if _, err := r.db.Exec("UPDATE itempattern SET itemname='Snow Key 2' WHERE patternid=?", key); err != nil {
		t.Fatal(err)
	}
	r.keys["Snow Key 2"] = key
	if _, err := r.db.Exec(`INSERT INTO quests (questid,name,enabled,giver,minlevel) VALUES
		(101307,'The Chain of Snow',1,'Mark of the Majestic',50);
		INSERT INTO queststeps (questid,step,kind,target,count,journal,says) VALUES
		(101307,4,'talk','Ryini',1,'Speak with Ryini.',''),
		(101307,5,'talk','Tamis',1,'Talk to Tamis.','Now kill the whirlwind.'),
		(101307,6,'kill','Whirlwind',1,'Kill the Whirlwind.',''),
		(101307,7,'talk','Guenzi',1,'Talk to Guenzi.','A stew for the drake mother.'),
		(101307,8,'talk','essence of snow',1,'Go to the next isle.',''),
		(101307,9,'loot','glacial behemoths',1,'Hunt the behemoths for a heart.',''),
		(101307,10,'kill','glacial champion',1,'Defeat the glacial champion.','');
		UPDATE queststeps SET items='701470' WHERE questid=101307 AND step=9`); err != nil {
		t.Fatal(err)
	}
	r.essence("tamis", "Tamis", 5550.4, 237.5, 6687.5)
	r.essence("guenzi", "Guenzi", 5701, 237.4, 6823.1)
	r.essence("snow2", "essence of snow", 5766.8, 237.4, 6702.1)
	return r
}

func snowKill(r *skyRig) entity.KillCredit {
	return entity.KillCredit{NPCName: "Whirlwind", NPCSpawn: 119637, NPCID: 119637, World: 4,
		Players: []entity.KillPlayer{{Session: r.anna, ServerID: r.pa.CharServerID, Name: r.pa.Name}}}
}

func snowState(r *skyRig, p *entity.Player, step, count int) {
	r.t.Helper()
	var s, n, done int
	if err := r.db.QueryRow("SELECT step,count,done FROM charquests WHERE serverid=? AND questid=101307", p.CharServerID).Scan(&s, &n, &done); err != nil {
		r.t.Fatal(err)
	}
	if s != step || n != count || done != 0 {
		r.t.Fatalf("%s step %d count %d done %d, want %d/%d unfinished", p.Name, s, n, done, step, count)
	}
}

func TestSnowWhirlwindSavedUntilTamis(t *testing.T) {
	r := snowVillageRig(t)
	r.group()
	r.on(r.pa, snowChainID, 5)
	r.on(r.pc, snowChainID, 5)
	r.by("tamis")
	q := Quests()
	k := snowKill(r)
	q.killed(k)
	q.killed(k)
	snowState(r, r.pa, 5, 1)
	snowState(r, r.pc, 5, 0) // grouped but absent from the kill's credit list
	if got := strings.Join(r.msgs(r.anna), " "); strings.Count(got, "Whirlwind defeated") != 1 || strings.Contains(got, "counts later") {
		t.Fatalf("kill message: %s", got)
	}
	q.ReloadCharacter(r.pa.CharServerID)
	r.by("guenzi")
	r.talk(r.anna, r.npcs["guenzi"])
	snowState(r, r.pa, 5, 1)
	r.by("tamis")
	r.talk(r.anna, r.npcs["tamis"])
	snowState(r, r.pa, 7, 0)
	if got := strings.Join(r.msgs(r.anna), " "); !strings.Contains(got, "Speak with Guenzi") || strings.Contains(got, "Now kill") {
		t.Fatalf("Tamis dialogue: %s", got)
	}
	r.talk(r.cora, r.npcs["tamis"])
	snowState(r, r.pc, 6, 0)
	if got := strings.Join(r.msgs(r.cora), " "); !strings.Contains(got, "Now kill") {
		t.Fatalf("normal Tamis dialogue: %s", got)
	}
	k.Players = append(k.Players, entity.KillPlayer{ServerID: r.pc.CharServerID, Session: r.cora, Name: r.pc.Name})
	q.killed(k)
	snowState(r, r.pc, 7, 0)
	snowState(r, r.pa, 7, 0)
	r.by("guenzi")
	r.talk(r.anna, r.npcs["guenzi"])
	snowState(r, r.pa, 8, 0)
	r.own(r.pa, "Snow Key 2", 1)
	r.by("snow2")
	r.talk(r.anna, r.npcs["snow2"])
	if got := r.msgs(r.anna); hasMsg(got, "teleport") || !strings.Contains(strings.Join(got, " "), "group") {
		t.Fatalf("Guenzi still needed by companion: %q", got)
	}
	if got := r.msgs(r.cora); hasMsg(got, "teleport") || !strings.Contains(strings.Join(got, " "), "Guenzi") {
		t.Fatalf("companion warning: %q", got)
	}
	snowState(r, r.pa, 8, 0)
	snowState(r, r.pc, 7, 0)
	r.by("guenzi")
	r.talk(r.cora, r.npcs["guenzi"])
	r.by("snow2")
	r.talk(r.anna, r.npcs["snow2"])
	for _, s := range r.sessions()[:2] {
		if got := r.msgs(s); !hasMsg(got, "teleport") {
			t.Fatalf("both ready: %q", got)
		}
	}
	snowState(r, r.pa, 9, 0)
	snowState(r, r.pc, 9, 0)
}

func TestSnowWhirlwindOptionalCrossing(t *testing.T) {
	r := snowVillageRig(t)
	r.on(r.pa, snowChainID, 5)
	r.by("snow2")
	q := Quests()
	q.killed(snowKill(r))
	r.talk(r.anna, r.npcs["snow2"])
	if got := r.msgs(r.anna); hasMsg(got, "teleport") || !strings.Contains(strings.Join(got, " "), "Snow Key 2") {
		t.Fatalf("no key: %q", got)
	}
	r.own(r.pa, "Snow Key 2", 1)
	r.drain()
	warn := func() {
		t.Helper()
		r.talk(r.anna, r.npcs["snow2"])
		got := r.msgs(r.anna)
		msg := strings.Join(got, " ")
		if hasMsg(got, "teleport") || !strings.Contains(msg, "Tamis") || !strings.Contains(msg, "Guenzi") || !strings.Contains(msg, "again") {
			t.Fatalf("first interaction: %q", got)
		}
		snowState(r, r.pa, 5, 1)
	}
	warn()
	q.mu.Lock()
	q.chars[r.pa.CharServerID].snowWarning.until = time.Now().Add(-time.Second)
	q.mu.Unlock()
	warn()
	r.talk(r.anna, r.npcs["snow2"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") || r.pa.X != 5832.8 || r.held(r.pa, "Snow Key 2") != 1 {
		t.Fatalf("optional crossing: %q", got)
	}
	snowState(r, r.pa, 5, 1)
}

func TestSnowWhirlwindCreditBoundaries(t *testing.T) {
	r := snowVillageRig(t)
	r.on(r.pa, snowChainID, 5)
	r.by("tamis")
	q := Quests()
	k := snowKill(r)
	for _, shard := range []string{"heirloom", "", "other"} {
		q.ConfigureSnowChain(shard)
		q.killed(k)
		snowState(r, r.pa, 5, 0)
	}
	q.ConfigureSnowChain("live")
	other := k
	other.World = 0
	q.killed(other)
	other = k
	other.NPCSpawn = 0
	q.killed(other)
	other = k
	other.NPCName = "glacial champion"
	q.killed(other)
	snowState(r, r.pa, 5, 0)
	q.killed(k)
	snowState(r, r.pa, 5, 1)
	if _, err := q.SetCharacterQuest(r.pa.CharServerID, snowChainID, "reset", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := q.SetCharacterQuest(r.pa.CharServerID, snowChainID, "give", 4); err != nil {
		t.Fatal(err)
	}
	q.killed(k)
	snowState(r, r.pa, 4, 0)
	if _, err := q.SetCharacterQuest(r.pa.CharServerID, snowChainID, "step", 5); err != nil {
		t.Fatal(err)
	}
	r.talk(r.anna, r.npcs["tamis"])
	snowState(r, r.pa, 6, 0)
	r.own(r.pa, "Snow Key 2", 1)
	r.by("snow2")
	r.talk(r.anna, r.npcs["snow2"])
	if got := r.msgs(r.anna); hasMsg(got, "teleport") || !strings.Contains(strings.Join(got, " "), "Defeat Whirlwind") {
		t.Fatalf("step six warning: %q", got)
	}
	snowState(r, r.pa, 6, 0)
	q.ReloadCharacter(r.pa.CharServerID)
	q.ConfigureSnowChain("heirloom")
	r.talk(r.anna, r.npcs["snow2"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") {
		t.Fatalf("Heirloom passage: %q", got)
	}
	snowState(r, r.pa, 6, 0)
}

func TestSnowWhirlwindGroupTravel(t *testing.T) {
	r := snowVillageRig(t)
	r.group()
	r.on(r.pa, snowChainID, 5)
	r.on(r.pc, snowChainID, 5)
	k := snowKill(r)
	k.Players = append(k.Players, entity.KillPlayer{ServerID: r.pc.CharServerID, Session: r.cora, Name: r.pc.Name})
	Quests().killed(k)
	r.own(r.pa, "Snow Key 2", 1)
	r.by("snow2")
	r.talk(r.anna, r.npcs["snow2"])
	for _, s := range r.sessions()[:2] {
		if got := r.msgs(s); hasMsg(got, "teleport") || !strings.Contains(strings.Join(got, " "), "Whirlwind is defeated") {
			t.Fatalf("missing group warning: %q", got)
		}
	}
	r.talk(r.anna, r.npcs["snow2"])
	for _, s := range r.sessions()[:2] {
		if got := r.msgs(s); !hasMsg(got, "teleport") {
			t.Fatalf("confirmed trip: %q", got)
		}
	}
	snowState(r, r.pa, 5, 1)
	snowState(r, r.pc, 5, 1)
}

func TestSnowWhirlwindDistantCompanion(t *testing.T) {
	r := snowVillageRig(t)
	r.group()
	r.on(r.pc, snowChainID, 7)
	r.own(r.pa, "Snow Key 2", 1)
	r.by("snow2")
	r.gw.UpdatePosition(r.pc.ServerID, 5701, 237.4, 6823.1, 0)
	r.talk(r.anna, r.npcs["snow2"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") {
		t.Fatalf("key holder without a quest: %q", got)
	}
	if got := r.msgs(r.cora); hasMsg(got, "teleport") || strings.Contains(strings.Join(got, " "), "Before leaving") {
		t.Fatalf("distant companion: %q", got)
	}
	snowState(r, r.pc, 7, 0)
}
