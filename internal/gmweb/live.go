package gmweb

import (
	"fmt"
	"math"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/handlers"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/skyisles"
)

// What a committed row change does to the running game, where the game holds
// the data in memory: an NPC spawns, changes or leaves; NPCs of a name take a
// new class; an online character's level, purse and place change where it
// stands; a banned account's sessions end. The answer says what happened, or
// when the change will be seen, in words for the page and for an agent.

func (s *Server) applyLive(a *actor, t *Table, action string, before, after map[string]any) string {
	switch t.Name {
	case "npcs":
		return s.liveNPC(action, before, after)
	case "npcclass":
		return s.liveNPCClass(before, after)
	case "npcpaths":
		return s.livePath(before, after)
	case "defaultcharacter":
		database.InvalidateDefaultCharacters()
		return "the next character made uses it"
	case "accountinfo":
		return s.liveAccount(a, action, before, after)
	case testerTable:
		return s.liveTester(before, after)
	case storytellerTable:
		return s.liveStoryteller(before, after)
	case "characters":
		return s.liveCharacter(a, action, before, after)
	case "factions", "factionhits", "factionstart", "npcfaction", "factionrefusetalk":
		return s.liveFactions(t.Name)
	case "chatfilter":
		if s.d.DB == nil {
			return "at the next start"
		}
		if err := handlers.ReloadChatFilter(s.d.DB); err != nil {
			return "not applied: " + err.Error()
		}
		return "at once: the next line said and the next name taken use it"
	case "npcaggro", "npcaggroplace":
		return s.liveAggro()
	case "npcrespawn":
		return s.liveRespawn()
	case "weatherprofiles", "weatherzones", "weatherclimates":
		return s.liveWeather() // ops_weather.go
	case "npcundead":
		return s.liveUndead()
	case "npcnoarea":
		return s.liveNoArea()
	case "npcswing":
		return s.liveNPCSwing()
	case "npccharm":
		return s.liveCharm()
	case "raidbosslist":
		if s.d.World == nil || s.d.DB == nil {
			return "no world is running: at the next start"
		}
		if err := s.d.World.LoadRaidBossCombat(s.d.DB); err != nil {
			return "not applied to the world: " + err.Error()
		}
		return "at once: raid boss movement and immunities refreshed"
	case "npcsocial":
		return s.liveSocial()
	case "contentpacks", "contentlocks":
		return s.liveContent()
	case "npcspawnonly", "npcstands":
		return s.liveSpawnOnly()
	case "npctalkreach":
		return s.liveTalkReach()
	case "npclevelrange":
		return s.liveLevelRanges()
	case "npcpets":
		return s.liveCreaturePets()
	case "gmseasons", "npcseason", "lighttemplates", "lightstrings", "decorart", "decorassets":
		handlers.Rewards().Refresh() // a season turned: its currency (seasonrewards.go)
		return s.liveSeasons()       // live_seasons.go
	case "pokertables":
		handlers.PokerTables().Refresh()
		return "with the next hand dealt; a table shut stands everyone up then, their chips paid"
	case "dicetables", "dicepots":
		handlers.DiceGames().Refresh()
		return "at once: the next talk to him, or answer to him"
	case "crapstables", "crapsbanks":
		handlers.CrapsGames().Refresh()
		return "at once: the next talk to the dealer, or answer to him"
	case "chesstables":
		handlers.ChessTables().Refresh()
		return "at once; a game being played goes on to its end"
	case "seasonrewards":
		handlers.Rewards().Refresh()
		return "at once: earned so while its season is on"
	case "npcdyes":
		if s.d.World == nil || s.d.DB == nil {
			return "no world is running: at the next start"
		}
		if n, err := s.d.World.LoadNPCDyes(s.d.DB); err != nil {
			return "not applied to the world: " + err.Error()
		} else {
			return fmt.Sprintf("at once: %d NPC name(s) dyed; each client sees it when the NPC's channel is next sent", n)
		}
	case "npctint":
		return s.liveTints()
	case "itemoutfit":
		return s.liveOutfits()
	case "tokenshop":
		return "at once: the shop reads its stock at every talk and again at the buyer's Yes (a new shop's name within 30 seconds)"
	case "itemspeed":
		if s.d.DB == nil {
			return "no database: at the next start"
		}
		if n, err := entity.LoadItemSpeeds(s.d.DB); err != nil {
			return "not applied to the world: " + err.Error()
		} else {
			return fmt.Sprintf("at once: %d records; each wearer runs by it at its next change of gear", n)
		}
	case "itemaura", "charaura", "instanceaura":
		return s.liveItemAuras()
	case "npctitle":
		return s.liveTitles()
	case "npcdialog":
		database.InvalidateNPCDialog()
		return "at once: the next talk to a town's person or a guard"
	case "npctalk":
		database.InvalidateNPCTalk()
		return "at once: the next talk to that NPC"
	case "lorebooks", "lorebookpages":
		database.InvalidateLoreBooks()
		return "at once: the next talk to a librarian"
	case "npcoverseer":
		database.InvalidateNPCOverseer()
		return "at once: the next talk to the overseer"
	case "signtext":
		database.InvalidateSignText()
		return "at once: the next talk to the sign (the news row: to any board)"
	case "questmarks":
		return s.liveQuests() // the marks over the NPCs' heads (handlers/questheadmarks.go)
	case "questnotyet":
		database.InvalidateQuestNotYet()
		return "at once: the next talk to a quest giver the player is too low for"
	case "craftrecipes":
		database.InvalidateCraftRecipes()
		return t.Live
	case "charcraftskills":
		return s.liveCraftSkills(before, after) // live_craft.go
	case "npcmove":
		return s.liveMove()
	case "npcwander":
		return s.liveRowWander()
	case "campspawns":
		return s.liveCamps()
	case "npcrare":
		return s.liveRares()
	case "npcrarecycle":
		return s.liveRareCycles()
	case "batcamps":
		return s.liveBatCamps()
	case "npctime":
		return s.liveNPCTimes()
	case "balancelevel", "balancecon", "balanceclass", "balanceclasslevel":
		return s.liveBalance() // live_balance.go
	case "classtemplates", "npctemplate", "pettemplate", "petstats":
		return s.liveTemplates(t.Name, before, after) // live_templates.go
	case "spellgates":
		return s.liveSpellGates() // live_gates.go
	case "orbs":
		return s.liveOrbs() // live_orbs.go
	case "hazards":
		return s.liveHazards() // live_hazards.go
	case "placetexts":
		return s.livePlaceTexts() // live_places.go
	case "lightspheres":
		return "within 30 seconds: the next talk to a sphere"
	case "noroam":
		return s.liveNoRoam() // live_hazards.go
	case "roads":
		return s.liveRoads() // live_hazards.go
	case "racesize":
		return s.liveRaceSizes() // live_racesize.go
	case "fxland":
		return s.liveFXLand() // live_fxland.go
	case "racedefs":
		msg := s.liveRaceDefs() // live_racesize.go
		if s.d.World != nil && s.d.DB != nil {
			s.d.World.RefreshRaceLooks(s.d.DB) // a race's body is its options' key (raceoptions.go)
		}
		return msg
	case "classdefs":
		return s.liveClassDefs() // live_classdefs.go
	case "totems":
		if s.d.DB == nil {
			return "no world is running: at the next start"
		}
		if err := entity.LoadTotems(s.d.DB); err != nil {
			return "not applied to the world: " + err.Error()
		}
		return "at once for new plantings"
	case "chardyes":
		return s.liveDyes(before, after) // live_dyes.go
	case "petdyes":
		return s.livePetDyes(before, after) // live_dyes.go
	case "petdyeareas":
		return s.livePetDyeAreas() // live_dyes.go
	case "charlook":
		return s.liveLooks() // live_racesize.go
	case "charvampire":
		return s.liveVampire(before, after) // live_vampire.go
	case "gmtriggers", "npcdeath", "triggercooldowns":
		return s.liveTriggers() // ops_triggers.go (a cooldown's row deleted opens its lock)
	case "charfactions":
		return s.liveCharFaction(before, after)
	case "cmcatalog":
		return s.liveCMCatalog()
	case "charcms":
		return s.liveCharCMs(before, after)
	case "quests", "queststeps", "questunlocks", "queststeptargets":
		return s.liveQuests()
	case "spellpattern", "spelleffect", "classspells":
		// the community spell page's list too (internal/spellfx)
		database.InvalidateSpellFX()
		return s.liveTemplateSpells(s.livePetTaps(t.Live))
	case "spellarea":
		return s.liveTemplateSpells(t.Live)
	case "charquests":
		return s.liveCharQuest(before, after)
	case "mapmarks":
		return s.liveMapMarks()
	case "charinventory", "spells", "hotkeys", "charbuffs", "weaponhotbar", "quickslots", "gearsets":
		row := after
		if row == nil {
			row = before
		}
		col := "serverid"
		if id, ok := asFloat(row[col]); ok {
			if p, online := s.onlineCharacter(uint32(id)); online {
				return fmt.Sprintf("%s is in the world: they get it at their next login (kick_player to apply it now)", p.Name)
			}
		}
		return "at the character's next login"
	}
	return t.Live
}

