-- The poller looks a ticket up by its tracker id too, since a Jira ticket moved to another project keeps it.
CREATE INDEX tickets_tracker_id ON tickets (tracker, tracker_id);
