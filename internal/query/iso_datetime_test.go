package query_test

import (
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

func TestISODateTimeCallDuration(t *testing.T) {
	const fallback = 71
	cases := map[string]struct {
		start, end any
		seconds    any
		duration   int
	}{
		"normal":                {"2026-09-01T09:00:00Z", "2026-09-01T09:00:33Z", 33, 33},
		"offsets":               {"2026-09-01T12:00:00+03:00", "2026-09-01T05:00:33-04:00", 33, 33},
		"fraction":              {"2026-09-01T09:00:00.999999Z", "2026-09-01T09:00:01.000001Z", 1, 1},
		"empty":                 {"", "2026-09-01T09:00:33Z", nil, fallback},
		"missing":               {"2026-09-01T09:00:00Z", nil, nil, fallback},
		"malformed":             {"2026-09-01T09:00:00Z", "bad", nil, fallback},
		"calendar":              {"2026-02-30T09:00:00Z", "2026-09-01T09:00:33Z", nil, fallback},
		"no zone":               {"2026-09-01T09:00:00", "2026-09-01T09:00:33Z", nil, fallback},
		"year zero":             {"0000-09-01T09:00:00Z", "2026-09-01T09:00:33Z", nil, fallback},
		"reverse":               {"2026-09-01T12:00:33+03:00", "2026-09-01T09:00:00Z", -33, fallback},
		"reverse within second": {"2026-09-01T09:00:00.9Z", "2026-09-01T09:00:00.1Z", 0, fallback},
		"order 0":               {"2026-09-02T09:00:00Z", "2026-09-02T09:00:00Z", 0, 0},
		"order 1":               {"2026-09-02T09:00:00.1Z", "2026-09-02T12:00:00.100000+03:00", 0, 0},
		"order 2":               {"2026-09-02T12:00:00.1+03:00", "2026-09-02T09:00:00.1Z", 0, 0},
		"order 3":               {"2026-09-02T09:00:00.100001Z", "2026-09-02T09:00:00.100002Z", 0, 0},
	}
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		ent := &metadata.Entity{Name: "Разговоры", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Наименование", Type: metadata.FieldTypeString},
			{Name: "Начало", Type: metadata.FieldTypeString},
			{Name: "Окончание", Type: metadata.FieldTypeString},
			{Name: "CDR", Type: metadata.FieldTypeNumber},
		}}
		require.NoError(t, db.Migrate(ctx, []*metadata.Entity{ent}))
		for name, tc := range cases {
			require.NoError(t, db.Upsert(ctx, ent.Name, uuid.New(), map[string]any{
				"Наименование": name, "Начало": tc.start, "Окончание": tc.end, "CDR": fallback,
			}, ent))
		}
		opts := query.CompileOpts{Dialect: db.Dialect(), Entities: []*metadata.Entity{ent}}
		compiled, err := query.Compile(`
			ВЫБРАТЬ
				З.Наименование,
				ДатаИзISO(З.Начало) КАК Момент,
				РАЗНОСТЬДАТ(ДатаИзISO(З.Начало), ISODateTime(З.Окончание), СЕКУНДА) КАК Секунд,
				ВЫБОР КОГДА ДатаИзISO(З.Окончание) >= ДатаИзISO(З.Начало)
					ТОГДА РАЗНОСТЬДАТ(ДатаИзISO(З.Начало), ДатаИзISO(З.Окончание), СЕКУНДА)
					ИНАЧЕ З.CDR + 0 КОНЕЦ КАК Длительность
			ИЗ Справочник.Разговоры КАК З
			УПОРЯДОЧИТЬ ПО Момент, З.Наименование`, opts)
		require.NoError(t, err)
		rows, _, err := query.Run(ctx, db, &compiled)
		require.NoError(t, err, compiled.SQL)
		require.Len(t, rows, len(cases))
		var fractionalOrder []string
		for _, row := range rows {
			name, ok := row["наименование"].(string)
			require.True(t, ok)
			if strings.HasPrefix(name, "order ") {
				fractionalOrder = append(fractionalOrder, name)
			}
			tc, known := cases[name]
			require.True(t, known, name)
			require.Equal(t, tc.duration, intValue(t, row["длительность"]), name)
			if tc.seconds == nil {
				require.Nil(t, row["секунд"], name)
			} else {
				require.Equal(t, tc.seconds, intValue(t, row["секунд"]), name)
			}
			if name == "offsets" {
				got, ok := row["момент"].(time.Time)
				require.True(t, ok, "expected time.Time, got %T", row["момент"])
				require.True(t, got.Equal(time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)))
			}
		}
		require.Equal(t, []string{"order 0", "order 1", "order 2", "order 3"}, fractionalOrder)
	})
}

