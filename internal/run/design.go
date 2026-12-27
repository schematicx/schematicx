package run

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/worktree"
)

// Recreates DesignFetcher and FactoryTools.fetchDesign of the old engine at 723c29a5.

// maxDesignBytes is the size of the largest design file fetch_design writes.
// maxDesignRedirects is how many redirects one design file may follow, each held to the same rules as its URL.
const maxDesignRedirects = 10

const maxDesignBytes = 10 << 20

// designDir is the worktree folder design files go to; it is git-ignored through the clone's info/exclude.
const designDir = "design"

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

// designFetcher downloads the design files an issue names into worktree's design folder.
type designFetcher struct {
	client   *http.Client
	hosts    []string
	worktree string
}

// fetchAll fetches every design file body names, answering the paths written, relative to the worktree, and the
// files skipped. A design folder that cannot be made or git-ignored skips them all.
func (f designFetcher) fetchAll(ctx context.Context, body string) (written []string, skipped []designSkip) {
	refs := designRefs(body)
	if len(refs) == 0 {
		return nil, nil
	}
	prepared := f.prepare(ctx)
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
		written = append(written, designDir+"/"+name)
	}
	return written, skipped
}

// prepare makes the design folder and lists it in the info/exclude git reads for the worktree.
func (f designFetcher) prepare(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Join(f.worktree, designDir), 0o750); err != nil {
		return fmt.Errorf("could not make the design folder: %w", err)
	}
	out, err := worktree.Git(ctx, f.worktree, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return fmt.Errorf("could not find info/exclude: %s", worktree.FirstLine(out, err))
	}
	exclude := strings.TrimSpace(out)
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(f.worktree, exclude)
	}
	if err := excludeDesignDir(exclude); err != nil {
		return fmt.Errorf("could not git-ignore the design folder: %w", err)
	}
	return nil
}

func excludeDesignDir(exclude string) error {
	pattern := "/" + designDir + "/"
	data, err := os.ReadFile(exclude) //nolint:gosec // exclude is the info/exclude path git reports for the worktree, not outside input
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if slices.Contains(strings.Split(string(data), "\n"), pattern) {
		return nil
	}
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		pattern = "\n" + pattern
	}
	if err := os.MkdirAll(filepath.Dir(exclude), 0o750); err != nil {
		return err
	}
	file, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // exclude is the info/exclude path git reports for the worktree, not outside input
	if err != nil {
		return err
	}
	if _, err := file.WriteString(pattern + "\n"); err != nil {
		return errors.Join(err, file.Close())
	}
	return file.Close()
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
	if reason := f.save(resp.Body, name, want); reason != "" {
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

// save writes body to the design folder as name when it is at most maxDesignBytes and its SHA-256 is want. It writes
// a temporary file and renames it into place, so a refused or failed file leaves nothing behind.
func (f designFetcher) save(body io.Reader, name string, want []byte) string {
	dir := filepath.Join(f.worktree, designDir)
	tmp, err := os.CreateTemp(dir, "."+name+".*.tmp")
	if err != nil {
		return fmt.Sprintf("could not write the file: %v", err)
	}
	sum := sha256.New()
	reason := copyDesign(tmp, sum, body)
	if err := tmp.Close(); err != nil && reason == "" {
		reason = fmt.Sprintf("could not write the file: %v", err)
	}
	if got := sum.Sum(nil); reason == "" && !bytes.Equal(got, want) {
		reason = fmt.Sprintf("the sha256 is %s, not the %s the issue names", hex.EncodeToString(got),
			hex.EncodeToString(want))
	}
	if reason == "" {
		if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
			reason = fmt.Sprintf("could not write the file: %v", err)
		}
	}
	if reason != "" {
		_ = os.Remove(tmp.Name())
	}
	return reason
}

func copyDesign(file *os.File, sum hash.Hash, body io.Reader) string {
	n, err := io.Copy(io.MultiWriter(file, sum), io.LimitReader(body, maxDesignBytes+1))
	switch {
	case err != nil:
		return fmt.Sprintf("the download failed: %v", err)
	case n > maxDesignBytes:
		return "the file is over 10 MB"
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
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok {
		return runEnded, nil
	}
	client := s.runner.DesignClient
	if client == nil {
		client = &http.Client{}
	}
	fetcher := designFetcher{
		client: client, hosts: s.runner.DesignHosts,
		worktree: s.worktree(),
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
