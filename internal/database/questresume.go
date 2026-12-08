package database

// questresume.go — where a character gave up a quest whose creature a quest
// spawn had already raised for it and it killed (handlers/questresume.go): taken
// again, the quest goes on from that step, not its first, so giving it up does
// not raise the creature again (board 3039: the Greyvax vampires). A row a
// character and quest (table charquestresume); taking the quest again, or a
// GM's reset, takes the row away.

import "time"

// QuestResume is the step a given-up quest goes on from when taken again, and
// the options picked at its choices before it was given up (CharQuest.Picks).
type QuestResume struct {
	Step  int
	Picks string
}

// QuestResumes is the character's given-up quests that go on from a step, by quest.
func (s *QuestStore) QuestResumes(serverID uint32) (map[int]QuestResume, error) {
	rs, err := s.db.Query(`SELECT questid, step, picks FROM charquestresume WHERE serverid = ?`, serverID)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[int]QuestResume{}
	for rs.Next() {
		var id int
		var r QuestResume
		if err := rs.Scan(&id, &r.Step, &r.Picks); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rs.Err()
}

// KeepQuestResume keeps the step a given-up quest goes on from.
func (s *QuestStore) KeepQuestResume(serverID uint32, quest int, r QuestResume, now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO charquestresume (serverid, questid, step, picks, at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(serverid, questid) DO UPDATE SET step = excluded.step, picks = excluded.picks, at = excluded.at`,
		serverID, quest, r.Step, r.Picks, now.UTC().Format("2006-01-02T15:04:05Z"))
	return err
}

// ForgetQuestResume takes away the step a given-up quest would go on from.
func (s *QuestStore) ForgetQuestResume(serverID uint32, quest int) error {
	_, err := s.db.Exec(`DELETE FROM charquestresume WHERE serverid = ? AND questid = ?`, serverID, quest)
	return err
}
