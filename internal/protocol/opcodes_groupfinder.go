package protocol

// The group finder (entity/groupfinder.go, handlers/groupfinder.go; jibrish,
// 2026-12-27: "a new LFG tool entirely, that ideally has an icon attached to the
// corner of the mini map"). Not retail. A PS2 and an older vanilla ignore the
// offer and never answer it, and are sent nothing more.
//
// Little-endian; a string is a u32 count and its UTF-8 bytes; a class is the
// game's (0-14), a wanted seat a u32 mask of them (1 << class; 0 a seat closed).
const (
	// OpcodeGroupFinder is the offer, a u32 1, sent at the world entry. A client
	// that has the window answers with a u32, nonzero.
	OpcodeGroupFinder GameOpcode = 0x7EDA
	// OpcodeGroupFinderData, server to client, is a u8 version (1) and a u8 of its
	// kind:
	//
	// 1 the player's own standing, whenever it changes: a u8 of flags (1 listed, 2
	// those who fit join at once, 4 it may list: it leads its group or has none, and
	// a place is free, 8 it is on the looking for group list, 16 with auto join), the
	// listing's lowest and highest level (u8s), its three
	// wanted seats (u32s), its note, a u8 count and the players of its group but
	// itself (name, u8 class, u8 level, u8 the wanted seat it takes, 0-2), then a u8
	// count and those asking to join (u32 player, name, u8 class, u8 level).
	//
	// 2 a part of the list, to a client whose window is open, whenever it changes: a
	// u8 of flags (1 its first part, 2 its last), a u8 count and the groups: a u32
	// leader, its name, the lowest and highest level (u8s), a u8 of flags (1 those
	// who fit join at once, 2 the player has asked to join, 4 the player fits) and the
	// note.
	//
	// 3 nothing after: the player is in a group now, whose roster (0x0772) follows.
	// CLIENT takes a roster only after its own invite or its own yes to one, and
	// there was neither.
	//
	// 4 a part of the players looking for a group, sent with 2's: a u8 of flags (1 its
	// first part, 2 its last), a u8 count and the players: a u32 player, its name, u8
	// class, u8 level, a u8 of flags (1 auto join, 2 this player has invited it,
	// 4 it said no to that a short while ago).
	//
	// Client to server: a u8, 1 the window open or closed (a u8), 2 list the group or
	// change its listing (u8 at once, u8 lowest and u8 highest level, three u32
	// seats, the note, a wide string), 3 take it off, 4 join or ask to join and 5
	// take the asking back (a u32 leader), 6 let in and 7 turn down (a u32 player),
	// 8 look for a group (a u8, nonzero for auto join) and 9 stop looking, 10 invite a
	// player looking (a u32 player).
	// Each is answered with what changed, and in chat when refused.
	OpcodeGroupFinderData GameOpcode = 0x7EDB
)
