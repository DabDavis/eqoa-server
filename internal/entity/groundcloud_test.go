package entity

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// cloudRig is a boss whose template lays a cloud when its burst (spell 9001) lands.
type cloudRig struct {
	*setHPRig
	burst *CastSpell
}

func cloudAbility() database.TemplateAbility {
	return database.TemplateAbility{Kind: database.AbilityCloud, SpellID: 9001, Name: "Test Cloud", Damage: 1400, TickAtCap: 350,
		Resist: "AR", Every: 2.5, TickFor: 15, Radius: 40}
}

func newCloudRig(t *testing.T, a database.TemplateAbility) *cloudRig {
	t.Helper()
	list := []database.TemplateAbility{{Kind: database.AbilityAoE, SpellID: 9001, Every: 30}, a}
	if err := database.CheckTemplateAbilities(list); err != nil {
		t.Fatal(err)
	}
	r := &cloudRig{setHPRig: newSetHPRig(t, database.TemplateAbility{Kind: database.AbilitySelfDoT, Damage: 1, Every: 3600, First: 3600}),
		burst: &CastSpell{SpellID: 9001, Name: "Test Burst"}}
	r.boss.tmpl = &ClassTemplate{clouds: []database.TemplateAbility{a}}
	r.boss.fight()
	r.p.HP, r.p.MaxHP = 20000, 20000
	return r
}

// land lands the boss's burst now, through the templates' landing (templateSystem).
func (r *cloudRig) land() {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.npcCasts = append(r.w.npcCasts, &npcCast{npc: r.boss, tmpl: r.boss.tmpl, spell: r.burst, target: r.p.ServerID, lands: r.now, pct: 100})
	r.w.templateSystem(r.now)
}

func (r *cloudRig) tick(d time.Duration) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.groundCloudSystem(r.now.Add(d))
}

func (r *cloudRig) bodies() int {
	n := 0
	for _, npc := range r.w.NPCs {
		if npc.isCloud() {
			n++
		}
	}
	return n
}

// Board #706: its burst lands and a cloud is left where the boss stands. Each 2.5 s each player in
// it takes 1,400 AR at no resist and 350 at the cap; one 50 off takes nothing; nothing before the
// first tick. Its line names the cloud.
func TestACloudTicksAtNoResistAndAtTheCap(t *testing.T) {
	resistRand = func() float64 { return 0.5 } // a resist at the cap holds
	defer func() { resistRand = rand.Float64 }()
	r := newCloudRig(t, cloudAbility())
	capped, cappedSess := r.player(1002, "Capped", 20000, 1020, 1000)
	capped.ArcaneR = ResistCap
	far, _ := r.player(1003, "Far", 20000, 1060, 1000)
	r.land()
	if len(r.w.clouds) != 1 {
		t.Fatalf("%d clouds laid, want 1", len(r.w.clouds))
	}
	r.tick(2400 * time.Millisecond)
	if r.p.HP != 20000 || capped.HP != 20000 {
		t.Fatalf("a tick before its first: %d, %d", r.p.HP, capped.HP)
	}
	r.tick(2500 * time.Millisecond)
	if r.p.HP != 20000-1400 || capped.HP != 20000-350 || far.HP != 20000 {
		t.Fatalf("no AR %d (want 18600), at the cap %d (want 19650), 60 off %d (want 20000)", r.p.HP, capped.HP, far.HP)
	}
	var figs []int
	line := false
	for _, m := range drain(cappedSess) {
		switch op := opOfMsg(m); {
		case op == protocol.OpcodeDamageIndication && len(m) >= 7:
			figs = append(figs, int(int32(zigzagDecode(m[6:]))))
		case op == protocol.OpcodeColoredChat || op == protocol.OpcodeClientMessage:
			line = line || strings.Contains(chatText(m), "dreadnaught's Test Cloud hits you for 350")
		}
	}
	if len(figs) != 1 || figs[0] != -350 || !line {
		t.Fatalf("the capped player's figures %v (want [-350]), its line %v", figs, line)
	}
}

// Six ticks in its 15 s, the last at its end; then it is gone. It stays where it was laid when its
// boss moves.
func TestACloudLastsItsLifeWhereItWasLaid(t *testing.T) {
	r := newCloudRig(t, cloudAbility())
	r.land()
	r.boss.X += 200 // it walks off: the cloud stays
	for k := 1; k <= 6; k++ {
		r.tick(time.Duration(k) * 2500 * time.Millisecond)
	}
	if want := 20000 - 6*1400; r.p.HP != want {
		t.Fatalf("after its life HP %d, want %d (six ticks)", r.p.HP, want)
	}
	if len(r.w.clouds) != 0 {
		t.Fatal("the cloud is still up after its life")
	}
	r.tick(17500 * time.Millisecond)
	if want := 20000 - 6*1400; r.p.HP != want {
		t.Fatalf("a tick after its life: HP %d", r.p.HP)
	}
}

// One who steps out takes nothing; back in, the next tick hits again.
func TestACloudSparesWhoStepsOutAndHitsWhoComesBack(t *testing.T) {
	r := newCloudRig(t, cloudAbility())
	r.land()
	r.tick(2500 * time.Millisecond)
	if r.p.HP != 18600 {
		t.Fatalf("first tick: HP %d", r.p.HP)
	}
	r.p.X = 1100
	r.tick(5000 * time.Millisecond)
	if r.p.HP != 18600 {
		t.Fatalf("out of it: HP %d, want 18600", r.p.HP)
	}
	r.p.X = 1000
	r.tick(7500 * time.Millisecond)
	if r.p.HP != 17200 {
		t.Fatalf("back in: HP %d, want 17200", r.p.HP)
	}
}

