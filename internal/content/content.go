// Package content is which parts of the game a shard keeps closed for now: its
// content packs (table contentpacks) and what each names (table contentlocks),
// as the server asks it at each of its gates. It imports nothing of the
// server's, so every layer may ask.
//
// A thing is locked while ANY locked pack names it. With no pack locked, which
// is every server that never wrote a pack, the set is nil and every question
// is one atomic load.
//
// The gates, each the one place its kind goes through:
//
//	world    handlers.LoadableWorlds (every travel menu, coach, portal, gate,
//	         trigger and summon asks it), InteractHandler.travel and warp (the
//	         last word before a fee), entity.BeginWarp and place (the moves
//	         themselves), CharacterHandler.loginPlace (a login), and a sweep
//	         that sends home whoever stands in one (handlers/contentlock.go)
//	level    entity.PlayerTop (experience), entity.LevelCap (a level set)
//	race,    NewCharLocked (a creation), CharacterHandler.contentRefused (an
//	class    entry: the character keeps its name and its row), charmove, the
//	         panel's characters row; the races of our own as well in
//	         OpenCreationRaces (what a client is offered) and raceBodyLocked
//	         (an illusion's body)
//	npc      entity.applyContentHoldLocked (entity/contenthold.go)
//	quest    QuestEngine.contentRefusalLocked (its offer, marks and helper) and
//	         stepWaitsLine (one under way), both handlers/questcontent.go
//	item     rollSpawn and rollCorpse (a corpse), waresFor (a merchant), the
//	         token shops' and the Heroes' stock, GiveItemNow (anything given),
//	         recipeLocked (a product)
//	spell    EquipHandler.scribe, the Spell Archivist's grant, teachLocked,
//	         database's grants of a class's spells, charmove's
//	recipe   handlers.recipeLocked (the book, a craft, a scroll)
//	trigger  TriggerEngine.prepareRun
//	feature  FeatureLocked, below: a system of code with no rows of its own
//
// Class masteries are never locked: there is no kind for them.
package content

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Kind is what a lock's ref names.
type Kind string

// The kinds, and what each one's ref is.
const (
	World   Kind = "world"   // a world's id
	Level   Kind = "level"   // the highest level while locked
	Race    Kind = "race"    // characters.race
	Class   Kind = "class"   // characters.tclass
	NPC     Kind = "npc"     // npcs.id
	Quest   Kind = "quest"   // quests.questid
	Item    Kind = "item"    // itempattern.patternid
	Spell   Kind = "spell"   // spellpattern.spellid
	Recipe  Kind = "recipe"  // craftrecipes.id
	Trigger Kind = "trigger" // gmtriggers.slot
	Feature Kind = "feature" // a system's name (features), kept in the table as that word
)

// Kinds is every kind, in the order a listing shows them.
var Kinds = []Kind{World, Level, Race, Class, NPC, Quest, Item, Spell, Recipe, Trigger, Feature}

// The features: the systems that are code and no rows. Another is a constant and
// a name here, and FeatureLocked asked at its own gates.
//
// While one is locked nobody can catch, take or be given it, nothing speaks of
// it, and a character that has it is treated as not having it; what it has stays
// kept, and is in force again once the pack opens.
//
//	Vampire  entity.Player.vampire (the sun, the potions, the coffins),
//	         QuestEngine.vampireLocked (being made one)
//	Were     entity.wereCritLocked and QuestEngine.grant (being infected),
//	         activeLocked (an infection in force), AdvisorTalk (its cure),
//	         Mercs.wereForms (a mercenary's forms)
//	Christmas  the season (database.SeasonActive, ActiveSeasons,
//	         ActiveSeasonRewards: off whatever its row; SetSeason) and the
//	         townsfolk's lines of it (NPCDialog)
//	the first two: their abilities and forms (Set.Features): locked as spells are, so
//	         no grant gives one (kind spell); entity.StartCast's refusal,
//	         addEffectLocked, ApplyFeatures (a form worn off at a lock) and
//	         the ability list (handlers' abilityShown) for a character that has one
const (
	Vampire   int64 = 1
	Were      int64 = 2
	Christmas int64 = 3
)

var features = map[int64]string{Vampire: "vampire", Were: "were", Christmas: "christmas"}

// FeatureName is a feature's name, "" for none.
func FeatureName(f int64) string { return features[f] }

// ParseFeature is the feature of that name.
func ParseFeature(s string) (int64, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	var names []string
	for f, n := range features {
		if n == s {
			return f, nil
		}
		names = append(names, n)
	}
	slices.Sort(names)
	return 0, fmt.Errorf("%q is no feature: one of %s", s, strings.Join(names, ", "))
}

// FeatureLocked is whether a locked pack closes the feature to the character (0:
// to anyone).
func FeatureLocked(char uint32, f int64) bool {
	_, locked := LockedFor(char, Feature, f)
	return locked
}

// FeatureSpellLocked is whether the spell is an ability or a form of a feature
// closed to the character.
func FeatureSpellLocked(char uint32, spell int64) bool {
	return current.Load().FeatureSpell(spell) && !Bypassed(char)
}

// FeatureSpell is whether the spell is a locked feature's.
func (s *Set) FeatureSpell(spell int64) bool { return s != nil && s.features[spell] }

