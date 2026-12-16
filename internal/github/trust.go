package github

import "strings"

// Trust holds the logins whose labels may start work: the token's own login.
type Trust struct {
	login string
}

// NewTrust trusts login, the token's login; an empty login trusts nobody.
func NewTrust(login string) *Trust {
	return &Trust{login: login}
}

// Trusted reports whether login is trusted, ignoring case as GitHub does.
func (t *Trust) Trusted(login string) bool {
	return t != nil && t.login != "" && strings.EqualFold(t.login, login)
}
