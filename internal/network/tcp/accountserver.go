package tcp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/accountmail"
	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/mailer"
	"github.com/eqoa/server/internal/skyisles"
)

// AccountServer provides HTTP endpoints for account registration and character management.
type AccountServer struct {
	playerTerms  *playerTermsPortal
	db           *database.SQLiteDB
	accountStore *database.SQLiteAccountStore
	charStore    *database.SQLiteCharacterStore
	defaults     *database.DefaultCharacterStore
	port         int
	bcryptCost   int
	server       *http.Server

	// Track IPs that have created accounts
	createdIPs   map[string]bool
	createdIPsMu sync.Mutex

	// Session tokens for logged-in users
	sessions         map[string]*webSession
	sessionsMu       sync.RWMutex
	nextSessionSweep time.Time

	// extraRaces, wired by main.go where creation takes races past the game's
	// ten (entity/creation.go: world.open_races): whether the page may make a
	// character of such a race and class, and the body it wears ("" taken; the
	// reason not). Nil: the game's ten races alone, as before.
	extraRaces func(race, class, sex int) (int64, string)

	// MaxCharacters, wired by main.go (world.max_characters, entity/charslots.go):
	// the characters an account may hold. 0: CLIENT's 8.
	MaxCharacters int

	// TELEPORT, wired by main.go. The account pages can move a character, which
	// is the game's business rather than the web server's, so the two things it
	// cannot work out for itself are handed in.
	//
	// Destinations returns the same named shortcuts #tele offers, and Resolve
	// answers where one actually IS — which depends on where the defining NPC
	// spawned, so it cannot be a table over here.
	//
	// TeleportLive moves a character who is logged in and reports whether it
	// found one; false means "not online", and the caller writes the database
	// row instead. Both nil on a server with no game world attached, which
	// disables the route rather than half-performing it.
	//
	// SendOnly names the worlds that may be SENT to and never SAVED. The HDD
	// setup screen is one: it replaces the game rather than loading a world, so
	// a character whose stored world is that index launches it again on every
	// login, forever, with no error at either end. TeleportLive can refuse it
	// for an offline character by returning false — but false means "write the
	// row", which is the very thing that must not happen, so the question has to
	// be asked separately. Nil means every world is savable.
	//
	// CanLoad refuses a world the character's game cannot load: its session's
	// table while it is logged in, else the disc's six that a login starts in
	// (handlers.LoadableWorlds). Asked before either move, because a client
	// told to load a world its table lacks stays where it was while the
	// server files the character under that world. Nil allows every world.
	Destinations  func() []TeleportDest
	WorldNames    func() []string
	ResolveDest   func(name string) (x, y, z float32, world byte, via string, ok bool)
	ValidatePlace func(x, y, z float32, world byte) (byte, error)
	TeleportLive  func(serverID uint32, x, y, z float32, world byte) bool
	SendOnly      func(world byte) bool
	CanLoad       func(serverID uint32, world byte) error

	// InWorld reports a character (its serverid) still in the game, in a
	// window or left behind in the world (handlers.CharacterInWorld): the
	// page never deletes one. Nil: no game world attached.
	InWorld func(serverID uint32) bool
	// Deleted is told a character the page has deleted, so the running world
	// forgets it too (its guild: entity.World.ForgetGuildMember). Nil: no
	// game world attached.
	Deleted func(serverID uint32)
	// EndSessions ends every session an account has in the game (each is
	// told 0x07A4, "You have logged in from another location.") and returns
	// how many: /api/logout, the browser's way past "You are already logged
	// in." (session.Manager.EndAccount).
	EndSessions func(accountID int) int

	// Limiter counts the password checks of /api/login and /api/logout: the
	// server's one limiter, shared with the game's login and the GM panel, so
	// guesses spread over them add up. Nil: not counted.
	Limiter *auth.Limiter

	// Station serves /api/station, the Station login over HTTPS
	// (stationweb.go, AuthServer.StationWeb), handed the client's address as
	// getClientIP reads it. Nil: 404.
	Station func(w http.ResponseWriter, r *http.Request, clientIP string)

	// Transfers serves the character transfer page and its routes, /transfer
	// and /api/transfer/... (internal/transfers); nil: none.
	Transfers TransferRoutes

	// Fallen serves the Hardcore heroes' page, /hardcore (/fallen sends its
	// reader there) and /api/hardcore (internal/fallen): read-only, no account
	// data; nil: none.
	Fallen FallenPages

	// SpellFX serves the community spell-visual page's two routes,
	// /api/spellfx/spells and /api/spellfx/suggest (package spellfx), the
	// suggestion handed the client's address as getClientIP reads it. Nil:
	// both answer 404.
	SpellFX SpellFXRoutes

	// MapMarks serves the community map marks' two routes, /api/mapmarks and
	// /api/mapmarks/suggest (package mapmarks), the suggestion handed the
	// client's address as getClientIP reads it. Nil: both answer 404.
	MapMarks MapMarksRoutes

	// Mail is the accounts' e-mail (accountemail.go, internal/accountmail):
	// the page's E-mail tab, e-mailed resets, an address required at
	// registration. Nil (mail.accounts off): none of it, as before.
	Mail *accountmail.Service

	// BindAddress is the address Start listens on (auth.bind_address);
	// empty: every address.
	BindAddress string
	// TOTP checks code against the account's authenticator (the GM panel's,
	// gmweb.AccountTOTP): enrolled false for an account with none.
	// Changing an address asks for it. Nil: never asked.
	TOTP func(accountID int, code string) (enrolled, ok bool)

	// PwResetTell, when set, says a new password reset request to the GMs in
	// the world (accountpassword.go), with the account's name.
	PwResetTell func(r database.PwReset, account string)
	// Now is the clock of the password reset form's limits (tests set it);
	// nil: time.Now.
	Now func() time.Time

	// the password reset form's senders (accountpassword.go): the salt their
	// addresses are hashed with, and each address's forms in the last hour
	pwMu     sync.Mutex
	pwSalt   string
	pwSent   map[string][]time.Time
	pwPruned time.Time
}

// SpellFXRoutes is the community spell-visual page's half of this server
// (spellfx.Service).
type SpellFXRoutes interface {
	ServeSpells(w http.ResponseWriter, r *http.Request)
	ServeSuggest(w http.ResponseWriter, r *http.Request, clientIP string)
}

