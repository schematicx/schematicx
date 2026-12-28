package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// FactoryLayout returns the stored overview-map layout document of the factory, or an error wrapping ErrNotFound when
// none is stored.
func (s *Store) FactoryLayout(ctx context.Context, factory string) (string, error) {
	layout, err := New(s.reader).FactoryLayout(ctx, factory)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read layout of factory %s: %w", factory, ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("read layout of factory %s: %w", factory, err)
	}
	return layout, nil
}

// SaveFactoryLayout stores the layout document of the factory, replacing any earlier one.
func (s *Store) SaveFactoryLayout(ctx context.Context, factory, layout string, now time.Time) error {
	err := New(s.writer).SaveFactoryLayout(ctx, SaveFactoryLayoutParams{
		Factory: factory, Layout: layout, UpdatedAt: now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("save layout of factory %s: %w", factory, err)
	}
	return nil
}

// DeleteFactoryLayout forgets the layout document of the factory; it does nothing when none is stored.
func (s *Store) DeleteFactoryLayout(ctx context.Context, factory string) error {
	if err := New(s.writer).DeleteFactoryLayout(ctx, factory); err != nil {
		return fmt.Errorf("delete layout of factory %s: %w", factory, err)
	}
	return nil
}

// UpdateFactoryLayout replaces the stored layout document of the factory with what change makes of it, in one
// transaction, so no other write lands between the read and the write. When none is stored change gets "". It stores
// nothing when change fails or answers its input unchanged.
func (s *Store) UpdateFactoryLayout(ctx context.Context, factory string, now time.Time,
	change func(layout string) (string, error),
) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("update layout of factory %s: %w", factory, err)
	}
	q := New(tx)
	current, err := q.FactoryLayout(ctx, factory)
	if errors.Is(err, sql.ErrNoRows) {
		current = ""
	} else if err != nil {
		return errors.Join(fmt.Errorf("update layout of factory %s: read: %w", factory, err), tx.Rollback())
	}
	changed, err := change(current)
	if err != nil {
		return errors.Join(fmt.Errorf("update layout of factory %s: %w", factory, err), tx.Rollback())
	}
	if changed == current {
		return tx.Rollback()
	}
	err = q.SaveFactoryLayout(ctx, SaveFactoryLayoutParams{
		Factory: factory, Layout: changed, UpdatedAt: now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return errors.Join(fmt.Errorf("update layout of factory %s: write: %w", factory, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("update layout of factory %s: commit: %w", factory, err)
	}
	return nil
}
