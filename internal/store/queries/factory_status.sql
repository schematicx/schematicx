-- name: CountRunningAgents :one
-- An agent still runs while its run runs, while its spawned run has a reply and starts again, and while its run is
-- parked on spawns that have all ended, so it is collected and runs again. A run parked on its spawns also counts
-- while one of these, or a spawn queued to start, is below it. A queued spawn whose spawner is not counted, as it
-- ended first, counts itself: it still starts. A spawn waiting on a person without a reply counts not, as it may wait
-- forever and survives a restart.
WITH RECURSIVE live(id, parent_run_id) AS (
    SELECT r.id, r.parent_run_id FROM runs r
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
    SELECT p.id, p.parent_run_id FROM runs p
    JOIN live l ON l.parent_run_id = p.id
    WHERE p.status = 'waiting' AND p.waits_on_spawns = 1
)
SELECT COUNT(*) FROM live
WHERE id IN (SELECT id FROM runs WHERE status = 'running' OR (status = 'waiting'
    AND (waits_on_spawns = 1 OR (replied_at IS NOT NULL AND parent_run_id IS NOT NULL))))
    OR (parent_run_id IS NOT NULL AND parent_run_id NOT IN (SELECT id FROM live)
        AND id IN (SELECT id FROM runs WHERE status = 'queued'));
