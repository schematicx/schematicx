package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

var mockPNG = []byte("\x89PNG mock of the save button")

const overLimit = 10<<20 + 1

// newDesignHost is a fake design host serving mock.png, big.png of 10 MB and 1 byte with its length, and stream.png of
// the same size without one.
func newDesignHost(t *testing.T) *httptest.Server {
	t.Helper()
	big := bytes.Repeat([]byte("x"), overLimit)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/mock.png":
			_, _ = w.Write(mockPNG)
		case "/files/big.png":
			w.Header().Set("Content-Length", strconv.Itoa(len(big)))
			_, _ = w.Write(big)
		case "/files/stream.png":
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("flush stream.png: %v", err)
				return
			}
			_, _ = w.Write(big)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func designLine(rawURL string, data []byte) string {
	return "Design: " + rawURL + " sha256:" + sha256Hex(data)
}

type designRun struct {
	answer toolAnswer
	// status is the worktree's `git status --porcelain` after the call.
	status string
	// files are the design folder's files after the call, hidden ones included.
	files map[string][]byte
	run   *factory.Run
}

// fetchDesignRun runs G-1 with body at a station that lists fetch_design, with the engine set by setup, and a claude
// that calls fetch_design with args, notes what the worktree then holds and calls finish.
func fetchDesignRun(t *testing.T, body, args string, setup func(*engine.Engine)) designRun {
	t.Helper()
	return runFetchDesign(t, fetchDesignFixture(t, body, setup), args)
}

// fetchDesignFixture is a fixture of G-1 with body at a station that lists fetch_design, with the engine set by setup.
func fetchDesignFixture(t *testing.T, body string, setup func(*engine.Engine)) fixture {
	t.Helper()
	f := newFixtureWithBody(t, "", body)
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "fetch_design"})
	setup(f.engine)
	return f
}

// runFetchDesign runs f's G-1 with a claude that calls fetch_design with args, notes what the worktree then holds and
// calls finish.
func runFetchDesign(t *testing.T, f fixture, args string) designRun {
	t.Helper()
	out := t.TempDir()
	fakeClaude(t, f.engine, `tool fetch_design '`+args+`' '`+out+`/answer'
git status --porcelain > '`+out+`/status'
mkdir '`+out+`/design'
if [ -d design ]; then cp -R design/. '`+out+`/design/'; fi`)

	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	status, err := os.ReadFile(filepath.Join(out, "status"))
	if err != nil {
		t.Fatalf("the fake claude noted no git status: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(out, "design"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(out, "design", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = data
	}
	return designRun{
		answer: readToolAnswer(t, filepath.Join(out, "answer")), status: string(status), files: files,
		run: detail(t, f.store).Run,
	}
}

// serving makes the engine download from server, with its host the only design host.
func serving(server *httptest.Server) func(*engine.Engine) {
	return func(r *engine.Engine) {
		r.DesignClient = server.Client()
		r.DesignHosts = []string{hostOf(server)}
	}
}

func hostOf(server *httptest.Server) string {
	u, err := url.Parse(server.URL)
	if err != nil {
		panic(err)
	}
	return u.Hostname()
}

func TestFetchDesign_WritesAFileFromAListedHostWithTheRightHashIntoTheGitIgnoredDesignFolder(t *testing.T) {
	t.Parallel()

	// Given an issue naming mock.png on a listed host with its sha256
	server := newDesignHost(t)
	body := "Label the save button.\n\n" + designLine(server.URL+"/files/mock.png", mockPNG) + "\n"

	// When the agent calls fetch_design
	got := fetchDesignRun(t, body, "{}", serving(server))

	// Then design/mock.png holds the file, git status shows nothing, and the answer names the file written
	if diff := cmp.Diff(map[string][]byte{"mock.png": mockPNG}, got.files); diff != "" {
		t.Errorf("design folder (-want +got):\n%s", diff)
	}
	if got.status != "" {
		t.Errorf("git status = %q, want nothing", got.status)
	}
	if text := got.answer.Content[0].Text; got.answer.IsError || text != "wrote design/mock.png" {
		t.Errorf("answer = %q (isError %v), want wrote design/mock.png", text, got.answer.IsError)
	}
	if got.run == nil || got.run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", got.run)
	}
}

