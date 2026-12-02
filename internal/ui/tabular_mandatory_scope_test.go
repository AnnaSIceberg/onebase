package ui

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/dsl/ast"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/processor"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestReportSnapshotRejectsChangedMandatoryScope(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		fixture := newTableCardFixture(t, db)
		permissions := &fixture.user.Roles[0].Permissions
		fixture.s.reg.SetMandatoryRowAccess(&auth.MandatoryRowAccess{Rules: permissions.RowAccess})
		permissions.RowAccess = auth.RowAccess{}
		rep := &report.Report{Name: "ScopedRows", Title: "Scoped rows", ResultProc: "Build",
			Query: "ВЫБРАТЬ Номер КАК Номер ИЗ Документ.Ордер"}
		permissions.Reports = map[string][]string{rep.Name: {"run"}}
		program := mustParse(t, `Функция Build()
 Док = Новый ТабличныйДокумент;
 НомерСтроки = 1;
 Для Каждого Стр Из Результат Цикл
  Док.Ячейка(НомерСтроки, 1).Текст = Стр.Номер;
  НомерСтроки = НомерСтроки + 1;
 КонецЦикла;
 Возврат Док;
КонецФункции`)
		fixture.s.reg.Load(runtime.LoadOptions{
			Entities: []*metadata.Entity{fixture.card, fixture.orders},
			Reports:  []*report.Report{rep},
			Programs: map[string]*ast.Program{rep.Name: program},
		})
		request := func(method, path string) (int, string) {
			res := tabularHTTP(fixture.s, fixture.user, "same-session", method, path, nil)
			if method == http.MethodPost && res.Code == http.StatusSeeOther {
				return res.Code, res.Header().Get("Location")
			}
			return res.Code, res.Body.String()
		}
		code, snapshot := request(http.MethodPost, "/ui/report/ScopedRows")
		if code != http.StatusSeeOther || !strings.HasPrefix(snapshot, "/ui/tabular/") {
			t.Fatalf("could not create report: %d %s", code, snapshot)
		}
		for _, suffix := range []string{"", "/xlsx"} {
			if code, _ := request(http.MethodGet, snapshot+suffix); code != http.StatusOK {
				t.Fatalf("before revocation, %q: HTTP %d", suffix, code)
			}
		}
		fixture.saveBranches(t, "B")
		for _, suffix := range []string{"", "/xlsx"} {
			if code, _ := request(http.MethodGet, snapshot+suffix); code != http.StatusNotFound {
				t.Fatalf("after revocation, %q: HTTP %d", suffix, code)
			}
		}
		code, refreshed := request(http.MethodPost, "/ui/report/ScopedRows")
		if code != http.StatusSeeOther {
			t.Fatalf("cannot regenerate under the new scope: HTTP %d", code)
		}
		code, body := request(http.MethodGet, refreshed)
		if code != http.StatusOK || strings.Contains(body, "VISIBLE") || !strings.Contains(body, "HIDDEN") {
			t.Fatalf("unexpected rows in the regenerated report: HTTP %d", code)
		}
	})
}

func TestProcessorSnapshotRejectsChangedMandatoryScope(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		fixture := newTableCardFixture(t, db)
		permissions := &fixture.user.Roles[0].Permissions
		fixture.s.reg.SetMandatoryRowAccess(&auth.MandatoryRowAccess{Rules: permissions.RowAccess})
		permissions.RowAccess = auth.RowAccess{}
		form := processorExecutionForm(
			&metadata.FormElement{Kind: metadata.FormElementButton, Name: "Build", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Build"}},
			&metadata.FormElement{Kind: metadata.FormElementSpreadsheet, Name: "Sheet", DataPath: "Объект.Result"},
		)
		form.Attributes = []*metadata.FormAttribute{{Name: "Result", TypeRef: "SpreadsheetDocument"}}
		form.ProgramAST = mustParse(t, `Процедура Build()
 Док = Новый ТабличныйДокумент;
 З = Новый Запрос;
 З.Текст = "ВЫБРАТЬ Номер ИЗ Документ.Ордер";
 НомерСтроки = 1;
 Для Каждого Стр Из З.Выполнить() Цикл
  Док.Ячейка(НомерСтроки, 1).Текст = Стр.Номер;
  НомерСтроки = НомерСтроки + 1;
 КонецЦикла;
 Объект.Result = Док;
КонецПроцедуры`)
		proc := &processor.Processor{Name: "ScopedProcessor", Forms: []*metadata.FormModule{form}}
		fixture.s.reg.LoadProcessors([]*processor.Processor{proc})
		permissions.Processors = map[string][]string{proc.Name: {"run"}}
		post := tabularHTTP(fixture.s, fixture.user, "same-session", http.MethodPost, "/ui/processor/ScopedProcessor/form-event",
			url.Values{"_form": {form.Name}, "_element": {"Build"}, "_event": {string(metadata.FormEventOnClick)}})
		resp := decodeFormEventResponse(t, post.Body.Bytes())
		path := resp.TabularDocuments["result"]
		if post.Code != http.StatusOK || !resp.OK || path == "" {
			t.Fatalf("could not create processor result: %d %s", post.Code, post.Body.String())
		}
		check := func(expected int) {
			t.Helper()
			for _, suffix := range []string{"", "/xlsx"} {
				view := tabularHTTP(fixture.s, fixture.user, "same-session", http.MethodGet, path+suffix, nil)
				if view.Code != expected {
					t.Fatalf("snapshot %q: HTTP %d, want %d", suffix, view.Code, expected)
				}
			}
		}
		check(http.StatusOK)
		fixture.saveBranches(t, "B")
		check(http.StatusNotFound)
	})
}
