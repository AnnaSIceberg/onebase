package ui

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/dsl/ast"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/xuri/excelize/v2"
)

func TestTabularReportCalendarHTTPAndExcel(t *testing.T) {
	previous := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = previous })

	rep, err := reportpkg.ParseBytes([]byte("name: CalendarTabular\ncalendar_timezone: Europe/Moscow\nresult_proc: Build\n"))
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
		view := tabularHTTP(s, user, "own-session", http.MethodGet, "/ui/report/"+rep.Name+"?__run=1", nil)
		if view.Code != http.StatusForbidden {
			t.Fatalf("report without permission returned %d", view.Code)
		}
		user.Roles[0].Permissions.Reports[rep.Name] = []string{"run"}
		view = tabularHTTP(s, user, "own-session", http.MethodGet, "/ui/report/"+rep.Name+"?__run=1", nil)
		target := view.Header().Get("Location")
		if view.Code != http.StatusSeeOther || target == "" {
			t.Fatalf("tabular report returned HTTP %d: %s", view.Code, view.Body.String())
		}
		result := tabularHTTP(s, user, "own-session", http.MethodGet, target, nil)
		if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "05.11.2026 1:15:01") ||
			!strings.Contains(result.Body.String(), "Допосле") {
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
