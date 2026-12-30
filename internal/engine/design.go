package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// Recreates DesignFetcher and FactoryTools.fetchDesign of the old engine at 723c29a5.

// maxDesignBytes is the size of the largest design file fetch_design writes.
// maxDesignRedirects is how many redirects one design file may follow, each held to the same rules as its URL.
const maxDesignRedirects = 10

const maxDesignBytes = 10 << 20

var designLine = regexp.MustCompile(`(?m)^[ \t]*Design:[ \t]*(\S+)[ \t]+sha256:(\S*)[ \t]*\r?$`)

// designRef is one `Design: <url> sha256:<hex>` line of an issue body.
type designRef struct {
	url    string
	sha256 string
}

func designRefs(body string) []designRef {
	var refs []designRef
	for _, m := range designLine.FindAllStringSubmatch(body, -1) {
		refs = append(refs, designRef{url: m[1], sha256: strings.ToLower(m[2])})
	}
	return refs
}

// designSkip is a design file that was not written and why.
type designSkip struct {
	url    string
	reason string
}

// designFolders prepares a run's design folder and saves design files into it.
type designFolders interface {
	PrepareDesignFolder(ctx context.Context, ref string, spawnRunID int64) error
	SaveDesignFile(ctx context.Context, ref string, spawnRunID int64, name string, content []byte) error
}

// actionDesignFolders are the design folders of run runID's work item, reached through actions.
type actionDesignFolders struct {
	engine *Engine
	runID  int64
}

func (a actionDesignFolders) PrepareDesignFolder(ctx context.Context, ref string, spawnRunID int64) error {
	answer, err := a.engine.act(ctx, ref, a.runID, runner.ActionRequest{
		Kind: runner.ActionPrepareDesignFolder, Ref: ref, SpawnRunID: spawnRunID,
	})
	return failed(answer, err)
}

func (a actionDesignFolders) SaveDesignFile(ctx context.Context, ref string, spawnRunID int64, name string,
	content []byte,
) error {
	answer, err := a.engine.act(ctx, ref, a.runID, runner.ActionRequest{
		Kind: runner.ActionSaveDesignFile, Ref: ref, SpawnRunID: spawnRunID, Name: name, Content: content,
	})
	return failed(answer, err)
}

// designFetcher downloads the design files an issue names into the design folder of the run of ref and spawnRunID.
type designFetcher struct {
	client     *http.Client
	hosts      []string
	folders    designFolders
	ref        string
	spawnRunID int64
}

// fetchAll fetches every design file body names, answering the paths written, relative to the worktree, and the
// files skipped. A design folder that cannot be made or git-ignored skips them all.
func (f designFetcher) fetchAll(ctx context.Context, body string) (written []string, skipped []designSkip) {
	refs := designRefs(body)
	if len(refs) == 0 {
		return nil, nil
	}
	prepared := f.folders.PrepareDesignFolder(ctx, f.ref, f.spawnRunID)
	for _, ref := range refs {
		if prepared != nil {
			skipped = append(skipped, designSkip{url: ref.url, reason: prepared.Error()})
			continue
		}
		name, reason := f.fetch(ctx, ref)
		if reason != "" {
			skipped = append(skipped, designSkip{url: ref.url, reason: reason})
			continue
		}
		written = append(written, factory.DesignDir+"/"+name)
	}
	return written, skipped
}

