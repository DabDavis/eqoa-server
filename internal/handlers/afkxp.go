package handlers

import (
	"log"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// afkxp.go — entity/attend.go's keeper: the accounts a GM exempted told to the
// World, and what unattended players earned written to table afkxp.

const afkXPEvery = 15 * time.Second

// AFKLootFeature is the exemption (table autoexempt) from entity/attend.go's
// rule. The server's own, not one of the client's limits: no bit of
// OpcodeAutomation, and there without world.automation_limits.
const AFKLootFeature = "afk_loot"

// AFKXP keeps the World's exemptions and the table.
type AFKXP struct {
	db   *database.SQLiteDB
	gw   *entity.World
	last time.Time
	kept []database.AFKXPRow // not written yet: the database refused them
}

func NewAFKXP(db *database.SQLiteDB, gw *entity.World) *AFKXP { return &AFKXP{db: db, gw: gw} }

// Run keeps them for as long as the server runs.
func (a *AFKXP) Run() {
	a.pass(time.Now())
	for now := range time.Tick(afkXPEvery) {
		a.pass(now)
	}
}

func (a *AFKXP) pass(now time.Time) {
	if rows, err := a.db.AutomationExempt(); err != nil {
		log.Printf("Unattended: the exemptions, left as they were: %v", err)
	} else {
		exempt := map[int]bool{}
		for _, r := range rows {
			if r.Feature == AFKLootFeature {
				exempt[r.AccountID] = true
			}
		}
		a.gw.SetAFKExempt(exempt)
	}
	from := a.last
	a.last = now
	out := a.kept
	a.kept = nil
	for _, s := range a.gw.TakeAFKStretches(from) {
		out = append(out, database.AFKXPRow{Character: int(s.Character), Account: s.Account, Name: s.Name, Class: s.Class, Level: s.Level,
			World: int(s.World), X: float64(s.X), Z: float64(s.Z), Since: s.Since, Last: s.Last, Kills: s.Kills, PetKills: s.PetKills,
			XP: s.XP, PetXP: s.PetXP, Group: s.Group, GroupAway: s.GroupAway, LootHeld: s.Refused})
	}
	if len(out) == 0 {
		return
	}
	if err := a.db.SaveAFKXP(out, now); err != nil {
		a.kept = out[max(0, len(out)-1000):]
		log.Printf("Unattended: %d rows not written, tried again: %v", len(out), err)
	}
}
