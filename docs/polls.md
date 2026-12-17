# Account polls

Each account gets one ballot per poll. The server uses the existing
in-game question box. No client update is required. With `world.poll_db`
unset or no poll open, players see nothing.

## Player experience

Each login offers every open ballot the account has yet to submit, including
ballots skipped under the old rules. A player can choose any of them. When
all open ballots are complete, the invitation stops across all characters
and participating shards.

The invitation usually appears five seconds after entering the world, or
after 40 seconds when character setup or the welcome guide is due. It waits
through loading, death, respawn and combat. After three minutes it checks
every 15 seconds until the player is free or leaves.

- Choose a title or **Do it now** to start at the first unanswered question.
  The numbers show that question and the total. **More polls** cycles
  through long lists on clients with six buttons.
- Each choice saves immediately. Submitting the last answer ends this
  login's poll session. The next login offers any remaining ballots.
- **Later (next login)** and **Finish later** keep progress across characters,
  shards and restarts. Six-choice questions use **Close** to pause.

The game sends no totals, rankings, individual weights or report link. One
account can contribute at most once per ballot. A stale dialog cannot
overwrite newer progress or change a completed or closed ballot.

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
   poll can be open at once. Closing a ballot also closes all its follow-ups.
   Use a fresh ID for the next poll. Opening and closing polls require no
   server restart.

To disable the feature entirely, close the active poll, remove `world.poll_db`
and restart the participating services. Preserve the file for past reports.

## Adding questions to an open poll

Use a separate definition for each batch of new questions, with a fresh
ID and a title players will recognize. Keep the preceding ballots open.
Back up the private database consistently before activation.

Before the first follow-up, ensure **all** servers sharing the file support
schema 2. The first successful follow-up upgrades a schema 1 file to schema 2
in the activation transaction. If the servers already support schema 2,
only the staff tool needs updating to append further batches. The next
successful append replaces the old index and installs a close trigger in
that same transaction. The file stays on schema 2.

```
pollctl check second.json
pollctl followup polls.db example-01 second.json
pollctl check third.json
pollctl followup polls.db example-02 third.json
pollctl report polls.db example-01
pollctl report polls.db example-02
pollctl report polls.db example-03
```

Here `second.json` has ID `example-02` and `third.json` has ID `example-03`.
Pass the ID of the last open ballot each time. A ballot can have only one
open successor. The link controls which polls close together and carries
the original ticket snapshot forward. Players can answer in any order.
Deploy the updated game server on every participating shard to offer all
unfinished ballots. Existing files and definitions need no conversion.

To withdraw just the third ballot, run `pollctl close polls.db example-03`.
Closing the second closes both the second and third. Closing the original
closes the entire series. All reports remain available.

## Reading a report

**Offered** counts distinct accounts for which the server prepared an
invitation. It does not confirm that a player read it. **Unanswered**,
**Later**, **Partial**, **Skipped** and **Completed** show each account's
last saved action on that ballot. Deferring a menu with several polls leaves
each ballot unchanged. **Skipped** counts old skips until the player acts
on that ballot again. Answers discarded by the old skip action cannot be
recovered. Only completed ballots contribute to answers.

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
