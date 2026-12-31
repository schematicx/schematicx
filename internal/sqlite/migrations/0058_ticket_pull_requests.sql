-- Every PR a work item from a Jira ticket ever had, also once another one replaced it as the work item's PR, for the
-- ticket's comment with its link and its move to done. next_read is when to read next whether it is merged, '' for at
-- once.
CREATE TABLE ticket_pull_requests (
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    number INTEGER NOT NULL,
    url TEXT NOT NULL,
    next_read TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (work_item_id, number)
);
INSERT INTO ticket_pull_requests (work_item_id, number, url)
SELECT w.id, w.pr_number, w.pr_url FROM work_items w JOIN tickets t ON t.id = w.ticket_id
WHERE t.tracker = 'jira' AND w.pr_number > 0 AND w.pr_url != '';
