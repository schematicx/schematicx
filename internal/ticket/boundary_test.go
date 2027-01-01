package ticket_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// Outside the tracker's own code, and the gateway that carries its calls to GitHub, no code may call GitHub's issue
// API; it goes through ticket.Tracker.

// issueMethods are the exported methods of github.Client that read or write issues.
var issueMethods = []string{
	"ListOpenIssues", "ListIssues", "NewestEntries", "Issue", "CreateIssue", "AddBlockedBy", "AddSubIssue", "ListSubIssues",
	"ListBlockedBy", "CloseIssue", "ReopenIssue", "AddLabels", "RemoveLabel", "ListLabelEvents", "LabelAdders",
	"CreateComment", "PullRequestComments",
}

// nonIssueMethods are the exported methods of github.Client that call no issue endpoint.
var nonIssueMethods = []string{
	"Login", "IdentityLogin", "KeptIdentityLogin", "CurrentLogin", "Checks", "FailedChecks", "FindPullRequest",
	"ListOpenPullRequests", "PullRequest", "OpenPullRequest", "CompareDiff", "ReviewThreads", "ReviewThreadComments",
	"ReplyToReviewThread", "ResolveReviewThread", "Reviews", "CreateReview", "PullRequestFiles", "MergePullRequest",
	"DefaultBranch", "FileAt", "CommitTree", "UpdatePullRequestBranch", "PinIdentityLogin",
}

// allowedCall is a call of an issue method's name that is not about a ticket.
type allowedCall struct {
	file, method, reason string
}

var allowedCalls = []allowedCall{
	{"internal/engine/reviewrequest.go", "CreateComment", "a review request is a comment on the work item's pull request"},
	{"internal/engine/commentpr.go", "CreateComment", "comment_pr comments on a pull request"},
	{"internal/engine/commentpr.go", "PullRequestComments", "comment_pr looks for its comment on a pull request"},
	{"internal/engine/pr.go", "PullRequestComments", "read_pr reads a pull request's conversation"},
	{"internal/jira/jiratest/jiratest.go", "Issue", "jira.Issue is Jira's issue type, which the fake Jira answers"},
}

var repoRoot = filepath.Join("..", "..")

