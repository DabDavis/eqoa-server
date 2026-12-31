package tcp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
)

const webPort = 10072

type webRig struct {
	*AuthServer
	db  *database.SQLiteDB
	now time.Time
	url string
}

func newWebRig(t *testing.T) *webRig {
	t.Helper()
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "web.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := config.DefaultConfig()
	cfg.Auth.BCryptCost, cfg.Auth.AllowAutoRegister = 4, false
	store := database.NewSQLiteAccountStore(db)
	hash, err := auth.HashPassword("made-up pass", 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"erin", "frank"} {
		if _, err := store.Create(name, hash); err != nil {
			t.Fatal(err)
		}
	}
	r := &webRig{AuthServer: NewAuthServer(cfg, store, auth.NewTicketStore(0)), db: db, now: time.Now()}
	r.tokenNow = func() time.Time { return r.now }
	if err := r.SetLimiter(auth.NewLimiter(), nil); err != nil {
		t.Fatal(err)
	}
	r.SetLoginTokens(db, db.LoginToken, webPort, true)
	acc := NewAccountServer(db, 0, 4)
	acc.Station = r.StationWeb
	web := httptest.NewServer(acc.Handler())
	t.Cleanup(web.Close)
	r.url = web.URL + "/api/station"
	return r
}

func (r *webRig) post(t *testing.T, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, r.url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Real-IP", "198.51.100.7") // as the web server in front says; loopback is counted by no limit
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(res.Body)
	return res.StatusCode, b.Bytes()
}

func stationFrame(op uint32, payload []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(payload)+8))
	return append(binary.BigEndian.AppendUint32(b, op), payload...)
}

func tokenRequest(t *testing.T, name, password string, port int) []byte {
	t.Helper()
	p := make([]byte, tokenRequestSize-8)
	copy(p[4:36], name)
	field, err := encryptPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	copy(p[36:68], field)
	binary.BigEndian.PutUint32(p[68:72], uint32(port))
	return stationFrame(MsgTokenRequest, p)
}

func (r *webRig) token(t *testing.T, name, password string, port int) []byte {
	t.Helper()
	code, b := r.post(t, tokenRequest(t, name, password, port))
	if code != 200 || len(b) != tokenReplySize || binary.BigEndian.Uint32(b[4:8]) != MsgTokenReply {
		t.Fatalf("a token request answered %d, %x", code, b)
	}
	if binary.BigEndian.Uint32(b[12:16]) != 0 {
		return nil
	}
	return b[20:52]
}

var webClient = &net.UDPAddr{IP: net.IPv4(198, 51, 100, 7), Port: 5000}

// The route answers a login as the auth port does, byte for byte, and hands out
// the same hello.
func TestStationWebAnswersAsTheAuthPort(t *testing.T) {
	r := newWebRig(t)
	res, err := http.Get(r.url)
	if err != nil {
		t.Fatal(err)
	}
	var hello bytes.Buffer
	hello.ReadFrom(res.Body)
	res.Body.Close()
	if !bytes.Equal(hello.Bytes(), buildHello()) || hello.Len() != 40 {
		t.Errorf("GET gave %x", hello.Bytes())
	}
	for _, pw := range []string{"made-up pass", "wrong"} {
		p := buildLoginPayload(t, "erin", pw)
		code, b := r.post(t, stationFrame(MsgLoginRequest, p))
		if want := r.handleLogin(p); code != 200 || !bytes.Equal(b, want) {
			t.Errorf("%q: %d %x, the auth port says %x", pw, code, b, want)
		}
	}
	// what is no Station message, or more than an exchange, is refused
	one := stationFrame(MsgLoginRequest, buildLoginPayload(t, "erin", "made-up pass"))
	for name, body := range map[string][]byte{"nothing": nil, "short": {0, 0, 0}, "a length past the end": {0, 0, 0, 200, 0, 0, 0, 36},
		"a length of 0": make([]byte, 8), "unknown": stationFrame(0x99, make([]byte, 8)), "three": bytes.Repeat(one, 3), "too long": make([]byte, stationWebMost+1)} {
		if code, _ := r.post(t, body); code != http.StatusBadRequest {
			t.Errorf("%s: answered %d", name, code)
		}
	}
	res, err = http.Post(r.url, "text/plain", bytes.NewReader(one))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("a page's form was answered %d", res.StatusCode)
	}
}

