package engine_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const runnerPath = "github.com/schematicx/schematicx/internal/runner"

// runnerDataNames are what internal/engine may name from internal/runner: the types Work's requests and answers,
// the jobs' requests, reports and answers and the actions' requests and answers are made of, and the constants of
// those types or of the data they carry.
var runnerDataNames = map[string]bool{
	"FolderRequest": true, "Prepared": true, "PrepareFailure": true, "PrepareStep": true,
	"MergeRequest": true, "MergeResult": true, "PushRequest": true, "PushFacts": true, "SummaryRequest": true,
	"TurnRequest": true, "Event": true, "Output": true, "ToolCall": true, "Kind": true, "TurnEnd": true,
	"Text": true, "Report": true, "Tools": true, "End": true,
	"MeasureRequest": true, "Measured": true, "HandOverRequest": true, "HandedOver": true,
	"TurnStop": true, "StopCause": true, "StopRequested": true, "StopTimeLimit": true, "StopFinished": true,
	"StopAbandoned": true,
	"ActionRequest": true, "ActionAnswer": true, "ActionKind": true, "Announcement": true,
	"ActionPrepareTmp": true, "ActionReleaseTmp": true, "ActionRemoveLeftovers": true, "ActionExists": true,
	"ActionPrepare": true, "ActionDiscard": true, "ActionRelease": true, "ActionRemove": true, "ActionPrune": true,
	"ActionHasChanges": true, "ActionHead": true, "ActionPushFacts": true, "ActionHandOver": true,
	"ActionPushed": true, "ActionDiff": true, "ActionDiffStat": true, "ActionOnBranchWithPrefix": true,
	"ActionMergedSubtasks": true, "ActionFindBranch": true, "ActionMergeSpawn": true, "ActionMergedSpawnLeft": true,
	"ActionPrepareDesignFolder": true, "ActionSaveDesignFile": true, "ActionMeasureMerged": true,
	"ActionSummarize": true, "ActionWaitClone": true, "ActionCloneBusy": true,
}

func TestEngine_NamesOnlyWorksDataFromTheRunner(t *testing.T) {
	// Given the non-test Go files of internal/engine
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	// When each use of internal/runner in them is read
	var refused []string
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		refused = append(refused, runnerUses(fset, file)...)
	}

	// Then each names a type or constant of Work's data, and none calls or converts
	if len(refused) != 0 {
		t.Errorf("internal/engine uses internal/runner beyond Work's data:\n%s", strings.Join(refused, "\n"))
	}
}

// runnerUses are the uses of internal/runner in file that are not Work's data, each as file:line and what it names.
func runnerUses(fset *token.FileSet, file *ast.File) []string {
	local := ""
	for _, imp := range file.Imports {
		if path, _ := strconv.Unquote(imp.Path.Value); path == runnerPath {
			local = "runner"
			if imp.Name != nil {
				local = imp.Name.Name
			}
		}
	}
	if local == "" {
		return nil
	}
	if local == "." || local == "_" {
		return []string{fset.Position(file.Package).String() + ": imports internal/runner as " + local}
	}
	isRunner := func(e ast.Expr) (*ast.SelectorExpr, bool) {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			return nil, false
		}
		id, ok := sel.X.(*ast.Ident)
		return sel, ok && id.Name == local
	}
	var refused []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := isRunner(n.Fun); ok {
				refused = append(refused, fset.Position(n.Pos()).String()+": calls "+local+"."+sel.Sel.Name)
			}
		case *ast.SelectorExpr:
			if _, ok := isRunner(n); ok && !runnerDataNames[n.Sel.Name] {
				refused = append(refused, fset.Position(n.Pos()).String()+": names "+local+"."+n.Sel.Name)
			}
		}
		return true
	})
	return refused
}
