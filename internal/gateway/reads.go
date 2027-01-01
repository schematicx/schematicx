package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// readUserPrefix starts the user name of a read grant's Authorization, which no run's id or runnerUser can.
const readUserPrefix = "read-"

// readGrant lets its key fetch one repo until a time.
type readGrant struct {
	repo  string
	until time.Time
	key   string
}

// readGrants are the read grants that are not runs', by id. They are kept in memory only, so a gateway that starts
// again holds none and their keys are refused.
type readGrants struct {
	mu   sync.Mutex
	byID map[string]readGrant
}

func newReadGrants() *readGrants {
	return &readGrants{byID: map[string]readGrant{}}
}

func randomRead() (id, key string, err error) {
	idBytes, keyBytes := make([]byte, 16), make([]byte, secretSize)
	if _, err := rand.Read(idBytes); err != nil {
		return "", "", err
	}
	if _, err := rand.Read(keyBytes); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(idBytes), hex.EncodeToString(keyBytes), nil
}

// GrantRead lets a key fetch repo, and nothing else, until EndRead with the answered id or until lifetime has passed on
// the gateway's own clock; a lifetime that is not positive is an error. It answers the id and the Authorization header's
// value of the key. The grant is held in memory only: a gateway that starts again refuses its key.
func (g *Copies) GrantRead(_ context.Context, repo string, lifetime time.Duration,
) (id, authorization string, err error) {
	if _, err := g.copyPath(repo); err != nil {
		return "", "", fmt.Errorf("grant a read of %s: %w", repo, err)
	}
	if lifetime <= 0 {
		return "", "", fmt.Errorf("grant a read of %s: its lifetime %v is not positive", repo, lifetime)
	}
	id, key, err := randomRead()
	if err != nil {
		return "", "", fmt.Errorf("grant a read of %s: make its key: %w", repo, err)
	}
	now := g.grants.now()
	g.reads.mu.Lock()
	for held, grant := range g.reads.byID {
		if !now.Before(grant.until) {
			delete(g.reads.byID, held)
		}
	}
	g.reads.byID[id] = readGrant{repo: repo, until: now.Add(lifetime), key: key}
	g.reads.mu.Unlock()
	return id, "Basic " + base64.StdEncoding.EncodeToString([]byte(readUserPrefix+id+":"+key)), nil
}

// EndRead ends the read grant id, so its key fetches nothing more; an id the gateway holds no grant of is left as it is.
func (g *Copies) EndRead(_ context.Context, id string) error {
	g.reads.mu.Lock()
	delete(g.reads.byID, id)
	g.reads.mu.Unlock()
	return nil
}

// readCaller is the id of the read grant whose key a Basic user and password are, or false when they are not one.
func (g *Copies) readCaller(user, password string) (string, bool) {
	id, ok := strings.CutPrefix(user, readUserPrefix)
	if !ok {
		return "", false
	}
	g.reads.mu.Lock()
	grant, held := g.reads.byID[id]
	g.reads.mu.Unlock()
	if !held || !hmac.Equal([]byte(password), []byte(grant.key)) {
		return "", false
	}
	return id, true
}

// readRefusal is why read grant id may not do action on repo, "" when it may: fetch its own repo while it is live.
func (g *Copies) readRefusal(id, repo, action string) string {
	g.reads.mu.Lock()
	grant, held := g.reads.byID[id]
	g.reads.mu.Unlock()
	switch {
	case action != "fetch":
		return "a read key may fetch alone, not " + action
	case !held:
		return "the read key has ended"
	case !strings.EqualFold(grant.repo, repo):
		return fmt.Sprintf("the read key may fetch %s alone, not %s", grant.repo, repo)
	case !g.grants.now().Before(grant.until):
		return "the read key has reached its time limit"
	}
	return ""
}
