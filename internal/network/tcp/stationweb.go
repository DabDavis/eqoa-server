package tcp

// The Station login over HTTPS: /api/station on the account server, for a client
// that speaks it (the web server in front of it holds the certificate). GET
// answers the Server Hello; POST takes Station messages, framed as on the auth
// port, answers them as that port does and returns the last one's reply. Two
// messages in one body are an exchange: an account update (0x40) comes after its
// login. The auth port itself is unchanged.
//
// One message is this route's alone, MsgTokenRequest: a name and a password for
// a login token (auth/logintoken.go), which the client's UDP handshake then
// carries. A client asks for one before each connection it opens, naming the
// port it is about to connect to.

import (
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/database"
)

const (
	// MsgTokenRequest: [4:36] the name, [36:68] the password as the login
	// request has it, [68:72] the UDP port, after the length and the type.
	MsgTokenRequest = 0x1001
	// MsgTokenReply: [4:8] 0, 1 (the login refused) or 2 (none now: ask again
	// later), [8:12] the token's life in seconds, [12:44] the token, [44:108]
	// why not, as text.
	MsgTokenReply = 0x1002

	tokenRequestSize = 80
	tokenReplySize   = 116

	// stationWebMost is the longest body: a login and the longest form.
	stationWebMost = 1024

	tokenRefused = 1
	tokenLater   = 2
)

// loginTokenState is the auth server's login tokens.
type loginTokenState struct {
	tokenDB   *database.SQLiteDB // this server's own: those used here, and those given
	tokenGive bool               // whether this process gives them: the accounts' own
	tokenFind func(hash []byte) (database.LoginToken, error)
	tokenPort int // the UDP port a token must be for
	tokenNow  func() time.Time
}

// SetLoginTokens has the UDP handshake take login tokens for port, found by find
// (the accounts' database); db is this server's own. give: this process owns the
// accounts, and gives tokens out.
func (s *AuthServer) SetLoginTokens(db *database.SQLiteDB, find func(hash []byte) (database.LoginToken, error), port int, give bool) {
	s.tokenDB, s.tokenFind, s.tokenPort, s.tokenGive = db, find, port, give
}

func (s *AuthServer) tokenClock() time.Time {
	if s.tokenNow != nil {
		return s.tokenNow()
	}
	return time.Now()
}

// StationWeb serves /api/station for a client at clientIP.
func (s *AuthServer) StationWeb(w http.ResponseWriter, r *http.Request, clientIP string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	switch r.Method {
	case http.MethodGet:
		h.Set("Content-Type", "application/octet-stream")
		w.Write(buildHello())
		return
	case http.MethodPost:
	default:
		h.Set("Allow", "GET, POST")
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
		return
	}
	// no page of a browser's sends this type without asking first
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		http.Error(w, "a Station message is application/octet-stream", http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, stationWebMost))
	if err != nil {
		http.Error(w, "too long, or cut short", http.StatusBadRequest)
		return
	}
	ip := net.ParseIP(clientIP)
	who := func() (net.IP, bool) { return ip, false }
	var reply []byte
	loggedIn, n := 0, 0
	for len(body) > 0 {
		if n++; n > 2 || len(body) < 8 {
			http.Error(w, "not a Station message", http.StatusBadRequest)
			return
		}
		length := binary.BigEndian.Uint32(body[:4])
		if length < 8 || uint64(length) > uint64(len(body)) {
			http.Error(w, "not a Station message", http.StatusBadRequest)
			return
		}
		opcode, payload := binary.BigEndian.Uint32(body[4:8]), body[8:length]
		body = body[length:]
		known := true
		if opcode == MsgTokenRequest {
			reply = s.handleTokenRequest(payload, ip)
		} else {
			reply, known = s.answer(opcode, payload, who, &loggedIn)
		}
		if !known || reply == nil {
			log.Printf("Auth: message 0x%08X (%d bytes) over HTTPS from %v not answered", opcode, length, ip)
			http.Error(w, "not a Station message this server answers", http.StatusBadRequest)
			return
		}
	}
	if reply == nil {
		http.Error(w, "no Station message", http.StatusBadRequest)
		return
	}
	h.Set("Content-Type", "application/octet-stream")
	w.Write(reply)
}

