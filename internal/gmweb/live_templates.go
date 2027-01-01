package gmweb

import (
	"fmt"
	"math"
	"strings"

	"github.com/eqoa/server/internal/database"
)

// The NPCs' class templates (entity/classtemplate.go, tables classtemplates
// and npctemplate): an edit of either is the world's at once, every NPC of a
// name given its template's numbers (or its own back) where it stands, and
// the next fight by it uses its abilities.

// classTemplateAbilitiesHelp is the abilities column's form, for the catalog.
const classTemplateAbilitiesHelp = `a JSON list, each {"kind": nuke | aoe | lifetap | heal | taunt | buff | root (those three a pet's; a root holds what the pet fights, and round it for an area spell) | debuff (a creature's: the stats the spell it names takes, on the player it fights, for the spell's time; "no_cure": true, no cure takes it off) | ` +
	`strip (a creature's: every beneficial effect on what it fights ends, buffs, damage shields, heals over time, invulnerabilities, the harmful and the Boon left on, and a GM's #testmode goes off; "name": what its lines call it (Dispel), or "spell" / "spell_id": a spell whose name, cast time and visual it takes, nothing else of it) | ` +
	`dot (its spell's damage over time on what it fights, a pet's or a creature's, its ticks its hits, kept up: cast again as the one on its target runs out, never two of one caster's on one target) | ` +
	`hitheal (a creature's: "heal" hit points at every hit that lands on it, the hit whole) | prefer (a creature's: "foes", a list of names it fights first whenever one is on its hate list) | ` +
	`summon (a creature's, once a fight below "below" %: "count" copies of the NPC "npc" beside it in its fight; "share" %: each fights by its template at that share of its figures and hit points, rolled as its own, and dies with it; "life" seconds (2-3600): each leaves the world that long after it rises, no corpse; 0 or none, it stays until the fight ends) | ` +
	`enrage (a creature's, once a fight below "below" %: "grow" % bigger, every "every" s the players of its hate list beyond its reach pulled to it, "rampage" % of each melee hit on its target on the second of its hate list in its reach; its size back at the fight's end) | ` +
	`proc (a creature's melee proc on every fight: "spell"/"spell_id" a proc buff whose proc it has at a pet's chance of its level, the buff cast on itself as its fight begins and again at the buff's time, or "proc_chance", "proc_damage", "proc_name", "resist"; "fx" its look at what each proc hits) | ` +
	`veil (a creature's: at every melee hit that lands, "tap_pct" % of its own most hit points taken from what it hit into itself, cut by "resist"; "fx" its look at what each tap hits (none: no look), "name", or "spell"/"spell_id" a buff of that name cast on itself as its fight begins and again at its time) | ` +
	`killsay (a creature's: "say" its line in /say when a hit of its own kills one of "foes", names) | ` +
	`laststand (a creature's, once a fight at "below" % or under while a non-player (a pet, a mercenary, an NPC) alive on its hate list is hitting it: healed to full, its damage "damage_pct" % (200 doubled) for the rest of that fight; "say" its line) | ` +
	`ward (a creature's, once a fight below "below" %: for the rest of that fight every hit that lands on it heals it "heal" more and is answered with "damage" on whoever landed it, pure (no resist); "name" its lines' (Ward), "say" its line) | ` +
	`deathhold (a creature's, once a fight: the hit that would kill it leaves it at 1 hit point, and for "hold" seconds (30) it is frozen, nothing landing on it, nothing of its own done; then its fight goes on and the next hit kills it; "say" its line) | ` +
	`rampage (hits the creature's primary target first, then splashes players, pets and mercenaries within "radius" of that target (10 metres, up to 50) and in front of and visible to the creature; splash reaches a player in /testinvis only when part of its fight; "chance" % of its melee rounds, or on a clock: "every" s (2-3600), "first" s into the fight, "chance" then % of its due times (0 every one); "damage_pct" % of a separate melee roll on each target (100), or "crit_pct" % of its crit (its special at its level, fixed, through armour); "from" the level it rampages from (0 any), "classes" the classes that do (none: all); "front" also limits untargeted pulses to the creature's front; "name" its lines' (Rampage), "fx" its swing's look (its round's), "say" its line) | ` +
	`swarm (a boss's announced wind-up, Festering Jack's Swarm Mentality: on a clock ("every" 2-3600 s, longer than its hold; "first"; "chance") it roots itself and says "say" (none: its name and "!"), then "hold" s later (5, up to 30) lands "count" (4, up to 10) of its melee hits on the one it fights and kills outright every player within "radius" (20, up to 60) it has a clear line to; a players' spell named in "breaks" (["Harass"]) landing on it while rooted breaks it with nothing; "name" its lines' (Swarm Mentality), "fx" its look) | ` +
	`port (a boss's moment, Graal the Leviathan's: on a clock of its fight ("every" 2-3600 s, "first", "chance") it is put at once on the other of its two places, its spawn and "to" ([world, x, y, z], its own world), whole, its hate, enemy and chase forgotten, everything harmful on it gone, as a fresh spawn there; the players who fought it told, "say" its line in /say; never while a quest's bind event holds it (rooted, no port); a creature with one never gives up at the water's edge (it waits there, its hate kept, healed by its ports alone) and keeps to the side it is on, the water or the land, in a chase and in whom it takes up on sight) | ` +
	`cloud (a cloud left on the ground where it stands when its own cast of "spell_id" lands (its area burst): for "tick_for" s (15, up to 600) every "every" s (2.5, 0.5-60), the first one tick after, each player within "radius" (1-200) of it across and as far up or down takes "damage", cut by "resist" (none: all of it) down to "tick_at_cap" at the cap (0: the server's own share), in proportion between; players' pets and mercenaries in it are hit as its area spells hit them; one who steps out takes nothing; it goes when it dies or its fight ends; "model" (a body's DictID) at "size" ("count" of them, 1-12: one at its centre, the rest on a ring) is its look, none for 0; "name" its lines' (Cloud); a second landing lays it again) | ` +
	`"every": seconds from one cast's start to the next (2-3600), "first": seconds into a fight before the first, ` +
	`"chain": true to cast it as soon as the ability before it is cast (its clock then unused), ` +
	`"chance": % of its due casts (100), "damage_pct": % of its spell's figures (100), ` +
	`"hate_add": flat hate a pet's taunt or harmful spell (nuke aoe lifetap dot root debuff) adds on each foe it lands on, once a cast, ` +
	`none for a resisted one (0 to 100000; 0 none; a taunt's before the server's taunt setting and the pet's cuts, or on its margin at ` +
	`the setting's 0), ` +
	`"max_recast" / "max_cast": the longest recast / cast time in seconds of a spell it picks (0 any), ` +
	`"cast": the seconds its spell takes to cast in place of the record's whole seconds (0 the record's: 0.5 a half second), ` +
	`"line": words its spell's name must hold, "spell": a spell's name to cast whatever the level, ` +
	`"below": a heal's % of hit points under which it casts (50), "from": the NPC level from which it casts it (0 any); ` +
	`a creature's: "heal_pct" on a heal: that % of its most hit points (100 whole) in place of its spell's figure, its spell (or "name") its look, ` +
	`"cooldown": the least seconds from one cast to the next across its fights, its deaths and a restart that keeps the sessions (0 none), ` +
	`"say": its line in /say as it lands, "proc_chance" / "proc_damage" / "proc_name": a melee proc its landing gives it for the rest of that fight ` +
	`(that % of its melee hits that land do that much more, fixed, cut by its "resist" (FR, CR, LR, AR, PR, DR or MIND) when it names one), "damage": a nuke's or a lifetap's fixed figure in place of its spell's (a lifetap's all back on it), ` +
	`"resist": FR CR LR AR PR DR or MIND, the resist that cuts a fixed figure (none: it lands as it is), "fx": the visual of one that pins no spell, ` +
	`"out_of_reach": true to cast it only while what it fights stands beyond its melee reach (rooted, snared, kiting), within "range" (100) and in its sight; ` +
	`"classes": [0-14, ...], the classes that cast it on a template of the creature's own class (-1; none: every class); ` +
	`a pet's (Pet class templates): "target": self | owner (where its heal or buff lands: itself, the default, or its owner), "spells_of": the class ` +
	`0-14 whose spells it picks, "stat": the stat a buff raises (ac str sta agi dex wis int cha hp power), "element": a ` +
	`harmful spell's (fire cold lightning poison disease arcane), "heal_pct": a heal of that % of its most hit points (cast ` +
	`by size: the biggest due it is missing), "hits": a taunt's damage by level, [[level, least, most], ...] landing as it is, ` +
	`"while_out": true, a buff on its owner that comes off when the pet goes and is never kept over a logout}; ` +
	`e.g. [{"kind": "aoe", "every": 15, "first": 2}, {"kind": "nuke", "chain": true}]`

