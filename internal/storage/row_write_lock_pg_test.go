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

func TestRowWriteOwnerFollowsPostgresTransaction(t *testing.T) {
	db := connectPGForAdvisoryLock(t)
	ctx := context.Background()
	table := "row_owner_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := db.Exec(ctx, fmt.Sprintf("CREATE TABLE %s (id uuid PRIMARY KEY)", table)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(ctx, "DROP TABLE "+table) })

	id := uuid.New()
	if _, err := db.Exec(ctx, "INSERT INTO "+table+" (id) VALUES ($1)", id); err != nil {
		t.Fatal(err)
	}
	writer, ownerCtx, err := db.BeginTx(WithRowWriteActor(ctx, "Тестовый кассир", "test-cash", "192.0.2.10:12345"))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(ctx)
	if locked, err := db.TryLockRowForWrite(ownerCtx, table, id); !locked || err != nil {
		t.Fatalf("writer lock = %t, %v", locked, err)
	}
	reader, readerCtx, err := db.BeginTx(WithRowWriteActor(ctx, "Другой кассир", "test-other", "192.0.2.20:12345"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback(ctx)
	if locked, err := db.TryLockRowForWrite(readerCtx, table, id); locked || err != nil {
		t.Fatalf("reader lock = %t, %v", locked, err)
	}
	seen := db.RowWriteOwner(table, id)
	if seen.User != "Тестовый кассир" || seen.Address != "192.0.2.10" || seen.Since.IsZero() {
		t.Fatalf("unexpected owner %+v", seen)
	}
	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if seen := db.RowWriteOwner(table, id); seen.User != "" {
		t.Fatalf("committed owner remains: %+v", seen)
	}
	if locked, err := db.TryLockRowForWrite(readerCtx, table, id); !locked || err != nil {
		t.Fatalf("released lock = %t, %v", locked, err)
	}
	if err := reader.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if seen := db.RowWriteOwner(table, id); seen.User != "" {
		t.Fatalf("rolled-back owner remains: %+v", seen)
	}
}