// liveFactions reads the factions and the hits again (the change is
// committed: the database is free).
func (s *Server) liveFactions(table string) string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if err := s.d.World.LoadFactions(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	switch table {
	case "factions":
		return "at once: every faction window, target box and the next kill read it"
	case "factionstart":
		return "at once: every faction window, target box and look round (half a second) after it use it, for every faction a character has not moved"
	case "factionrefusetalk":
		return "at once: the next talk to one of the faction's people uses it"
	case "npcfaction":
		return "at once: " + s.d.World.FactionMembersSummary() + "; the next look round (half a second) and the next target box use it"
	}
	return "at once: the next kill of that NPC uses it"
}

// livePetTaps reads the necromancer's pets' life taps again (entity/
// pettap.go; the change is committed: the database is free), after a spell's
// row, line or class changed; the table's own words say the rest.
func (s *Server) livePetTaps(live string) string {
	if s.d.World == nil || s.d.DB == nil {
		return live
	}
	if _, err := s.d.World.LoadPetTaps(s.d.DB); err != nil {
		return live + " (the pets' life taps not read again: " + err.Error() + ")"
	}
	return live + " A necromancer's pet's life tap follows it at once."
}

// liveTemplateSpells reads the class templates again after a spell's row,
// line, class or area changed: what their abilities cast follows it
// (entity/classtemplate.go).
func (s *Server) liveTemplateSpells(live string) string {
	if s.d.World == nil || s.d.DB == nil {
		return live
	}
	n, err := s.d.World.LoadClassTemplates(s.d.DB)
	if err != nil {
		return live + " (the class templates not read again: " + err.Error() + ")"
	}
	if n == 0 {
		return live
	}
	return fmt.Sprintf("%s The %d NPCs of class templates cast by it at once.", live, n)
}

// liveAggro reads the creatures' aggro rules again (entity/aggro.go; the
// change is committed: the database is free).
func (s *Server) liveAggro() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadAggroRules(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: the next look round (half a second) and the next target box use it"
}

// liveRespawn reads the NPCs' respawn times again (entity/corpse.go; the change is
// committed: the database is free).
func (s *Server) liveRespawn() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadRespawnRules(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: the next time it comes back uses it"
}

// liveUndead reads the undead tags again (entity/undead.go; the change is
// committed: the database is free).
func (s *Server) liveUndead() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, _, err := s.d.World.LoadUndeadTags(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: the next cast at a creature of that name uses it"
}

// liveNoArea reads the creatures no area touches again (entity/noarea.go; the
// change is committed: the database is free).
func (s *Server) liveNoArea() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadNoAreaNames(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: the next area spell passes the creatures of that name by"
}

// liveNPCSwing reads the creatures' hand-set attack types again (entity/npcswing.go; the change is committed: the
// database is free): every creature in the world takes them at once.
func (s *Server) liveNPCSwing() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	n, err := s.d.World.LoadNPCSwing(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d rule(s); the creatures they name swing by them from their next round, and every client sees the hands' types", n)
}

