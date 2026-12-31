package handlers

import (
	"fmt"
	"log"
	"net"
	"sync"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// GameServerEndpoint is the endpoint ID for the game server.
// When client connects to this endpoint, they've selected a server.
const GameServerEndpoint = 0xB991

// AuthHandler handles authentication-related messages.
type AuthHandler struct {
	serverHandler    *ServerHandler
	characterHandler *CharacterHandler
	accountStore     *database.SQLiteAccountStore

	// Track IPs that have received the server list
	// Key: IP string, Value: time when server list was sent
	serverListSent   map[string]time.Time
	serverListSentMu sync.RWMutex

	// Track IPs that have received the character list (shared across sessions)
	// Key: IP string, Value: time when char list was sent
	charListSent   map[string]time.Time
	charListSentMu sync.RWMutex

	// loginTickets, when set, requires that a username have completed a TCP
	// login before the UDP handshake will accept it. Nil disables the check.
	loginTickets *auth.TicketStore
	// passwords, when set, checks the password a handshake's token carries
	// for a username with no ticket (SetPasswordChecker).
	passwords PasswordChecker
	// emailRefused, when set, refuses an account that may not play for want
	// of a verified e-mail (SetEmailRefusal).
	emailRefused       func(accountID int) bool
	playerTermsAllowed func(int) bool
	gmOnly             func(accountID int) bool // gmonly.go: nil, anyone may play
	suspended          func(accountID int) bool // a GM's suspension (suspend.go)
}

// SetEmailRefusal has the handshake refuse an account f names, by ticket or
// by password alike (a ticket from a Station login made before
// mail.require_after, a shard's sign-in by password), as a bad login: CLIENT's
// server list then offers STATION's login, which shows the reason.
func (h *AuthHandler) SetEmailRefusal(f func(accountID int) bool) {
	h.emailRefused = f
}

// PasswordChecker checks a password the UDP handshake's token carried as the
// auth port checks one (tcp.AuthServer.CheckUDPPassword): the account and ""
// when it signs in, else why not ("address": another account plays from the
// client's address).
type PasswordChecker interface {
	CheckUDPPassword(username, password string, from *net.UDPAddr) (int, string)
}

// TokenChecker is a PasswordChecker that also takes the login tokens an HTTPS
// login is given (auth.IsLoginToken, tcp.AuthServer.CheckUDPToken), answering as
// CheckUDPPassword does.
type TokenChecker interface {
	CheckUDPToken(username string, token []byte, from *net.UDPAddr) (int, string)
}

// SetPasswordChecker lets a username with no login ticket sign in by the
// password its handshake token carries: a client back at the server list
// after a lost connection or a restart, its Station login older than the
// ticket (auth.ticket_ttl) or made before the restart.
func (h *AuthHandler) SetPasswordChecker(c PasswordChecker) {
	h.passwords = c
}

// SetLoginTickets requires a completed TCP login for each username seen in the
// UDP handshake.
//
// This closes a bypass rather than adding a feature. Authenticate and
// Authenticate2 read the username out of the packet and look the account up, so
// without this a client that never contacted the auth server could name any
// account -- which would make the auth server's password check pointless.
func (h *AuthHandler) SetLoginTickets(t *auth.TicketStore) {
	h.loginTickets = t
}

// resolveAccount looks up the account for an authenticated username.
//
// When the ticket check is enabled the account already exists -- the TCP login
// created it if needed -- so this is a plain lookup and no credential-less row
// can be produced here. With the check disabled it falls back to the old
// get-or-create so an operator who deliberately turned it off keeps the
// previous behaviour.
func (h *AuthHandler) resolveAccount(username string, ticketID int) (*database.AccountRecord, error) {
	if h.loginTickets == nil {
		return h.accountStore.GetOrCreate(username, "")
	}
	account, err := h.accountStore.GetByUsername(username)
	if err != nil {
		return nil, err
	}
	if account.ID != ticketID || account.Banned {
		return nil, fmt.Errorf("account %d no longer eligible for ticket %d", account.ID, ticketID)
	}
	return account, nil
}

// authorizeUsername reports whether a username seen in the UDP handshake may
// sign in, and its account ID. Always by the password its token carries
// (loginTail): a recent login's ticket with that same password answers at once,
// else it is checked as the auth port checks one (SetPasswordChecker). A ticket
// never answers without the password, or a username alone would do for ttl after
// the account's real login. A refusal is told to the client as CLIENT shows one,
// Disconnect(3) "Bad Login/Password" (its server list then offers STATION's
// login), or 8 "You have logged in from another location." for another
// account playing from the address; it used to be told nothing, and the
// client waited on "Connecting..." for good.
func (h *AuthHandler) authorizeUsername(sess *session.Session, stage, username string, token []byte) (int, bool) {
	accountID, ok := h.authorizeLogin(sess, stage, username, token)
	// a suspension holds on the game server alone: the login connection's list ("Authenticate") is still sent,
	// so the account can play another server (the account pages' login service has no suspensions)
	if ok && stage != "Authenticate" && refuseSuspended(sess, h.suspended, accountID) {
		return 0, false
	}
	if ok && h.playerTermsAllowed != nil && !h.playerTermsAllowed(accountID) {
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return 0, false
	}
	if ok && accountID > 0 && h.emailRefused != nil && h.emailRefused(accountID) {
		log.Printf("%s: REJECTED username %q (ID %d) -- no verified e-mail; told the client (0x%04X)",
			stage, username, accountID, uint16(protocol.OpcodeBadLoginPassword))
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return 0, false
	}
	return accountID, ok
}

// authorizeLogin is authorizeUsername before the e-mail requirement.
func (h *AuthHandler) authorizeLogin(sess *session.Session, stage, username string, token []byte) (int, bool) {
	if h.loginTickets == nil {
		return 0, true // check disabled
	}
	if auth.IsLoginToken(token) {
		return h.authorizeToken(sess, stage, username, token)
	}
	pw, hasPassword := auth.PasswordFromUDPToken(token)
	if hasPassword {
		if credential, ok := h.loginTickets.ValidFor(username, pw); ok && h.accountStore != nil {
			account, err := h.resolveAccount(username, credential.AccountID)
			if err == nil && account.PasswordHash == credential.PasswordHash {
				return account.ID, true
			}
		}
	}
	why, op := "no password in its token", protocol.OpcodeBadLoginPassword
	if hasPassword && h.passwords != nil {
		accountID, refusal := h.passwords.CheckUDPPassword(username, pw, sess.RemoteAddr())
		if refusal == "" {
			log.Printf("%s: '%s' (ID %d) signed in by its token's password: no login ticket "+
				"(a shard whose logins are another's, a restart since its Station login, or the login older than auth.ticket_ttl)", stage, username, accountID)
			return accountID, true
		}
		why = "its token's password refused (" + refusal + ")"
		if refusal == "address" {
			op = protocol.OpcodeForceDisconnect
		}
	}
	log.Printf("%s: REJECTED username %q -- %s; told the client (0x%04X)", stage, username, why, uint16(op))
	SendDisconnect(sess, op)
	return 0, false
}

// authorizeToken is authorizeLogin for a login token.
func (h *AuthHandler) authorizeToken(sess *session.Session, stage, username string, token []byte) (int, bool) {
	accountID, refusal := 0, "no login tokens here"
	if c, ok := h.passwords.(TokenChecker); ok {
		accountID, refusal = c.CheckUDPToken(username, token, sess.RemoteAddr())
	}
	if refusal == "" {
		return accountID, true
	}
	op := protocol.OpcodeBadLoginPassword
	if refusal == "address" {
		op = protocol.OpcodeForceDisconnect
	}
	log.Printf("%s: REJECTED username %q -- its login token refused (%s); told the client (0x%04X)", stage, username, refusal, uint16(op))
	SendDisconnect(sess, op)
	return 0, false
}

// loginTail reads the tail Authenticate (0x0904) and Authenticate2 (0x0001)
// share after the version: "EQOA" and the name, each a u32 count and its
// bytes, a byte 1, then the 32-byte token (STATION's, eqoa-rust-client-
// vanilla's session.rs). The name is its printable bytes, as before; the
// token is nil when the message ends short of it.
func loginTail(data []byte) (username string, token []byte) {
	for i := 0; i+4 <= len(data); i++ {
		if data[i] != 'E' || data[i+1] != 'Q' || data[i+2] != 'O' || data[i+3] != 'A' {
			continue
		}
		nameStart := i + 8 // EQOA (4) + the name's count (4)
		if nameStart >= len(data) {
			return "", nil
		}
		nameEnd := nameStart
		for nameEnd < len(data) && data[nameEnd] != 0 && data[nameEnd] >= 32 && data[nameEnd] < 127 {
			nameEnd++
		}
		username = string(data[nameStart:nameEnd])
		if at := nameEnd + 1; at+auth.UDPTokenSize <= len(data) {
			token = data[at : at+auth.UDPTokenSize]
		}
		return username, token
	}
	return "", nil
}

// NewAuthHandler creates a new auth handler.
// Deprecated: Use NewAuthHandlerFull instead.
func NewAuthHandler(serverHandler *ServerHandler) *AuthHandler {
	return &AuthHandler{
		serverHandler:    serverHandler,
		characterHandler: nil,
		accountStore:     nil,
		serverListSent:   make(map[string]time.Time),
		charListSent:     make(map[string]time.Time),
	}
}

// NewAuthHandlerWithCharHandler creates a new auth handler with an existing character handler.
// Deprecated: Use NewAuthHandlerFull instead.
func NewAuthHandlerWithCharHandler(serverHandler *ServerHandler, charHandler *CharacterHandler) *AuthHandler {
	return &AuthHandler{
		serverHandler:    serverHandler,
		characterHandler: charHandler,
		accountStore:     nil,
		serverListSent:   make(map[string]time.Time),
		charListSent:     make(map[string]time.Time),
	}
}

// NewAuthHandlerFull creates a new auth handler with all dependencies.
func NewAuthHandlerFull(serverHandler *ServerHandler, charHandler *CharacterHandler, accountStore *database.SQLiteAccountStore) *AuthHandler {
	return &AuthHandler{
		serverHandler:    serverHandler,
		characterHandler: charHandler,
		accountStore:     accountStore,
		serverListSent:   make(map[string]time.Time),
		charListSent:     make(map[string]time.Time),
	}
}

// RegisterHandlers registers auth handlers with the registry.
func (h *AuthHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeDiscVersion, h.HandleDiscVersion)
	r.Register(protocol.OpcodeAuthenticate, h.HandleAuthenticate)
	r.Register(protocol.OpcodeAuthenticate2, h.HandleAuthenticate2)
}