func TestFetchDesign_SavesTheFileWhileTheTurnHoldsTheRunnersOnlyPlace(t *testing.T) {
	t.Parallel()

	// Given an issue naming mock.png on a listed host with its sha256, and a runner of one place
	server := newDesignHost(t)
	f := fetchDesignFixture(t, designLine(server.URL+"/files/mock.png", mockPNG)+"\n", serving(server))
	f.setPlaces(t, 1)

	// When the agent, in the only place, calls fetch_design
	got := runFetchDesign(t, f, "{}")

	// Then the answer names the file written and design/mock.png holds it
	if text := got.answer.Content[0].Text; got.answer.IsError || text != "wrote design/mock.png" {
		t.Errorf("answer = %q (isError %v), want wrote design/mock.png", text, got.answer.IsError)
	}
	if diff := cmp.Diff(map[string][]byte{"mock.png": mockPNG}, got.files); diff != "" {
		t.Errorf("design folder (-want +got):\n%s", diff)
	}
}

func TestFetchDesign_WritesAFileNamedOnALineEndingInCRLF(t *testing.T) {
	t.Parallel()

	// Given an issue body with Windows line endings naming mock.png on a listed host with its sha256
	server := newDesignHost(t)
	body := "Label the save button.\r\n\r\n" + designLine(server.URL+"/files/mock.png", mockPNG) + "\r\n"

	// When the agent calls fetch_design
	got := fetchDesignRun(t, body, "{}", serving(server))

	// Then design/mock.png holds the file
	if diff := cmp.Diff(map[string][]byte{"mock.png": mockPNG}, got.files); diff != "" {
		t.Errorf("design folder (-want +got):\n%s", diff)
	}
}

func TestFetchDesign_WritesNothingForARefusedFileAndNamesTheReason(t *testing.T) {
	t.Parallel()

	server := newDesignHost(t)
	tests := []struct {
		name   string
		line   string
		hosts  []string
		reason string
	}{{
		name:   "wrong hash",
		line:   designLine(server.URL+"/files/mock.png", []byte("another file")),
		reason: "the sha256 is " + sha256Hex(mockPNG),
	}, {
		name:   "host not in design_hosts",
		line:   designLine(server.URL+"/files/mock.png", mockPNG),
		hosts:  []string{"figma.example.com"},
		reason: "the host " + hostOf(server) + " is not in design_hosts",
	}, {
		name:   "http URL",
		line:   designLine("http://"+strings.TrimPrefix(server.URL, "https://")+"/files/mock.png", mockPNG),
		reason: "only https URLs are fetched",
	}, {
		name:   "over 10 MB with its length",
		line:   designLine(server.URL+"/files/big.png", bytes.Repeat([]byte("x"), overLimit)),
		reason: "the file is over 10 MB",
	}, {
		name:   "over 10 MB without a length",
		line:   designLine(server.URL+"/files/stream.png", bytes.Repeat([]byte("x"), overLimit)),
		reason: "the file is over 10 MB",
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given an issue naming one file the fetch refuses
			setup := func(r *engine.Engine) {
				serving(server)(r)
				if tt.hosts != nil {
					r.DesignHosts = tt.hosts
				}
			}

			// When the agent calls fetch_design
			got := fetchDesignRun(t, tt.line+"\n", "{}", setup)

			// Then the design folder is empty, and the answer is an error naming the reason
			if len(got.files) != 0 {
				t.Errorf("design folder holds %v, want nothing", slices.Collect(maps.Keys(got.files)))
			}
			if text := got.answer.Content[0].Text; !got.answer.IsError || !strings.Contains(text, tt.reason) {
				t.Errorf("answer = %q (isError %v), want an error naming %q", text, got.answer.IsError, tt.reason)
			}
		})
	}
}

func TestFetchDesign_WritesTheGoodFileAndListsTheSkippedOneWithoutAnError(t *testing.T) {
	t.Parallel()

	// Given an issue naming mock.png with its sha256 and missing.png that the host does not have
	server := newDesignHost(t)
	body := designLine(server.URL+"/files/mock.png", mockPNG) + "\n" +
		designLine(server.URL+"/files/missing.png", mockPNG) + "\n"

	// When the agent calls fetch_design
	got := fetchDesignRun(t, body, "{}", serving(server))

	// Then mock.png is written, and the answer, not an error, lists it and the skipped file with its reason
	if diff := cmp.Diff(map[string][]byte{"mock.png": mockPNG}, got.files); diff != "" {
		t.Errorf("design folder (-want +got):\n%s", diff)
	}
	want := "wrote design/mock.png\nskipped " + server.URL + "/files/missing.png: the host answered 404 Not Found"
	if text := got.answer.Content[0].Text; got.answer.IsError || text != want {
		t.Errorf("answer = %q (isError %v), want %q", text, got.answer.IsError, want)
	}
}

