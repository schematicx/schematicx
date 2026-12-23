package github

import (
	"context"
	"slices"
	"strings"
)

// Trust holds the logins whose words are read: the token's own login, the listed logins and the identities' logins.
// An identity is not a person: its labels start no work and its approvals count for nothing.
type Trust struct {
	tokenLogin func(ctx context.Context) string
	// freshLogin is tokenLogin asking GitHub again when the kept read named no login; nil for a fixed login.
	freshLogin func(ctx context.Context) string
	// currentLogin is tokenLogin read from GitHub again even after a read that named a login; nil for a fixed login.
	currentLogin func(ctx context.Context) string
	// ctx is what Trusted, TokenLogin and IsOwnComment read the token's login with.
	ctx        context.Context
	listed     []string
	identities []identityLogin
	// gate, when set, must report true for MayStart to let anyone start work.
	gate func() bool
}

// identityLogin reads an identity's login, "" while it is unknown; current reads it from GitHub now with the token the
// identity would send now, and earlier, nil for a fixed login, gives every login it has had, as a token_command may
// change accounts without a 401.
type identityLogin struct {
	read, current func(ctx context.Context) string
	earlier       func() []string
}

// WithIdentities is t that also reads, as an identity's, the login each client's token has, through client.Login.
func (t *Trust) WithIdentities(clients ...*Client) *Trust {
	withIdentities := *t
	withIdentities.identities = slices.Clone(t.identities)
	for _, client := range clients {
		read := func(ctx context.Context) string {
			login, _ := client.Login(ctx)
			return login
		}
		withIdentities.identities = append(withIdentities.identities,
			identityLogin{read: read, current: client.CurrentLogin, earlier: client.everyReadLogin})
	}
	return &withIdentities
}

// WithGate is t whose MayStart refuses every login while open reports false, as when the identities' logins are not yet
// known to differ; Resolved keeps the gate.
func (t *Trust) WithGate(open func() bool) *Trust {
	gated := *t
	gated.gate = open
	return &gated
}

// WithIdentityLogins is t that also reads each of logins as an identity's login.
func (t *Trust) WithIdentityLogins(logins ...string) *Trust {
	withIdentities := *t
	withIdentities.identities = slices.Clone(t.identities)
	for _, login := range logins {
		read := func(context.Context) string { return login }
		withIdentities.identities = append(withIdentities.identities, identityLogin{read: read, current: read})
	}
	return &withIdentities
}

// identityLogins reads each identity's login, "" for one that is unknown; current reads each from GitHub now.
func (t *Trust) identityLogins(ctx context.Context, current bool) []string {
	logins := make([]string, 0, len(t.identities))
	for _, identity := range t.identities {
		read := identity.read
		if current {
			read = identity.current
		}
		logins = append(logins, read(ctx))
	}
	return logins
}

// everyReadIdentityLogin gives every login a read of an identity's login has named, under any of its tokens.
func (t *Trust) everyReadIdentityLogin() []string {
	var logins []string
	for _, identity := range t.identities {
		if identity.earlier != nil {
			logins = append(logins, identity.earlier()...)
		}
	}
	return logins
}

// isIdentity reports whether login is an identity's, now or under an earlier token.
func (t *Trust) isIdentity(login string) bool {
	logins := append(t.identityLogins(t.ctx, false), t.everyReadIdentityLogin()...)
	return slices.ContainsFunc(logins, func(l string) bool { return l != "" && strings.EqualFold(l, login) })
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
	currentLogin := client.CurrentLogin
	return &Trust{
		tokenLogin: tokenLogin, freshLogin: freshLogin, currentLogin: currentLogin, ctx: ctx, listed: listed,
	}
}

// Resolved is t with the token's and the identities' logins read once now, with ctx, so its lookups ask GitHub nothing
// more, while every login an identity's client reads later still counts as the identity's; nil for nil. A kept read
// of the token's login that named no login is read again first, so a failure GitHub has recovered from does not last.
// Each identity's login is read from GitHub now, with the token it would send now, so an account its token_command
// changed to without a 401 counts as the identity's. A login still unknown then stays unknown in it, and so does the
// identity it belongs to.
func (t *Trust) Resolved(ctx context.Context) *Trust {
	if t == nil {
		return nil
	}
	login := t.tokenLogin
	if t.freshLogin != nil {
		login = t.freshLogin
	}
	resolved := NewTrust(login(ctx), t.listed)
	resolved.gate = t.gate
	for i, current := range t.identityLogins(ctx, true) {
		fixed := func(context.Context) string { return current }
		resolved.identities = append(resolved.identities,
			identityLogin{read: fixed, current: fixed, earlier: t.identities[i].earlier})
	}
	return resolved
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

// Trusted reports whether login's words are read: a listed login, the token's login or an identity's login, ignoring
// case as GitHub does.
func (t *Trust) Trusted(login string) bool {
	if t == nil || login == "" {
		return false
	}
	if slices.ContainsFunc(t.listed, func(l string) bool { return strings.EqualFold(l, login) }) {
		return true
	}
	return strings.EqualFold(t.tokenLogin(t.ctx), login) || t.isIdentity(login)
}

// MayStart reports whether login is trusted and no identity's login, now or under an earlier token, so its labels may
// start work and its approvals count. An identity's login is refused even when it is also listed, and while an
// identity's login is unknown every login is refused, since any listed login may be that identity's.
func (t *Trust) MayStart(login string) bool {
	if !t.Trusted(login) || (t.gate != nil && !t.gate()) {
		return false
	}
	if slices.Contains(t.identityLogins(t.ctx, false), "") {
		return false
	}
	return !t.isIdentity(login)
}

// TokenLogin returns the token's own login, "" while it is unknown.
func (t *Trust) TokenLogin() string {
	if t == nil {
		return ""
	}
	return t.tokenLogin(t.ctx)
}
