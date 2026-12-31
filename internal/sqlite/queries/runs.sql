-- name: ListWaitingWorkItems :many
SELECT sqlc.embed(work_items), CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = work_items.ticket_id), '') AS TEXT) AS ticket
FROM work_items
WHERE work_items.wait_for = ''
    AND (NOT EXISTS (SELECT 1 FROM runs WHERE runs.work_item_id = work_items.id AND runs.parent_run_id IS NULL)
    OR (SELECT runs.status FROM runs WHERE runs.work_item_id = work_items.id AND runs.parent_run_id IS NULL
        ORDER BY runs.id DESC LIMIT 1) = 'queued')
ORDER BY created_at, id;

-- name: WorkItemIDByRef :one
SELECT id FROM work_items WHERE letter = ? AND number = ?;

-- name: WorkItemEnded :one
SELECT ended FROM work_items WHERE id = ?;

-- name: InsertRun :one
INSERT INTO runs (work_item_id, status, started_at, station, agent_number)
SELECT work_items.id, 'running', sqlc.arg(started_at), work_items.station, 1 FROM work_items
WHERE work_items.id = sqlc.arg(work_item_id)
RETURNING id;

-- name: InsertQueuedRun :one
INSERT INTO runs (work_item_id, status, started_at, station, agent_number) VALUES (?, 'queued', ?, ?, ?)
RETURNING id;

-- name: NextAgentNumber :one
SELECT CAST(COALESCE(MAX(agent_number), 0) + 1 AS INTEGER) FROM runs WHERE work_item_id = ? AND station = ?;

-- name: SetWorkItemStationForRun :execrows
UPDATE work_items SET station = ?
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = ?);

-- name: WorkItemIDOfRun :one
SELECT work_item_id FROM runs WHERE id = ?;

-- name: StartQueuedRun :one
UPDATE runs SET status = 'running', started_at = ?
WHERE work_item_id = ? AND status = 'queued' AND parent_run_id IS NULL
RETURNING id;

-- name: BumpWorkItemSeqForRun :one
UPDATE work_items SET seq = seq + 1
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = ?)
RETURNING seq;

-- name: EndWorkItemForRun :exec
UPDATE work_items SET ended = 1
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = ?);

-- name: MarkTicketDoneForRun :exec
UPDATE tickets SET state = 'done'
WHERE id = (SELECT w.ticket_id FROM work_items w JOIN runs r ON r.work_item_id = w.id WHERE r.id = ?);

-- name: CountUnendedRunsOfWorkItem :one
SELECT COUNT(*) FROM runs WHERE work_item_id = ? AND status IN ('queued', 'running', 'waiting');

-- name: ClearWaitOfWorkItem :exec
UPDATE work_items SET wait_for = '', wait_next = '', wait_outcome = '', wait_run_id = NULL, held_at = NULL,
    review_head = NULL
WHERE id = ?;

-- name: InsertRunEntry :exec
INSERT INTO run_entries (run_id, seq, kind, data, created_at) VALUES (?, ?, ?, ?, ?);

-- name: EndRun :execrows
UPDATE runs SET status = ?, failure_reason = ?, ended_at = ?,
    finish_summary = ?, finish_short = ?, finish_outcome = ?, finish_next = ?, reviewed_head = ?
WHERE id = ? AND status = 'running';

-- name: RunReviewedHead :one
SELECT reviewed_head FROM runs WHERE id = ?;

-- name: MoveRunReviewedHead :execrows
UPDATE runs SET reviewed_head = sqlc.arg(new_head) WHERE id = sqlc.arg(id) AND reviewed_head = sqlc.arg(old_head);

-- name: SetRunReadHead :execrows
UPDATE runs SET read_head = ? WHERE id = ?;

-- name: RunReadHead :one
SELECT read_head FROM runs WHERE id = ?;

-- name: GetWorkItemByRef :one
SELECT sqlc.embed(work_items), CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = work_items.ticket_id), '') AS TEXT) AS ticket
FROM work_items WHERE letter = ? AND number = ?;

