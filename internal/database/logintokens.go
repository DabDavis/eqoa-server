package database

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// login_tokens is the login tokens given out (auth.NewLoginToken): each one's
// hash, the account, the port of the server it signs in to, a hash of the
// account's credential as it stood (a new password ends every token), and when
// it stops, in Unix seconds. The process that owns the accounts writes it; a shard
// beside it (auth.shared_db) reads it there (AccountMirror.LoginToken).
//
// login_tokens_used is each server's own: the tokens shown to it and the client
// (address and port) that showed each first, kept until the token stops, so a
// restart forgets none.
const loginTokensSchema = `
	CREATE TABLE IF NOT EXISTS login_tokens (
		hash      BLOB PRIMARY KEY,
		accountid INTEGER NOT NULL,
		port      INTEGER NOT NULL,
		cred      BLOB NOT NULL,
		expires   INTEGER NOT NULL
	) WITHOUT ROWID;
	CREATE INDEX IF NOT EXISTS idx_login_tokens_expires ON login_tokens(expires);
	CREATE INDEX IF NOT EXISTS idx_login_tokens_account ON login_tokens(accountid);
	CREATE TABLE IF NOT EXISTS login_tokens_used (
		hash    BLOB PRIMARY KEY,
		client  TEXT NOT NULL,
		expires INTEGER NOT NULL
	) WITHOUT ROWID;
	CREATE INDEX IF NOT EXISTS idx_login_tokens_used_expires ON login_tokens_used(expires);`

// LoginTokensMost is the most tokens an account may have at once: several windows'
// connections, made again and again within a token's life.
const LoginTokensMost = 64

// ErrManyLoginTokens is an account with LoginTokensMost tokens already.
var ErrManyLoginTokens = errors.New("too many login tokens at once")

// ErrNoLoginToken is a token never given out, or no longer kept.
var ErrNoLoginToken = errors.New("no such login token")

// LoginToken is a kept login token.
type LoginToken struct {
	AccountID int
	Port      int
	Cred      []byte // CredentialHash of the account's stored password hash
	Expires   time.Time
}

// CredentialHash is what a login token keeps of the credential it was given for.
func CredentialHash(passwordHash string) []byte {
	h := sha256.Sum256([]byte("login token\x00" + passwordHash))
	return h[:]
}

func ensureLoginTokens(db *sql.DB) error {
	if _, err := db.Exec(loginTokensSchema); err != nil {
		return fmt.Errorf("login_tokens: %w", err)
	}
	return nil
}

// AddLoginToken keeps a token by its hash, and forgets those that have stopped.
func (db *SQLiteDB) AddLoginToken(hash []byte, t LoginToken, now time.Time) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM login_tokens WHERE expires < ?`, now.Unix()); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM login_tokens WHERE accountid = ?`, t.AccountID).Scan(&n); err != nil {
		return err
	}
	if n >= LoginTokensMost {
		return ErrManyLoginTokens
	}
	if _, err := tx.Exec(`INSERT INTO login_tokens (hash, accountid, port, cred, expires) VALUES (?, ?, ?, ?, ?)`,
		hash, t.AccountID, t.Port, t.Cred, t.Expires.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// UseLoginToken takes a token for client: true for the first client to show it here
// and for that client again (a handshake sent twice).
func (db *SQLiteDB) UseLoginToken(hash []byte, client string, expires, now time.Time) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM login_tokens_used WHERE expires < ?`, now.Unix()); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`INSERT INTO login_tokens_used (hash, client, expires) VALUES (?, ?, ?) ON CONFLICT(hash) DO NOTHING`,
		hash, client, expires.Unix()); err != nil {
		return false, err
	}
	var first string
	if err := tx.QueryRow(`SELECT client FROM login_tokens_used WHERE hash = ?`, hash).Scan(&first); err != nil {
		return false, err
	}
	return first == client, tx.Commit()
}

// LoginToken is the token kept under hash, or ErrNoLoginToken.
func (db *SQLiteDB) LoginToken(hash []byte) (LoginToken, error) {
	return loginTokenIn(db.DB, hash)
}

// LoginToken is the token kept under hash in the accounts' own database.
func (m *AccountMirror) LoginToken(hash []byte) (LoginToken, error) {
	src, err := m.open()
	if err != nil {
		return LoginToken{}, err
	}
	defer src.Close()
	return loginTokenIn(src, hash)
}

func loginTokenIn(db *sql.DB, hash []byte) (LoginToken, error) {
	var t LoginToken
	var expires int64
	err := db.QueryRow(`SELECT accountid, port, cred, expires FROM login_tokens WHERE hash = ?`, hash).
		Scan(&t.AccountID, &t.Port, &t.Cred, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNoLoginToken
	}
	t.Expires = time.Unix(expires, 0)
	return t, err
}
