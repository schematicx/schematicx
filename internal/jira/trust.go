package jira

import "slices"

// Trust says which Jira accounts may start work by labelling an issue: the listed accountIds, never the access's own.
type Trust struct {
	listed []string
	own    string
}

// NewTrust trusts the accounts listed, by accountId, except own, the account of the access the factory reads Jira
// with: a label it added was put there by the factory, not by a person.
func NewTrust(listed []string, own string) Trust {
	return Trust{listed: slices.Clone(listed), own: own}
}

// MayStart reports whether the account accountID may start work; accountIds are matched exactly.
func (t Trust) MayStart(accountID string) bool {
	return accountID != "" && accountID != t.own && slices.Contains(t.listed, accountID)
}
