-- Run in a transaction on each shard alongside the server build that supports held reach hand-ins.
CREATE TEMP TABLE kratas_lure_guard (ok INTEGER NOT NULL CHECK (ok = 1));
INSERT INTO kratas_lure_guard
SELECT
    EXISTS (SELECT 1 FROM itempattern WHERE patternid = 701373 AND itemname = 'Kratas Lure')
    AND EXISTS (
        SELECT 1 FROM queststeps
        WHERE questid = 101265 AND step = 3 AND kind = 'give'
          AND json_extract(events, '$[0].on') = 'done'
          AND json_extract(events, '$[0].do') = 'give'
          AND json_extract(events, '$[0].items') = '701373'
    )
    AND EXISTS (
        SELECT 1 FROM queststeps
        WHERE questid = 101265 AND step = 4 AND kind = 'reach'
          AND items IN ('', '701373')
          AND json_extract(events, '$[0].on') = 'done'
          AND json_extract(events, '$[0].do') = 'trigger'
          AND json_extract(events, '$[0].trigger') = 'Kratas Rises'
    )
    AND EXISTS (
        SELECT 1 FROM gmtriggers
        WHERE name = 'Kratas Rises' AND enabled = 1
          AND json_extract(steps, '$[0].do') = 'lock'
          AND json_extract(steps, '$[1].do') = 'clock'
          AND json_extract(steps, '$[2].do') = 'spawn'
          AND json_extract(steps, '$[2].npc') = 'Kratas'
    );
DROP TABLE kratas_lure_guard;

UPDATE queststeps
SET events = json_set(events, '$[0].unless_held', json('true'))
WHERE questid = 101265 AND step = 3;

UPDATE queststeps
SET items = '701373',
    reminder = 'You need Julaech''s lure to raise Kratas.',
    events = json_set(events, '$[0].hold', json('true'))
WHERE questid = 101265 AND step = 4;
