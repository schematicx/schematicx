package main

import (
	"bytes"
	"database/sql"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
)

func TestInit_CreatesTheHomeWithConfigDefinitionAndDatabase(t *testing.T) {
	// Given an empty home and a clone directory
	home := t.TempDir()
	repo := t.TempDir()

	// When running init with flags
	code, stdout, stderr := runCommand("init", "--home", home, "--repo", repo, "--github", "acme/widgets", "--yes")

	// Then it exits 0 and the home holds the config, the definition folder and the database
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	got, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	want := config.Config{
		Repos:           []config.Repo{{Path: repo, GitHub: "acme/widgets"}},
		Definition:      filepath.Join(home, "definition"),
		Listen:          "127.0.0.1:7243",
		SessionIdleDays: 90,
		MaxWorking:      2,
		ScheduleZone:    "UTC",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config (-want +got):\n%s", diff)
	}
	if info, err := os.Stat(filepath.Join(home, "definition")); err != nil || !info.IsDir() {
		t.Errorf("definition folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "schematicx.db")); err != nil {
		t.Errorf("database: %v", err)
	}
	for _, path := range []string{home, filepath.Join(home, "config.yaml"), filepath.Join(home, "schematicx.db")} {
		if !strings.Contains(stdout, path) {
			t.Errorf("stdout %q does not name %s", stdout, path)
		}
	}
}

func TestInit_WritesNoTrustedLoginsKey(t *testing.T) {
	// Given an empty home and a clone directory
	home := t.TempDir()
	repo := t.TempDir()

	// When running init with flags
	code, _, stderr := runCommand("init", "--home", home, "--repo", repo, "--github", "acme/widgets", "--yes")

	// Then the config.yaml it writes has no trusted_logins key
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	data, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "trusted_logins") {
		t.Errorf("config.yaml = %q, want no trusted_logins key", data)
	}
}

func TestInit_MakesARelativeRepoPathAbsolute(t *testing.T) {
	// Given a clone directory named relative to the working directory
	home := t.TempDir()
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "widgets"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(parent)

	// When running init with the relative path
	code, _, stderr := runCommand("init", "--home", home, "--repo", "widgets", "--github", "acme/widgets", "--yes")

	// Then the config holds the absolute path
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	got, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	want := []config.Repo{{Path: filepath.Join(parent, "widgets"), GitHub: "acme/widgets"}}
	if diff := cmp.Diff(want, got.Repos); diff != "" {
		t.Errorf("repos (-want +got):\n%s", diff)
	}
}

func TestInit_MigratesTheDatabaseWithEveryEmbeddedMigration(t *testing.T) {
	// Given an empty home and a clone directory
	home := t.TempDir()

	// When running init
	code, _, stderr := runCommand("init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")

	// Then schema_migrations holds every migration file's number
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	if diff := cmp.Diff(migrationFileNumbers(t), appliedMigrations(t, filepath.Join(home, "schematicx.db"))); diff != "" {
		t.Errorf("applied migrations (-want +got):\n%s", diff)
	}
}

func TestInit_CreatesTheHomeAtSchematicxHome(t *testing.T) {
	// Given SCHEMATICX_HOME set and no --home
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("SCHEMATICX_HOME", home)

	// When running init
	code, _, stderr := runCommand("init", "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")

	// Then the home is created there
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(home, "config.yaml")); err != nil {
		t.Errorf("config: %v", err)
	}
}

