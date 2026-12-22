package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/gmweb"
)

// runPanel serves the GM panel's front alone until told to stop (-role panel;
// gmweb/front.go): the page and tools GMs reach, on gm.port, with no game
// world. Its database is the game server's and the login service's; a call for
// this shard goes on to the game server's own panel (gm.front).
func runPanel(cfg *config.Config, configPath string) {
	if cfg.GM.Port == 0 || cfg.GM.Front == nil {
		log.Fatal("-role panel: set gm.port (the front's) and gm.front (this server's own panel)")
	}
	db, err := database.NewSQLite(cfg.Server.DBPath)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	defer db.Close()
	accountStore := database.NewSQLiteAccountStore(db)
	if len(cfg.Auth.StaffAccounts) > 0 {
		accountStore.SetStaffAccounts(cfg.Auth.StaffAccounts)
	}
	// the custom races and classes, for the operations' descriptions
	if err := entity.LoadRaceDefs(db); err != nil {
		log.Printf("Panel: %v", err)
	}
	if err := entity.LoadClassDefs(db); err != nil {
		log.Printf("Panel: %v", err)
	}
	gm, err := gmweb.New(gmweb.Deps{
		Config: cfg, ConfigPath: configPath, DB: db, Front: true,
		Characters: database.NewSQLiteCharacterStore(db), Accounts: accountStore, NPCs: database.NewNPCStore(db),
		Limiter: auth.NewLimiter(),
	})
	if err != nil {
		log.Fatalf("GM panel: %v", err)
	}
	if err := gm.Start(); err != nil {
		log.Fatalf("GM panel: %v", err)
	}
	defer gm.Stop()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Println("GM panel front stopping")
}