func TestCode_CallsNoGitHubIssueMethodOutsideTheTracker(t *testing.T) {
	// Given the repo's Go code under internal/ and cmd/

	// When looking for calls of GitHub's issue methods outside internal/github and internal/gateway
	found, err := boundaryViolations(t.Context(), repoRoot, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then there are none
	for _, v := range found {
		t.Error(v)
	}
}

func TestBoundaryViolations_FindIssueCallsInEveryPackageButGitHubAndTests(t *testing.T) {
	// Given a repo calling ReopenIssue in internal/run, in a new nested package, in internal/github, in
	// internal/gateway and in a test
	root := fixtureModule(t)
	call := "func f(c client) { _ = c.ReopenIssue(nil, \"o/r\", 1) }\n"
	writeGo(t, root, "internal/run/run.go", "package run\n"+call)
	writeGo(t, root, "internal/foo/bar/bar.go", "package bar\n"+call)
	writeGo(t, root, "cmd/tool/main.go", "package main\n"+call)
	writeGo(t, root, "internal/github/client.go", "package github\n"+call)
	writeGo(t, root, "internal/gateway/client.go", "package gateway\n"+call)
	writeGo(t, root, "internal/run/run_test.go", "package run\n"+call)

	// When looking for calls of GitHub's issue methods
	found, err := boundaryViolations(t.Context(), root, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then the calls outside internal/github, internal/gateway and tests are found
	want := []string{"cmd/tool/main.go", "internal/foo/bar/bar.go", "internal/run/run.go"}
	var files []string
	for _, v := range found {
		files = append(files, strings.SplitN(v, ":", 2)[0])
	}
	if diff := cmp.Diff(want, files); diff != "" {
		t.Errorf("files with violations (-want +got):\n%s", diff)
	}
}

func TestBoundaryViolations_FindIssueCallsUnderARootGivenAsARelativePath(t *testing.T) {
	// Given a repo calling ReopenIssue in internal/run, named by a path relative to the working directory
	root := fixtureModule(t)
	writeGo(t, root, "internal/run/run.go", "package run\nfunc f(c client) { _ = c.ReopenIssue(nil, \"o/r\", 1) }\n")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(wd, root)
	if err != nil {
		t.Fatal(err)
	}

	// When looking for calls of GitHub's issue methods under the relative path
	found, err := boundaryViolations(t.Context(), relative, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then the call in internal/run is found
	want := []string{
		"internal/run/run.go:2 calls ReopenIssue, an issue method of GitHub; go through ticket.Tracker instead",
	}
	if diff := cmp.Diff(want, found); diff != "" {
		t.Errorf("violations (-want +got):\n%s", diff)
	}
}

func TestBoundaryViolations_FindIssueCallsInFilesBuiltOnlyForAnotherPlatform(t *testing.T) {
	// Given a repo calling CloseIssue in an internal/run file built only for another platform, and in such a test
	root := fixtureModule(t)
	writeGo(t, root, "internal/run/run.go", "package run\n")
	other := "//go:build plan9 && !plan9\n\npackage run\nfunc f(c client) { _ = c.CloseIssue(nil, \"o/r\", 1) }\n"
	writeGo(t, root, "internal/run/proc_other.go", other)
	writeGo(t, root, "internal/run/proc_other_test.go", other)

	// When looking for calls of GitHub's issue methods
	found, err := boundaryViolations(t.Context(), root, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then the call outside the test is found
	want := []string{
		"internal/run/proc_other.go:4 calls CloseIssue, an issue method of GitHub; go through ticket.Tracker instead",
	}
	if diff := cmp.Diff(want, found); diff != "" {
		t.Errorf("violations (-want +got):\n%s", diff)
	}
}

func TestBoundaryViolations_FindIssueCallsInAPackageWithNoFileBuiltForThisPlatform(t *testing.T) {
	// Given a repo calling CloseIssue in a package whose only file is built for another platform, and in such a test
	root := fixtureModule(t)
	writeGo(t, root, "internal/run/run.go", "package run\n")
	other := "//go:build plan9 && !plan9\n\npackage proc\nfunc f(c client) { _ = c.CloseIssue(nil, \"o/r\", 1) }\n"
	writeGo(t, root, "internal/proc/proc_other.go", other)
	writeGo(t, root, "internal/proc/proc_other_test.go", other)

	// When looking for calls of GitHub's issue methods
	found, err := boundaryViolations(t.Context(), root, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then the call outside the test is found
	want := []string{
		"internal/proc/proc_other.go:4 calls CloseIssue, an issue method of GitHub; go through ticket.Tracker instead",
	}
	if diff := cmp.Diff(want, found); diff != "" {
		t.Errorf("violations (-want +got):\n%s", diff)
	}
}

func TestBoundaryViolations_FindIssueMethodsReachedThroughAMethodValueOrParentheses(t *testing.T) {
	// Given a repo that takes ReopenIssue as a method value in one file and calls it in parentheses in another
	root := fixtureModule(t)
	writeGo(t, root, "internal/run/value.go",
		"package run\nfunc f(c client) { reopen := c.ReopenIssue; _ = reopen(nil, \"o/r\", 1) }\n")
	writeGo(t, root, "internal/run/paren.go",
		"package run\nfunc g(c client) { _ = (c.ReopenIssue)(nil, \"o/r\", 1) }\n")

	// When looking for calls of GitHub's issue methods
	found, err := boundaryViolations(t.Context(), root, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then both are found
	want := []string{
		"internal/run/paren.go:2 calls ReopenIssue, an issue method of GitHub; go through ticket.Tracker instead",
		"internal/run/value.go:2 calls ReopenIssue, an issue method of GitHub; go through ticket.Tracker instead",
	}
	if diff := cmp.Diff(want, found); diff != "" {
		t.Errorf("violations (-want +got):\n%s", diff)
	}
}

func TestBoundaryViolations_FindAMethodValueOfIssueButNotAFieldNamedIssue(t *testing.T) {
	// Given a package with a struct field Issue that it reads, and a client method Issue that it takes as a value
	root := fixtureModule(t)
	writeGo(t, root, "internal/run/run.go", `package run

type workItem struct{ Issue int }

type client struct{}

func (client) Issue(repo string, n int) error { return nil }

func f(c client, w workItem) error {
	read := c.Issue
	return read("o/r", w.Issue)
}
`)

	// When looking for calls of GitHub's issue methods
	found, err := boundaryViolations(t.Context(), root, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then only the method value is found
	want := []string{"internal/run/run.go:10 calls Issue, an issue method of GitHub; go through ticket.Tracker instead"}
	if diff := cmp.Diff(want, found); diff != "" {
		t.Errorf("violations (-want +got):\n%s", diff)
	}
}

func TestGitHubClient_HasEveryExportedMethodListedAsIssueOrNonIssue(t *testing.T) {
	// Given the methods of github.Client

	// When checking each against the lists of issue and non-issue methods
	found, err := unlistedClientMethods(filepath.Join(repoRoot, "internal", "github"), issueMethods, nonIssueMethods)
	if err != nil {
		t.Fatal(err)
	}

	// Then every one is listed where its endpoints put it
	for _, v := range found {
		t.Error(v)
	}
}

func TestUnlistedClientMethods_FindsAnUnlistedOrMislistedMethod(t *testing.T) {
	// Given a client with a listed issue method, an unlisted method, a non-issue-listed method calling /issues and one
	// wrapping the issue method
	dir := t.TempDir()
	writeGo(t, dir, "client.go", `package github
type Client struct{}
func (c *Client) issueURL(repo string) string { return "/repos/" + repo + "/issues" }
func (c *Client) CloseIssue() { _ = c.issueURL("o/r") }
func (c *Client) PinIssue() {}
func (c *Client) Sneaky() { _ = c.issueURL("o/r") }
func (c *Client) Wrapper() { c.CloseIssue() }
func (c *Client) Checks() { _ = "/repos/o/r/commits" }
`)
	writeGo(t, dir, "client_test.go", "package github\nfunc (c *Client) TestOnly() {}\n")

	// When checking each method against the lists
	found, err := unlistedClientMethods(dir, []string{"CloseIssue"}, []string{"Sneaky", "Wrapper", "Checks"})
	if err != nil {
		t.Fatal(err)
	}

	// Then the unlisted and the mislisted methods are reported
	want := []string{
		"github.Client.PinIssue is neither an issue nor a non-issue method; list it in boundary_test.go",
		"github.Client.Sneaky calls an issue endpoint but is not listed as an issue method",
		"github.Client.Wrapper calls an issue endpoint but is not listed as an issue method",
	}
	if diff := cmp.Diff(want, found); diff != "" {
		t.Errorf("reports (-want +got):\n%s", diff)
	}
}

// fixtureModule answers the root of a new Go module in a temporary directory, for go list to load.
func fixtureModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module fixture\n\ngo 1.27\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func writeGo(t *testing.T, root, rel, src string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

// boundaryViolations reports each selection of a method in methods, outside internal/github, internal/gateway,
// testdata and tests, that allowed does not cover. Files this platform's build leaves out can't be type-checked, so
// there every selection of such a name counts, also a struct field's.
func boundaryViolations(ctx context.Context, root string, methods []string, allowed []allowedCall) ([]string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("find the root %s: %w", root, err)
	}
	pkgs, err := listPackages(ctx, root)
	if err != nil {
		return nil, err
	}
	exports := map[string]string{}
	for _, p := range pkgs {
		exports[p.ImportPath] = p.Export
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		export, ok := exports[path]
		if !ok || export == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(export)
	})
	var found []string
	checked := 0
	listed := map[string]bool{}
	for _, p := range pkgs {
		// go list -e answers a pattern that matches nothing, such as ./cmd/... in a repo without cmd/, without a Dir.
		if p.Standard || p.Dir == "" {
			continue
		}
		listed[p.Dir] = true
		rel, err := filepath.Rel(root, p.Dir)
		if err != nil {
			return nil, fmt.Errorf("place package %s under %s: %w", p.ImportPath, root, err)
		}
		if !isCodeDir(filepath.ToSlash(rel)) {
			continue
		}
		checked++
		built, err := parseFiles(fset, p.Dir, append(slices.Clone(p.GoFiles), p.CgoFiles...))
		if err != nil {
			return nil, err
		}
		info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
		// A type error leaves its selection out of info, and such a selection counts, so an error can only add finds.
		conf := types.Config{Importer: imp, Error: func(error) {}}
		_, _ = conf.Check(p.ImportPath, fset, built, info)
		ignored, err := parseFiles(fset, p.Dir, slices.DeleteFunc(slices.Clone(p.IgnoredGoFiles), func(name string) bool {
			return strings.HasSuffix(name, "_test.go")
		}))
		if err != nil {
			return nil, err
		}
		for _, f := range append(built, ignored...) {
			file, err := filepath.Rel(root, fset.Position(f.Pos()).Filename)
			if err != nil {
				return nil, fmt.Errorf("place %s: %w", f.Name.Name, err)
			}
			found = append(found, selectionsOf(f, fset, info, filepath.ToSlash(file), methods, allowed)...)
		}
	}
	if checked == 0 {
		return nil, fmt.Errorf("no package under %s's internal/ or cmd/ was checked", root)
	}
	unbuilt, err := unlistedGoFiles(fset, root, listed)
	if err != nil {
		return nil, err
	}
	for _, f := range unbuilt {
		file, err := filepath.Rel(root, fset.Position(f.Pos()).Filename)
		if err != nil {
			return nil, fmt.Errorf("place %s: %w", f.Name.Name, err)
		}
		found = append(found, selectionsOf(f, fset, &types.Info{}, filepath.ToSlash(file), methods, allowed)...)
	}
	slices.Sort(found)
	return found, nil
}

// unlistedGoFiles parses the non-test Go files under root's internal/ and cmd/ in directories that are not in listed
// and that the boundary covers. go list leaves out a package none of whose files this platform builds.
func unlistedGoFiles(fset *token.FileSet, root string, listed map[string]bool) ([]*ast.File, error) {
	var files []*ast.File
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) && path == filepath.Join(root, top) {
					return fs.SkipDir
				}
				return err
			}
			if d.IsDir() {
				name := d.Name()
				// Directories go itself never builds from.
				if path != filepath.Join(root, top) &&
					(name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
					return fs.SkipDir
				}
				return nil
			}
			dir := filepath.Dir(path)
			rel, err := filepath.Rel(root, dir)
			if err != nil {
				return fmt.Errorf("place %s under %s: %w", dir, root, err)
			}
			if listed[dir] || !isCodeDir(filepath.ToSlash(rel)) || filepath.Ext(path) != ".go" ||
				strings.HasSuffix(path, "_test.go") {
				return nil
			}
			parsed, err := parseFiles(fset, dir, []string{d.Name()})
			if err != nil {
				return err
			}
			files = append(files, parsed...)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("look for Go files under %s: %w", top, err)
		}
	}
	return files, nil
}

// parseFiles parses the files names in dir.
func parseFiles(fset *token.FileSet, dir string, names []string) ([]*ast.File, error) {
	var files []*ast.File
	for _, name := range names {
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		files = append(files, f)
	}
	return files, nil
}

// selectionsOf reports each selection in f of a method named in methods that is no struct field and that allowed does
// not cover.
func selectionsOf(f *ast.File, fset *token.FileSet, info *types.Info, file string, methods []string,
	allowed []allowedCall,
) []string {
	var found []string
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || !slices.Contains(methods, sel.Sel.Name) {
			return true
		}
		if s, ok := info.Selections[sel]; ok && s.Kind() == types.FieldVal {
			return true
		}
		if slices.ContainsFunc(allowed, func(a allowedCall) bool { return a.file == file && a.method == sel.Sel.Name }) {
			return true
		}
		found = append(found, fmt.Sprintf("%s:%d calls %s, an issue method of GitHub; go through ticket.Tracker instead",
			file, fset.Position(sel.Pos()).Line, sel.Sel.Name))
		return true
	})
	return found
}

