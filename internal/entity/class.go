package entity

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/eqoa/server/internal/database"
)

// class.go — the classes the server has and CLIENT does not, each a row of table
// classdefs (the owner, 2026-11-28: "make this totem a new class called
// totemcaller for every heirloom race"; claude-notes/totemcaller-class-plan-20261128.md).
// It is race.go's trick for a class.
//
// CLIENT's s_classes has fifteen classes; GetClass reads any other as the
// Warrior, and VIPlayer::CanUse tests an item's mask with the class's bit, which
// no item has past 14. So a row's class passes as one of CLIENT's on every wire
// site (WireClass: the Totemcaller as the Shaman), and is its own class here: its
// stats (LookupBaseStats), its spells (classspells by its own id), its masteries
// (cmcatalog.classes, its own bit, with "every class" taking it in: classInMask),
// its name in what the server writes itself (the target box's title line, a GM's
// lines, the class labels a client that asks is sent: classlabels.go). Its
// formulas are another class's (LikeClass): HP, power, archetype, swing, balance.
// What it may wear is the wire class's on every client, so the server's wear
// checks ask WireClass too: an item for this class alone cannot exist.
//
// A class with no row is what it always was, and a server with no row (Live) is
// the game's fifteen classes byte for byte.

// FirstCustomClass and LastCustomClass bound a classdefs row's id: past CLIENT's
// fifteen, and no further than a class's bit in an int32 mask (cmcatalog.classes,
// lfg's uint32) holds.
const (
	FirstCustomClass = 15
	LastCustomClass  = 30
	lastGameClass    = 14
)

// ClassDef is a classdefs row as the game reads it.
type ClassDef struct {
	ID       int
	Name     string
	Short    string // never empty (classDefOf)
	Wire     int    // the class of CLIENT's it passes as
	Like     int    // the class whose formulas it takes
	Bonus    [7]int // STR STA AGI DEX WIS INT CHA
	StatMask int    // the create page's highlighted stats (never 0: classDefOf)
	HPFactor int    // never 0: classDefOf
	Races    int64  // creation's races, bit N race N
	Desc     string
}

var classDefs atomic.Pointer[map[int]ClassDef]

// The database's validators (balance rows, quests' rewards by class) take a
// class of classdefs too.
func init() {
	database.ClassKnown = func(class int) bool {
		return class >= 0 && class <= lastGameClass || IsCustomClass(class)
	}
	database.WireClassOf = WireClass
	database.LikeClassOf = LikeClass
}

// CheckClassDef is why a row cannot be a class, "" when it can.
func CheckClassDef(r database.ClassDefRow) string {
	switch {
	case r.ID < FirstCustomClass || r.ID > LastCustomClass:
		return fmt.Sprintf("id is %d to %d (0 to 14 are the game's)", FirstCustomClass, LastCustomClass)
	case strings.TrimSpace(r.Name) == "":
		return "a class needs a name"
	case len(r.Name) > raceLabelMax:
		return fmt.Sprintf("a class's name is at most %d bytes", raceLabelMax)
	case r.WireClass < 0 || r.WireClass > lastGameClass:
		return fmt.Sprintf("wire_class is a class of the game's, 0 to %d: a character passes as it on every client", lastGameClass)
	case r.LikeClass < 0 || r.LikeClass > lastGameClass:
		return fmt.Sprintf("like_class is a class of the game's, 0 to %d: its formulas are that class's", lastGameClass)
	case r.StatMask < 0 || r.StatMask > 127:
		return "stat_mask is the seven stats' bits, 0 to 127"
	case r.HPFactor < 0 || r.HPFactor > 100:
		return "hp_factor is 0 (the like class's) to 100"
	case r.Races < 0 || r.Races >= 1<<(LastCustomRace+1):
		return fmt.Sprintf("races is a mask of races 0 to %d", LastCustomRace)
	}
	return ""
}

// classDefOf is a row as the game reads it: its short name its own or the first
// letters of its name, its stat mask its own or its bonus's +15 and +10, its HP
// factor its own or its like class's.
func classDefOf(r database.ClassDefRow) ClassDef {
	short := strings.TrimSpace(r.ShortName)
	if short == "" {
		letters := []rune(strings.ReplaceAll(r.Name, " ", ""))
		short = strings.ToUpper(string(letters[:min(3, len(letters))]))
	}
	if len(short) > raceLabelMax {
		short = short[:raceLabelMax]
	}
	mask := r.StatMask
	if mask == 0 {
		for i, b := range r.Bonus {
			if b >= 10 {
				mask |= 1 << i
			}
		}
	}
	hp := r.HPFactor
	if hp == 0 {
		hp = gameHPFactor(r.LikeClass)
	}
	return ClassDef{ID: r.ID, Name: r.Name, Short: short, Wire: r.WireClass, Like: r.LikeClass, Bonus: r.Bonus,
		StatMask: mask, HPFactor: hp, Races: r.Races, Desc: r.Desc}
}

