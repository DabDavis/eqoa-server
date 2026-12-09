package handlers

import (
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
)

// heirloomrank.go — the Heirloom Rank (work board 1927 section 8b, a GM's spec; bought at an
// Heirloom Keeper with Heirloom Marks, marks.go; an account's since Heirloom petition 3415, the
// owner 2026-11-28: every character of the account has the highest rank any of them bought,
// database.accountheirloom): each rank raises the character's heirloom cap
// one level past heirloomTopLevel (49), to 55 at rank 6, and adds the AC of table heirloomrankac
// (class, rank) to each heirloom armour piece of role head, hands, chest, robe, bracers, waist,
// legs, feet or shield; never an earring, a necklace, a ring, a bracelet or a weapon. The AC goes on
// the record's view with the rest of its figures, so the tooltip shows it.
//
// Past 49 an heirloom's best of its role never takes a raid's record: an Ascended one
// (itemascended), one on a loot table whose name starts with "boss ", "raid", "dungeon ",
// "heroic" or "epic ", or holds "ascended", nor any of patternids 965000-999999. An epic heirloom
// keeps the 49 path epic's figures (heirloom.go). The stats' share still tops out at 49: 40 HP,
// 40 power and, by the rank, 10 to 16 of each stat (heirloomStatRanks). Past 49 an armour or jewellery piece keeps its AC of 49 (the rank's AC is all
// that raises it), its PoT and HoT never fall, a one-hander keeps its figures of 49, and table
// heirloomweapon sets a weapon's damage and HoT by its figures' level (bestAt).
// A merc's heirlooms take its owner's rank (ViewForOwner).
//
// All of it only with world.heirloom_marks (SetHeirloomMarks): off, every rank reads 0.

// heirloomMarksOn is world.heirloom_marks.
var heirloomMarksOn atomic.Bool

// SetHeirloomMarks turns Heirloom Marks, their Keeper, the Hot zones, the Heirloom Rank and
// Relive on or off (world.heirloom_marks; off unless set).
func SetHeirloomMarks(on bool) { heirloomMarksOn.Store(on) }

// HeirloomMarksOn is world.heirloom_marks.
func HeirloomMarksOn() bool { return heirloomMarksOn.Load() }

// HeirloomRankMost is the highest rank.
const HeirloomRankMost = 6

// heirloomRankTTL is how old a character's rank and the AC table may be (the spec: "read at each
// award or at most 30 s old"); a rank bought is set at once (SetRank).
const heirloomRankTTL = 30 * time.Second

type heirloomRankOf struct {
	rank int
	at   time.Time
}

// heirloomRankArmour are the roles a rank's AC goes on.
var heirloomRankArmour = map[string]bool{
	"head": true, "hands": true, "chest": true, "robe": true, "bracers": true, "waist": true, "legs": true, "feet": true, "shield": true,
}

// heirloomRaidFirst and heirloomRaidLast are the patternids no heirloom takes past 49.
const (
	heirloomRaidFirst = 965000
	heirloomRaidLast  = 999999
)

func heirloomRaidID(id int) bool { return id >= heirloomRaidFirst && id <= heirloomRaidLast }

// heirloomRaidTable is whether a loot table's records are a raid's.
func heirloomRaidTable(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, pre := range []string{"boss ", "raid", "dungeon ", "heroic", "epic "} {
		if strings.HasPrefix(n, pre) {
			return true
		}
	}
	return strings.Contains(n, "ascended")
}

// rankOf is a character's Heirloom Rank: 0 with the marks off, else its charmarks row's, at most
// heirloomRankTTL old.
func (h *Heirlooms) rankOf(serverID uint32) int {
	if h == nil || serverID == 0 || !HeirloomMarksOn() {
		return 0
	}
	h.mu.Lock()
	r, ok := h.ranks[serverID]
	h.mu.Unlock()
	if ok && h.now().Sub(r.at) <= heirloomRankTTL {
		return r.rank
	}
	m, err := h.db.CharMarksOf(serverID)
	if err != nil {
		log.Printf("Heirlooms: character %d's rank: %v", serverID, err)
	}
	r = heirloomRankOf{rank: min(max(m.HeirloomRank, 0), HeirloomRankMost), at: h.now()}
	h.mu.Lock()
	if h.ranks == nil {
		h.ranks = map[uint32]heirloomRankOf{}
	}
	h.ranks[serverID] = r
	h.mu.Unlock()
	return r.rank
}

