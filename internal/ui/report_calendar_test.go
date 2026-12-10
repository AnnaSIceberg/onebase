package ui

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/xuri/excelize/v2"
)

func TestReportCalendarDayHTTPAndExcel(t *testing.T) {
	previous := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = previous })

	rep, err := reportpkg.ParseBytes([]byte(`name: Calendar
calendar_timezone: America/New_York
params:
  - {name: From, type: date}
  - {name: Through, type: date, period_end_exclusive: true}
query: |
  ВЫБРАТЬ Наименование КАК Название, Момент
  ИЗ Справочник.СобытиеКалендаря
  ГДЕ Момент >= &From И Момент < &Through
composition:
  detail: true
  detail_fields:
    - {field: Название}
    - {field: Момент}
`))
	if err != nil {
		t.Fatal(err)
	}
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		catalog := &metadata.Entity{Name: "СобытиеКалендаря", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{{Name: "Наименование", Type: metadata.FieldTypeString},
				{Name: "Момент", Type: metadata.FieldTypeDate}}}
		if err := db.Migrate(ctx, []*metadata.Entity{catalog}); err != nil {
			t.Fatal(err)
		}
		// 8 March is a 23-hour day in New York. UTC process time differs
		// from both the start and end offsets of that business day.
		for _, row := range []struct{ name, stamp string }{
			{"outside-before", "2026-03-08T04:59:59.500Z"},
			{"inside-start", "2026-03-08T05:00:00Z"},
			{"inside-end", "2026-03-09T03:59:59.500Z"},
			{"outside-after", "2026-03-09T04:00:00Z"},
		} {
			stamp, err := time.Parse(time.RFC3339Nano, row.stamp)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Upsert(ctx, catalog.Name, uuid.New(), map[string]any{
				"Наименование": row.name, "Момент": stamp,
			}, catalog); err != nil {
				t.Fatal(err)
			}
		}

		registry := runtime.NewRegistry()
		registry.Load(runtime.LoadOptions{Reports: []*reportpkg.Report{rep}, Entities: []*metadata.Entity{catalog}})
		server := &Server{store: db, reg: registry}
		t.Cleanup(server.Close)
		router := chi.NewRouter()
		server.Mount(router)
		values := url.Values{"From": {"2026-03-08"}, "Through": {"2026-03-08"}}
		form := httptest.NewRequest(http.MethodPost, "/ui/report/Calendar", strings.NewReader(values.Encode()))
		form.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		page := httptest.NewRecorder()
		router.ServeHTTP(page, form)
		if page.Code != http.StatusOK {
			t.Fatalf("report returned %d: %s", page.Code, page.Body.String())
		}
		for _, text := range []string{"inside-start", "08.03.2026", "inside-end", "08.03.2026 23:59:59"} {
			if !strings.Contains(page.Body.String(), ">"+text+"</td>") {
				t.Errorf("missing report cell %q", text)
			}
		}
		if strings.Contains(page.Body.String(), ">outside-") {
			t.Error("the neighbouring day entered the report")
		}

		download := httptest.NewRecorder()
		router.ServeHTTP(download, httptest.NewRequest(http.MethodGet, "/ui/report/Calendar/excel?"+values.Encode(), nil))
		if download.Code != http.StatusOK {
			t.Fatalf("Excel returned %d: %s", download.Code, download.Body.String())
		}
		book, err := excelize.OpenReader(bytes.NewReader(download.Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = book.Close() })
		rows, err := book.GetRows(book.GetSheetName(0))
		if err != nil {
			t.Fatal(err)
		}
		var cells []string
		for _, row := range rows {
			cells = append(cells, row...)
		}
		got := strings.Join(cells, " ")
		if !strings.Contains(got, "inside-start 08.03.2026") ||
			!strings.Contains(got, "inside-end 08.03.2026 23:59:59") || strings.Contains(got, "outside-") {
			t.Fatalf("unexpected Excel rows: %v", rows)
		}
	})
}
