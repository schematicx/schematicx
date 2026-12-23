package github

import (
	"context"
	"strings"
)

// Trust holds the logins whose labels may start work: the token's own login and the listed logins.
type Trust struct {
	tokenLogin func(ctx context.Context) string
	// freshLogin is tokenLogin asking GitHub again when the kept read named no login; nil for a fixed login.
	freshLogin func(ctx context.Context) string
	// currentLogin is tokenLogin read from GitHub again even after a read that named a login; nil for a fixed login.
	currentLogin func(ctx context.Context) string
	// ctx is what Trusted, TokenLogin and IsOwnComment read the token's login with.
	ctx    context.Context
	listed []string
}

// NewTrust trusts login, the token's login, and every login in listed; an empty login adds nobody.
func NewTrust(login string, listed []string) *Trust {
	return &Trust{tokenLogin: func(context.Context) string { return login }, ctx: context.Background(), listed: listed}
}

// NewTokenTrust trusts the login client's token has when asked, read with ctx through client.Login, and every login in
// listed; while the token's login is unknown, only the listed logins are trusted.
func NewTokenTrust(ctx context.Context, client *Client, listed []string) *Trust {
	tokenLogin := func(ctx context.Context) string {
		login, _ := client.Login(ctx)
		return login
	}
	freshLogin := func(ctx context.Context) string {
		client.forgetFailedLogin()
		return tokenLogin(ctx)
	}
	currentLogin := func(ctx context.Context) string {
		client.forgetLogin()
		return tokenLogin(ctx)
	}
	return &Trust{
		tokenLogin: tokenLogin, freshLogin: freshLogin, currentLogin: currentLogin, ctx: ctx, listed: listed,
	}
}

// Resolved is t with the token's login read once now, with ctx, so its lookups ask GitHub nothing more; nil for nil.
// A kept read that named no login is read again first, so a failure GitHub has recovered from does not last. A login
// still unknown then stays unknown in it: only the listed logins are trusted.
func (t *Trust) Resolved(ctx context.Context) *Trust {
	if t == nil {
		return nil
	}
	if t.freshLogin != nil {
		return NewTrust(t.freshLogin(ctx), t.listed)
	}
	return NewTrust(t.tokenLogin(ctx), t.listed)
}

// CurrentLogin reads the token's login from GitHub now, even when a login is kept, and keeps it; "" while it is
// unknown. A token taken from gh can change accounts without a 401, which would leave the kept login stale.
func (t *Trust) CurrentLogin(ctx context.Context) string {
	if t == nil {
		return ""
	}
	if t.currentLogin != nil {
		return t.currentLogin(ctx)
	}
	return t.tokenLogin(ctx)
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
	return strings.EqualFold(t.tokenLogin(t.ctx), login)
}

// TokenLogin returns the token's own login, "" while it is unknown.
func (t *Trust) TokenLogin() string {
	if t == nil {
		return ""
	}
	return t.tokenLogin(t.ctx)
}
