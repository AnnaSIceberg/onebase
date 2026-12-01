package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/ivantit66/onebase/internal/metadata"
)

// ReadReportSharedMaxDate projects only the latest value of the explicitly
// shared date dimension. The report's data query has its own row permissions.
func (db *DB) ReadReportSharedMaxDate(ctx context.Context, reg *metadata.InfoRegister) (*time.Time, error) {
	field, ok := reg.SharedReportDateDimension()
	if !ok {
		return nil, fmt.Errorf("shared report date dimension is unavailable")
	}
	var raw any
	query := "SELECT MAX(" + metadata.ColumnName(field) + ") FROM " + metadata.InfoRegTableName(reg.Name)
	if err := db.QueryRow(ctx, query).Scan(&raw); err != nil {
		return nil, err
	}
	switch value := raw.(type) {
	case nil:
		return nil, nil
	case time.Time:
		return &value, nil
	case []byte:
		raw = string(value)
	}
	if value, ok := raw.(string); ok {
		if date, valid := ParseRegPeriod(value); valid {
			return &date, nil
		}
	}
	return nil, fmt.Errorf("invalid shared report date")
}
