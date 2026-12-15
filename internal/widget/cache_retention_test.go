package widget

import (
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestCacheUniqueDashboardRefreshes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewCache(time.Minute)
		for i := 0; i < 6000; i++ {
			key := fmt.Sprintf("tasks:%d", i)
			c.put(key, Result{Name: key})
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("6000 refreshes, %d entries retained", len(c.m))
		if n := len(c.m); n > 610 {
			t.Errorf("after ten minutes: %d entries, expected one minute plus at most one second", n)
		}
		if got, ok := c.get("tasks:5999"); !ok || got.Name != "tasks:5999" {
			t.Error("lost fresh result")
		}
		time.Sleep(2 * time.Minute)
		c.put("next", Result{})
		if n := len(c.m); n != 1 {
			t.Errorf("still keeping %d entries after idle period", n)
		}
	})
}

func TestCacheVisibleRowsOnly(t *testing.T) {
	c := NewCache(time.Minute)
	rows := make([]map[string]any, 900)
	for i := range rows {
		rows[i] = map[string]any{"n": i}
	}
	c.put("list", Result{Rows: rows[:20]})
	got, ok := c.get("list")
	if !ok || len(got.Rows) != 20 || cap(got.Rows) != 20 || &got.Rows[0] == &rows[0] {
		t.Fatalf("cached list still retains source: len=%d cap=%d", len(got.Rows), cap(got.Rows))
	}
	for i, row := range got.Rows {
		if row["n"] != i {
			t.Fatal("row order changed")
		}
	}
	if rows[899]["n"] != 899 {
		t.Fatal("source mutated")
	}
}

func TestCacheBurstAndReplacement(t *testing.T) {
	c := NewCache(time.Hour)
	for i := 0; i < 4096; i++ {
		c.put(fmt.Sprint(i), Result{})
	}
	if len(c.m) > 1024 {
		t.Fatalf("burst retained %d entries", len(c.m))
	}
	n := len(c.m)
	c.put("4095", Result{Name: "updated"})
	if v, ok := c.get("4095"); !ok || v.Name != "updated" || len(c.m) != n {
		t.Fatal("refresh must replace only the same key")
	}
}

func TestCacheParallelRefresh(t *testing.T) {
	c := NewCache(time.Millisecond)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			for n := 0; n < 500; n++ {
				key := fmt.Sprint(n % 43)
				c.put(key, Result{Name: key})
				if v, ok := c.get(key); ok && v.Name != key {
					t.Errorf("wrong result for %q", key)
				}
				if i == 0 && n%100 == 0 {
					c.Invalidate()
				}
			}
		})
	}
	wg.Wait()
}

func TestDashboardLimitedQueryCache(t *testing.T) {
	ctx, runner, entity := newRowAccessRunner(t)
	runner.User = nil
	runner.Cache = NewCache(time.Minute)
	for i := 0; i < 900; i++ {
		if err := runner.Store.Upsert(ctx, entity.Name, uuid.New(), map[string]any{"Наименование": fmt.Sprintf("task%04d", i), "Owner": "first"}, entity); err != nil {
			t.Fatal(err)
		}
	}
	w := &metadata.Widget{Name: "Задачи", Type: metadata.WidgetTypeList, Limit: 20, Query: "ВЫБРАТЬ Наименование ИЗ Справочник.Товар ГДЕ Owner = &Owner УПОРЯДОЧИТЬ ПО Наименование УБЫВ"}
	for i := 0; i < 4; i++ {
		result := runner.RunWithOptions(ctx, w, RunOptions{Fresh: true, Params: map[string]any{"Owner": "first", "Сейчас": time.Unix(int64(i), 0)}, CaptureCellValues: i%2 == 0})
		if result.Error != "" || len(result.Rows) != 20 {
			t.Fatalf("rows=%d err=%s", len(result.Rows), result.Error)
		}
		for n, row := range result.Rows {
			if got := row["наименование"]; got != fmt.Sprintf("task%04d", 899-n) {
				t.Fatalf("row %d: %v", n, got)
			}
		}
	}
	if len(runner.Cache.m) != 4 {
		t.Fatalf("expected 4 time-specific keys, got %d", len(runner.Cache.m))
	}
	for _, e := range runner.Cache.m {
		if cap(e.result.Rows) != 20 {
			t.Fatalf("visible 20 rows, retained capacity %d", cap(e.result.Rows))
		}
	}
}

func TestCacheWithoutExpiryKeepsEntries(t *testing.T) {
	c := NewCache(0)
	for i := 0; i < 1100; i++ {
		c.put(fmt.Sprint(i), Result{})
	}
	if len(c.m) != 1100 {
		t.Fatal("zero TTL entries should remain until invalidation")
	}
	c.Invalidate()
	if len(c.m) != 0 {
		t.Fatal("expected empty cache")
	}
}