-- name: LatestRunOfWorkItem :one
SELECT * FROM runs WHERE work_item_id = ? AND parent_run_id IS NULL ORDER BY id DESC LIMIT 1;

-- name: CarryRunSession :exec
UPDATE runs SET session_id = ? WHERE id = ?;

-- name: ListRunEntries :many
SELECT * FROM run_entries WHERE run_id = ? ORDER BY seq, id;

-- name: ListRunChatEntries :many
-- The jsonb functions read 64 KiB calls about a third faster here than the text JSON ones.
SELECT id, run_id, seq, kind,
    CAST(CASE WHEN kind = 'tools' AND json_type(data, '$.tools') = 'array'
        THEN json(jsonb_set(data, '$.tools', (
            SELECT jsonb_group_array(jsonb_remove(t.value, '$.input', '$.output'))
            FROM json_each(jsonb(data), '$.tools') t
        )))
        ELSE data END AS TEXT) AS data,
    created_at
FROM run_entries WHERE run_id = ? ORDER BY seq, id;

-- name: ListRunEntriesBefore :many
SELECT * FROM run_entries WHERE run_id = sqlc.arg(run_id) AND id < sqlc.arg(before_id)
ORDER BY id DESC LIMIT sqlc.arg(max_entries);

-- name: LatestWaitingToolsEntriesHolding :many
SELECT id, seq, data, created_at FROM run_entries
WHERE run_id = sqlc.arg(run_id) AND kind = 'tools' AND instr(data, '"waiting":true') > 0
    AND instr(data, sqlc.arg(needle)) > 0
ORDER BY seq DESC LIMIT 5;

-- name: SetRunEntryData :exec
UPDATE run_entries SET data = ? WHERE id = ?;

-- name: CountRunEntries :one
SELECT COUNT(*) FROM run_entries WHERE run_id = ?;

-- name: RunEntryByID :one
SELECT * FROM run_entries WHERE run_id = ? AND id = ?;

-- name: ListWorkItemEntriesOfKind :many
SELECT run_entries.* FROM run_entries JOIN runs ON runs.id = run_entries.run_id
WHERE runs.work_item_id = ? AND run_entries.kind = ? ORDER BY runs.id, run_entries.seq, run_entries.id;

-- name: ListLatestRuns :many
SELECT runs.* FROM runs
WHERE runs.id = (SELECT MAX(r.id) FROM runs r WHERE r.work_item_id = runs.work_item_id AND r.parent_run_id IS NULL);

-- name: SetRunTokens :execrows
UPDATE runs SET input_tokens = ?, output_tokens = ?, cache_read_tokens = ?, cache_creation_tokens = ? WHERE id = ?;

-- name: SetRunProvider :execrows
UPDATE runs SET provider = ?, model = ? WHERE id = ?;

-- name: SetRunStationPrompt :execrows
UPDATE runs SET station_prompt = ? WHERE id = ?;

-- name: ListRunningRuns :many
SELECT runs.id, work_items.letter, work_items.number, work_items.repo,
    CAST(COALESCE(runs.parent_run_id, 0) AS INTEGER) AS parent_run_id FROM runs
JOIN work_items ON work_items.id = runs.work_item_id
WHERE runs.status = 'running'
ORDER BY runs.id;

-- name: ListWaitingRuns :many
SELECT runs.id, work_items.letter, work_items.number, work_items.repo,
    CAST(COALESCE(runs.parent_run_id, 0) AS INTEGER) AS parent_run_id FROM runs
JOIN work_items ON work_items.id = runs.work_item_id
WHERE runs.status = 'waiting'
ORDER BY runs.id;

-- name: WorkItemBranchMadeForRun :one
SELECT work_items.branch_made FROM work_items
JOIN runs ON runs.work_item_id = work_items.id
WHERE runs.id = ?;

-- name: MarkWorkItemBranchMadeForRun :execrows
UPDATE work_items SET branch_made = 1
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = ?);

-- name: SetRunMCPTokenHash :execrows
UPDATE runs SET mcp_token_hash = ? WHERE id = ?;