func buildTokenReply(token []byte, code uint32, why string) []byte {
	b := make([]byte, tokenReplySize)
	binary.BigEndian.PutUint32(b[0:4], tokenReplySize)
	binary.BigEndian.PutUint32(b[4:8], MsgTokenReply)
	if token == nil {
		binary.BigEndian.PutUint32(b[12:16], code)
		copy(b[52:115], why)
		return b
	}
	binary.BigEndian.PutUint32(b[16:20], uint32(auth.LoginTokenTTL/time.Second))
	copy(b[20:52], token)
	return b
}

// handleTokenRequest gives a login token for a name and its password, checked and
// counted as every login is. An account in the game already is given one: it is
// the player coming back (CheckUDPPassword).
func (s *AuthServer) handleTokenRequest(payload []byte, ip net.IP) []byte {
	if len(payload) < tokenRequestSize-8 || !s.tokenGive || s.tokenDB == nil || s.store == nil {
		return nil
	}
	username := extractString(payload[4:36])
	port := binary.BigEndian.Uint32(payload[68:72])
	password, err := decryptPassword(payload[36:68])
	if username == "" || err != nil || port == 0 || port > 65535 {
		return buildTokenReply(nil, tokenRefused, badLogin)
	}
	addr := ""
	if ip != nil && !inPrefixes(ip, s.limitExempt) {
		addr = ip.String()
	}
	tooMany := func(wait time.Duration) []byte {
		log.Printf("Auth: no login token for '%s' from %v: too many failed logins", username, ip)
		return buildTokenReply(nil, tokenLater, fmt.Sprintf(tooManyLogins, auth.RetryMinutes(wait)))
	}
	// a login's ticket answers first, counted by the address alone: others'
	// guesses at the name keep no one out who has signed in already
	if s.limiter != nil {
		if wait := s.limiter.Begin(addr, ""); wait > 0 {
			return tooMany(wait)
		}
	}
	credential, ok := s.ticketed(username, password)
	if s.limiter != nil {
		s.limiter.Succeed(addr, "")
		if !ok { // counted again, with the name
			if wait := s.limiter.Begin(addr, username); wait > 0 {
				s.limiter.Begin(addr, "") // still a guess at the ticket: the address keeps it
				return tooMany(wait)
			}
		}
	}
	checked := false
	if !ok {
		release := func() {}
		if s.limiter != nil {
			var free bool
			if release, free = s.limiter.Slot(10 * time.Second); !free {
				return buildTokenReply(nil, tokenLater, serverBusy)
			}
		}
		credential, ok, _ = s.checkPassword(username, password, false)
		release()
		if !ok {
			return buildTokenReply(nil, tokenRefused, badLogin)
		}
		if s.limiter != nil {
			s.limiter.Succeed(addr, username)
		}
		checked = true
	}
	id := credential.AccountID
	if s.cfg.Auth.RequirePlayerTerms && (s.PlayerTermsAllowed == nil || !s.PlayerTermsAllowed(id)) {
		return buildTokenReply(nil, tokenRefused, badLogin)
	}
	if s.emailRefused != nil && s.emailRefused(id) {
		return buildTokenReply(nil, tokenRefused, badLogin)
	}
	if checked && s.tickets != nil {
		s.tickets.Grant(username, password, credential) // the next connection's token needs no check
	}
	token, now := auth.NewLoginToken(), s.tokenClock()
	if err := s.tokenDB.AddLoginToken(auth.LoginTokenHash(token), database.LoginToken{AccountID: id, Port: int(port),
		Cred: database.CredentialHash(credential.PasswordHash), Expires: now.Add(auth.LoginTokenTTL)}, now); err != nil {
		log.Printf("Auth: no login token for '%s' (ID: %d): %v", username, id, err)
		return buildTokenReply(nil, tokenLater, serverBusy)
	}
	log.Printf("Auth: login token for '%s' (ID: %d) from %v, for port %d", username, id, ip, port)
	return buildTokenReply(token, 0, "")
}

