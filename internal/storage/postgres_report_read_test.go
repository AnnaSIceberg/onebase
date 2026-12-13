package storage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReportReadRestoresPostgresJITAfterCancellation(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	cfg.MinConns = 0
	cfg.ConnConfig.RuntimeParams["jit"] = "on"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := &DB{pool: pool}

	request, stop := context.WithCancel(ctx)
	defer stop()
	queryCtx, closeQuery, err := db.BeginReadWithoutPostgresJIT(request)
	if err != nil {
		t.Fatal(err)
	}
	defer closeQuery()

	var jit, readOnly string
	if err := db.QueryRow(queryCtx, "SHOW jit").Scan(&jit); err != nil || jit != "off" {
		t.Fatalf("report jit=%q, want off: %v", jit, err)
	}
	if err := db.QueryRow(queryCtx, "SHOW transaction_read_only").Scan(&readOnly); err != nil || readOnly != "on" {
		t.Fatalf("report read_only=%q, want on: %v", readOnly, err)
	}

	stop()
	closeQuery()
	if err := db.QueryRow(ctx, "SHOW jit").Scan(&jit); err != nil || jit != "on" {
		t.Fatalf("next query jit=%q, want on: %v", jit, err)
	}
}