// It goes at once when its boss dies, and when its fight ends (it went home, it reset).
func TestACloudGoesWithItsBossOrItsFight(t *testing.T) {
	a := cloudAbility()
	a.Model, a.Size, a.Count = 0x6E5E0E2A, 10, 3
	r := newCloudRig(t, a)
	r.land()
	if n := r.bodies(); n != 3 {
		t.Fatalf("%d bodies stand in it, want 3", n)
	}
	r.boss.Dead = true
	r.tick(2500 * time.Millisecond)
	if r.p.HP != 20000 || len(r.w.clouds) != 0 || r.bodies() != 0 {
		t.Fatalf("after its death: HP %d, %d clouds, %d bodies", r.p.HP, len(r.w.clouds), r.bodies())
	}

	r = newCloudRig(t, a)
	r.land()
	r.boss.endTemplateFight() // home, or reset
	r.tick(2500 * time.Millisecond)
	if r.p.HP != 20000 || len(r.w.clouds) != 0 || r.bodies() != 0 {
		t.Fatalf("after its fight: HP %d, %d clouds, %d bodies", r.p.HP, len(r.w.clouds), r.bodies())
	}
}

// Its bodies are never a target: the NPC bit, the monkey's channel, no hate, an ally's face.
func TestACloudsBodiesAreNeverATarget(t *testing.T) {
	a := cloudAbility()
	a.Model, a.Size = 0x6E5E0E2A, 20
	r := newCloudRig(t, a)
	r.land()
	var b *NPC
	for _, npc := range r.w.NPCs {
		if npc.isCloud() {
			b = npc
		}
	}
	if b == nil || b.NPCType&0x80 == 0 || b.ModelID != int64(int32(0x6E5E0E2A)) || b.Size != 20 || b.X != r.boss.X || b.Z != r.boss.Z {
		t.Fatalf("its body: %+v", b)
	}
	if buf := SerializeNPCUpdate(0, b); buf[26] != 0 || buf[143] != 0 {
		t.Fatal("its body's channel is selectable")
	}
	r.w.mu.Lock()
	fam := r.w.isFamiliarIDLocked(b.ServerID)
	r.w.mu.Unlock()
	if !fam {
		t.Fatal("its body may be put on a hate list")
	}
}

// A player's pet in it is hit as the burst hits it; a creature of no one's is not.
func TestACloudHitsAPlayersPetNotACreature(t *testing.T) {
	r := newCloudRig(t, cloudAbility())
	pet := r.f().npc(3202, "a pet", 40, creationBody, 1005, 1005)
	pet.HP, pet.MaxHP, pet.Owner, pet.Temporary = 5000, 5000, r.p.ServerID, true // as a summoned one
	fileByHand(r.w, pet)
	wild := r.f().npc(3203, "a rat", 40, creationBody, 1005, 995)
	wild.HP, wild.MaxHP = 5000, 5000
	r.land()
	r.tick(2500 * time.Millisecond)
	if pet.HP >= 5000 || wild.HP != 5000 {
		t.Fatalf("pet %d (want hit), wild %d (want 5000)", pet.HP, wild.HP)
	}
}

// Only its own spell lays it: another spell's landing lays none, and a template without the
// ability (a copy bound to its own template) lays none.
func TestACloudFollowsItsSpellAlone(t *testing.T) {
	r := newCloudRig(t, cloudAbility())
	r.burst = &CastSpell{SpellID: 9002, Name: "Other"}
	r.land()
	if len(r.w.clouds) != 0 {
		t.Fatal("another spell laid it")
	}
	r = newCloudRig(t, cloudAbility())
	r.boss.tmpl = &ClassTemplate{}
	r.boss.fight()
	r.land()
	if len(r.w.clouds) != 0 {
		t.Fatal("a template without it laid it")
	}
}

// The abilities column a cloud is set by: the burst and its chained half, then the cloud. Fields of
// another kind's, or none of its spell, are refused.
func TestACloudsAbilitiesParse(t *testing.T) {
	list, err := database.ParseTemplateAbilities(`[{"kind":"aoe","spell_id":9001,"every":30,"first":30,"cast":3},{"kind":"aoe","spell_id":9002,"chain":true},` +
		`{"kind":"cloud","spell_id":9001,"name":"Test Cloud","damage":1400,"tick_at_cap":350,"resist":"AR","every":2.5,"tick_for":15,"radius":40,"model":1851657770,"size":30,"count":1}]`)
	if err != nil || len(list) != 3 || list[2].Model != 0x6E5E0E2A {
		t.Fatalf("%v %+v", err, list)
	}
	for _, bad := range []string{
		`[{"kind":"cloud","damage":1400,"radius":40}]`,
		`[{"kind":"cloud","spell_id":9001,"damage":1400,"radius":40,"first":3}]`,
		`[{"kind":"cloud","spell_id":9001,"damage":1400,"radius":40,"tick_at_cap":350}]`,
		`[{"kind":"cloud","spell_id":9001,"damage":1400,"radius":0}]`,
		`[{"kind":"nuke","model":5}]`,
	} {
		if _, err := database.ParseTemplateAbilities(bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}
