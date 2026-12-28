package protocol

// OpcodeAutomation, server to client, only to a client that answered
// OpcodeBugReportOffer 1 (a PS2 never does) and only where
// world.automation_limits is set (handlers/automation.go): what a client may not do by
// itself for its player. A u8 version (1), a u8 of flags, a u32 of what is off, a u16
// count, then each spell of the player's book as a u32 id and a u8 kind
// (entity.AutoKind). Flags: 1, the first part, which empties the list kept (a book goes
// AutomationPart spells at a time, and a spell learned later goes alone without it); 2,
// OpcodeVanillaUI's auto-cast bit is this message's own, there for a client from before
// it, and one that reads this leaves what else that bit turned off as it was. A spell the
// list does not name may not be cast by the client itself. 4, this account's Smart Button
// (vanilla's One-Handed Mode: one press, one cast) casts here; without it the button only
// shows the next ability, as for a client told by a server from before the flag.
const OpcodeAutomation GameOpcode = 0x7EA4

// The flags of OpcodeAutomation.
const (
	AutomationFirst   byte = 1
	AutomationSplits  byte = 2
	AutomationPressed byte = 4
)

// AutomationPart is the most spells one OpcodeAutomation names.
const AutomationPart = 160
