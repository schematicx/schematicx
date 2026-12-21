-- A person's note on the Retry that queued the run, which the run's prompt carries.
ALTER TABLE runs ADD COLUMN retry_note TEXT NOT NULL DEFAULT '';

-- What a connection did to a work item through a factory write tool: its name, the action and the reason it gave.
CREATE TABLE work_item_history (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    at TEXT NOT NULL,
    connection_name TEXT NOT NULL,
    action TEXT NOT NULL,
    reason TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT '{}'
);

CREATE INDEX work_item_history_work_item ON work_item_history (work_item_id, id);
