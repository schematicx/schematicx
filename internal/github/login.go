package github

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Login returns the login of the token's account, read from GraphQL's viewer: the user's login for a personal token,
// "<app>[bot]" for an App installation token. When GitHub answers with GraphQL errors or no login, the login is
// unknown: "" with the error. An answered read is kept until a call answers 401; one that could not reach GitHub is
// tried again on the next call.
func (c *Client) Login(ctx context.Context) (string, error) {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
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
	if final && generation == c.loginGeneration {
		c.loginRead, c.login, c.loginErr = true, login, err
	}
	// Taken even when a 401 inside this read dropped the kept login: the read still names the login of the token sent.
	if login != "" {
		c.loginToken = sent
	}
	if login != "" && !slices.ContainsFunc(c.readLogins, func(l string) bool { return strings.EqualFold(l, login) }) {
		c.readLogins = append(c.readLogins, login)
	}
	c.cacheMu.Unlock()
	return login, err
}

// everyReadLogin returns every login a Login read has named, the current one and any an earlier token had.
func (c *Client) everyReadLogin() []string {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	return slices.Clone(c.readLogins)
}

// CurrentLogin reads the token's login from GitHub now, even when a login is kept, and keeps it; "" while it is
// unknown. A token from a command can change accounts without a 401, which would leave the kept login stale.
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
