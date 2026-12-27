-- 1 once pr_reviews holds the reviewers as they stood at the pull request's merge, which later reads leave as they are.
ALTER TABLE work_items ADD COLUMN pr_reviews_final INTEGER NOT NULL DEFAULT 0;
