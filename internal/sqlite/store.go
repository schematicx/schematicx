// Package sqlite keeps the application's state in one SQLite file: it opens the file, applies the embedded migrations
// and runs the queries sqlc generates.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// Store holds the two pools on one database file: a single-connection writer, so writes never wait on each other with
// "database is locked", and a reader pool.
type Store struct {
	writer *sql.DB
	reader *sql.DB
}

// Open opens or creates the database file at path, applies every embedded migration not yet applied and returns the
// store. Close it when done.
func Open(ctx context.Context, path string) (*Store, error) {
	s, _, err := open(ctx, path, migrationFiles)
	return s, err
}

// OpenUnlessMigrating is Open for a caller that may not always migrate: when some embedded migration is not yet
// applied, it calls mayMigrate first and applies none when mayMigrate fails. The open then fails, unless another
// process has applied every migration in the meantime: then it opens. It calls the release mayMigrate returns once
// migrating ends. On a fully migrated database it never calls mayMigrate.
func OpenUnlessMigrating(ctx context.Context, path string, mayMigrate func() (release func(), err error)) (*Store, error) {
	s, _, err := openAsking(ctx, path, migrationFiles, mayMigrate)
	return s, err
}

func open(ctx context.Context, path string, migrations fs.FS) (*Store, int, error) {
	return openAsking(ctx, path, migrations, nil)
}

func openAsking(ctx context.Context, path string, migrations fs.FS, mayMigrate func() (func(), error)) (*Store, int, error) {
	writer, err := openPool(ctx, path, false)
	if err != nil {
		return nil, 0, err
	}
	writer.SetMaxOpenConns(1)
	applied, err := migrate(ctx, writer, migrations, mayMigrate)
	if err != nil {
		return nil, 0, errors.Join(err, writer.Close())
	}
	reader, err := openPool(ctx, path, true)
	if err != nil {
		return nil, 0, errors.Join(err, writer.Close())
	}
	return &Store{writer: writer, reader: reader}, applied, nil
}

func openPool(ctx context.Context, path string, readOnly bool) (*sql.DB, error) {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "synchronous(NORMAL)")
	if readOnly {
		q.Add("_pragma", "query_only(ON)")
	} else {
		// Take the write lock at BEGIN, so a transaction never fails upgrading from a read to a write lock.
		q.Set("_txlock", "immediate")
	}
	uri := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: q.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("open database %s: %w", path, err), db.Close())
	}
	return db, nil
}

// Close closes both pools.
func (s *Store) Close() error {
	return errors.Join(s.reader.Close(), s.writer.Close())
}