// liveTemplates reads the templates and the names given them again (the
// change is committed: the database is free) and says what the NPCs of the
// row now fight by.
func (s *Server) liveTemplates(table string, before, after map[string]any) string {
	if s.d.World == nil || s.d.DB == nil {
		return "no world is running: at the next start"
	}
	all, err := s.d.World.LoadClassTemplates(s.d.DB)
	if err != nil {
		return "not applied to the world: " + err.Error()
	}
	text := func(m map[string]any, col string) string {
		if m == nil || m[col] == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(m[col]))
	}
	row := after
	if row == nil {
		row = before
	}
	var msgs []string
	switch table {
	case "petstats":
		msgs = append(msgs, fmt.Sprintf("from the next summoning: the pets of spell %s are its row's", text(row, "spellid")))
		if after == nil {
			msgs[len(msgs)-1] = fmt.Sprintf("from the next summoning: the pets of spell %s are as before", text(row, "spellid"))
		}
	case "pettemplate":
		spell := database.TemplateKey(text(row, "spell"))
		if after == nil {
			msgs = append(msgs, fmt.Sprintf("from the next summoning: the pets of %q fight as before (no template; a weapon "+
				"version by its base row, if there is one); those out now keep theirs", spell))
			break
		}
		msgs = append(msgs, fmt.Sprintf("from the next summoning: the pets of %q fight by the %q template; those out now keep "+
			"theirs", spell, database.TemplateKey(text(after, "template"))))
	case "npctemplate":
		name := database.NPCClassKey(text(row, "name"))
		if after == nil {
			msgs = append(msgs, fmt.Sprintf("at once: the NPCs named %q fight as before, by no template", name))
			break
		}
		tmpl := database.TemplateKey(text(after, "template"))
		of, _ := s.d.World.NPCTemplateCount(tmpl)
		msgs = append(msgs, fmt.Sprintf("at once: the NPCs named %q fight by the %q template (%d by it in all), "+
			"its hit points theirs where they stand and its abilities their next fight's", name, tmpl, of))
		if before != nil && database.NPCClassKey(text(before, "name")) != name {
			msgs = append(msgs, fmt.Sprintf("those named %q fight as before", database.NPCClassKey(text(before, "name"))))
		}
	default:
		name := database.TemplateKey(text(row, "name"))
		of, _ := s.d.World.NPCTemplateCount(name)
		switch {
		case after == nil:
			msgs = append(msgs, fmt.Sprintf("at once: no NPC fights by %q; an npctemplate row naming it gives nothing now", name))
		case of == 0:
			msgs = append(msgs, fmt.Sprintf("ready: no NPC fights by %q (an npctemplate row gives it to the NPCs of a name)", name))
		default:
			msgs = append(msgs, fmt.Sprintf("at once: %d NPCs fight by %q, their hit points where they stand and its abilities their next fight's", of, name))
		}
	}
	for _, p := range s.d.World.ClassTemplateProblems() {
		msgs = append(msgs, p)
	}
	msgs = append(msgs, fmt.Sprintf("%d NPCs fight by a template", all))
	return strings.Join(msgs, "; ")
}

