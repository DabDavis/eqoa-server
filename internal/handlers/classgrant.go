package handlers

import (
	"fmt"
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// classgrant.go — a class of classdefs (the Totemcaller) learns no scrolls: its
// spells are granted at the levels they are learned (the owner, 2026-11-28,
// decision 9). At creation the store gives those of its first level
// (database.CreateNew); at each level up the spells of classspells for its class
// at the new level or below that the book lacks go into it, each told to its
// client as a scribed spell is (SendAbilityAdd) with a line. A game
// class's level up does nothing here.

// classGrantLine is said for each spell a level up grants (ours).
const classGrantLine = "You have learned %s."

// RegisterClassGrants hears every level up of a character of a class of
// classdefs and grants its spells, off the World's lock.
func RegisterClassGrants(gw *entity.World, store *database.SQLiteCharacterStore) {
	if gw == nil || store == nil {
		return
	}
	gw.OnLevelUp(func(sess *session.Session, p *entity.Player) {
		if !entity.IsCustomClass(p.Class) {
			return
		}
		sid, class, level, name := p.CharServerID, p.Class, p.Level, p.Name
		go grantClassLevel(sess, store, sid, class, level, name)
	})
	// and at a login, what its level has that its book lacks (a row added
	// since: the deploy's data, a GM's)
	gw.OnPlayerEntered(func(sess *session.Session, p *entity.Player) {
		if entity.IsCustomClass(p.Class) {
			go grantClassLevel(sess, store, p.CharServerID, p.Class, p.Level, p.Name)
		}
	})
}

// grantClassLevel puts the class's spells to level in the character's book and
// tells its client each.
func grantClassLevel(sess *session.Session, store *database.SQLiteCharacterStore, sid uint32, class, level int, name string) []int {
	ids, err := store.GrantClassSpellsToLevel(sid, class, level)
	if err != nil {
		log.Printf("ClassGrant: %s's spells to level %d: %v", name, level, err)
		return nil
	}
	if len(ids) == 0 || sess == nil {
		return ids
	}
	book, err := database.NewSpellbookStore(store.DB()).GetCharacterSpells(sid)
	if err != nil {
		log.Printf("ClassGrant: %s's book: %v", name, err)
		return ids
	}
	for _, id := range ids {
		for i := range book {
			if book[i].Pattern.SpellID == id {
				SendAbilityAdd(sess, 0, true, &book[i])
				SendClientMessage(sess, fmt.Sprintf(classGrantLine, book[i].Pattern.SpellName))
				break
			}
		}
	}
	log.Printf("ClassGrant: %s (class %d) learned %d spells at level %d: %v", name, class, len(ids), level, ids)
	return ids
}
