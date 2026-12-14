// Command pollctl administers polls with local database access only.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/eqoa/server/internal/polls"
)

const usage = `usage:
  pollctl init POLLS
  pollctl check QUESTIONS.json
  pollctl open POLLS QUESTIONS.json WORLD_DB [OTHER_WORLD_DB ...]
  pollctl followup POLLS PREVIOUS_ID QUESTIONS.json
  pollctl close POLLS POLL_ID
  pollctl report [-per-ticket 10] [-cap 100] POLLS POLL_ID`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func readDefinition(path string) (polls.Definition, error) {
	var d polls.Definition
	f, err := os.Open(path)
	if err != nil {
		return d, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return d, errors.New("expected one poll per JSON file")
	}
	return d, d.Validate()
}

func run(args []string, out io.Writer) error {
	if len(args) < 2 {
		return errors.New(usage)
	}
	switch args[0] {
	case "init":
		if len(args) != 2 {
			return errors.New(usage)
		}
		return polls.Init(args[1])
	case "check":
		if len(args) != 2 {
			return errors.New(usage)
		}
		d, err := readDefinition(args[1])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s is valid (%d questions)\n", d.ID, len(d.Questions))
		return err
	case "open":
		if len(args) < 4 {
			return errors.New(usage)
		}
		d, err := readDefinition(args[2])
		if err != nil {
			return err
		}
		s, err := polls.Open(args[1], false)
		if err != nil {
			return err
		}
		defer s.Close()
		return s.Publish(d, args[3:])
	case "followup":
		if len(args) != 4 {
			return errors.New(usage)
		}
		d, err := readDefinition(args[3])
		if err != nil {
			return err
		}
		s, err := polls.Open(args[1], false)
		if err != nil {
			return err
		}
		defer s.Close()
		return s.FollowUp(args[2], d)
	case "close":
		if len(args) != 3 {
			return errors.New(usage)
		}
		s, err := polls.Open(args[1], false)
		if err != nil {
			return err
		}
		defer s.Close()
		return s.End(args[2])
	case "report":
		flags := flag.NewFlagSet("report", flag.ContinueOnError)
		bonus := flags.Int("per-ticket", 10, "extra percentage points per ticket")
		capBonus := flags.Int("cap", 100, "maximum extra percentage points")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 2 {
			return errors.New(usage)
		}
		s, err := polls.Open(flags.Arg(0), true)
		if err != nil {
			return err
		}
		defer s.Close()
		r, err := s.Report(flags.Arg(1), *bonus, *capBonus)
		if err != nil {
			return err
		}
		return printReport(out, r)
	default:
		return errors.New(usage)
	}
}

func share(n, total int) string {
	if total == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(total))
}

func printReport(out io.Writer, r *polls.Report) error {
	w := tabwriter.NewWriter(out, 0, 4, 3, ' ', 0)
	status := "Active"
	if r.Closed != "" {
		status = "Closed " + r.Closed + " UTC"
	}
	fmt.Fprintf(w, "INTERNAL   %s (%s)\nOpened %s UTC   %s\n", r.Title, r.ID, r.Opened, status)
	fmt.Fprintf(w, "Offered %d   Completed %d (%s)   Later %d   Partial %d   Skipped %d   Unanswered %d\n",
		r.Offered, r.Completed, share(r.Completed, r.Offered), r.Later, r.Partial, r.Skipped, r.Unanswered)
	fmt.Fprintf(w, "Voters submitted %d tickets before opening. Each gets 1 vote plus %d%% per ticket, capped at +%d%%.\n",
		r.Tickets, r.PerTicket, r.BonusCap)
	fmt.Fprintf(w, "Total weight %.2f votes\n", float64(r.Score)/100)
	for i, q := range r.Questions {
		fmt.Fprintf(w, "\n%d. %s\nChoice\tAccounts\tTickets\tRaw share\tWeighted votes\tWeighted share\n", i+1, q.Text)
		for _, c := range q.Choices {
			fmt.Fprintf(w, "%s\t%d\t%d\t%s\t%.2f\t%s\n", c.Choice, c.Votes, c.Tickets, share(c.Votes, r.Completed),
				float64(c.Score)/100, share(c.Score, r.Score))
		}
	}
	return w.Flush()
}
