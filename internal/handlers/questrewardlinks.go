package handlers

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// questrewardlinks.go: a quest step that asks the player to pick a reward names each option's items in chat before
// its box opens (the user, 2026-12-25: "for quest reward items link them in chat for players so they know which to
// choose for them"). A line an option, numbered in the box's order. A client that takes links is sent the names as
// links (lootlinks.go), which open the item to be read; one that does not (a PS2) cannot, so it is sent a line an
// item with the item's figures after its name.

// rewardRGB is the colour of those lines.
var rewardRGB = [3]uint8{255, 200, 64}

// tellRewardsLocked says the items of each option shown (shown nil: every one) that gives any, as p would be given
// them. It says nothing for a pick between spells or words.
func (q *QuestEngine) tellRewardsLocked(sess *session.Session, p *entity.Player, opts []database.StepOption, shown []bool) {
	if sess == nil || p == nil || q.inv == nil {
		return
	}
	choice := 0
	for i := range opts {
		if shown != nil && !shown[i] {
			continue
		}
		choice++
		var items []linkedItem
		var counts []int
		for _, it := range opts[i].Reward.Items {
			rec, ok, err := q.inv.PreviewItem(p.CharServerID, it.PatternID, it.Count)
			if err != nil || !ok {
				log.Printf("Quests: reward item %d, shown to %s: found %v, %v", it.PatternID, p.Name, ok, err)
				continue
			}
			items = append(items, lootItem(rec, max(it.Count, 1)))
			counts = append(counts, it.Count)
		}
		if len(items) == 0 {
			continue
		}
		if !sess.ItemLinks() {
			for k := range items {
				name := items[k].rec.Pattern.ItemName
				if counts[k] > 1 {
					name = fmt.Sprintf("%d %s", counts[k], name)
				}
				if f := itemFigures(&items[k].rec.Pattern); f != "" {
					name += " (" + f + ")"
				}
				plainLine(fmt.Sprintf("Choice %d: %s", choice, name)).colored(sess, rewardRGB[0], rewardRGB[1], rewardRGB[2])
			}
			continue
		}
		n := 0
		for chunk := range slices.Chunk(items, itemLinksPerLine) {
			args := []any{choice}
			marks := make([]string, len(chunk))
			for k, it := range chunk {
				marks[k] = "%s"
				if c := counts[n+k]; c > 1 {
					args = append(args, linkedCount{c, it})
				} else {
					args = append(args, it)
				}
			}
			n += len(chunk)
			linkedLine(q.links, p.Name, "Choice %d: "+strings.Join(marks, ", "), args...).colored(sess, rewardRGB[0], rewardRGB[1], rewardRGB[2])
		}
	}
}

// itemFigures is what an item gives, in a line: its level, damage and figures, "" for none.
func itemFigures(p *database.ItemPatternRecord) string {
	var parts []string
	if p.LevelReq > 1 {
		parts = append(parts, fmt.Sprintf("level %d", p.LevelReq))
	}
	if p.WeaponDamage > 0 {
		parts = append(parts, fmt.Sprintf("DMG %d", p.WeaponDamage))
	}
	for _, f := range []struct {
		name string
		v    *int
	}{
		{"AC", p.AC}, {"STR", p.Str}, {"STA", p.Sta}, {"AGI", p.Agi}, {"DEX", p.Dex}, {"WIS", p.Wis}, {"INT", p.Intelligence},
		{"CHA", p.Cha}, {"HP", p.HPMAX}, {"Power", p.POWMAX}, {"HoT", p.HoT}, {"PoT", p.PoT}, {"PR", p.PR}, {"DR", p.DR},
		{"FR", p.FR}, {"CR", p.CR}, {"LR", p.LR}, {"AR", p.AR},
	} {
		if f.v != nil && *f.v != 0 {
			parts = append(parts, fmt.Sprintf("%s %+d", f.name, *f.v))
		}
	}
	return strings.Join(parts, ", ")
}
