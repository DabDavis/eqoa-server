package entity

type icetombRoom uint8

const (
	icetombWest icetombRoom = iota
	icetombEast
	icetombRooms
)

var icetombShieldThresholds = [icetombRooms]int{70, 35}

const icetombShieldStrength = 24

// icetombResonance belongs to one instance and one pull. A broken door stays
// open for the pull, while its chest only grants a relic during its shield.
type icetombResonance struct {
	room   icetombRoom
	walled bool
	bearer uint32
	cracks int
}

func (f *icetombResonance) capHit(hp, maxHP, damage int) (int, bool) {
	if f.walled {
		return 0, false
	}
	if f.room >= icetombRooms || maxHP <= 1 || damage <= 0 {
		return damage, false
	}
	threshold := max(1, maxHP*icetombShieldThresholds[f.room]/100)
	if hp-damage > threshold {
		return damage, false
	}
	f.walled = true
	return max(0, hp-threshold), true
}

func (f *icetombResonance) doorBroken(room icetombRoom) bool {
	return room < f.room || room == f.room && f.walled
}

func (f *icetombResonance) claim(room icetombRoom, char uint32) bool {
	if !f.walled || f.room != room || f.bearer != 0 || char == 0 {
		return false
	}
	f.bearer = char
	return true
}

func (f *icetombResonance) release(char uint32) bool {
	if char == 0 || f.bearer != char {
		return false
	}
	f.bearer = 0
	return true
}

// strike uses the number of swings actually scheduled for this melee round.
// A quad needs eight hits, a double six, and a single-swing round four.
// The caller verifies the worn relic, weapon hand, and target before calling.
func (f *icetombResonance) strike(char uint32, hitsPerRound int) (procced, broken bool) {
	if !f.walled || char == 0 || f.bearer != char {
		return false, false
	}
	switch hitsPerRound {
	case 4:
		f.cracks += 3
	case 2:
		f.cracks += 4
	case 1:
		f.cracks += 6
	default:
		return false, false
	}
	if f.cracks < icetombShieldStrength {
		return true, false
	}
	*f = icetombResonance{room: f.room + 1}
	return true, true
}