// ForgetRanks drops every character's cached rank: a rank bought is its whole account's
// (database.accountheirloom), so the account's other characters read it afresh.
func (h *Heirlooms) ForgetRanks() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.ranks = nil
	h.mu.Unlock()
}

// SetRank is a rank just bought: the view takes it at once.
func (h *Heirlooms) SetRank(serverID uint32, rank int) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.ranks == nil {
		h.ranks = map[uint32]heirloomRankOf{}
	}
	h.ranks[serverID] = heirloomRankOf{rank: rank, at: h.now()}
	h.mu.Unlock()
}

// rankArmour adds the rank's AC to an armour piece's view, and is the AC it added.
func (h *Heirlooms) rankArmour(def database.HeirloomDef, rank int, p *database.ItemPatternRecord) int {
	if rank <= 0 || !heirloomRankArmour[def.Role] {
		return 0
	}
	ac := h.rankACFor(def.Class, rank)
	if ac == 0 {
		return 0
	}
	cur := 0
	if p.AC != nil {
		cur = *p.AC
	}
	v := cur + ac
	p.AC = &v
	return ac
}

// heirloomDesc is an heirloom's description with the level its figures are of and its wearer's Heirloom
// Rank after it (Heirloom petitions 2910/2911, 2026-11-24: two players bought rank 1 and read the
// record's "Level 1", its level to wear it, which stays 1, as the rank not taken; the item window says
// nothing else of an heirloom's level). level is the figures' (min of the wearer's and 49 + the rank),
// ac what the rank added (0 on a piece it adds none to). Its words carry no figure a weapon's proc is
// read from (entity.WeaponProcFromText), held by a test.
func heirloomDesc(desc string, level, rank, ac int) string {
	add := fmt.Sprintf("Now of level %d.", max(level, 1))
	switch {
	case rank > 0 && ac > 0:
		add += fmt.Sprintf(" Heirloom Rank %d: up to level %d, AC +%d.", rank, heirloomTopLevel+rank, ac)
	case rank > 0:
		add += fmt.Sprintf(" Heirloom Rank %d: up to level %d.", rank, heirloomTopLevel+rank)
	}
	if strings.TrimSpace(desc) == "" {
		return cutRunes(add, itemDescMax)
	}
	return cutRunes(strings.TrimRight(desc, " ")+" "+add, itemDescMax)
}

