package query_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestCalendarDateInExplicitZone(t *testing.T) {
	savedLocal := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = savedLocal })

	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		ent := &metadata.Entity{Name: "КалендарныеСрезы", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Наименование", Type: metadata.FieldTypeString},
			{Name: "Вызов", Type: metadata.FieldTypeDate},
		}}
		require.NoError(t, db.Migrate(ctx, []*metadata.Entity{ent}))
		cases := []struct {
			name string
			call any
			date string
			age  int
		}{
			{"До полуночи", time.Date(2026, 10, 25, 20, 59, 59, 999000000, time.UTC), "2026-10-25", 11},
			{"В полночь", time.Date(2026, 10, 25, 21, 0, 0, 0, time.UTC), "2026-10-26", 10},
			{"После полуночи", time.Date(2026, 10, 25, 21, 0, 0, 1000000, time.UTC), "2026-10-26", 10},
			{"Московское летнее время", time.Date(2010, 7, 4, 20, 15, 0, 0, time.UTC), "2010-07-05", 5967},
			{"Без вызова", nil, "", 0},
		}
		for _, tc := range cases {
			require.NoError(t, db.Upsert(ctx, ent.Name, uuid.New(), map[string]any{
				"Наименование": tc.name, "Вызов": tc.call,
			}, ent))
		}
		opts := query.CompileOpts{
			Entities: []*metadata.Entity{ent},
			Dialect:  db.Dialect(),
			Params:   map[string]any{"НаДату": time.Date(2026, 11, 4, 21, 0, 0, 0, time.UTC), "Порог": 10},
		}
		const dateOfCall = `КалендарнаяДата(Вызов, "Europe/Moscow")`
		const age = `РазностьДат(` + dateOfCall + `, КалендарнаяДата(&НаДату, "Europe/Moscow"), ДЕНЬ)`
		const statement = `ВЫБРАТЬ Наименование, ` + dateOfCall + ` КАК ДатаВызова, ` + age + ` КАК Возраст ИЗ Справочник.КалендарныеСрезы`
		compiled, err := query.Compile(statement, opts)
		require.NoError(t, err)
		rows, _, err := query.Run(ctx, db, &compiled)
		require.NoError(t, err)
		require.Len(t, rows, len(cases))
		for _, row := range rows {
			for _, tc := range cases {
				if row["наименование"] != tc.name {
					continue
				}
				if tc.call == nil {
					require.Nil(t, row["датавызова"])
					require.Nil(t, row["возраст"])
					break
				}
				date := fmt.Sprint(row["датавызова"])
				require.GreaterOrEqual(t, len(date), len(tc.date))
				require.Equal(t, tc.date, date[:len(tc.date)], tc.name)
				require.Equal(t, tc.age, intValue(t, row["возраст"]), tc.name)
				break
			}
		}

		compiled, err = query.Compile(statement+` ГДЕ `+age+` > &Порог`, opts)
		require.NoError(t, err)
		rows, _, err = query.Run(ctx, db, &compiled)
		require.NoError(t, err)
		var names []string
		for _, row := range rows {
			names = append(names, fmt.Sprint(row["наименование"]))
		}
		require.ElementsMatch(t, []string{"До полуночи", "Московское летнее время"}, names)
	})
}
