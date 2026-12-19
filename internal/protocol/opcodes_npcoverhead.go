package protocol

// Icons over creatures' heads (entity/npcoverhead.go, handlers/npcoverhead.go; the owner,
// 2026-12-19: on a boss "the rat potions should apply the debuffs but not the form, bosses
// cannot lose form", and "put a rat icon over the boss' head"). CLIENT's name plates
// (VINameSprite) carry a name alone, so a PS2 ignores the offer (its dispatcher has no case
// above 0x1402 and no default) and is sent none.
const (
	// OpcodeNPCOverhead, both ways, a u32: the server offers it (1) once the player is in
	// the world; a client that draws the icons answers 1 to be sent the set
	// (OpcodeNPCOverheadData) and 0 to stop, at once and whenever that changes.
	OpcodeNPCOverhead GameOpcode = 0x7EA2
	// OpcodeNPCOverheadData, server to a client that answered 1, at once and whenever the
	// set changes: a u8 count, then each creature's u32 id (as the client's entity channels
	// name it), a u8 kind of icon (NPCOverheadItemIcon) and its u32 DictID. Each is the whole
	// set: a creature it leaves out has none.
	OpcodeNPCOverheadData GameOpcode = 0x7EA3
)

// The kinds of icon OpcodeNPCOverheadData carries.
const (
	NPCOverheadUIIcon   byte = 0 // a UI.CSF surface (a spell's icon)
	NPCOverheadItemIcon byte = 1 // an ITEMICON.ESF surface (an item's icon)
)
