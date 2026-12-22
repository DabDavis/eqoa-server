package handlers

import (
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// automation.go — what a client may do for its player by itself, on a shard
// with world.automation_limits (jibrish, 2026-12-22, for Vanilla and its
// relaunch: "Auto cast and the macro system is too crazy, especially with
// autoloot", people "straight up automating their groups"). There a client:
//
//   - casts by itself only a buff on its player alone, a buff on its pet and
//     an alchemist's recipe, by what the spell does here (entity/automationkind.go);
//     never an attack, a heal, a group's spell or a summoning;
//   - takes no target and empties no corpse by itself;
//   - runs no macro past its trigger (Press To Toggle) and repeats none (Frequency).
//
// Its other additions stay (world.vanilla_ui is another switch), and every
// spell is cast by hand as ever. The client keeps the rule: an auto-cast comes
// here as a press does (entity/afk.go), so a changed client or a program
// outside it is not stopped.
//
// A GM lets a player keep a feature by hand (table autoexempt, gmweb/ops_automation.go: a
// player with a disability; "exempt some features for players with
// disabilities, manually"). It holds for one of the account's characters at a
// time, the last to come into the world, so it runs no boxed group. A change
// reaches a player in the world within automationEvery.
//
// A vanilla from before protocol.OpcodeAutomation knows only OpcodeVanillaUI's
// auto-cast bit, so it is sent that too: all its automation but its macros is
// off (and the four small things that bit takes with it) until it updates.
//
// Unset (the default, Heirloom's), nothing here is sent.

const automationEvery = 5 * time.Second

// What is off, a bit each (vanilla's `settings::automation`, the same bits).
const (
	AutomationAttacks     uint32 = 1 << 0
	AutomationHeals       uint32 = 1 << 1
	AutomationGroupSpells uint32 = 1 << 2
	AutomationPetSummons  uint32 = 1 << 3
	AutomationTarget      uint32 = 1 << 4
	AutomationLoot        uint32 = 1 << 5
	AutomationMacroToggle uint32 = 1 << 6
	AutomationMacroRepeat uint32 = 1 << 7

	automationAll uint32 = 1<<8 - 1
)

// automationFeatures are the features by the name a GM exempts one with.
var automationFeatures = map[string]uint32{
	"attacks": AutomationAttacks, "heals": AutomationHeals, "group_spells": AutomationGroupSpells,
	"pet_summons": AutomationPetSummons, "auto_target": AutomationTarget, "auto_loot": AutomationLoot,
	"macro_toggle": AutomationMacroToggle, "macro_repeat": AutomationMacroRepeat,
}

// AutomationFeatures are the names a GM may exempt, in order.
func AutomationFeatures() []string {
	out := make([]string, 0, len(automationFeatures))
	for f := range automationFeatures {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b string) int { return int(automationFeatures[a]) - int(automationFeatures[b]) })
	return out
}

// automationLimits is world.automation_limits' keeper, nil where it is unset.
var automationLimits atomic.Pointer[Automation]

// AutomationLimits reports world.automation_limits.
func AutomationLimits() bool { return automationLimits.Load() != nil }

// automationTold is what a session's client was last told.
type automationTold struct {
	off  uint32
	char uint32
}

// Automation keeps the limits.
type Automation struct {
	db    *database.SQLiteDB
	store *database.SpellbookStore
	gw    *entity.World

	mu     sync.Mutex
	came   map[*session.Session]uint64 // the order the sessions came in
	last   uint64
	told   map[*session.Session]automationTold
	kinds  map[int]entity.AutoKind
	kindAt time.Time
}

// SetAutomationLimits turns the limits on (world.automation_limits), or with a
// nil db off.
func SetAutomationLimits(db *database.SQLiteDB, gw *entity.World) *Automation {
	if db == nil {
		automationLimits.Store(nil)
		return nil
	}
	a := &Automation{db: db, store: database.NewSpellbookStore(db), gw: gw,
		came: map[*session.Session]uint64{}, told: map[*session.Session]automationTold{}, kinds: map[int]entity.AutoKind{}}
	automationLimits.Store(a)
	return a
}

// Run keeps the players in the world told for as long as the server runs.
func (a *Automation) Run() {
	for range time.Tick(automationEvery) {
		a.pass(nil)
	}
}

// sendAutomation tells the session's client the limits (at a world entry and a
// keep restart's resume), where there are any.
func sendAutomation(sess *session.Session) {
	if a := automationLimits.Load(); a != nil {
		a.pass(sess)
	}
}

