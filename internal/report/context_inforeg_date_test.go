package report_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestReportSharedInfoRegisterDate(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		dimension := metadata.Field{Name: "Day", Type: metadata.FieldTypeDate}
		register := &metadata.InfoRegister{Name: "Archive", SharedReportMaxDate: "Day", Dimensions: []metadata.Field{
			dimension, {Name: "Department", Type: metadata.FieldTypeString},
		}}
		reg := runtime.NewRegistry()
		reg.Load(runtime.LoadOptions{InfoRegs: []*metadata.InfoRegister{register}})
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{register}); err != nil {
			t.Fatal(err)
		}
		rep, err := report.ParseBytes([]byte("name: ArchiveReport\nparams:\n- name: Cutoff\n  type: date\n  context: {inforeg_max_date: Archive}\n"))
		if err != nil {
			t.Fatal(err)
		}
		limited := auth.ContextWithUser(ctx, &auth.User{Login: "viewer", Roles: []*auth.Role{{
			Name: "ArchiveViewer", Permissions: auth.Permission{InfoRegs: map[string][]string{"Archive": {"read"}}},
		}}})
		disallowed := auth.ContextWithUser(ctx, &auth.User{Login: "other"})
		input := map[string]any{"Cutoff": "2036-01-01", "CUTOFF": "2036-01-01"}
		bound, err := report.ResolveContextParams(limited, rep, input, reg, db)
		if err != nil || len(bound) != 1 || bound["Cutoff"] != nil {
			t.Fatalf("empty register should give a single NULL binding: %v, %v", bound, err)
		}
		latest := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
		for department, day := range map[string]time.Time{"same": latest.AddDate(0, -1, 0), "neighbor": latest} {
			if err := db.InfoRegSet(ctx, register, map[string]any{"Day": day, "Department": department}, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		for _, actor := range []struct {
			name    string
			ctx     context.Context
			allowed bool
		}{
			{"authorized reader", limited, true},
			{"background workbook", report.WithSystemWorkbookContext(ctx), true},
			{"anonymous", ctx, false},
			{"forbidden caller", report.WithSystemWorkbookContext(disallowed), false},
		} {
			t.Run(actor.name, func(t *testing.T) {
				out, err := report.ResolveContextParams(actor.ctx, rep, input, reg, db)
				if !actor.allowed {
					if !errors.Is(err, report.ErrContextUnavailable) {
						t.Fatalf("must fail closed: %v", err)
					}
					return
				}
				if got, ok := out["Cutoff"].(time.Time); err != nil || !ok || !got.Equal(latest) || len(out) != 1 {
					t.Fatalf("cutoff = %v, %v; wanted %v", out, err, latest)
				}
			})
		}
		rep.External = true
		if err := report.ValidateContextParams(rep, reg); err == nil {
			t.Fatal("external report accepted a shared date source")
		}
		rep.External = false
		register.Dimensions[0].PII = true
		if err := report.ValidateContextParams(rep, reg); err == nil {
			t.Fatal("masked dimension accepted")
		}
	})
}