// MapMarksRoutes is the community map marks' half of this server
// (mapmarks.Service).
type MapMarksRoutes interface {
	ServeMarks(w http.ResponseWriter, r *http.Request)
	ServeSuggest(w http.ResponseWriter, r *http.Request, clientIP string)
}

// CheckLogin is the account server's password check for another page (the
// transfer page, internal/transfers): the account as authenticated, else the
// refusal its player reads; counted by the same login limits, and a banned
// account refused.
func (s *AccountServer) CheckLogin(r *http.Request, username, password string) (*database.AccountRecord, string) {
	account, err := s.accountStore.GetByUsername(username)
	if err != nil {
		account = nil
	}
	if ok, refusal := s.checkPassword(r, account, username, password); !ok {
		if refusal == "" {
			refusal = "Invalid username or password"
		}
		return nil, refusal
	}
	if account.Banned {
		return nil, "This account is suspended"
	}
	if s.passwordTemporary(account.ID) {
		return nil, TempPasswordRefusal
	}
	return account, ""
}

// checkPassword is a page's password check under the limiter: counted by the
// client's address and the name before it is made, the attempt given back
// when it is right. refusal is what to tell the client when it is refused
// before any check; "" otherwise.
func (s *AccountServer) checkPassword(r *http.Request, account *database.AccountRecord, username, password string) (ok bool, refusal string) {
	ip := s.getClientIP(r)
	if s.Limiter != nil {
		if wait := s.Limiter.Begin(ip, username); wait > 0 {
			log.Printf("AccountServer: refused '%s' from %s: too many failed logins", username, ip)
			return false, fmt.Sprintf("Too many failed logins; try again in %d minutes", auth.RetryMinutes(wait))
		}
		release, free := s.Limiter.Slot(10 * time.Second)
		if !free {
			return false, "The server is busy; try again in a moment"
		}
		defer release()
	}
	if account == nil {
		return false, ""
	}
	switch auth.VerifyPassword(account.PasswordHash, password) {
	case auth.Accepted:
	case auth.AcceptedNeedsRehash:
		if !upgradePassword(s.accountStore, account, password, s.bcryptCost) {
			return false, ""
		}
	default:
		// Covers Rejected and NoCredential. An account with no password set
		// must not be loggable into with an empty one.
		return false, ""
	}
	if s.Limiter != nil {
		s.Limiter.Succeed(ip, username)
	}
	return true, ""
}

// FallenPages is the fallen Hardcore heroes' page (internal/fallen).
type FallenPages interface {
	ServePage(w http.ResponseWriter, r *http.Request)
	ServeAPI(w http.ResponseWriter, r *http.Request)
}

// TransferRoutes is the character transfer page (internal/transfers).
type TransferRoutes interface {
	ServePage(w http.ResponseWriter, r *http.Request)
	ServeAPI(w http.ResponseWriter, r *http.Request, path string)
}

// TeleportDest is one named shortcut as the web pages present it.
type TeleportDest struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	World byte   `json:"world"`
}

type webSession struct {
	passwordHash string
	AccountID    int
	Username     string
	CreatedAt    time.Time
	LastAccess   time.Time
}

// NewAccountServer creates a new account registration server.
func NewAccountServer(db *database.SQLiteDB, port int, bcryptCost int) *AccountServer {
	s := &AccountServer{
		db:           db,
		accountStore: database.NewSQLiteAccountStore(db),
		charStore:    database.NewSQLiteCharacterStore(db),
		defaults:     database.NewDefaultCharacterStore(db),
		port:         port,
		bcryptCost:   bcryptCost,
		createdIPs:   make(map[string]bool),
		sessions:     make(map[string]*webSession),
	}

	return s
}

const webSessionIdle = 30 * time.Minute

// ListenAddr is the address Start listens on: BindAddress (auth.bind_address)
// and the port; every address when BindAddress is empty.
func (s *AccountServer) ListenAddr() string {
	return net.JoinHostPort(strings.TrimSpace(s.BindAddress), strconv.Itoa(s.port))
}

// Start starts the account registration server.
func (s *AccountServer) Start() error {
	s.server = &http.Server{
		Addr:              s.ListenAddr(),
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       time.Minute,
	}

	listener, err := net.Listen("tcp", s.server.Addr)
	if err != nil {
		return err
	}
	server := s.server
	go func() {
		log.Printf("Account registration server starting on %s", listener.Addr())
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("Account server error: %v", err)
		}
	}()

	return nil
}

