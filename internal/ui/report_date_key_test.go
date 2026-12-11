package ui

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"

	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestReportDateKeyMixedFormatsHTTPAndExcel(t *testing.T) {
	previousLocal := time.Local
	time.Local = time.FixedZone("MSK", 3*60*60)
	t.Cleanup(func() { time.Local = previousLocal })

	rep, err := reportpkg.ParseBytes([]byte(`name: PreciseBoundary
calendar_timezone: Europe/Moscow
params:
  - {name: From, type: date}
  - {name: Through, type: date, period_end_exclusive: true}
query: |
  ВЫБРАТЬ З.Наименование КАК Строка, МБ.Бригада КАК Бригада
  ИЗ Справочник.СобытиеМомента КАК З
  ЛЕВОЕ СОЕДИНЕНИЕ (ВЫБРАТЬ П.Мастер КАК ПослМастер, МАКСИМУМ(КлючДаты(П.period)) КАК ПослПериод
    ИЗ РегистрСведений.РаспределениеМоментов КАК П
    ГДЕ КлючДаты(П.period) < КлючДаты(&Through)
    СГРУППИРОВАТЬ ПО П.Мастер) КАК Посл ПО Посл.ПослМастер = З.Мастер
  ЛЕВОЕ СОЕДИНЕНИЕ РегистрСведений.РаспределениеМоментов КАК МБ ПО МБ.Мастер = Посл.ПослМастер
    И МБ.period = (ВЫБРАТЬ МАКСИМУМ(История.period)
      ИЗ РегистрСведений.РаспределениеМоментов КАК История
      ГДЕ История.Мастер = Посл.ПослМастер И КлючДаты(История.period) = Посл.ПослПериод)
  ГДЕ КлючДаты(З.Момент) >= КлючДаты(&From) И КлючДаты(З.Момент) < КлючДаты(&Through)
composition:
  detail: true
  detail_fields:
    - {field: Строка}
    - {field: Бригада}
`))
	require.NoError(t, err)

	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		catalog := &metadata.Entity{Name: "СобытиеМомента", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{
				{Name: "Наименование", Type: metadata.FieldTypeString},
				{Name: "Мастер", Type: metadata.FieldTypeString},
				{Name: "Момент", Type: metadata.FieldTypeDate},
			}}
		reg := &metadata.InfoRegister{Name: "РаспределениеМоментов", Periodic: true,
			Dimensions: []metadata.Field{{Name: "Мастер", Type: metadata.FieldTypeString}},
			Resources:  []metadata.Field{{Name: "Бригада", Type: metadata.FieldTypeString}},
		}
		require.NoError(t, db.Migrate(ctx, []*metadata.Entity{catalog}))
		require.NoError(t, db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{reg}))

		dialect := db.Dialect()
		sqlite := dialect.Name() == "sqlite"
		for _, row := range []struct{ name, stamp, legacy string }{
			{"outside-before", "2026-11-03T20:59:59.500Z", ""},
			{"inside-start", "2026-11-03T21:00:00Z", "2026-11-04T00:00:00+03:00"},
			{"inside-fraction", "2026-11-04T20:59:59.500Z", "2026-11-04T23:59:59.500+03:00"},
			{"outside-midnight-offset", "2026-11-04T21:00:00Z", "2026-11-04T21:00:00+00:00"},
			{"outside-midnight-fraction", "2026-11-04T21:00:00Z", "2026-11-04T21:00:00.000Z"},
			{"inside-local-start", "2026-11-03T21:00:00Z", "2026-11-04T00:00:00"},
			{"inside-local-last", "2026-11-04T20:59:59.500Z", "2026-11-04 23:59:59.500"},
			{"outside-local-before", "2026-11-03T20:59:59Z", "2026-11-03 23:59:59"},
			{"outside-local-next", "2026-11-04T21:00:00Z", "2026-11-05 00:00:00"},
		} {
			stamp, err := time.Parse(time.RFC3339Nano, row.stamp)
			require.NoError(t, err)
			id := uuid.New()
			require.NoError(t, db.Upsert(ctx, catalog.Name, id, map[string]any{
				"Наименование": row.name, "Мастер": "Master A", "Момент": stamp,
			}, catalog))
			if sqlite && row.legacy != "" {
				statement := "UPDATE " + metadata.TableName(catalog.Name) + " SET момент = ? WHERE id = ?"
				_, err := db.Exec(ctx, statement, row.legacy, id.String())
				require.NoError(t, err)
			}
		}

		periodField := dialect.Placeholder(1)
		labelField := dialect.Placeholder(2)
		for index, row := range []struct{ label, instant, spelling string }{
			{"old-brigade", "2026-11-04T20:59:59Z", "2026-11-04 20:59:59+00:00"},
			{"picked-brigade", "2026-11-04T20:59:59.500Z", "2026-11-04T20:59:59.500Z"},
			{"outside-brigade", "2026-11-04T21:00:00Z", "2026-11-04 21:00:00+00:00"},
			{"shadow-brigade", "2026-11-04T20:59:59.500Z", "2026-11-04 20:59:59.500+00:00"},
		} {
			if !sqlite && row.label == "shadow-brigade" {
				continue
			}
			seedPeriod := time.Date(2025, 11, index+1, 0, 0, 0, 0, time.UTC)
			require.NoError(t, db.InfoRegSet(ctx, reg, map[string]any{"Мастер": "Master A"},
				map[string]any{"Бригада": row.label}, &seedPeriod))
			stamp, err := time.Parse(time.RFC3339Nano, row.instant)
			require.NoError(t, err)
			var period any = stamp
			if sqlite {
				period = row.spelling
			}
			_, err = db.Exec(ctx, "UPDATE "+metadata.InfoRegTableName(reg.Name)+
				" SET period = "+periodField+" WHERE бригада = "+labelField, period, row.label)
			require.NoError(t, err)
		}

		registry := runtime.NewRegistry()
		registry.Load(runtime.LoadOptions{Reports: []*reportpkg.Report{rep}, Entities: []*metadata.Entity{catalog},
			InfoRegs: []*metadata.InfoRegister{reg}})
		server := &Server{store: db, reg: registry}
		t.Cleanup(server.Close)
		router := chi.NewRouter()
		server.Mount(router)
		values := url.Values{"From": {"2026-11-04"}, "Through": {"2026-11-04"}}
		form := httptest.NewRequest(http.MethodPost, "/ui/report/PreciseBoundary", strings.NewReader(values.Encode()))
		form.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		page := httptest.NewRecorder()
		router.ServeHTTP(page, form)
		require.Equal(t, http.StatusOK, page.Code, page.Body.String())
		for _, label := range []string{"inside-start", "inside-fraction", "inside-local-start", "inside-local-last", "picked-brigade"} {
			require.Contains(t, page.Body.String(), label)
		}
		for _, label := range []string{"outside-", "old-brigade", "shadow-brigade"} {
			require.NotContains(t, page.Body.String(), label)
		}

		download := httptest.NewRecorder()
		router.ServeHTTP(download, httptest.NewRequest(http.MethodGet, "/ui/report/PreciseBoundary/excel?"+values.Encode(), nil))
		require.Equal(t, http.StatusOK, download.Code, download.Body.String())
		book, err := excelize.OpenReader(bytes.NewReader(download.Body.Bytes()))
		require.NoError(t, err)
		t.Cleanup(func() { _ = book.Close() })
		rows, err := book.GetRows(book.GetSheetName(0))
		require.NoError(t, err)
		cells := fmt.Sprint(rows)
		require.Equal(t, 4, strings.Count(cells, "picked-brigade"), rows)
		require.Contains(t, cells, "inside-start picked-brigade")
		require.Contains(t, cells, "inside-fraction picked-brigade")
		require.Contains(t, cells, "inside-local-start picked-brigade")
		require.Contains(t, cells, "inside-local-last picked-brigade")
		require.NotContains(t, cells, "outside-")
	})
}