// isCodeDir reports whether rel, a directory relative to the repo root, holds code the boundary covers.
func isCodeDir(rel string) bool {
	if rel != "cmd" && !strings.HasPrefix(rel, "cmd/") && !strings.HasPrefix(rel, "internal/") {
		return false
	}
	for _, passThrough := range []string{"internal/github", "internal/gateway"} {
		if rel == passThrough || strings.HasPrefix(rel, passThrough+"/") {
			return false
		}
	}
	return true
}

type listedPackage struct {
	ImportPath     string
	Dir            string
	Export         string
	Standard       bool
	GoFiles        []string
	CgoFiles       []string
	IgnoredGoFiles []string
}

// listPackages answers the packages under root's internal/ and cmd/ and all they import, each with its export data,
// as go list builds them.
func listPackages(ctx context.Context, root string) ([]listedPackage, error) {
	cmd := exec.CommandContext(ctx, "go", "list", "-e", "-export", "-deps",
		"-json=ImportPath,Dir,Export,Standard,GoFiles,CgoFiles,IgnoredGoFiles", "./internal/...", "./cmd/...")
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list in %s: %w: %s", root, err, stderr.String())
	}
	var pkgs []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p listedPackage
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("read go list's answer: %w", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// unlistedClientMethods reports each exported method of *Client in dir's non-test files that is in neither list, and
// each one that calls an issue endpoint, directly, through issueURL or through a method in issues, without being in
// issues.
func unlistedClientMethods(dir string, issues, nonIssues []string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	fset := token.NewFileSet()
	var found []string
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() || !isClientMethod(fn) {
				continue
			}
			name := fn.Name.Name
			switch {
			case callsIssueEndpoint(fn, issues) && !slices.Contains(issues, name):
				found = append(found, "github.Client."+name+" calls an issue endpoint but is not listed as an issue method")
			case !slices.Contains(issues, name) && !slices.Contains(nonIssues, name):
				found = append(found,
					"github.Client."+name+" is neither an issue nor a non-issue method; list it in boundary_test.go")
			}
		}
	}
	slices.Sort(found)
	return found, nil
}

func isClientMethod(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	ident, ok := star.X.(*ast.Ident)
	return ok && ident.Name == "Client"
}

func callsIssueEndpoint(fn *ast.FuncDecl, issues []string) bool {
	if fn.Body == nil {
		return false
	}
	calls := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			if s, err := strconv.Unquote(n.Value); err == nil && n.Kind == token.STRING && strings.Contains(s, "/issues") {
				calls = true
			}
		case *ast.SelectorExpr:
			if n.Sel.Name == "issueURL" || slices.Contains(issues, n.Sel.Name) {
				calls = true
			}
		}
		return !calls
	})
	return calls
}