// Handler is the account server's routes.
func (s *AccountServer) Handler() http.Handler {
	mux := http.NewServeMux()
	if s.playerTerms != nil {
		mux.HandleFunc("/terms", s.handlePlayerTerms)
		mux.HandleFunc("/privacy", s.handlePlayerPrivacy)
	}
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/register", s.handleRegisterPage)
	mux.HandleFunc("/login", s.handleLoginPage)
	mux.HandleFunc("/characters", s.handleCharactersPage)
	mux.HandleFunc("/logout", s.handleLogout)
	mux.HandleFunc("/password", s.handlePasswordPage)
	mux.HandleFunc("/api/password/forgot", s.handleAPIForgot)
	mux.HandleFunc("/api/password/change", s.handleAPIChangePassword)
	mux.HandleFunc("/api/password/email", s.handleAPIEmailSet)
	mux.HandleFunc("/api/password/email/status", s.handleAPIEmailStatus)
	mux.HandleFunc("/api/password/email/resend", s.handleAPIEmailResend)
	mux.HandleFunc("/api/password/email/verify", s.handleAPIEmailVerify)
	mux.HandleFunc("/api/password/reset", s.handleAPIPasswordReset)
	mux.HandleFunc("/api/register", s.handleAPIRegister)
	mux.HandleFunc("/api/login", s.handleAPILogin)
	mux.HandleFunc("/api/characters", s.handleAPICharacters)
	mux.HandleFunc("/api/characters/create", s.handleAPICreateCharacter)
	mux.HandleFunc("/api/characters/delete", s.handleAPIDeleteCharacter)
	mux.HandleFunc("/api/characters/teleport", s.handleAPITeleport)
	mux.HandleFunc("/api/teleport/destinations", s.handleAPITeleportDests)
	mux.HandleFunc("/api/creation", s.handleAPICreation)
	mux.HandleFunc("/api/logout", s.handleAPILogoutSessions)
	mux.HandleFunc("/api/station", func(w http.ResponseWriter, r *http.Request) {
		if s.Station == nil {
			http.NotFound(w, r)
			return
		}
		s.Station(w, r, s.getClientIP(r))
	})
	mux.HandleFunc("/api/spellfx/spells", func(w http.ResponseWriter, r *http.Request) {
		if s.SpellFX == nil {
			http.NotFound(w, r)
			return
		}
		s.SpellFX.ServeSpells(w, r)
	})
	mux.HandleFunc("/api/spellfx/suggest", func(w http.ResponseWriter, r *http.Request) {
		if s.SpellFX == nil {
			http.NotFound(w, r)
			return
		}
		s.SpellFX.ServeSuggest(w, r, s.getClientIP(r))
	})
	mux.HandleFunc("/api/mapmarks", func(w http.ResponseWriter, r *http.Request) {
		if s.MapMarks == nil {
			http.NotFound(w, r)
			return
		}
		s.MapMarks.ServeMarks(w, r)
	})
	mux.HandleFunc("/api/mapmarks/suggest", func(w http.ResponseWriter, r *http.Request) {
		if s.MapMarks == nil {
			http.NotFound(w, r)
			return
		}
		s.MapMarks.ServeSuggest(w, r, s.getClientIP(r))
	})
	// the Hardcore heroes (internal/fallen), anyone's to read: the page, its
	// old name sent on to it, and its API
	mux.HandleFunc("/hardcore", func(w http.ResponseWriter, r *http.Request) {
		if s.Fallen == nil {
			http.NotFound(w, r)
			return
		}
		s.Fallen.ServePage(w, r)
	})
	mux.HandleFunc("/fallen", func(w http.ResponseWriter, r *http.Request) {
		if s.Fallen == nil {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "hardcore", http.StatusMovedPermanently)
	})
	for _, path := range []string{"/api/hardcore", "/api/fallen"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if s.Fallen == nil {
				http.NotFound(w, r)
				return
			}
			s.Fallen.ServeAPI(w, r)
		})
	}
	// the character transfer page and its routes (internal/transfers)
	mux.HandleFunc("/transfer", func(w http.ResponseWriter, r *http.Request) {
		if s.Transfers == nil {
			http.NotFound(w, r)
			return
		}
		s.Transfers.ServePage(w, r)
	})
	mux.HandleFunc("/api/transfer/", func(w http.ResponseWriter, r *http.Request) {
		if s.Transfers == nil {
			http.NotFound(w, r)
			return
		}
		s.Transfers.ServeAPI(w, r, strings.TrimPrefix(r.URL.Path, "/api/transfer/"))
	})
	return mux
}

// Stop stops the account server.
func (s *AccountServer) Stop() {
	if s.server != nil {
		s.server.Close()
	}
}

// getClientIP extracts the client IP from the request. Behind a proxy on
// loopback (nginx), the client is the address the proxy names: X-Real-IP,
// else the LAST X-Forwarded-For entry (the proxy appends to whatever the
// client sent, so the first is the client's to choose). From any other peer
// the headers are ignored.
func (s *AccountServer) getClientIP(r *http.Request) string {
	ip := r.RemoteAddr
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	if p := net.ParseIP(ip); p != nil && p.IsLoopback() {
		if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" {
			return real
		}
		if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
			parts := strings.Split(fwd, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	return ip
}

// handleAPICreation lists what character creation offers: one entry per
// (race, city, class) in the defaultcharacter table, which holds one row per
// class a race's classMask allows (claude-notes/new-race-checklist.md), with
// the starting stats (60 plus the race's and the class's bonuses). A new
// character spends `points` over them.
func (s *AccountServer) handleAPICreation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	type combo struct {
		Race  int    `json:"race"`
		City  int    `json:"city"`
		Class int    `json:"class"`
		Stats [7]int `json:"stats"`
	}
	out := []combo{}
	for _, d := range s.defaults.All() {
		out = append(out, combo{d.Race, d.HumType, d.TClass, [7]int{d.DefaultStrength, d.DefaultStamina,
			d.DefaultAgility, d.DefaultDexterity, d.DefaultWisdom, d.DefaultIntelligence, d.DefaultCharisma}})
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"combos": out, "points": 20})
}

// generateToken creates a random session token.
func generateToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// getSession retrieves a session from cookie.
func (s *AccountServer) getSession(r *http.Request) *webSession {
	cookie, err := r.Cookie("session")
	if err != nil {
		return nil
	}
	s.sessionsMu.RLock()
	sess := s.sessions[cookie.Value]
	s.sessionsMu.RUnlock()
	if sess == nil {
		return nil
	}
	// Recheck the account so suspension or a temporary password revokes
	// an already-issued session. A database error cannot authorize a request.
	allowed, err := s.db.WebSessionAllowed(sess.AccountID, sess.passwordHash)
	if err != nil {
		return nil
	}
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	if s.sessions[cookie.Value] != sess {
		return nil
	}
	now := time.Now()
	if !allowed || now.Sub(sess.LastAccess) >= webSessionIdle {
		delete(s.sessions, cookie.Value)
		return nil
	}
	sess.LastAccess = now
	result := *sess
	return &result
}

// createSession creates a new session for an account.
func (s *AccountServer) createSession(w http.ResponseWriter, r *http.Request, account *database.AccountRecord) string {
	token := generateToken()
	s.sessionsMu.Lock()
	now := time.Now()
	if !now.Before(s.nextSessionSweep) {
		for k, old := range s.sessions {
			if now.Sub(old.LastAccess) >= webSessionIdle {
				delete(s.sessions, k)
			}
		}
		s.nextSessionSweep = now.Add(5 * time.Minute)
	}
	s.sessions[token] = &webSession{
		AccountID:    account.ID,
		Username:     account.Username,
		passwordHash: account.PasswordHash,
		CreatedAt:    now,
		LastAccess:   now,
	}
	s.sessionsMu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    token,
		Path:     "/",
		MaxAge:   int(webSessionIdle / time.Second),
		HttpOnly: true,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		SameSite: http.SameSiteLaxMode,
	})
	return token
}

