package handlers

import (
	"errors"
	"log"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// accountsettings.go — the sets of a client's own options an account keeps on
// the server (jibrish, 2026-12-07: "would it be possible to give players the
// option to import UI settings between clients / characters?", then "Build
// both": sets kept on the server, and a settings code to copy and paste, which
// is the client's alone). Vanilla already shares its options between an
// account's characters on one device; nothing moved between devices (browser,
// Windows, Android) or accounts. Now a client saves its options under a name
// (one a kind of device: pc, pad, touch; the server does not care which) and
// loads them on another device, or another account's client.
//
// The server keeps each set as it came (database/accountsettings.go), at most
// database.AccountSettingsSets an account of database.AccountSettingsMost bytes
// each, and never reads inside one: it is the client's format. A client is
// offered it at every world entry (OpcodeAccountSettings, sub-op 0); one that
// takes it lists (1), gets (2), saves (3) and deletes (4) its account's sets.
// A save or a delete is answered with its result, then the list. An account
// (a GM's too) may save and delete accountSettingsWritesPerHour times an hour,
// list and get accountSettingsReadsPerHour. A PS2 ignores the offer and sends
// none.

// The sub-ops of OpcodeAccountSettings.
const (
	settingsOffer  byte = 0 // server: the offer
	settingsList   byte = 1 // client: the list asked for; server: the list
	settingsGet    byte = 2 // client: a set asked for
	settingsSet    byte = 2 // server: the set asked for
	settingsSave   byte = 3 // client: a set to keep
	settingsResult byte = 3 // server: a save's or a delete's result
	settingsDelete byte = 4 // client: a set to forget
)

// A save's or a delete's result (settingsResult).
const (
	settingsDone    byte = 0 // kept, or forgotten
	settingsBadSize byte = 1 // empty, or past database.AccountSettingsMost
	settingsFull    byte = 2 // a new name, and the account keeps the most sets
	settingsTooMany byte = 3 // past accountSettingsWritesPerHour
	settingsBadName byte = 4 // not 1-accountSettingsNameMost of [a-z0-9_-]
	settingsNotKept byte = 5 // no account, the store's refusal, a delete of a name not kept, a message that does not read
)

// accountSettingsVersion is the offer's version.
const accountSettingsVersion = 1

// How many requests an account may make an hour: saves and deletes together,
// and lists and gets together. None waits on another: a client lists, then
// gets, at once.
const (
	accountSettingsWritesPerHour = 30
	accountSettingsReadsPerHour  = 120
)

// accountSettingsNameMost is the most characters of a set's name.
const accountSettingsNameMost = 16

// validSettingsName is whether name is 1-accountSettingsNameMost of [a-z0-9_-].
func validSettingsName(name string) bool {
	if name == "" || len(name) > accountSettingsNameMost {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// writeStr8 writes s as a u8 byte count and its bytes, cut to 255.
func writeStr8(w *buffer.Writer, s string) {
	if len(s) > 255 {
		s = s[:255]
	}
	w.WriteByte(byte(len(s)))
	w.WriteBytes([]byte(s))
}

// str8Size is the bytes writeStr8 writes for s.
func str8Size(s string) int { return 1 + min(len(s), 255) }

// readStr8 reads a u8 byte count and its bytes.
func readStr8(r *buffer.Reader) (string, bool) {
	n, err := r.ReadByte()
	if err != nil {
		return "", false
	}
	b, err := r.ReadBytes(int(n))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// buildAccountSettingsOffer is the offer: sub-op 0, a u8 version, a u32 the
// most bytes of one set, a u8 the most sets an account keeps.
func buildAccountSettingsOffer() []byte {
	return build(protocol.OpcodeAccountSettings, 9, func(w *buffer.Writer) {
		w.WriteByte(settingsOffer)
		w.WriteByte(accountSettingsVersion)
		w.WriteUint32(database.AccountSettingsMost)
		w.WriteByte(database.AccountSettingsSets)
	})
}

// SendAccountSettingsOffer offers the session's client to keep its settings.
// A PS2 ignores it.
func SendAccountSettingsOffer(sess *session.Session) {
	queueReliable(sess, protocol.OpcodeAccountSettings, buildAccountSettingsOffer())
}

// buildAccountSettingsList is the list: sub-op 1, a u8 count, then each set's
// name, u32 size and u32 Unix time saved, in the order given (newest first).
func buildAccountSettingsList(sets []database.AccountSetting) []byte {
	if len(sets) > 255 {
		sets = sets[:255]
	}
	size := 2 + 2
	for _, s := range sets {
		size += str8Size(s.Name) + 8
	}
	return build(protocol.OpcodeAccountSettings, size, func(w *buffer.Writer) {
		w.WriteByte(settingsList)
		w.WriteByte(byte(len(sets)))
		for _, s := range sets {
			writeStr8(w, s.Name)
			w.WriteUint32(uint32(max(s.Size, 0)))
			w.WriteUint32(uint32(max(s.SavedAt, 0)))
		}
	})
}

// buildAccountSettingsSet is a set asked for: sub-op 2, its name, a u32 count
// and its bytes (none: nothing kept under that name).
func buildAccountSettingsSet(name string, data []byte) []byte {
	return build(protocol.OpcodeAccountSettings, 2+1+str8Size(name)+4+len(data), func(w *buffer.Writer) {
		w.WriteByte(settingsSet)
		writeStr8(w, name)
		w.WriteUint32(uint32(len(data)))
		w.WriteBytes(data)
	})
}

// buildAccountSettingsResult is a save's or a delete's result: sub-op 3, the
// sub-op it answers, the name and the status.
func buildAccountSettingsResult(sub byte, name string, status byte) []byte {
	return build(protocol.OpcodeAccountSettings, 2+2+str8Size(name)+1, func(w *buffer.Writer) {
		w.WriteByte(settingsResult)
		w.WriteByte(sub)
		writeStr8(w, name)
		w.WriteByte(status)
	})
}

// settingsRequest is a client's OpcodeAccountSettings as read.
type settingsRequest struct {
	sub  byte
	name string
	// size is a save's count as sent, data its bytes (not read past
	// database.AccountSettingsMost)
	size uint32
	data []byte
}

// readAccountSettings reads a client's message: the sub-op, a get's, save's or
// delete's name, a save's bytes. ok is false when it does not read (empty,
// short, a count past what follows), with as much as was read; a save's count
// past database.AccountSettingsMost reads, its bytes not read. An unknown
// sub-op reads as itself alone.
func readAccountSettings(data []byte) (req settingsRequest, ok bool) {
	r := buffer.NewReader(data)
	sub, err := r.ReadByte()
	if err != nil {
		return req, false
	}
	req.sub = sub
	switch sub {
	case settingsList:
		return req, true
	case settingsGet, settingsSave, settingsDelete:
	default:
		return req, true
	}
	if req.name, ok = readStr8(r); !ok || sub != settingsSave {
		return req, ok
	}
	if req.size, err = r.ReadUint32(); err != nil {
		return req, false
	}
	if req.size > database.AccountSettingsMost {
		return req, true
	}
	if req.data, err = r.ReadBytes(int(req.size)); err != nil {
		return req, false
	}
	return req, true
}

// settingsSubName names a client's sub-op in a log line.
func settingsSubName(sub byte) string {
	switch sub {
	case settingsList:
		return "list"
	case settingsGet:
		return "get"
	case settingsSave:
		return "save"
	case settingsDelete:
		return "delete"
	}
	return "message" // an empty one: an unknown sub-op reads
}

// handleAccountSettings answers a client's OpcodeAccountSettings (the file's
// doc). A list or get that does not read is not answered; a save or delete
// that does not read is answered settingsNotKept, then the list. Unknown
// sub-ops are not answered.
func (h *SupportHandler) handleAccountSettings(sess *session.Session, msg *protocol.Message) error {
	req, ok := readAccountSettings(msg.Data())
	if !ok {
		log.Printf("AccountSettings: %s (account %d) sent a %s that does not read (%d bytes)",
			sess.Label(), sess.AccountID(), settingsSubName(req.sub), len(msg.Data()))
	}
	switch req.sub {
	case settingsList, settingsGet:
		if ok {
			h.answerSettingsRead(sess, req, time.Now())
		}
	case settingsSave, settingsDelete:
		status := settingsNotKept
		if ok {
			status = h.settingsWrite(sess, req, time.Now())
		}
		queueReliable(sess, protocol.OpcodeAccountSettings, buildAccountSettingsResult(req.sub, req.name, status))
		h.sendSettingsList(sess)
	}
	return nil
}

// answerSettingsRead answers a list or a get, past the account's
// accountSettingsReadsPerHour not at all.
func (h *SupportHandler) answerSettingsRead(sess *session.Session, req settingsRequest, now time.Time) {
	account := sess.AccountID()
	if !h.settingsReads.allowGap(account, now, accountSettingsReadsPerHour, 0) {
		log.Printf("AccountSettings: %s (account %d) asked for a %s past %d an hour: not answered",
			sess.Label(), account, settingsSubName(req.sub), accountSettingsReadsPerHour)
		return
	}
	if req.sub == settingsList {
		h.sendSettingsList(sess)
		return
	}
	var data []byte
	switch {
	case !validSettingsName(req.name):
		log.Printf("AccountSettings: %s (account %d) asked for %q: not a name", sess.Label(), account, req.name)
	case account <= 0 || h.store == nil:
		log.Printf("AccountSettings: %s (account %d) asked for %q with no store", sess.Label(), account, req.name)
	default:
		kept, found, err := h.store.AccountSettingData(account, req.name)
		switch {
		case err != nil:
			log.Printf("AccountSettings: %s (account %d) asked for %q: %v", sess.Label(), account, req.name, err)
		case found:
			data = kept
			log.Printf("AccountSettings: %s (account %d) loaded %q (%d bytes)", sess.Label(), account, req.name, len(data))
		}
	}
	queueReliable(sess, protocol.OpcodeAccountSettings, buildAccountSettingsSet(req.name, data))
}

// settingsWrite keeps or forgets a set, and says how it went.
func (h *SupportHandler) settingsWrite(sess *session.Session, req settingsRequest, now time.Time) byte {
	account := sess.AccountID()
	what := settingsSubName(req.sub)
	if account <= 0 || h.store == nil {
		log.Printf("AccountSettings: %s (account %d) %s %q with no store", sess.Label(), account, what, req.name)
		return settingsNotKept
	}
	if !h.settingsWrites.allowGap(account, now, accountSettingsWritesPerHour, 0) {
		log.Printf("AccountSettings: %s (account %d) %s %q past %d an hour: refused",
			sess.Label(), account, what, req.name, accountSettingsWritesPerHour)
		return settingsTooMany
	}
	if !validSettingsName(req.name) {
		log.Printf("AccountSettings: %s (account %d) %s %q: not a name", sess.Label(), account, what, req.name)
		return settingsBadName
	}
	if req.sub == settingsDelete {
		gone, err := h.store.DeleteAccountSetting(account, req.name)
		switch {
		case err != nil:
			log.Printf("AccountSettings: %s (account %d) delete %q: %v", sess.Label(), account, req.name, err)
			return settingsNotKept
		case !gone:
			log.Printf("AccountSettings: %s (account %d) delete %q: none kept", sess.Label(), account, req.name)
			return settingsNotKept
		}
		log.Printf("AccountSettings: %s (account %d) deleted %q", sess.Label(), account, req.name)
		return settingsDone
	}
	if req.size == 0 || req.size > database.AccountSettingsMost {
		log.Printf("AccountSettings: %s (account %d) save %q of %d bytes: refused (1-%d)",
			sess.Label(), account, req.name, req.size, database.AccountSettingsMost)
		return settingsBadSize
	}
	switch err := h.store.SaveAccountSetting(account, req.name, req.data, now); {
	case errors.Is(err, database.ErrAccountSettingsFull):
		log.Printf("AccountSettings: %s (account %d) save %q: the account keeps %d sets already",
			sess.Label(), account, req.name, database.AccountSettingsSets)
		return settingsFull
	case errors.Is(err, database.ErrAccountSettingsSize):
		return settingsBadSize
	case err != nil:
		log.Printf("AccountSettings: %s (account %d) save %q (%d bytes): %v", sess.Label(), account, req.name, len(req.data), err)
		return settingsNotKept
	}
	log.Printf("AccountSettings: %s (account %d) saved %q (%d bytes)", sess.Label(), account, req.name, len(req.data))
	return settingsDone
}

// sendSettingsList sends the account's list (empty with no account or store,
// or when the store fails).
func (h *SupportHandler) sendSettingsList(sess *session.Session) {
	account := sess.AccountID()
	var sets []database.AccountSetting
	if account > 0 && h.store != nil {
		var err error
		if sets, err = h.store.AccountSettings(account); err != nil {
			log.Printf("AccountSettings: %s (account %d) list: %v", sess.Label(), account, err)
			sets = nil
		}
	}
	queueReliable(sess, protocol.OpcodeAccountSettings, buildAccountSettingsList(sets))
}

// accountSettingsStore keeps the sets (database.SQLiteDB; petitionStore
// carries it).
type accountSettingsStore interface {
	AccountSettings(account int) ([]database.AccountSetting, error)
	AccountSettingData(account int, name string) ([]byte, bool, error)
	SaveAccountSetting(account int, name string, data []byte, now time.Time) error
	DeleteAccountSetting(account int, name string) (bool, error)
}