func TestISODateTimeRequiresOneArgument(t *testing.T) {
	for _, src := range []string{"ВЫБРАТЬ ДатаИзISO()", "ВЫБРАТЬ ISODateTime(1, 2)"} {
		_, err := query.Compile(src, query.CompileOpts{})
		require.ErrorContains(t, err, "ДатаИзISO")
	}
}

func TestUTCDateTimeNormalizesStoredMoments(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Moscow")
	require.NoError(t, err)
	oldLocal := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = oldLocal })
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		ent := &metadata.Entity{Name: "МоментыЗвонков", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Момент", Type: metadata.FieldTypeDate},
		}}
		require.NoError(t, db.Migrate(ctx, []*metadata.Entity{ent}))
		for _, raw := range []string{
			"2026-11-04T08:20:00Z",
			"2026-11-04T11:20:00.001+03:00",
			"2026-11-04T11:20:00+03:00",
			"2026-11-04 11:20:00.999+03:00",
			"2026-11-04 11:10:00",
			"2026-11-04T11:10:00",
		} {
			_, err := db.Exec(ctx, "INSERT INTO моментызвонков (id, момент) VALUES ("+
				db.Dialect().Placeholder(1)+", '"+raw+"')", uuid.New())
			require.NoError(t, err)
		}
		opts := query.CompileOpts{Dialect: db.Dialect(), Entities: []*metadata.Entity{ent},
			Params: map[string]any{
				"Начало":    time.Date(2026, 11, 4, 8, 0, 0, 0, time.UTC),
				"Ожидаемый": time.Date(2026, 11, 4, 8, 10, 0, 0, time.UTC),
			}}
		compiled, err := query.Compile(
			"ВЫБРАТЬ ВЫБОР КОГДА П.Первый = UTCDateTime(&Ожидаемый) ТОГДА 1 ИНАЧЕ 0 КОНЕЦ КАК ПервыйСовпал, "+
				"ВЫБОР КОГДА П.ПервыйКлюч = КлючДаты(&Ожидаемый) ТОГДА 1 ИНАЧЕ 0 КОНЕЦ КАК КлючСовпал, "+
				"РАЗНОСТЬДАТ(&Начало, МоментВUTC("+
				"ВЫБОР КОГДА П.Первый ЕСТЬ NULL ТОГДА &Начало ИНАЧЕ П.Первый КОНЕЦ), СЕКУНДА) КАК Секунды "+
				"ИЗ (ВЫБРАТЬ МИНИМУМ(UTCDateTime(Момент)) КАК Первый, МИНИМУМ(КлючДаты(Момент)) КАК ПервыйКлюч ИЗ Справочник.МоментыЗвонков) КАК П",
			opts)
		require.NoError(t, err)
		rows, _, err := query.Run(ctx, db, &compiled)
		require.NoError(t, err, compiled.SQL)
		require.Len(t, rows, 1)
		require.Equal(t, 1, intValue(t, rows[0]["первыйсовпал"]))
		require.Equal(t, 1, intValue(t, rows[0]["ключсовпал"]))
		require.Equal(t, 600, intValue(t, rows[0]["секунды"]))
		legacy, err := query.Compile(
			"ВЫБРАТЬ РАЗНОСТЬДАТ(&Начало, МоментВUTC(Момент), СЕКУНДА) КАК Секунды "+
				"ИЗ Справочник.МоментыЗвонков УПОРЯДОЧИТЬ ПО Секунды", opts)
		require.NoError(t, err)
		values, _, err := query.Run(ctx, db, &legacy)
		require.NoError(t, err, legacy.SQL)
		require.Len(t, values, 6)
		for i, value := range values {
			want := 1200
			if i < 2 {
				want = 600
			}
			require.Equal(t, want, intValue(t, value["секунды"]))
		}
		for _, src := range []string{"ВЫБРАТЬ МоментВUTC()", "ВЫБРАТЬ UTCDateTime(1, 2)"} {
			_, err := query.Compile(src, opts)
			require.ErrorContains(t, err, "МоментВUTC")
		}
	})
}
