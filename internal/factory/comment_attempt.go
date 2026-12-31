package factory

// CommentAttempt is a comment on pull request PR kept from before it is posted until GitHub answers, so one whose
// answer was lost is looked for before it is posted again.
type CommentAttempt struct {
	PR   int
	Text string
	// AfterID is GitHub's id of the PR's newest comment before the post, 0 for none; the posted one's is higher.
	AfterID int64
	// Recorded tells that the comment was found on the PR and is in the run's history.
	Recorded bool
}