func TestFetchDesign_MatchesTheDesignHostCaseInsensitively(t *testing.T) {
	t.Parallel()

	// Given a design host example.com, listed as EXAMPLE.com, and an issue naming mock.png on it
	server := newDesignHost(t)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	client := server.Client()
	base, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("client transport is %T, want *http.Transport", client.Transport)
	}
	transport := base.Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	client.Transport = transport
	body := designLine("https://example.com:"+port+"/files/mock.png", mockPNG)

	// When the agent calls fetch_design
	got := fetchDesignRun(t, body, "{}", func(r *engine.Engine) {
		r.DesignClient = client
		r.DesignHosts = []string{"EXAMPLE.com"}
	})

	// Then mock.png is written
	if diff := cmp.Diff(map[string][]byte{"mock.png": mockPNG}, got.files); diff != "" {
		t.Errorf("design folder (-want +got):\n%s; answer %q", diff, got.answer.Content[0].Text)
	}
}

func TestFetchDesign_RefusesArgumentsAndWritesNothing(t *testing.T) {
	t.Parallel()

	// Given an issue naming mock.png on a listed host with its sha256
	server := newDesignHost(t)
	body := designLine(server.URL+"/files/mock.png", mockPNG)

	// When the agent calls fetch_design with an argument
	got := fetchDesignRun(t, body, `{"url":"`+server.URL+`/files/mock.png"}`, serving(server))

	// Then the answer is an error saying it takes no arguments, and nothing is written
	if text := got.answer.Content[0].Text; !got.answer.IsError || text != "fetch_design takes no arguments." {
		t.Errorf("answer = %q (isError %v), want the refusal", text, got.answer.IsError)
	}
	if len(got.files) != 0 {
		t.Errorf("design folder holds %v, want nothing", slices.Collect(maps.Keys(got.files)))
	}
}

func TestRunOnce_GivesClaudeFetchDesignAsAnMCPToolWhenTheStationListsIt(t *testing.T) {
	t.Parallel()

	// Given a station that lists fetch_design, and a claude that records how it was run
	f := newFixture(t, "")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "fetch_design"})
	called := recordClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude may use fetch_design through the factory's MCP server, and the run is done
	tools := strings.Split(flagValue(t, called().args, "--allowedTools"), ",")
	want := []string{
		"Read", "Grep", "Glob", "Edit", "Bash", "mcp__schematicx__report", "mcp__schematicx__finish",
		"mcp__schematicx__fetch_design",
	}
	if diff := cmp.Diff(want, tools); diff != "" {
		t.Errorf("--allowedTools (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestFetchDesign_RefusesARedirectToPlainHTTPOrAnUnlistedHostWithoutRequestingIt(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write(mockPNG)
	}))
	t.Cleanup(elsewhere.Close)
	unlisted := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write(mockPNG)
	}))
	t.Cleanup(unlisted.Close)
	unlistedURL := "https://localhost:" + strings.TrimPrefix(unlisted.URL, "https://127.0.0.1:")
	tests := []struct {
		name   string
		target string
		reason string
	}{
		{"plain http", elsewhere.URL + "/mock.png", "a redirect was refused: only https URLs are fetched"},
		{"unlisted host", unlistedURL + "/mock.png", "a redirect was refused: the host localhost is not in design_hosts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a listed design host that redirects the file elsewhere
			listed := httptest.NewTLSServer(http.RedirectHandler(tt.target, http.StatusFound))
			t.Cleanup(listed.Close)
			hits.Store(0)

			// When the agent calls fetch_design for the listed host's URL
			got := fetchDesignRun(t, designLine(listed.URL+"/files/mock.png", mockPNG)+"\n", "{}", serving(listed))

			// Then nothing is written, the redirect's target got no request, and the answer names the refusal
			if len(got.files) != 0 {
				t.Errorf("design folder holds %v, want nothing", slices.Collect(maps.Keys(got.files)))
			}
			if n := hits.Load(); n != 0 {
				t.Errorf("the redirect's target got %d requests, want 0", n)
			}
			if text := got.answer.Content[0].Text; !got.answer.IsError || !strings.Contains(text, tt.reason) {
				t.Errorf("answer = %q (isError %v), want an error naming %q", text, got.answer.IsError, tt.reason)
			}
		})
	}
}