// ticketed is a login of the last minutes with this same password (its ticket),
// which spares the token a second password check.
func (s *AuthServer) ticketed(username, password string) (auth.LoginCredential, bool) {
	if s.tickets == nil {
		return auth.LoginCredential{}, false
	}
	c, ok := s.tickets.ValidFor(username, password)
	if !ok {
		return auth.LoginCredential{}, false
	}
	account, err := s.store.GetByUsername(username)
	if err != nil || account.Banned || account.ID != c.AccountID || account.PasswordHash != c.PasswordHash {
		return auth.LoginCredential{}, false
	}
	return c, true
}

// CheckUDPToken checks a login token the UDP handshake carried, answering as
// CheckUDPPassword does: kept, in time, for this server's port and this name's
// account as it stands now, and not shown before by another client. A token
// refused counts against the address alone, never the name.
func (s *AuthServer) CheckUDPToken(username string, token []byte, from *net.UDPAddr) (int, string) {
	if s.store == nil || s.tokenDB == nil || s.tokenFind == nil || from == nil {
		return 0, "token"
	}
	ip := from.IP
	if s.clientIP != nil {
		ip = s.clientIP(from.Network(), from.IP, from.Port)
	}
	addr := ""
	if ip != nil && !inPrefixes(ip, s.limitExempt) {
		addr = ip.String()
	}
	if s.limiter != nil && s.limiter.Begin(addr, "") > 0 {
		return 0, "too many failed logins"
	}
	// what is no fault of the client's gives its address the attempt back
	unread := func(what string, err error) (int, string) {
		if s.limiter != nil {
			s.limiter.Succeed(addr, "")
		}
		log.Printf("Auth: login tokens: %s: %v", what, err)
		return 0, "token not read"
	}
	hash, now := auth.LoginTokenHash(token), s.tokenClock()
	release := func() {}
	if s.limiter != nil {
		var free bool
		if release, free = s.limiter.Slot(10 * time.Second); !free {
			return unread("reading one", errors.New("no free check"))
		}
	}
	kept, err := s.tokenFind(hash)
	release()
	switch {
	case errors.Is(err, database.ErrNoLoginToken):
		return 0, "token not known"
	case err != nil:
		return unread("reading one", err)
	case !now.Before(kept.Expires):
		return 0, "token too old"
	case kept.Port != s.tokenPort:
		return 0, "token for another server"
	}
	s.accountUpToDate(username)
	account, err := s.store.GetByUsername(username)
	if err != nil || account.ID != kept.AccountID || account.Banned ||
		subtle.ConstantTimeCompare(database.CredentialHash(account.PasswordHash), kept.Cred) != 1 {
		return 0, "token not this account's now"
	}
	if first, err := s.tokenDB.UseLoginToken(hash, from.String(), kept.Expires, now); err != nil {
		return unread("keeping one's use", err)
	} else if !first {
		return 0, "token used already"
	}
	if s.limiter != nil {
		s.limiter.Succeed(addr, "")
	}
	if s.cfg.Auth.RequirePlayerTerms && (s.PlayerTermsAllowed == nil || !s.PlayerTermsAllowed(account.ID)) {
		return account.ID, "terms"
	}
	if s.udpAddressTaken(username, account.ID, ip) {
		return account.ID, UDPRefusedAddress
	}
	s.store.UpdateLastLogin(account.ID) // each server's own (accountmirror.go)
	log.Printf("Auth: UDP login for '%s' (ID: %d) from %v by its login token", username, account.ID, ip)
	return account.ID, ""
}
