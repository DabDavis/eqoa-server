package handlers

import (
	"log"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// spawnloot.go — a spawn's loot rolled at the spawn, for its look
// (entity/spawnlook.go): the roll a corpse makes at its first opening
// (rollSpawn), by the same dice of the spawn, at the creature's own level, so a
// creature holds and shows what its corpse would have held. And table npcheld's
// rows, the names' own drops of what they held, made ordinary loot rows
// (MoveHeldDropsToLoot).

// RollSpawnLoot is npc's spawn's loot (entity.SpawnLootRoll): rollSpawn at its
// own level, quietly (a start rolls thousands).
func (h *NPCWindowHandler) RollSpawnLoot(npc *entity.NPC) entity.SpawnLoot {
	if h.inv == nil || npc == nil {
		return entity.SpawnLoot{}
	}
	items, tunar := h.rollSpawn(npc, npc.LootLevel(), false)
	return entity.SpawnLoot{Items: items, Tunar: tunar}
}

// StartSpawnLoot starts w's roller of its spawns' loot (entity's RunSpawnLoot)
// with the NPC windows' roll (RollSpawnLoot), once the world is whole and a keep
// restart's file read; the returned func stops it. Without the windows (no
// database) nothing is rolled and every creature keeps its kit's look.
func StartSpawnLoot(w *entity.World) (stop func()) {
	h := keepWindows.Load()
	if w == nil || h == nil || h.inv == nil {
		return func() {}
	}
	done := make(chan struct{})
	go w.RunSpawnLoot(h.RollSpawnLoot, done)
	return func() { close(done) }
}

// MoveHeldDropsToLoot makes each row of table npcheld ordinary loot rows
// (database.MoveNPCHeldToLoot): the record its name dropped of a hand while it
// held something there now drops from a table of its own, bound to the name at
// the chance a spawn of it carries that hand (w's HeldCarries: 100 for one whose
// look is fixed, a named, a guard; a monster's roll's chance else), so it drops
// as often as it did, its look no part of it. Where the name's rows differ (some
// hold nothing in that hand, or carry it at another chance, or stand in a
// dungeon, whose creatures roll their rows' tables alone), each row holding it
// is bound by its own key ("#<id>") instead. A row whose creatures hold nothing in
// that hand never dropped, and binds nothing. Run it after ArmNPCs (the rules and
// the names' rows counted), with held gear on: off, no corpse dropped what it
// held, and the rows wait.
func MoveHeldDropsToLoot(inv *database.InventoryStore, w *entity.World) (database.HeldMoved, error) {
	if inv == nil || w == nil {
		return database.HeldMoved{}, nil
	}
	rows, err := inv.NPCHeldRows()
	if err != nil || len(rows) == 0 {
		return database.HeldMoved{}, err
	}
	if !w.HeldGear().On {
		log.Printf("Loot: %d npcheld rows wait: held gear is off (world.held_gear), so none dropped", len(rows))
		return database.HeldMoved{}, nil
	}
	names := map[string]bool{}
	for _, r := range rows {
		names[database.NPCClassKey(r.Name)] = true
	}
	carries := w.HeldCarries(names)
	binds := make([][]database.HeldLootBind, len(rows))
	for i, r := range rows {
		key := database.NPCClassKey(r.Name)
		if r.Hand >= database.NPCHeldPrimary && r.Hand <= database.NPCHeldShield {
			binds[i] = heldBinds(key, carries[key][r.Hand])
		}
		if len(binds[i]) == 0 {
			log.Printf("Loot: npcheld %q hand %d (record %d): no row of the name holds anything in that hand, so it never dropped; no loot row",
				r.Name, r.Hand, r.Pattern)
		}
	}
	return inv.MoveNPCHeldToLoot(rows, binds, time.Now())
}

// heldBinds is where an npcheld row of the name whose key is key binds, given
// its rows' carries (MoveHeldDropsToLoot's doc): the name at the one chance
// every row carries it at, else each row holding it at its own.
func heldBinds(key string, carries []entity.HeldCarry) []database.HeldLootBind {
	var out []database.HeldLootBind
	same := len(carries) > 0
	for _, c := range carries {
		if !c.Holds || c.Dungeon || c.Chance != carries[0].Chance {
			same = false
		}
	}
	if same {
		if carries[0].Chance <= 0 {
			return nil
		}
		return []database.HeldLootBind{{Key: key, Chance: carries[0].Chance}}
	}
	for _, c := range carries {
		if c.Holds && c.Chance > 0 {
			out = append(out, database.HeldLootBind{Key: entity.RowKey(c.Row), Chance: c.Chance})
		}
	}
	return out
}
