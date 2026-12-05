package entity

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func TestRazealCombatProfile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "tools", "guidegaps", "razeal.json"))
	if err != nil {
		t.Fatal(err)
	}
	type raidTemplate struct {
		Name       string
		Class      int
		Level      int
		HPPct      int `json:"hp_pct"`
		Melee      int
		Crit       int
		ResistKind string `json:"resist_kind"`
		ResistPct  int    `json:"resist_pct"`
		Abilities  []database.TemplateAbility
	}
	type raidSpell struct {
		ID      int
		Name    string
		Line    string
		Cast    int
		Effects json.RawMessage
	}
	var seed struct {
		Templates []raidTemplate
		Spells    []raidSpell
	}
	if err := json.Unmarshal(data, &seed); err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(seed.Templates, func(template raidTemplate) bool {
		return template.Name == "razeal moloch"
	})
	if index < 0 {
		t.Fatal("the combat template is missing")
	}
	profile := seed.Templates[index]
	if profile.Level != 68 || profile.Crit != 0 {
		t.Fatalf("unexpected level or standalone crit: %+v", profile)
	}
	w := NewWorld()
	// Both shards' level 68 interpolates these level rows. A level 60 warrior
	// facing level 68 takes the +8 con and the class's 85% melee share.
	w.balance = NewBalance(
		[]database.BalanceLevel{{Level: 60, DamagePct: 160, ConPct: 100}, {Level: 70, DamagePct: 160, ConPct: 100}},
		[]database.BalanceCon{{Diff: 8, DamagePct: 230}},
	).WithClassLevels([]database.BalanceClassLevel{{Class: 0, Level: 60, MeleeTakenPct: 85}})
	n := &NPC{Level: profile.Level, Class: profile.Class, tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: profile.Melee}}}
	_, _, _, hits := npcRound(n)
	if !slices.Equal(hits, []time.Duration{0, time.Second, 2 * time.Second, 3 * time.Second}) {
		t.Fatalf("Razeal's swing is %v, want four hits a second apart", hits)
	}
	p := &Player{Class: 0, Level: 60, AC: 4818, HP: 13222, MaxHP: 13222}
	dice := rand.New(rand.NewSource(48))
	low, high := 1<<30, 0
	for range 500 {
		hit := w.npcHitPlayerLocked(n, p, npcMeleeOn(n, p, dice.Intn))
		low, high = min(low, hit), max(high, hit)
	}
	t.Logf("Razeal's modeled melee on a 4,818 AC warrior: %d–%d", low, high)
	if low < 1400 || high < 2300 || high > 2800 {
		t.Errorf("melee outside the filmed tank tuning envelope: %d–%d", low, high)
	}

	spells := map[int]CastSpell{460: rootSpell()}
	for _, spell := range seed.Spells {
		spells[spell.ID] = wbSpell(spell.ID, 60, 1, spell.Name, string(spell.Effects))
	}
	casts := 0
	for _, ability := range profile.Abilities {
		if ability.Kind == database.AbilityMeleeKind {
			continue // armor uses the damage resolver, not a spell cast
		}
		casts++
		spell := spells[ability.SpellID]
		binds := templateKindTakes(ability.Kind, &spell)
		if ability.Kind == database.AbilityDebuff {
			binds = debuffStats(&spell) // pinned debuffs use the template loader's separate check
		}
		if !binds || ability.Every <= 0 {
			t.Errorf("ability cannot bind its spell: %+v", ability)
		}
		hit, _ := templateFigure(spell.Def.Effects, 100)
		switch ability.Kind {
		case database.AbilityAoE:
			if hit != 900 || ability.Every != 7 || spell.Area.Radius != 30 {
				t.Errorf("area spell hit %d, radius %g, every %g s", hit, spell.Area.Radius, ability.Every)
			}
		case database.AbilityNuke:
			if hit != 2000 || len(spell.Def.Effects) != 2 || spell.Def.Effects[0].Resist == spell.Def.Effects[1].Resist {
				t.Errorf("Wrath does not have two damage channels totalling 2,000: %+v", spell.Def.Effects)
			}
		case database.AbilityRoot, database.AbilityDebuff:
			// templateKindTakes checks that the effects match the named ability.
		default:
			t.Errorf("unexpected ability %q", ability.Kind)
		}
	}
	if casts != 4 {
		t.Fatalf("Razeal has %d casts, want area damage, nuke, debuff and root", casts)
	}

	r := newTemplateRig(t)
	write := func(query string, args ...any) {
		t.Helper()
		if _, err := r.db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, spell := range append(seed.Spells, raidSpell{ID: 460, Name: "Root", Line: "Target, Root, 36sec", Cast: 3}) {
		write(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast,
			eqprequire, spellname, spelldesc) VALUES (?, 60, 0, 0, 16880, ?, 0, 0, 0, 1, 0, 0, ?, '')`, spell.ID, spell.Cast, spell.Name)
		write(`INSERT INTO spelleffect (spellid, line, fxdict, source, effects) VALUES (?, ?, 0, 'test', ?)`, spell.ID, spell.Line, string(spell.Effects))
	}
	abilities, err := json.Marshal(profile.Abilities)
	if err != nil {
		t.Fatal(err)
	}
	write(`INSERT INTO classtemplates (name, class, hp_pct, melee_pct, resist_kind, resist_pct, abilities) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		profile.Name, profile.Class, profile.HPPct, profile.Melee, profile.ResistKind, profile.ResistPct, string(abilities))
	guard := r.npc("Gnoll Guard")
	// Both shards' untemplated level-68 base yields 399,923 with the old 2188%.
	guard.Level, guard.HP, guard.MaxHP = profile.Level, 18278, 18278
	r.assign("gnoll guard", profile.Name)
	if guard.tmpl == nil || len(guard.tmpl.problems) != 0 {
		t.Fatalf("runtime Razeal template load: %+v", guard.tmpl)
	}
	if guard.MaxHP != 1999979 || guard.HP != guard.MaxHP {
		t.Errorf("health %d/%d, want the closest template value to 2,000,000", guard.HP, guard.MaxHP)
	}
	for _, resist := range []Stat{StatAR, StatFR, StatCR, StatDR, StatLR, StatPR, StatMind} {
		want := -700
		if resist == StatAR || resist == StatFR {
			want = -300
		}
		if got := creatureResists(resist, guard, -1000, r.at(0)); got != want {
			t.Errorf("resist %v took %d of 1,000, want %d", resist, -got, -want)
		}
	}
	if got := creatureResists(StatNone, guard, -1000, r.at(0)); got != -1000 {
		t.Errorf("untyped magic took %d of 1,000, want 1,000", -got)
	}

	for _, attack := range []byte{1, 5, 3, 0} { // slashing, piercing, crushing, unarmed
		attacker := &Player{Level: 60, PrimaryType: attack}
		quad := 0
		for hit := 1; hit <= 4; hit++ {
			attacker.RoundHits = hit
			quad += playerHitOf(attacker, guard, dice.Intn, func(*Player, *NPC) (int, int, int) { return 1000, 1000, 1000 })
		}
		if quad != 3000 {
			t.Errorf("attack type %d landed %d of a 4,000-damage quad, want 3,000", attack, quad)
		}
	}

	tank, sess := r.player("Tank", guard.X+2, guard.Z)
	near, _ := r.player("Nearby", guard.X+5, guard.Z)
	far, _ := r.player("Far", guard.X+95, guard.Z)
	tank.Level, near.Level, far.Level = 60, 60, 60
	tank.AC, tank.Sta, tank.Agi = 4818, 110, 110
	noResist(t)
	r.fight(guard, tank.ServerID)
	for d := time.Duration(0); d < 24*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
	}
	if near.HP >= near.MaxHP || far.HP != far.MaxHP {
		t.Errorf("area hit reached nearby HP %d/%d, far HP %d/%d", near.HP, near.MaxHP, far.HP, far.MaxHP)
	}
	if got := strings.Join(linesOf(drain(sess)), "\n"); !strings.Contains(got, "Razeal's Wrath") {
		t.Error("the split nuke did not land on the tank")
	}
	if !tank.hasEffect(905022) || tank.StatNow(StatSta) != 70 || tank.StatNow(StatAgi) != 70 {
		t.Errorf("the tank's STA/AGI are %d/%d, want 70/70 after Weakening", tank.StatNow(StatSta), tank.StatNow(StatAgi))
	}
	if !tank.hasEffect(460) || tank.SpeedNow() != 0 {
		t.Error("Razeal never rooted the tank")
	}
}
