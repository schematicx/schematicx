package ticket_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Outside the tracker's own code no code about tickets may call GitHub's issue API; it goes through ticket.Tracker.

// ticketPackages are the packages, relative to the repo, that work with tickets but are not a tracker.
var ticketPackages = []string{
	"internal/run", "internal/workitem", "internal/httpapi", "internal/oversight", "cmd/schematicx",
}

// issueMethods are the methods of github.Client that read or write issues.
var issueMethods = []string{
	"ListOpenIssues", "ListIssues", "Issue", "CreateIssue", "AddBlockedBy", "AddSubIssue", "ListSubIssues",
	"CloseIssue", "AddLabels", "RemoveLabel", "LabelAdders", "CreateComment",
}

// allowedCall is a call of an issue method's name that is not about a ticket.
type allowedCall struct {
	file, method, reason string
}

var allowedCalls = []allowedCall{
	{"internal/run/reviewrequest.go", "CreateComment", "a review request is a comment on the work item's pull request"},
	{"internal/run/pr.go", "CreateComment", "comment_pr comments on a pull request"},
}

func TestTicketPackages_CallNoGitHubIssueMethodOutsideTheTracker(t *testing.T) {
	// Given the Go files of the packages that work with tickets, tests left out
	root := filepath.Join("..", "..")
	var files []string
	for _, pkg := range ticketPackages {
		matches, err := filepath.Glob(filepath.Join(root, pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			if !strings.HasSuffix(m, "_test.go") {
				files = append(files, m)
			}
		}
	}
	if len(files) == 0 {
		t.Fatal("found no Go files in the ticket packages")
	}

	// When finding every call of an issue method's name in them
	calls, err := issueMethodCalls(root, files)
	if err != nil {
		t.Fatal(err)
	}

	// Then each one is allowed
	for _, c := range calls {
		if !slices.ContainsFunc(allowedCalls, func(a allowedCall) bool { return a.file == c.file && a.method == c.method }) {
			t.Errorf("%s calls %s, an issue method of GitHub; go through ticket.Tracker instead", c.at, c.method)
		}
	}
}

type methodCall struct {
	file, method, at string
}

func issueMethodCalls(root string, files []string) ([]methodCall, error) {
	fset := token.NewFileSet()
	var calls []methodCall
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if ok && slices.Contains(issueMethods, sel.Sel.Name) {
				calls = append(calls, methodCall{
					file: filepath.ToSlash(rel), method: sel.Sel.Name, at: fset.Position(call.Pos()).String(),
				})
			}
			return true
		})
	}
	return calls, nil
}
