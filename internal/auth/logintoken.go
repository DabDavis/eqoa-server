package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"time"
)

// A login token stands in for the password in the UDP handshake's 32-byte
// field (UDPTokenSize): the login service gives one over HTTPS
// (tcp/stationweb.go) to a client whose password it has checked there. It is
// loginTokenMark and 24 random bytes, sent as they are; a console's field is
// PasswordFromUDPToken's, and starts with the mark once in 2^64.
//
// A token signs in to one server's port, for the first client that shows it,
// within LoginTokenTTL.

// loginTokenMark starts every login token.
var loginTokenMark = []byte("EQOATOK1")

// LoginTokenTTL is how long a login token may be used: the client asks for one
// as it connects, not before.
const LoginTokenTTL = 2 * time.Minute

// NewLoginToken makes a token.
func NewLoginToken() []byte {
	tok := make([]byte, UDPTokenSize)
	copy(tok, loginTokenMark)
	rand.Read(tok[len(loginTokenMark):]) // cannot fail (crypto/rand since Go 1.24)
	return tok
}

// IsLoginToken reports whether a handshake's field is a login token rather
// than a password.
func IsLoginToken(tok []byte) bool {
	return len(tok) == UDPTokenSize && bytes.HasPrefix(tok, loginTokenMark)
}

// LoginTokenHash is what is kept of a token.
func LoginTokenHash(tok []byte) []byte {
	h := sha256.Sum256(tok)
	return h[:]
}
