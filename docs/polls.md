# Account polls

Each account gets one ballot per poll. The server uses the existing
in-game question box. No client update is required. With `world.poll_db`
unset or no poll open, players see nothing.

## Player experience

The invitation shows the title and progress, says that staff alone see results,
and mentions ticket weighting. It usually appears five seconds after entering
the world. When character setup or the welcome guide is due, it waits 40
seconds. While loading, dead, respawning or in combat, it retries for up to
three minutes. An unanswered poll can return on a future login.

- **Do it now** starts at the first unanswered question. Each choice saves
  immediately. The last choice submits the ballot and displays a thank-you.
- **Later (next login)** and **Finish later** preserve progress across characters
  and server restarts. Six-choice questions use the client's **Close** to pause.
  The next login offers the same unanswered question.
- **Never show this poll again** discards any partial answers and skips this
  poll across the account, including its linked follow-up. Independent
  polls are still eligible.

The game sends no totals, rankings, individual weights or report link. One
account can contribute at most once. A stale dialog cannot overwrite another
session's newer progress, a skip, a completed ballot or a closed poll.

## Questions

Keep actual poll definitions outside the repository. A definition is a UTF-8
JSON file with one object. This example illustrates the format only.

```json
{
  "id": "example-01",
  "title": "Example only",
  "questions": [
    {"text": "Sample question 1", "choices": ["Choice A", "Choice B"]},
    {"text": "Sample question 2", "choices": ["Choice C", "Choice D", "Choice E"]}
  ]
}
```

Use a fresh ID of 1–64 letters, digits, underscores or hyphens, starting
with a letter or digit. Supply 1–99 single-choice questions, each with 2–6
distinct choices. The title, question and choices allow 45, 118 and 63
UTF-16 units respectively. With six choices, the prompt allows 102 units
so the game can add a short hint about closing the box to pause.
Avoid leading or trailing spaces, control characters, `|` and `%`, which the
client may interpret. Spell out “percent” where needed.

## Staff controls

Build with `go build ./cmd/pollctl`. The tool uses local file permissions.
Use a private directory outside web, patch and game data directories. Protect
the database, its SQLite side files, backups, definitions and any saved reports.
The database associates answers and ticket counts with numeric account IDs.
Reports contain aggregate figures only.

1. Run `pollctl init polls.db` once. This creates a new, separate SQLite
   file and refuses to overwrite any file.
2. Set `world.poll_db` to the same absolute file path on each participating
   shard that shares account IDs. Use one physical file on local disk on the
   same host. Each game service needs read and write access. Start the updated
   servers with that setting. A missing or invalid file disables polling and
   logs a warning.
3. Validate the questions with `pollctl check questions.json`. This command
   works without a server or database.
4. Open the poll with `pollctl open polls.db questions.json world-a.db world-b.db`.
   Supply each participating world's database exactly once, with no mirrors
   or backups of the same world. The tool reads the sources in read-only mode.
   A missing source aborts the operation. The poll and ticket counts become
   available together. Further edits to the JSON file have no effect.
5. Run `pollctl report polls.db example-01` for the current private report.
   Replace the example ID with the poll's ID. The report works during and
   after a poll.
6. Run `pollctl close polls.db example-01` to stop offering the poll and reject
   any answers still in flight. Closing preserves reports. Only one original
   poll can be open at once. Use a fresh ID for the next one. Opening and
   closing polls require no server restart.

To disable the feature entirely, close the active poll, remove `world.poll_db`
and restart the participating services. Preserve the file for past reports.

## Adding questions to an open poll

Use a separate definition containing just the new questions, with a fresh
ID and a title that players will recognize as a follow-up. Leave the original
open. Upgrade **all** servers sharing the file and the staff tool first.
The first successful follow-up changes the private database to schema 2
in the activation transaction. Old binaries cannot open schema 2. Keep
a consistent private backup before activation.

```
pollctl check more.json
pollctl followup polls.db example-01 more.json
pollctl report polls.db example-01
pollctl report polls.db example-02
```

Here `more.json` has ID `example-02`. Accounts that submitted the original
get the new invitation on their next login. Others finish their original
ballot first and get the follow-up on a subsequent login. Skipping either
ballot suppresses further invitations for it. The original answers, progress,
and totals stay intact even if someone declines the follow-up. Each report
counts its own completed ballots using the original ticket snapshot.

Only one follow-up can be open at a time. To withdraw just the extra
questions, run `pollctl close polls.db example-02`. Closing the original
closes both. Retain the upgraded tool and services to keep polling enabled
and preserve access to both reports.

## Reading a report

**Offered** counts distinct accounts for which the server prepared an
invitation. It does not confirm that a player read it. **Unanswered**,
**Later**, **Partial**, **Skipped** and **Completed** show each account's
latest state. Partial includes accounts that started without finishing.
Only completed ballots contribute to answers.

At opening, the tool sums submitted petitions by positive account ID across
the selected worlds, including open, closed and player-deleted tickets still
on file. Replies do not add tickets. The queries read no names, categories or
ticket text. Later submissions cannot increase a vote's weight in that poll.

By default, each account contributes 1 vote plus 0.1 per ticket, up to 2 votes.
Five tickets give 1.5 votes. The cap applies to each account separately.
Each choice shows the number of accounts, their total tickets, their raw share,
weighted votes and weighted share for that question. Empty shares appear as a dash.

Staff can recalculate with `pollctl report -per-ticket 5 -cap 50 polls.db example-01`
for an extra 5% per ticket, capped at 50% extra. Use `-per-ticket 0` for
equal weights. Both flags use integer percentage points. Reports always include
the settings used. Recalculating never changes the stored ballots.
