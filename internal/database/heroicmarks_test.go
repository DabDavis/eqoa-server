package database

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	godTouched = "FR:25,CR:25,LR:25,AR:25,PR:25,DR:25"
	godborn    = "STR:5,STA:5,AGI:5,DEX:5,WIS:5,INT:5,CHA:5," +
		"STRMax:25,STAMax:25,AGIMax:25,DEXMax:25,WISMax:25,INTMax:25,CHAMax:25"
)

func TestHeroicMarksRedemption(t *testing.T) {
	db, chars := newCharDB(t)
	set := HeroicMarksFor("mythic_nagafen")
	seedHeroicMasteries(t, db)
	for range 2 {
		if err := db.InstallHeroicMarks(); err != nil {
			t.Fatal(err)
		}
	}
	var name, effects string
	var rank, parent, cost, level, spent int
	if err := db.QueryRow(`SELECT name,rank,parent,cost,level,spent,effects FROM cmcatalog WHERE id=?`, set.Mastery.ID).
		Scan(&name, &rank, &parent, &cost, &level, &spent, &effects); err != nil {
		t.Fatal(err)
	}
	if name != "God Touched II" || rank != 2 || parent != set.Mastery.Base || cost != 75 || level != 50 || spent != 500 || effects != godTouched {
		t.Fatalf("bad second rank: %q rank %d parent %d cost %d level %d spent %d effects %q", name, rank, parent, cost, level, spent, effects)
	}
	a := &CharacterRecord{AccountID: 1, CharName: "Ember"}
	b := &CharacterRecord{AccountID: 1, CharName: "Ash"}
	for _, c := range []*CharacterRecord{a, b} {
		if err := chars.Create(c); err != nil {
			t.Fatal(err)
		}
	}
	inv := NewInventoryStore(db)
	role, wrong := set.RoleFor(7), set.RoleFor(0)
	put := func(pat, qty, loc int) {
		t.Helper()
		if _, err := inv.AddCharItem(a.ServerID, pat, qty, 0, 0, loc); err != nil {
			t.Fatal(err)
		}
	}
	spend := func(reward HeroicReward, limit int, want error) HeroicRedemption {
		t.Helper()
		got, err := inv.RedeemHeroicMarks(a.ServerID, 7, limit, set.Boss, reward)
		if !errors.Is(err, want) {
			t.Fatalf("redeem %d: got %v, want %v", reward, err, want)
		}
		return got
	}
	put(wrong.MarkID, 99, 0)
	put(role.MarkID, 99, 1)
	spend(HeroicUnlock, 40, ErrHeroicShort)
	put(role.MarkID, 1, 0)
	put(role.MarkID, 2, 0)
	if got := spend(HeroicUnlock, 40, nil); len(got.Taken) != 2 {
		t.Fatalf("unlock should use two stacks: %+v", got.Taken)
	}
	spend(HeroicUnlock, 40, ErrHeroicClaimed)
	for _, c := range []*CharacterRecord{a, b} {
		flags, err := chars.HeroicMasteryUnlocks(c.ServerID)
		if err != nil || flags[set.Boss] != (c == a) {
			t.Fatalf("%s unlocks %v: %v", c.CharName, flags, err)
		}
	}
	put(role.MarkID, 7, 0)
	spend(HeroicRelic, 2, ErrHeroicPackFull)
	ring := spend(HeroicRelic, 40, nil).Item
	if ring.Pattern.PatternID != role.RelicID || ring.Pattern.Trade != 1 || ring.Pattern.Lore != 1 {
		t.Fatalf("bad relic: %+v", ring)
	}
	if err := inv.DeleteCharItem(a.ServerID, ring.ItemID); err != nil {
		t.Fatal(err)
	}
	spend(HeroicRelic, 40, ErrHeroicClaimed)
	for range 2 {
		stone := spend(HeroicTeleport, 40, nil).Item
		if stone.Charges != 50 || stone.Pattern.PatternID != set.Teleport.ID || stone.Pattern.ProcAnim != ItemTypeGem {
			t.Fatalf("bad teleport item: %+v", stone)
		}
	}
	spend(HeroicTeleport, 40, ErrHeroicShort)
	spell, err := NewSpellbookStore(db).SpellPattern(set.Teleport.Spell)
	if err != nil || spell.CastTime != 2 {
		t.Fatalf("teleport definition: %+v, %v", spell, err)
	}
}

