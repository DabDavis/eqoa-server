package entity

// evilside.go: which side a character is on, good or evil, for what the game
// opened by alignment (Dockmaster Yarnning's boat: jibrish, work board 2434, "based on
// the character's current alignment"). No record says how the game told it, so it is
// told by the standings a character has now (ours): evil when Neriak thinks better of
// it than Fayspires does. The starts alone then give every Teir`Dal, troll and ogre,
// and the shadow knights, necromancers and gnome rogues of the other races, as evil,
// and everyone else as good, on both servers' rows. Where the two stand even (a human's
// or a later race's shadow knight and necromancer on Heirloom), those two classes are evil.
// A database with no starting standings (factionstart empty) tells them by race and class.

// The two cities whose standings tell the sides apart, and the classes evil when even.
const (
	evilCity    = "Citizens of Neriak"
	goodCity    = "Citizens of Fayspires"
	classShadow = 3
	classNecro  = 11
)

// EvilSide reports whether a player is on the evil side (the file's doc).
func (w *World) EvilSide(p *Player) bool {
	if p == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.factions.nStart == 0 { // a database of no starting standings: by birth
		return p.Race == 2 || p.Race == 5 || p.Race == 9 || p.Class == classShadow || p.Class == classNecro
	}
	evil, good := w.standingLocked(p, evilCity), w.standingLocked(p, goodCity)
	if evil == good {
		return p.Class == classShadow || p.Class == classNecro
	}
	return evil > good
}
