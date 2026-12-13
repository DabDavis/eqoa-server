package polls

import (
	"encoding/json"
	"errors"
	"fmt"
)

// A report contains aggregates only. Scores use hundredths of a vote
// and are calculated on demand, never written back to a ballot.
type Report struct {
	ID, Title, Opened, Closed                               string
	PerTicket, BonusCap                                     int
	Offered, Unanswered, Later, Partial, Skipped, Completed int
	Tickets, Score                                          int
	Questions                                               []Result
}

type Result struct {
	Text    string
	Choices []Tally
}

type Tally struct {
	Choice                string
	Votes, Tickets, Score int
}

func (s *Store) Report(id string, perTicket, bonusCap int) (*Report, error) {
	if perTicket < 0 || perTicket > 100 || bonusCap < 0 || bonusCap > 10000 {
		return nil, errors.New("per-ticket must be 0-100 and cap 0-10000 (percentage points)")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	r := &Report{ID: id, PerTicket: perTicket, BonusCap: bonusCap}
	var def string
	if err := tx.QueryRow("SELECT definition,opened,coalesce(closed,'') FROM polls WHERE id=?", id).
		Scan(&def, &r.Opened, &r.Closed); err != nil {
		return nil, err
	}
	var d Definition
	if err := json.Unmarshal([]byte(def), &d); err != nil {
		return nil, err
	}
	r.Title = d.Title
	for _, q := range d.Questions {
		result := Result{Text: q.Text}
		for _, c := range q.Choices {
			result.Choices = append(result.Choices, Tally{Choice: c})
		}
		r.Questions = append(r.Questions, result)
	}
	rows, err := tx.Query(`SELECT b.state,b.answers,coalesce(t.submitted,0)
        FROM ballots b LEFT JOIN tickets t ON b.poll=t.poll AND b.account=t.account
        WHERE b.poll=?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status, data string
		var n int
		if err := rows.Scan(&status, &data, &n); err != nil {
			return nil, err
		}
		r.Offered++
		switch status {
		case "offered":
			r.Unanswered++
		case "later":
			r.Later++
		case "partial":
			r.Partial++
		case "skipped":
			r.Skipped++
		case "complete":
			var picks []int
			if err := json.Unmarshal([]byte(data), &picks); err != nil || len(picks) != len(r.Questions) {
				return nil, errors.New("invalid completed ballot")
			}
			score := 100 + min(n*perTicket, bonusCap)
			r.Completed++
			r.Tickets += n
			r.Score += score
			for i, pick := range picks {
				if pick < 0 || pick >= len(r.Questions[i].Choices) {
					return nil, fmt.Errorf("invalid pick on question %d", i+1)
				}
				c := &r.Questions[i].Choices[pick]
				c.Votes++
				c.Tickets += n
				c.Score += score
			}
		default:
			return nil, errors.New("unknown ballot status")
		}
	}
	return r, rows.Err()
}
