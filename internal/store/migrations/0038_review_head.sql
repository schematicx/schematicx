-- review_head is the head of the held work item's PR the engine last saw once the hold had spent its review requests,
-- so a verdict counts only while it is on that head.
ALTER TABLE work_items ADD COLUMN review_head TEXT;

-- The times compared to decide when a reviewer is asked again keep fractional seconds, fixed-width, so they order as
-- text and a restart doesn't ask up to a second early.
UPDATE work_items SET held_at = strftime('%Y-%m-%dT%H:%M:%f', held_at) || '000000Z' WHERE held_at IS NOT NULL;
UPDATE review_requests SET posted_at = strftime('%Y-%m-%dT%H:%M:%f', posted_at) || '000000Z';
UPDATE reviewer_verdicts SET seen_at = strftime('%Y-%m-%dT%H:%M:%f', seen_at) || '000000Z';