// CSS styles shared across pages
const cssStyles = `
<style>
    * { box-sizing: border-box; }
    body {
        font-family: 'Segoe UI', Arial, sans-serif;
        max-width: 800px;
        margin: 0 auto;
        padding: 20px;
        background: #1a1a2e;
        color: #eee;
        min-height: 100vh;
    }
    h1, h2 {
        color: #e94560;
        text-align: center;
    }
    .nav {
        display: flex;
        justify-content: center;
        gap: 20px;
        margin-bottom: 30px;
        padding: 10px;
        background: #16213e;
        border-radius: 8px;
    }
    .nav a {
        color: #e94560;
        text-decoration: none;
        padding: 8px 16px;
        border-radius: 4px;
        transition: background 0.2s;
    }
    .nav a:hover {
        background: #0f3460;
    }
    .nav .user {
        color: #aaa;
        margin-left: auto;
    }
    .form-group {
        margin-bottom: 15px;
    }
    label {
        display: block;
        margin-bottom: 5px;
        color: #aaa;
    }
    input[type="text"], input[type="password"], input[type="number"], input[type="email"], select {
        width: 100%;
        padding: 10px;
        border: 1px solid #0f3460;
        border-radius: 4px;
        background: #16213e;
        color: #eee;
    }
    button, .btn {
        padding: 10px 20px;
        background: #e94560;
        color: white;
        border: none;
        border-radius: 4px;
        cursor: pointer;
        font-size: 14px;
        text-decoration: none;
        display: inline-block;
    }
    button:hover, .btn:hover {
        background: #ff6b6b;
    }
    .btn-danger {
        background: #c0392b;
    }
    .btn-danger:hover {
        background: #e74c3c;
    }
    .btn-small {
        padding: 5px 10px;
        font-size: 12px;
    }
    .message {
        padding: 10px;
        border-radius: 4px;
        margin-bottom: 15px;
        text-align: center;
    }
    .error { background: #c0392b; }
    .success { background: #27ae60; }
    .card {
        background: #16213e;
        border-radius: 8px;
        padding: 20px;
        margin-bottom: 20px;
    }
    .char-list {
        display: grid;
        gap: 15px;
    }
    .loc { color: #8a8aa0; font-size: 12px; margin: 4px 0; }
    .tele-row { display: flex; gap: 8px; align-items: center; margin-top: 8px; }
    .tele-row select { flex: 1; padding: 6px; }
    .tele-custom { display: flex; gap: 6px; margin-top: 6px; }
    .tele-custom input { width: 25%; padding: 6px; }
    .char-card {
        background: #0f3460;
        border-radius: 8px;
        padding: 15px;
        display: flex;
        justify-content: space-between;
        align-items: center;
    }
    .char-info h3 {
        margin: 0 0 5px 0;
        color: #e94560;
    }
    .char-info p {
        margin: 0;
        color: #aaa;
        font-size: 14px;
    }
    .char-actions {
        display: flex;
        gap: 10px;
    }
    table {
        width: 100%;
        border-collapse: collapse;
    }
    th, td {
        padding: 8px;
        text-align: left;
        border-bottom: 1px solid #0f3460;
    }
    th { color: #e94560; }
    .info {
        background: #16213e;
        color: #aaa;
        font-size: 12px;
        text-align: center;
        padding: 10px;
        border-radius: 4px;
        margin-top: 20px;
    }
    .form-row {
        display: grid;
        grid-template-columns: 1fr 1fr;
        gap: 15px;
    }
    @media (max-width: 600px) {
        .form-row { grid-template-columns: 1fr; }
        .char-card { flex-direction: column; gap: 10px; }
    }
</style>`

// handleIndex serves the main page.
func (s *AccountServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	sess := s.getSession(r)
	if sess != nil {
		http.Redirect(w, r, "/characters", http.StatusSeeOther)
		return
	}

	html := `<!DOCTYPE html>
<html>
<head>
    <title>EQOA Server</title>
    ` + cssStyles + `
</head>
<body>
    <h1>EQOA Private Server</h1>
    <div class="nav">
        ` + s.policyLinks() + `
        <a href="/login">Login</a>
        <a href="/register">Register</a>
    </div>
    <div class="card">
        <h2>Welcome</h2>
        <p style="text-align: center; color: #aaa;">
            Register a new account or login to manage your characters.
        </p>
    </div>
</body>
</html>`
	w.Header().Set("Content-Type", "text/html")
	w.Write([]byte(html))
}

// handleRegisterPage serves the registration form. (It offered an [OG]
// account from 2026-11-18 to 11-19; [OG] is now a character's, chosen when the
// character is new: database/ogchar.go.)
func (s *AccountServer) handleRegisterPage(w http.ResponseWriter, r *http.Request) {
	if s.playerTerms != nil {
		http.Redirect(w, r, playerTermsURL+"?mode=create", http.StatusSeeOther)
		return
	}
	html := `<!DOCTYPE html>
<html>
<head>
    <title>Register - EQOA</title>
    ` + cssStyles + `
</head>
<body>
    <h1>Create Account</h1>
    <div class="nav">
        <a href="/">Home</a>
        <a href="/login">Login</a>
        <a href="/register">Register</a>
    </div>
    <div class="card">
        <div id="message"></div>
        <form id="registerForm">
            <div class="form-group">
                <label for="username">Username (3-16 characters, letters/numbers only)</label>
                <input type="text" id="username" name="username" required minlength="3" maxlength="16" pattern="[a-zA-Z0-9_]+">
            </div>
            <div class="form-group">
                <label for="password">Password (4-31 characters)</label>
                <input type="password" id="password" name="password" required minlength="4" maxlength="31">
            </div>
            <div class="form-group">
                <label for="confirm">Confirm Password</label>
                <input type="password" id="confirm" name="confirm" required>
            </div>
            <!--email--><div class="form-group" id="emailGroup" style="display:none">
                <label for="email">E-mail address (required: we send a link to it to verify your account)</label>
                <input type="email" id="email" name="email" maxlength="127" autocomplete="email">
            </div>
            <button type="submit" style="width:100%">Create Account</button>
        </form>
    </div>
    <div class="info">One account per IP address.</div>
    <script>
        document.getElementById('registerForm').addEventListener('submit', async function(e) {
            e.preventDefault();
            const msg = document.getElementById('message');
            const username = document.getElementById('username').value;
            const password = document.getElementById('password').value;
            const confirm = document.getElementById('confirm').value;
            const email = document.getElementById('email').value;
            const mail = document.getElementById('emailGroup').style.display !== 'none';
            if (mail && !email) {
                msg.className = 'message error';
                msg.textContent = 'Type your e-mail address';
                return;
            }
            if (password !== confirm) {
                msg.className = 'message error';
                msg.textContent = 'Passwords do not match';
                return;
            }
            try {
                const response = await fetch('/api/register', {
                    method: 'POST',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify({username, password, email})
                });
                const data = await response.json();
                if (data.success && data.message) {
                    msg.className = 'message success';
                    msg.textContent = data.message;
                } else if (data.success) {
                    msg.className = 'message success';
                    msg.textContent = 'Account created! Redirecting to login...';
                    setTimeout(() => window.location.href = '/login', 1500);
                } else {
                    msg.className = 'message error';
                    msg.textContent = data.error || 'Registration failed';
                }
            } catch (err) {
                msg.className = 'message error';
                msg.textContent = 'Connection error';
            }
        });
    </script>
</body>
</html>`
	if s.Mail != nil {
		html = strings.Replace(html, `<!--email--><div class="form-group" id="emailGroup" style="display:none">`,
			`<div class="form-group" id="emailGroup">`, 1)
		html = strings.Replace(html, `id="email" name="email" maxlength`, `id="email" name="email" required maxlength`, 1)
	}
	w.Header().Set("Content-Type", "text/html")
	w.Write([]byte(html))
}

