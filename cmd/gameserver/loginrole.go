package main

// The login service (-role login): the login connection (the server list), the
// Station login, the patch server, the world downloads and the account pages in
// a process of their own, so none of them depends on a game server being up (the
// owner, 2026-12-22: "the login server and update server and account severs
// should run separately from the game servers").
//
// It reads the game server's own config.yaml and database: -role game beside it
// serves only the game and the GM panel, on another server.game_port, which the
// server list (shards) names. The pages' live-world actions (teleport, sign out
// every session) are not served here.

import (
	"errors"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/eqoa/server/internal/accountmail"
	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/bootelf"
	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/debuglog"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/fallen"
	"github.com/eqoa/server/internal/gmweb"
	"github.com/eqoa/server/internal/handlers"
	"github.com/eqoa/server/internal/mapmarks"
	"github.com/eqoa/server/internal/network/tcp"
	"github.com/eqoa/server/internal/network/udp"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/spellfx"
	"github.com/eqoa/server/internal/transfers"
)

// role is which part of the server this process is: "" everything, "game",
// "login" or "panel".
var role = flag.String("role", "", `what to serve: "" everything, "login" (server list, Station login, patches, account pages), "game" (the game and its GM panel), "panel" (the GM panel GMs reach, with no game world; gm.front)`)

const (
	roleGame  = "game"
	roleLogin = "login"
	rolePanel = "panel"
)