// checkNPCSwingRow holds an npcswing row (Live petition 5712) to a key (an NPC's name or "#<npcs id>") and each hand
// -1 (its own) or an attack type 0-10, one hand set at least.
func checkNPCSwingRow(row map[string]any) error {
	if v, ok := row["npc"]; ok {
		key, _ := v.(string)
		if _, _, ok := database.NPCSwingKey(key); !ok {
			return badRequest("npc is an NPC's name (any case) or one row as #<its id in NPCs>")
		}
	}
	for _, c := range []string{"primary_type", "secondary_type"} {
		if _, ok := row[c]; ok && !database.NPCSwingTypeOK(rowInt(row, c)) {
			return badRequest("%s is -1 (its own) or an attack type 0-10: 1 1H slash, 2 2H slash, 3 1H blunt, 4 2H blunt, "+
				"5 1H pierce, 6 2H pierce, 7 bow, 9 crossbow, 10 thrown, 0 none", c)
		}
	}
	_, hasP := row["primary_type"]
	_, hasS := row["secondary_type"]
	if hasP && hasS && rowInt(row, "primary_type") < 0 && rowInt(row, "secondary_type") < 0 {
		return badRequest("set primary_type or secondary_type (both -1 changes nothing)")
	}
	return nil
}

// liveCharm reads how the creatures of a name take a charm again
// (entity/charm.go; the change is committed: the database is free). A pet
// charmed already keeps the template it was charmed with.
func (s *Server) liveCharm() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadCharmRules(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: the next charm cast at a creature of that name uses it (a creature charmed already keeps its template)"
}

// liveSocial reads which NPCs come to the help of their own again
// (entity/socialaggro.go; the change is committed: the database is free).
func (s *Server) liveSocial() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadSocialRules(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: the next hit uses it"
}

// liveSpawnOnly reads which NPCs stand out of the world again
// (entity/spawnonly.go; the change is committed: the database is free).
func (s *Server) liveSpawnOnly() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	held, changed, err := s.d.World.LoadSpawnOnly(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d NPC(s) changed, %d out of the world in all; the quests' and triggers' spawns copy them as before",
		changed, held)
}

// liveTalkReach reads which NPCs are talked to only from nearer again
// (entity/talkreach.go; the change is committed: the database is free).
func (s *Server) liveTalkReach() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	n, err := s.d.World.LoadTalkReach(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: the next talk uses it; %d NPC row(s) have a reach of their own", n)
}

// liveLevelRanges reads how far creatures' levels go from their rows' again
// (entity/levelroll.go; the change is committed: the database is free).
func (s *Server) liveLevelRanges() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	n, err := s.d.World.LoadLevelRanges(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at each creature's next return from a death: %d name(s) and row(s) have a range of their own", n)
}

// liveCreaturePets reads the pets creatures summon again (entity/creaturepets.go; the change is committed: the
// database is free).
func (s *Server) liveCreaturePets() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	owners, pets, err := s.d.World.LoadCreaturePets(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d owner(s) summon %d pet(s); an owner standing now gets its new pets within a second, "+
		"the rest at their next spawn", owners, pets)
}

// liveTitles reads the NPCs' titles again (entity/npctitle.go; the change is
// committed: the database is free).
func (s *Server) liveTitles() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	n, err := s.d.World.LoadNPCTitles(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d NPC(s) show a title; a player who has the NPC in view sees a new one as it comes into view again", n)
}

// liveTints reads the NPCs' body tints again (entity/npctint.go; the change is
// committed: the database is free) and tells every client that draws them.
func (s *Server) liveTints() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	names, told, err := s.d.World.LoadNPCTints(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d name(s) tinted; the new set sent to %d client(s) in the game that draw tints (a PS2 draws none)", names, told)
}

// liveOutfits reads the items' outfits again (entity/outfit.go): each bearer's
// channel shows them at the next tick.
func (s *Server) liveOutfits() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	n, err := s.d.World.LoadItemOutfits(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d item(s) dress their illusion in an outfit, seen on each bearer at the next tick", n)
}

// liveItemAuras reads the worn pieces' auras again (entity/pieceaura.go): each
// wearer's channel shows them at the next tick.
func (s *Server) liveItemAuras() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	n, err := s.d.World.LoadItemAuras(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d item(s) show an aura on the worn piece, to every client that draws the pieces' auras (a PS2 draws none)", n)
}

// checkAuraCols holds a row's aura columns (npctint's aura_kind, aura_source,
// aura_nodes; itemaura's kind, source, nodes) to what the client reads.
func checkAuraCols(row map[string]any, kind, source, nodes string) error {
	whole := func(col string, ok func(int64) bool) bool {
		v, has := row[col]
		if !has {
			return true
		}
		f, fok := asFloat(v)
		return fok && f == math.Trunc(f) && ok(int64(f))
	}
	if !whole(kind, database.ValidAuraKind) {
		return badRequest("%s is 0 the default (the shell while the glow lights), 1 none, 2 the shell, 3 the particles, 4 both, 5 the trim, 6 the trim and the shell", kind)
	}
	if !whole(source, database.ValidNPCTint) {
		return badRequest("%s is a 32-bit DictID (an ITEM.ESF hand model, or any model with a particle sprite), 0 the Sword of Virtue's 0x88EC092D", source)
	}
	if !whole(nodes, database.ValidAuraNodes) {
		return badRequest("%s is 0 the default (8) to %d", nodes, database.AuraNodesMost)
	}
	return nil
}

