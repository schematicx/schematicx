package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"
)

func embeddedMigrationNumbers(t *testing.T) []int64 {
	t.Helper()
	ms, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatalf("load embedded migrations: %v", err)
	}
	if len(ms) == 0 {
		t.Fatal("no embedded migrations")
	}
	numbers := make([]int64, len(ms))
	for i, m := range ms {
		numbers[i] = m.version
	}
	return numbers
}

func openFS(t *testing.T, path string, fsys fs.FS) (*Store, int) {
	t.Helper()
	s, applied, err := open(t.Context(), path, fsys)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, applied
}

func appliedVersions(t *testing.T, s *Store) []int64 {
	t.Helper()
	versions, err := New(s.reader).AppliedMigrations(t.Context())
	if err != nil {
		t.Fatalf("applied migrations: %v", err)
	}
	return versions
}

func TestOpen_FirstOpenAppliesEveryEmbeddedMigrationOnce(t *testing.T) {
	// Given a path to a database file that does not exist yet
	path := filepath.Join(t.TempDir(), "schematicx.db")

	// When opening the store
	s, applied := openFS(t, path, migrationFiles)

	// Then schema_migrations holds every embedded migration number exactly once
	want := embeddedMigrationNumbers(t)
	if diff := cmp.Diff(want, appliedVersions(t, s)); diff != "" {
		t.Errorf("applied versions (-want +got):\n%s", diff)
	}
	if applied != len(want) {
		t.Errorf("applied = %d, want %d", applied, len(want))
	}
}

func TestOpen_SecondOpenAppliesNoMigration(t *testing.T) {
	// Given a database file that was opened, migrated and closed
	path := filepath.Join(t.TempDir(), "schematicx.db")
	first, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening the same file again
	s, applied := openFS(t, path, migrationFiles)

	// Then no migration is applied and each number is still recorded once
	if applied != 0 {
		t.Errorf("applied = %d, want 0", applied)
	}
	if diff := cmp.Diff(embeddedMigrationNumbers(t), appliedVersions(t, s)); diff != "" {
		t.Errorf("applied versions (-want +got):\n%s", diff)
	}
}

func TestOpen_CreatesTheFileAtAPathWithURICharacters(t *testing.T) {
	// Given a path whose file name holds a # and a ?
	dir := t.TempDir()
	path := filepath.Join(dir, "a#b?c.db")

	// When opening the store
	openFS(t, path, migrationFiles)

	// Then the database is that exact file
	if _, err := os.Stat(path); err != nil {
		t.Errorf("stat %s: %v", path, err)
	}
}

func TestOpen_SetsThePragmasOnBothPools(t *testing.T) {
	// Given a freshly opened store
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)

	pools := map[string]*sql.DB{"writer": s.writer, "reader": s.reader}
	for name, db := range pools {
		// When reading the pragmas back
		var journal string
		var foreignKeys, busyTimeout, synchronous int
		ctx := t.Context()
		if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal); err != nil {
			t.Fatalf("%s journal_mode: %v", name, err)
		}
		if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
			t.Fatalf("%s foreign_keys: %v", name, err)
		}
		if err := db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
			t.Fatalf("%s busy_timeout: %v", name, err)
		}
		if err := db.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&synchronous); err != nil {
			t.Fatalf("%s synchronous: %v", name, err)
		}

		// Then they hold the values the store sets
		if journal != "wal" {
			t.Errorf("%s journal_mode = %q, want wal", name, journal)
		}
		if foreignKeys != 1 {
			t.Errorf("%s foreign_keys = %d, want 1", name, foreignKeys)
		}
		if busyTimeout != 5000 {
			t.Errorf("%s busy_timeout = %d, want 5000", name, busyTimeout)
		}
		if synchronous != 1 {
			t.Errorf("%s synchronous = %d, want 1 (NORMAL)", name, synchronous)
		}
	}
}