// HandleDiscVersion handles disc/client version verification.
// Only responds once per session - subsequent DiscVersion messages are ignored
// since the client sends DiscVersion with every packet.
func (h *AuthHandler) HandleDiscVersion(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	// Kept on the session whenever it comes: it names the world table the
	// client loads from (LoadableWorld), and S2 says 0x13 only on its world
	// session.
	if len(data) >= 1 {
		sess.SetDiscVersion(data[0])
	}

	// Only respond to DiscVersion if we haven't already (session is still connecting)
	// The client sends DiscVersion with every packet, so we must not flood responses
	if sess.State() != session.StateConnecting {
		return nil // Already responded, just ignore
	}

	if len(data) < 1 {
		log.Printf("DiscVersion: empty data from %s", sess.RemoteAddr())
		return nil
	}

	reader := buffer.NewReader(data)
	version, _ := reader.ReadByte()

	log.Printf("DiscVersion: client version 0x%02X from %s (first response)", version, sess.RemoteAddr())

	// Determine response based on version
	var responseVersion byte
	switch version {
	case protocol.GameVersionEQOAFrontiers:
		responseVersion = protocol.GameVersionEQOAFrontiers
	case protocol.GameVersionEQOAVanilla:
		responseVersion = protocol.GameVersionEQOAVanilla
	case protocol.GameVersionSandstormS2:
		// Answer with the DISC version, not an echo. 19 is a patched-client
		// marker S2 writes on the OUTGOING path (it rewrote `li $v0,18` at
		// CLIENT 0x00BC1EC8); the disc underneath is still Frontiers. Across all
		// five the reference server captures the server answers 0x12 to all 20 DiscVersion
		// messages and 0x13 never appears in either direction, so 0x12 is the
		// only reply with evidence behind it. Echoing 0x13 was tried and the
		// client still refused with string 719.
		responseVersion = protocol.GameVersionEQOAVanilla
	default:
		log.Printf("DiscVersion: UNKNOWN client version 0x%02X from %s — replying "+
			"Unknown, which makes the client report \"We are updating the game\"",
			version, sess.RemoteAddr())
		responseVersion = protocol.GameVersionUnknown
	}

	// Send version response - eqoa.live uses opcode 0x0000 with version as uint32 LE
	response := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeDiscVersion)
	writer := buffer.NewWriter(response.Span())
	writer.WriteUint16(uint16(protocol.OpcodeDiscVersion)) // Opcode in data (C# reference format)
	writer.WriteUint32(uint32(responseVersion))            // Version as 4-byte uint32 LE (not just 1 byte)
	response.SetSize(writer.Position())

	sess.Queue().AddWithSequence(response)

	return nil
}

