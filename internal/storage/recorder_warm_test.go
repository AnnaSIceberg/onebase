package storage

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Verify the idle backend actually sees EXPLAIN, with no supplied values.
// A connection already checked out must remain usable during warmup.
func TestRecorderWarmupPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 4
	cfg.MinConns = 0
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	db := &DB{pool: pool, dialect: PgDialect{}}
	defer db.Close()
	busy, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Release()
	var extras []*pgxpool.Conn
	var pids []int64
	for i := 0; i < 3; i++ {
		c, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Release()
		extras = append(extras, c)
		pids = append(pids, int64(c.Conn().PgConn().PID()))
	}
	// Return the three spare connections before starting the background work.
	for _, c := range extras {
		c.Release()
	}
	const query = "SELECT 1 WHERE $1::text IS NULL"
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); db.warmRecorderPlans(query, 1) }()
	}
	wg.Wait()
	for {
		var n int
		if err := busy.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE pid = ANY($1) AND state='idle' AND query=$2", pids, "EXPLAIN (COSTS OFF) "+query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 3 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if pool.Stat().TotalConns() != 4 {
		t.Fatal("pool changed")
	}
	busy.Release()
	db.Close()
}

func TestRecorderWarmupClosed(t *testing.T) {
	db := &DB{}
	db.Close()
	db.warmRecorderPlans("SELECT 1", 0)
	if db.cancelRecorderWarmup != nil {
		t.Fatal("started after close")
	}
}
