package entity

import (
	"fmt"

	"github.com/eqoa/server/internal/database"
)

// npcswing.go — a creature's melee attack types set by hand (Live petition 5712, Garrak: "so certain creatures can
// have specific melee attack types assigned, e.g. 2 for a 2-handed swing style"; table npcswing,
// database/npcswing.go). A rule names a creature by its row ("#<id>", a copy of the row too) or by its name, and
// gives either hand an attack type (an item's: 1 one-handed slash, 2 two-handed slash, 3 one-handed blunt, 4
// two-handed blunt, 5 one-handed pierce, 6 two-handed pierce, 7 bow, 9 crossbow, 10 thrown, 0 none) or leaves it
// (-1). The type is what its channel carries for that hand (bytes 91 and 92, CLIENT's m_itemType, which picks its
// swing's animation: npchands.go), whatever it holds, and its round is GetSwing's for what the primary's type says it
// carries (rounds.go): a two-handed type swings as a two-hander (equip slot 16), a one-handed one as a weapon in the
// primary, a bow's as a ranged weapon, 0 empty-handed. A creature of no rule is as it was. Rules are read at the
// start and after a GM's edit (gmweb live.go), and every creature in the world takes the new ones at once.

// npcSwingSet is a creature's rule as put on it: set false for none.
type npcSwingSet struct {
	set                bool
	primary, secondary int
}

// npcSwingState is table npcswing's rules.
type npcSwingState struct {
	byRow  map[EntityID]database.NPCSwingRule
	byName map[string]database.NPCSwingRule
}

// SetNPCSwing sets the rules and puts them on every creature in the world.
func (w *World) SetNPCSwing(r database.NPCSwingRules) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.npcSwing = npcSwingState{byRow: make(map[EntityID]database.NPCSwingRule, len(r.ByRow)), byName: r.ByName}
	for id, rule := range r.ByRow {
		w.npcSwing.byRow[EntityID(id)] = rule
	}
	for _, n := range w.NPCs {
		w.applyNPCSwingLocked(n)
	}
}

// LoadNPCSwing reads table npcswing into the world (the file's doc): at the start and after a GM's edit. Call it
// without the database held. It reports how many rules it read.
func (w *World) LoadNPCSwing(db *database.SQLiteDB) (int, error) {
	r, err := db.NPCSwing()
	if err != nil {
		return 0, fmt.Errorf("npcswing: %w", err)
	}
	w.SetNPCSwing(r)
	return len(r.ByRow) + len(r.ByName), nil
}

// applyNPCSwingLocked puts the rule for n (its row's, else its name's) on it, or takes one off. Must be called with
// the lock held.
func (w *World) applyNPCSwingLocked(n *NPC) {
	if n == nil {
		return
	}
	n.swing = npcSwingSet{}
	if len(w.npcSwing.byRow)+len(w.npcSwing.byName) == 0 {
		return
	}
	r, ok := w.npcSwing.byRow[n.row()]
	if !ok {
		r, ok = w.npcSwing.byName[database.NPCClassKey(n.Name)]
	}
	if ok {
		n.swing = npcSwingSet{set: true, primary: r.Primary, secondary: r.Secondary}
	}
}

// handTypes is what n's channel carries for its two hands: its own, or its rule's for a hand the rule sets.
func (n *NPC) handTypes() (primary, secondary byte) {
	primary, secondary = n.PrimaryType, n.SecondaryType
	// Give only the test lord's sword the two-handed slash animation.
	// Leave his round timing alone and honor any explicit GM rule below.
	if n.gukTest && n.CopyOf == hoptorRow && !n.stepPlaced && n.PrimaryWeapon != 0 && n.SecondaryWeapon == 0 && n.Shield == 0 {
		primary = 2
	}
	if n.swing.set {
		if n.swing.primary >= 0 {
			primary = byte(n.swing.primary)
		}
		if n.swing.secondary >= 0 {
			secondary = byte(n.swing.secondary)
		}
	}
	return primary, secondary
}

// swingWornPrimary is the worn slots a rule's primary type makes n's round swing by (GetSwing's 14 primary, 16 two
// hands, 18 ranged), ok false when no rule sets its primary.
func (n *NPC) swingWornPrimary() (worn14, worn16, worn18, ok bool) {
	if !n.swing.set || n.swing.primary < 0 {
		return false, false, false, false
	}
	switch n.swing.primary {
	case 2, 4, 6:
		return false, true, false, true
	case 7, 9, 10:
		return false, false, true, true
	case 0:
		return false, false, false, true
	}
	return true, false, false, true
}