-- name: LiveRunByMCPTokenHash :one
SELECT runs.id, work_items.letter, work_items.number, work_items.repo, work_items.factory, work_items.station,
    runs.station AS run_station, runs.status, runs.agent_number, CAST(COALESCE(runs.parent_run_id, 0) AS INTEGER) AS parent_run_id,
    runs.parent_station, runs.parent_number, runs.depth,
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = work_items.ticket_id), '') AS TEXT) AS ticket
FROM runs
JOIN work_items ON work_items.id = runs.work_item_id
WHERE runs.mcp_token_hash = ? AND runs.mcp_token_hash != '' AND runs.status IN ('running', 'waiting');

-- name: ListRunsOfWorkItem :many
SELECT * FROM runs WHERE work_item_id = ? ORDER BY id;

-- name: ListEarlierAgents :many
SELECT r.id, r.station, r.agent_number, r.status, r.ended_at, r.finish_summary, r.finish_short, r.finish_outcome,
    r.finish_next, r.provider
FROM runs r
JOIN runs latest ON latest.id = (SELECT MAX(l.id) FROM runs l
    WHERE l.work_item_id = r.work_item_id AND l.parent_run_id IS NULL)
WHERE r.work_item_id = sqlc.arg(work_item_id) AND r.parent_run_id IS NULL
    AND NOT (r.station = latest.station AND r.agent_number = latest.agent_number)
    AND r.id = (SELECT MAX(v.id) FROM runs v
        WHERE v.work_item_id = r.work_item_id AND v.station = r.station AND v.agent_number = r.agent_number)
ORDER BY (SELECT MIN(v.id) FROM runs v
    WHERE v.work_item_id = r.work_item_id AND v.station = r.station AND v.agent_number = r.agent_number);

-- name: CountedVisits :one
WITH reset AS (
    SELECT COALESCE((SELECT MAX(f.id) FROM runs f
        WHERE f.work_item_id = (SELECT o.work_item_id FROM runs o WHERE o.id = sqlc.arg(run_id))
            AND f.status = 'failed' AND f.failure_reason = sqlc.arg(limit_reason) AND f.parent_run_id IS NULL
            AND NOT EXISTS (SELECT 1 FROM visit_grants g WHERE g.run_id = f.id)
            AND EXISTS (SELECT 1 FROM runs later WHERE later.work_item_id = f.work_item_id AND later.id > f.id
                AND later.parent_run_id IS NULL)), 0) AS after_id
)
SELECT
    (SELECT COUNT(*) FROM runs r
        WHERE r.work_item_id = (SELECT o.work_item_id FROM runs o WHERE o.id = sqlc.arg(run_id))
            AND r.station = sqlc.arg(station) AND r.status = 'done' AND r.parent_run_id IS NULL
            AND r.id > reset.after_id) AS visits,
    (SELECT COUNT(*) FROM visit_grants g JOIN runs gr ON gr.id = g.run_id
        WHERE gr.work_item_id = (SELECT o.work_item_id FROM runs o WHERE o.id = sqlc.arg(run_id))
            AND g.station = sqlc.arg(station) AND g.run_id > reset.after_id) AS granted
FROM reset;

-- name: InsertVisitGrant :exec
INSERT INTO visit_grants (run_id, station) VALUES (?, ?);

-- name: ListAgentRuns :many
SELECT r.* FROM runs r
WHERE r.work_item_id = sqlc.arg(work_item_id)
    AND r.id = (SELECT MAX(v.id) FROM runs v
        WHERE v.work_item_id = r.work_item_id AND v.station = r.station AND v.agent_number = r.agent_number)
ORDER BY (SELECT MIN(v.id) FROM runs v
    WHERE v.work_item_id = r.work_item_id AND v.station = r.station AND v.agent_number = r.agent_number);

-- name: LatestRunOfAgent :one
SELECT * FROM runs WHERE work_item_id = ? AND station = ? AND agent_number = ? ORDER BY id DESC LIMIT 1;

-- name: SetWorkItemPullRequestForRun :execrows
UPDATE work_items SET pr_number = ?, pr_url = ?, pr_next_read = ''
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = ?);

