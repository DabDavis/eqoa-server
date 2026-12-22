package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
)

// seen is whether any client could be shown the NPC of id now or once the hold of
// a remake is over.
func (w *World) seen(id EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc := w.NPCs[id]
	return npc != nil && !npc.hiddenAt(time.Now().Add(time.Minute))
}

// standing is how many of the row's NPCs, itself, its copies and the spawns
// standing as it, a client could be shown.
func (w *World) standing(row EntityID) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	n := 0
	for _, npc := range w.NPCs {
		if (npc.row() == row || npc.kindRow == row) && !npc.Dead && !npc.hiddenAt(time.Now().Add(time.Minute)) {
			n++
		}
	}
	return n
}

// A locked NPC loaded, killed and come back, reloaded by a GM, its row written
// again, or respawned by hand stands in no view; the control beside it does.
func TestALockedNPCIsHeldThroughLoadsAndReloads(t *testing.T) {
	db := rareDB(t, 10)
	rareRand = func(*World) float64 { return 99 } // no rare
	t.Cleanup(func() { rareRand = func(w *World) float64 { return w.campRand().Float64() * 100 } })
	lock(t, content.Lock{Kind: content.NPC, Ref: int64(rarePlain)})
	w := rareProcess(t, db)
	w.SetCorpseTimes(time.Millisecond, time.Millisecond)
	check := func(when string) {
		t.Helper()
		if w.seen(rarePlain) || !w.seen(rarePH1) {
			t.Fatalf("%s: the locked one in view %v, the control %v", when, w.seen(rarePlain), w.seen(rarePH1))
		}
	}
	check("loaded")
	killAndBack(t, w, rarePH1)
	killAndBack(t, w, rarePlain)
	check("killed and back")
	w.RespawnNPCNow(rarePlain)
	check("respawned by hand")
	if _, err := db.Exec(`UPDATE npcs SET x_coord = x_coord + 5 WHERE id IN (?, ?)`, int(rarePlain), int(rarePH1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.ReloadNPCs(database.NewNPCStore(db)); err != nil {
		t.Fatal(err)
	}
	if got := w.NPCs[rarePlain].SpawnX; got != 2655 {
		t.Fatalf("not made again: %v", got)
	}
	check("reloaded")

	// opened, it is back
	content.Use(nil)
	w.ApplyContent()
	if !w.seen(rarePlain) {
		t.Fatal("opened, not in view")
	}
}

// A placeholder whose rare is locked never comes back as it, however sure the
// roll, and one standing as it when the pack is locked is its own kind again;
// opened, the rare comes. Nothing else stands as the rare meanwhile.
func TestALockedRareNeverPops(t *testing.T) {
	db := rareDB(t, 100)
	w := rareProcess(t, db)
	w.SetCorpseTimes(time.Millisecond, time.Millisecond)
	killAndBack(t, w, rarePH1)
	if w.standing(rareOrig) != 1 {
		t.Fatalf("the control: %d rares, want 1", w.standing(rareOrig))
	}
	keep := keepFile(t, w.KeepNPCs())
	lock(t, content.Lock{Kind: content.NPC, Ref: int64(rareOrig)})
	w.ApplyContent()
	if w.standing(rareOrig) != 0 || w.NPCs[rarePH1].Name != "welahi-nai myrmidon" || !w.seen(rarePH1) {
		t.Fatalf("locked: %d rares, the placeholder is %q (in view %v)", w.standing(rareOrig), w.NPCs[rarePH1].Name, w.seen(rarePH1))
	}
	for range 5 {
		killAndBack(t, w, rarePH1)
		killAndBack(t, w, rarePH2)
		if w.standing(rareOrig) != 0 || !w.seen(rarePH1) || !w.seen(rarePH2) {
			t.Fatalf("a return: %d rares, the placeholders in view %v %v", w.standing(rareOrig), w.seen(rarePH1), w.seen(rarePH2))
		}
	}
	// a restart whose file has it standing as the rare
	next := rareProcess(t, db)
	next.RestoreNPCs(keep)
	next.ApplyContent()
	if next.standing(rareOrig) != 0 || !next.seen(rarePH1) || next.NPCs[rarePH1].Name != "welahi-nai myrmidon" {
		t.Fatalf("after a restart: %d rares, the placeholder %q", next.standing(rareOrig), next.NPCs[rarePH1].Name)
	}
	content.Use(nil)
	w.ApplyContent()
	killAndBack(t, w, rarePH1)
	if w.standing(rareOrig) != 1 {
		t.Fatal("opened, the rare does not come")
	}
}

// A camp's spawn pops only the kinds that are open; with none open it stands as
// nothing.
func TestACampPopsNoLockedKind(t *testing.T) {
	db := campDB(t, []campRow{
		{campMixed, "wolf", 2300, 2000, 0, creatureModel, 10},
		{campPariah, "pariah", 2900, 2000, 0, pariahModel, 12},
	}, map[EntityID]string{campMixed: "wolf, pariah"})
	w := campProcess(t, db)
	w.SetCorpseTimes(time.Millisecond, time.Millisecond)
	names := func() map[string]int {
		out := map[string]int{}
		for range 20 {
			killAndBack(t, w, campMixed)
			out[w.NPCs[campMixed].Name]++
		}
		return out
	}
	if got := names(); got["pariah"] == 0 || got["wolf"] == 0 {
		t.Fatalf("the control: %v", got)
	}
	lock(t, content.Lock{Kind: content.NPC, Ref: int64(campPariah)})
	w.ApplyContent()
	if got := names(); got["wolf"] != 20 || !w.seen(campMixed) || w.standing(campPariah) != 0 {
		t.Fatalf("the pariah locked: %v, in view %v", got, w.seen(campMixed))
	}
	lock(t, content.Lock{Kind: content.NPC, Ref: int64(campPariah)}, content.Lock{Kind: content.NPC, Ref: int64(campMixed)})
	w.ApplyContent()
	names()
	if w.seen(campMixed) {
		t.Fatal("every kind locked, and it is in view")
	}
}

// Nothing makes a copy of a locked row that anyone sees: a quest's spawn, a
// trigger's or a GM's by name or by row, a summon's; nor does a restart's file
// bring one back. The control is another row's.
func TestALockedRowIsNotCopied(t *testing.T) {
	db := keepNPCDB(t)
	w := keepNPCProcess(t, db)
	id, _, ok := w.SpawnNPCCopy("Lord Keeper", 2210, 10, 2005, 1, 0)
	if !ok || !w.seen(id) {
		t.Fatal("the control: no copy")
	}
	w.mu.Lock()
	w.NPCs[id].GMSpawn = true
	w.mu.Unlock()
	kept := w.KeepGMSpawns(time.Now())
	if len(kept) != 1 {
		t.Fatalf("%d GM spawns kept", len(kept))
	}
	lock(t, content.Lock{Kind: content.NPC, Ref: int64(keepBoss)})
	w.ApplyContent()
	if w.seen(id) {
		t.Fatal("a copy made before the lock is still in view")
	}
	for _, name := range []string{"Lord Keeper", RowKey(keepBoss)} {
		if id, _, ok := w.SpawnNPCCopy(name, 2210, 10, 2005, 1, 0); ok && w.seen(id) {
			t.Errorf("a copy by %q is in view", name)
		}
		w.mu.Lock()
		if n := w.npcNearestNamedLocked(name, 0, 2210, 2005); n != nil {
			t.Errorf("a quest's spawn by %q would copy npc %d", name, n.ServerID)
		}
		w.mu.Unlock()
	}
	w.mu.Lock()
	c := w.spawnCopyAsLocked(w.NPCs[keepBoss], 2210, 10, 2005, 1, 0, 0)
	w.mu.Unlock()
	if w.seen(c.ServerID) {
		t.Error("a copy made of the row itself is in view")
	}
	next := keepNPCProcess(t, db)
	next.RestoreGMSpawns(kept)
	if next.standing(keepBoss) != 0 {
		t.Error("a restart brought the copy back")
	}
}
