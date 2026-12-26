package handlers

import (
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// The Plane of Sky's passages (petition 1608, at the second
// isle of rain's essence: "This needs to ask for a key from the boss and then
// teleport people to the next island"; petition 1612, at Granavik: "after
// granavik dies he needs to drop 20 keys, and open a portal to the next island
// called Rain Key 3"). Each isle's essence asks for a key of its isle and sends
// the player on to the next isle, the group standing by it along (moveGroup,
// as the Teleporter's trips were until petition 1938): the giver's key, which
// it keeps (KeepKey: Heirloom petitions 3563, 3584), takes the giver and the
// group. The keys of the main isle's essences are the ones Liztin Misseliania
// sells (rain key, sun key, key of the ancients) and the snow key the Mark of
// the Majestic gives (petitions 2077-2079); every other
// isle's is its boss's, twenty on its corpse (tools/sky_keys_20261111.py, the
// set sky-keys: the isle's boss is the one whose shard the guide's chain has
// it drop, Granavik for the third isle of rain as a GM named him, the Arch
// Bishop Lancel for the third of night, which has none). The order of the
// isles is EQOA-Data's Portal/plane-of-sky guide's (Rain 1-5, Day 1-4, Night
// 1-5, Snow 1 from the main isle, Snow 2-4 after Snow 1's jump, Desolation
// 1-4), each last isle's essence to the Isle of Wonder. A landing was measured over the ground and walls
// files of world 4 and its creatures (2026-11-11): on the isle's own open
// ground, no creature within 40 (DefaultAggroRadius is 30), out of the water,
// under the sky; where the guide says where one comes in, there ("Talk to
// Trixie Longwings", the aviaks' lower hut, the far side of the fourth isle of
// rain from its portal, "Chimareon spawns far ahead of where you ported in",
// Night 5's ledge above King Ruthra's pyramid), else the spot nearest the old
// quest trip's or farthest from the isle's own way out.
//
// The chains' quest steps at an essence (the steps the passage lists) are done
// by the passage alone, with the key: the quests' own trips were taken off
// them (the same set), so they no longer send a player on without one. A
// quest step at an essence the passages do not list (the snow chain's way
// back to the igloo village) goes as its quest has it. A player without the
// key is offered the essence's other trips (waysender.go: a finished chain's
// way back to its first isle), else told what it wants.

// skyPass is one essence's passage.
type skyPass struct {
	// NPC is its name; X, Z its spawn (a passage of a name with several of
	// it: the essence within skyPassReach of the spot); 0, 0 any of the name
	NPC  string
	X, Z float32
	// Key is the item it takes, by name (records' ids differ by shard); ""
	// none: it takes anyone who asks (Watrya's isle's essence of day)
	Key string
	// To is the place, At where it lands
	To string
	At wayPlace
	// Steps are the quest steps (quest, step) it does; StepsAs the NPC
	// name they are at (the portal does the essence's), "" its own
	Steps   [][2]int
	StepsAs string
	// Back is its way back for a player of a chain who still has business
	// behind it (nil none)
	Back *skyBack
	// KeepKey: the key shown, not taken, so one key opens its passage every
	// run. First the main isle's essences (Heirloom petition 3563: "the essence
	// of rain of the main island shouldn't consume the rain key when you port
	// to the 1st island"; the chains' own steps there show it, quests 101301,
	// 101304, 101306 step 2: petfix_3563_main_isle_keys_20261128.py), then every
	// isle's (Heirloom petition 3584: "when you port from rain chain in PoS
	// island 1 to island 2 it shouldn't take the key away"; the isles' steps
	// there are talk steps): every passage with a key keeps it
	KeepKey bool
	// OldKey is the key's name before Heirloom petition 3564 renamed the rain
	// isles' keys for their isles' shards (Rain Key 1 the Key of Drizzle, as
	// Artiokanis drops the Shard of Drizzle): a key still under it is taken
	// too, so the rename (petfix_3564_rain_key_names_20261128.py) may land
	// before or after this build; "" none
	OldKey string
	// Earned is a quest step the passage waits on (quest, step): it takes no one,
	// key or not, who has not done it (on the quest past it, or the quest
	// finished), saying EarnedSay (Heirloom petition 3588: the second isle of
	// rain's essence opens once Sterie Glitterlight is seen safely through the
	// maze, quest 101302 step 3, done by trigger "Rain 2: Kaglanor", and Trixie
	// Longwings told, step 4; the essence's own step is 5); zero none
	Earned    [2]int
	EarnedSay string
	// Boss is the isle's boss whose death the passage waits on: it takes no
	// one, key or not, who has not been credited with the boss's kill (the
	// player's own, or as one of its kill group) within skyBossWithin
	// (Heirloom petition 3562: "you should not be able to port from island 1
	// to island two until you kill Artiokanis ... the essence shouldn't accept
	// your key while he is alive or before he spawns"); "" none
	Boss string
}

// skyBossWithin is how long a boss's kill opens its passage: the trigger that
// raises Artiokanis gives its run two hours (gmtriggers "Rain 1: Artiokanis").
const skyBossWithin = 2 * time.Hour

// skyBossKills is, by character and boss name (folded), when the character
// was last credited with the boss's kill (noteSkyBossKill).
var skyBossKills sync.Map // skyBossKey -> time.Time

type skyBossKey struct {
	char uint32
	boss string
}

// skyBosses is the passages' bosses, folded.
var skyBosses = func() map[string]bool {
	out := map[string]bool{}
	for _, p := range skyPasses {
		if p.Boss != "" {
			out[strings.ToLower(p.Boss)] = true
		}
	}
	return out
}()

// noteSkyBossKill is the World's kill hook (QuestEngine.Start): a passage's
// boss's death credited to each of its kill's players.
func noteSkyBossKill(k entity.KillCredit) {
	boss := strings.ToLower(strings.TrimSpace(k.NPCName))
	if !skyBosses[boss] {
		return
	}
	at := k.Died
	if at.IsZero() {
		at = time.Now()
	}
	for _, kp := range k.Players {
		skyBossKills.Store(skyBossKey{kp.ServerID, boss}, at)
	}
}

// skyBossKilled is whether the character was credited with the boss's kill
// within skyBossWithin of now.
func skyBossKilled(char uint32, boss string, now time.Time) bool {
	v, ok := skyBossKills.Load(skyBossKey{char, strings.ToLower(strings.TrimSpace(boss))})
	return ok && now.Sub(v.(time.Time)) <= skyBossWithin
}

// skyBack is a passage's way back: a player who has not done step Done of
// Quest (StepDone: on it past that step, or finished it once) is taken, with no
// key, to At (To its name) instead of on.
type skyBack struct {
	Quest, Done int
	To          string
	At          wayPlace
}

// skyRain3Arrival is the third isle of rain's arrival, where its second isle's
// essence lands: the way out of the boss's cave for a player who has not yet
// brought her black gem to the isle's hut (quest 101303 step 4). The cave has no
// walk up (petition 2451, when this sent the player to the hut itself); the
// owner's board answer of 2026-12-01 has the cave's essence take such a player
// to the isle's arrival, and on with the key once the gem is turned in.
var skyRain3Arrival = &skyBack{Quest: 101303, Done: 4, To: "the third isle of rain",
	At: wayPlace{World: 4, X: 4397.54, Y: 110.80, Z: 4559.93, Facing: 1.10}}

// skyPassReach is how near its spot an essence of a name stands.
const skyPassReach = 20

// skyIsleOfWonder is where each chain's last essence lands: where the GM stood
// for the Teleporter's Plane of Sky (petition 1605).
var skyIsleOfWonder = wayPlace{World: 4, X: 5000.09, Y: 333.54, Z: 4998.23, Facing: 3.068}

var skyPasses = []skyPass{
	// the chain of rain: the main isle's essence, over the bridge north-west
	// lands on the isle's north tip, the side facing the main isle (Heirloom petition 3046: "it took me right to
	// where the end guy is"): Artiokanis comes at the south end past the isle's essence, reached by crossing the
	// isle; the top floor at 229.2 off world 4's ground file, the nearest flesh fiend's spawn 51 away, facing south
	{NPC: "essence of rain", X: 4482.5, Z: 5293.2, KeepKey: true, Key: "rain key", To: "the first isle of rain",
		At: wayPlace{World: 4, X: 4225.0, Y: 229.2, Z: 5500.0, Facing: 0}, Steps: [][2]int{{101301, 2}}},
	// a player's spot (petition 2049) was on Day Chain 2: back on its isle (the owner, 2026-11-14); lands where a
	// player stood (Heirloom petition 3048: "when you port from rain one to rain 2, you should be here"), the
	// terrain's floor at 180.06 off world 4's ground file, facing north (-z) into the isle as he faced
	// it waits on Artiokanis's death (Heirloom petition 3562)
	{NPC: "essence of rain", X: 4222.7, Z: 5714.6, KeepKey: true, Key: "Key of Drizzle", OldKey: "Rain Key 1", To: "the second isle of rain",
		At: wayPlace{World: 4, X: 4144.2, Y: 180.06, Z: 5237.6, Facing: 3.12}, Steps: [][2]int{{101301, 4}}, Boss: "Artiokanis"},
	// lands where a GM stood (petition 2042); a player's spot (2053) was on Day Chain 3 (the owner, 2026-11-14: back on the rain isles)
	{NPC: "essence of rain", X: 4158.6, Z: 5122.5, KeepKey: true, Key: "Key of Mists", OldKey: "Rain Key 2", To: "the third isle of rain",
		At: wayPlace{World: 4, X: 4397.54, Y: 110.80, Z: 4559.93, Facing: 1.10}, Steps: [][2]int{{101302, 5}},
		Earned: [2]int{101302, 4}, EarnedSay: "The essence of rain stays dark to you: see Sterie Glitterlight safely back through the maze, then speak with Trixie Longwings."},
	{NPC: "essence of rain", X: 4638.6, Z: 4655.2, KeepKey: true, Key: "Key of Torrents", OldKey: "Rain Key 3", To: "the fourth isle of rain",
		At: wayPlace{World: 4, X: 4242.0, Y: 80.06, Z: 4305.3, Facing: 3.37}, Steps: [][2]int{{101303, 5}}},
	// the boss's cave's essence: a trigger's spawn on her death, for fifteen
	// minutes, at the cavern's edge (the owner's board answer of 2026-12-01: her
	// death opens the way out at once; it was Granavik's "Rain 3 Portal", petition
	// 1612); until the gem is turned in it takes the player out to the isle's
	// arrival instead
	{NPC: "essence of rain", X: 4265.7, Z: 4707.0, KeepKey: true, Key: "Key of Torrents", OldKey: "Rain Key 3", To: "the fourth isle of rain",
		At: wayPlace{World: 4, X: 4242.0, Y: 80.06, Z: 4305.3, Facing: 3.37}, Steps: [][2]int{{101303, 5}}, Back: skyRain3Arrival},
	// its old name, for a portal a restart that keeps the sessions carried over
	// with its trigger's run (any spot)
	{NPC: "Rain 3 Portal", KeepKey: true, Key: "Key of Torrents", OldKey: "Rain Key 3", To: "the fourth isle of rain",
		At: wayPlace{World: 4, X: 4242.0, Y: 80.06, Z: 4305.3, Facing: 3.37}, Steps: [][2]int{{101303, 5}}, StepsAs: "essence of rain",
		Back: skyRain3Arrival},
	{NPC: "essence of rain", X: 4199.7, Z: 4148.3, KeepKey: true, Key: "Key of Squalls", OldKey: "Rain Key 4", To: "the fifth isle of rain",
		At: wayPlace{World: 4, X: 4869.0, Y: 26.75, Z: 4316.0, Facing: 4.67}, Steps: [][2]int{{101303, 9}}},
	{NPC: "essence of rain", X: 4516.5, Z: 4271.6, KeepKey: true, Key: "Key of Deluge", OldKey: "Rain Key 5", To: "the Isle of Wonder",
		At: skyIsleOfWonder, Steps: [][2]int{{101303, 11}}},

	// the chain of the sun
	// lands where a player stood, by the first isle's essence and Madam Watrya (petition 2048)
	{NPC: "essence of sun", X: 5137.3, Z: 5188.3, KeepKey: true, Key: "sun key", To: "the first isle of day",
		At: wayPlace{World: 4, X: 5773.76, Y: 280.0, Z: 5114.38, Facing: 4.639}, Steps: [][2]int{{101304, 2}}},
	// Watrya's isle's own essence of day, no key: the way on to the brightstar
	// fairies' isle, Day Chain 1, where the chain's princess and Day Key 1's
	// essence are (petition 2434: "key takes you to Watrya island
	// instead of Sun Chain 1, no way that i see to get to sun chain 1"; the GM
	// a GM's board entry 1758: live's "pop up" off the safe island). Its
	// landing is 13 south of Day Key 1's essence, facing the princess, 60 from
	// the nearest fairy (the old Sun 1 spot is 28.9 from one: in its aggro)
	{NPC: "essence of day", X: 5656.6, Z: 5107.4, To: "the first isle of day",
		At: wayPlace{World: 4, X: 5597.0, Y: 235.06, Z: 5330.0, Facing: 0.42}},
	{NPC: "essence of day", X: 5597.3, Z: 5343.1, KeepKey: true, Key: "Day Key 1", To: "the second isle of day",
		At: wayPlace{World: 4, X: 5608.0, Y: 374.06, Z: 4715.0, Facing: 3.66}, Steps: [][2]int{{101304, 4}}},
	{NPC: "essence of day", X: 5380.8, Z: 4755.9, KeepKey: true, Key: "Day Key 2", To: "the third isle of day",
		At: wayPlace{World: 4, X: 5463.3, Y: 380.19, Z: 4231.8, Facing: 1.76}, Steps: [][2]int{{101305, 4}}},
	// lands where a player stood (petition 2054)
	{NPC: "essence of day", X: 5459.6, Z: 4237.5, KeepKey: true, Key: "Day Key 3", To: "the fourth isle of day",
		At: wayPlace{World: 4, X: 5215.63, Y: 430.88, Z: 4216.92, Facing: 4.786}, Steps: [][2]int{{101305, 7}}},
	{NPC: "essence of day", X: 5054.4, Z: 4243.1, KeepKey: true, Key: "Day Key 4", To: "the Isle of Wonder",
		At: skyIsleOfWonder, Steps: [][2]int{{101305, 10}}},

	// the chain of night: the main isle's essence, south of Liztin's hut
	// lands where a player stood (petition 2055)
	{NPC: "essence of night", X: 4621.4, Z: 5729.6, KeepKey: true, Key: "key of the ancients", To: "the first isle of night",
		At: wayPlace{World: 4, X: 4160.69, Y: 612.38, Z: 6064.46, Facing: 0.025}, Steps: [][2]int{{101306, 2}}},
	// lands where a player stood (petition 2062)
	{NPC: "essence of night", X: 4160.7, Z: 6404.1, KeepKey: true, Key: "Night Key 1", To: "the second isle of night",
		At: wayPlace{World: 4, X: 4441.49, Y: 448.69, Z: 6229.33, Facing: 3.093}, Steps: [][2]int{{101306, 8}}},
	// lands where a player stood (petition 2064, his "rain chain 3": the spot is on this isle)
	{NPC: "essence of night", X: 4441.2, Z: 6436.7, KeepKey: true, Key: "Night Key 2", To: "the third isle of night",
		At: wayPlace{World: 4, X: 4250.22, Y: 569.56, Z: 6556.09, Facing: 6.258}, Steps: [][2]int{{101306, 10}}},
	// lands where a player stood (petition 2066)
	{NPC: "essence of night", X: 4250.0, Z: 6806.4, KeepKey: true, Key: "Night Key 3", To: "the fourth isle of night",
		At: wayPlace{World: 4, X: 4129.56, Y: 353.09, Z: 7583.49, Facing: 1.571}},
	{NPC: "essence of night", X: 4322.6, Z: 7754.4, KeepKey: true, Key: "Night Key 4", To: "the fifth isle of night",
		At: wayPlace{World: 4, X: 4160.0, Y: 208.25, Z: 6980.0, Facing: 0.97}, Steps: [][2]int{{101306, 15}}},
	{NPC: "essence of night", X: 4400.0, Z: 7135.8, KeepKey: true, Key: "Night Key 5", To: "the Isle of Wonder",
		At: skyIsleOfWonder, Steps: [][2]int{{101306, 17}}},

	// the chain of snow: the main isle's essence, south-east of Liztin's hut,
	// where a GM stood (petitions 2077-2079: "We need a snow
	// essence right where im standing like the other islands"), to where he
	// stood on the first isle, beside its own essence (which has no passage:
	// the guide has the first isle left by the waterfall, Ryini's walk, and no
	// key of its own); its snow key the Mark of the Majestic gives as the chain
	// is taken (quest 101307's accept, tools/snow1_essence_20261114.py: "Speak
	// to the Mark of the Majestic and he will give you a snow key ... Then go
	// back to the main isle on PoS and find the Snow Essence Portal"), the
	// quest's first step the gargoyle's eye on the isle, so the passage does none
	{NPC: "essence of snow", X: 4888.6, Z: 5858.4, KeepKey: true, Key: "snow key", To: "the first isle of snow",
		At: wayPlace{World: 4, X: 5682.72, Y: 553.75, Z: 6418.1, Facing: 3.190}},
	// then from the igloo village below the first isle's mountain (Ryini's
	// walk, or the Mark of the Majestic's trip to the first isle for those who
	// finished the chain: waysender.go)
	// The third isle's landing: 35 east of where it was (5832.8, 7079.7), the
	// owner's "move landing" (2026-12-20, Live 6278, jib #2400: a group landing
	// there met trigger 222's two glacial behemoths, spawned within 12 of that
	// spot, and died in seconds). Trigger 222 keeps its spot, so its ambush comes
	// when a group crosses it, past the landing's 20 + 12 + 18 (its reach, the
	// spawn's spread, an aggro radius); the same flat ground, nothing walling it.
	{NPC: "essence of snow", X: 5766.8, Z: 6702.1, KeepKey: true, Key: "Snow Key 2", To: "the third isle of snow",
		At: wayPlace{World: 4, X: 5867.8, Y: 176.62, Z: 7079.7, Facing: 0.07}, Steps: [][2]int{{101307, 8}}},
	{NPC: "essence of snow", X: 5906.3, Z: 7570.5, KeepKey: true, Key: "Snow Key 3", To: "the fourth isle of snow",
		At: wayPlace{World: 4, X: 5527.8, Y: 95.00, Z: 7704.7, Facing: 3.69}, Steps: [][2]int{{101307, 11}}},
	{NPC: "essence of snow", X: 5525.1, Z: 7708.0, KeepKey: true, Key: "Snow Key 4", To: "the Isle of Wonder",
		At: skyIsleOfWonder, Steps: [][2]int{{101307, 18}}}, // 17 before the herb's step (tools/snow_chain_20261118.py)

	// the chain of desolation (the Mark of Desolation's trip to its first
	// isle: waysender.go); its essence steps are 7, 12, 15 and 17 since the
	// chain's guide steps were added (Heirloom petition 2675: the old 4/9/12/14
	// left a quester on the third isle at step 12, the harpies not counting)
	{NPC: "essence of desolation", X: 4751.5, Z: 6418.5, KeepKey: true, Key: "Desolation Key 1", To: "the second isle of desolation",
		At: wayPlace{World: 4, X: 5127.7, Y: 615.75, Z: 6625.2, Facing: 4.77}, Steps: [][2]int{{101308, 7}}},
	{NPC: "essence of desolation", X: 5146.8, Z: 6620.1, KeepKey: true, Key: "Desolation Key 2", To: "the third isle of desolation",
		At: wayPlace{World: 4, X: 5199.3, Y: 709.38, Z: 6897.8, Facing: 6.12}, Steps: [][2]int{{101308, 12}}},
	{NPC: "essence of desolation", X: 5116.0, Z: 7174.8, KeepKey: true, Key: "Desolation Key 3", To: "the fourth isle of desolation",
		At: wayPlace{World: 4, X: 4798.0, Y: 858.7, Z: 7616.6, Facing: 3.77}, Steps: [][2]int{{101308, 15}}},
	{NPC: "essence of desolation", X: 4734.2, Z: 7688.3, KeepKey: true, Key: "Desolation Key 4", To: "the Isle of Wonder",
		At: skyIsleOfWonder, Steps: [][2]int{{101308, 17}}},
}

// The essence's words.
const (
	skyPassGo      = "%s: your %s turns in the light, and it takes you to %s."
	skyPassFree    = "%s: the light takes you to %s."
	skyPassWants   = "The %s wants %s before it will take you on."
	skyPassDim     = "The %s is dim: it takes no one from here."
	skyPassShown   = "%s: your %s turns in the light, and it takes you to %s. The key stays with you."
	skyPassGuarded = "The %s will not take you on while %s still guards this isle."
	skyGroupWords  = "%s takes the group to %s."
	skyBackGo      = "%s: the light takes you back to %s: %q is not done there yet. Your key stays with you."
	skyBackKeyless = "%s: the light takes you back to %s: %q is not done there yet."
)

// keyHeld is the name of the passage's key the player holds: its own, else
// its old name's (OldKey), else its own (none held).
func (pass *skyPass) keyHeld(q *QuestEngine, p *entity.Player) string {
	if pass.OldKey != "" && q.HeldNamed(p, pass.Key) == 0 && q.HeldNamed(p, pass.OldKey) > 0 {
		return pass.OldKey
	}
	return pass.Key
}

// skyPassOf is the passage of that NPC, and whether its name is a passage's
// at all (an essence of the name with none of its own is dim).
func skyPassOf(npc *entity.NPC) (*skyPass, bool) {
	named := false
	for i := range skyPasses {
		p := &skyPasses[i]
		if !strings.EqualFold(strings.TrimSpace(npc.Name), p.NPC) {
			continue
		}
		named = true
		if p.X == 0 && p.Z == 0 || math.Hypot(float64(npc.SpawnX-p.X), float64(npc.SpawnZ-p.Z)) <= skyPassReach {
			return p, true
		}
	}
	return nil, named
}

// skyPassSteps is every passage's quest steps, which only a passage does.
func skyPassSteps() map[[2]int]bool {
	out := map[[2]int]bool{}
	for _, p := range skyPasses {
		for _, s := range p.Steps {
			out[s] = true
		}
	}
	return out
}

// withArticle is a thing with its article: "a Rain Key 2", "an essence".
func withArticle(s string) string {
	if s == "" {
		return s
	}
	switch strings.ToLower(s[:1]) {
	case "a", "e", "i", "o", "u":
		return "an " + s
	}
	return "a " + s
}

// skyPassTalk is HandleInteract's question for a Plane of Sky essence, before
// the quests: its passage with the key held, else its other trips, else what
// it wants. false for any other NPC, and for a player whose quest step at it
// is one the passages do not do (the quest's own, then).
func (h *InteractHandler) skyPassTalk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if npc == nil || npc.Dead || h.gameWorld == nil {
		return false
	}
	pass, named := skyPassOf(npc)
	if !named {
		return false
	}
	q := Quests()
	if q.StepHereBesides(p, npc.Name, npc.ServerID, skyPassSteps()) {
		return false
	}
	if pass != nil && pass.Back != nil && !q.StepDone(p, pass.Back.Quest, pass.Back.Done) {
		h.skyBack(sess, p, npc, pass.Back)
		return true
	}
	if pass != nil && pass.Earned[0] != 0 && !q.StepDone(p, pass.Earned[0], pass.Earned[1]) {
		forgetDialogs(p)
		h.sendDialogueBox(sess, pass.EarnedSay)
		log.Printf("SkyPass: %s has not done step %d of quest %d: %s's passage to %s stays shut", p.Name, pass.Earned[1], pass.Earned[0], npc.Name, pass.To)
		return true
	}
	if pass != nil && pass.Boss != "" && !skyBossKilled(p.CharServerID, pass.Boss, time.Now()) {
		forgetDialogs(p)
		h.sendDialogueBox(sess, fmt.Sprintf(skyPassGuarded, npc.Name, pass.Boss))
		log.Printf("SkyPass: %s has not killed %s: %s's passage to %s stays shut", p.Name, pass.Boss, npc.Name, pass.To)
		return true
	}
	if pass != nil && (pass.Key == "" || q.HeldNamed(p, pass.keyHeld(q, p)) > 0) {
		if pass.Key == "Snow Key 2" && q != nil && q.vanillaSnow.Load() && h.warnSnowCrossing(q, sess, p, npc) {
			return true
		}
		h.skyPass(sess, p, npc, pass)
		return true
	}
	forgetDialogs(p)
	// its trips the player may take (a finished chain's way back), and none
	// it may not: those are not this essence's word
	if dests, _, _ := wayDests(h.gameWorld, sess, npc.Name, p); len(dests) > 0 && h.offerWay(sess, p, npc) {
		return true
	}
	// one with no passage of its own: its trips' word (a trip a quest keeps
	// the player from), else dim
	if pass == nil && IsWaysender(npc.Name) && h.offerWay(sess, p, npc) {
		return true
	}
	if pass != nil {
		h.sendDialogueBox(sess, fmt.Sprintf(skyPassWants, npc.Name, withArticle(pass.Key)))
		log.Printf("SkyPass: %s has no %s for %s's passage to %s", p.Name, pass.Key, npc.Name, pass.To)
	} else {
		h.sendDialogueBox(sess, fmt.Sprintf(skyPassDim, npc.Name))
	}
	return true
}