// A start keeps a row a GM edited, with the marks on, and puts a deleted one
// back. Only a set's first install refuses: another record's ID, or no mastery
// to copy; then nothing of the catalog is in.
func TestHeroicMarksKeepEditedRows(t *testing.T) {
	set := HeroicMarksFor("mythic_nagafen")
	ring, mark, stone := set.Roles[0].RelicID, set.Roles[0].MarkID, set.Teleport
	fresh := func() *SQLiteDB {
		db, _ := newCharDB(t)
		for _, each := range heroicMarkSets {
			if _, err := db.Exec(`INSERT INTO cmcatalog (id,name,mastery,rank,cost) VALUES (?, 'Test', 'Test', 1, 75)`,
				each.Mastery.Base); err != nil {
				t.Fatal(err)
			}
		}
		return db
	}
	count := func(db *SQLiteDB, where string) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	item := func(id int, is string) string { return fmt.Sprintf(`itempattern WHERE patternid = %d AND %s`, id, is) }

	db := fresh()
	if err := db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	if count(db, item(ring, fmt.Sprintf(`itemicon = %d`, heroicRingIcon))) != 1 ||
		count(db, item(mark, fmt.Sprintf(`itemicon = %d`, heroicRingIcon))) != 0 {
		t.Error("a ring, and only a ring, is to have the ring icon")
	}
	for _, c := range []struct{ table, change, where string }{
		{"itempattern", `itemname = 'Renamed'`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `itemdesc = 'Reworded'`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `trade = 0`, fmt.Sprintf(`patternid = %d`, mark)},
		{"itempattern", `rent = 0`, fmt.Sprintf(`patternid = %d`, mark)},
		{"itempattern", `maxstack = 5`, fmt.Sprintf(`patternid = %d`, mark)},
		{"itempattern", `classuse = 32767`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `equipslot = 3`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `lore = 0`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `itemdesc = 'Reworded'`, fmt.Sprintf(`patternid = %d`, stone.ID)},
		{"spellpattern", `spellname = 'Renamed'`, fmt.Sprintf(`spellid = %d`, stone.Spell)},
		{"spelleffect", `source = 'gm'`, fmt.Sprintf(`spellid = %d`, stone.Spell)},
		{"itemeffect", `source = 'gm'`, fmt.Sprintf(`patternid = %d`, stone.ID)},
		{"itemspell", `source = 'gm'`, fmt.Sprintf(`patternid = %d`, stone.ID)},
		{"cmcatalog", `enabled = 0`, fmt.Sprintf(`id = %d`, set.Mastery.Base)},
	} {
		db := fresh()
		if err := db.InstallHeroicMarks(); err != nil {
			t.Fatal(err)
		}
		res, err := db.Exec(`UPDATE ` + c.table + ` SET ` + c.change + ` WHERE ` + c.where)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("%s, %s: changed %d rows", c.table, c.change, n)
		}
		if err := db.InstallHeroicMarks(); err != nil {
			t.Errorf("%s, %s: the next start: %v", c.table, c.change, err)
		}
		if count(db, c.table+` WHERE `+c.where+` AND `+c.change) != 1 {
			t.Errorf("%s, %s: the edit was not kept", c.table, c.change)
		}
		if count(db, fmt.Sprintf(`cmcatalog WHERE id = %d AND enabled = 1`, set.Mastery.ID)) != 1 {
			t.Errorf("%s, %s: the second rank is gone", c.table, c.change)
		}
	}
	if _, err := db.Exec(`DELETE FROM itempattern WHERE patternid = ?`, ring); err != nil {
		t.Fatal(err)
	}
	if err := db.InstallHeroicMarks(); err != nil || count(db, item(ring, `lore = 1`)) != 1 {
		t.Errorf("a deleted ring was not put back: %v", err)
	}

	taken := fresh()
	other := heroicItem(ring, "Test Sword", "", 32767)
	tx, err := taken.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := insertItemRecord(tx, ring, &other); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	noBase, _ := newCharDB(t)
	for name, db := range map[string]*SQLiteDB{"another record's ID": taken, "no mastery to copy": noBase} {
		if err := db.InstallHeroicMarks(); err == nil {
			t.Errorf("%s: installed", name)
		}
		if count(db, item(mark, `1`)) != 0 {
			t.Errorf("%s: part of the catalog is in", name)
		}
	}
}

