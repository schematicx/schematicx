package factory

// SubissueAttempt is an issue for the task titled Title kept from before it is created until GitHub answers, so one
// whose answer was lost is looked for before it is created again.
type SubissueAttempt struct {
	Title string
	// ID is the random id the issue's text carries.
	ID string
	// After is a key the issue is newer than, "" when none is known.
	After string
}
