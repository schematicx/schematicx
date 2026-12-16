package github

import (
	"context"
	"strings"
)

// Trust holds the logins whose labels may start work: the token's own login and the listed logins.
type Trust struct {
	tokenLogin func() string
	listed     []string
}

// NewTrust trusts login, the token's login, and every login in listed; an empty login adds nobody.
func NewTrust(login string, listed []string) *Trust {
	return &Trust{tokenLogin: func() string { return login }, listed: listed}
}

// NewTokenTrust trusts the login client's token has when asked, read with ctx through client.Login, and every login in
// listed; while the token's login is unknown, only the listed logins are trusted.
func NewTokenTrust(ctx context.Context, client *Client, listed []string) *Trust {
	return &Trust{tokenLogin: func() string {
		login, _ := client.Login(ctx)
		return login
	}, listed: listed}
}

// Trusted reports whether login is trusted, ignoring case as GitHub does.
func (t *Trust) Trusted(login string) bool {
	if t == nil || login == "" {
		return false
	}
	for _, l := range t.listed {
		if strings.EqualFold(l, login) {
			return true
		}
	}
	return strings.EqualFold(t.tokenLogin(), login)
}

// TokenLogin returns the token's own login, "" while it is unknown.
func (t *Trust) TokenLogin() string {
	if t == nil {
		return ""
	}
	return t.tokenLogin()
}