func TestInit_RejectsAMalformedOrMissingGitHubFlag(t *testing.T) {
	cases := map[string][]string{
		"malformed": {"--github", "notaslug"},
		"too deep":  {"--github", "acme/widgets/extra"},
		"missing":   {},
	}
	for name, githubArgs := range cases {
		t.Run(name, func(t *testing.T) {
			// Given a --github that is not owner/repo
			home := filepath.Join(t.TempDir(), "home")
			args := append([]string{"init", "--home", home, "--repo", t.TempDir(), "--yes"}, githubArgs...)

			// When running init
			code, _, stderr := runCommand(args...)

			// Then it exits 2 naming the flag and creates no home
			if code != 2 || !strings.Contains(stderr, "--github") {
				t.Errorf("init = %d, stderr %q; want 2 naming --github", code, stderr)
			}
			if _, err := os.Stat(home); !os.IsNotExist(err) {
				t.Errorf("home exists: %v", err)
			}
		})
	}
}

func TestInit_FailsWithoutWritingConfigWhenTheRepoDoesNotExist(t *testing.T) {
	// Given a --repo that does not exist
	home := t.TempDir()
	repo := filepath.Join(t.TempDir(), "does-not-exist")

	// When running init
	code, _, stderr := runCommand("init", "--home", home, "--repo", repo, "--github", "acme/widgets", "--yes")

	// Then it exits 1 naming the path and writes no config.yaml
	if code != 1 || !strings.Contains(stderr, repo) {
		t.Errorf("init = %d, stderr %q; want 1 naming %s", code, stderr, repo)
	}
	if _, err := os.Stat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
		t.Errorf("config.yaml exists: %v", err)
	}
}

func TestInit_FailsWhenTheRepoIsAFile(t *testing.T) {
	// Given a --repo that is a file
	home := filepath.Join(t.TempDir(), "home")
	dir := t.TempDir()
	writeFile(t, dir, "widgets", "not a directory")

	// When running init
	code, _, _ := runCommand("init", "--home", home, "--repo", filepath.Join(dir, "widgets"), "--github", "acme/widgets")

	// Then it exits 1 and creates no home
	if code != 1 {
		t.Errorf("init = %d, want 1", code)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("home exists: %v", err)
	}
}

func migrationFileNumbers(t *testing.T) []int64 {
	t.Helper()
	names, err := filepath.Glob(filepath.Join("..", "..", "internal", "sqlite", "migrations", "*.sql"))
	if err != nil || len(names) == 0 {
		t.Fatalf("list migrations: %v, %d files", err, len(names))
	}
	numbers := make([]int64, 0, len(names))
	for _, name := range names {
		prefix, _, _ := strings.Cut(filepath.Base(name), "_")
		n, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			t.Fatalf("migration %s: %v", name, err)
		}
		numbers = append(numbers, n)
	}
	slices.Sort(numbers)
	return numbers
}

func appliedMigrations(t *testing.T, path string) []int64 {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(t.Context(), "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var versions []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return versions
}

var tokenLine = regexp.MustCompile(`(?m)^[A-Za-z0-9_-]{43,}$`)

func initWithLogBuffer(t *testing.T, home string) (stdout, stderr, logs string) {
	t.Helper()
	var out, errOut, logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	code := run([]string{"init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"},
		strings.NewReader(""), &out, &errOut, logger)
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, errOut.String())
	}
	return out.String(), errOut.String(), logBuf.String()
}

func TestInit_SetsUpTheHomeOnARetryAfterAFailedRun(t *testing.T) {
	// Given a home where a first init failed because a folder stood where the database goes
	home := t.TempDir()
	dbPath := filepath.Join(home, "schematicx.db")
	if err := os.Mkdir(dbPath, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	if code, _, stderr := runCommand("init", "--home", home, "--repo", repo, "--github", "acme/widgets", "--yes"); code != 1 {
		t.Fatalf("first init = %d, stderr %q; want 1", code, stderr)
	}
	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}

	// When running init again
	code, stdout, stderr := runCommand("init", "--home", home, "--repo", repo, "--github", "acme/widgets", "--yes")

	// Then it sets up the home and prints a token
	if code != 0 {
		t.Fatalf("second init = %d, stderr %q; want 0", code, stderr)
	}
	if tokenLine.FindString(stdout) == "" {
		t.Errorf("stdout %q holds no token line", stdout)
	}
}

