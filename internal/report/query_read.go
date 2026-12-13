package report

import (
	"context"

	"github.com/ivantit66/onebase/internal/storage"
)

// BeginFixedQueryRead keeps database execution settings local to the fixed query.
// External reports and SQLite keep the normal query path.
func (r *Report) BeginFixedQueryRead(ctx context.Context, db *storage.DB) (context.Context, func(), error) {
	if r == nil || r.External || !r.PostgresDisableJIT || db.IsSQLite() {
		return ctx, func() {}, nil
	}
	return db.BeginReadWithoutPostgresJIT(ctx)
}