-- name: SetWorkItemPullRequestDetailsForRun :execrows
UPDATE work_items SET pr_title = sqlc.arg(title),
    pr_additions = COALESCE(sqlc.narg(additions), pr_additions),
    pr_deletions = COALESCE(sqlc.narg(deletions), pr_deletions)
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id));

-- name: SetWorkItemPullRequestReviewsForRun :execrows
UPDATE work_items SET pr_reviews = sqlc.arg(reviews), pr_reviews_final = sqlc.arg(final)
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id)) AND pr_reviews_final = 0 AND ended = 0;

-- name: SetWorkItemMergedPullRequestReviewsForRun :execrows
UPDATE work_items SET pr_reviews = sqlc.arg(reviews), pr_reviews_final = 1
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id)) AND pr_reviews_final = 0;

-- name: WorkItemPullRequestFollowedForRun :one
SELECT EXISTS (
    SELECT 1 FROM work_items w JOIN runs ON runs.work_item_id = w.id
    WHERE runs.id = ? AND w.wait_for = '' AND w.pr_reviews_final = 0 AND w.ended = 0
) AS followed;

-- name: WaitHeldByRun :one
SELECT EXISTS (
    SELECT 1 FROM work_items WHERE wait_run_id = sqlc.arg(run_id) AND wait_for != '' AND ended = 0
) AS held;

-- name: ListUnwaitedPullRequests :many
SELECT w.letter, w.number, w.repo, CAST(w.pr_number AS INTEGER) AS pr_number,
    CAST((SELECT MAX(runs.id) FROM runs WHERE runs.work_item_id = w.id) AS INTEGER) AS run_id
FROM work_items w
WHERE w.wait_for = '' AND w.pr_number > 0 AND w.pr_reviews_final = 0 AND w.ended = 0
    AND EXISTS (SELECT 1 FROM runs WHERE runs.work_item_id = w.id)
ORDER BY w.id;

-- name: WorkItemPullRequestForRun :one
SELECT work_items.pr_number, work_items.pr_url FROM work_items
JOIN runs ON runs.work_item_id = work_items.id
WHERE runs.id = ?;

-- name: SetRunSession :exec
UPDATE runs SET session_id = ? WHERE id = ? AND session_id = '';

-- name: ParkRun :execrows
UPDATE runs SET status = 'waiting', question = ? WHERE id = ? AND status = 'running';

-- name: ReplyToRun :execrows
UPDATE runs SET reply = ?, replied_at = ?
WHERE id = ? AND status = 'waiting' AND replied_at IS NULL AND waits_on_spawns = 0;

-- name: ListRepliedRuns :many
SELECT runs.id AS run_id, runs.session_id, runs.reply, runs.input_tokens, runs.output_tokens, runs.cache_read_tokens,
    runs.cache_creation_tokens,
    runs.station AS run_station,
    runs.agent_number, CAST(COALESCE(runs.parent_run_id, 0) AS INTEGER) AS parent_run_id, runs.parent_station,
    runs.parent_number, runs.spawn_title, runs.spawn_message, runs.depth, sqlc.embed(work_items),
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = work_items.ticket_id), '') AS TEXT) AS ticket
FROM runs
JOIN work_items ON work_items.id = runs.work_item_id
WHERE runs.status = 'waiting' AND runs.replied_at IS NOT NULL
ORDER BY runs.replied_at, runs.id;

-- name: ResumeRun :execrows
UPDATE runs SET status = 'running', replied_at = NULL, mcp_token_hash = '', finish_summary = '', finish_short = '', finish_outcome = '',
    finish_next = '', finish_reviewed_head = '', finish_hold_for = '', finish_arrival = '', finish_failure = '',
    outcome_refusals = 0, sign_in_server = '', sign_in_resume = '', reminded = 0, fallback_prompt = ''
WHERE id = ? AND status = 'waiting' AND replied_at IS NOT NULL;

-- name: HoldWorkItemForRun :execrows
UPDATE work_items SET wait_for = sqlc.arg(wait_for), wait_next = sqlc.arg(wait_next),
    wait_outcome = sqlc.arg(wait_outcome), wait_run_id = sqlc.arg(run_id), held_at = sqlc.arg(held_at),
    review_head = NULL
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id));

