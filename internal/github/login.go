package github

import (
	"context"
	"fmt"
)

// Login returns the login of the token's account, from GET /user; once read, it is kept and GitHub is not asked again.
func (c *Client) Login(ctx context.Context) (string, error) {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	if c.login != "" {
		return c.login, nil
	}
	var user struct {
		Login string `json:"login"`
	}
	if _, err := c.get(ctx, c.base()+"/user", &user); err != nil {
		return "", fmt.Errorf("read the token's login: %w", err)
	}
	c.login = user.Login
	return user.Login, nil
}
