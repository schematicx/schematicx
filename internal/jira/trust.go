package jira

import "slices"

// OwnAccount stands in Tracker.StartedBy's answer for the account of the access the factory reads Jira with: a label it
// added was put there by the factory, not by a person. It is no accountId.
const OwnAccount = "the account of the Jira access"

// Trust says which Jira accounts may start work by labelling an issue: the listed accountIds, never OwnAccount.
type Trust struct {
	listed []string
}

// NewTrust trusts the accounts listed, by accountId.
func NewTrust(listed []string) Trust { return Trust{listed: slices.Clone(listed)} }

// MayStart reports whether the account accountID may start work; accountIds are matched exactly.
func (t Trust) MayStart(accountID string) bool {
	return accountID != "" && accountID != OwnAccount && slices.Contains(t.listed, accountID)
}
