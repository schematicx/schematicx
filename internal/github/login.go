package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Login returns the login of the token's account, read from GraphQL's viewer: the user's login for a personal token,
// "<app>[bot]" for an App installation token. When GitHub answers with GraphQL errors or no login, the login is
// unknown: "" with the error. A read that names a login is kept until a call answers 401; any other is tried again on
// the next call, so a refusal or an outage that has passed does not leave the login unknown.
func (c *Client) Login(ctx context.Context) (string, error) {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	c.cacheMu.Lock()
	if c.loginRead {
		login := c.login
		c.cacheMu.Unlock()
		return login, nil
	}
	generation := c.loginGeneration
	c.cacheMu.Unlock()

	login, err := c.readLogin(ctx)
	c.cacheMu.Lock()
	if err == nil && generation == c.loginGeneration {
		c.loginRead, c.login = true, login
	}
	c.cacheMu.Unlock()
	return login, err
}

// readLogin reads the token's login.
func (c *Client) readLogin(ctx context.Context) (string, error) {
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
		return "", fmt.Errorf("read the token's login: %w", err)
	}
	if len(wire.Errors) > 0 {
		messages := make([]string, 0, len(wire.Errors))
		for _, e := range wire.Errors {
			messages = append(messages, e.Message)
		}
		return "", fmt.Errorf("read the token's login: GraphQL: %s", strings.Join(messages, "; "))
	}
	if wire.Data.Viewer.Login == "" {
		return "", errors.New("read the token's login: the viewer answer names no login")
	}
	return wire.Data.Viewer.Login, nil
}

// forgetLogin drops the kept login, so the next Login reads it again.
func (c *Client) forgetLogin() {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	c.loginRead, c.login = false, ""
	c.loginGeneration++
}
