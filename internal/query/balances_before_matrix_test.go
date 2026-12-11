package query_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestBalancesBeforeMonthEndMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		dialect := db.Dialect()
		midnight := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		for _, totals := range []bool{false, true} {
			reg := &metadata.Register{
				Name:       fmt.Sprintf("ГраницаОстатков%t", totals),
				Dimensions: []metadata.Field{{Name: "Товар", Type: metadata.FieldTypeString}},
				Resources:  []metadata.Field{{Name: "Количество", Type: metadata.FieldTypeNumber}},
				Totals:     metadata.RegisterTotals{Enabled: totals},
			}
			regs := []*metadata.Register{reg}
			require.NoError(t, db.MigrateRegisters(ctx, regs))
			for _, movement := range []struct {
				period time.Time
				qty    int
			}{
				{midnight.AddDate(0, -2, 0), 3},
				{midnight.Add(-time.Second), 7},
				{midnight.Add(-500 * time.Millisecond), 9},
				{midnight, 11},
			} {
				id := uuid.New()
				require.NoError(t, db.WriteMovements(ctx, reg.Name, "Документ", id,
					[]map[string]any{{"ВидДвижения": "Приход", "Товар": "деталь", "Количество": movement.qty}}, reg, &movement.period))
				if dialect.Name() == "sqlite" && movement.period.Nanosecond() != 0 {
					_, err := db.Exec(ctx, "UPDATE "+metadata.RegisterTableName(reg.Name)+" SET period = ? WHERE recorder = ?",
						movement.period.In(time.FixedZone("MSK", 3*60*60)).Format(time.RFC3339Nano), id.String())
					require.NoError(t, err)
				}
			}
			for _, fn := range []string{"ОстаткиДо", "BalancesBefore"} {
				sql, err := query.Compile("ВЫБРАТЬ КоличествоОстаток ИЗ РегистрНакопления."+reg.Name+"."+fn+"(&Граница)",
					query.CompileOpts{Registers: regs, Params: map[string]any{"Граница": midnight}, Dialect: dialect})
				require.NoError(t, err)
				require.Equal(t, totals, strings.Contains(sql.SQL, metadata.RegisterTotalsTableName(reg.Name)), sql.SQL)
				var amount float64
				require.NoError(t, db.QueryRow(ctx, sql.SQL, sql.Args...).Scan(&amount))
				require.Equal(t, 19.0, amount, sql.SQL)
			}
		}
	})
}