func TestOpen_WriterPoolHasAtMostOneOpenConnection(t *testing.T) {
	// Given a freshly opened store
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)

	// When reading the writer pool's limits
	maxOpen := s.writer.Stats().MaxOpenConnections

	// Then it allows one open connection
	if maxOpen != 1 {
		t.Errorf("writer MaxOpenConnections = %d, want 1", maxOpen)
	}
}

func TestOpen_AppliesMigrationsInNumericOrder(t *testing.T) {
	// Given migration 0002 that inserts into a table only 0001 creates, listed out of order
	fsys := fstest.MapFS{
		"0002_seed.sql":  {Data: []byte("INSERT INTO things (name) VALUES ('first');")},
		"0001_init.sql":  {Data: []byte("CREATE TABLE things (name TEXT NOT NULL);")},
		"README.txt":     {Data: []byte("not a migration")},
		"0010_more.sql":  {Data: []byte("INSERT INTO things (name) VALUES ('tenth');")},
		"0003_other.sql": {Data: []byte("INSERT INTO things (name) VALUES ('third');")},
	}

	// When opening a new database with them
	s, applied := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), fsys)

	// Then all four apply in numeric order and each number is recorded once
	if applied != 4 {
		t.Errorf("applied = %d, want 4", applied)
	}
	if diff := cmp.Diff([]int64{1, 2, 3, 10}, appliedVersions(t, s)); diff != "" {
		t.Errorf("applied versions (-want +got):\n%s", diff)
	}
	rows, err := s.reader.QueryContext(t.Context(), "SELECT name FROM things ORDER BY rowid")
	if err != nil {
		t.Fatalf("query things: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if diff := cmp.Diff([]string{"first", "third", "tenth"}, names); diff != "" {
		t.Errorf("things (-want +got):\n%s", diff)
	}
}

func TestOpen_AppliesOnlyMigrationsNewerThanTheLatestRecorded(t *testing.T) {
	// Given a database migrated with 0001, then a source that adds 0002
	path := filepath.Join(t.TempDir(), "schematicx.db")
	first := fstest.MapFS{"0001_init.sql": {Data: []byte("CREATE TABLE things (name TEXT NOT NULL);")}}
	s, _, err := open(t.Context(), path, first)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	second := fstest.MapFS{
		"0001_init.sql": first["0001_init.sql"],
		"0002_seed.sql": {Data: []byte("INSERT INTO things (name) VALUES ('first');")},
	}

	// When opening it again with both
	s, applied := openFS(t, path, second)

	// Then only 0002 is applied
	if applied != 1 {
		t.Errorf("applied = %d, want 1", applied)
	}
	if diff := cmp.Diff([]int64{1, 2}, appliedVersions(t, s)); diff != "" {
		t.Errorf("applied versions (-want +got):\n%s", diff)
	}
}

func TestOpen_FailsNamingTheMigrationWithInvalidSQLAndDoesNotRecordIt(t *testing.T) {
	// Given migration 0002 with invalid SQL after a valid 0001
	path := filepath.Join(t.TempDir(), "schematicx.db")
	fsys := fstest.MapFS{
		"0001_init.sql":   {Data: []byte("CREATE TABLE things (name TEXT NOT NULL);")},
		"0002_broken.sql": {Data: []byte("CREATE TABEL nope (;")},
	}

	// When opening a new database with them
	_, _, err := open(t.Context(), path, fsys)

	// Then Open fails naming the file, and only 0001 is recorded
	if err == nil {
		t.Fatal("open succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "0002_broken.sql") {
		t.Errorf("error %q does not name 0002_broken.sql", err)
	}
	s, _ := openFS(t, path, fstest.MapFS{"0001_init.sql": fsys["0001_init.sql"]})
	if diff := cmp.Diff([]int64{1}, appliedVersions(t, s)); diff != "" {
		t.Errorf("applied versions (-want +got):\n%s", diff)
	}
}

func TestOpen_RejectsTwoMigrationsWithTheSameNumber(t *testing.T) {
	// Given two migration files numbered 0001
	fsys := fstest.MapFS{
		"0001_a.sql": {Data: []byte("CREATE TABLE a (x INTEGER);")},
		"0001_b.sql": {Data: []byte("CREATE TABLE b (x INTEGER);")},
	}

	// When opening a new database with them
	_, _, err := open(t.Context(), filepath.Join(t.TempDir(), "schematicx.db"), fsys)

	// Then Open fails
	if err == nil {
		t.Fatal("open succeeded, want an error for duplicate numbers")
	}
}

// schemaAndVersions reads, through a fresh pool, the SQL of every schema object and the recorded migration versions.
func schemaAndVersions(t *testing.T, path string) ([]string, []int64) {
	t.Helper()
	db, err := openPool(t.Context(), path, true)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(t.Context(),
		"SELECT type || ' ' || name || ' ' || COALESCE(sql, '') FROM sqlite_master ORDER BY type, name")
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var schema []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatalf("scan schema: %v", err)
		}
		schema = append(schema, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("schema rows: %v", err)
	}
	versions, err := New(db).AppliedMigrations(t.Context())
	if err != nil {
		t.Fatalf("applied migrations: %v", err)
	}
	return schema, versions
}

