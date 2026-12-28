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

// identityLogin reads an identity's login, "" while it is unknown; fresh reads it again when a kept read named none.
type identityLogin struct {
	read, fresh func(ctx context.Context) string
}

// Logins reads a token's login as a *Client keeps it; *Client is one.
type Logins interface {
	// Login returns the token's login, kept once GitHub answered until a call answers 401; "" with the error while
	// it is unknown.
	Login(ctx context.Context) (string, error)
	// CurrentLogin reads the token's login from GitHub now, even when a login is kept; "" while it is unknown.
	CurrentLogin(ctx context.Context) string
	// IdentityLogin is the identity's first login, else the token's login read again when the kept read named none.
	IdentityLogin(ctx context.Context) string
	// KeptIdentityLogin is IdentityLogin without reading again a kept read that named no login.
	KeptIdentityLogin(ctx context.Context) string
}

// WithIdentities is t that also reads, as an identity's, the login each client's token was first read to have.
func (t *Trust) WithIdentities(clients ...Logins) *Trust {
	withIdentities := *t
	withIdentities.identities = slices.Clone(t.identities)
	for _, client := range clients {
		withIdentities.identities = append(withIdentities.identities,
			identityLogin{read: client.KeptIdentityLogin, fresh: client.IdentityLogin})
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
		withIdentities.identities = append(withIdentities.identities, identityLogin{read: read, fresh: read})
	}
	return &withIdentities
}

// identityLogins reads each identity's login, "" for one that is unknown; fresh reads again a kept read that named none.
func (t *Trust) identityLogins(ctx context.Context, fresh bool) []string {
	logins := make([]string, 0, len(t.identities))
	for _, identity := range t.identities {
		read := identity.read
		if fresh {
			read = identity.fresh
		}
		logins = append(logins, read(ctx))
	}
	return logins
}

// isIdentity reports whether login is an identity's.
func (t *Trust) isIdentity(login string) bool {
	return slices.ContainsFunc(t.identityLogins(t.ctx, false),
		func(l string) bool { return l != "" && strings.EqualFold(l, login) })
}

// NewTrust trusts login, the token's login, and every login in listed; an empty login adds nobody.
func NewTrust(login string, listed []string) *Trust {
	return &Trust{tokenLogin: func(context.Context) string { return login }, ctx: context.Background(), listed: listed}
}

// NewTokenTrust trusts the login client's token has when asked, read with ctx through client.Login, and every login in
// listed; while the token's login is unknown, only the listed logins are trusted. client is the main token's, with no
// identity, so its IdentityLogin is the token's login read again when the kept read named none.
func NewTokenTrust(ctx context.Context, client Logins, listed []string) *Trust {
	tokenLogin := func(ctx context.Context) string {
		login, _ := client.Login(ctx)
		return login
	}
	return &Trust{
		tokenLogin: tokenLogin, freshLogin: client.IdentityLogin, currentLogin: client.CurrentLogin, ctx: ctx,
		listed: listed,
	}
}

// Resolved is t with the token's and the identities' logins read once now, with ctx, so its lookups ask GitHub nothing
// more; nil for nil. A kept read that named no login is read again first, so a failure GitHub has recovered from does
// not last. A login still unknown then stays unknown in it, and so does the identity it belongs to.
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
	for _, login := range t.identityLogins(ctx, true) {
		fixed := func(context.Context) string { return login }
		resolved.identities = append(resolved.identities, identityLogin{read: fixed, fresh: fixed})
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

// MayStart reports whether login is trusted and no identity's login, so its labels may start work and its approvals
// count. An identity's login is refused even when it is also listed, and while an identity's login is unknown every
// login is refused, since any listed login may be that identity's.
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