// skyPass takes the player's key and sends it, and its group by the essence,
// on: the passage's quest steps first (a step that gives the key takes it),
// then the key if none did.
func (h *InteractHandler) skyPass(sess *session.Session, p *entity.Player, npc *entity.NPC, pass *skyPass) {
	forgetDialogs(p)
	dest := entity.CoachDest{Name: pass.To, X: pass.At.X, Y: pass.At.Y, Z: pass.At.Z, Facing: pass.At.Facing, World: pass.At.World}
	if !CanLoadWorld(sess, dest.World) {
		if _, locked := WorldLocked(sess, dest.World); locked {
			h.sendDialogueBox(sess, TeleportClosed(dest.World))
		}
		return
	}
	if _, err := ValidateTeleport(dest.X, dest.Y, dest.Z, dest.World); err != nil {
		log.Printf("SkyPass: %s's passage to %s refused: %v", npc.Name, pass.To, err)
		return
	}
	q := Quests()
	stepsAs := npc.Name
	if pass.StepsAs != "" {
		stepsAs = pass.StepsAs
	}
	if pass.Key == "" {
		// no key: no steps either, the light alone
		SendClientMessage(sess, fmt.Sprintf(skyPassFree, npc.Name, pass.To))
		log.Printf("SkyPass: %s took %s's keyless way: to %s", p.Name, npc.Name, pass.To)
	} else {
		key := pass.keyHeld(q, p)
		held := q.HeldNamed(p, key)
		q.StartPassSteps(sess, p, stepsAs, npc.ServerID, pass.Steps)
		q.PassSteps(sess, p, stepsAs, npc.ServerID, pass.Steps)
		if !pass.KeepKey && q.HeldNamed(p, key) >= held && !q.TakeNamed(sess, p, key) {
			h.sendDialogueBox(sess, fmt.Sprintf(skyPassWants, npc.Name, withArticle(pass.Key)))
			return
		}
		if pass.KeepKey {
			SendClientMessage(sess, fmt.Sprintf(skyPassShown, npc.Name, key, pass.To))
		} else {
			SendClientMessage(sess, fmt.Sprintf(skyPassGo, npc.Name, key, pass.To))
		}
		log.Printf("SkyPass: %s gave %s a %s: to %s", p.Name, npc.Name, key, pass.To)
	}
	h.warp(sess, p, dest)
	h.moveGroup(p, npc.ServerID, dest, fmt.Sprintf(skyGroupWords, npc.Name, pass.To), "SkyPass",
		func(ms *session.Session, m *entity.Player) {
			// a member's own steps of the passage are done too (its own key
			// taken by a step that gives one), a chain it holds the key of
			// taken up first
			q.StartPassSteps(ms, m, stepsAs, npc.ServerID, pass.Steps)
			q.PassSteps(ms, m, stepsAs, npc.ServerID, pass.Steps)
		})
}

