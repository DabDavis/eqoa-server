package database

import "strings"

// SellerSources is, for each item (patternid) asked, the names of the merchants that sell it: npcitem's rows of an
// NPC with the merchant flag (npc_type bit 1), as a merchant's list is read (npcs.npc_id = npcitem.npcid). Read for
// the quest marks: a give or show step's item the player has to buy (Heirloom petitions 3825 and 3827, "the
// marker sends you to Dilina instead of Marr's Fist to buy the oil"). A database lacking a table gives nothing.
func (s *QuestStore) SellerSources(items map[int]bool) (map[int][]string, error) {
	out := map[int][]string{}
	if len(items) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`SELECT DISTINCT n.patternid, m.npc_name FROM npcitem n
		JOIN npcs m ON m.npc_id = n.npcid AND m.npc_id != 0 AND (m.npc_type & 1) = 1
		ORDER BY m.npc_name`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return out, nil
		}
		return nil, err
	}
	defer rows.Close()
	seen := map[int]map[string]bool{}
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		name = strings.TrimSpace(name)
		k := strings.ToLower(name)
		if !items[id] || k == "" {
			continue
		}
		if seen[id] == nil {
			seen[id] = map[string]bool{}
		}
		if !seen[id][k] {
			seen[id][k] = true
			out[id] = append(out[id], name)
		}
	}
	return out, rows.Err()
}
