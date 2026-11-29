package repo

import (
	"context"
	"fmt"
)

// ReserveLoginAttempt records one attempt under key at the given time
// unless key already holds limit attempts after since (unix seconds). It
// reports whether the attempt was recorded and, when it was not, the
// oldest attempt still counted, from which the caller derives how long
// the key stays blocked. A refused attempt writes nothing, so it does not
// push the block further out.
//
// Count and insert are one write transaction, so no two connections or
// processes can both see room for the last slot. The same transaction
// also drops every attempt at or before since, for all keys, so the table
// stays bounded without a separate sweep.
func (s *Store) ReserveLoginAttempt(ctx context.Context, key string, at, since int64, limit int) (reserved bool, oldest int64, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, fmt.Errorf("repo: ReserveLoginAttempt begin: %w", err)
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()
	// The prune runs first because it is a write: it takes the database's
	// write lock before the count below is read. Were a read first, two
	// deferred transactions could count from the same snapshot, which is
	// the race this method exists to close.
	if _, err := tx.ExecContext(ctx, `DELETE FROM login_failures WHERE failed_at <= ?`, since); err != nil {
		return false, 0, fmt.Errorf("repo: ReserveLoginAttempt prune: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO login_failures (key_hash, failed_at)
		SELECT ?, ?
		WHERE (SELECT COUNT(*) FROM login_failures WHERE key_hash = ? AND failed_at > ?) < ?`,
		key, at, key, since, limit)
	if err != nil {
		return false, 0, fmt.Errorf("repo: ReserveLoginAttempt insert: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, 0, fmt.Errorf("repo: ReserveLoginAttempt rows: %w", err)
	}
	if n == 0 {
		if err := tx.QueryRowContext(ctx, `
			SELECT COALESCE(MIN(failed_at), 0) FROM login_failures
			WHERE key_hash = ? AND failed_at > ?`, key, since).Scan(&oldest); err != nil {
			return false, 0, fmt.Errorf("repo: ReserveLoginAttempt oldest: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, 0, fmt.Errorf("repo: ReserveLoginAttempt commit: %w", err)
	}
	tx = nil
	return n > 0, oldest, nil
}

// Idempotent: a key with no failures is not an error.
func (s *Store) ClearLoginFailures(ctx context.Context, key string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM login_failures WHERE key_hash = ?`, key); err != nil {
		return fmt.Errorf("repo: ClearLoginFailures: %w", err)
	}
	return nil
}