// handleLoginPage serves the login form.
func (s *AccountServer) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	sess := s.getSession(r)
	if sess != nil {
		http.Redirect(w, r, "/characters", http.StatusSeeOther)
		return
	}

	html := `<!DOCTYPE html>
<html>
<head>
    <title>Login - EQOA</title>
    ` + cssStyles + `
</head>
<body>
    <h1>Login</h1>
    <div class="nav">
        ` + s.policyLinks() + `
        <a href="/">Home</a>
        <a href="/login">Login</a>
        <a href="/register">Register</a>
    </div>
    <div class="card">
        <div id="message"></div>
        <form id="loginForm">
            <div class="form-group">
                <label for="username">Username</label>
                <input type="text" id="username" name="username" required>
            </div>
            <div class="form-group">
                <label for="password">Password</label>
                <input type="password" id="password" name="password" required>
            </div>
            <button type="submit" style="width:100%">Login</button>
        </form>
        <p style="text-align:center;margin:12px 0 0"><a href="/password#forgot" style="color:#e94560">Forgot password?</a>
            &middot; <a href="/password#change" style="color:#e94560">Change password</a></p>
    </div>
    <script>
        document.getElementById('loginForm').addEventListener('submit', async function(e) {
            e.preventDefault();
            const msg = document.getElementById('message');
            const username = document.getElementById('username').value;
            const password = document.getElementById('password').value;
            try {
                const response = await fetch('/api/login', {
                    method: 'POST',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify({username, password})
                });
                const data = await response.json();
                if (data.success) {
                    window.location.href = '/characters';
                } else if (data.mustChange) {
                    window.location.href = '/password?temporary=1&account=' + encodeURIComponent(username) + '#change';
                } else {
                    msg.className = 'message error';
                    msg.textContent = data.error || 'Login failed';
                }
            } catch (err) {
                msg.className = 'message error';
                msg.textContent = 'Connection error';
            }
        });
    </script>
</body>
</html>`
	w.Header().Set("Content-Type", "text/html")
	w.Write([]byte(html))
}