// rankACFor is the table's AC for class at rank, the table read again once heirloomRankTTL old.
func (h *Heirlooms) rankACFor(class, rank int) int {
	h.mu.Lock()
	stale := h.rankAC == nil || h.now().Sub(h.rankACAt) > heirloomRankTTL
	h.mu.Unlock()
	if stale {
		t, err := h.db.HeirloomRankAC()
		if err != nil {
			log.Printf("Heirlooms: table heirloomrankac: %v", err)
			t = map[[2]int]int{}
		}
		h.mu.Lock()
		h.rankAC, h.rankACAt = t, h.now()
		h.mu.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.rankAC[[2]int{class, rank}]
}

// heirloomRingPoT is the most PoT a heirloom ring gives (jibrish, 2026-11-29: the Ring of Ancestors'
// 63 was "way too high").
const heirloomRingPoT = 15

// bestAt is bestOf with what a rank may not do to it (jibrish, 2026-11-29). The level's best is chosen
// by its whole score, or a weapon's damage alone, so a level past 49 could take AC off a piece or put a
// record's stray AC, PoT and HoT on a weapon:
//   - past 49 an armour or jewellery piece has the AC of 49's, so each rank's AC (heirloomrankac) raises
//     it, and its PoT and HoT are the most of any level from 49 on; a ring's PoT is at most
//     heirloomRingPoT;
//   - past 49 a one-hander (main) is 49's;
//   - a row of table heirloomweapon for its class, role and level is a weapon's damage and HoT, with no
//     AC, PoT or resists. An epic keeps its own of those and takes the damage, if more than its own.
//
// Up to 49, without a row, only a ring's PoT changes.
func (h *Heirlooms) bestAt(def database.HeirloomDef, race, level int) (database.ItemPatternRecord, bool) {
	at := level
	if def.Role == "main" {
		at = min(level, heirloomTopLevel)
	}
	best, ok := h.bestOf(def.Class, race, at, def.Role)
	if !ok {
		return best, false
	}
	if !heirloomRoles[def.Role].weapon {
		if level > heirloomTopLevel {
			if base, ok := h.bestOf(def.Class, race, heirloomTopLevel, def.Role); ok {
				best.AC = base.AC
			}
			for lv := heirloomTopLevel; lv < level; lv++ {
				if b, ok := h.bestOf(def.Class, race, lv, def.Role); ok {
					best.PoT, best.HoT = heirloomMore(best.PoT, b.PoT), heirloomMore(best.HoT, b.HoT)
				}
			}
		}
		if def.Role == "ring" && best.PoT != nil && *best.PoT > heirloomRingPoT {
			v := heirloomRingPoT
			best.PoT = &v
		}
		return best, true
	}
	if w, ok := h.weaponFor(def.Class, def.Role, level); ok {
		best.WeaponDamage = w.Damage
		best.AC, best.PoT, best.HoT = nil, nil, nil
		if w.HoT != 0 {
			best.HoT = &w.HoT
		}
		best.PR, best.DR, best.FR, best.CR, best.LR, best.AR = nil, nil, nil, nil, nil, nil
	}
	return best, true
}

// heirloomMore is the greater figure, nil counted as none.
func heirloomMore(a, b *int) *int {
	if b != nil && (a == nil || *b > *a) {
		return b
	}
	return a
}

// weaponFor is table heirloomweapon's row for a weapon of class and role whose figures are level's, the
// table read again once heirloomRankTTL old.
func (h *Heirlooms) weaponFor(class int, role string, level int) (database.HeirloomWeapon, bool) {
	h.mu.Lock()
	stale := h.weapons == nil || h.now().Sub(h.weapAt) > heirloomRankTTL
	h.mu.Unlock()
	if stale {
		t, err := h.db.HeirloomWeapons()
		if err != nil {
			log.Printf("Heirlooms: table heirloomweapon: %v", err)
			t = map[database.HeirloomWeaponKey]database.HeirloomWeapon{}
		}
		h.mu.Lock()
		h.weapons, h.weapAt = t, h.now()
		h.mu.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	w, ok := h.weapons[database.HeirloomWeaponKey{Class: class, Role: role, Level: level}]
	return w, ok
}

// raidRecords is every record no heirloom takes past 49 (but the id range, heirloomRaidID), read
// again past heirloomTTL.
func (h *Heirlooms) raidRecords() map[int]bool {
	h.mu.Lock()
	set, at := h.raidRecs, h.raidAt
	h.mu.Unlock()
	if set != nil && h.now().Sub(at) <= heirloomTTL {
		return set
	}
	set = map[int]bool{}
	if rs, err := h.db.Query(`SELECT patternid FROM itemascended`); err == nil {
		for rs.Next() {
			var id int
			if rs.Scan(&id) == nil {
				set[id] = true
			}
		}
		rs.Close()
	}
	if rs, err := h.db.Query(`SELECT tablename, patternid FROM loottables`); err == nil {
		for rs.Next() {
			var name string
			var id int
			if rs.Scan(&name, &id) == nil && heirloomRaidTable(name) {
				set[id] = true
			}
		}
		rs.Close()
	}
	h.mu.Lock()
	h.raidRecs, h.raidAt = set, h.now()
	h.mu.Unlock()
	return set
}