func TestInit_PrintsTheAccessTokenWhoseHashIsStored(t *testing.T) {
	// Given an empty home
	home := t.TempDir()

	// When running init
	stdout, _, _ := initWithLogBuffer(t, home)

	// Then stdout holds the token, whose hash is in the database, and the line naming token reset
	token := tokenLine.FindString(stdout)
	if token == "" {
		t.Fatalf("stdout %q holds no token line", stdout)
	}
	s, err := sqlite.Open(t.Context(), filepath.Join(home, "schematicx.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = s.Close() }()
	stored, err := s.AccessTokenHash(t.Context())
	if err != nil {
		t.Fatalf("read hash: %v", err)
	}
	if stored != access.Hash(token) {
		t.Errorf("stored hash %s, want %s", stored, access.Hash(token))
	}
	if !strings.Contains(stdout, "schematicx token reset") {
		t.Errorf("stdout %q does not name schematicx token reset", stdout)
	}
}

func TestInit_WritesTheAccessTokenNowhereButStdout(t *testing.T) {
	// Given an empty home
	home := t.TempDir()

	// When running init, which closes the store before returning
	stdout, stderr, logs := initWithLogBuffer(t, home)

	// Then no file under the home, nor stderr, nor the log holds the token
	token := tokenLine.FindString(stdout)
	if token == "" {
		t.Fatalf("stdout %q holds no token line", stdout)
	}
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(token)) {
			t.Errorf("%s holds the token", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk home: %v", err)
	}
	if strings.Contains(stderr, token) {
		t.Errorf("stderr holds the token")
	}
	if logs == "" {
		t.Fatal("the logger wrote nothing, so it cannot show the token stays out of the log")
	}
	if strings.Contains(logs, token) {
		t.Errorf("the log holds the token")
	}
}

func storedTokenHash(t *testing.T, home string) string {
	t.Helper()
	s, err := sqlite.Open(t.Context(), filepath.Join(home, "schematicx.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = s.Close() }()
	hash, err := s.AccessTokenHash(t.Context())
	if err != nil {
		t.Fatalf("read hash: %v", err)
	}
	return hash
}

func mustInit(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := runCommand(append([]string{"init"}, args...)...)
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	return stdout
}

func TestInit_SecondRunChangesNothingAndPrintsNoToken(t *testing.T) {
	// Given a home that init has set up
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	firstToken := tokenLine.FindString(mustInit(t, args...))
	if firstToken == "" {
		t.Fatal("the first init printed no token")
	}
	configPath := filepath.Join(home, "config.yaml")
	configBefore, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	infoBefore, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	hashBefore := storedTokenHash(t, home)

	// When running init again with the same flags
	stdout := mustInit(t, args...)

	// Then config.yaml and the stored hash are unchanged, and stdout says so without a token
	configAfter, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(configBefore, configAfter) {
		t.Errorf("config.yaml changed:\nbefore %q\nafter  %q", configBefore, configAfter)
	}
	infoAfter, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !infoAfter.ModTime().Equal(infoBefore.ModTime()) {
		t.Errorf("config.yaml mod time %v, want %v", infoAfter.ModTime(), infoBefore.ModTime())
	}
	if got := storedTokenHash(t, home); got != hashBefore {
		t.Errorf("stored hash %s, want unchanged %s", got, hashBefore)
	}
	if !strings.Contains(stdout, "already set up") || !strings.Contains(stdout, home) || !strings.Contains(stdout, "--force") {
		t.Errorf("stdout %q does not say %s is already set up and name --force", stdout, home)
	}
	if strings.Contains(stdout, firstToken) || tokenLine.MatchString(stdout) {
		t.Errorf("stdout %q holds a token", stdout)
	}
}

func TestInit_ForceReplacesTheToken(t *testing.T) {
	// Given a home that init has set up
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	firstToken := tokenLine.FindString(mustInit(t, args...))
	hashBefore := storedTokenHash(t, home)

	// When running init --force
	secondToken := tokenLine.FindString(mustInit(t, append(args, "--force")...))

	// Then the stored hash is the new token's, and no longer the first token's
	if secondToken == "" {
		t.Fatal("init --force printed no token")
	}
	got := storedTokenHash(t, home)
	if got == hashBefore {
		t.Errorf("stored hash unchanged")
	}
	if got != access.Hash(secondToken) {
		t.Errorf("stored hash %s, want the new token's %s", got, access.Hash(secondToken))
	}
	if got == access.Hash(firstToken) {
		t.Errorf("the first token still matches the stored hash")
	}
}

func TestInit_ForceRewritesTheConfigFromTheFlags(t *testing.T) {
	// Given a home that init has set up for one repository
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	repo := t.TempDir()

	// When running init --force naming another repository
	mustInit(t, "--home", home, "--repo", repo, "--github", "acme/gadgets", "--yes", "--force")

	// Then config.yaml names the new repository
	got, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	want := []config.Repo{{Path: repo, GitHub: "acme/gadgets"}}
	if diff := cmp.Diff(want, got.Repos); diff != "" {
		t.Errorf("repos (-want +got):\n%s", diff)
	}
}

func TestInit_ForceLeavesFilesInTheDefinitionFolder(t *testing.T) {
	// Given a home that init has set up, with a file in its definition folder
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	mustInit(t, args...)
	writeFile(t, filepath.Join(home, "definition"), "factory.yaml", "name: widgets\n")

	// When running init --force
	mustInit(t, append(args, "--force")...)

	// Then the file is still there with its content
	data, err := os.ReadFile(filepath.Join(home, "definition", "factory.yaml"))
	if err != nil {
		t.Fatalf("definition file: %v", err)
	}
	if string(data) != "name: widgets\n" {
		t.Errorf("definition file %q, want %q", data, "name: widgets\n")
	}
}

func TestInit_ExampleMinimalCopiesTheExampleIntoTheDefinitionFolder(t *testing.T) {
	// Given an empty home
	home := t.TempDir()

	// When running init --example minimal
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--example", "minimal", "--yes")

	// Then the definition folder holds the example's files byte for byte, and reads as a definition
	for _, rel := range []string{"factories/minimal/factory.yaml", "factories/minimal/stations/answer.md"} {
		want, err := os.ReadFile(filepath.Join("..", "..", "examples", "minimal", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(home, "definition", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("copied %s: %v", rel, err)
		}
		if !bytes.Equal(want, got) {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if _, err := definition.Read(filepath.Join(home, "definition")); err != nil {
		t.Errorf("read definition: %v", err)
	}
}

type failingFS struct {
	fs.FS
	fail string
}

func (f failingFS) Open(name string) (fs.File, error) {
	if name == f.fail {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return f.FS.Open(name)
}

const failingExampleFile = "minimal/factories/minimal/stations/answer.md"

func failExampleCopy(t *testing.T) func() {
	t.Helper()
	realFS := exampleFS
	restore := func() { exampleFS = realFS }
	t.Cleanup(restore)
	exampleFS = failingFS{FS: realFS, fail: failingExampleFile}
	return restore
}

func TestInit_AFailedExampleCopyLeavesTheDefinitionFolderEmpty(t *testing.T) {
	// Given an empty home and an example source that fails on its second file
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	failExampleCopy(t)

	// When running init --yes
	code, _, stderr := runCommand(append([]string{"init"}, args...)...)

	// Then it exits 1, the definition folder is empty, the home holds no staging folder and no config.yaml
	if code != 1 {
		t.Fatalf("init = %d, stderr %q; want 1", code, stderr)
	}
	definitionEntries, err := os.ReadDir(filepath.Join(home, "definition"))
	if err != nil {
		t.Fatalf("read definition folder: %v", err)
	}
	if len(definitionEntries) != 0 {
		t.Errorf("definition folder holds %d entries, want none", len(definitionEntries))
	}
	homeEntries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range homeEntries {
		if entry.IsDir() && entry.Name() != "definition" {
			t.Errorf("home holds leftover folder %s", entry.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
		t.Errorf("stat config.yaml = %v, want not exist", err)
	}
}

func TestInit_RetryAfterAFailedExampleCopyCopiesTheWholeExample(t *testing.T) {
	// Given a home where init failed partway through copying the example
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	restore := failExampleCopy(t)
	if code, _, stderr := runCommand(append([]string{"init"}, args...)...); code != 1 {
		t.Fatalf("failing init = %d, stderr %q; want 1", code, stderr)
	}
	restore()

	// When retrying init --yes with a working example source
	mustInit(t, args...)

	// Then the example is copied whole, including the file the first copy failed on
	definition := filepath.Join(home, "definition")
	for _, name := range []string{"factories/minimal/factory.yaml", strings.TrimPrefix(failingExampleFile, "minimal/")} {
		if _, err := os.Stat(filepath.Join(definition, filepath.FromSlash(name))); err != nil {
			t.Errorf("copied %s: %v", name, err)
		}
	}
}

func TestInit_YesWithoutExampleOrDefinitionCopiesMinimal(t *testing.T) {
	// Given an empty home
	home := t.TempDir()

	// When running init --yes with neither --example nor --definition
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")

	// Then the minimal example is in the definition folder
	if _, err := os.Stat(filepath.Join(home, "definition", "factories", "minimal", "factory.yaml")); err != nil {
		t.Errorf("copied factory.yaml: %v", err)
	}
}

func TestInit_ExampleKeepsANonEmptyDefinitionFolder(t *testing.T) {
	// Given a home whose definition folder already holds a file
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	writeFile(t, filepath.Join(home, "definition"), "mine.yaml", "name: mine\n")

	// When running init --example minimal
	stdout := mustInit(t, append(args, "--example", "minimal")...)

	// Then nothing is copied and stdout says the existing definition was kept
	if _, err := os.Stat(filepath.Join(home, "definition", "factories")); !os.IsNotExist(err) {
		t.Errorf("factories copied: %v", err)
	}
	if !strings.Contains(stdout, "kept") {
		t.Errorf("stdout %q does not say the existing definition was kept", stdout)
	}
}

func TestInit_ReportsTheProblemOfAKeptDefinitionWithoutFactories(t *testing.T) {
	// Given a home whose definition folder holds only mine.yaml
	home := t.TempDir()
	defDir := filepath.Join(home, "definition")
	writeFile(t, defDir, "mine.yaml", "name: mine\n")

	// When running init --yes
	code, stdout, stderr := runCommand("init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")

	// Then init exits 0, prints a token, copies nothing and stderr names the definition folder
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	if tokenLine.FindString(stdout) == "" {
		t.Errorf("stdout %q holds no token line", stdout)
	}
	entries, err := os.ReadDir(defDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "mine.yaml" {
		t.Errorf("definition folder holds %v, want only mine.yaml", entries)
	}
	if !strings.Contains(stderr, defDir) {
		t.Errorf("stderr %q does not name the definition folder %s", stderr, defDir)
	}
}

func TestInit_ForceOverAKeptReadableDefinitionReportsNoProblem(t *testing.T) {
	// Given a home set up by init --yes with the minimal example
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	mustInit(t, args...)

	// When running init --force, which keeps the copied definition
	code, stdout, stderr := runCommand(append(append([]string{"init"}, args...), "--force")...)

	// Then init exits 0, keeps the definition and stderr holds no definition problem
	if code != 0 {
		t.Fatalf("init --force = %d, stderr %q; want 0", code, stderr)
	}
	if !strings.Contains(stdout, "kept") {
		t.Errorf("stdout %q does not say the existing definition was kept", stdout)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want no definition problem", stderr)
	}
}

func TestInit_DefinitionRecordsTheAbsolutePathAndCopiesNothing(t *testing.T) {
	// Given an empty home and a definition folder elsewhere
	home := t.TempDir()
	defDir := t.TempDir()

	// When running init --definition with that folder
	code, _, stderr := runCommand("init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets",
		"--definition", defDir, "--yes")

	// Then config.yaml points at the folder and the home's definition folder holds no files
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	got, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if got.Definition != defDir {
		t.Errorf("definition = %q, want %q", got.Definition, defDir)
	}
	entries, err := os.ReadDir(filepath.Join(home, "definition"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("home definition folder holds %d entries, want none", len(entries))
	}
}

func TestInit_DefinitionThatDoesNotReadPrintsProblemsAndStillSucceeds(t *testing.T) {
	// Given a definition folder with no factories
	home := t.TempDir()
	defDir := t.TempDir()

	// When running init --definition with that folder
	code, stdout, stderr := runCommand("init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets",
		"--definition", defDir, "--yes")

	// Then init exits 0 with the token printed, and stderr names the folder
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	if tokenLine.FindString(stdout) == "" {
		t.Errorf("stdout %q holds no token", stdout)
	}
	if !strings.Contains(stderr, defDir) {
		t.Errorf("stderr %q does not name %s", stderr, defDir)
	}
}

func TestInit_RejectsAnUnknownExampleListingTheAvailableOnes(t *testing.T) {
	// Given an example name that does not exist
	home := filepath.Join(t.TempDir(), "home")

	// When running init --example nope
	code, _, stderr := runCommand("init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets",
		"--example", "nope", "--yes")

	// Then it exits 2 naming minimal and creates no home
	if code != 2 || !strings.Contains(stderr, "minimal") {
		t.Errorf("init = %d, stderr %q; want 2 naming minimal", code, stderr)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("home exists: %v", err)
	}
}

func TestInit_RejectsBothExampleAndDefinition(t *testing.T) {
	// Given both --example and --definition
	home := filepath.Join(t.TempDir(), "home")

	// When running init with both
	code, _, stderr := runCommand("init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets",
		"--example", "minimal", "--definition", t.TempDir(), "--yes")

	// Then it exits 2 and creates no home
	if code != 2 {
		t.Errorf("init = %d, stderr %q; want 2", code, stderr)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("home exists: %v", err)
	}
}

func holdInitLock(t *testing.T, home string) func() {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(home, ".init.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
	t.Cleanup(release)
	return release
}

func TestInit_RefusesWhileAnotherInitHoldsTheLock(t *testing.T) {
	// Given an empty home whose init lock another process holds
	home := t.TempDir()
	holdInitLock(t, home)

	// When running init
	code, stdout, stderr := runCommand("init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")

	// Then it exits 1 naming the home, and creates no config, database or token
	if code != 1 {
		t.Fatalf("init = %d, stderr %q; want 1", code, stderr)
	}
	if !strings.Contains(stderr, home) || !strings.Contains(stderr, "another schematicx init is running") {
		t.Errorf("stderr %q does not say another init is running for %s", stderr, home)
	}
	for _, name := range []string{"config.yaml", "schematicx.db"} {
		if _, err := os.Stat(filepath.Join(home, name)); !os.IsNotExist(err) {
			t.Errorf("%s exists: %v", name, err)
		}
	}
	if tokenLine.MatchString(stdout) {
		t.Errorf("stdout %q holds a token", stdout)
	}
}

func TestInit_ForceRefusesWhileAnotherInitHoldsTheLockAndKeepsTheHome(t *testing.T) {
	// Given a set-up home whose init lock another process holds
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	mustInit(t, args...)
	configPath := filepath.Join(home, "config.yaml")
	configBefore, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	hashBefore := storedTokenHash(t, home)
	holdInitLock(t, home)

	// When running init --force
	code, _, stderr := runCommand(append([]string{"init", "--force"}, args...)...)

	// Then it exits 1 and the config and stored hash are unchanged
	if code != 1 {
		t.Fatalf("init --force = %d, stderr %q; want 1", code, stderr)
	}
	configAfter, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(configBefore, configAfter) {
		t.Errorf("config.yaml changed:\nbefore %q\nafter  %q", configBefore, configAfter)
	}
	if got := storedTokenHash(t, home); got != hashBefore {
		t.Errorf("stored hash %s, want unchanged %s", got, hashBefore)
	}
}

func TestInit_SetsUpTheHomeOnceTheLockIsReleased(t *testing.T) {
	// Given a home whose init lock was held and then released
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"}
	release := holdInitLock(t, home)
	if code, _, stderr := runCommand(append([]string{"init"}, args...)...); code != 1 {
		t.Fatalf("locked init = %d, stderr %q; want 1", code, stderr)
	}
	release()

	// When running init, then init again
	first := mustInit(t, args...)
	second := mustInit(t, args...)

	// Then the first sets up the home with a token and the second says it is already set up
	if tokenLine.FindString(first) == "" {
		t.Errorf("stdout %q holds no token line", first)
	}
	if !strings.Contains(second, "already set up") {
		t.Errorf("second stdout %q does not say already set up", second)
	}
}

func TestInit_ForceRefusesToMigrateWhileAServerHoldsTheHome(t *testing.T) {
	// Given a set-up home whose database lacks the latest migration, and another process holding its server lock
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes", "--force"}
	mustInit(t, args...)
	database := filepath.Join(home, "schematicx.db")
	sqlitetest.WriteOneMigrationBehind(t, database)
	before := sqlitetest.LatestMigration(t, database)
	holdServerLock(t, home)

	// When running init --force on it
	code, stdout, stderr := runCommand(append([]string{"init"}, args...)...)

	// Then it exits 1 saying a running schematicx holds the home, prints no token, and leaves the database as it was
	if code != 1 || !strings.Contains(stderr, "a running schematicx holds home "+home) {
		t.Errorf("init = %d, stderr %q; want 1 saying a running schematicx holds home %s", code, stderr, home)
	}
	if tokenLine.MatchString(stdout) {
		t.Errorf("stdout %q holds a token", stdout)
	}
	if got := sqlitetest.LatestMigration(t, database); got != before {
		t.Errorf("latest migration = %d, want unchanged %d", got, before)
	}
}

func TestInit_ForceReplacesTheTokenOnAFullyMigratedDatabaseWhileAServerHoldsTheHome(t *testing.T) {
	// Given a set-up home whose database is fully migrated, and another process holding its server lock
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes", "--force"}
	mustInit(t, args...)
	holdServerLock(t, home)

	// When running init --force on it
	token := tokenLine.FindString(mustInit(t, args...))

	// Then the stored hash is the new token's
	if token == "" || storedTokenHash(t, home) != access.Hash(token) {
		t.Errorf("stored hash is not the hash of the printed token %q", token)
	}
}

func TestInit_ForceMigratesADatabaseThatIsBehindWhenNoServerHoldsTheHome(t *testing.T) {
	// Given a set-up home whose database lacks the latest migration, and no server
	home := t.TempDir()
	args := []string{"--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes", "--force"}
	mustInit(t, args...)
	database := filepath.Join(home, "schematicx.db")
	sqlitetest.WriteOneMigrationBehind(t, database)

	// When running init --force on it
	mustInit(t, args...)

	// Then the database has every migration
	if diff := cmp.Diff(migrationFileNumbers(t), appliedMigrations(t, database)); diff != "" {
		t.Errorf("applied migrations (-want +got):\n%s", diff)
	}
}