// handleCharactersPage serves the character management page.
func (s *AccountServer) handleCharactersPage(w http.ResponseWriter, r *http.Request) {
	sess := s.getSession(r)
	if sess == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	html := `<!DOCTYPE html>
<html>
<head>
    <title>Characters - EQOA</title>
    ` + cssStyles + `
</head>
<body>
    <h1>My Characters</h1>
    <div class="nav">
        ` + s.policyLinks() + `
        <a href="/characters">Characters</a>
        <a href="/logout">Logout</a>
        <span class="user">Logged in as: ` + html.EscapeString(sess.Username) + `</span>
    </div>
    <div id="message"></div>
    <div class="card">
        <h2>Your Characters</h2>
        <div id="charList" class="char-list">Loading...</div>
    </div>
    <div class="card">
        <h2>Create New Character</h2>
        <form id="createForm">
            <div class="form-row">
                <div class="form-group">
                    <label for="name">Name (3-15 letters)</label>
                    <input type="text" id="name" name="name" required minlength="3" maxlength="15" pattern="[a-zA-Z]+">
                </div>
                <div class="form-group">
                    <label for="race">Race</label>
                    <select id="race" name="race" required>
                        <option value="0">Human</option>
                        <option value="1">Elf</option>
                        <option value="2">Dark Elf</option>
                        <option value="3">Gnome</option>
                        <option value="4">Halfling</option>
                        <option value="5">Dwarf</option>
                        <option value="6">Troll</option>
                        <option value="7">Ogre</option>
                        <option value="8">Barbarian</option>
                        <option value="9">Erudite</option>
                    </select>
                </div>
            </div>
            <div class="form-row">
                <div class="form-group">
                    <label for="class">Class</label>
                    <select id="class" name="class" required>
                        <option value="0">Warrior</option>
                        <option value="1">Ranger</option>
                        <option value="2">Paladin</option>
                        <option value="3">Shadow Knight</option>
                        <option value="4">Monk</option>
                        <option value="5">Bard</option>
                        <option value="6">Rogue</option>
                        <option value="7">Alchemist</option>
                        <option value="8">Druid</option>
                        <option value="9">Shaman</option>
                        <option value="10">Cleric</option>
                        <option value="11">Magician</option>
                        <option value="12">Enchanter</option>
                        <option value="13">Wizard</option>
                        <option value="14">Necromancer</option>
                    </select>
                </div>
                <div class="form-group">
                    <label for="gender">Gender</label>
                    <select id="gender" name="gender" required>
                        <option value="0">Male</option>
                        <option value="1">Female</option>
                    </select>
                </div>
            </div>
            <button type="submit">Create Character</button>
        </form>
    </div>
    <script>
        const races = ['Human', 'Elf', 'Dark Elf', 'Gnome', 'Halfling', 'Dwarf', 'Troll', 'Ogre', 'Barbarian', 'Erudite'];
        const classes = ['Warrior', 'Ranger', 'Paladin', 'Shadow Knight', 'Monk', 'Bard', 'Rogue', 'Alchemist', 'Druid', 'Shaman', 'Cleric', 'Magician', 'Enchanter', 'Wizard', 'Necromancer'];

        async function loadCharacters() {
            try {
                const response = await fetch('/api/characters');
                const data = await response.json();
                const list = document.getElementById('charList');
                if (!data.characters || data.characters.length === 0) {
                    list.innerHTML = '<p style="color:#aaa;text-align:center">No characters yet. Create one below!</p>';
                    return;
                }
                list.innerHTML = data.characters.map(c => ` + "`" + `
                    <div class="char-card">
                        <div class="char-info">
                            <h3></h3>
                            <p>Level ${c.level} ${races[c.race] || 'Unknown'} ${classes[c.class] || 'Unknown'}</p>
                            <p class="loc"></p>
                            <div class="tele-row">
                                <select id="dest-${c.id}" onchange="toggleCustom(${c.id})">
                                    <option value="">Custom coordinates...</option>
                                </select>
                                <button class="btn btn-small">Teleport</button>
                            </div>
                            <div class="tele-custom" id="custom-${c.id}" style="display:none">
                                <input type="number" id="w-${c.id}" placeholder="world" value="${c.world}">
                                <input type="number" id="x-${c.id}" placeholder="x" value="${Math.round(c.x)}">
                                <input type="number" id="y-${c.id}" placeholder="y" value="${Math.round(c.y)}">
                                <input type="number" id="z-${c.id}" placeholder="z" value="${Math.round(c.z)}">
                            </div>
                        </div>
                        <div class="char-actions">
                            <button class="btn btn-danger btn-small">Delete</button>
                        </div>
                    </div>
                ` + "`" + `).join('');
                data.characters.forEach((c, i) => {
                    const card = list.children[i];
                    card.querySelector('h3').textContent = c.name;
                    const place = c.isle ? 'Plane of Sky (' + c.isle + ')' : worldName(c.world);
                    card.querySelector('.loc').textContent = 'Last saved: ' + place + ' (' +
                        Math.round(c.x) + ', ' + Math.round(c.y) + ', ' + Math.round(c.z) + ')';
                    const select = card.querySelector('select');
                    for (const d of destinations) {
                        select.add(new Option(d.label, d.name), select.options.length - 1);
                    }
                    select.selectedIndex = 0;
                    card.querySelector('.tele-row button').onclick = () => teleportChar(c.id, c.name);
                    card.querySelector('.char-actions button').onclick = () => deleteChar(c.id, c.name);
                });
            } catch (err) {
                document.getElementById('charList').innerHTML = '<p style="color:#e94560">Failed to load characters</p>';
            }
        }

        // Destinations come from the server so the page cannot offer a place the
        // game does not have. Loaded once, before the first character list.
        let destinations = [];
        let worldNames = [];

        function worldName(w) {
            return worldNames[w] ? worldNames[w] + ' (' + w + ')' : 'world ' + w;
        }

        function toggleCustom(id) {
            const custom = document.getElementById('dest-' + id).value === '';
            document.getElementById('custom-' + id).style.display = custom ? 'flex' : 'none';
        }

        async function loadDests() {
            try {
                const r = await fetch('/api/teleport/destinations');
                const d = await r.json();
                destinations = d.destinations || [];
                worldNames = d.worlds || [];
            } catch (err) {
                destinations = [];
            }
        }

        async function teleportChar(id, name) {
            const msg = document.getElementById('message');
            const dest = document.getElementById('dest-' + id).value;
            const body = {serverid: id, dest};
            if (!dest) {
                body.world = parseInt(document.getElementById('w-' + id).value, 10) || 0;
                body.x = parseFloat(document.getElementById('x-' + id).value) || 0;
                body.y = parseFloat(document.getElementById('y-' + id).value) || 0;
                body.z = parseFloat(document.getElementById('z-' + id).value) || 0;
            }
            try {
                const r = await fetch('/api/characters/teleport', {
                    method: 'POST',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify(body)
                });
                const data = await r.json();
                if (data.success) {
                    msg.className = 'message success';
                    // Say WHICH of the two happened. "Moved" means something
                    // different for a character standing in the world than for a
                    // row that takes effect at next login, and a player who is
                    // not told will go looking for the wrong one.
                    msg.textContent = name + ' moved to ' + data.via + ' (' +
                        Math.round(data.x) + ', ' + Math.round(data.y) + ', ' +
                        Math.round(data.z) + ') world ' + data.world +
                        (data.online ? ' - in game now' : ' - takes effect at next login');
                    loadDests().then(loadCharacters);
                } else {
                    msg.className = 'message error';
                    msg.textContent = data.error || 'Teleport failed';
                }
            } catch (err) {
                msg.className = 'message error';
                msg.textContent = 'Connection error';
            }
            setTimeout(() => msg.className = '', 5000);
        }

        async function deleteChar(id, name) {
            if (!confirm('Are you sure you want to delete ' + name + '? This cannot be undone!')) return;
            const msg = document.getElementById('message');
            try {
                const response = await fetch('/api/characters/delete', {
                    method: 'POST',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify({id})
                });
                const data = await response.json();
                if (data.success) {
                    msg.className = 'message success';
                    msg.textContent = 'Character deleted';
                    loadCharacters();
                } else {
                    msg.className = 'message error';
                    msg.textContent = data.error || 'Delete failed';
                }
            } catch (err) {
                msg.className = 'message error';
                msg.textContent = 'Connection error';
            }
            setTimeout(() => msg.className = '', 3000);
        }

        document.getElementById('createForm').addEventListener('submit', async function(e) {
            e.preventDefault();
            const msg = document.getElementById('message');
            const formData = {
                name: document.getElementById('name').value,
                race: parseInt(document.getElementById('race').value),
                class: parseInt(document.getElementById('class').value),
                gender: parseInt(document.getElementById('gender').value)
            };
            try {
                const response = await fetch('/api/characters/create', {
                    method: 'POST',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify(formData)
                });
                const data = await response.json();
                if (data.success) {
                    msg.className = 'message success';
                    msg.textContent = 'Character created!';
                    document.getElementById('createForm').reset();
                    loadCharacters();
                } else {
                    msg.className = 'message error';
                    msg.textContent = data.error || 'Creation failed';
                }
            } catch (err) {
                msg.className = 'message error';
                msg.textContent = 'Connection error';
            }
            setTimeout(() => msg.className = '', 3000);
        });

        loadCharacters();
    </script>
</body>
</html>`
	w.Header().Set("Content-Type", "text/html")
	w.Write([]byte(html))
}

