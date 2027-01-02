package protocol

// OpcodeTutorial is the client's own new player tutorial, told to the server
// (handlers/tutorial.go; jibrish, 2027-01-01: the server's welcome boxes stay
// off for a character with the tutorial on). Not retail. The server offers it
// with a u32 1 at the world entry; a client that has a tutorial answers with a
// u32, 1 while this character's is on and 0 when it is not, at the offer and
// again when that changes. A PS2 and an older vanilla never answer, and have
// the boxes as ever.
const OpcodeTutorial GameOpcode = 0x7EDC