// checkCharAuraRow holds a charaura row to a character, a slot (0-6 the
// pieces, 7 the body, 8 the cape, 9 and 10 the hands), a 32-bit colour and an
// aura the client reads there (database.ValidCharAuraKind: a hand's
// particles or epic, epic a hand's alone).
func checkCharAuraRow(row map[string]any) error {
	if f, ok := asFloat(row["charid"]); !ok || f != math.Trunc(f) || f <= 0 {
		return badRequest("charid is the character's server_id (Characters)")
	}
	if v, ok := row["slot"]; ok {
		if f, fok := asFloat(v); !fok || f != math.Trunc(f) || f < 0 || f >= database.CharAuraSlots {
			return badRequest("slot is 0 chest, 1 bracers, 2 gloves, 3 legs, 4 boots, 5 helm, 6 robe, 7 the body and underclothes (under the armour), 8 the cape, 9 the main hand's held item, 10 the off hand's")
		}
	}
	// a hand's kinds (and epic a hand's alone) and nodes (where along the
	// held item), before the columns' own check
	cols := row
	slot, sok := asFloat(row["slot"])
	hand := sok && (slot == database.CharAuraMainHand || slot == database.CharAuraOffHand)
	if kind, kok := asFloat(row["kind"]); sok && kok && kind == math.Trunc(kind) && !database.ValidCharAuraKind(int64(slot), int64(kind)) {
		if hand {
			return badRequest("a held item's aura (slot 9 or 10) is kind 1 none, 3 the particles or 7 epic (the source epic's own glow, sheen and particles)")
		}
		if kind == database.AuraEpic {
			return badRequest("kind 7 (epic) is a held item's alone: slot 9 the main hand, 10 the off hand")
		}
		if kind == database.AuraCirclet {
			return badRequest("kind 8 (circlet) is the helm's slot alone: slot 5")
		}
		if kind == database.AuraHat {
			return badRequest("kind 10 (hat) is the helm's slot alone: slot 5")
		}
	}
	// a hat on the helm's slot (kind 10, its source a body with a hat built
	// in): its nodes unused (ValidCharAuraNodes, 0-32), past checkAuraCols' kinds
	if kind, kok := asFloat(row["kind"]); sok && kok && !hand && kind == database.AuraHat {
		if slot != database.CharAuraHelm {
			return badRequest("kind 10 (hat) is the helm's slot alone: slot 5")
		}
		cols = make(map[string]any, len(row))
		for k, v := range row {
			if k != "kind" {
				cols[k] = v
			}
		}
	}
	// a circlet on the helm's slot (kind 8): checked here, past checkAuraCols' kinds
	if kind, kok := asFloat(row["kind"]); sok && kok && !hand && kind == database.AuraCirclet {
		if slot != database.CharAuraHelm {
			return badRequest("kind 8 (circlet) is the helm's slot alone: slot 5")
		}
		// a circlet's nodes is how high on the head (0-100)
		if v, has := row["nodes"]; has {
			if f, fok := asFloat(v); !fok || f != math.Trunc(f) || !database.ValidCharAuraNodes(int64(slot), database.AuraCirclet, int64(f)) {
				return badRequest("a circlet's Nodes is how high on the head it sits: 1-%d percent of the head from the chin, 0 the default", database.AuraAlongMost)
			}
		}
		cols = make(map[string]any, len(row))
		for k, v := range row {
			if k != "kind" && k != "nodes" {
				cols[k] = v
			}
		}
	}
	if hand {
		if v, has := row["nodes"]; has {
			if f, fok := asFloat(v); !fok || f != math.Trunc(f) || !database.ValidCharAuraNodes(int64(slot), 0, int64(f)) {
				return badRequest("a held item's Nodes is where along it the particles sit: 1-%d percent of its length from the hand, 0 where the epic has them", database.AuraAlongMost)
			}
		}
		// checked; checkAuraCols knows the bodies' kinds and nodes alone
		cols = make(map[string]any, len(row))
		for k, v := range row {
			if k != "kind" && k != "nodes" {
				cols[k] = v
			}
		}
	}
	if v, ok := row["merc"]; ok {
		if f, fok := asFloat(v); !fok || f != math.Trunc(f) || f < 0 {
			return badRequest("merc is 0 the character itself, else its mercenary's hire slot")
		}
	}
	// a hand's second aura (color2 ... nodes2): a held item's kinds, on slot
	// 9 or 10 alone
	for _, col := range []string{"color2", "source2"} {
		if v, has := row[col]; has {
			if f, fok := asFloat(v); !fok || f != math.Trunc(f) || !database.ValidNPCTint(int64(f)) {
				return badRequest("%s is a 32-bit value (0xRRGGBBAA for the colour, a DictID for the source), 0 none", col)
			}
		}
	}
	k2, hasK2 := asFloat(row["kind2"])
	n2, hasN2 := asFloat(row["nodes2"])
	if _, has := row["kind2"]; has && (!hasK2 || k2 != math.Trunc(k2)) {
		return badRequest("kind2 is 0 none, 3 the particles, 7 an epic's look or 9 an energy skin")
	}
	if _, has := row["nodes2"]; has && (!hasN2 || n2 != math.Trunc(n2)) {
		return badRequest("nodes2 is where along the held item, 0-%d", database.AuraAlongMost)
	}
	if hasK2 && k2 != 0 || hasN2 && n2 != 0 {
		if !sok || !hand {
			return badRequest("a second aura (kind2 ... nodes2) is a held item's: slot 9 the main hand, 10 the off hand")
		}
		kk := int64(k2)
		if !hasK2 || kk == 0 {
			kk = database.AuraParticles // nodes2 alone: held to a hand's along
		}
		if !database.ValidItemAuraSecond(kk, int64(n2)) {
			return badRequest("the second aura is a held item's: kind2 0 none, 3 the particles, 7 an epic's look or 9 an energy skin; nodes2 where along it 0-%d", database.AuraAlongMost)
		}
	}
	if v, ok := row["color"]; ok {
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) || !database.ValidNPCTint(int64(f)) {
			return badRequest("color is 0xRRGGBBAA, 0 none; black 000000FF a dark aura")
		}
	}
	return checkAuraCols(cols, "kind", "source", "nodes")
}

