package protocol

// The chess tables (handlers/chess.go; jibrish, 2026-12-31: "create a chess game in
// muniels tea garden, players should play against each other"). Not retail. A PS2 and
// an older client ignore the offer and never answer it, and are sent nothing more.
//
// Little-endian; a string is a u32 count and its UTF-8 bytes; a square is 0 to 63, a1
// 0, b1 1, a2 8; a piece 1 to 6 (pawn, knight, bishop, rook, queen, king) for White, 7
// to 12 for Black.
const (
	// OpcodeChess is the offer, a u32 1, sent at the world entry. A client that has the
	// window answers with a u32, nonzero.
	OpcodeChess GameOpcode = 0x7EE4
	// OpcodeChessData, server to client, is a u8 version (1) and a u8 of its kind:
	//
	// 1 the table the player is at, when it is opened and whenever it changes: a u8 of
	// flags (1 open the window, 2 the game is rated, 4 the side to move is in check, 8
	// it may still be called off, 16 the clocks stand still), the table's name, a u8
	// phase (0 free, 1 a player waits for another, 2 a game is played, 3 one is over, 4
	// the table is shut), a u8 of what the player is there (0 watching, 1 White, 2
	// Black, 3 the one waiting), the most that may be bet, the bet and the offer's
	// number (u32s), twice (White, or the one waiting, then Black) a name, a u16
	// rating, an i16 it moved by and a u32 of milliseconds left, a u8 whose turn it is
	// (0 White), a u8 who offers a draw (0 no one, 1 White, 2 Black), the 64 squares, the
	// last move's two squares (u8s, 255 none), a u16 of moves made, the last of them as
	// written (a string, a space between), how it ended (a string), and a u8 count and
	// the moves the player may make now: from, to and the piece a pawn becomes (u8s).
	//
	// 2 the leaderboard, when asked: a u8 of how many rated games it takes, a u8 count
	// and the players: a name, a u16 rating and u16s of games won, lost and drawn; then
	// the player's own: a u16 place (0 none yet), rating, won, lost and drawn.
	//
	// Client to server: a u8, 1 the window closed (its table's name, a wide string), 2 sit down and wait for a player (a
	// u32 bet), 3 stop waiting, 4 play the one waiting (a u32, the offer's number), 5 a
	// move (from, to, becomes, u8s, and a u16 of the moves made before it), 6 resign, 7
	// offer a draw, 8 turn one down, 9 the leaderboard, 10 call the game off, which is
	// never a resignation, 11 take the draw offered.
	OpcodeChessData GameOpcode = 0x7EE5
)
