package ticket_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// Outside the tracker's own code no code may call GitHub's issue API; it goes through ticket.Tracker.

// issueMethods are the exported methods of github.Client that read or write issues.
var issueMethods = []string{
	"ListOpenIssues", "ListIssues", "Issue", "CreateIssue", "AddBlockedBy", "AddSubIssue", "ListSubIssues",
	"CloseIssue", "ReopenIssue", "AddLabels", "RemoveLabel", "ListLabelEvents", "LabelAdders", "CreateComment",
}

// nonIssueMethods are the exported methods of github.Client that call no issue endpoint.
var nonIssueMethods = []string{
	"Login", "IdentityLogin", "CurrentLogin", "Checks", "FindPullRequest", "ListOpenPullRequests", "PullRequest",
	"OpenPullRequest", "CompareDiff", "ReviewThreads", "ReviewThreadComments", "ReplyToReviewThread",
	"ResolveReviewThread", "Reviews", "CreateReview", "PullRequestFiles", "MergePullRequest", "DefaultBranch",
	"FileAt", "CommitTree",
}

// allowedCall is a call of an issue method's name that is not about a ticket.
type allowedCall struct {
	file, method, reason string
}

var allowedCalls = []allowedCall{
	{"internal/run/reviewrequest.go", "CreateComment", "a review request is a comment on the work item's pull request"},
	{"internal/run/pr.go", "CreateComment", "comment_pr comments on a pull request"},
}

var repoRoot = filepath.Join("..", "..")

func TestCode_CallsNoGitHubIssueMethodOutsideTheTracker(t *testing.T) {
	// Given the repo's Go code under internal/ and cmd/

	// When looking for calls of GitHub's issue methods outside internal/github
	found, err := boundaryViolations(repoRoot, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then there are none
	for _, v := range found {
		t.Error(v)
	}
}

func TestBoundaryViolations_FindIssueCallsInEveryPackageButGitHubAndTests(t *testing.T) {
	// Given a repo calling ReopenIssue in internal/run, in a new nested package, in internal/github and in a test
	root := t.TempDir()
	call := "func f(c client) { _ = c.ReopenIssue(nil, \"o/r\", 1) }\n"
	writeGo(t, root, "internal/run/run.go", "package run\n"+call)
	writeGo(t, root, "internal/foo/bar/bar.go", "package bar\n"+call)
	writeGo(t, root, "cmd/tool/main.go", "package main\n"+call)
	writeGo(t, root, "internal/github/client.go", "package github\n"+call)
	writeGo(t, root, "internal/run/run_test.go", "package run\n"+call)

	// When looking for calls of GitHub's issue methods
	found, err := boundaryViolations(root, issueMethods, allowedCalls)
	if err != nil {
		t.Fatal(err)
	}

	// Then the calls outside internal/github and tests are found
	want := []string{"cmd/tool/main.go", "internal/foo/bar/bar.go", "internal/run/run.go"}
	var files []string
	for _, v := range found {
		files = append(files, strings.SplitN(v, ":", 2)[0])
	}
	if diff := cmp.Diff(want, files); diff != "" {
		t.Errorf("files with violations (-want +got):\n%s", diff)
	}
}

func TestBoundaryViolations_FindIssueMethodsReachedThroughAMethodValueOrParentheses(t *testing.T) {
	// Given a repo that takes ReopenIssue as a method value in one file and calls it in parentheses in another
	root := t.TempDir()
	writeGo(t, root, "internal/run/value.go",
		"package run\nfunc f(c client) { reopen := c.ReopenIssue; _ = reopen(nil, \"o/r\", 1) }\n")
	writeGo(t, root, "internal/run/paren.go",
		"package run\nfunc g(c client) { _ = (c.ReopenIssue)(nil, \"o/r\", 1) }\n")

	// When looking for calls of GitHub's issue methods
	found, err := boundaryViolations(root, issueMethods, allowedCalls)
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

// boundaryViolations walks internal/ and cmd/ under root, leaving out internal/github, testdata and tests, and reports
// each call or method value of a method named in methods that allowed does not cover.
func boundaryViolations(root string, methods []string, allowed []allowedCall) ([]string, error) {
	files, err := parseCode(root)
	if err != nil {
		return nil, err
	}
	fields := map[string]bool{}
	for _, f := range files {
		ast.Inspect(f.ast, func(n ast.Node) bool {
			if st, ok := n.(*ast.StructType); ok {
				for _, field := range st.Fields.List {
					for _, name := range field.Names {
						fields[name.Name] = true
					}
				}
			}
			return true
		})
	}
	var found []string
	for _, f := range files {
		if strings.HasPrefix(f.rel, "internal/github/") {
			continue
		}
		called := map[*ast.SelectorExpr]bool{}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
					called[sel] = true
				}
			}
			return true
		})
		ast.Inspect(f.ast, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || !slices.Contains(methods, sel.Sel.Name) {
				return true
			}
			// Without types a method value can't be told from a field of the same name, such as Issue, so only a call
			// of such a name counts.
			if !called[sel] && fields[sel.Sel.Name] {
				return true
			}
			if slices.ContainsFunc(allowed, func(a allowedCall) bool { return a.file == f.rel && a.method == sel.Sel.Name }) {
				return true
			}
			line := f.fset.Position(sel.Pos()).Line
			found = append(found, fmt.Sprintf("%s:%d calls %s, an issue method of GitHub; go through ticket.Tracker instead",
				f.rel, line, sel.Sel.Name))
			return true
		})
	}
	slices.Sort(found)
	return found, nil
}

type codeFile struct {
	rel  string
	fset *token.FileSet
	ast  *ast.File
}

// parseCode parses the non-test Go files under root's internal/ and cmd/, leaving out testdata and node_modules.
func parseCode(root string) ([]codeFile, error) {
	fset := token.NewFileSet()
	var files []codeFile
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files = append(files, codeFile{rel: rel, fset: fset, ast: f})
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("walk %s: %w", top, err)
		}
	}
	return files, nil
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
