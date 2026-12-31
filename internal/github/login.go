package github

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Login returns the login of the token's account, read from GraphQL's viewer: the user's login for a personal token,
// "<app>[bot]" for an App installation token. When GitHub answers with GraphQL errors or no login, the login is
// unknown: "" with the error. An answered read is kept until a call answers 401; one that could not reach GitHub is
// tried again on the next call. A call waiting for another's read returns ctx's error once ctx is done.
func (c *Client) Login(ctx context.Context) (string, error) {
	c.cacheMu.Lock()
	if c.loginSlot == nil {
		c.loginSlot = make(chan struct{}, 1)
	}
	slot := c.loginSlot
	c.cacheMu.Unlock()
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return "", fmt.Errorf("read the token's login: %w", ctx.Err())
	}
	defer func() { <-slot }()
	c.cacheMu.Lock()
	if c.loginRead {
		login, err := c.login, c.loginErr
		c.cacheMu.Unlock()
		return login, err
	}
	generation := c.loginGeneration
	c.cacheMu.Unlock()

	var sent [sha256.Size]byte
	login, err, final := c.readLogin(context.WithValue(ctx, loginReadKey{}, &sent))
	c.cacheMu.Lock()
	if c.Identity != "" && login != "" {
		if c.identityLogin == "" {
			c.identityLogin = login
		} else if !strings.EqualFold(login, c.identityLogin) {
			// Not kept: the identity's own login is read again once its token is that login's again.
			login, err, final = "", &AccountChangedError{Identity: c.Identity, Login: c.identityLogin, Other: login}, false
		}
	}
	if final && generation == c.loginGeneration {
		c.loginRead, c.login, c.loginErr = true, login, err
	}
	// Taken even when a 401 inside this read dropped the kept login: the read still names the login of the token sent.
	if login != "" {
		c.loginToken = sent
	}
	c.cacheMu.Unlock()
	return login, err
}

// AccountChangedError is the refusal of an identity's token that belongs to another login than the identity's first.
type AccountChangedError struct {
	// Identity is the identity's name in config.yaml.
	Identity string
	// Login is the identity's login, the first one read; Other is the new token's.
	Login, Other string
}

func (e *AccountChangedError) Error() string {
	return fmt.Sprintf("identity %s's new token belongs to the GitHub login %s, not %s, its login since the factory "+
		"started; nothing was sent with it. Restart the factory for %s to post as %s", e.Identity, e.Other, e.Login,
		e.Identity, e.Other)
}

// PinIdentityLogin makes login the identity's first login when none was read yet, so a token of another login is
// refused with an *AccountChangedError.
func (c *Client) PinIdentityLogin(login string) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.identityLogin == "" {
		c.identityLogin = login
	}
}

// IdentityLogin is the identity's login, the first one read for it, which stays the same while the factory runs; ""
// while none could be read yet, and then it is read again. Without Identity it is the token's login, read from GitHub
// again when the kept read named none.
func (c *Client) IdentityLogin(ctx context.Context) string { return c.knownIdentityLogin(ctx, true) }

// KeptIdentityLogin is IdentityLogin without reading again a kept read that named no login.
func (c *Client) KeptIdentityLogin(ctx context.Context) string {
	return c.knownIdentityLogin(ctx, false)
}

// knownIdentityLogin is the identity's first login once read, else the login Login reads; "" while it is unknown. When
// fresh, a kept read that named no login is read again first.
func (c *Client) knownIdentityLogin(ctx context.Context, fresh bool) string {
	c.cacheMu.Lock()
	pinned := c.identityLogin
	c.cacheMu.Unlock()
	if pinned != "" {
		return pinned
	}
	if fresh {
		c.forgetFailedLogin()
	}
	login, _ := c.Login(ctx)
	return login
}

// CurrentLogin reads the token's login from GitHub now, even when a login is kept, and keeps it; "" while it is
// unknown.
func (c *Client) CurrentLogin(ctx context.Context) string {
	c.forgetLogin()
	login, _ := c.Login(ctx)
	return login
}

// readLogin reads the token's login and reports whether GitHub answered, so the outcome may be kept.
func (c *Client) readLogin(ctx context.Context) (login string, err error, final bool) {
	request := map[string]any{"query": "{ viewer { login } }"}
	var wire struct {
		Data struct {
			Viewer struct {
				Login string `json:"login"`
			} `json:"viewer"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if _, err := c.send(ctx, http.MethodPost, c.base()+"/graphql", request, &wire); err != nil {
		return "", fmt.Errorf("read the token's login: %w", err), answered(err)
	}
	if len(wire.Errors) > 0 {
		messages := make([]string, 0, len(wire.Errors))
		for _, e := range wire.Errors {
			messages = append(messages, e.Message)
		}
		return "", fmt.Errorf("read the token's login: GraphQL: %s", strings.Join(messages, "; ")), true
	}
	if wire.Data.Viewer.Login == "" {
		return "", errors.New("read the token's login: the viewer answer names no login"), true
	}
	return wire.Data.Viewer.Login, nil, true
}

// forgetFailedLogin drops a kept read that named no login, so the next Login asks GitHub again.
func (c *Client) forgetFailedLogin() {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.loginRead && c.loginErr != nil {
		c.loginRead, c.login, c.loginErr = false, "", nil
		c.loginGeneration++
	}
}

// forgetLogin drops the kept login, so the next Login reads it again.
func (c *Client) forgetLogin() {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	c.loginRead, c.login, c.loginErr = false, "", nil
	c.loginGeneration++
}

// answered reports whether err is GitHub's answer, a refusal or a body that does not fit, rather than a failure to
// reach GitHub or to get a token.
func answered(err error) bool {
	var status *StatusError
	var unauthorized *UnauthorizedError
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	return errors.As(err, &status) || errors.As(err, &unauthorized) || errors.As(err, &syntax) ||
		errors.As(err, &typeErr)
}