// SetClassDefs makes these rows the classes, leaving out with a line each one the
// game cannot use (CheckClassDef).
func SetClassDefs(rows []database.ClassDefRow) {
	defs := make(map[int]ClassDef, len(rows))
	for _, r := range rows {
		if why := CheckClassDef(r); why != "" {
			log.Printf("classdefs: row %d (%q) left out: %s", r.ID, r.Name, why)
			continue
		}
		defs[r.ID] = classDefOf(r)
	}
	classDefs.Store(&defs)
}

// LoadClassDefs reads table classdefs: at the start and after a GM's edit. Call
// it without the database held.
func LoadClassDefs(db *database.SQLiteDB) error {
	rows, err := db.ClassDefRows()
	if err != nil {
		return fmt.Errorf("classdefs: %w", err)
	}
	SetClassDefs(rows)
	return nil
}

// customClass is class's row, if it has one.
func customClass(class int) (ClassDef, bool) {
	if m := classDefs.Load(); m != nil {
		d, ok := (*m)[class]
		return d, ok
	}
	return ClassDef{}, false
}

// IsCustomClass reports a class with a row: one WireClass changes.
func IsCustomClass(class int) bool {
	_, ok := customClass(class)
	return ok
}

// ClassDefs is the classes with a row, by id.
func ClassDefs() []ClassDef {
	m := classDefs.Load()
	if m == nil {
		return nil
	}
	out := make([]ClassDef, 0, len(*m))
	for _, d := range *m {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// CustomClassIDs is their ids, in order.
func CustomClassIDs() []int {
	defs := ClassDefs()
	out := make([]int, len(defs))
	for i, d := range defs {
		out[i] = d.ID
	}
	return out
}

// ClassDefSummary is the classes in a line, for the start.
func ClassDefSummary() string {
	defs := ClassDefs()
	if len(defs) == 0 {
		return "none past the game's (classdefs has no row)"
	}
	parts := make([]string, len(defs))
	for i, d := range defs {
		parts[i] = fmt.Sprintf("%s (%d, %s, as the %s)", d.Name, d.ID, d.Short, nameIn(classNames, d.Wire))
	}
	return strings.Join(parts, ", ")
}

// WireClass is the class CLIENT is told, and an item's class mask is asked about,
// for a class of the server's; any other class as it is.
func WireClass(class int) int {
	if d, ok := customClass(class); ok {
		return d.Wire
	}
	return class
}

// LikeClass is the class whose formulas a class of the server's takes (HP,
// archetype, swing, power's stats, balance rows); any other class itself.
func LikeClass(class int) int {
	if d, ok := customClass(class); ok {
		return d.Like
	}
	return class
}

// ClassShort is a class's short word: a row's own, else the game's three letters.
func ClassShort(class int) string {
	if d, ok := customClass(class); ok {
		return d.Short
	}
	return nameIn(classShorts, class)
}

var classShorts = []string{"WAR", "RAN", "PAL", "SK", "MNK", "BRD", "RGE", "DRD", "SHA", "CL", "MAG", "NEC", "ENC", "WIZ", "ALC"}

// AllClassesMask is cmcatalog's and an item's "every class": the game's fifteen
// bits. classInMask takes a class of classdefs into it.
const AllClassesMask = allClassesMask

// ClassInMask reports a class in a bit set of classes: its own bit, or a class of
// classdefs in a set of every class of the game's (32767: the general masteries,
// "every class" in a catalog). Its wire class's bit alone does not take it in: a
// Shaman's own masteries are not the Totemcaller's.
func ClassInMask(mask, class int) bool {
	if class < 0 || class > LastCustomClass {
		return false
	}
	if class > lastGameClass && IsCustomClass(class) && mask&allClassesMask == allClassesMask {
		return true
	}
	return mask&(1<<uint(class)) != 0
}

// classInMask is ClassInMask.
func classInMask(mask, class int) bool { return ClassInMask(mask, class) }

// ClassRaceAllowed reports whether creation offers class to race: a game class
// to any race (creation.go's rules hold it), a class of classdefs to the races
// of its row.
func ClassRaceAllowed(class, race int) bool {
	d, ok := customClass(class)
	if !ok {
		return class >= 0 && class <= lastGameClass
	}
	return race >= 0 && race <= LastCustomRace && d.Races&(1<<uint(race)) != 0
}