// checkItemAuraRow holds an itemaura row to an item, a 32-bit colour and an
// aura the client reads, and its second aura (color2 ... nodes2) to a held
// item's.
func checkItemAuraRow(row map[string]any) error {
	if f, ok := asFloat(row["patternid"]); !ok || f != math.Trunc(f) || f < 0 {
		return badRequest("patternid is the item's record (Items)")
	}
	whole := func(col string) (int64, bool, bool) {
		v, has := row[col]
		if !has {
			return 0, false, true
		}
		f, fok := asFloat(v)
		return int64(f), true, fok && f == math.Trunc(f)
	}
	for _, col := range []string{"color2", "source2"} {
		if v, has, ok := whole(col); has && (!ok || !database.ValidNPCTint(v)) {
			return badRequest("%s is a 32-bit value (0xRRGGBBAA for the colour, a DictID for the source), 0 none", col)
		}
	}
	k2, hasK2, okK2 := whole("kind2")
	n2, _, okN2 := whole("nodes2")
	if !okK2 || !okN2 || hasK2 && !database.ValidItemAuraSecond(k2, n2) || !hasK2 && n2 != 0 && !database.ValidItemAuraSecond(database.AuraParticles, n2) {
		return badRequest("the second aura is a held item's: kind2 0 none, 3 the particles, 7 an epic's look or 9 an energy skin; nodes2 where along it 0-%d (0 with kind2 0)", database.AuraAlongMost)
	}
	if v, ok := row["color"]; ok {
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) || !database.ValidNPCTint(int64(f)) {
			return badRequest("color is 0xRRGGBBAA (0x3060FFFF a blue), 0 none: the aura's colour, AA how much of it")
		}
	}
	// a circlet (kind 8): an item worn on the head that is one (nodes its height
	// 0-100); an epic look or an energy skin (7, 9): a held item's own (nodes
	// where along it 0-100); a hat (10): an item worn on the head that is one
	// (its source a body with a hat built in, nodes 0-32 unused); a cape's
	// lights (11), a held item's stripes (12: nodes how many, 0-100), an
	// illusion's icing (13): the Christmas toys' (nodes their style)
	if kind, kok := asFloat(row["kind"]); kok && (kind == database.AuraCirclet || kind == database.AuraEpic || kind == database.AuraEnergy || kind == database.AuraHat ||
		kind == database.AuraLights || kind == database.AuraStripes || kind == database.AuraIcing) {
		if v, has := row["nodes"]; has {
			if f, fok := asFloat(v); !fok || f != math.Trunc(f) || !database.ValidItemAura(int64(kind), int64(f)) {
				return badRequest("a circlet's Nodes is how high on the head it sits, a held item's where along it: 1-%d percent, 0 the default", database.AuraAlongMost)
			}
		}
		cols := make(map[string]any, len(row))
		for k, v := range row {
			if k != "kind" && k != "nodes" {
				cols[k] = v
			}
		}
		return checkAuraCols(cols, "kind", "source", "nodes")
	}
	return checkAuraCols(row, "kind", "source", "nodes")
}

// ruleNameColumns are the name-keyed rule tables whose name a GM's write
// stores as database.NPCClassKey keys it (board 743: rows written with
// capitals had matched no one).
var ruleNameColumns = map[string]string{"npcclass": "name", "lootcreature": "npc_name", "npclevelrange": "name"}

// keyRuleNames stores a rule table's name in row as its key (ruleNameColumns):
// "Acolyte Satyr" as "acolyte satyr"; a "#<row>" key is kept as it is.
func keyRuleNames(table string, row map[string]any) {
	col, ok := ruleNameColumns[table]
	if !ok {
		return
	}
	if v, ok := row[col].(string); ok {
		row[col] = database.NPCClassKey(v)
	}
}

// checkTintRow holds an npctint row to a name and a 32-bit colour: a blank name
// would tint no NPC and say nothing.
func checkTintRow(row map[string]any) error {
	if name, _ := row["name"].(string); database.NPCClassKey(name) == "" {
		return badRequest("name is the NPC's name, as in NPCs (any case)")
	}
	if v, ok := row["color"]; ok {
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) || !database.ValidNPCTint(int64(f)) {
			return badRequest("color is 0xRRGGBBAA (0x2A7333FF black and green, Yhafiran's): each channel of the body times RR/FF, GG/FF, BB/FF, AA how much of it")
		}
	}
	if v, ok := row["glow"]; ok {
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) || !database.ValidNPCTint(int64(f)) {
			return badRequest("glow is 0xRRGGBBAA (0xFF606099 a soft red), 0 none: a light of the body's own in that colour, AA how much of it")
		}
	}
	// a hat on the NPC's head (aura_kind 10, its source a body with a hat built
	// in: Santa Claus's Santa Hat), past checkAuraCols' kinds
	if kind, kok := asFloat(row["aura_kind"]); kok && kind == database.AuraHat {
		cols := make(map[string]any, len(row))
		for k, v := range row {
			if k != "aura_kind" {
				cols[k] = v
			}
		}
		return checkAuraCols(cols, "aura_kind", "aura_source", "aura_nodes")
	}
	return checkAuraCols(row, "aura_kind", "aura_source", "aura_nodes")
}

// checkSpawnOnlyRow holds an npcspawnonly row to a name: a blank one would
// match no NPC and say nothing.
func checkSpawnOnlyRow(row map[string]any) error {
	if name, _ := row["name"].(string); database.NPCClassKey(name) == "" {
		return badRequest("name is the NPC's name, as in NPCs (any case)")
	}
	return nil
}

// checkLevelRangeRow holds an npclevelrange row to a name (or "#<row>") and
// whole levels from 0 to database.LevelRangeMost each way.
func checkLevelRangeRow(row map[string]any) error {
	if v, ok := row["name"]; ok {
		if name, _ := v.(string); database.NPCClassKey(name) == "" {
			return badRequest("name is the NPC's name, as in NPCs (any case), or \"#<its row's id>\"")
		}
	}
	for _, col := range []string{"below", "above"} {
		if v, ok := row[col]; ok {
			f, fok := asFloat(v)
			if !fok || f != math.Trunc(f) || f < 0 || f > database.LevelRangeMost {
				return badRequest("%s is a whole number of levels, 0 to %d", col, database.LevelRangeMost)
			}
		}
	}
	return nil
}

// checkNPCCoinsRow holds an npccoins row (work board 658) to a name's key and
// 0 <= coins_min <= coins_max (an edit giving one bound alone is held to 0 or more).
func checkNPCCoinsRow(row map[string]any) error {
	if v, ok := row["npc_name"]; ok {
		if name, _ := v.(string); database.NPCClassKey(name) == "" || database.NPCClassKey(name) != name {
			return badRequest("npc_name is the NPC's name as NPC classes key it: lower case, no trailing space or $")
		}
	}
	lo, hasLo := row["coins_min"]
	hi, hasHi := row["coins_max"]
	if hasLo && rowInt(row, "coins_min") < 0 || hasHi && rowInt(row, "coins_max") < 0 {
		return badRequest("coins_min and coins_max are 0 or more")
	}
	if hasLo && hasHi && lo != nil && hi != nil && rowInt(row, "coins_min") > rowInt(row, "coins_max") {
		return badRequest("coins_min is at most coins_max")
	}
	return nil
}