// skyBack sends the player, and its group by the passage, back to the
// business its chain has behind it: no key taken, no step done.
func (h *InteractHandler) skyBack(sess *session.Session, p *entity.Player, npc *entity.NPC, back *skyBack) {
	forgetDialogs(p)
	dest := entity.CoachDest{Name: back.To, X: back.At.X, Y: back.At.Y, Z: back.At.Z, Facing: back.At.Facing, World: back.At.World}
	if !CanLoadWorld(sess, dest.World) {
		if _, locked := WorldLocked(sess, dest.World); locked {
			h.sendDialogueBox(sess, TeleportClosed(dest.World))
		}
		return
	}
	if _, err := ValidateTeleport(dest.X, dest.Y, dest.Z, dest.World); err != nil {
		log.Printf("SkyPass: %s's way back to %s refused: %v", npc.Name, back.To, err)
		return
	}
	words := skyBackKeyless
	if pass, _ := skyPassOf(npc); pass != nil && Quests().HeldNamed(p, pass.keyHeld(Quests(), p)) > 0 {
		words = skyBackGo
	}
	SendClientMessage(sess, fmt.Sprintf(words, npc.Name, back.To, Quests().questName(back.Quest)))
	log.Printf("SkyPass: %s is taken back by %s to %s (step %d of quest %d not done)", p.Name, npc.Name, back.To, back.Done, back.Quest)
	h.warp(sess, p, dest)
	h.moveGroup(p, npc.ServerID, dest, fmt.Sprintf(skyGroupWords, npc.Name, back.To), "SkyPass", nil)
}