// handleLogout logs the user out.
func (s *AccountServer) handleLogout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("session")
	if err == nil {
		s.sessionsMu.Lock()
		delete(s.sessions, cookie.Value)
		s.sessionsMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:   "session",
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// handleAPIRegister handles JSON API registration.
func (s *AccountServer) handleAPIRegister(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.playerTerms != nil {
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]any{"success": false, "error": playerTermsInstruction, "url": playerTermsURL})
		return
	}
	if r.Method != http.MethodPost {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Method not allowed"})
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Email    string `json:"email"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Invalid request"})
		return
	}

	reply, err := s.registerAccount(s.getClientIP(r), req.Username, req.Password, req.Email, "")
	if err != nil {
		json.NewEncoder(w).Encode(map[string]any{"success": false, "error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(reply)
}

type registrationReply struct {
	Success bool   `json:"success"`
	Email   string `json:"email,omitempty"`
	Message string `json:"message,omitempty"`
}

func (s *AccountServer) registerAccount(clientIP, username, password, email, version string) (registrationReply, error) {
	if s.Mail != nil {
		if _, err := mailer.Normalize(email); err != nil {
			return registrationReply{}, err
		}
	}
	account, err := s.createAccount(clientIP, username, password, version)
	if err != nil {
		return registrationReply{}, err
	}
	reply := registrationReply{Success: true}
	if s.Mail != nil {
		masked, err := s.Mail.SetEmail(account.ID, email, clientIP)
		if err != nil {
			log.Printf("AccountServer: the new account '%s''s e-mail: %v", account.Username, err)
			reply.Message = "Account created. Set your e-mail on the account help page to request a verification link."
		} else {
			reply.Email = masked
			reply.Message = "Account created. Check your e-mail: we sent a link to " + masked + " to verify your account (check spam too)."
		}
	}
	return reply, nil
}

// handleAPILogin handles JSON API login.
func (s *AccountServer) handleAPILogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Method not allowed"})
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Invalid request"})
		return
	}

	account, err := s.accountStore.GetByUsername(req.Username)
	if err != nil {
		account = nil // counted all the same: a guess at a name is a guess
	}
	if ok, refusal := s.checkPassword(r, account, req.Username, req.Password); !ok {
		if refusal == "" {
			refusal = "Invalid username or password"
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": refusal})
		return
	}

	if account.Banned {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "This account is suspended"})
		return
	}

	// a temporary password a GM set: its owner sets their own first
	// (accountpassword.go), and no session is made with it
	if s.passwordTemporary(account.ID) {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "mustChange": true, "error": TempPasswordRefusal})
		return
	}
	s.createSession(w, r, account)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

// handleAPILogoutSessions ends the account's sessions in the game, given its
// password: a login refused with "You are already logged in." (one login at a
// time, listener.go) offers it, so a player whose other window is gone, hung
// or elsewhere can take the account over. The answer for a wrong password is
// the login page's, so it tells nothing about an account to anyone else.
func (s *AccountServer) handleAPILogoutSessions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost || s.EndSessions == nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Method not allowed"})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Invalid request"})
		return
	}
	account, err := s.accountStore.GetByUsername(req.Username)
	if err != nil {
		account = nil // counted all the same: a guess at a name is a guess
	}
	if ok, refusal := s.checkPassword(r, account, req.Username, req.Password); !ok {
		if refusal == "" {
			refusal = "Invalid username or password"
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": refusal})
		return
	}
	n := s.EndSessions(account.ID)
	log.Printf("AccountServer: '%s' logged out %d session(s) in the game from %s", account.Username, n, s.getClientIP(r))
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "ended": n})
}

// handleAPICharacters returns the user's characters.
func (s *AccountServer) handleAPICharacters(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	sess := s.getSession(r)
	if sess == nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Not logged in"})
		return
	}

	chars, err := s.charStore.GetByAccountID(sess.AccountID)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Failed to load characters"})
		return
	}

	// Convert to simple format for JSON
	charList := make([]map[string]interface{}, len(chars))
	for i, c := range chars {
		charList[i] = map[string]interface{}{
			"id":     c.ServerID,
			"name":   c.CharName,
			"level":  c.Level,
			"race":   c.Race,
			"class":  c.TClass,
			"gender": c.Sex,
			// Where they are, so a teleport has a visible before and after. The
			// stored position is the LAST SAVED one — a character who is logged
			// in right now is somewhere else, and the page says so rather than
			// presenting a stale row as current.
			"world": c.World,
			"x":     c.X,
			"y":     c.Y,
			"z":     c.Z,
			// the Plane of Sky's isle (skyisles): "Night Chain 1"
			"isle": skyisles.In(c.World, c.X, c.Y, c.Z),
		}
	}

	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "characters": charList})
}

// SetNewCharacterRules sets what a character made on the page starts with,
// as the game's own creation does (database/newchar.go).
func (s *AccountServer) SetNewCharacterRules(r database.NewCharacterRules) {
	s.charStore.SetNewCharacterRules(r)
}

// SetExtraRaces lets the page make characters of races past the game's ten by
// f's rule (main.go: handlers.NewCharRace).
func (s *AccountServer) SetExtraRaces(f func(race, class, sex int) (int64, string)) {
	s.extraRaces = f
}

// handleAPICreateCharacter creates a new character.
func (s *AccountServer) handleAPICreateCharacter(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Method not allowed"})
		return
	}

	sess := s.getSession(r)
	if sess == nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Not logged in"})
		return
	}

	var req struct {
		Name   string `json:"name"`
		Race   int    `json:"race"`
		Class  int    `json:"class"`
		Gender int    `json:"gender"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Invalid request"})
		return
	}

	// Validate name
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 3 || len(req.Name) > 15 {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Name must be 3-15 characters"})
		return
	}
	for _, c := range req.Name {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Name can only contain letters"})
			return
		}
	}

	// Validate race/class/gender
	if req.Class < 0 || req.Class > 14 {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Invalid class"})
		return
	}
	if req.Gender < 0 || req.Gender > 1 {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Invalid gender"})
		return
	}
	// a race past the game's ten only where creation takes it, in its body
	extraModel := int64(0)
	if req.Race >= 0 && req.Race <= 9 && s.extraRaces != nil { // the game's races by its own classes (CheckCreation)
		if _, why := s.extraRaces(req.Race, req.Class, req.Gender); why != "" {
			log.Printf("AccountServer: race %d class %d refused: %s", req.Race, req.Class, why)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "That race cannot be that class"})
			return
		}
	} else if req.Race < 0 || req.Race > 9 {
		why := "no such race"
		if s.extraRaces != nil {
			extraModel, why = s.extraRaces(req.Race, req.Class, req.Gender)
		}
		if why != "" {
			log.Printf("AccountServer: race %d class %d refused: %s", req.Race, req.Class, why)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Invalid race"})
			return
		}
	}

	// Check character limit (world.max_characters; a PS2 lists the 8 most
	// recently played of them, handlers/charslots.go)
	most := s.MaxCharacters
	if most <= 0 {
		most = 8
	}
	chars, _ := s.charStore.GetByAccountID(sess.AccountID)
	if len(chars) >= most {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": fmt.Sprintf("Maximum %d characters per account", most)})
		return
	}

	// Check if name exists
	exists, _ := s.charStore.NameExists(req.Name)
	if exists {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Name already taken"})
		return
	}

	// Get model ID for race (male models as default for web API)
	modelIDs := map[int]int64{
		0: 1893243078,  // Human male
		1: -657100808,  // Elf male
		2: 2128125354,  // Dark Elf male
		3: -1449366763, // Gnome male
		4: -1436875705, // Dwarf male
		5: 1282385202,  // Troll male
		6: 1640644319,  // Barbarian male
		7: -1545912350, // Halfling male
		8: 839650119,   // Erudite male
		9: -2071956336, // Ogre male
	}

	if extraModel != 0 {
		modelIDs[req.Race] = extraModel
	}

	if why := content.NewCharLocked(int64(sess.AccountID), req.Race, req.Class); why != "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "That race or class is not open on this server yet"})
		return
	}

	record := &database.CharacterRecord{
		AccountID:    sess.AccountID,
		CharName:     req.Name,
		Level:        1,
		Race:         req.Race,
		TClass:       req.Class,
		Sex:          req.Gender,
		ModelID:      modelIDs[req.Race],
		HairColor:    2, // Default appearance values
		HairLength:   2,
		HairStyle:    3,
		FaceOption:   2,
		CurrentHP:    100,
		CurrentPower: 100,
		Breath:       255,
		Speed:        8.0,
		// the create screen's 20 training points, none spent: the page has
		// no stat page, so they wait in the game's trainer (entity's
		// CreationTrainingPoints); none at all before
		UnusedTP: 20,
		TotalTP:  20,
	}

	// at the start level, in its home city (a human in the east's) with its
	// class's first abilities, or all its class's spells when the server
	// gives them (database/newchar.go)
	spells, err := s.charStore.CreateNew(record)
	if err != nil && record.ServerID == 0 {
		log.Printf("AccountServer: failed to create character: %v", err)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Failed to create character"})
		return
	}
	if record.ServerID != 0 && record.Tunar > 0 {
		economy.StartedPurse(record.ServerID, record.CharName, record.Tunar) // counted as made
	}
	if err != nil {
		log.Printf("AccountServer: %v", err)
	}

	log.Printf("AccountServer: character '%s' created for account %d (level %d, %d spells)", req.Name, sess.AccountID, record.Level, spells)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

