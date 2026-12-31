package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/sqlite/migrations"
)

var migrationFiles fs.FS = migrations.Files

// Must match the table in internal/sqlite/migrations/0001_init.sql, which declares it for sqlc.
const createSchemaMigrations = `CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    applied_at TEXT NOT NULL
)`

// NewerDatabaseError is returned when opening a database that holds a migration numbered above every migration this
// binary knows, meaning a newer version wrote it.
type NewerDatabaseError struct {
	// Database is the highest migration recorded in the database.
	Database int64
	// Known is the highest migration this binary has, 0 when it has none.
	Known int64
}

func (e *NewerDatabaseError) Error() string {
	return fmt.Sprintf("database is at migration %d but this version knows migrations up to %d: "+
		"restore the backup made before the update, or start the newer version", e.Database, e.Known)
}

type migration struct {
	version int64
	name    string
	sql     string
}

// loadMigrations reads the files named NNNN_name.sql at the root of fsys, sorted by number.
func loadMigrations(fsys fs.FS) ([]migration, error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	ms := make([]migration, 0, len(names))
	for _, name := range names {
		prefix, _, ok := strings.Cut(path.Base(name), "_")
		if !ok {
			return nil, fmt.Errorf("migration %s: name is not NNNN_name.sql", name)
		}
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil || version <= 0 {
			return nil, fmt.Errorf("migration %s: name does not start with a positive number", name)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", name, err)
		}
		ms = append(ms, migration{version: version, name: name, sql: string(data)})
	}
	slices.SortFunc(ms, func(a, b migration) int { return cmp.Compare(a.version, b.version) })
	for i := 1; i < len(ms); i++ {
		if ms[i].version == ms[i-1].version {
			return nil, fmt.Errorf("migrations %s and %s share number %d", ms[i-1].name, ms[i].name, ms[i].version)
		}
	}
	return ms, nil
}

// migrate refuses, with a *NewerDatabaseError and before applying anything, a database at a migration above the
// highest in fsys. Otherwise it applies, in order, each migration numbered above the highest one recorded, each in its
// own transaction, and returns how many it applied. When some migration is pending and mayMigrate is not nil, it asks
// mayMigrate first, applies nothing when it fails, and calls the release it returns once migrating ends.
func migrate(ctx context.Context, db *sql.DB, fsys fs.FS, mayMigrate func() (release func(), err error)) (int, error) {
	ms, err := loadMigrations(fsys)
	if err != nil {
		return 0, err
	}
	var known int64
	if len(ms) > 0 {
		known = ms[len(ms)-1].version
	}
	latest, err := readLatestMigration(ctx, db, known)
	if err != nil {
		return 0, err
	}
	if latest < known && mayMigrate != nil {
		release, err := mayMigrate()
		if err != nil {
			// Another process may have finished migrating since the first read, leaving nothing to do.
			if again, readErr := readLatestMigration(ctx, db, known); readErr != nil || again < known {
				return 0, errors.Join(fmt.Errorf("database is at migration %d of %d: %w", latest, known, err), readErr)
			}
			return 0, nil
		}
		defer release()
		// Another process may have migrated between the first read and mayMigrate.
		if latest, err = readLatestMigration(ctx, db, known); err != nil {
			return 0, err
		}
	}
	if _, err := db.ExecContext(ctx, createSchemaMigrations); err != nil {
		return 0, fmt.Errorf("create schema_migrations: %w", err)
	}
	applied := 0
	for _, m := range ms {
		if m.version <= latest {
			continue
		}
		if err := apply(ctx, db, m); err != nil {
			return applied, err
		}
		applied++
	}
	return applied, nil
}

// readLatestMigration reads the highest recorded migration, 0 when schema_migrations does not exist yet.
func readLatestMigration(ctx context.Context, db *sql.DB, known int64) (int64, error) {
	var tables int
	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'").Scan(&tables); err != nil {
		return 0, fmt.Errorf("look for schema_migrations: %w", err)
	}
	if tables == 0 {
		return 0, nil
	}
	latest, err := New(db).LatestMigration(ctx)
	if err != nil {
		return 0, fmt.Errorf("read latest migration: %w", err)
	}
	if latest > known {
		return 0, &NewerDatabaseError{Database: latest, Known: known}
	}
	return latest, nil
}

func apply(ctx context.Context, db *sql.DB, m migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("apply migration %s: %w", m.name, err)
	}
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return errors.Join(fmt.Errorf("apply migration %s: %w", m.name, err), tx.Rollback())
	}
	record := RecordMigrationParams{Version: m.version, AppliedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := New(tx).RecordMigration(ctx, record); err != nil {
		return errors.Join(fmt.Errorf("record migration %s: %w", m.name, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", m.name, err)
	}
	return nil
}
