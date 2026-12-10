package storage_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestInfoRegUpdateForEditSameKeyMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		ir := &metadata.InfoRegister{
			Name:     "EditThresholds",
			Periodic: true,
			Dimensions: []metadata.Field{
				{ID: "dir", Name: "Direction", Type: "reference:Directions"},
				{ID: "param", Name: "Parameter", Type: metadata.FieldTypeString},
				{ID: "category", Name: "Category", Type: metadata.FieldTypeString},
			},
			Resources: []metadata.Field{
				{ID: "lower", Name: "Lower", Type: metadata.FieldTypeNumber},
				{ID: "upper", Name: "Upper", Type: metadata.FieldTypeNumber},
			},
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{ir}); err != nil {
			t.Fatal(err)
		}
		if err := db.EnsureAuditSchema(ctx); err != nil {
			t.Fatal(err)
		}
		direction, otherDirection := uuid.New(), uuid.New()
		journalID, actor := uuid.New(), uuid.New()
		period := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
		nextPeriod := period.AddDate(0, 0, 1)
		key := storage.InfoRegEditKey{Dimensions: map[string]any{
			"Direction": direction.String(), "Parameter": "", "Category": "A",
		}, Period: &period}
		next := storage.InfoRegEditKey{Dimensions: key.Dimensions, Period: &nextPeriod}
		foreign := storage.InfoRegEditKey{Dimensions: map[string]any{
			"Direction": otherDirection.String(), "Parameter": "", "Category": "A",
		}, Period: &period}
		for _, k := range []storage.InfoRegEditKey{key, next, foreign} {
			if err := db.InfoRegSet(ctx, ir, k.Dimensions, map[string]any{"Lower": "1.25", "Upper": "9.50"}, k.Period); err != nil {
				t.Fatal(err)
			}
		}

		own := readRevision(t, db, ir, key)
		sibling := readRevision(t, db, ir, next)
		other := readRevision(t, db, ir, foreign)
		allowed := &storage.Predicate{Field: "Direction", Op: "eq", Value: direction.String()}
		filteredResult := &storage.Predicate{Field: "Upper", Op: "ne", Value: "12"}

		recordAudit := func(txCtx context.Context, before, after *storage.InfoRegEditRecord) error {
			return db.Log(txCtx, &storage.AuditEntry{
				UserID: actor.String(), UserLogin: "test-finance",
				Action: "update", EntityKind: "inforeg", EntityName: ir.Name,
				RecordID: journalID.String(), Field: "Lower,Upper",
				OldValue: []any{before.Row["Lower"], before.Row["Upper"]},
				NewValue: []any{after.Row["Lower"], after.Row["Upper"]},
			})
		}
		countAudit := func(want int) {
			t.Helper()
			rows, err := db.AuditByRecord(ctx, ir.Name, journalID)
			if err != nil || len(rows) != want {
				t.Fatalf("audit: got %d entries, want %d, err=%v", len(rows), want, err)
			}
		}
		update := func(record *storage.InfoRegEditRecord, resources map[string]any, filter *storage.Predicate) error {
			return db.WithTxScope(ctx, func(txCtx context.Context) error {
				_, err := db.InfoRegUpdateForEdit(txCtx, ir, record.Key, record.Revision, resources, filter, recordAudit)
				return err
			})
		}
		assertSame := func(want *storage.InfoRegEditRecord) {
			t.Helper()
			got := readRevision(t, db, ir, want.Key)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("row changed: got %#v, want %#v", got, want)
			}
		}

		if err := update(own, map[string]any{"Lower": "2.50"}, allowed); err != nil {
			t.Fatal(err)
		}
		changed := readRevision(t, db, ir, own.Key)
		if changed.Revision == own.Revision || !reflect.DeepEqual(changed.Key, own.Key) ||
			fmt.Sprint(changed.Row["Lower"]) != "2.5" || !reflect.DeepEqual(changed.Row["Upper"], own.Row["Upper"]) {
			t.Fatalf("incorrect update: before=%#v, after=%#v", own, changed)
		}
		countAudit(1)

		if err := update(own, map[string]any{"Upper": "8"}, allowed); !errors.Is(err, storage.ErrInfoRegEditConflict) {
			t.Fatalf("stale edit: %v", err)
		}
		if err := update(other, map[string]any{"Upper": "8"}, allowed); !errors.Is(err, storage.ErrInfoRegEditUnavailable) {
			t.Fatalf("foreign record: %v", err)
		}
		if err := update(changed, map[string]any{"Upper": "12"}, filteredResult); !errors.Is(err, storage.ErrInfoRegEditUnavailable) {
			t.Fatalf("result outside policy: %v", err)
		}
		if err := update(changed, map[string]any{"Direction": otherDirection.String()}, allowed); err == nil {
			t.Fatal("dimension accepted as resource")
		}
		badKey := *changed
		badKey.Key.Dimensions = map[string]any{"Direction": direction.String(), "Parameter": ""}
		if err := update(&badKey, map[string]any{"Lower": "3"}, allowed); err == nil {
			t.Fatal("incomplete key accepted")
		}
		missing := *changed
		missingPeriod := period.AddDate(0, 0, 2)
		missing.Key.Period, missing.Key.PeriodText = &missingPeriod, ""
		if err := update(&missing, map[string]any{"Lower": "3"}, allowed); !errors.Is(err, storage.ErrInfoRegEditUnavailable) {
			t.Fatalf("missing row: %v", err)
		}
		if row, err := db.InfoRegReadForEdit(ctx, ir, missing.Key, nil); row != nil || err != nil {
			t.Fatalf("missing row was inserted: %v, %v", row, err)
		}

		auditFailure := errors.New("audit unavailable")
		if err := db.WithTxScope(ctx, func(txCtx context.Context) error {
			_, err := db.InfoRegUpdateForEdit(txCtx, ir, changed.Key, changed.Revision,
				map[string]any{"Lower": "4"}, allowed,
				func(auditCtx context.Context, before, after *storage.InfoRegEditRecord) error {
					if err := recordAudit(auditCtx, before, after); err != nil {
						return err
					}
					return auditFailure
				})
			if !errors.Is(err, auditFailure) {
				return fmt.Errorf("expected audit failure within outer scope: %w", err)
			}
			// A caller that handles the error may commit its outer transaction.
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		countAudit(1)
		assertSame(changed)
		assertSame(sibling)
		assertSame(other)

		start := make(chan struct{})
		outcomes := make(chan error, 2)
		for _, value := range []string{"5", "6"} {
			go func(value string) {
				<-start
				outcomes <- update(changed, map[string]any{"Lower": value}, allowed)
			}(value)
		}
		close(start)
		a, b := <-outcomes, <-outcomes
		if !((a == nil && errors.Is(b, storage.ErrInfoRegEditConflict)) || (b == nil && errors.Is(a, storage.ErrInfoRegEditConflict))) {
			t.Fatalf("expected one winning writer and one conflict, got %v and %v", a, b)
		}
		countAudit(2)
		assertSame(sibling)
		assertSame(other)
	})
}
