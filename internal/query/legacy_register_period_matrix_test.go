package query_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestLegacyInfoRegisterSystemPeriodBetweenMatrix(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("MSK", 3*60*60)
	t.Cleanup(func() { time.Local = old })
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		reg := &metadata.InfoRegister{Name: "ПериодыКонтактов", Periodic: true,
			Dimensions: []metadata.Field{{Name: "Метка", Type: metadata.FieldTypeString}}}
		require.NoError(t, db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{reg}))
		moment := time.Date(2026, 12, 10, 7, 0, 0, 573241000, time.UTC)
		table := metadata.InfoRegTableName(reg.Name)
		require.NoError(t, db.InfoRegSet(ctx, reg, map[string]any{"Метка": "utc"}, nil, &moment))
		require.NoError(t, db.InfoRegSet(ctx, reg, map[string]any{"Метка": "second"}, nil, &moment))
		if db.Dialect().Name() == "sqlite" {
			for label, stamp := range map[string]string{
				"utc":    moment.Format(time.RFC3339Nano),
				"second": moment.In(time.Local).Format("2006-01-02 15:04:05.999999999"),
			} {
				_, err := db.Exec(ctx, "UPDATE "+table+" SET period = ? WHERE метка = ?", stamp, label)
				require.NoError(t, err)
			}
		}
		for _, end := range []time.Time{moment.Add(-time.Microsecond), moment} {
			comp, err := query.Compile("ВЫБРАТЬ Р.Метка ИЗ РегистрСведений.ПериодыКонтактов КАК Р ГДЕ Р.period МЕЖДУ &Начало И &Конец",
				query.CompileOpts{InfoRegs: []*metadata.InfoRegister{reg}, Dialect: db.Dialect(),
					Params: map[string]any{"Начало": moment.Add(-time.Minute), "Конец": end}})
			require.NoError(t, err)
			rows, _, err := query.Run(ctx, db, &comp)
			require.NoError(t, err, comp.SQL)
			if end.Before(moment) {
				require.Empty(t, rows, comp.SQL)
			} else {
				require.Len(t, rows, 2, comp.SQL)
			}
		}
	})
}