// handleAPIDeleteCharacter deletes a character.
func (s *AccountServer) handleAPIDeleteCharacter(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Method not allowed"})
		return
	}

	sess := s.getSession(r)
	if sess == nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Not logged in"})
		return
	}

	var req struct {
		ID int `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Invalid request"})
		return
	}

	// Verify the character belongs to this account
	char, err := s.charStore.GetByServerID(uint32(req.ID))
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Character not found"})
		return
	}
	if char.AccountID != sess.AccountID {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Not your character"})
		return
	}
	if s.InWorld != nil && s.InWorld(uint32(req.ID)) {
		log.Printf("AccountServer: delete of '%s' (ServerID=%d) by account %d refused: still in the world", char.CharName, req.ID, sess.AccountID)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false,
			"error": char.CharName + " is still in the world. Log out of the game first, then delete it."})
		return
	}

	if err := s.charStore.Delete(uint32(req.ID)); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "Failed to delete character"})
		return
	}

	log.Printf("AccountServer: character '%s' (ServerID=%d) deleted by account %d", char.CharName, req.ID, sess.AccountID)
	if s.Deleted != nil {
		s.Deleted(uint32(req.ID))
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

// createAccount creates a new account with validation.
func (s *AccountServer) createAccount(clientIP, username, password, version string) (*database.AccountRecord, error) {
	username = strings.TrimSpace(username)
	if len(username) < 3 || len(username) > 16 {
		return nil, fmt.Errorf("username must be 3-16 characters")
	}
	for _, c := range username {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return nil, fmt.Errorf("username can only contain letters, numbers, and underscores")
		}
	}
	if len(password) < 4 {
		return nil, fmt.Errorf("password must be at least 4 characters")
	}
	if len(password) > auth.MaxPasswordLen {
		return nil, fmt.Errorf("password must be at most %d characters, all the game's login can carry", auth.MaxPasswordLen)
	}

	s.createdIPsMu.Lock()
	if s.createdIPs[clientIP] {
		s.createdIPsMu.Unlock()
		return nil, fmt.Errorf("account already created from this IP address")
	}
	s.createdIPs[clientIP] = true
	s.createdIPsMu.Unlock()
	created := false
	defer func() {
		if !created {
			s.createdIPsMu.Lock()
			delete(s.createdIPs, clientIP)
			s.createdIPsMu.Unlock()
		}
	}()

	_, err := s.accountStore.GetByUsername(username)
	if err == nil {
		return nil, fmt.Errorf("username already taken")
	}
	if !errors.Is(err, database.ErrAccountNotFound) {
		log.Printf("AccountServer: cannot check account availability: %v", err)
		return nil, fmt.Errorf("could not check account availability")
	}

	hash, err := auth.HashPassword(password, s.bcryptCost)
	if err != nil {
		log.Printf("AccountServer: failed to hash password for '%s': %v", username, err)
		return nil, fmt.Errorf("failed to create account")
	}

	var account *database.AccountRecord
	if version == "" {
		account, err = s.accountStore.Create(username, hash)
	} else {
		account, err = s.accountStore.CreateWithPlayerTerms(username, hash, version)
	}
	if err != nil {
		log.Printf("AccountServer: failed to create account '%s': %v", username, err)
		return nil, fmt.Errorf("failed to create account")
	}
	created = true

	log.Printf("AccountServer: account '%s' created from IP %s", username, clientIP)
	return account, nil
}