// fetch writes the file ref names to the design folder and answers its name, or answers why it wrote nothing.
func (f designFetcher) fetch(ctx context.Context, ref designRef) (name, reason string) {
	want, err := hex.DecodeString(ref.sha256)
	if err != nil || len(want) != sha256.Size {
		return "", "the sha256 is not 64 hex digits"
	}
	u, err := url.Parse(ref.url)
	if err != nil {
		return "", "the URL does not parse"
	}
	if reason := f.refuse(u); reason != "" {
		return "", reason
	}
	name = path.Base(u.Path)
	if name == "." || name == "/" || name == ".." {
		return "", "the URL names no file"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "the URL does not parse"
	}
	// Every redirect is held to the same rules as the first URL, so a listed host can't send the request elsewhere.
	client := *f.client
	var refused string
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= maxDesignRedirects {
			refused = "the host redirected too many times"
		} else if reason := f.refuse(next.URL); reason != "" {
			refused = "a redirect was refused: " + reason
		} else {
			return nil
		}
		return errors.New(refused)
	}
	resp, err := client.Do(req)
	if refused != "" {
		return "", refused
	}
	if err != nil {
		return "", fmt.Sprintf("the download failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Sprintf("the host answered %s", resp.Status)
	}
	if resp.ContentLength > maxDesignBytes {
		return "", "the file is over 10 MB"
	}
	if reason := f.save(ctx, resp.Body, name, want); reason != "" {
		return "", reason
	}
	return name, ""
}

// refuse answers why the design fetch may not request u, or "" when it may: only https, on a host in design_hosts.
func (f designFetcher) refuse(u *url.URL) string {
	if u.Scheme != "https" {
		return "only https URLs are fetched"
	}
	if !slices.ContainsFunc(f.hosts, func(h string) bool { return strings.EqualFold(h, u.Hostname()) }) {
		return fmt.Sprintf("the host %s is not in design_hosts", u.Hostname())
	}
	return ""
}

// save writes body to the design folder as name when it is at most maxDesignBytes and its SHA-256 is want, and
// answers why it wrote nothing otherwise.
func (f designFetcher) save(ctx context.Context, body io.Reader, name string, want []byte) string {
	content, err := io.ReadAll(io.LimitReader(body, maxDesignBytes+1))
	switch {
	case err != nil:
		return fmt.Sprintf("the download failed: %v", err)
	case len(content) > maxDesignBytes:
		return "the file is over 10 MB"
	}
	if got := sha256.Sum256(content); !bytes.Equal(got[:], want) {
		return fmt.Sprintf("the sha256 is %s, not the %s the issue names", hex.EncodeToString(got[:]),
			hex.EncodeToString(want))
	}
	if err := f.folders.SaveDesignFile(ctx, f.ref, f.spawnRunID, name, content); err != nil {
		return fmt.Sprintf("could not write the file: %v", err)
	}
	return ""
}

// designResult is fetch_design's answer: each file written and each skipped with its reason, an error only when
// nothing was written.
func designResult(written []string, skipped []designSkip) ToolResult {
	if len(written) == 0 && len(skipped) == 0 {
		return ToolResult{Text: "The issue names no design files: no line `Design: <url> sha256:<hex>`.", IsError: true}
	}
	var b strings.Builder
	for _, w := range written {
		fmt.Fprintf(&b, "wrote %s\n", w)
	}
	for _, s := range skipped {
		fmt.Fprintf(&b, "skipped %s: %s\n", s.url, s.reason)
	}
	return ToolResult{Text: strings.TrimSuffix(b.String(), "\n"), IsError: len(written) == 0}
}

func callFetchDesign(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	if !noArguments(args) {
		return ToolResult{Text: "fetch_design takes no arguments.", IsError: true}, nil
	}
	box, ok := s.engine.finishBox(s.run.ID)
	if !ok {
		return runEnded, nil
	}
	client := s.engine.DesignClient
	if client == nil {
		client = &http.Client{}
	}
	fetcher := designFetcher{
		client: client, hosts: s.engine.DesignHosts,
		folders: actionDesignFolders{engine: s.engine, runID: s.run.ID},
		ref:     factory.Ref(s.run.Letter, s.run.Number), spawnRunID: s.spawnRunID(),
	}
	return designResult(fetcher.fetchAll(ctx, box.body)), nil
}

func noArguments(args json.RawMessage) bool {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return true
	}
	var in map[string]json.RawMessage
	return json.Unmarshal(trimmed, &in) == nil && len(in) == 0
}
