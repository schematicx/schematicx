package gateway

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi" //nolint:gosec // httpoxy is fixed since Go 1.6.3, which drops the Proxy header
	"os"
	"slices"
	"strconv"
	"strings"
)

// RunHeader carries the id of the run a push hands commits in for, and RunKeyHeader its RunKey; RunAuthorization
// carries both in one Authorization header instead. Beside the engine's key, RunHeader names the run a call of the API
// is made in the name of.
const (
	RunHeader    = "Schematicx-Run"
	RunKeyHeader = "Schematicx-Run-Key"
)

// requestSlack is what a push's request may hold beyond the pack: the command list, read into memory, up to this size.
const requestSlack = 1 << 20

// handler serves git's smart HTTP protocol for the copies under /<owner>/<repo>.git/ of the repos Config.URL names a
// place for, answering 404 for any other without reaching GitHub. It serves only a request whose caller
// Server.ServeHTTP let in: a run whose live grant (GrantRun) is for the repo, or for a fetch the runner itself or
// a live read grant (GrantRead) for the repo; any other is answered 403, or 428 for a run the gateway holds no grant for
// and knows of no end of, before anything reaches GitHub. A fetch first brings the copy up to date from GitHub and is
// answered 503 when GitHub cannot be reached. A push may only create or move refs under refs/runs/<run id>/; anything
// else is answered 403.
func (g *Copies) handler() http.Handler {
	return http.HandlerFunc(g.serve)
}

func (g *Copies) serve(w http.ResponseWriter, r *http.Request) {
	repo, rest, ok := splitPath(r.URL.Path)
	if !ok || g.url(repo) == "" {
		http.NotFound(w, r)
		return
	}
	path, err := g.copyPath(repo)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	service := r.URL.Query().Get("service")
	switch {
	case rest == "info/refs" && r.Method == http.MethodGet && service == "git-upload-pack":
		if _, refusal, status := g.access(r, repo, "fetch"); refusal != "" {
			http.Error(w, refusal, status)
			return
		}
		if err := g.Update(r.Context(), repo); err != nil {
			g.fail(w, err)
			return
		}
	case rest == "git-upload-pack" && r.Method == http.MethodPost:
		if _, refusal, status := g.access(r, repo, "fetch"); refusal != "" {
			http.Error(w, refusal, status)
			return
		}
		if !exists(path) {
			http.NotFound(w, r)
			return
		}
		spooled, ok := g.spool(w, r, r.Body, g.maxPushSize)
		if !ok {
			return
		}
		defer func() { _ = spooled.Close() }()
	case rest == "info/refs" && r.Method == http.MethodGet && service == "git-receive-pack":
		if _, refusal, status := g.access(r, repo, "push"); refusal != "" {
			http.Error(w, refusal, status)
			return
		}
		if err := g.ensure(r.Context(), repo); err != nil {
			g.fail(w, err)
			return
		}
	case rest == "git-receive-pack" && r.Method == http.MethodPost:
		runID, refusal, status := g.access(r, repo, "push")
		if refusal != "" {
			http.Error(w, refusal, status)
			return
		}
		if !exists(path) {
			http.NotFound(w, r)
			return
		}
		if enc := r.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
			http.Error(w, "a push's request must not be encoded", http.StatusUnsupportedMediaType)
			return
		}
		body, err := checkCommands(r.Body, RunPlace(runID))
		if errors.Is(err, errCommandsTooLarge) {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		spooled, ok := g.spool(w, r, body, g.maxPushSize+requestSlack)
		if !ok {
			return
		}
		defer func() { _ = spooled.Close() }()
	default:
		http.NotFound(w, r)
		return
	}
	r.Header.Del(RunHeader)
	r.Header.Del(RunKeyHeader)
	r.Header.Del("Authorization")
	g.backend().ServeHTTP(w, r)
}

// spool keeps up to limit bytes of body in a file that becomes r's body, with its length set, since net/http/cgi
// refuses the chunked bodies git sends for large requests. The caller closes the file once the request is served; when
// spool fails it has closed it and answered the request.
func (g *Copies) spool(w http.ResponseWriter, r *http.Request, body io.Reader, limit int64) (*os.File, bool) {
	f, err := os.CreateTemp(g.making, "request-*")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return nil, false
	}
	_ = os.Remove(f.Name())
	n, err := io.Copy(f, io.LimitReader(body, limit+1))
	if err == nil && n > limit {
		_ = f.Close()
		http.Error(w, fmt.Sprintf("the request is larger than %d bytes", limit), http.StatusRequestEntityTooLarge)
		return nil, false
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return nil, false
	}
	r.Body = f
	r.ContentLength = n
	r.TransferEncoding = nil
	return f, true
}

func (g *Copies) backend() *cgi.Handler {
	return &cgi.Handler{
		Path: g.gitPath,
		Args: append(g.hardening(), "http-backend"),
		Env: []string{
			"GIT_PROJECT_ROOT=" + g.dir,
			"GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=" + os.DevNull,
		},
	}
}