// checkMerchantPriceRow holds a merchantprice row (work board 880) to a
// merchant's name key, an item record and a price of 0 or more.
func checkMerchantPriceRow(row map[string]any) error {
	if v, ok := row["merchant"]; ok {
		if name, _ := v.(string); database.NPCClassKey(name) == "" || database.NPCClassKey(name) != name {
			return badRequest("merchant is the merchant's name as NPC classes key it: lower case, no trailing space or $")
		}
	}
	if _, ok := row["patternid"]; ok && rowInt(row, "patternid") <= 0 {
		return badRequest("patternid is an item record's id")
	}
	if v, ok := row["price"]; ok && (v == nil || rowInt(row, "price") < 0) {
		return badRequest("price is tunar for one, 0 or more")
	}
	return nil
}

// checkNPCTalkRow holds an npctalk row (work board 883) to a name's key, a node of 1 or more, and says and
// answers a client can draw (database.TalkNodeProblems: answers that read as JSON, each 63 characters at
// most, five beside Exit, no |). A next naming no node closes the conversation when picked.
func checkNPCTalkRow(row map[string]any) error {
	if v, ok := row["npc"]; ok {
		if name, _ := v.(string); database.NPCClassKey(name) == "" || database.NPCClassKey(name) != name {
			return badRequest("npc is the NPC's name as NPC classes key it: lower case, no trailing space or $")
		}
	}
	if _, ok := row["node"]; ok && rowInt(row, "node") < 1 {
		return badRequest("node is 1 or more (1 is where a talk starts)")
	}
	says, _ := row["says"].(string)
	choices, has := row["choices"].(string)
	if !has {
		choices = ""
	}
	if p := database.TalkNodeProblems(says, choices); len(p) > 0 {
		return badRequest("%s", strings.Join(p, "; "))
	}
	return nil
}

// liveCamps reads the camps' spawns again (entity/campspawn.go; the change is
// committed: the database is free).
func (s *Server) liveCamps() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadCampSpawns(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: " + s.d.World.CampSummary() + "; each pops its kinds as they are now the next time it comes back"
}

// liveRares reads the rare spawns' placeholders again (entity/npcrare.go; the
// change is committed: the database is free).
func (s *Server) liveRares() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadRareSpawns(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: " + s.d.World.RareSummary() + "; each placeholder rolls by it the next time it comes back"
}

// liveNPCTimes reads the NPCs of a time of day again (entity/npctime.go; the
// change is committed: the database is free).
func (s *Server) liveNPCTimes() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	_, changed, err := s.d.World.LoadNPCTimes(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d NPC(s) changed; %s", changed, s.d.World.NPCTimeSummary())
}

// checkNPCTimeRow holds an npctime row to an NPC's name (or #row) and day or
// night.
func checkNPCTimeRow(row map[string]any) error {
	if v, ok := row["name"]; ok {
		if name, _ := v.(string); database.NPCClassKey(name) == "" {
			return badRequest("name is the NPC's name, as in NPCs (any case), or #<row> for one row")
		}
	}
	if v, ok := row["time"]; ok {
		t, _ := v.(string)
		if _, ok := database.NPCTimeOf(t); !ok {
			return badRequest("time is day or night")
		}
	}
	return nil
}

// liveRareCycles reads the NPCs only sometimes there again
// (entity/npcrarecycle.go; the change is committed: the database is free).
func (s *Server) liveRareCycles() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadRareCycles(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: " + s.d.World.RareCycleSummary() + "; each is gone now for a time drawn up to its gone_max, then on its clock"
}

// liveBatCamps reads the vampires' bat camps again (entity/batcamp.go).
func (s *Server) liveBatCamps() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	n, err := s.d.World.LoadBatCamps(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d bat camps; those whose turn it is come up afresh", n)
}

// liveMove reads how the creatures of a name move again (entity/movement.go;
// the change is committed: the database is free).
func (s *Server) liveMove() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadMoveRules(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: the next step of every creature of that name uses it"
}

// liveRowWander reads every creature's own wander again (table npcwander,
// entity/movement.go; the change is committed: the database is free), as the
// game's /move roamer, /clone roamer and /place ... roamer do
// (handlers/gmnpcrow.go reloadNPCExtras).
func (s *Server) liveRowWander() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if _, err := s.d.World.LoadRowWander(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: the next leg each wanderer chooses"
}

// checkNPCWanderRow holds an npcwander row to what a wander can be: npcid an
// npcs row's id, radius a number no wider than a GM's command sets
// (database.MaxWanderRadius); below 0 is read as -1 (it stands).
func checkNPCWanderRow(row map[string]any) error {
	if v, ok := row["npcid"]; ok && v != nil {
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) || f < 1 {
			return badRequest("npcid is an npcs row's id (a whole number from 1)")
		}
	}
	v, ok := row["radius"]
	if !ok || v == nil {
		return nil
	}
	f, fok := asFloat(v)
	if !fok || math.IsNaN(f) || math.IsInf(f, 0) || f > database.MaxWanderRadius {
		return badRequest("radius is a number of units up to %d (0: its name's or the server's; below 0: it stands on its spawn)",
			database.MaxWanderRadius)
	}
	return nil
}

// checkNPCMoveRow holds an npcmove row's speed to what a wander can walk
// (database.CheckNPCMoveSpeed): 0, its body's own walk, or 0.5 to 9.9 units a
// second; a row that leaves it out takes the default 0.
func checkNPCMoveRow(row map[string]any) error {
	v, ok := row["speed"]
	if !ok || v == nil {
		return nil
	}
	f, fok := asFloat(v)
	if !fok || math.IsInf(f, 0) {
		return badRequest("speed is a number of units a second (0: the server's walk, 5.0)")
	}
	if err := database.CheckNPCMoveSpeed(f); err != nil {
		return badRequest("%v", err)
	}
	return nil
}

// liveCMCatalog reads the class masteries again (entity/cmbuy.go; the change
// is committed: the database is free).
func (s *Server) liveCMCatalog() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	n, err := s.d.World.LoadCMCatalog(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return fmt.Sprintf("at once: %d ranks; every list opened from now on, and the stats of the characters online", n)
}