-- name: ListWaits :many
SELECT letter, number, repo, factory, station, start_station, pr_number, wait_for, wait_next, wait_outcome,
    wait_server, CAST(wait_run_id AS INTEGER) AS wait_run_id, held_at,
    CAST(COALESCE((SELECT r.station FROM runs r WHERE r.id = work_items.wait_run_id AND r.parent_run_id IS NOT NULL),
    '') AS TEXT) AS spawn_station,
    CAST(COALESCE((SELECT r.agent_number FROM runs r WHERE r.id = work_items.wait_run_id
    AND r.parent_run_id IS NOT NULL), 0) AS INTEGER) AS spawn_number,
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = work_items.ticket_id), '') AS TEXT) AS ticket
FROM work_items
WHERE wait_for != '' AND wait_run_id IS NOT NULL
ORDER BY id;

-- name: ClearWaitOfRun :execrows
UPDATE work_items SET wait_for = '', wait_next = '', wait_outcome = '', wait_server = '', wait_run_id = NULL,
    held_at = NULL, review_head = NULL
WHERE wait_run_id = sqlc.arg(run_id) AND wait_for != '';

-- name: RequeueRunningRun :execrows
UPDATE runs SET status = 'queued',
    resume_prompt = CASE WHEN session_id != '' THEN sqlc.arg(resume_prompt) ELSE '' END, finish_summary = '', finish_short = '', finish_outcome = '',
    finish_next = '', finish_reviewed_head = '', finish_hold_for = '', finish_arrival = '', finish_failure = '',
    outcome_refusals = 0, sign_in_server = '', sign_in_resume = '', reminded = 0, fallback_prompt = ''
WHERE id = sqlc.arg(id) AND status = 'running';

-- name: HoldWorkItemForSignIn :execrows
UPDATE work_items SET wait_for = sqlc.arg(wait_for), wait_server = sqlc.arg(wait_server), wait_next = '',
    wait_outcome = '', wait_run_id = sqlc.arg(run_id), held_at = sqlc.arg(held_at), review_head = NULL
WHERE id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id)) AND wait_for = '';

-- name: QueueResumeOfRun :one
INSERT INTO runs (work_item_id, status, started_at, station, agent_number, session_id, resume_prompt, read_head,
    station_prompt)
SELECT work_item_id, 'queued', sqlc.arg(started_at), station, agent_number, session_id, sqlc.arg(resume_prompt),
    CASE WHEN session_id != '' THEN read_head ELSE '' END, station_prompt
FROM runs WHERE runs.id = sqlc.arg(run_id)
RETURNING id;

-- name: AddAnsweredComment :exec
INSERT OR IGNORE INTO answered_comments (work_item_id, comment_id)
SELECT work_item_id, sqlc.arg(comment_id) FROM runs WHERE runs.id = sqlc.arg(run_id);

-- name: ListAnsweredComments :many
SELECT comment_id FROM answered_comments
WHERE work_item_id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id))
ORDER BY comment_id;

-- name: QueuedRunResume :one
SELECT runs.session_id, runs.resume_prompt, runs.issue_updated, runs.retry_note, runs.input_tokens,
    runs.output_tokens, runs.cache_read_tokens, runs.cache_creation_tokens FROM runs
JOIN work_items ON work_items.id = runs.work_item_id
WHERE work_items.letter = ? AND work_items.number = ? AND runs.status = 'queued' AND runs.parent_run_id IS NULL
ORDER BY runs.id DESC LIMIT 1;

-- name: MarkQueuedRunIssueUpdated :execrows
UPDATE runs SET issue_updated = 1
WHERE id = (
    SELECT runs.id FROM runs
    JOIN work_items ON work_items.id = runs.work_item_id
    WHERE work_items.letter = ? AND work_items.number = ? AND runs.status = 'queued' AND runs.parent_run_id IS NULL
    ORDER BY runs.id DESC LIMIT 1
);

