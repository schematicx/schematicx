package mcpauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

// Access is what a sign-in to an MCP server gives: the tokens, and the client and token endpoint that renew them.
type Access struct {
	AccessToken   string    `json:"access_token"`
	RefreshToken  string    `json:"refresh_token,omitempty"`
	Expiry        time.Time `json:"expiry,omitzero"`
	ClientID      string    `json:"client_id"`
	ClientSecret  string    `json:"client_secret,omitempty"`
	TokenEndpoint string    `json:"token_endpoint"`
	// Resource is the MCP server the access is for, sent again when it is renewed.
	Resource string `json:"resource,omitempty"`
}

// String names the client only, so printing access in a log or an error shows no secret.
func (a Access) String() string {
	return fmt.Sprintf("mcpauth.Access{client %q, token endpoint %q, expiry %s}", a.ClientID, a.TokenEndpoint,
		a.Expiry.Format(time.RFC3339))
}

// ErrNotSignedIn is the error of a server that has no stored access; it is also fs.ErrNotExist.
var ErrNotSignedIn = fmt.Errorf("not signed in: %w", fs.ErrNotExist)

// Store keeps each server's access as one file in a folder of the home only its owner opens.
type Store struct {
	dir string
}

// NewStore is the store of home, in home/mcp-access.
func NewStore(home string) Store {
	return Store{dir: filepath.Join(home, "mcp-access")}
}

var serverName = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

func (s Store) path(server string) (string, error) {
	if !serverName.MatchString(server) {
		return "", fmt.Errorf("mcp server %q: a name holds only letters, digits and hyphens", server)
	}
	return filepath.Join(s.dir, server+".json"), nil
}

// Save stores a as server's access, replacing any earlier one; the file is 0600 in a 0700 folder, and is replaced
// whole, so it never holds part of an access. It waits for a renewal of the server's access under way.
func (s Store) Save(server string, a Access) error {
	return s.locked(server, func() error { return s.save(server, a) })
}

// locked runs fn holding the lock of server's access, a file beside it, so that across processes one renewal or save
// of it runs at a time.
func (s Store) locked(server string, fn func() error) error {
	path, err := s.path(server)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("lock the access of mcp server %s: %w", server, err)
	}
	if err := os.Chmod(s.dir, 0o700); err != nil { //nolint:gosec // a folder needs x to be opened; 0700 is owner only
		return fmt.Errorf("lock the access of mcp server %s: %w", server, err)
	}
	lockPath := filepath.Join(s.dir, "."+filepath.Base(path)+".lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the store's folder and a checked name
	if err != nil {
		return fmt.Errorf("lock the access of mcp server %s: %w", server, err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock the access of mcp server %s: %w", server, err)
	}
	return fn()
}

// save is Save for a caller holding the lock.
func (s Store) save(server string, a Access) error {
	path, err := s.path(server)
	if err != nil {
		return err
	}
	data, err := json.Marshal(a) //nolint:gosec // the access goes only to its own 0600 file, which is the point
	if err != nil {
		return fmt.Errorf("save the access of mcp server %s: encode: %w", server, err)
	}
	if err := writeAtomically(path, data, 0o600); err != nil {
		return fmt.Errorf("save the access of mcp server %s: %w", server, err)
	}
	return nil
}

// Load reads server's access, or an error that is ErrNotSignedIn when it has none.
func (s Store) Load(server string) (Access, error) {
	path, err := s.path(server)
	if err != nil {
		return Access{}, err
	}
	data, err := os.ReadFile(path) //nolint:gosec // the path is the store's folder and a checked server name
	if errors.Is(err, fs.ErrNotExist) {
		return Access{}, fmt.Errorf("mcp server %s: %w; run `schematicx mcp connect %s`", server, ErrNotSignedIn, server)
	}
	if err != nil {
		return Access{}, fmt.Errorf("read the access of mcp server %s: %w", server, err)
	}
	var a Access
	if err := json.Unmarshal(data, &a); err != nil {
		// Without the cause, which may quote the file's content.
		return Access{}, fmt.Errorf("read the access of mcp server %s: the file is not access JSON", server)
	}
	return a, nil
}

// Source is the access of one server as mcpclient asks for it.
type Source struct {
	store  Store
	server string
	client *http.Client
}

// Source gives server's access token, read from its file each time, so access stored later is used.
func (s Store) Source(server string) Source {
	return Source{
		store: s, server: server, client: &http.Client{CheckRedirect: refuseRedirect, Timeout: 30 * time.Second},
	}
}

// Token is the server's stored access token, renewed first when it is past its expiry.
func (s Source) Token(ctx context.Context) (string, error) {
	a, err := s.store.Load(s.server)
	if err != nil {
		return "", err
	}
	if a.AccessToken == "" {
		return "", fmt.Errorf("mcp server %s: the stored access has no token", s.server)
	}
	if a.expired(time.Now()) {
		return s.Renew(ctx, a.AccessToken)
	}
	return a.AccessToken, nil
}

// Renew swaps the stored refresh token for new access at the token endpoint and stores it, when the stored access is
// still refused, the token the server refused, or is past its expiry. Otherwise another renewal, maybe of another
// process, came first, and its access is given. One renewal or save of a server's access runs at a time.
func (s Source) Renew(ctx context.Context, refused string) (string, error) {
	var token string
	err := s.store.locked(s.server, func() error {
		a, err := s.store.Load(s.server)
		if err != nil {
			return err
		}
		if a.AccessToken != "" && a.AccessToken != refused && !a.expired(time.Now()) {
			token = a.AccessToken
			return nil
		}
		renewed, err := s.refresh(ctx, a)
		if err != nil {
			return fmt.Errorf("mcp server %s: renew its access: %w", s.server, err)
		}
		if err := s.store.save(s.server, renewed); err != nil {
			return err
		}
		token = renewed.AccessToken
		return nil
	})
	return token, err
}

func (s Source) refresh(ctx context.Context, a Access) (Access, error) {
	if a.RefreshToken == "" {
		return Access{}, errors.New("the stored access has no refresh token")
	}
	if _, err := checkURL("the token endpoint", a.TokenEndpoint); err != nil {
		return Access{}, err
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.RefreshToken}, "client_id": {a.ClientID}}
	if a.Resource != "" {
		form.Set("resource", a.Resource)
	}
	return requestAccess(ctx, s.client, form, "the refresh token", a)
}

func (a Access) expired(now time.Time) bool {
	return !a.Expiry.IsZero() && !now.Before(a.Expiry)
}

// writeAtomically puts data at path with the permissions perm by renaming a temporary file beside it into place.
func writeAtomically(path string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		return errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}
	if err := writeAndClose(tmp, data); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}

// writeAndClose syncs before closing so a crash after the rename cannot leave an empty file at the final path.
func writeAndClose(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Close())
	}
	return f.Close()
}
