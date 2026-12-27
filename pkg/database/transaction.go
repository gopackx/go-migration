package database

import (
	"database/sql"
	"fmt"
)

// TxFunc is a function that executes within a database transaction.
type TxFunc func(tx *sql.Tx) error

// WithTransaction begins a transaction, calls fn, commits on nil return,
// and rolls back on error or panic. If commit fails, it attempts a rollback and
// returns a descriptive error.
func WithTransaction(db *sql.DB, fn TxFunc) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin: %w: %w", ErrTransactionFailed, err)
	}
	// End the transaction if fn panics; after a Commit or a Rollback this does
	// nothing.
	defer func() { _ = tx.Rollback() }()

	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return fmt.Errorf("rollback after error: %w: fn error: %w, rollback error: %w", ErrTransactionFailed, err, rbErr)
		}
		return err
	}

	if err := tx.Commit(); err != nil {
		rbErr := tx.Rollback()
		if rbErr != nil && rbErr != sql.ErrTxDone {
			return fmt.Errorf("rollback after commit failure: %w: commit error: %w, rollback error: %w", ErrTransactionFailed, err, rbErr)
		}
		return fmt.Errorf("commit: %w: %w", ErrTransactionFailed, err)
	}

	return nil
}