-- name: SetQueuedRunRetryNote :execrows
UPDATE runs SET retry_note = ?
WHERE id = (
    SELECT runs.id FROM runs
    JOIN work_items ON work_items.id = runs.work_item_id
    WHERE work_items.letter = ? AND work_items.number = ? AND runs.status = 'queued' AND runs.parent_run_id IS NULL
    ORDER BY runs.id DESC LIMIT 1
);

-- name: InsertSpawnedRun :one
INSERT INTO runs (work_item_id, status, started_at, station, agent_number, parent_run_id, parent_station, parent_number,
    spawn_title, spawn_message, depth, spawn_subissue)
SELECT parent.work_item_id, 'queued', sqlc.arg(started_at), sqlc.arg(station), sqlc.arg(agent_number), parent.id,
    parent.station, parent.agent_number, sqlc.arg(spawn_title), sqlc.arg(spawn_message), parent.depth + 1,
    sqlc.arg(spawn_subissue)
FROM runs parent WHERE parent.id = sqlc.arg(parent_run_id)
RETURNING id;

-- name: ListQueuedSpawns :many
SELECT runs.id AS run_id, runs.station AS run_station, runs.agent_number, CAST(runs.parent_run_id AS INTEGER) AS parent_run_id,
    runs.parent_station, runs.parent_number, runs.spawn_title, runs.spawn_message, runs.depth, runs.session_id,
    runs.resume_prompt, runs.input_tokens, runs.output_tokens, runs.cache_read_tokens, runs.cache_creation_tokens,
    sqlc.embed(work_items),
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = work_items.ticket_id), '') AS TEXT) AS ticket
FROM runs
JOIN work_items ON work_items.id = runs.work_item_id
WHERE runs.status = 'queued' AND runs.parent_run_id IS NOT NULL AND work_items.wait_for != 'mcp_sign_in'
    -- A spawn held for a sign-in while its work item had another wait starts once that wait ends.
    AND NOT (work_items.wait_for != '' AND COALESCE((SELECT e.kind = 'event'
        AND json_extract(e.data, '$.event') = 'sign_in_needed' FROM run_entries e WHERE e.run_id = runs.id
        ORDER BY e.seq DESC, e.id DESC LIMIT 1), 0))
ORDER BY runs.id;

-- name: StartQueuedSpawn :execrows
UPDATE runs SET status = 'running', started_at = ?
WHERE id = ? AND status = 'queued' AND parent_run_id IS NOT NULL;

-- name: CountUncollectedSpawns :one
SELECT COUNT(*) FROM runs agent
JOIN runs s ON s.parent_run_id IS NOT NULL AND s.work_item_id = agent.work_item_id
    AND s.parent_station = agent.station AND s.parent_number = agent.agent_number
WHERE agent.id = sqlc.arg(parent_run_id) AND s.collected = 0;

-- name: ParkRunOnSpawns :execrows
UPDATE runs SET status = 'waiting', waits_on_spawns = 1 WHERE id = ? AND status = 'running';

-- name: ListCollectableSpawners :many
SELECT runs.id AS run_id, runs.station AS run_station, runs.agent_number, CAST(COALESCE(runs.parent_run_id, 0) AS INTEGER) AS parent_run_id, runs.parent_station,
    runs.parent_number, runs.spawn_title, runs.spawn_message, runs.depth, sqlc.embed(work_items),
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = work_items.ticket_id), '') AS TEXT) AS ticket
FROM runs
JOIN work_items ON work_items.id = runs.work_item_id
WHERE runs.status = 'waiting' AND runs.waits_on_spawns = 1
    AND EXISTS (SELECT 1 FROM runs s WHERE s.parent_run_id IS NOT NULL AND s.work_item_id = runs.work_item_id
        AND s.parent_station = runs.station AND s.parent_number = runs.agent_number AND s.collected = 0)
    AND NOT EXISTS (SELECT 1 FROM runs s WHERE s.parent_run_id IS NOT NULL AND s.work_item_id = runs.work_item_id
        AND s.parent_station = runs.station AND s.parent_number = runs.agent_number AND s.collected = 0
        AND s.status NOT IN ('done', 'failed'))
ORDER BY runs.id;

