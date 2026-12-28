package gateway_test

import (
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

// Only the keyHolders read a token from the environment. Elsewhere an environment read names a constant variable of
// the program's own, which config refuses as an identity's token_env, so neither GITHUB_TOKEN nor a token_env is read.

// envReaders are the functions of os and syscall that read the environment, by package path.
var envReaders = map[string][]string{
	"os":      {"Getenv", "LookupEnv", "Environ", "ExpandEnv", "Expand"},
	"syscall": {"Getenv", "Environ"},
}

// keyHolders are the packages on the side that holds the keys, which read tokens from the environment as their job:
// internal/gateway and the token sources of internal/github it starts.
var keyHolders = []string{"internal/gateway", "internal/github"}

// namedAtRunTime are the functions, by package, that may read a variable named at run time: internal/mcpclient's
// reads of the variables named for an MCP server, which its Connect refuses to be one of GitHub's token variables.
var namedAtRunTime = map[string][]string{"internal/mcpclient": {"newRemote", "environment"}}

// namedReaders are the envReaders whose first argument names the one variable they read.
var namedReaders = []string{"Getenv", "LookupEnv"}

// ownPrefix starts the names of the program's own variables, the only constant variables read outside the keyHolders.
const ownPrefix = "SCHEMATICX_"

func TestCode_ReadsNoTokenFromTheEnvironmentOutsideTheGateway(t *testing.T) {
	// Given the repo's Go code under internal/ and cmd/

	// When looking for environment reads outside the keyHolders
	violations, err := envReadViolations(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	// Then there are none
	if len(violations) != 0 {
		t.Errorf("environment reads that may read a token:\n%s", strings.Join(violations, "\n"))
	}
}

func TestEnvReadViolations_FindTokenReadsOutsideTheGatewayButNotOtherVariables(t *testing.T) {
	// Given code reading GITHUB_TOKEN, GH_TOKEN under an aliased import, a variable not named as the program's own, one
	// named at run time, the whole environment, the environment without other or part of the hidden variables and a
	// reader kept as a value, beside reads of the program's own variables, of the environment without all the hidden
	// variables, alone or with others, inside the gateway, in the MCP client's reads of its servers' variables and in a test, and the MCP
	// client reading GITHUB_TOKEN or a variable named at run time elsewhere
	root := t.TempDir()
	writeSource(t, root, "internal/engine/token.go",
		"package engine\nimport \"os\"\nfunc f() string { return os.Getenv(\"GITHUB_TOKEN\") }\n")
	writeSource(t, root, "cmd/schematicx/alias.go",
		"package main\nimport o \"os\"\nfunc f() { _, _ = o.LookupEnv(\"GH_TOKEN\") }\n")
	writeSource(t, root, "cmd/schematicx/named.go",
		"package main\nimport \"os\"\nfunc g(name string) string { return os.Getenv(name) }\n")
	writeSource(t, root, "internal/runner/all.go",
		"package runner\nimport \"syscall\"\nfunc f() []string { return syscall.Environ() }\n")
	writeSource(t, root, "internal/runner/hidden.go",
		"package runner\nimport \"os\"\nfunc f() []string { return agentcli.WithoutEnv(os.Environ(), a.HiddenEnvs...) }\n"+
			"func g() []string { return os.Environ() }\n"+
			"func h() []string { return agentcli.WithoutEnv(os.Environ(), \"TMPDIR\") }\n"+
			"func i() []string { return agentcli.WithoutEnv(os.Environ(), a.HiddenEnvs[:0]...) }\n"+
			"func j() []string { return agentcli.WithoutEnv(os.Environ(), append([]string{\"TMPDIR\"}, a.HiddenEnvs...)...) }\n"+
			"func k() []string { return agentcli.WithoutEnv(os.Environ(), append(a.HiddenEnvs[:0], \"TMPDIR\")...) }\n")
	writeSource(t, root, "internal/engine/value.go",
		"package engine\nimport \"os\"\nvar read = os.Getenv\n")
	writeSource(t, root, "cmd/schematicx/home.go",
		"package main\nimport \"os\"\nconst envHome = \"SCHEMATICX_HOME\"\n"+
			"func h() string { return os.Getenv(envHome) }\n")
	writeSource(t, root, "cmd/schematicx/credential.go",
		"package main\nimport \"os\"\nfunc c() string { return os.Getenv(\"ALTAIR_CREDENTIAL\") }\n")
	writeSource(t, root, "internal/gateway/main.go",
		"package gateway\nimport \"os\"\nfunc f() string { return os.Getenv(\"GITHUB_TOKEN\") }\n")
	writeSource(t, root, "internal/mcpclient/http.go",
		"package mcpclient\nimport \"os\"\nfunc newRemote(name string) string { return os.Getenv(name) }\n"+
			"func environment(name string) bool { _, ok := os.LookupEnv(name); return ok }\n")
	writeSource(t, root, "internal/mcpclient/direct.go",
		"package mcpclient\nimport \"os\"\nfunc f() string { return os.Getenv(\"GITHUB_TOKEN\") }\n"+
			"func g(name string) string { return os.Getenv(name) }\n")
	writeSource(t, root, "internal/engine/token_test.go",
		"package engine\nimport \"os\"\nfunc f() string { return os.Getenv(\"GITHUB_TOKEN\") }\n")

	// When looking for environment reads outside the keyHolders
	violations, err := envReadViolations(root)
	if err != nil {
		t.Fatal(err)
	}

	// Then each token read, run-time name, whole-environment read and kept reader is found, and nothing else
	want := []string{
		"cmd/schematicx/alias.go:3: os.LookupEnv(\"GH_TOKEN\")",
		"cmd/schematicx/credential.go:3: os.Getenv(\"ALTAIR_CREDENTIAL\")",
		"cmd/schematicx/named.go:3: os.Getenv of a variable named at run time",
		"internal/engine/token.go:3: os.Getenv(\"GITHUB_TOKEN\")",
		"internal/engine/value.go:3: os.Getenv kept as a value",
		"internal/mcpclient/direct.go:3: os.Getenv(\"GITHUB_TOKEN\")",
		"internal/mcpclient/direct.go:4: os.Getenv of a variable named at run time",
		"internal/runner/all.go:3: syscall.Environ",
		"internal/runner/hidden.go:4: os.Environ",
		"internal/runner/hidden.go:5: os.Environ",
		"internal/runner/hidden.go:6: os.Environ",
		"internal/runner/hidden.go:8: os.Environ",
	}
	if diff := cmp.Diff(want, violations); diff != "" {
		t.Errorf("violations (-want +got):\n%s", diff)
	}
}

func writeSource(t *testing.T, root, rel, src string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

// envReadViolations lists, as path:line and what it reads, every environment read in the non-test Go files under
// root's internal/ and cmd/, outside the keyHolders, that may read a token.
func envReadViolations(root string) ([]string, error) {
	fset := token.NewFileSet()
	files := map[string][]*ast.File{}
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
				if slices.Contains(keyHolders, rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			dir := filepath.Dir(rel)
			files[dir] = append(files[dir], file)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	var violations []string
	for dir, pkg := range files {
		constants := stringConstants(pkg)
		for _, file := range pkg {
			for _, found := range envReadsOf(file, constants, namedAtRunTime[dir]) {
				position := fset.Position(found.at)
				rel := filepath.ToSlash(filepath.Join(dir, filepath.Base(position.Filename)))
				violations = append(violations, rel+":"+strconv.Itoa(position.Line)+": "+found.what)
			}
		}
	}
	slices.Sort(violations)
	return violations, nil
}

// stringConstants are the package-level constants of pkg given as one string literal, by name.
func stringConstants(pkg []*ast.File) map[string]string {
	constants := map[string]string{}
	for _, file := range pkg {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok || len(value.Names) != len(value.Values) {
					continue
				}
				for i, name := range value.Names {
					if text, ok := stringLiteral(value.Values[i]); ok {
						constants[name.Name] = text
					}
				}
			}
		}
	}
	return constants
}

func stringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

type envRead struct {
	at   token.Pos
	what string
}

// envReadsOf are file's environment reads that may read a token: a token's variable, one named at run time, the whole
// environment other than as the first argument of WithoutEnv given the variables hidden from agents, which leaves
// out the main token's and the identities' variables, or a reader kept as a value. A variable named at run time is allowed in the functions named allowed.
func envReadsOf(file *ast.File, constants map[string]string, allowed []string) []envRead {
	var allowedFuncs []*ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && slices.Contains(allowed, fn.Name.Name) {
			allowedFuncs = append(allowedFuncs, fn)
		}
	}
	inAllowed := func(pos token.Pos) bool {
		return slices.ContainsFunc(allowedFuncs, func(fn *ast.FuncDecl) bool { return fn.Pos() <= pos && pos < fn.End() })
	}
	imported := map[string]string{}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || envReaders[path] == nil {
			continue
		}
		name := path
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imported[name] = path
	}
	// readerOf is expr's environment reader as package.Function, such as os.Getenv, or "" when it is none.
	readerOf := func(expr ast.Expr) string {
		sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || !slices.Contains(envReaders[imported[pkg.Name]], sel.Sel.Name) {
			return ""
		}
		return imported[pkg.Name] + "." + sel.Sel.Name
	}
	var reads []envRead
	seen := map[ast.Expr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if leavesOutTokens(n) {
				if inner, ok := ast.Unparen(n.Args[0]).(*ast.CallExpr); ok && readerOf(inner.Fun) == "os.Environ" {
					seen[ast.Unparen(inner.Fun)] = true
				}
			}
			reader := readerOf(n.Fun)
			if reader == "" || seen[ast.Unparen(n.Fun)] {
				return true
			}
			seen[ast.Unparen(n.Fun)] = true
			if !slices.Contains(namedReaders, reader[strings.Index(reader, ".")+1:]) {
				reads = append(reads, envRead{n.Pos(), reader})
				return true
			}
			name, ok := "", false
			if len(n.Args) > 0 {
				name, ok = stringLiteral(n.Args[0])
				if ident, isIdent := n.Args[0].(*ast.Ident); isIdent {
					name, ok = constants[ident.Name]
				}
			}
			switch {
			case !ok && inAllowed(n.Pos()):
			case !ok:
				reads = append(reads, envRead{n.Pos(), reader + " of a variable named at run time"})
			case !strings.HasPrefix(name, ownPrefix) || strings.Contains(strings.ToUpper(name), "TOKEN"):
				reads = append(reads, envRead{n.Pos(), reader + "(" + strconv.Quote(name) + ")"})
			}
		case *ast.SelectorExpr:
			if reader := readerOf(n); reader != "" && !seen[n] {
				reads = append(reads, envRead{n.Pos(), reader + " kept as a value"})
			}
		}
		return true
	})
	return reads
}

// leavesOutTokens is whether call is WithoutEnv given all of HiddenEnvs, which gateway.TokenEnvs fills, as its names:
// expanded itself or appended in full to other names.
func leavesOutTokens(call *ast.CallExpr) bool {
	if nameOf(call.Fun) != "WithoutEnv" || len(call.Args) != 2 || !call.Ellipsis.IsValid() {
		return false
	}
	names := ast.Unparen(call.Args[1])
	if isHiddenEnvs(names) {
		return true
	}
	appended, ok := names.(*ast.CallExpr)
	return ok && nameOf(appended.Fun) == "append" && appended.Ellipsis.IsValid() && len(appended.Args) >= 2 &&
		isHiddenEnvs(appended.Args[len(appended.Args)-1])
}

// isHiddenEnvs is whether expr is a field or variable named HiddenEnvs itself, not a part of it.
func isHiddenEnvs(expr ast.Expr) bool {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident, *ast.SelectorExpr:
		return nameOf(expr) == "HiddenEnvs"
	}
	return false
}

// nameOf is the name expr ends in, such as WithoutEnv of agentcli.WithoutEnv, or "" when it is no name.
func nameOf(expr ast.Expr) string {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.SelectorExpr:
		return expr.Sel.Name
	}
	return ""
}