// checkClassTemplateRow holds a classtemplates row to what an NPC can fight
// by (database.CheckClassTemplate): a name, a class of the fifteen or -1,
// percents in bounds, a special that comes with a damage, abilities a JSON
// list of ones the server knows. A column an insert leaves out takes the
// table's default.
func checkClassTemplateRow(row map[string]any) error {
	name, ok := row["name"]
	if !ok || name == nil || database.TemplateKey(fmt.Sprint(name)) == "" {
		return badRequest("name is the template's name")
	}
	t := database.ClassTemplate{Name: fmt.Sprint(name), Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 100}
	ints := map[string]*int{"class": &t.Class, "hp_pct": &t.HPPct, "taken_pct": &t.TakenPct, "melee_pct": &t.MeleePct,
		"special_chance": &t.SpecialChance, "special_from": &t.SpecialFrom, "kick_damage": &t.KickDamage, "fight_regen": &t.FightRegen, "shield_damage": &t.ShieldDamage, "proc_chance": &t.ProcChance, "proc_damage": &t.ProcDamage, "resist_pct": &t.ResistPct, "melee_fixed": &t.MeleeFixed, "melee_min": &t.MeleeMin, "special_fixed": &t.SpecialFixed, "special_away": &t.SpecialAway}
	for col, dst := range ints {
		v, ok := row[col]
		if !ok || v == nil {
			continue
		}
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) || math.Abs(f) > 1e6 {
			return badRequest("%s is a whole number", col)
		}
		*dst = int(f)
	}
	floats := []struct {
		col, what string
		dst       *float64
	}{
		{"special_damage", "the special's damage a level", &t.SpecialDamage},
		{"special_every", "seconds from one timed special to the next (0 none)", &t.SpecialEvery},
		{"special_first", "seconds into a fight for the first timed special (a pet's or an NPC fight's: a creature's crit opens every fight)", &t.SpecialFirst},
		{"special_jitter", "seconds either way on each timed special", &t.SpecialJitter},
		{"kick_every", "seconds from one kick to the next (0 none)", &t.KickEvery},
		{"kick_first", "seconds into a fight for the first kick", &t.KickFirst},
		{"run_speed", "units a second in a chase and on its way home (0 the creatures' 9.9)", &t.RunSpeed},
		{"resist_fail", "the percent a resist fails against it altogether, twice this in part (0-30)", &t.ResistFail},
	}
	for _, c := range floats {
		if v, ok := row[c.col]; ok && v != nil {
			f, fok := asFloat(v)
			if !fok || math.IsNaN(f) || math.IsInf(f, 0) {
				return badRequest("%s is a number: %s", c.col, c.what)
			}
			*c.dst = f
		}
	}
	if v, ok := row["special"]; ok && v != nil {
		t.Special = strings.TrimSpace(fmt.Sprint(v))
	}
	if v, ok := row["shield_resist"]; ok && v != nil {
		t.ShieldResist = strings.TrimSpace(fmt.Sprint(v))
	}
	if v, ok := row["proc_resist"]; ok && v != nil {
		t.ProcResist = strings.TrimSpace(fmt.Sprint(v))
	}
	if v, ok := row["resist_kind"]; ok && v != nil {
		t.ResistKind = strings.TrimSpace(fmt.Sprint(v))
	}
	if v, ok := row["taken_resist"]; ok && v != nil {
		t.TakenResist = strings.TrimSpace(fmt.Sprint(v))
	}
	if v, ok := row["abilities"]; ok && v != nil {
		list, err := database.ParseTemplateAbilities(fmt.Sprint(v))
		if err != nil {
			return badRequest("%v", err)
		}
		t.Abilities = list
	}
	if err := database.CheckClassTemplate(t); err != nil {
		return badRequest("%v", err)
	}
	return nil
}

