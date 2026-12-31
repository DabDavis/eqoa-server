package protocol

// The craps tables' dice, seen on the table (handlers/crapsshow.go; jibrish,
// 2026-12-31: "I need a craps table with animations"). Not retail: a PS2 and a
// client from before it ignore the offer and are sent none; the box tells them
// the roll.
//
// Little-endian; a string is a u8 count and its UTF-8 bytes.
const (
	// OpcodeCraps, both ways, a u8: the server offers it once the player is in
	// the world, the newest layout of OpcodeCrapsData it sends (1); a client
	// that draws the dice answers the layout it reads, 0 to stop.
	OpcodeCraps GameOpcode = 0x7EE6
	// OpcodeCrapsData, server to a client that answered. A u8 kind, then:
	//
	//   1, the tables, at the answer and when a GM changes them: a u8 count,
	//   each the name of the NPC that is the table, and f32s, in that NPC's own
	//   frame: how wide and how long the bed inside its rails is, how high the
	//   felt lies and how high the rails stand over it.
	//
	//   2, a roll: the table's name, a u8 world, f32 x, y, z (where the shooter
	//   stands), a u32 (the shooter, a number that is his while he plays) and
	//   his name, two u8 dice, a u32 seed, a u8 bet (its place in crapsBets), a
	//   u32 stake, a u8 point before it and one after it (0 none), a u32 of what
	//   it pays, the stake in it, a u8 (1: the bet is over) and a u16 of
	//   milliseconds until it is told.
	OpcodeCrapsData GameOpcode = 0x7EE7
)