func runLogin(cfg *config.Config, configPath string) {
	port := cfg.Server.LoginPort
	if port == 0 {
		port = 10070
	}
	db, err := database.NewSQLite(cfg.Server.DBPath)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	defer db.Close()
	db.SetMemorialMinLevel(cfg.World.Hardcore.MemorialMinLevel) // its account page deletes characters too

	// what creation takes, exactly as the game server has it: the account page
	// makes characters too
	charStore := database.NewSQLiteCharacterStore(db)
	newRules := database.NewCharacterRules{Level: cfg.World.StartLevel, AllSpells: cfg.World.StartAllSpells,
		Tunar: cfg.World.StartingTunar()}
	charStore.SetNewCharacterRules(newRules)
	accountStore := database.NewSQLiteAccountStore(db)
	if err := entity.LoadRaceDefs(db); err != nil {
		log.Printf("Login: %v (no race past the game's)", err)
	}
	if err := entity.LoadClassDefs(db); err != nil {
		log.Printf("Login: %v (no class past the game's)", err)
	}
	entity.SetCreationRules(entity.CreationRules{Races: cfg.World.OpenRaces, AllClasses: cfg.World.AllClasses,
		Skins: cfg.World.SkinShades, Tattoos: cfg.World.Tattoos, Classes: cfg.World.CustomClasses})
	entity.SetCharSlots(cfg.World.MaxCharacters)
	loadContent := func() {
		set, warn, err := db.ContentSet()
		if err != nil {
			log.Printf("Login: content packs: %v", err)
			return
		}
		for _, w := range warn {
			log.Printf("WARNING: content packs: %s", w)
		}
		content.Use(set)
	}
	loadContent()

	// a server moved from another machine still takes players through it
	// (keep.link, udp/forward.go): their logins and login-connection packets
	// come from the old machine, the TCP headed by their own address, the
	// datagrams framed. Before any listener starts
	link, err := udp.ReadLinkConfig(besideDB(cfg, "keep.link"))
	if err != nil {
		log.Fatalf("Link: %v", err)
	}
	if link != nil {
		tcp.ForwardPeers = link.Peers()
		log.Printf("Link: players may also come through %v", link.Peers())
	}

	tcp.SeedAccounts(accountStore, cfg.Auth.Accounts, cfg.Auth.BCryptCost)
	sharedAccounts := cfg.Auth.SharedDB != ""
	if sharedAccounts {
		log.Fatalf("Login: auth.shared_db is set: the login service owns the accounts, so its config is theirs")
	}

	// the Station login and its tickets, which the login connection takes
	requireGameLogin := cfg.Auth.RequireTCPLogin || cfg.Auth.RequirePlayerTerms
	loginTickets := auth.NewTicketStore(cfg.Auth.TicketTTL)
	authHandler := tcp.NewAuthServer(cfg, accountStore, loginTickets)
	exempt := append([]string{cfg.Server.ServerIP}, cfg.Auth.OneLoginExempt...)
	if cfg.Auth.RelayLookup != "" {
		addrs := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
		for _, a := range append([]string{cfg.Server.ServerIP}, cfg.Auth.RelayAddrs...) {
			if ip := net.ParseIP(a); ip != nil {
				addrs = append(addrs, ip)
			}
		}
		authHandler.SetRelay(addrs, tcp.RelayLookup(cfg.Auth.RelayLookup))
	}
	loginLimiter := auth.NewLimiter()
	if err := authHandler.SetLimiter(loginLimiter, exempt); err != nil {
		log.Fatalf("auth: %v", err)
	}
	defer tcp.WatchLogins(db, loginLimiter, "login")() // the GM panel's view of it, and its unlocks

	authHandler.SetLoginTokens(db, db.LoginToken, port, true)

	var playerTermsAllowed func(int) bool
	if cfg.Auth.RequirePlayerTerms {
		playerTermsAllowed = func(id int) bool {
			if id <= 0 {
				return false
			}
			ok, err := db.HasPlayerTerms(id, tcp.PlayerTermsVersion)
			if err != nil {
				log.Printf("Player Terms: cannot check acceptance: %v", err)
			}
			return err == nil && ok
		}
		authHandler.PlayerTermsAllowed = playerTermsAllowed
	}
	var accountMail *accountmail.Service
	if cfg.Mail.Accounts {
		if err := accountmail.Check(cfg.Mail, true); err != nil {
			log.Printf("WARNING: account e-mail NOT turned on (mail.accounts is set but %v): no link is mailed", err)
		} else {
			accountMail = accountmail.New(db, cfg.Mail, nil)
			defer accountMail.Close()
			authHandler.SetAccountMail(accountMail, db)
		}
	}
	emailGate, err := accountmail.NewGate(db, cfg.Mail)
	if errors.Is(err, accountmail.ErrNoBaseURL) {
		log.Printf("WARNING: mail.require_verified is set but %v: nothing is required until it is", err)
		emailGate, err = nil, nil
	}
	if err != nil {
		log.Fatalf("%v", err)
	}
	var emailRefused func(int) bool
	if emailGate != nil {
		emailRefused = func(accountID int) bool { return emailGate.Refusal(accountID, time.Now()) != "" }
		authHandler.SetEmailRefusal(emailRefused)
	}

	// the login connection: a UDP session that signs in and is sent the list
	sessionMgr := session.NewManager()
	sessionMgr.SetOnReplaced(handlers.SendLoggedInElsewhere)
	sessionMgr.SetTimeouts(cfg.World.SessionTimeoutPre, cfg.World.SessionTimeoutGame)
	defer sessionMgr.StartCleanupRoutine(cfg.World.SessionTimeoutPre)()
	registry := handlers.NewRegistry()
	handlers.RegisterLoginHandlers(registry, accountStore, cfg.Server.ServerIP)
	shards, badShards := handlers.ShardList(cfg.Shards, cfg.Server.ServerIP, cfg.Server.GamePort)
	for _, e := range badShards {
		log.Printf("WARNING: %v; left out of the server list", e)
	}
	if len(shards) == 0 {
		shards, _ = handlers.ShardList(nil, cfg.Server.ServerIP, cfg.Server.GamePort)
	}
	registry.SetServers(shards)
	for _, sh := range shards {
		log.Printf("Server list: %q on %s:%d (GMs only: %v)", sh.Name, sh.IP, sh.Port, sh.GMOnly)
	}
	registry.SetServerListGM(handlers.AllowToo(handlers.GMAccounts(accountStore.AccessLevel), cfg.Auth.GMOnlyAllow))
	if requireGameLogin {
		registry.SetLoginTickets(loginTickets)
		registry.SetPasswordChecker(authHandler)
	} else {
		log.Printf("WARNING: auth.require_tcp_login is off — the login connection accepts any username")
	}
	if emailRefused != nil {
		registry.SetEmailRefusal(emailRefused)
	}
	if playerTermsAllowed != nil {
		registry.SetPlayerTermsAllowed(playerTermsAllowed)
	}

	udpHandlers := udp.NewHandlerRegistry()
	udpHandlers.SetFallback(registry)
	udpHandlers.Register(protocol.OpcodeAuthenticate, func(sess *session.Session, msg *protocol.Message) { registry.Handle(sess, msg) })
	udpHandlers.Register(protocol.OpcodeDiscVersion, func(sess *session.Session, msg *protocol.Message) { registry.Handle(sess, msg) })
	world := entity.NewWorld() // empty: no one plays here
	world.SessionManager = sessionMgr
	listenCfg := *cfg
	listenCfg.Server.GamePort = port
	udpListener := udp.NewListener(&listenCfg, sessionMgr, udpHandlers, world)
	udpListener.PlayerTermsAllowed = playerTermsAllowed
	udpListener.SetCharStore(charStore)
	if link != nil {
		udpListener.Adopt(linkSocket(&listenCfg, link, nil))
	}
	if err := udpListener.Start(); err != nil {
		log.Fatalf("Failed to start the login connection: %v", err)
	}
	defer udpListener.Stop()
	defer udpListener.StartTickRoutine(cfg.World.TickRate)()
	for _, sh := range shards {
		if d := time.Until(sh.Opens); !sh.Opens.IsZero() && d > 0 {
			log.Printf("Server list: %q is listed closed until %s, open to accounts %v (none named: GMs) before then", sh.Name, sh.Opens.UTC().Format(time.RFC3339), sh.OpenEarly)
			name := sh.Name
			time.AfterFunc(d+time.Second, func() {
				log.Printf("Server list: %q is open; %d signed in are sent the list again", name, registry.ResendServerList(sessionMgr))
			})
		}
	}
	log.Printf("Login connection on UDP %d", port)

	if cfg.Server.PatchPort != 0 {
		patchServer := tcp.NewPatchServer(cfg)
		if err := patchServer.Start(); err != nil {
			log.Fatalf("Failed to start patch server: %v", err)
		}
		defer patchServer.Stop()
		log.Printf("Patch server on port %d", cfg.Server.PatchPort)
	}
	if cfg.Patch.WorldsUDPPort > 0 {
		worldUDP := udp.NewWorldServer(cfg.Patch.WorldsDir, cfg.Patch.WorldsUDPPort)
		worldUDP.OnStatus = func(ip string, rep udp.StatusReport) {
			log.Printf("HDD: %s reported verb=%d result=%#08x id=%d — %s (not told to the game)",
				ip, rep.Verb, rep.Result, rep.ID, rep.Describe())
		}
		if err := worldUDP.Start(); err != nil {
			log.Fatalf("Failed to start world UDP server: %v", err)
		}
		defer worldUDP.Stop()
	}
	if cfg.Server.AuthPort != 0 {
		authListener := tcp.NewListener(cfg, authHandler)
		if err := authListener.Start(); err != nil {
			log.Fatalf("Failed to start auth server: %v", err)
		}
		defer authListener.Stop()
		log.Printf("Auth server on port %d", cfg.Server.AuthPort)
	}

	var accountServer *tcp.AccountServer
	if cfg.Server.AccountPort != 0 {
		accountServer = tcp.NewAccountServer(db, cfg.Server.AccountPort, cfg.Auth.BCryptCost)
		if cfg.Auth.ServePlayerTerms() {
			if err := accountServer.EnablePlayerTerms(true, cfg.Auth.RequirePlayerTerms, cfg.Auth.PlayerTermsContact); err != nil {
				log.Fatalf("Player Terms: %v", err)
			}
		}
		accountServer.BindAddress = cfg.Auth.BindAddress
		accountServer.Mail = accountMail
		accountServer.Station = authHandler.StationWeb
		accountServer.TOTP = func(id int, code string) (bool, bool) { return gmweb.AccountTOTP(db, id, code) }
		accountServer.SetNewCharacterRules(newRules)
		accountServer.MaxCharacters = entity.CharSlots()
		accountServer.SetExtraRaces(handlers.NewCharRace)
		accountServer.Limiter = loginLimiter
		accountServer.SpellFX = spellfx.New(db)
		accountServer.MapMarks = mapmarks.New(db)
		if fp := fallen.New(db, cfg.World.Hardcore); fp != nil {
			accountServer.Fallen = fp
		}
		accountServer.Transfers = transfers.New(db, accountServer.CheckLogin)
		// a character in the game is never deleted: while the game server holds
		// its port, any of them may be
		accountServer.InWorld = func(uint32) bool { return gameServerUp(cfg.Auth.BindAddress, cfg.Server.GamePort) }
		if err := accountServer.Start(); err != nil {
			log.Fatalf("Failed to start account server: %v", err)
		}
		defer accountServer.Stop()
		log.Printf("Account pages on port %d", cfg.Server.AccountPort)
	}
	if p, err := bootelf.Stage("players", cfg.Server.ServerIP); err != nil {
		log.Printf("WARNING: could not aim the boot loader at %s (%v)", cfg.Server.ServerIP, err)
	} else if p != "" {
		log.Printf("Testers' boot loader: %s aimed at %s", p, cfg.Server.ServerIP)
	}
	debuglog.SetPackets(cfg.Server.PacketLog)

	// the GM panel (in the game server) writes its settings to config.yaml:
	// those the pages and the Station login take are read again here; the
	// content packs' locks (#content) from the database
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	var seen time.Time
	if st, err := os.Stat(configPath); err == nil {
		seen = st.ModTime()
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for n := 1; ; n++ {
		select {
		case <-stop:
			log.Println("Login service stopping")
			_ = economy.Default.Flush(db)
			return
		case <-tick.C:
		}
		if st, err := os.Stat(configPath); err == nil && st.ModTime() != seen {
			seen = st.ModTime()
			if c, err := config.Load(configPath); err != nil {
				log.Printf("Login: config.yaml changed but does not load: %v", err)
			} else {
				rules := database.NewCharacterRules{Level: c.World.StartLevel, AllSpells: c.World.StartAllSpells, Tunar: c.World.StartingTunar()}
				charStore.SetNewCharacterRules(rules)
				if accountServer != nil {
					accountServer.SetNewCharacterRules(rules)
				}
				authHandler.SetAllowAutoRegister(c.Auth.AllowAutoRegister)
			}
		}
		if n%6 == 0 { // every 30 s
			loadContent()
		}
		if n%12 == 0 { // every minute: the purses of characters made on the page
			if err := economy.Default.Flush(db); err != nil {
				log.Printf("Login: economy: %v", err)
			}
		}
	}
}

// gameServerUp reports whether something serves the game's UDP port on this
// machine, by trying to take it.
func gameServerUp(bind string, port int) bool {
	c, err := net.ListenPacket("udp", net.JoinHostPort(bind, strconv.Itoa(port)))
	if err != nil {
		return true
	}
	c.Close()
	return false
}
