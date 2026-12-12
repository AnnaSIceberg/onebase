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
	"github.com/ivantit66/onebase/internal/dsl/ast"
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

func TestTabularReportCalendarHTTPAndExcel(t *testing.T) {
	previous := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = previous })

	rep, err := reportpkg.ParseBytes([]byte(`name: CalendarTabular
calendar_timezone: Europe/Moscow
result_proc: Build
params:
  - {name: From, type: date}
  - {name: Through, type: date, period_end_exclusive: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	program := mustParse(t, `Функция Build()
Д = Новый ТабличныйДокумент;
Д.Ячейка(1,1).Текст = ДатаОтчетаСтрокой("2026-11-04T22:15:01Z");
Д.Ячейка(2,1).Текст = "До" + ДатаОтчетаСтрокой(Неопределено) + "после";
Возврат Д;
КонецФункции`)
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		s, user, _ := tabularFixture(t, db)
		t.Cleanup(s.Close)
		s.reg.Load(runtime.LoadOptions{Reports: []*reportpkg.Report{rep}, Programs: map[string]*ast.Program{rep.Name: program}})
		path := "/ui/report/" + rep.Name + "?__run=1&From=2026-11-04&Through=2026-11-04"
		view := tabularHTTP(s, user, "own-session", http.MethodGet, path, nil)
		if view.Code != http.StatusForbidden {
			t.Fatalf("report without permission returned %d", view.Code)
		}
		user.Roles[0].Permissions.Reports[rep.Name] = []string{"run"}
		view = tabularHTTP(s, user, "own-session", http.MethodGet, path, nil)
		target := view.Header().Get("Location")
		if view.Code != http.StatusSeeOther || target == "" {
			t.Fatalf("tabular report returned HTTP %d: %s", view.Code, view.Body.String())
		}
		result := tabularHTTP(s, user, "own-session", http.MethodGet, target, nil)
		if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "05.11.2026 1:15:01") ||
			!strings.Contains(result.Body.String(), "Допосле") ||
			!strings.Contains(result.Body.String(), "CalendarTabular — 04.11.2026") ||
			strings.Contains(result.Body.String(), "CalendarTabular — 04.11.2026 – 05.11.2026") {
			t.Fatalf("unexpected report result: HTTP %d", result.Code)
		}
		download := tabularHTTP(s, user, "own-session", http.MethodGet, target+"/xlsx", nil)
		if download.Code != http.StatusOK {
			t.Fatalf("Excel returned HTTP %d", download.Code)
		}
		book, err := excelize.OpenReader(bytes.NewReader(download.Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = book.Close() })
		rows, err := book.GetRows(book.GetSheetName(0))
		if err != nil || len(rows) != 2 || rows[0][0] != "05.11.2026 1:15:01" || rows[1][0] != "Допосле" {
			t.Fatalf("unexpected Excel rows: %v, %v", rows, err)
		}
	})
}