func (g *Copies) fail(w http.ResponseWriter, err error) {
	var unreachable *UnreachableError
	var noAccess *NoAccessError
	switch {
	case errors.As(err, &unreachable):
		w.Header().Set("Retry-After", "10")
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.As(err, &noAccess):
		http.Error(w, err.Error(), http.StatusBadGateway)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// access is the run that sent r, and why it may not do action ("fetch" or "push") on repo with the status to answer,
// "" when it may: the run's grant must be live and for repo. A run the gateway holds no grant for and knows of no end
// of is answered 428, which git reports apart from a refusal, so its grant can be sent again. The runner may fetch, as
// run 0.
func (g *Copies) access(r *http.Request, repo, action string) (runID int64, refusal string, status int) {
	runID, refusal, status = g.checkAccess(r, repo, action)
	if refusal != "" {
		c, _ := callerOfContext(r)
		g.logger.Warn("gateway refused a git "+action, "run", c.runID, "repo", repo, "reason", refusal)
	}
	return runID, refusal, status
}

func (g *Copies) checkAccess(r *http.Request, repo, action string) (runID int64, refusal string, status int) {
	c, ok := callerOfContext(r)
	switch {
	case ok && c.who == byRunner && action == "fetch":
		return 0, "", 0
	case ok && c.who == byReader:
		if refusal := g.readRefusal(c.readID, repo, action); refusal != "" {
			return 0, refusal, http.StatusForbidden
		}
		return 0, "", 0
	case !ok || c.who != byRunGit:
		return 0, "a " + action + " needs a run's id and key", http.StatusForbidden
	}
	// A run's git cannot send its grant again, so its first fetch after a restart waits for the engine's renewal.
	g.grants.awaitRestored(r.Context(), c.runID, g.restoredWait)
	if g.grants.unknown(c.runID) {
		return 0, fmt.Sprintf("the gateway holds no grant for run %d and knows of no end of it", c.runID),
			http.StatusPreconditionRequired
	}
	grant, ok := g.grants.live(c.runID)
	if !ok {
		return 0, fmt.Sprintf("run %d has ended or reached its time limit, so its key is refused", c.runID),
			http.StatusForbidden
	}
	if grant.Repo == "" {
		if refusal := readOnlyRefusal(c.runID, grant.ReadRepos, repo, action); refusal != "" {
			return 0, refusal, http.StatusForbidden
		}
		return c.runID, "", 0
	}
	if !strings.EqualFold(grant.Repo, repo) {
		return 0, fmt.Sprintf("run %d may reach %s alone, not %s", c.runID, grant.Repo, repo), http.StatusForbidden
	}
	return c.runID, "", 0
}

// readOnlyRefusal is why run runID, whose work item has no repo yet, may not do action on repo, "" when it may: it may
// fetch each of readRepos and hand in to none.
func readOnlyRefusal(runID int64, readRepos []string, repo, action string) string {
	if action != "fetch" {
		return fmt.Sprintf("run %d's work item has no repo yet, so it may hand in to none, not %s", runID, repo)
	}
	if !slices.ContainsFunc(readRepos, func(r string) bool { return strings.EqualFold(r, repo) }) {
		return fmt.Sprintf("run %d's work item has no repo yet, and %s is none of the repos it may read", runID, repo)
	}
	return ""
}

// splitPath splits /<owner>/<repo>.git/<rest> into "owner/repo" and rest.
func splitPath(p string) (repo, rest string, ok bool) {
	parts := strings.SplitN(strings.TrimPrefix(p, "/"), "/", 3)
	if len(parts) != 3 {
		return "", "", false
	}
	name, ok := strings.CutSuffix(parts[1], ".git")
	if !ok {
		return "", "", false
	}
	return parts[0] + "/" + name, parts[2], true
}

func exists(path string) bool {
	_, err := os.Stat(path) //nolint:gosec // copyPath checked the owner and repo names, so path stays under the home folder
	return err == nil
}

var errCommandsTooLarge = fmt.Errorf("the push's command list is larger than %d bytes", requestSlack)

// checkCommands reads a receive-pack request's command list, up to requestSlack bytes of body, and refuses it unless
// every command creates or moves a ref under place. It returns the whole request, the part it read included.
func checkCommands(body io.Reader, place string) (io.Reader, error) {
	var read bytes.Buffer
	limited := &io.LimitedReader{R: body, N: requestSlack}
	in := bufio.NewReader(io.TeeReader(limited, &read))
	commands := 0
	for {
		line, flush, err := readPacket(in)
		if err != nil && limited.N <= 0 {
			return nil, errCommandsTooLarge
		}
		if err != nil {
			return nil, fmt.Errorf("read the push's commands: %w", err)
		}
		if flush {
			break
		}
		if commands == 0 && strings.HasPrefix(line, "shallow ") {
			continue
		}
		if err := checkCommand(line, place); err != nil {
			return nil, err
		}
		commands++
	}
	// The bufio.Reader may have read beyond the flush; the tee holds all it took from body.
	return io.MultiReader(&read, body), nil
}

func checkCommand(line, place string) error {
	line, _, _ = strings.Cut(line, "\x00")
	fields := strings.Fields(line)
	if len(fields) != 3 {
		return fmt.Errorf("%q is not a push command", line)
	}
	newID, ref := fields[1], fields[2]
	if strings.Trim(newID, "0") == "" {
		return fmt.Errorf("deleting %s is not allowed", ref)
	}
	if rest, ok := strings.CutPrefix(ref, place); !ok || rest == "" {
		return fmt.Errorf("pushing to %s is not allowed; only refs under %s are", ref, place)
	}
	return nil
}

// readPacket reads one pkt-line: its payload without the trailing newline, or flush for a flush-pkt.
func readPacket(in *bufio.Reader) (line string, flush bool, err error) {
	var size [4]byte
	if _, err := io.ReadFull(in, size[:]); err != nil {
		return "", false, err
	}
	n, err := strconv.ParseUint(string(size[:]), 16, 16)
	if err != nil {
		return "", false, fmt.Errorf("bad pkt-line length %q", size)
	}
	if n == 0 {
		return "", true, nil
	}
	if n < 5 {
		return "", false, fmt.Errorf("unexpected pkt-line length %d", n)
	}
	payload := make([]byte, n-4)
	if _, err := io.ReadFull(in, payload); err != nil {
		return "", false, err
	}
	return strings.TrimSuffix(string(payload), "\n"), false, nil
}
