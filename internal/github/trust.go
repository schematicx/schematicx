package github

import "strings"

// Trust holds the logins whose labels may start work: the token's own login and the listed logins.
type Trust struct {
	login  string
	listed []string
}

// NewTrust trusts login, the token's login, and every login in listed; an empty login adds nobody.
func NewTrust(login string, listed []string) *Trust {
	return &Trust{login: login, listed: listed}
}

// Trusted reports whether login is trusted, ignoring case as GitHub does.
func (t *Trust) Trusted(login string) bool {
	if t == nil || login == "" {
		return false
	}
	if strings.EqualFold(t.login, login) {
		return true
	}
	for _, l := range t.listed {
		if strings.EqualFold(l, login) {
			return true
		}
	}
	return false
}
