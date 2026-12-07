package protocol

// Settings kept on the server, by account (handlers/accountsettings.go; jibrish,
// 2026-12-07: "would it be possible to give players the option to import UI settings
// between clients / characters?"). A client keeps a few small sets of its own options
// under a name each, and loads one on another device or another account's client: the
// server keeps them as they come and never reads inside them. Not retail, past the
// Hardcore characters' 0x7EB0-0x7EB2. A PS2 ignores the offer (CLIENT's dispatcher has
// no case above 0x1402 and no default) and never sends one.
const (
	// OpcodeAccountSettings, both ways: little-endian, a u8 sub-op first; a name is a u8
	// byte count and that many ASCII bytes (1-16 of [a-z0-9_-]).
	//
	// Server to client: 0 the offer, at every world entry: a u8 version (1), a u32, the
	// most bytes of one set (12000), and a u8, the most sets an account keeps (4). 1 the
	// list, the answer to a client's 1 and after every 3 and 4 (done or not): a u8 count,
	// then each set's name, its u32 size in bytes and its u32 Unix time saved (UTC),
	// newest first. 2 a set, the answer to a client's 2: its name, a u32 count and the
	// bytes (0: none kept under that name). 3 a result, the answer to a client's 3 or 4,
	// before its list: the u8 sub-op it answers, the name and a u8 status (0 done, 1 too
	// big or empty, 2 the account keeps the most sets already (a new name; an existing
	// one is always overwritten), 3 too many requests, 4 a bad name, 5 not kept: no
	// account, the store's refusal, a delete of a name not kept, a message that does not
	// read).
	//
	// Client to server: 1 the list, nothing after; 2 get, a name; 3 save, a name, a u32
	// count and the bytes (1-12000); 4 delete, a name. An account may save and delete 30
	// times an hour and list and get 120: a save or delete past it is answered 3, a list
	// or get past it not at all.
	OpcodeAccountSettings GameOpcode = 0x7EB8
)
