package ui

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// This file exists only in the local profiling checkout.
type taskTailContextKey struct{}

type taskTailTiming struct {
	start  time.Time
	last   time.Time
	phases []string
}

func startTaskTail(r *http.Request, name string) (*http.Request, *taskTailTiming) {
	if name != "А_Задача" || os.Getenv("ONEBASE_TASK_TAIL_DIAG") != "1" {
		return r, nil
	}
	now := time.Now()
	p := &taskTailTiming{start: now, last: now}
	return r.WithContext(context.WithValue(r.Context(), taskTailContextKey{}, p)), p
}

func (p *taskTailTiming) add(name string, elapsed time.Duration) {
	p.phases = append(p.phases, fmt.Sprintf("%s=%.3f", name, float64(elapsed)/float64(time.Millisecond)))
}

func (p *taskTailTiming) mark(name string) {
	if p == nil {
		return
	}
	now := time.Now()
	p.add(name, now.Sub(p.last))
	p.last = now
}

func (p *taskTailTiming) finish() {
	if p != nil {
		p.add("total", time.Since(p.start))
		log.Printf("TASK_TAIL %s", strings.Join(p.phases, " "))
	}
}

// Each query filter has four coarse application stages and one DB stage.
func taskTailFilter(ctx context.Context) func(string) {
	p, _ := ctx.Value(taskTailContextKey{}).(*taskTailTiming)
	if p == nil {
		return func(string) {}
	}
	last := time.Now()
	return func(name string) {
		now := time.Now()
		p.add("filter_"+name, now.Sub(last))
		last = now
	}
}