// HandleAuthenticate handles the main authentication request.
func (h *AuthHandler) HandleAuthenticate(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 4 {
		log.Printf("Authenticate: insufficient data from %s", sess.RemoteAddr())
		return nil
	}

	reader := buffer.NewReader(data)

	// Parse authentication data based on captured packet format:
	// Offset 0-3: unknown
	// Offset 4-7: unknown
	// Offset 8-11: "EQOA"
	// Offset 12-15: username length (7-bit encoded?)
	// Offset 16+: username + encrypted password

	log.Printf("Authenticate: received %d bytes from %s", len(data), sess.RemoteAddr())
	username, token := loginTail(data)

	// Also try to read game version
	gameVersion, _ := reader.ReadByte()

	// Get client IP (without port) for tracking
	clientIP := sess.RemoteAddr().IP.String()

	// Check if this client already received the server list
	h.serverListSentMu.RLock()
	serverListTime, hasSeenServerList := h.serverListSent[clientIP]
	h.serverListSentMu.RUnlock()

	// If server list was sent more than 5 minutes ago, treat as expired
	if hasSeenServerList && time.Since(serverListTime) > 5*time.Minute {
		hasSeenServerList = false
	}

	// If this is a brand new session (state=0), don't trust the IP-based hasSeenServerList flag
	// because it might be from a different account's previous session
	if sess.State() == session.StateConnecting && hasSeenServerList {
		log.Printf("Authenticate: new session but hasSeenServerList=true from IP tracking, clearing flag")
		h.serverListSentMu.Lock()
		delete(h.serverListSent, clientIP)
		h.serverListSentMu.Unlock()
		hasSeenServerList = false
	}

	log.Printf("Authenticate: game version=0x%02X, username='%s', serverEndpoint=0x%04X, state=%d, hasSeenServerList=%v",
		gameVersion, username, sess.ServerEndpoint(), sess.State(), hasSeenServerList)

	// Bind the session to its account -- but only if this username actually
	// logged in on the auth port. GetOrCreate used to run unconditionally with
	// an empty password, which both bypassed authentication and created
	// credential-less accounts.
	if username == "" && h.loginTickets != nil && sess.AccountID() == 0 {
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return nil
	}
	if username != "" && h.accountStore != nil && sess.AccountID() == 0 {
		ticketID, ok := h.authorizeUsername(sess, "Authenticate", username, token)
		if !ok {
			return nil
		}
		account, err := h.resolveAccount(username, ticketID)
		if err != nil {
			log.Printf("Authenticate: failed to resolve account for '%s': %v", username, err)
			SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
			return nil
		}

		if gmOnlyRefused(h.gmOnly, sess, "Authenticate", account.ID) {
			return nil
		}
		sess.SetAccountID(account.ID)
		log.Printf("Authenticate: account '%s' (ID=%d) logged in", username, account.ID)
	}

	// Queue acknowledgment
	sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)

	// Determine connection type based on ENDPOINT primarily.
	// - 0xFFFE = Login server → send server list
	// - 0xB991 = Game server → send character list
	// - hasSeenServerList = Client already got server list, now connecting to game server
	//
	// Check if character list was already sent for this IP (shared across sessions)
	h.charListSentMu.RLock()
	charListTime, hasCharList := h.charListSent[clientIP]
	h.charListSentMu.RUnlock()
	if hasCharList && time.Since(charListTime) > 5*time.Minute {
		hasCharList = false
	}

	// If this is a brand new session (state=0), clear the hasCharList flag too
	// because it might be from a previous login attempt
	if sess.State() == session.StateConnecting && hasCharList {
		log.Printf("Authenticate: new session but hasCharList=true from IP tracking, clearing flag")
		h.charListSentMu.Lock()
		delete(h.charListSent, clientIP)
		h.charListSentMu.Unlock()
		hasCharList = false
	}

	// Note: Removed "client returned to server select" reset logic.
	// It was causing race conditions where server list was sent during character select flow.
	// If user needs to go back to server select, they should restart the client.

	// HandleAuthenticate (opcode 0x0904) only handles login server (0xFFFE) for server list.
	// Character select flow is handled by HandleAuthenticate2 (opcode 0x01) on game server (0xB991).
	// If we've seen the server list and client sends 0x0904 again, just ACK - don't interfere
	// with the character select flow happening on the game server session.
	if hasSeenServerList || hasCharList {
		log.Printf("Authenticate: already in character select flow (seenList=%v, hasCharList=%v), just ACKing",
			hasSeenServerList, hasCharList)
		return nil
	}

	// Only handle login server connection - send server list
	if sess.ServerEndpoint() == GameServerEndpoint {
		log.Printf("Authenticate: unexpected 0x0904 on game server endpoint, just ACKing")
		return nil
	}

	{
		// Login server connection (endpoint 0xFFFE) - send server list
		// But don't re-send if we already sent it
		if sess.State() >= session.StateAuthenticated {
			log.Printf("Authenticate: already sent server list, just ACKing")
			return nil
		}

		log.Printf("Authenticate: login server connection, sending server list")

		// Set session state
		sess.SetState(session.StateAuthenticated)

		if h.serverHandler != nil {
			h.serverHandler.SendServerList(sess)

			// Track that this IP has received the server list
			h.serverListSentMu.Lock()
			h.serverListSent[clientIP] = time.Now()
			h.serverListSentMu.Unlock()
		}
	}

	return nil
}

