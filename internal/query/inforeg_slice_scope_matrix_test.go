package query_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestInfoRegisterSliceAppliesRowScopeToSelectedRecord(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		dir := &metadata.Entity{Name: "НаправленияСреза", Kind: metadata.KindCatalog}
		directions := []*metadata.Entity{dir}
		require.NoError(t, db.Migrate(ctx, directions))
		own, foreign := uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{own, foreign} {
			require.NoError(t, db.Upsert(ctx, dir.Name, id, map[string]any{}, dir))
		}
		ir := &metadata.InfoRegister{
			Name: "КатегорииСреза", Periodic: true,
			Dimensions: []metadata.Field{{Name: "СтрокаНаправления", Type: metadata.FieldTypeString}},
			Resources: []metadata.Field{
				{Name: "Направление", Type: "reference:НаправленияСреза", RefEntity: dir.Name},
				{Name: "Категория", Type: metadata.FieldTypeString},
			},
		}
		regs := []*metadata.InfoRegister{ir}
		require.NoError(t, db.MigrateInfoRegisters(ctx, regs))
		first := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
		second := first.Add(24 * time.Hour)
		key := map[string]any{"СтрокаНаправления": "неизменный ключ"}
		require.NoError(t, db.InfoRegSet(ctx, ir, key, map[string]any{"Направление": own, "Категория": "старая"}, &first))
		require.NoError(t, db.InfoRegSet(ctx, ir, key, map[string]any{"Направление": foreign, "Категория": "текущая"}, &second))
		opts := query.CompileOpts{Entities: directions, InfoRegs: regs, Dialect: db.Dialect(),
			Params: map[string]any{"НаДату": first},
			RowFilters: map[query.SourceRef]*storage.Predicate{
				{Kind: "inforeg", Name: ir.Name}: {Field: "Направление", Op: "in", Values: []any{own}},
			}}
		for _, tc := range []struct {
			expression string
			want       int
		}{
			{"СрезПоследних()", 0},
			{"СрезПоследних(&НаДату)", 1},
			{"СрезПервых()", 1},
		} {
			t.Run(tc.expression, func(t *testing.T) {
				compiled, err := query.Compile("ВЫБРАТЬ К.Категория ИЗ РегистрСведений."+ir.Name+"."+tc.expression+" КАК К", opts)
				require.NoError(t, err)
				rows, _, err := query.Run(ctx, db, &compiled)
				require.NoError(t, err, compiled.SQL)
				require.Len(t, rows, tc.want, compiled.SQL)
				if tc.want > 0 {
					require.Equal(t, "старая", rows[0]["категория"], compiled.SQL)
				}
			})
		}
	})
}