func seedHeroicMasteries(t *testing.T, db *SQLiteDB) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO cmcatalog (id,name,mastery,rank,cost,level,spent,effects) VALUES
		(211, 'God Touched', 'God Touched', 1, 75, 50, 500, ?), (141, 'Godborn', 'Godborn', 1, 100, 50, 500, ?)`,
		godTouched, godborn); err != nil {
		t.Fatal(err)
	}
}

// heroicRows is every record the install writes, in full.
func heroicRows(t *testing.T, db *SQLiteDB, items, masteries, spells string) string {
	t.Helper()
	var out strings.Builder
	for _, q := range []string{
		"SELECT * FROM itempattern WHERE patternid IN (" + items + ") ORDER BY patternid",
		"SELECT * FROM cmcatalog WHERE id IN (" + masteries + ") ORDER BY id",
		"SELECT * FROM spellpattern WHERE spellid IN (" + spells + ") ORDER BY spellid",
		"SELECT * FROM spelleffect WHERE spellid IN (" + spells + ") ORDER BY spellid",
		"SELECT * FROM spellgates WHERE spell IN (SELECT lower(spellname) FROM spellpattern WHERE spellid IN (" + spells + ")) ORDER BY spell",
		"SELECT * FROM itemeffect WHERE patternid IN (" + items + ") ORDER BY patternid",
		"SELECT * FROM itemspell WHERE patternid IN (" + items + ") ORDER BY patternid",
	} {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			row, at := make([]any, len(cols)), make([]any, len(cols))
			for i := range row {
				at[i] = &row[i]
			}
			if err := rows.Scan(at...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&out, row...)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return out.String()
}

const (
	nagafenItems = "995301,995302,995303,995304,995305,995306,995307,995308,995309"
	twinsItems   = "995310,995311,995312,995313,995314,995315,995316,995317,995318"
	// the stones' spells, then the relics' buffs
	nagafenSpells = "789901,789903,789904,789905,789906"
	twinsSpells   = "789902,789907,789908,789909,789910"
)

// The twins' rewards are Nagafen's in lightning, under ids and names of their
// own, and every class has one role in each set.
func TestHeroicMarksCatalog(t *testing.T) {
	sets := HeroicMarkSets()
	if len(sets) != 2 || sets[0].Boss != "mythic_nagafen" || sets[1].Boss != "mythic_sky_twins" ||
		sets[0].Element != "fire" || sets[1].Element != "lightning" {
		t.Fatalf("the bosses in the catalog: %+v", sets)
	}
	if nagafen, twins := sets[0].LootLockoutHours, sets[1].LootLockoutHours; nagafen != 2 || twins != 18 {
		t.Errorf("loot lockouts in hours: Nagafen = %d, want 2, Sky Twins = %d, want 18", nagafen, twins)
	}
	ids, spells, masteries, names := map[int]bool{}, map[int]bool{}, map[int]bool{}, map[string]bool{}
	once := func(seen map[int]bool, id int, name string) {
		t.Helper()
		if id <= 0 || seen[id] || name == "" || names[name] {
			t.Errorf("%q (%d) is missing or used twice", name, id)
		}
		seen[id], names[name] = true, true
		if utf8.RuneCountInString(name) > 63 {
			t.Errorf("%q is longer than an item's or a mastery's name", name)
		}
	}
	for _, set := range sets {
		if set.DropCount <= 0 || set.LootLockoutHours <= 0 || set.Mastery.Cost <= 0 || set.Mastery.Base <= 0 {
			t.Errorf("%s: %+v", set.Name, set)
		}
		once(ids, set.Teleport.ID, set.Teleport.Name)
		once(spells, set.Teleport.Spell, set.Name)
		once(masteries, set.Mastery.ID, set.Mastery.Name)
		for _, role := range set.Roles {
			once(ids, role.MarkID, role.MarkName)
			once(ids, role.RelicID, role.RelicName)
			if role.BuffSpell <= 0 || spells[role.BuffSpell] {
				t.Errorf("%s's buff spell %d is missing or used twice", role.RelicName, role.BuffSpell)
			}
			spells[role.BuffSpell] = true
			if !strings.HasPrefix(role.RelicDescription, fmt.Sprintf("Use for %d hour: ", HeroicRelicHours)) {
				t.Errorf("%s does not say it is a Use of an hour: %q", role.RelicName, role.RelicDescription)
			}
			if n := utf8.RuneCountInString(role.RelicDescription); n == 0 || n > 255 {
				t.Errorf("%s's description has %d characters", role.RelicName, n)
			}
			if set.Boss != sets[0].Boss && !strings.HasSuffix(role.RelicDescription, "Does not stack with other raid rings.") {
				t.Errorf("%s does not say it does not stack: %q", role.RelicName, role.RelicDescription)
			}
			if damage := role.AttackDamage + role.SpellDamage; damage > 0 &&
				!strings.Contains(role.RelicDescription, fmt.Sprintf("%d %s damage", damage, set.Element)) {
				t.Errorf("%s does not say its %s damage: %q", role.RelicName, set.Element, role.RelicDescription)
			}
			for class := range role.Taunts {
				if !role.Matches(class) {
					t.Errorf("%s's taunt for class %d is another role's", role.RelicName, class)
				}
			}
		}
		for class := range 15 {
			in := 0
			for _, role := range set.Roles {
				if role.Matches(class) {
					in++
				}
			}
			if in != 1 {
				t.Errorf("%s: class %d is in %d roles", set.Name, class, in)
			}
		}
	}
	for i, role := range sets[1].Roles {
		was := sets[0].Roles[i]
		role.MarkID, role.MarkName = was.MarkID, was.MarkName
		role.RelicID, role.RelicName, role.RelicDescription, role.BuffSpell = was.RelicID, was.RelicName, was.RelicDescription, was.BuffSpell
		if !reflect.DeepEqual(role, was) {
			t.Errorf("the twins' %s role %+v is not Nagafen's %+v", role.Name, role, was)
		}
	}
	if sets[0].Mastery.Cost != 75 || sets[1].Mastery.Cost != 100 {
		t.Errorf("God Touched II costs %d and Godborn II %d, want 75 and 100", sets[0].Mastery.Cost, sets[1].Mastery.Cost)
	}
}

// A server with Nagafen's marks gains the twins' and keeps his records as
// they were. Their words are checked against the ones in use, since an item
// that differs from its record there would stop every boss's marks.
func TestHeroicMarksInstallBesideNagafens(t *testing.T) {
	db, _ := newCharDB(t)
	seedHeroicMasteries(t, db)
	all := heroicMarkSets
	defer func() { heroicMarkSets = all }()
	install := func() {
		t.Helper()
		if err := db.InstallHeroicMarks(); err != nil {
			t.Fatal(err)
		}
	}
	heroicMarkSets = all[:1]
	install()
	for id, want := range map[int][2]string{
		995301: {"Nagafen's Mark of Steel", "A tank mark from Heroic Lord Nagafen. Spend it at the Heroic Raids board."},
		995302: {"Nagafen's Mark of Brawn", "A melee mark from Heroic Lord Nagafen. Spend it at the Heroic Raids board."},
		995303: {"Nagafen's Mark of Wisdom", "A healer mark from Heroic Lord Nagafen. Spend it at the Heroic Raids board."},
		995304: {"Nagafen's Mark of Intellect", "A caster mark from Heroic Lord Nagafen. Spend it at the Heroic Raids board."},
		995305: {"Nagafen's Steelfire Ring", "Use for 1 hour: landed auto attacks have a 25% chance to add the threat of Bait."},
		995306: {"Nagafen's Emberblade Ring", "Use for 1 hour: landed auto attacks have a 25% chance to deal 25 fire damage."},
		995307: {"Nagafen's Hearthfire Ring", "Use for 1 hour: your heals gain 5% of your charisma."},
		995308: {"Nagafen's Wildfire Ring", "Use for 1 hour: damaging spells have a 50% chance to deal 75 fire damage on landing."},
		995309: {"Solusek Bridge Stone", "Use to travel to the bridge in Solusek's Eye. 50 charges. 2-second cast."},
	} {
		var got [2]string
		if err := db.QueryRow(`SELECT itemname,itemdesc FROM itempattern WHERE patternid=?`, id).Scan(&got[0], &got[1]); err != nil || got != want {
			t.Errorf("item %d is %q, want %q (%v)", id, got, want, err)
		}
	}
	nagafen := func() string { return heroicRows(t, db, nagafenItems, "211,29211", nagafenSpells) }
	before := nagafen()
	if n := strings.Count(before, "\n"); n != 9+2+5+5+1+1+5 {
		t.Fatalf("Nagafen's records: %d\n%s", n, before)
	}
	heroicMarkSets = all
	install()
	twins := heroicRows(t, db, twinsItems, "141,29141", twinsSpells)
	if n := strings.Count(twins, "\n"); n != 9+2+5+5+1+1+5 {
		t.Fatalf("the twins' records: %d\n%s", n, twins)
	}
	install()
	if got := nagafen(); got != before {
		t.Errorf("Nagafen's records changed:\n%s\nwas:\n%s", got, before)
	}
	if got := heroicRows(t, db, twinsItems, "141,29141", twinsSpells); got != twins {
		t.Errorf("a second install changed the twins' records:\n%s\nwas:\n%s", got, twins)
	}
	for _, want := range []struct {
		id, parent, cost       int
		name, mastery, effects string
	}{
		{29211, 211, 75, "God Touched II", "God Touched", godTouched},
		{29141, 141, 100, "Godborn II", "Godborn", godborn},
	} {
		got := want
		var rank, level, spent, enabled int
		if err := db.QueryRow(`SELECT id,parent,cost,name,mastery,effects,rank,level,spent,enabled FROM cmcatalog WHERE id=?`, want.id).
			Scan(&got.id, &got.parent, &got.cost, &got.name, &got.mastery, &got.effects, &rank, &level, &spent, &enabled); err != nil {
			t.Fatal(err)
		}
		if got != want || rank != 2 || level != 50 || spent != 500 || enabled != 1 {
			t.Errorf("mastery %+v rank %d level %d spent %d enabled %d, want %+v", got, rank, level, spent, enabled, want)
		}
	}
}

// A record of something else under one of the twins' ids, or no Godborn to
// follow, refuses the install and leaves the database as it was.
func TestHeroicMarksInstallRefusesAConflict(t *testing.T) {
	all := heroicMarkSets
	defer func() { heroicMarkSets = all }()
	item := func(id int) string {
		return fmt.Sprintf(`CREATE TEMP TABLE rock AS SELECT * FROM itempattern WHERE patternid=995301;
			UPDATE rock SET patternid=%d, itemname='Plain Rock';
			INSERT INTO itempattern SELECT * FROM rock`, id)
	}
	for name, clash := range map[string]string{
		"mark":        item(995310),
		"ring":        item(995317),
		"stone":       item(995318),
		"mastery":     `INSERT INTO cmcatalog (id,name,mastery) VALUES (29141,'Brawn 9','Brawn')`,
		"no Godborn":  `DELETE FROM cmcatalog WHERE id=141`,
		"Godborn off": `UPDATE cmcatalog SET enabled=0 WHERE id=141`,
		"spell": `INSERT INTO spellpattern (spellid,abilitylvl,unk2,unk3,range,casttime,power,iconColor,icon,scope,recast,eqprequire,spellname,spelldesc)
			VALUES (789902,1,0,0,0,0,0,0,0,0,0,0,'Spark','')`,
		"destination": `INSERT INTO spellgates (spell,kind,place,world,x,y,z,source) VALUES ('sky isle stone','self','Freeport',0,1,2,3,'gm')`,
		"buff": `INSERT INTO spellpattern (spellid,abilitylvl,unk2,unk3,range,casttime,power,iconColor,icon,scope,recast,eqprequire,spellname,spelldesc)
			VALUES (789910,1,0,0,0,0,0,0,0,0,0,0,'Spark','')`,
		"buff's line": `INSERT INTO spelleffect (spellid,line,fxdict,source) VALUES (789908,'Self, Increase STR by 5, 1 hour',0,'gm')`,
		"relic's Use": `INSERT INTO itemspell (patternid,spellid,source) VALUES (995316,789902,'gm')`,
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newCharDB(t)
			seedHeroicMasteries(t, db)
			heroicMarkSets = all[:1]
			if err := db.InstallHeroicMarks(); err != nil {
				t.Fatal(err)
			}
			heroicMarkSets = all
			if _, err := db.Exec(clash); err != nil {
				t.Fatal(err)
			}
			rows := func() string {
				return heroicRows(t, db, nagafenItems+","+twinsItems, "141,211,29141,29211", nagafenSpells+","+twinsSpells)
			}
			before := rows()
			if err := db.InstallHeroicMarks(); err == nil {
				t.Fatal("installed over the conflict")
			}
			if got := rows(); got != before {
				t.Errorf("a refused install left:\n%s\nwas:\n%s", got, before)
			}
		})
	}
}

// Each boss's rewards take that boss's marks alone, and a reward claimed from
// one is still there to claim from the other.
func TestHeroicMarksAreEachBossesOwn(t *testing.T) {
	db, chars := newCharDB(t)
	seedHeroicMasteries(t, db)
	if err := db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	c := &CharacterRecord{AccountID: 1, CharName: "Ember"}
	if err := chars.Create(c); err != nil {
		t.Fatal(err)
	}
	inv := NewInventoryStore(db)
	const class = 10
	marks := func(set *HeroicMarkSet) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT COALESCE(SUM(stackleft),0) FROM charinventory WHERE serverid=? AND patternid=?`,
			c.ServerID, set.RoleFor(class).MarkID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	sets := HeroicMarkSets()
	for i := range sets {
		spent, other := &sets[i], &sets[1-i]
		if _, err := inv.AddCharItem(c.ServerID, spent.RoleFor(class).MarkID, 9, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		for _, reward := range []HeroicReward{HeroicUnlock, HeroicRelic, HeroicTeleport} {
			otherHad := marks(other)
			if _, err := inv.RedeemHeroicMarks(c.ServerID, class, 40, other.Boss, reward); !errors.Is(err, ErrHeroicShort) && !errors.Is(err, ErrHeroicClaimed) {
				t.Fatalf("%s's reward %d with %s's marks: %v", other.Name, reward, spent.Name, err)
			}
			was := marks(spent)
			got, err := inv.RedeemHeroicMarks(c.ServerID, class, 40, spent.Boss, reward)
			if err != nil || marks(spent) != was-reward.MarkCost() || marks(other) != otherHad {
				t.Fatalf("%s's reward %d: %v, %d of its marks left of %d, %d of %s's of %d",
					spent.Name, reward, err, marks(spent), was, marks(other), other.Name, otherHad)
			}
			if reward == HeroicRelic && got.Item.Pattern.ItemName != spent.RoleFor(class).RelicName ||
				reward == HeroicTeleport && (got.Item.Pattern.ItemName != spent.Teleport.Name || got.Item.Charges != HeroicTeleportCharges) {
				t.Fatalf("%s's reward %d was %+v", spent.Name, reward, got.Item)
			}
		}
		unlocked, err := chars.HeroicMasteryUnlocks(c.ServerID)
		if err != nil || !unlocked[spent.Boss] || unlocked[other.Boss] != (i == 1) {
			t.Fatalf("unlocked after %s: %v (%v)", spent.Name, unlocked, err)
		}
	}
	for i := range sets {
		if _, err := inv.AddCharItem(c.ServerID, sets[i].RoleFor(class).MarkID, 9, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		for _, reward := range []HeroicReward{HeroicUnlock, HeroicRelic} {
			if _, err := inv.RedeemHeroicMarks(c.ServerID, class, 40, sets[i].Boss, reward); !errors.Is(err, ErrHeroicClaimed) {
				t.Fatalf("%s's reward %d a second time: %v", sets[i].Name, reward, err)
			}
		}
		if n := marks(&sets[i]); n != 9 {
			t.Fatalf("a refused claim took %s's marks: %d left of 9", sets[i].Name, n)
		}
	}
}

// A server whose relics were rings (before 2026-12-05) has them made Uses at
// its next start: the record worn nowhere and usable, a copy on a finger back
// in its pack, and each relic's buff and Use put in.
func TestHeroicRingsBecomeUses(t *testing.T) {
	db, chars := newCharDB(t)
	seedHeroicMasteries(t, db)
	if err := db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	c := &CharacterRecord{AccountID: 1, CharName: "Ember"}
	if err := chars.Create(c); err != nil {
		t.Fatal(err)
	}
	inv := NewInventoryStore(db)
	var worn []int
	for _, set := range HeroicMarkSets() {
		for _, role := range set.Roles {
			old := strings.ToUpper(role.RelicDescription[len("Use for 1 hour: "):][:1]) + role.RelicDescription[len("Use for 1 hour: ")+1:]
			for _, q := range []struct {
				sql  string
				args []any
			}{
				{`UPDATE itempattern SET equipslot=8, procanim=0, itemdesc=? WHERE patternid=?`, []any{old, role.RelicID}},
				{`DELETE FROM itemspell WHERE patternid=?`, []any{role.RelicID}},
				{`DELETE FROM spelleffect WHERE spellid=?`, []any{role.BuffSpell}},
				{`DELETE FROM spellpattern WHERE spellid=?`, []any{role.BuffSpell}},
			} {
				if _, err := db.Exec(q.sql, q.args...); err != nil {
					t.Fatal(err)
				}
			}
			id, err := inv.AddCharItem(c.ServerID, role.RelicID, 1, 0, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := inv.SetEquipLoc(c.ServerID, id, 9); err != nil {
				t.Fatal(err)
			}
			worn = append(worn, id)
		}
	}
	if err := db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	for _, set := range HeroicMarkSets() {
		for _, role := range set.Roles {
			var slot, typ, lore, icon int
			var desc string
			if err := db.QueryRow(`SELECT equipslot, procanim, lore, itemicon, itemdesc FROM itempattern WHERE patternid=?`, role.RelicID).
				Scan(&slot, &typ, &lore, &icon, &desc); err != nil {
				t.Fatal(err)
			}
			if slot != -1 || typ != ItemTypeGem || lore != 1 || icon != heroicRingIcon || desc != role.RelicDescription {
				t.Errorf("%s: worn %d, type %d, lore %d, icon %d, %q", role.RelicName, slot, typ, lore, icon, desc)
			}
			is, ok, err := inv.ItemSpell(role.RelicID)
			if err != nil || !ok || is.SpellID != role.BuffSpell || is.Rest != 0 || inv.ItemCharges(role.RelicID) > 0 {
				t.Errorf("%s's Use: %+v %v %v, %d charges", role.RelicName, is, ok, err, inv.ItemCharges(role.RelicID))
			}
			var name, line string
			var scope, cast, recast, icon2, colour int
			if err := db.QueryRow(`SELECT p.spellname, p.scope, p.casttime, p.recast, p.icon, p.iconColor, e.line
				FROM spellpattern p JOIN spelleffect e ON e.spellid = p.spellid WHERE p.spellid=?`, role.BuffSpell).
				Scan(&name, &scope, &cast, &recast, &icon2, &colour, &line); err != nil {
				t.Fatal(err)
			}
			if name != role.RelicName || scope != 0 || cast != 0 || recast != 0 || icon2 != set.BuffIcon || colour != heroicBuffIconColor || line != "Self, 1 hour" {
				t.Errorf("%s's buff: %q scope %d cast %d recast %d icon %d/%d %q", role.RelicName, name, scope, cast, recast, icon2, colour, line)
			}
		}
	}
	for _, id := range worn {
		var loc int
		if err := db.QueryRow(`SELECT equiploc FROM charinventory WHERE itemid=?`, id).Scan(&loc); err != nil || loc != -1 {
			t.Errorf("copy %d is worn in %d (%v), want in the pack", id, loc, err)
		}
	}
}