// liveCharCMs puts a character's masteries, as charcms holds them now, on it
// where it stands.
func (s *Server) liveCharCMs(before, after map[string]any) string {
	row := after
	if row == nil {
		row = before
	}
	id, ok := asFloat(row["serverid"])
	if !ok || s.d.World == nil || s.d.DB == nil {
		return "at the character's next login"
	}
	owned, err := database.NewSQLiteCharacterStore(s.d.DB).LoadOwnedCMs(uint32(id))
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	if name, online := s.d.World.ReloadCMs(uint32(id), owned); online {
		return fmt.Sprintf("at once: %s holds %d masteries now (its points are not changed: #cmreset in the game gives them back)", name, len(owned))
	}
	return "at the character's next login"
}

// liveCharFaction applies a charfactions edit where the character stands, so
// its logout does not save the old standing over it.
func (s *Server) liveCharFaction(before, after map[string]any) string {
	if s.d.World == nil {
		return "at the character's next login"
	}
	text := func(v any) string { str, _ := v.(string); return str }
	var name string
	var online bool
	if before != nil && (after == nil || text(before["faction"]) != text(after["faction"])) {
		if id, ok := asFloat(before["serverid"]); ok {
			name, online = s.d.World.SetOnlineFaction(uint32(id), text(before["faction"]), 0, true)
		}
	}
	if after != nil {
		id, ok1 := asFloat(after["serverid"])
		v, ok2 := asFloat(after["standing"])
		if ok1 && ok2 {
			name, online = s.d.World.SetOnlineFaction(uint32(id), text(after["faction"]), int(v), false)
		}
	}
	if online {
		return fmt.Sprintf("applied where %s stands: their faction window shows it the next time it opens", name)
	}
	return "at the character's next login"
}

func (s *Server) liveNPC(action string, before, after map[string]any) string {
	if s.d.World == nil || s.d.NPCs == nil {
		return "no world is running: at the next start"
	}
	var msgs []string
	if before != nil {
		bid, _ := asFloat(before["id"])
		aid := bid
		if after != nil {
			aid, _ = asFloat(after["id"])
		}
		if after == nil || aid != bid {
			if name, ok := s.d.World.RemoveNPC(entity.EntityID(bid)); ok {
				msgs = append(msgs, fmt.Sprintf("%s left the world", name))
			}
		}
	}
	if after != nil {
		id, _ := asFloat(after["id"])
		rec, err := s.d.NPCs.GetNPC(int(id))
		if err != nil {
			return "not applied to the world: " + err.Error()
		}
		class, _ := s.d.NPCs.NPCClassOf(rec.NPCName)
		created, err := s.d.World.UpsertNPC(rec, class)
		switch {
		case err != nil:
			msgs = append(msgs, "not applied to the world: "+err.Error())
		case created:
			msgs = append(msgs, fmt.Sprintf("%s spawned in %s at (%.0f, %.0f, %.0f)", rec.NPCName,
				placeName(rec.World, rec.XCoord, rec.YCoord, rec.ZCoord), rec.XCoord, rec.YCoord, rec.ZCoord))
		default:
			msgs = append(msgs, fmt.Sprintf("%s changed in the world: it leaves every view for a second and comes back as edited, on its spawn point", rec.NPCName))
		}
	}
	return strings.Join(msgs, "; ")
}

func (s *Server) liveNPCClass(before, after map[string]any) string {
	if s.d.World == nil {
		return "no world is running: at the next start"
	}
	var msgs []string
	if before != nil && (after == nil || fmt.Sprint(before["name"]) != fmt.Sprint(after["name"])) {
		n := s.d.World.SetNPCClass(database.NPCClassKey(fmt.Sprint(before["name"])), 0)
		msgs = append(msgs, fmt.Sprintf("%d NPCs named %q are warriors again", n, before["name"]))
	}
	if after != nil {
		class, _ := asFloat(after["class"])
		n := s.d.World.SetNPCClass(database.NPCClassKey(fmt.Sprint(after["name"])), int(class))
		msgs = append(msgs, fmt.Sprintf("%d NPCs named %q swing as a %s now", n, after["name"], className(int(class))))
	}
	return strings.Join(msgs, "; ")
}

func (s *Server) liveAccount(a *actor, action string, before, after map[string]any) string {
	row := after
	if row == nil {
		row = before
	}
	id, _ := asFloat(row["accountid"])
	banned := func(m map[string]any) bool {
		if m == nil {
			return false
		}
		st, ok := asFloat(m["acctstatus"])
		return ok && st < 0
	}
	if action == "delete" || (banned(after) && !banned(before)) {
		n := handlers.EjectAccount(s.d.Sessions, int(id))
		s.sessions.endAccount(int(id), "")
		s.revokeAccountTokens(int(id))
		if action == "delete" {
			return fmt.Sprintf("account deleted; %d game session(s) ejected", n)
		}
		return fmt.Sprintf("banned: %d game session(s) ejected; the next login is refused", n)
	}
	if banned(before) && !banned(after) {
		return "unbanned: the account may log in again"
	}
	level := func(m map[string]any) int {
		v, _ := asFloat(m["acctlevel"])
		return int(v)
	}
	if action == "update" && level(before) >= s.cfg.MinLevel && level(after) < s.cfg.MinLevel {
		// however it came (set_account_level, a revert): no longer a GM, so
		// nothing of the panel's works for it any more
		s.sessions.endAccount(int(id), "")
		n := s.revokeAccountTokens(int(id))
		msg := fmt.Sprintf("no longer a GM: its panel sessions ended and %d token(s) were revoked", n)
		if roles := s.lowerRoles(int(id)); len(roles) > 0 {
			who, ops := roleWords(roles)
			msg += "; it is " + who + " still (" + ops + ")"
		}
		return msg
	}
	if action == "update" && level(before) < s.cfg.MinLevel && level(after) >= s.cfg.MinLevel {
		if roles := s.lowerRoles(int(id)); len(roles) > 0 {
			// what it made as a tester or a storyteller was made for its
			// tables: no token of that kind goes on acting as a GM
			s.sessions.endAccount(int(id), "")
			n := s.revokeAccountTokens(int(id))
			who, _ := roleWords(roles)
			return fmt.Sprintf("a GM now, no longer held as %s: its panel sessions ended and its %d token(s) from then were revoked", who, n)
		}
	}
	return ""
}

