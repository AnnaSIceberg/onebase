package ui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/dsl/ast"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

// Real HTTP report execution must classify native denial identically inside
// result_proc and direct SQL. User text, syntax errors and SQL failures are not ACL.
func TestReportResultQueryAccessStatusMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		source := &metadata.Entity{Name: "ResultAccessSource", Kind: metadata.KindCatalog, Fields: []metadata.Field{{Name: "Name", Type: metadata.FieldTypeString}}}
		missing := &metadata.Entity{Name: "ResultAccessMissing", Kind: metadata.KindCatalog, Fields: source.Fields}
		if err := db.Migrate(ctx, []*metadata.Entity{source}); err != nil {
			t.Fatal(err)
		}
		if err := db.Upsert(ctx, source.Name, uuid.New(), map[string]any{"Name": "SECRET_SOURCE_MARKER"}, source); err != nil {
			t.Fatal(err)
		}
		text := `ВЫБРАТЬ S.Name КАК ReportName ИЗ Справочник.ResultAccessSource КАК S`
		body := func(queryText string, rethrow bool) string {
			call := `Строки=З.Выполнить();`
			if rethrow {
				call = `Строки=Неопределено; Попытка Строки=З.Выполнить(); Исключение ВызватьИсключение; КонецПопытки;`
			}
			return fmt.Sprintf(`Функция Build()
З=Новый Запрос; З.Текст="%s"; %s
Д=Новый ТабличныйДокумент; Д.Ячейка(1,1).Значение=Строки.Количество(); Возврат Д;
КонецФункции`, queryText, call)
		}
		reports := []*reportpkg.Report{
			{Name: "AccessDirect", Query: text},
			{Name: "AccessFixed", Query: text, FixedQuerySourceRead: map[string][]string{"Ads": {"catalog:" + source.Name}}},
			{Name: "AccessFixedExternal", Query: text, External: true, FixedQuerySourceRead: map[string][]string{"Ads": {"catalog:" + source.Name}}},
			{Name: "AccessScoped", ResultProc: "Build", SourceRead: map[string][]string{"Ads": {"catalog:" + source.Name}}},
			{Name: "AccessScopedExternal", ResultProc: "Build", External: true, SourceRead: map[string][]string{"Ads": {"catalog:" + source.Name}}},
			{Name: "AccessWithQuery", Query: `ВЫБРАТЬ 1 КАК Marker`, ResultProc: "Build"},
			{Name: "AccessQueryless", ResultProc: "Build"},
			{Name: "AccessRethrow", ResultProc: "Build"},
			{Name: "AccessFakeText", ResultProc: "Build"},
			{Name: "AccessPersonalDenied", ResultProc: "Build"},
			{Name: "AccessBadQuery", ResultProc: "Build"},
			{Name: "AccessSQLFailure", ResultProc: "Build"},
		}
		for _, name := range []string{"AccessFixedRenderer", "AccessFixedRendererDSL", "AccessFixedRendererExternal"} {
			reports = append(reports, &reportpkg.Report{
				Name: name, Query: text, ResultProc: "Build",
				External:             name == "AccessFixedRendererExternal",
				FixedQuerySourceRead: map[string][]string{"Ads": {"catalog:" + source.Name}},
			})
		}
		renderPrepared := mustParse(t, `Функция Build()
Д=Новый ТабличныйДокумент;
Д.Ячейка(1,1).Значение=Результат[0].ReportName;
Возврат Д;
КонецФункции`)
		programs := map[string]*ast.Program{
			"AccessFixedRenderer":         renderPrepared,
			"AccessFixedRendererDSL":      mustParse(t, body(text, false)),
			"AccessFixedRendererExternal": renderPrepared,
			"AccessScoped":                mustParse(t, body(text, false)),
			"AccessScopedExternal":        mustParse(t, body(text, false)),
			"AccessWithQuery":             mustParse(t, body(text, false)), "AccessQueryless": mustParse(t, body(text, false)), "AccessRethrow": mustParse(t, body(text, true)),
			"AccessPersonalDenied": mustParse(t, `Функция Build() ОтказатьВДоступеКОтчету("Нет личного права доступа к отчёту 400."); КонецФункции`),
			"AccessFakeText":       mustParse(t, `Функция Build() ВызватьИсключение "нет доступа к объекту: ResultAccessSource"; КонецФункции`),
			// PostgreSQL accepts a zero-column SELECT; an unmatched parenthesis is invalid on both dialects.
			"AccessBadQuery":   mustParse(t, body(`ВЫБРАТЬ (`, false)),
			"AccessSQLFailure": mustParse(t, body(`ВЫБРАТЬ Name ИЗ Справочник.ResultAccessMissing`, false)),
		}
		reg := runtime.NewRegistry()
		reg.Load(runtime.LoadOptions{Entities: []*metadata.Entity{source, missing}, Reports: reports, Programs: programs})
		interp := interpreter.New()
		interp.LookupProc = reg.GetModuleProc
		s := &Server{reg: reg, store: db, interp: interp, messages: NewMessageStore(), lockMgr: runtime.NewLockManager(), ops: newOperationLimiter()}
		s.entitySvc = s.newEntityService(nil)
		t.Cleanup(s.Close)
		runs := map[string][]string{}
		for _, r := range reports {
			runs[r.Name] = []string{"run"}
		}
		denied := &auth.User{ID: uuid.NewString(), Login: "denied", Roles: []*auth.Role{{Name: "NoSource", Permissions: auth.Permission{Reports: runs}}}}
		allowed := &auth.User{ID: uuid.NewString(), Login: "allowed", Roles: []*auth.Role{{Name: "SourceRead", Permissions: auth.Permission{Reports: runs, Catalogs: map[string][]string{source.Name: {"read"}, missing.Name: {"read"}}}}}}
		for _, name := range []string{"AccessDirect", "AccessWithQuery", "AccessQueryless", "AccessRethrow"} {
			t.Run("denied/"+name, func(t *testing.T) {
				w := tabularHTTP(s, denied, "session", "POST", "/ui/report/"+name, nil)
				if w.Code != http.StatusForbidden || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "SECRET_SOURCE_MARKER") {
					t.Fatalf("denial must be403 without result: HTTP%d", w.Code)
				}
			})
		}
		for _, name := range []string{"AccessDirect", "AccessWithQuery", "AccessQueryless"} {
			t.Run("allowed/"+name, func(t *testing.T) {
				w := tabularHTTP(s, allowed, "session", "POST", "/ui/report/"+name, nil)
				if name == "AccessDirect" {
					if w.Code != 200 || !strings.Contains(w.Body.String(), "SECRET_SOURCE_MARKER") {
						t.Fatal("direct positive control failed")
					}
					return
				}
				if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "/ui/tabular/") {
					t.Fatalf("native positive control HTTP%d: %s", w.Code, w.Body.String())
				}
				if view := tabularHTTP(s, allowed, "session", "GET", w.Header().Get("Location"), nil); view.Code != 200 {
					t.Fatalf("native viewer HTTP%d", view.Code)
				}
			})
		}
		ads := &auth.User{ID: uuid.NewString(), Roles: []*auth.Role{{Name: "Ads", Permissions: auth.Permission{Reports: runs}}}}
		fixed := tabularHTTP(s, ads, "session", "POST", "/ui/report/AccessFixed", nil)
		if fixed.Code != http.StatusOK || !strings.Contains(fixed.Body.String(), "SECRET_SOURCE_MARKER") {
			t.Fatalf("fixed project query must use its own scope, HTTP%d", fixed.Code)
		}
		form := tabularHTTP(s, ads, "session", "GET", "/ui/report/AccessFixed?__ob_report_form=1", nil)
		if form.Code != http.StatusOK || !strings.Contains(strings.ToLower(form.Body.String()), `"name":"reportname"`) {
			t.Fatalf("fixed query filter field must be present in report form: HTTP%d", form.Code)
		}
		formFilter := url.Values{"__settings": {`{"filters":[{"field":"ReportName","op":"eq","value":"different"}]}`}}
		filtered := tabularHTTP(s, ads, "session", "POST", "/ui/report/AccessFixed", formFilter)
		if filtered.Code != http.StatusOK || strings.Contains(filtered.Body.String(), "SECRET_SOURCE_MARKER") {
			t.Fatalf("fixed query filter must actually filter the result: HTTP%d", filtered.Code)
		}
		for _, name := range []string{"AccessFixed", "AccessFixedExternal"} {
			if w := tabularHTTP(s, denied, "session", "POST", "/ui/report/"+name, nil); w.Code != http.StatusForbidden {
				t.Fatalf("fixed scope crossed role on %s: HTTP%d", name, w.Code)
			}
		}
		if w := tabularHTTP(s, ads, "session", "POST", "/ui/report/AccessFixedExternal", nil); w.Code != http.StatusForbidden {
			t.Fatalf("fixed scope trusted external query: HTTP%d", w.Code)
		}
		prepared := tabularHTTP(s, ads, "session", "POST", "/ui/report/AccessFixedRenderer", nil)
		if prepared.Code != http.StatusSeeOther {
			t.Fatalf("fixed query could not supply rows to its renderer: HTTP%d %s", prepared.Code, prepared.Body.String())
		}
		view := tabularHTTP(s, ads, "session", "GET", prepared.Header().Get("Location"), nil)
		if view.Code != http.StatusOK || !strings.Contains(view.Body.String(), "SECRET_SOURCE_MARKER") {
			t.Fatalf("renderer did not receive prepared rows: HTTP%d", view.Code)
		}
		export := tabularHTTP(s, ads, "session", "GET", "/ui/report/AccessFixedRenderer/excel", nil)
		if export.Code != http.StatusOK || !strings.HasPrefix(export.Body.String(), "PK") {
			t.Fatalf("fixed query could not supply rows to the XLSX renderer: HTTP%d", export.Code)
		}
		for _, name := range []string{"AccessFixedRendererDSL", "AccessFixedRendererExternal"} {
			if w := tabularHTTP(s, ads, "session", "POST", "/ui/report/"+name, nil); w.Code != http.StatusForbidden {
				t.Fatalf("fixed query scope crossed its boundary on %s: HTTP%d", name, w.Code)
			}
			if w := tabularHTTP(s, ads, "session", "GET", "/ui/report/"+name+"/excel", nil); w.Code != http.StatusForbidden {
				t.Fatalf("fixed query scope crossed its XLSX boundary on %s: HTTP%d", name, w.Code)
			}
		}
		if w := tabularHTTP(s, denied, "session", "POST", "/ui/report/AccessFixedRenderer", nil); w.Code != http.StatusForbidden {
			t.Fatalf("fixed scope granted rendering to another role: HTTP%d", w.Code)
		}
		wScoped := tabularHTTP(s, ads, "session", "POST", "/ui/report/AccessScoped", nil)
		if wScoped.Code != http.StatusSeeOther {
			t.Fatalf("scope changed report: HTTP%d %s", wScoped.Code, wScoped.Body.String())
		}
		for _, name := range []string{"AccessDirect", "AccessQueryless", "AccessScopedExternal"} {
			if w := tabularHTTP(s, ads, "session", "POST", "/ui/report/"+name, nil); w.Code != http.StatusForbidden {
				t.Fatalf("scope escaped to %s: HTTP%d", name, w.Code)
			}
		}
		if w := tabularHTTP(s, denied, "session", "POST", "/ui/report/AccessScoped", nil); w.Code != http.StatusForbidden {
			t.Fatalf("scope granted to another role: HTTP%d", w.Code)
		}
		w := tabularHTTP(s, denied, "session", "POST", "/ui/report/AccessPersonalDenied", nil)
		if w.Code != http.StatusForbidden || w.Header().Get("Location") != "" ||
			strings.TrimSpace(w.Body.String()) != "Нет личного права доступа к отчёту 400." {
			t.Fatalf("expected a clean refusal without a report, HTTP%d: %s", w.Code, w.Body.String())
		}
		for _, name := range []string{"AccessFakeText", "AccessBadQuery", "AccessSQLFailure"} {
			t.Run("genuine-error/"+name, func(t *testing.T) {
				w := tabularHTTP(s, allowed, "session", "POST", "/ui/report/"+name, nil)
				if w.Code != 500 || w.Header().Get("Location") != "" {
					t.Fatalf("ordinary error misclassified HTTP%d", w.Code)
				}
			})
		}
	})
}