-- name: CountUnendedSpawns :one
SELECT COUNT(*) FROM runs agent
JOIN runs s ON s.parent_run_id IS NOT NULL AND s.work_item_id = agent.work_item_id
    AND s.parent_station = agent.station AND s.parent_number = agent.agent_number
WHERE agent.id = sqlc.arg(parent_run_id) AND s.collected = 0 AND s.status NOT IN ('done', 'failed');

-- name: ListEndedUncollectedSpawns :many
SELECT s.id, s.station, s.agent_number, s.spawn_title, s.status, s.failure_reason, s.finish_summary, s.finish_outcome,
    s.spawn_branch, s.spawn_subissue
FROM runs agent
JOIN runs s ON s.parent_run_id IS NOT NULL AND s.work_item_id = agent.work_item_id
    AND s.parent_station = agent.station AND s.parent_number = agent.agent_number
WHERE agent.id = sqlc.arg(parent_run_id) AND s.collected = 0 AND s.status IN ('done', 'failed')
ORDER BY s.id;

-- name: SetRunSpawnBranch :execrows
UPDATE runs SET spawn_branch = ? WHERE id = ? AND parent_run_id IS NOT NULL;

-- name: ListSpawns :many
SELECT s.id, s.station, s.agent_number, s.spawn_branch, CAST(s.status IN ('done', 'failed') AS INTEGER) AS ended,
    s.spawn_subissue
FROM runs agent
JOIN runs s ON s.parent_run_id IS NOT NULL AND s.work_item_id = agent.work_item_id
    AND s.parent_station = agent.station AND s.parent_number = agent.agent_number
WHERE agent.id = sqlc.arg(parent_run_id)
ORDER BY s.id;

-- name: MarkSpawnCollected :execrows
UPDATE runs SET collected = 1 WHERE id = ? AND collected = 0;

-- name: ResumeSpawner :execrows
UPDATE runs SET status = 'running', waits_on_spawns = 0, mcp_token_hash = '', finish_summary = '', finish_short = '', finish_outcome = '',
    finish_next = '', finish_reviewed_head = '', finish_hold_for = '', finish_arrival = '', finish_failure = '',
    outcome_refusals = 0, sign_in_server = '', sign_in_resume = '', reminded = 0, fallback_prompt = ''
WHERE id = ? AND status = 'waiting' AND waits_on_spawns = 1;

-- name: SessionAndTokensOfRun :one
SELECT session_id, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens FROM runs WHERE id = ?;

-- name: SpawnTally :many
SELECT s.station, CAST(COALESCE(SUM(s.collected = 0), 0) AS INTEGER) AS uncollected,
    CAST(COUNT(s.id) AS INTEGER) AS spawned
FROM runs agent
JOIN runs spawner ON spawner.work_item_id = agent.work_item_id AND spawner.station = agent.station
    AND spawner.agent_number = agent.agent_number
JOIN runs s ON s.parent_run_id = spawner.id
WHERE agent.id = sqlc.arg(run_id)
GROUP BY s.station
ORDER BY s.station;

-- name: CountLiveSpawnsByStation :many
SELECT s.station, CAST(COUNT(*) AS INTEGER) AS spawned
FROM runs s
JOIN work_items ON work_items.id = s.work_item_id
WHERE s.parent_run_id IS NOT NULL AND s.status IN ('running', 'queued')
    AND UPPER(work_items.letter) = UPPER(sqlc.arg(letter)) AND work_items.ended = 0
    AND COALESCE((SELECT r.status FROM runs r WHERE r.work_item_id = work_items.id AND r.parent_run_id IS NULL
        ORDER BY r.id DESC LIMIT 1), '') != 'done'
GROUP BY s.station
ORDER BY s.station;

-- name: ListAskingSpawnStations :many
SELECT spawn.work_item_id, CAST(MIN(spawn.station) AS TEXT) AS station
FROM runs spawn
JOIN work_items ON work_items.id = spawn.work_item_id
WHERE spawn.parent_run_id IS NOT NULL AND spawn.status = 'waiting' AND spawn.waits_on_spawns = 0 AND spawn.replied_at IS NULL
    AND work_items.ended = 0