func TestOpen_RefusesADatabaseWithAMigrationThisVersionDoesNotKnow(t *testing.T) {
	// Given a database migrated by a newer version with one migration above this version's last
	path := filepath.Join(t.TempDir(), "schematicx.db")
	numbers := embeddedMigrationNumbers(t)
	known := numbers[len(numbers)-1]
	newer := fstest.MapFS{}
	if err := fs.WalkDir(migrationFiles, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(migrationFiles, name)
		newer[name] = &fstest.MapFile{Data: data}
		return err
	}); err != nil {
		t.Fatalf("copy migrations: %v", err)
	}
	newer[fmt.Sprintf("%04d_newer.sql", known+1)] = &fstest.MapFile{Data: []byte("CREATE TABLE newer (x INTEGER);")}
	s, _, err := open(t.Context(), path, newer)
	if err != nil {
		t.Fatalf("open with the newer migrations: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	schemaBefore, versionsBefore := schemaAndVersions(t, path)

	// When this version opens it
	_, _, err = open(t.Context(), path, migrationFiles)

	// Then it refuses with a NewerDatabaseError naming both numbers, and leaves the database as it was
	var newerErr *NewerDatabaseError
	if !errors.As(err, &newerErr) {
		t.Fatalf("open error = %v, want a *NewerDatabaseError", err)
	}
	if newerErr.Database != known+1 || newerErr.Known != known {
		t.Errorf("error = %+v, want database %d and known %d", newerErr, known+1, known)
	}
	for _, n := range []int64{known + 1, known} {
		if !strings.Contains(err.Error(), strconv.FormatInt(n, 10)) {
			t.Errorf("error %q does not name %d", err, n)
		}
	}
	schemaAfter, versionsAfter := schemaAndVersions(t, path)
	if diff := cmp.Diff(versionsBefore, versionsAfter); diff != "" {
		t.Errorf("applied versions (-before +after):\n%s", diff)
	}
	if diff := cmp.Diff(schemaBefore, schemaAfter); diff != "" {
		t.Errorf("schema (-before +after):\n%s", diff)
	}
}

func TestOpen_RefusesANewerDatabaseWhenThisVersionHasNoMigrations(t *testing.T) {
	// Given a database at migration 0001
	path := filepath.Join(t.TempDir(), "schematicx.db")
	first := fstest.MapFS{"0001_init.sql": {Data: []byte("CREATE TABLE things (name TEXT NOT NULL);")}}
	s, _, err := open(t.Context(), path, first)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When a version with no migrations opens it
	_, _, err = open(t.Context(), path, fstest.MapFS{})

	// Then it refuses, knowing migrations up to 0
	var newerErr *NewerDatabaseError
	if !errors.As(err, &newerErr) || newerErr.Database != 1 || newerErr.Known != 0 {
		t.Errorf("open error = %v, want a NewerDatabaseError at 1 knowing 0", err)
	}
}
