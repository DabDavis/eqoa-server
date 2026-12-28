package protocol

// The New Year's show and its party goods (handlers/newyear.go,
// handlers/partyitems.go; jibrish, 2026-12-27: a ball drop in Freeport that
// "needs to sync up to real time", fireworks, and champagne that "turns your
// screen woozy"). Not retail: a PS2 ignores the offer and is sent none; it has
// the chat's countdown and the fireworks' spell visuals.
const (
	// OpcodeParty, both ways, a u8: the server offers it once the player is in
	// the world, the newest layout of OpcodePartyData it sends (1); a client
	// that draws the show answers the layout it reads, 0 to stop.
	OpcodeParty GameOpcode = 0x7EE1
	// OpcodePartyData, server to a client that answered. A u8 kind, then:
	//
	//   1, the show, at the answer, whenever it changes and once a minute: a u8
	//   (1 on, 0 off: nothing follows), a u8 world, f32 x, y, z (the tower's
	//   foot), f32 low and high (the ball's middle at the bottom and the top of
	//   its pole, over the foot), f32 radius (who is at the show), an i64 (the
	//   server's clock, Unix ms), a u16 year, the last drop and the next, each
	//   an i64 (its midnight, Unix ms; 0 none) and a name (a u8 byte count and
	//   UTF-8), and a u8 count of the fireworks' places, each f32 x, y, z,
	//   and a u8 count of the signs, each f32 x, y, z (its middle), yaw (radians,
	//   0 facing +z), width and height.
	//
	//   2, a firework someone set off: a u8 (0 fire, 1 frost, 2 storm), a u8
	//   world, f32 x, y, z (its foot) and a u32 seed.
	//
	//   3, how drunk the player is: a u32, milliseconds left (0 sober), and a
	//   u8, the glasses in that time.
	//
	//   4, a Party Popper used on another player: a u8 world, f32 x, y, z of
	//   the one who popped it, f32 x, y, z of the other, and a u32 seed.
	OpcodePartyData GameOpcode = 0x7EE2
)