// HandleAuthenticate2 handles secondary authentication (game server connection).
// The client sends opcode 0x01 when connecting to the game server after selecting
// a server from the server list (vs 0x0904 for initial login server auth).
func (h *AuthHandler) HandleAuthenticate2(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	log.Printf("Authenticate2: received %d bytes from %s (game server auth)", len(data), sess.RemoteAddr())
	username, token := loginTail(data)

	// Get or create account for this user (important for new sessions)
	log.Printf("Authenticate2: checking account lookup - username='%s', accountStore=%v, currentAccountID=%d",
		username, h.accountStore != nil, sess.AccountID())
	if username == "" && h.loginTickets != nil && sess.AccountID() == 0 {
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return nil
	}
	if username != "" && h.accountStore != nil && sess.AccountID() == 0 {
		ticketID, ok := h.authorizeUsername(sess, "Authenticate2", username, token)
		if !ok {
			return nil
		}
		account, err := h.resolveAccount(username, ticketID)
		if err != nil {
			log.Printf("Authenticate2: failed to resolve account for '%s': %v", username, err)
			SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
			return nil
		}

		if gmOnlyRefused(h.gmOnly, sess, "Authenticate2", account.ID) {
			return nil
		}
		sess.SetAccountID(account.ID)
		log.Printf("Authenticate2: *** account '%s' (ID=%d) set on session ***", username, account.ID)
	} else if sess.AccountID() > 0 {
		log.Printf("Authenticate2: session already has accountID=%d, not overwriting", sess.AccountID())
	}

	// Queue acknowledgment
	sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)

	// Get client IP for tracking
	clientIP := sess.RemoteAddr().IP.String()

	// Check if character list was already sent for this IP (shared across sessions)
	h.charListSentMu.RLock()
	charListTime, hasCharList := h.charListSent[clientIP]
	h.charListSentMu.RUnlock()
	if hasCharList && time.Since(charListTime) > 5*time.Minute {
		hasCharList = false
	}

	// If this is a brand new session (state=0), clear the hasCharList flag
	// because it might be from a previous login attempt
	if sess.State() == session.StateConnecting && hasCharList {
		log.Printf("Authenticate2: new session but hasCharList=true from IP tracking, clearing flag")
		h.charListSentMu.Lock()
		delete(h.charListSent, clientIP)
		h.charListSentMu.Unlock()
		hasCharList = false
	}

	// Only skip if we ACTUALLY sent the character list (IP-based tracking)
	if hasCharList {
		log.Printf("Authenticate2: character list already sent, just ACKing")
		return nil
	}

	log.Printf("Authenticate2: sending initial contact (Camera1)")

	// Reset and update state to character select
	sess.SetState(session.StateCharacterSelect)

	// Camera1 (0x07D1) carries int32 -1, NOT 3. Verified in every the reference server
	// capture — `Camera1 payload=4  ff ff ff ff` — on the pre-promotion session
	// as well as the promoted one. The old 0x03 came from a doc line that
	// CLAUDE.md and the memory notes both record as wrong; SendMemoryDump was
	// corrected in 2026-08-03 but these two character-select senders were not.
	// Note: eqoa.live only sends Camera1, never Camera2 (0x07F5)
	msg1 := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeExpansionFlags)
	writer1 := buffer.NewWriter(msg1.Span())
	writer1.WriteUint16(uint16(protocol.OpcodeExpansionFlags))
	writer1.WriteInt32(-1)
	msg1.SetSize(writer1.Position())
	sess.Queue().AddWithSequence(msg1)

	log.Printf("Authenticate2: Camera1 queued with sequence %d", msg1.Sequence)

	// The character list goes out on THIS session — still client-initiated, on
	// the client's own instance, with no sessionID in the header. Verified
	// against pcaps/ps2_sandstorm.pcap: Camera1 at t=1.121998s and
	// CharacterSelect at t=1.141304s both carry flags=ClientInit|HasInstance on
	// instance 0x000267A3, only 19ms apart — the server does not wait for an
	// ACK between them, and it does not promote first.
	//
	// Promotion to a master session now happens in HandleSelectedChar, once a
	// character has actually been picked (the reference server does it at t=4.61s). The
	// old code promoted here, which told the PS2 "server-initiated, new
	// instance, here is your session ID" while it was still sitting in
	// character select; it bounced back to the station screen ~3s later.
	if h.characterHandler != nil {
		// NOT sent: ServerLoginResponse (0x0728). The reference server never sends it —
		// zero occurrences across all three PS2 captures — and sending it here
		// pushed CharacterSelect from seq 3 to seq 4, which is the only
		// remaining difference between our character-select packet and a
		// working server's.
		h.characterHandler.SendCharacterSelectEQOA(sess)
		h.characterHandler.SendTime(sess)

		// Mark character list as sent for this IP
		h.charListSentMu.Lock()
		h.charListSent[clientIP] = time.Now()
		h.charListSentMu.Unlock()
	}

	return nil
}

// SendBadPassword sends a bad password response.
func (h *AuthHandler) SendBadPassword(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeBadLoginPassword)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeBadLoginPassword)) // Opcode in data
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// SendNotSubscribed sends a subscription error.
func (h *AuthHandler) SendNotSubscribed(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeNotSubscribed)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeNotSubscribed)) // Opcode in data
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// SendWorldUnavailable sends a world unavailable error.
func (h *AuthHandler) SendWorldUnavailable(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeWorldUnavailable)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeWorldUnavailable)) // Opcode in data
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// SendDisconnect sends a disconnect message.
func (h *AuthHandler) SendDisconnect(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeDisconnectClient)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeDisconnectClient)) // Opcode in data
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
	sess.SetPendingTermination(true)
}