func (s *Server) liveCharacter(a *actor, action string, before, after map[string]any) string {
	s.countTunarEdit(action, before, after) // ops_economy.go
	s.refreshRaceLabels(before, after)      // live_racesize.go
	s.refreshClassLabels(before, after)     // live_classdefs.go
	s.refreshRaceLooks(before, after)       // live_racesize.go
	row := after
	if row == nil {
		row = before
	}
	id, _ := asFloat(row["serverid"])
	p, online := s.onlineCharacter(uint32(id))
	if !online {
		if action == "delete" {
			return ""
		}
		return "the character is offline: everything at its next login"
	}
	sess := handlers.SessionOfCharacter(s.d.World, s.d.Sessions, uint32(id))
	if action == "delete" {
		if sess != nil {
			handlers.Eject(sess)
		}
		return fmt.Sprintf("%s was in the world and was ejected", p.Name)
	}
	if action != "update" {
		return ""
	}
	var done, later []string
	changed := func(col string) bool { return !sameValue(before[col], after[col]) }
	if changed("level") {
		lvl, _ := asFloat(after["level"])
		lvl = min(lvl, float64(entity.LevelCap(s.characterOfGM(int64(id)))))
		if s.d.World.SetPlayerLevel(uint32(id), int(lvl)) && sess != nil {
			handlers.SendLevel(sess, int(lvl), s.d.World.CharacterBar(uint32(id)), s.d.World.CharacterTrainerCap(uint32(id), int(lvl)))
		}
		done = append(done, fmt.Sprintf("level %d", int(lvl)))
	}
	if changed("tunar") || changed("bankTunar") {
		t, _ := asFloat(after["tunar"])
		b, _ := asFloat(after["bankTunar"])
		if database.AccountBankOn() {
			// the bank is the account's, not this column (database/accountbank.go)
			if _, cur, ok := s.d.World.PurseOf(uint32(id)); ok {
				b = float64(cur)
			}
		}
		if s.d.World.SetPlayerTunar(uint32(id), int(t), int(b)) && sess != nil {
			handlers.SendPlayerTunar(sess, int64(t))
		}
		done = append(done, fmt.Sprintf("%d tunar, %d in the bank", int(t), int(b)))
	}
	if changed("x") || changed("y") || changed("z") || changed("world") {
		x, _ := asFloat(after["x"])
		y, _ := asFloat(after["y"])
		z, _ := asFloat(after["z"])
		w, _ := asFloat(after["world"])
		if msg, err := s.teleportLive(p, float32(x), float32(y), float32(z), byte(w)); err != nil {
			later = append(later, "not moved: "+err.Error()+" (they will be saved where they stand at logout)")
		} else {
			done = append(done, msg)
		}
	}
	for _, c := range []string{"charName", "tclass", "race", "sex", "modelid", "haircolor", "hairlength", "hairstyle",
		"faceoption", "tpstrength", "tpstamina", "tpagility", "tpdexterity", "tpwisdom", "tpintel", "tpcharisma",
		"totalXP", "unusedTP", "totalTP", "humType", "accountid"} {
		if changed(c) {
			later = append(later, c)
		}
	}
	msg := p.Name + " is in the world"
	if len(done) > 0 {
		msg += ": applied now: " + strings.Join(done, ", ")
	}
	if len(later) > 0 {
		msg += "; at their next login: " + strings.Join(later, ", ")
	}
	return msg
}

// onlineCharacter is the world's player for a character, if it is in the
// world.
func (s *Server) onlineCharacter(serverID uint32) (entity.PlayerState, bool) {
	if s.d.World == nil {
		return entity.PlayerState{}, false
	}
	return s.d.World.PlayerByCharacter(serverID)
}

// teleportLive moves a character who is in the world, as the account pages'
// teleport does (a harbormaster's warp), once the place passes the game's
// checks.
func (s *Server) teleportLive(p entity.PlayerState, x, y, z float32, world byte) (string, error) {
	w, err := handlers.ValidateTeleport(x, y, z, world)
	if err != nil {
		return "", err
	}
	if !handlers.TeleportOnlineCharacter(s.d.World, s.d.Sessions, p.ID, x, y, z, w) {
		return "", fmt.Errorf("%s has no session to send it to", p.Name)
	}
	return fmt.Sprintf("teleported to (%.0f, %.0f, %.0f) in %s", x, y, z, placeName(int(w), x, y, z)), nil
}

// sessionFor is a character's in-world session, or nil.
func (s *Server) sessionFor(serverID uint32) *session.Session {
	return handlers.SessionOfCharacter(s.d.World, s.d.Sessions, serverID)
}

// placeName is worldName with, in the Plane of Sky, the isle at (x, y, z)
// (skyisles): "Plane of Sky (Night Chain 1)".
func placeName(w int, x, y, z float32) string {
	return skyisles.Place(w, worldName(w), x, y, z)
}

func worldName(w int) string {
	names := handlers.WorldNames()
	if w >= 0 && w < len(names) {
		return names[w]
	}
	return fmt.Sprintf("world %d", w)
}

func className(c int) string {
	for _, e := range enums()["class"] {
		if e.Value == c {
			return e.Label
		}
	}
	return fmt.Sprintf("class %d", c)
}

func raceName(r int) string {
	for _, e := range enums()["race"] {
		if e.Value == r {
			return e.Label
		}
	}
	return fmt.Sprintf("race %d", r)
}

// checkNPCDialogRow holds npcdialog.use to its values (empty a talk's line,
// ambient, shop, mortal, nofood: database.DialogUseValid); another would be a line said
// nowhere.
func checkNPCDialogRow(row map[string]any) error {
	v, ok := row["use"]
	if !ok || v == nil {
		return nil
	}
	var u string
	switch x := v.(type) {
	case string:
		u = x
	case []byte:
		u = string(x)
	default:
		return badRequest("use is text: empty (a talk's line), ambient, shop, mortal or nofood")
	}
	if !database.DialogUseValid(u) {
		return badRequest("use %q is none of empty (a talk's line), ambient (said aloud, unprompted, to the players near), "+
			"shop (the greeting atop the speaker's merchant window), mortal (all the named speaker says to a player who is no vampire) or nofood (the named merchant's refusal to sell a vampire food or drink)", u)
	}
	return nil
}

// liveContent puts the content packs in force (handlers/contentlock.go).
func (s *Server) liveContent() string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	c, err := handlers.ReloadContent(s.d.DB, s.d.World, s.d.Sessions)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	return "at once: " + c.String()
}