GROUP BY spawn.work_item_id;

-- name: AskingSpawnOfWorkItem :one
SELECT station, agent_number
FROM runs
WHERE work_item_id = ? AND parent_run_id IS NOT NULL AND status = 'waiting' AND waits_on_spawns = 0
    AND replied_at IS NULL
ORDER BY station, agent_number
LIMIT 1;

-- name: ListUnendedSpawnStations :many
SELECT agent.work_item_id, s.station
FROM runs agent
JOIN runs s ON s.parent_run_id IS NOT NULL AND s.work_item_id = agent.work_item_id
    AND s.parent_station = agent.station AND s.parent_number = agent.agent_number
WHERE agent.id = (SELECT MAX(r.id) FROM runs r WHERE r.work_item_id = agent.work_item_id AND r.parent_run_id IS NULL)
    AND s.collected = 0 AND s.status NOT IN ('done', 'failed')
ORDER BY s.id;

-- name: EarlierVisitSession :one
SELECT r.session_id,
    CAST(COALESCE((SELECT json_extract(e.data, '$.title') FROM run_entries e
        WHERE e.run_id = r.id AND e.kind = 'issue' ORDER BY e.seq LIMIT 1), '') AS TEXT) AS issue_title,
    CAST(COALESCE((SELECT json_extract(e.data, '$.body') FROM run_entries e
        WHERE e.run_id = r.id AND e.kind = 'issue' ORDER BY e.seq LIMIT 1), '') AS TEXT) AS issue_body,
    r.station_prompt
FROM runs r
JOIN work_items w ON w.id = r.work_item_id
WHERE w.letter = sqlc.arg(letter) AND w.number = sqlc.arg(number)
    AND r.id = (SELECT MAX(v.id) FROM runs v WHERE v.work_item_id = w.id AND v.station = sqlc.arg(station)
        AND v.parent_run_id IS NULL AND v.status = 'done')
    AND r.provider = sqlc.arg(provider) AND r.session_id != ''
    AND COALESCE((SELECT p.station = sqlc.arg(station) AND p.status = 'failed' FROM runs p
        WHERE p.work_item_id = r.work_item_id AND p.parent_run_id IS NULL AND p.status != 'queued'
        ORDER BY p.id DESC LIMIT 1), 0) = 0;

-- name: UnparkRun :execrows
UPDATE runs SET status = 'running', waits_on_spawns = 0, replied_at = NULL WHERE id = ? AND status = 'waiting';

-- name: SetRunDeadline :execrows
UPDATE runs SET deadline = ? WHERE id = ?;

-- name: SetRunReminded :execrows
UPDATE runs SET reminded = 1 WHERE id = ?;

-- name: SetRunFallback :execrows
UPDATE runs SET fallback_prompt = ? WHERE id = ?;

-- name: SetRunGrantBranch :execrows
UPDATE runs SET grant_branch = ? WHERE id = ?;

-- name: GetRunResume :one
SELECT deadline, reminded, fallback_prompt, grant_branch, mcp_token_hash, session_id, input_tokens, output_tokens,
    cache_read_tokens, cache_creation_tokens, status, finish_summary, finish_short, finish_outcome, finish_next,
    finish_reviewed_head, finish_hold_for, finish_arrival, finish_failure, outcome_refusals, sign_in_server,
    sign_in_resume FROM runs WHERE id = ?;

-- name: SetRunFinishBox :execrows
UPDATE runs SET finish_summary = sqlc.arg(finish_summary), finish_short = sqlc.arg(finish_short),
    finish_outcome = sqlc.arg(finish_outcome), finish_next = sqlc.arg(finish_next),
    finish_reviewed_head = sqlc.arg(finish_reviewed_head), finish_hold_for = sqlc.arg(finish_hold_for),
    finish_arrival = sqlc.arg(finish_arrival), finish_failure = sqlc.arg(finish_failure),
    outcome_refusals = sqlc.arg(outcome_refusals), sign_in_server = sqlc.arg(sign_in_server),
    sign_in_resume = sqlc.arg(sign_in_resume)
WHERE id = sqlc.arg(id) AND status = 'running';