// Features has the locked features' own abilities and forms (feature to spells)
// locked too, as spells and as the features' own (FeatureSpellLocked). Call it
// before Use.
func (s *Set) Features(spells map[int64][]int64) {
	if s == nil {
		return
	}
	for f, title := range s.by[Feature] {
		for _, id := range spells[f] {
			if s.features == nil {
				s.features = map[int64]bool{}
			}
			s.features[id] = true
			if s.by[Spell] == nil {
				s.by[Spell] = map[int64]string{}
			}
			if _, ok := s.by[Spell][id]; !ok {
				s.by[Spell][id] = title
			}
		}
	}
}

// ParseKind is the kind of that name.
func ParseKind(s string) (Kind, error) {
	k := Kind(strings.ToLower(strings.TrimSpace(s)))
	if slices.Contains(Kinds, k) {
		return k, nil
	}
	return "", fmt.Errorf("%q is no kind of lock (class masteries cannot be locked): one of %s", s, KindList())
}

// KindList is the kinds as a sentence lists them.
func KindList() string {
	out := make([]string, len(Kinds))
	for i, k := range Kinds {
		out[i] = string(k)
	}
	return strings.Join(out, ", ")
}

// Pack is a content pack.
type Pack struct {
	Name, Title string
	Locked      bool
}

// Lock is one thing a pack holds.
type Lock struct {
	Pack string
	Kind Kind
	Ref  int64
}

// Set is what is locked now; never changed once made.
type Set struct {
	by map[Kind]map[int64]string // the title of a locked pack that names it
	// features is the locked features' own spells
	features map[int64]bool
	level    int    // the lowest level cap; 0 none
	title    string // of the pack that sets it
}

// Make is the set of the locks whose packs are locked; nil when none is.
func Make(packs []Pack, locks []Lock) *Set {
	titles := map[string]string{}
	for _, p := range packs {
		if p.Locked {
			t := strings.TrimSpace(p.Title)
			if t == "" {
				t = p.Name
			}
			titles[p.Name] = t
		}
	}
	s := &Set{by: map[Kind]map[int64]string{}}
	for _, l := range locks {
		t, on := titles[l.Pack]
		if !on {
			continue
		}
		if l.Kind == Level {
			if l.Ref > 0 && (s.level == 0 || int(l.Ref) < s.level) {
				s.level, s.title = int(l.Ref), t
			}
			continue
		}
		m := s.by[l.Kind]
		if m == nil {
			m = map[int64]string{}
			s.by[l.Kind] = m
		}
		if have, ok := m[l.Ref]; !ok || t < have {
			m[l.Ref] = t
		}
	}
	if len(s.by) == 0 && s.level == 0 {
		return nil
	}
	return s
}

// Refs is what of a kind is locked. The map is the set's own: read it only.
func (s *Set) Refs(k Kind) map[int64]string {
	if s == nil {
		return nil
	}
	return s.by[k]
}

var (
	current atomic.Pointer[Set]
	gen     atomic.Uint64

	bypassMu sync.Mutex
	bypass   atomic.Pointer[map[uint32]int64] // character -> its account; nil or empty: none
)

// Use makes s what is locked from now on.
func Use(s *Set) {
	current.Store(s)
	gen.Add(1)
}

// Now is what is locked; nil for nothing.
func Now() *Set { return current.Load() }

// Gen changes with every Use and every bypass: what is kept of an answer
// stands while it does.
func Gen() uint64 { return gen.Load() }

// Locked is whether the thing is locked, and the title of a pack that locks it.
func Locked(k Kind, ref int64) (title string, locked bool) {
	s := current.Load()
	if s == nil {
		return "", false
	}
	title, locked = s.by[k][ref]
	return title, locked
}

// LockedFor is Locked for a character: never for one whose GM set the locks
// aside on it (Bypassed).
func LockedFor(char uint32, k Kind, ref int64) (title string, locked bool) {
	title, locked = Locked(k, ref)
	if locked && Bypassed(char) {
		return "", false
	}
	return title, locked
}

// LevelCap is the highest level while a pack locks the levels past it; 0 for no
// lock.
func LevelCap() (level int, title string) {
	if s := current.Load(); s != nil {
		return s.level, s.title
	}
	return 0, ""
}

// SetBypass sets the locks aside for one character of a GM's (off), or puts
// them back. It lasts until put back or the server's next start, so a server
// always starts with everyone under its locks.
func SetBypass(char uint32, account int64, on bool) {
	bypassMu.Lock()
	defer bypassMu.Unlock()
	next := map[uint32]int64{}
	if old := bypass.Load(); old != nil {
		for c, a := range *old {
			next[c] = a
		}
	}
	if on {
		next[char] = account
	} else {
		delete(next, char)
	}
	bypass.Store(&next)
	gen.Add(1)
}

// Bypassed is whether the locks are set aside for the character.
func Bypassed(char uint32) bool {
	m := bypass.Load()
	if m == nil || char == 0 {
		return false
	}
	_, on := (*m)[char]
	return on
}

// AccountBypassed is whether the locks are set aside for any character of the
// account (a creation: the character is not yet one).
func AccountBypassed(account int64) bool {
	m := bypass.Load()
	if m == nil {
		return false
	}
	for _, a := range *m {
		if a == account {
			return true
		}
	}
	return false
}

// NewCharLocked is why a character of the race and class cannot be made, "" when
// it can: a locked race's or class's. account's GM may have set the locks aside
// on one of its characters.
func NewCharLocked(account int64, race, class int) string {
	if AccountBypassed(account) {
		return ""
	}
	if title, on := Locked(Race, int64(race)); on {
		return fmt.Sprintf("race %d is locked (%s)", race, title)
	}
	if title, on := Locked(Class, int64(class)); on {
		return fmt.Sprintf("class %d is locked (%s)", class, title)
	}
	return ""
}