// The auth port itself gives no token.
func TestTheAuthPortGivesNoToken(t *testing.T) {
	r := newWebRig(t)
	in := 0
	if _, known := r.answer(MsgTokenRequest, tokenRequest(t, "erin", "made-up pass", webPort)[8:], nil, &in); known {
		t.Error("the auth port answered a token request")
	}
}

func TestALoginTokenSignsIn(t *testing.T) {
	r := newWebRig(t)
	tok := r.token(t, "erin", "made-up pass", webPort)
	if !auth.IsLoginToken(tok) {
		t.Fatalf("no token: %x", tok)
	}
	for i := 0; i < 2; i++ { // the handshake sent twice
		if id, why := r.CheckUDPToken("Erin", tok, webClient); why != "" || id != 1 {
			t.Fatalf("time %d: %d, %q", i, id, why)
		}
	}
	other := &net.UDPAddr{IP: webClient.IP, Port: 5001}
	if _, why := r.CheckUDPToken("erin", tok, other); why == "" {
		t.Error("another client signed in with a token already used")
	}
	if two := r.token(t, "erin", "made-up pass", webPort); bytes.Equal(two, tok) {
		t.Error("two windows were given one token")
	} else if _, why := r.CheckUDPToken("erin", two, other); why != "" {
		t.Errorf("a second window: %s", why)
	}
	if r.token(t, "erin", "wrong", webPort) != nil || r.token(t, "nobody", "made-up pass", webPort) != nil {
		t.Error("a token for a wrong password or no account")
	}
	if r.token(t, "erin", "made-up pass", 0) != nil {
		t.Error("a token for no port")
	}
	if n := 0; r.db.QueryRow(`SELECT COUNT(*) FROM login_tokens WHERE hash = ?`, tok).Scan(&n) != nil || n != 0 {
		t.Error("the token itself is kept")
	}
}

func TestALoginTokenIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		user string
		port int
		do   func(r *webRig, tok []byte)
	}{
		"another server's":     {"erin", 10070, nil},
		"another account's":    {"frank", webPort, nil},
		"too old":              {"erin", webPort, func(r *webRig, _ []byte) { r.now = r.now.Add(auth.LoginTokenTTL + time.Second) }},
		"made up":              {"erin", webPort, func(_ *webRig, tok []byte) { tok[20] ^= 1 }},
		"after a new password": {"erin", webPort, func(r *webRig, _ []byte) { r.db.Exec(`UPDATE accountinfo SET pwhash = 'x' WHERE accountid = 1`) }},
		"after a ban": {"erin", webPort, func(r *webRig, _ []byte) {
			if err := r.store.SetBanned(1, true); err != nil {
				panic(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWebRig(t)
			tok := r.token(t, "erin", "made-up pass", c.port)
			if tok == nil {
				t.Fatal("no token to begin with")
			}
			if c.do != nil {
				c.do(r, tok)
			}
			if _, why := r.CheckUDPToken(c.user, tok, webClient); why == "" {
				t.Error("signed in")
			}
		})
	}
}

// Bad tokens are counted against the address and never lock the name; guesses
// at a password here count with every other login's.
func TestLoginTokenLimits(t *testing.T) {
	r := newWebRig(t)
	for i := 0; i < auth.FailsPerAddr+5; i++ {
		r.CheckUDPToken("erin", auth.NewLoginToken(), &net.UDPAddr{IP: net.IPv4(203, 0, 113, 9), Port: 1})
	}
	if tries := r.limiter.Tries(); len(tries) != 0 {
		t.Errorf("bad tokens counted against a name: %+v", tries)
	}
	tok := r.token(t, "erin", "made-up pass", webPort)
	if _, why := r.CheckUDPToken("erin", tok, &net.UDPAddr{IP: net.IPv4(203, 0, 113, 9), Port: 1}); why == "" {
		t.Error("an address past its limit signed in")
	}
	if _, why := r.CheckUDPToken("erin", tok, webClient); why != "" {
		t.Errorf("the player, elsewhere: %s", why)
	}
	for i := 0; i < auth.FailsPerName; i++ {
		r.token(t, "frank", "wrong", webPort)
	}
	if r.token(t, "frank", "made-up pass", webPort) != nil {
		t.Error("no limit on guessing here")
	}
}

// Others' wrong guesses at a name keep out no one with a login of the last
// minutes, and a token's own password check counts as such a login.
func TestATokenAfterALoginNeedsNoSecondCheck(t *testing.T) {
	r := newWebRig(t)
	if r.token(t, "erin", "made-up pass", webPort) == nil { // no login before it
		t.Fatal("no token")
	}
	for i := 0; i < auth.FailsPerName+2; i++ {
		r.limiter.Begin("203.0.113.9", "erin")
	}
	if r.token(t, "erin", "made-up pass", webPort) == nil {
		t.Error("another's guesses kept the player out")
	}
	code := func(name, pw string) uint32 {
		_, b := r.post(t, tokenRequest(t, name, pw, webPort))
		return binary.BigEndian.Uint32(b[12:16])
	}
	if c := code("erin", "wrong"); c != tokenLater {
		t.Errorf("a guess past the limit: %d", c)
	}
	if c := code("frank", "wrong"); c != tokenRefused {
		t.Errorf("a wrong password: %d", c)
	}
	// guessing by the ticket is held by the address
	for i := 0; i < auth.FailsPerAddr; i++ {
		code("erin", "wrong")
	}
	if r.token(t, "erin", "made-up pass", webPort) != nil {
		t.Error("no end to guessing by the ticket once the name is held")
	}
}

func TestAnAccountHasSoManyTokens(t *testing.T) {
	r := newWebRig(t)
	for i := 0; i < database.LoginTokensMost; i++ {
		if r.token(t, "erin", "made-up pass", webPort) == nil {
			t.Fatalf("no token %d", i)
		}
	}
	if r.token(t, "erin", "made-up pass", webPort) != nil {
		t.Error("no end to an account's tokens")
	}
	if r.token(t, "frank", "made-up pass", webPort) == nil {
		t.Error("another account was refused")
	}
	r.now = r.now.Add(auth.LoginTokenTTL + 2*time.Second)
	if r.token(t, "erin", "made-up pass", webPort) == nil {
		t.Error("none again once they stopped")
	}
}

// A shard whose accounts are another process's finds the token there.
func TestAShardTakesALoginToken(t *testing.T) {
	r := newWebRig(t)
	var file string
	if err := r.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil {
		t.Fatal(err)
	}
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "shard.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := database.NewAccountMirror(db, file)
	cfg := config.DefaultConfig()
	shard := NewAuthServer(cfg, database.NewSQLiteAccountStore(db), nil)
	shard.SetAccountRefresh(m.PullOne)
	shard.SetLoginTokens(db, m.LoginToken, webPort, false)
	tok := r.token(t, "erin", "made-up pass", webPort)
	if id, why := shard.CheckUDPToken("erin", tok, webClient); why != "" || id != 1 {
		t.Errorf("the shard: %d, %q", id, why)
	}
	var last any
	if db.QueryRow(`SELECT lastlogin FROM accountinfo WHERE accountid = 1`).Scan(&last); last == nil {
		t.Error("the shard's own last login is not kept")
	}
	// started again it still knows who used the token
	again := NewAuthServer(cfg, database.NewSQLiteAccountStore(db), nil)
	again.SetLoginTokens(db, m.LoginToken, webPort, false)
	if _, why := again.CheckUDPToken("erin", tok, &net.UDPAddr{IP: net.IPv4(203, 0, 113, 9), Port: 1}); why == "" {
		t.Error("a restart let a second client use the token")
	}
	if _, why := again.CheckUDPToken("erin", tok, webClient); why != "" {
		t.Errorf("its own client after a restart: %s", why)
	}
	// the accounts' database unreadable is not the client's fault
	if err := again.SetLimiter(auth.NewLimiter(), nil); err != nil {
		t.Fatal(err)
	}
	again.tokenFind = func([]byte) (database.LoginToken, error) { return database.LoginToken{}, errors.New("locked") }
	for i := 0; i < auth.FailsPerAddr+5; i++ {
		again.CheckUDPToken("erin", tok, webClient)
	}
	again.tokenFind = m.LoginToken
	if _, why := again.CheckUDPToken("erin", tok, webClient); why != "" {
		t.Errorf("after the database was back: %s", why)
	}
	if shard.handleTokenRequest(tokenRequest(t, "erin", "made-up pass", webPort)[8:], nil) != nil {
		t.Error("the shard gave a token itself")
	}
}