// --- the quests' side ---

// StepDone is whether the character has done the quest's step: finished the
// quest once, or on it past that step.
func (q *QuestEngine) StepDone(p *entity.Player, quest, step int) bool {
	if q == nil || p == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	cq := q.namedLocked(p.CharServerID, p.Name).quests[quest]
	return cq != nil && (cq.Done > 0 || cq.Active() && cq.Step > step)
}

// questName is a quest's name, "" for none.
func (q *QuestEngine) questName(quest int) string {
	if q == nil {
		return ""
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if qu := q.cat.byID[quest]; qu != nil {
		return qu.Name
	}
	return ""
}

// StepHereBesides is whether the player has a quest step at the NPC called
// name (spawn, its spawn) that is not one of those.
func (q *QuestEngine) StepHereBesides(p *entity.Player, name string, spawn entity.EntityID, those map[[2]int]bool) bool {
	if q == nil || p == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil {
			continue
		}
		st := qu.Step(cq.Step)
		if st == nil || !database.AtNPC(st.Kind) || !stepNPC(st, name, spawn) {
			continue
		}
		if !those[[2]int{qu.ID, st.Step}] {
			return true
		}
	}
	return false
}

// StartPassSteps takes up each quest among those (quest, step) whose first
// step that is, at the NPC called name, for a player who may take it and
// holds what the step gives (the owner, 2026-11-15: "the plane of sky key
// vendor should just show the keys in the shop menu not the menu prompts"):
// the main isle's chains begin at their essence with a key bought from
// Liztin Misseliania's shop, their old first step, her 2,000 tunar for the
// key, gone (tools/sky_key_shop_20261115.py). PassSteps then does the step.
// It reports how many it took up.
func (q *QuestEngine) StartPassSteps(sess *session.Session, p *entity.Player, name string, spawn entity.EntityID, those [][2]int) int {
	if q == nil || p == nil || len(those) == 0 {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	look := q.lookAt(sess)
	n := 0
	for _, s := range those {
		qu := q.cat.byID[s[0]]
		if qu == nil {
			continue
		}
		st := qu.First()
		if st == nil || st.Step != s[1] || !database.AtNPC(st.Kind) || !stepNPC(st, name, spawn) {
			continue
		}
		if q.mayTakeLocked(look, p, c, qu) != "" {
			continue
		}
		if (st.Kind == database.StepGive || st.Kind == database.StepShow) && q.lackingLocked(p, st) != "" {
			continue
		}
		if why := q.startLocked(sess, p, c, qu, st.Step, false); why != "" {
			log.Printf("SkyPass: %s could not take up %q at %s: %s", p.Name, qu.Name, name, why)
			continue
		}
		n++
	}
	return n
}

// PassSteps does each of the player's quest steps among those at the NPC
// called name that can be done now (a give step's items held), its first
// answer taken (the passage asks nothing). It reports how many it did.
func (q *QuestEngine) PassSteps(sess *session.Session, p *entity.Player, name string, spawn entity.EntityID, those [][2]int) int {
	if q == nil || p == nil || len(those) == 0 {
		return 0
	}
	want := map[[2]int]bool{}
	for _, s := range those {
		want[s] = true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	c.box = nil
	look := q.lookAt(sess)
	q.passAheadLocked(sess, p, c, name, spawn, those)
	done := 0
	tried := map[[2]int]bool{}
	for {
		var qu *database.Quest
		var cq *database.CharQuest
		var st *database.QuestStep
		for _, a := range c.active() {
			b := q.cat.byID[a.QuestID]
			if b == nil {
				continue
			}
			s := b.Step(a.Step)
			k := [2]int{b.ID, a.Step}
			if s == nil || !want[k] || tried[k] || !database.AtNPC(s.Kind) || !stepNPC(s, name, spawn) {
				continue
			}
			qu, cq, st = b, a, s
			break
		}
		if st == nil {
			return done
		}
		tried[[2]int{qu.ID, st.Step}] = true
		if giverWontDeal(look, qu, st) != "" {
			continue
		}
		if (st.Kind == database.StepGive || st.Kind == database.StepShow) && q.lackingLocked(p, st) != "" {
			continue
		}
		pick := -1
		if len(st.Choices.Options) > 0 {
			pick = 0
			c.sure = pathSurePick{qu.ID, st.Step, pick} // the passage asks nothing
		}
		q.atNPCLocked(sess, p, c, qu, cq, st, true, pick)
		c.sure = pathSurePick{}
		done++
	}
}

// passAheadLocked brings a chain run again up to the passage's step: a player
// who has finished the chain before (done > 0) and, on a run taken up again at
// the main isle's essence, crosses a later isle's essence with a key kept from
// the run before is put at that essence's step, the isles skipped counted as
// crossed (Cucumber, 2026-11-26: a finished Chain of Night taken up again by
// the key of the ancients sat at step 3, the four ancient peasants, while
// Night Keys 1 and 2 took him to the third isle, so the bishops' kills were
// "told what comes first" and the run could never be finished). A first run is
// not moved: its isles are walked. Must be called with q.mu held.
func (q *QuestEngine) passAheadLocked(sess *session.Session, p *entity.Player, c *questChar, name string, spawn entity.EntityID, those [][2]int) {
	for _, s := range those {
		cq := c.quests[s[0]]
		if cq == nil || !cq.Active() || cq.Done == 0 || cq.Step >= s[1] {
			continue
		}
		qu := q.cat.byID[s[0]]
		if qu == nil {
			continue
		}
		st := qu.Step(s[1])
		if st == nil || !database.AtNPC(st.Kind) || !stepNPC(st, name, spawn) {
			continue
		}
		log.Printf("SkyPass: %s's %q again (finished %d time(s)) brought from step %d to the passage's step %d at %s",
			p.Name, qu.Name, cq.Done, cq.Step, st.Step, name)
		q.setStepLocked(sess, p, c, qu, cq, st)
	}
}

// HeldNamed is how many of the item of that name (any case) the player
// carries or wears (heldItems).
func (q *QuestEngine) HeldNamed(p *entity.Player, name string) int {
	if q == nil || p == nil {
		return 0
	}
	n := 0
	for _, r := range q.heldItems(p) {
		if strings.EqualFold(strings.TrimSpace(r.Pattern.ItemName), strings.TrimSpace(name)) {
			n += r.StackLeft
		}
	}
	return n
}

// TakeNamed takes one of the item of that name from the player's pack, in
// the database and the client's list (as a give step takes it); false when
// it holds none.
func (q *QuestEngine) TakeNamed(sess *session.Session, p *entity.Player, name string) bool {
	if q == nil || p == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, r := range q.heldItems(p) {
		if strings.EqualFold(strings.TrimSpace(r.Pattern.ItemName), strings.TrimSpace(name)) {
			st := &database.QuestStep{Kind: database.StepGive, Items: []database.ItemCount{{PatternID: r.Pattern.PatternID, Count: 1}}}
			_, ok := q.takeLocked(sess, p, st)
			return ok
		}
	}
	return false
}
