package query_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestInfoLastSliceBeforeMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		reg := &metadata.InfoRegister{
			Name: "НазначенияСрезаДо", Periodic: true,
			Dimensions: []metadata.Field{{Name: "Сотрудник", Type: metadata.FieldTypeString}},
			Resources:  []metadata.Field{{Name: "Значение", Type: metadata.FieldTypeString}},
		}
		require.NoError(t, db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{reg}))
		for _, record := range []struct{ stamp, key, value string }{
			{"2026-11-05T23:59:59+03:00", "один", "целая секунда"},
			{"2026-11-05T23:59:59.500+03:00", "один", "дробная секунда"},
			{"2026-11-05 20:59:59.750+00:00", "один", "последняя дробная"},
			{"2026-11-06T00:00:00+03:00", "один", "полночь"},
			{"2026-11-05T21:00:00.001Z", "два", "после полуночи"},
		} {
			stmt := fmt.Sprintf("INSERT INTO %s (period, сотрудник, значение) VALUES ('%s', '%s', '%s')",
				metadata.InfoRegTableName(reg.Name), record.stamp, record.key, record.value)
			_, err := db.Exec(ctx, stmt)
			require.NoError(t, err)
		}
		midnight := time.Date(2026, 11, 5, 21, 0, 0, 0, time.UTC)
		for _, tc := range []struct {
			fn    string
			bound time.Time
			want  string
			count int
		}{
			{"СрезПоследнихДо", midnight, "последняя дробная", 1},
			{"LastSliceBefore", midnight.Add(time.Microsecond), "полночь", 1},
			{"СрезПоследнихДо", midnight.Add(2 * time.Millisecond), "полночь", 2},
		} {
			source := "ВЫБРАТЬ Р.Сотрудник, Р.Значение ИЗ РегистрСведений.НазначенияСрезаДо." +
				tc.fn + "(&Граница) КАК Р"
			opts := query.CompileOpts{InfoRegs: []*metadata.InfoRegister{reg}, Dialect: db.Dialect(),
				Params: map[string]any{"Граница": tc.bound}}
			compiled, err := query.Compile(source, opts)
			require.NoError(t, err)
			rows, _, err := query.Run(ctx, db, &compiled)
			require.NoError(t, err, compiled.SQL)
			require.Len(t, rows, tc.count)
			found := false
			for _, row := range rows {
				if row["сотрудник"] == "один" {
					require.Equal(t, tc.want, row["значение"])
					found = true
				}
			}
			require.True(t, found)
		}
	})
}
