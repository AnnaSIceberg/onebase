package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// BeginReadWithoutPostgresJIT opens a read-only PostgreSQL transaction for a
// report query. Closing it restores the connection setting even after cancellation.
func (db *DB) BeginReadWithoutPostgresJIT(ctx context.Context) (context.Context, func(), error) {
	tx, err := db.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return ctx, nil, fmt.Errorf("begin report read: %w", err)
	}
	close := func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanupCtx)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL jit = off"); err != nil {
		close()
		return ctx, nil, fmt.Errorf("disable PostgreSQL JIT for report query: %w", err)
	}
	return context.WithValue(ctx, txKey{}, tx), close, nil
}