// checkPetTemplateRow holds a pettemplate row to what a pet can be summoned
// by (database.CheckPetTemplate). Whether the template is there is the
// world's to say (the answer's line).
func checkPetTemplateRow(row map[string]any) error {
	p := database.PetTemplate{SwingClass: -1, Swing: -1}
	if v, ok := row["spell"]; ok && v != nil {
		p.Spell = fmt.Sprint(v)
	}
	if v, ok := row["template"]; ok && v != nil {
		p.Template = fmt.Sprint(v)
	}
	ints := map[string]*int{"swing_class": &p.SwingClass, "swing": &p.Swing, "round_ms": &p.RoundMS}
	for col, dst := range ints {
		v, ok := row[col]
		if !ok || v == nil {
			continue
		}
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) || math.Abs(f) > 1e6 {
			return badRequest("%s is a whole number", col)
		}
		*dst = int(f)
	}
	if v, ok := row["weapon"]; ok && v != nil {
		f, fok := asFloat(v)
		if !fok || (f != 0 && f != 1) {
			return badRequest("weapon is 0 or 1")
		}
	}
	if err := database.CheckPetTemplate(p); err != nil {
		return badRequest("%v", err)
	}
	return nil
}

// checkPetStatsRow holds a petstats row to what a pet can be summoned by
// (database.CheckPetStats, its stances and abilities read as the world reads
// them). A column an insert leaves out takes the table's default.
func checkPetStatsRow(row map[string]any) error {
	p := database.PetStats{}
	ints := map[string]*int{"spellid": &p.SpellID, "level": &p.Level, "ac": &p.AC, "str": &p.Str, "sta": &p.Sta,
		"agi": &p.Agi, "dex": &p.Dex, "wis": &p.Wis, "intelligence": &p.Int, "cha": &p.Cha, "hp": &p.HP, "power": &p.Power,
		"hot": &p.HoT, "pot": &p.PoT, "ar": &p.AR, "cr": &p.CR, "lr": &p.LR, "fr": &p.FR, "pr": &p.PR, "dr": &p.DR,
		"str_max": &p.StrMax, "sta_max": &p.StaMax, "agi_max": &p.AgiMax, "dex_max": &p.DexMax, "wis_max": &p.WisMax,
		"int_max": &p.IntMax, "cha_max": &p.ChaMax, "hp_factor": &p.HPFactor, "off_mod": &p.OffMod, "def_mod": &p.DefMod,
		"wpn1_dmg": &p.Wpn1Dmg, "wpn2_dmg": &p.Wpn2Dmg}
	for col, dst := range ints {
		v, ok := row[col]
		if !ok || v == nil {
			continue
		}
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) || math.Abs(f) > 1e9 {
			return badRequest("%s is a whole number", col)
		}
		*dst = int(f)
	}
	text := func(col string) string {
		if v, ok := row[col]; ok && v != nil {
			return strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
		}
		return ""
	}
	p.Type, p.Wpn1Type, p.Wpn2Type = text("type"), text("wpn1_type"), text("wpn2_type")
	if _, err := database.ParsePetStances(text("stances")); err != nil {
		return badRequest("stances: %v", err)
	}
	if v, ok := row["abilities"]; ok && v != nil {
		if _, err := database.ParseTemplateAbilities(fmt.Sprint(v)); err != nil {
			return badRequest("%v", err)
		}
	}
	if err := database.CheckPetStats(p); err != nil {
		return badRequest("%v", err)
	}
	return nil
}

// checkNPCTemplateRow holds an npctemplate row to a name and a template's
// name. Whether the template is there is the world's to say (the answer's
// live line): a row naming none gives its NPCs nothing.
func checkNPCTemplateRow(row map[string]any) error {
	if v, ok := row["name"]; !ok || v == nil || database.NPCClassKey(fmt.Sprint(v)) == "" {
		return badRequest("name is the NPCs' name (as NPC classes key it: lower case, no trailing $)")
	}
	if v, ok := row["template"]; !ok || v == nil || database.TemplateKey(fmt.Sprint(v)) == "" {
		return badRequest("template is a Class templates name (tank, melee, wizard, necromancer, shadowknight, or a GM's)")
	}
	return nil
}
