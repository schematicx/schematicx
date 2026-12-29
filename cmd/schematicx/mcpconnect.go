package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/mcpauth"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// signInLifetime is how long a sign-in waits for the browser to come back.
var signInLifetime = 10 * time.Minute

// signInPollEvery is how often mcp connect looks for the code the browser brought back to the engine.
var signInPollEvery = 500 * time.Millisecond

// exchangeTimeout limits swapping the code for access once it came.
const exchangeTimeout = 30 * time.Second

// mcpConnect signs in to the MCP server name of the home's config.yaml through the browser, until SIGINT or SIGTERM.
func mcpConnect(name, flagHome string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return connectServer(ctx, name, flagHome, stdout, stderr)
}

// connectServer prints the authorize address of a sign-in to server name and waits until the browser has brought its
// code back to the engine's callback, then swaps the code for access and stores it in the home, replacing any earlier
// access. It returns 1, storing nothing, when the server is not one at a URL without token_env, the sign-in runs out
// or is refused, or ctx ends.
func connectServer(ctx context.Context, name, flagHome string, stdout, stderr io.Writer) int {
	configPath, cfg, err := loadHomeConfig(flagHome)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	home := filepath.Dir(configPath)
	server, ok := cfg.MCPServers[name]
	switch {
	case !ok:
		fmt.Fprintf(stderr, "mcp server %s is not in mcp_servers of %s; add it with `schematicx mcp add` first\n",
			name, configPath)
		return 1
	case server.URL == "":
		fmt.Fprintf(stderr, "mcp server %s is reached by a program; only a server at a url is signed in to\n", name)
		return 1
	case server.TokenEnv != "":
		fmt.Fprintf(stderr, "mcp server %s sends the token of token_env %s; take token_env out to sign in instead\n",
			name, server.TokenEnv)
		return 1
	}
	store := mcpauth.NewStore(home)
	// A missing or unreadable earlier access, or one of another address, only means a new client registers.
	prior, _ := store.LoadFor(name, server.URL)
	redirect := "http://" + callbackHost(cfg.Listen) + "/mcp-sign-in/callback"
	signIn, err := mcpauth.Start(ctx, mcpauth.Request{URL: server.URL, RedirectURI: redirect, Prior: prior})
	if err != nil {
		fmt.Fprintf(stderr, "could not sign in to mcp server %s: %v\n", name, err)
		return 1
	}
	code, err := waitForCode(ctx, home, name, signIn.State(), signIn.AuthorizeURL(), stdout)
	if err != nil {
		fmt.Fprintf(stderr, "could not sign in to mcp server %s: %v\n", name, err)
		return 1
	}
	exchangeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), exchangeTimeout)
	defer cancel()
	got, err := signIn.Exchange(exchangeCtx, code)
	if err != nil {
		fmt.Fprintf(stderr, "could not sign in to mcp server %s: %v\n", name, err)
		return 1
	}
	if err := store.Save(name, got); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "mcp server %s is signed in; stations using it act as the account you signed in with\n", name)
	return 0
}

// waitForCode stores a pending sign-in for state in the home's database, prints authorizeURL and takes the code once
// the engine's callback kept it, failing when the callback kept a refusal instead. It removes the pending sign-in when
// it gives up.
func waitForCode(ctx context.Context, home, name, state, authorizeURL string, stdout io.Writer) (string, error) {
	db, err := sqlite.Open(ctx, filepath.Join(home, "schematicx.db"))
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	hash := access.Hash(state)
	expires := time.Now().Add(signInLifetime)
	if err := db.AddMCPSignIn(ctx, hash, name, expires); err != nil {
		return "", err
	}
	fmt.Fprintf(stdout, "Open this address in a browser and sign in to mcp server %s:\n\n%s\n\n", name, authorizeURL)
	fmt.Fprintf(stdout, "Waiting until %s for the browser to come back to the running engine...\n",
		expires.Format(time.Kitchen))
	waitCtx, cancel := context.WithDeadline(ctx, expires)
	defer cancel()
	ticker := time.NewTicker(signInPollEvery)
	defer ticker.Stop()
	for {
		answer, taken, err := db.TakeMCPSignInAnswer(waitCtx, hash)
		if err == nil && taken && answer.Refusal != "" {
			return "", fmt.Errorf("the sign-in was not given in the browser (%s)", answer.Refusal)
		}
		if err == nil && taken {
			return answer.Code, nil
		}
		if err == nil {
			select {
			case <-waitCtx.Done():
			case <-ticker.C:
				continue
			}
		}
		if dropErr := db.DeleteMCPSignIn(context.WithoutCancel(ctx), hash); dropErr != nil {
			return "", dropErr
		}
		switch {
		case ctx.Err() != nil:
			return "", fmt.Errorf("stopped before the browser came back: %w", ctx.Err())
		case waitCtx.Err() != nil:
			return "", fmt.Errorf("the sign-in ran out after %s without the browser coming back", signInLifetime)
		}
		return "", err
	}
}

// callbackHost is the engine's listen address as a browser on this machine reaches it: a wildcard host (empty,
// 0.0.0.0 or ::) becomes 127.0.0.1, as for the engine's own MCP endpoint.
func callbackHost(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return listen
}
