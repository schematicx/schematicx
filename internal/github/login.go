package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

var errNoAppSlug = errors.New("the answer names no app_slug")

// Login returns the login of the token's account. It reads GET /user; when GitHub refuses that, as it does for an App
// installation token, it reads an app_slug from GET /installation/repositories and gives "<slug>[bot]". GitHub's
// documented answer there carries no app_slug, so for an App token the login is usually unknown and only the listed
// trusted logins count. When GitHub answers both and neither gives a login, the login is unknown: "" with the error.
// An answered read is kept until a call answers 401; one that could not reach GitHub is tried again on the next call.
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

	login, err, final := c.readLogin(ctx)
	c.cacheMu.Lock()
	if final && generation == c.loginGeneration {
		c.loginRead, c.login, c.loginErr = true, login, err
	}
	c.cacheMu.Unlock()
	return login, err
}

// readLogin reads the token's login and reports whether GitHub answered, so the outcome may be kept.
func (c *Client) readLogin(ctx context.Context) (login string, err error, final bool) {
	var user struct {
		Login string `json:"login"`
	}
	_, userErr := c.get(ctx, c.base()+"/user", &user)
	if userErr == nil {
		return user.Login, nil, true
	}
	if !answered(userErr) {
		return "", fmt.Errorf("read the token's login: %w", userErr), false
	}
	// GitHub's documented /installation/repositories answer has no app_slug; the field is the spec's.
	var installation struct {
		AppSlug string `json:"app_slug"`
	}
	_, installationErr := c.get(ctx, c.base()+"/installation/repositories", &installation)
	if installationErr == nil && installation.AppSlug != "" {
		return installation.AppSlug + "[bot]", nil, true
	}
	if installationErr == nil {
		installationErr = errNoAppSlug
	}
	return "", fmt.Errorf("read the token's login from /user: %w; from /installation/repositories: %w",
		userErr, installationErr), answered(installationErr)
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
		errors.As(err, &typeErr) || errors.Is(err, errNoAppSlug)
}
