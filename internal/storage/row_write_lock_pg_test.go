//go:build integration

package storage

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTryLockRowForWrite_PostgresSkipsBusyRow(t *testing.T) {
	writer := connectPGForAdvisoryLock(t)
	job := connectPGForAdvisoryLock(t)
	ctx := context.Background()
	table := "try_row_lock_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := writer.Exec(ctx, fmt.Sprintf("CREATE TABLE %s (id uuid PRIMARY KEY)", table)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = writer.Exec(ctx, "DROP TABLE "+table) })

	busy, free := uuid.New(), uuid.New()
	if _, err := writer.Exec(ctx, "INSERT INTO "+table+" (id) VALUES ($1), ($2)", busy, free); err != nil {
		t.Fatal(err)
	}
	writerTx, writerCtx, err := writer.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writerTx.Rollback(ctx)
	if _, err := writer.Exec(writerCtx, "UPDATE "+table+" SET id = id WHERE id = $1", busy); err != nil {
		t.Fatal(err)
	}

	quick, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	jobTx, jobCtx, err := job.BeginTx(quick)
	if err != nil {
		t.Fatal(err)
	}
	defer jobTx.Rollback(ctx)
	if held, err := job.TryLockRowForWrite(jobCtx, table, busy); err != nil || held {
		t.Fatalf("busy row = %t, %v; want false, nil", held, err)
	}
	if held, err := job.TryLockRowForWrite(jobCtx, table, free); err != nil || !held {
		t.Fatalf("free row = %t, %v; want true, nil after busy row", held, err)
	}
	if err := writerTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if held, err := job.TryLockRowForWrite(jobCtx, table, busy); err != nil || !held {
		t.Fatalf("released row = %t, %v; want true, nil", held, err)
	}
}
