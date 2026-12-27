-- name: CountRunningAgents :one
-- An agent still runs while its run runs, while its spawned run has a reply and starts again, and while its run is
-- parked on spawns that have all ended, so it is collected and runs again. A run parked on its spawns also counts
-- while one of these, or a spawn queued to start, is below it. A queued spawn whose spawner is not counted, as it
-- ended first, counts itself: it still starts. A spawn waiting on a person without a reply counts not, as it may wait
-- forever and survives a restart.
-- A spawner is found by its agent, its work item, station and number, as a retry of a failed spawner collects the
-- spawns of the run it replaced.
-- A run in active_run_ids counts too, whatever its status: its agent's turn has not exited yet.
WITH RECURSIVE live(id, work_item_id, parent_station, parent_number) AS (
    SELECT r.id, r.work_item_id, r.parent_station, r.parent_number FROM runs r
    WHERE r.status = 'running'
        OR (r.status = 'queued' AND r.parent_run_id IS NOT NULL)
        OR (r.status = 'waiting' AND r.replied_at IS NOT NULL AND r.parent_run_id IS NOT NULL)
        OR (r.status = 'waiting' AND r.waits_on_spawns = 1
            AND EXISTS (SELECT 1 FROM runs s WHERE s.parent_run_id IS NOT NULL AND s.work_item_id = r.work_item_id
                AND s.parent_station = r.station AND s.parent_number = r.agent_number AND s.collected = 0)
            AND NOT EXISTS (SELECT 1 FROM runs s WHERE s.parent_run_id IS NOT NULL AND s.work_item_id = r.work_item_id
                AND s.parent_station = r.station AND s.parent_number = r.agent_number AND s.collected = 0
                AND s.status NOT IN ('done', 'failed')))
    UNION
    SELECT p.id, p.work_item_id, p.parent_station, p.parent_number FROM runs p
    JOIN live l ON l.work_item_id = p.work_item_id AND l.parent_station = p.station AND l.parent_number = p.agent_number
    WHERE p.status = 'waiting' AND p.waits_on_spawns = 1
)
SELECT COUNT(*) FROM (
SELECT l.id FROM live l
JOIN runs r ON r.id = l.id
WHERE r.status = 'running'
    OR (r.status = 'waiting' AND (r.waits_on_spawns = 1 OR (r.replied_at IS NOT NULL AND r.parent_run_id IS NOT NULL)))
    OR (r.status = 'queued' AND r.parent_run_id IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM live sl JOIN runs sp ON sp.id = sl.id
            WHERE sp.work_item_id = r.work_item_id AND sp.station = r.parent_station
                AND sp.agent_number = r.parent_number))
UNION
SELECT r.id FROM runs r WHERE r.id IN (sqlc.slice(active_run_ids))
);