// pass tells each client in the world whose limits changed since it was told,
// and again whatever they are.
func (a *Automation) pass(again *session.Session) {
	exempt := map[int]uint32{}
	rows, err := a.db.AutomationExempt()
	if err != nil {
		log.Printf("Automation: the exemptions: %v", err) // everyone's limits whole
	}
	for _, r := range rows {
		exempt[r.AccountID] |= automationFeatures[r.Feature]
	}
	in := map[*session.Session]uint32{}
	if a.gw != nil && a.gw.SessionManager != nil {
		a.gw.SessionManager.ForEach(func(s *session.Session) bool {
			if s.CharacterInWorld() {
				if p := a.gw.SessionPlayer(s); p != nil {
					in[s] = p.CharServerID
				}
			}
			return true
		})
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	for s := range a.came {
		if _, ok := in[s]; !ok {
			delete(a.came, s)
			delete(a.told, s)
		}
	}
	if again != nil {
		delete(a.told, again)
	}
	holder := map[int]*session.Session{} // by account, the last to come
	for s := range in {
		if a.came[s] == 0 {
			a.last++
			a.came[s] = a.last
		}
		if h := holder[s.AccountID()]; h == nil || a.came[s] > a.came[h] {
			holder[s.AccountID()] = s
		}
	}
	for s, char := range in {
		if !s.BugReports() {
			continue // a PS2, or not answered yet
		}
		want := automationTold{off: automationAll, char: char}
		if holder[s.AccountID()] == s {
			want.off &^= exempt[s.AccountID()]
		}
		if was, ok := a.told[s]; ok && was == want {
			continue
		}
		book, err := a.store.GetCharacterSpells(char)
		if err != nil {
			log.Printf("Automation: character %d's book: %v", char, err)
			continue // told at the next pass
		}
		a.told[s] = want
		a.send(s, want.off, true, book)
		if want.off != automationAll {
			log.Printf("Automation: account %d's character %d is exempt from %#x", s.AccountID(), char, automationAll&^want.off)
		}
	}
}

// automationLearned names a spell just put in the session's book.
func automationLearned(sess *session.Session, e *database.CharSpellEntry) {
	a := automationLimits.Load()
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if was, ok := a.told[sess]; ok {
		a.send(sess, was.off, false, []database.CharSpellEntry{*e})
	}
}

// send is the message, a part at a time. Must be called with a.mu held.
func (a *Automation) send(s *session.Session, off uint32, first bool, book []database.CharSpellEntry) {
	var flags byte
	if first {
		flags |= protocol.AutomationFirst
	}
	if !s.OG() && !VanillaUI() {
		flags |= protocol.AutomationSplits
	}
	for {
		n := min(len(book), protocol.AutomationPart)
		queueReliable(s, protocol.OpcodeAutomation, buildAutomation(flags, off, book[:n], a.kindOf))
		book, flags = book[n:], flags&^protocol.AutomationFirst
		if len(book) == 0 {
			return
		}
	}
}

func buildAutomation(flags byte, off uint32, spells []database.CharSpellEntry, kind func(*database.SpellPatternRecord) entity.AutoKind) []byte {
	return build(protocol.OpcodeAutomation, 10+5*len(spells), func(w *buffer.Writer) {
		w.WriteByte(1)
		w.WriteByte(flags)
		w.WriteUint32(off)
		w.WriteUint16(uint16(len(spells)))
		for i := range spells {
			w.WriteUint32(uint32(spells[i].Pattern.SpellID))
			w.WriteByte(byte(kind(&spells[i].Pattern)))
		}
	})
}

// kindOf is a spell's kind as a cast of it would read it now, kept a few
// minutes. Must be called with a.mu held.
func (a *Automation) kindOf(sp *database.SpellPatternRecord) entity.AutoKind {
	if time.Since(a.kindAt) > 5*time.Minute {
		clear(a.kinds)
		a.kindAt = time.Now()
	}
	if k, ok := a.kinds[sp.SpellID]; ok {
		return k
	}
	row, _, err := a.store.SpellEffectRow(sp.SpellID)
	if err != nil {
		log.Printf("Automation: %q's effect: %v", sp.SpellName, err)
		return entity.AutoOther // not allowed until it can be read
	}
	spell := entity.SpellOfRow(sp, 0, row.Line, row.Effects, row.FX)
	area, ok, err := a.store.SpellArea(sp.SpellID)
	if err != nil {
		log.Printf("Automation: %q's area: %v", sp.SpellName, err)
		return entity.AutoOther
	}
	if ok {
		spell.Area = spell.Area.With(entity.AreaRule{Centre: area.Centre, Radius: float32(area.Radius), Max: area.MaxTargets, Cone: float32(area.Cone)})
	}
	k := entity.AutoKindOf(&spell)
	a.kinds[sp.SpellID] = k
	return k
}
