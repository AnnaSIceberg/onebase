package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/dsl/ast"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestReportExplicitWriteKeepsOutputReadOnly(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		ir := &metadata.InfoRegister{Name: "SummaryData",
			Dimensions: []metadata.Field{{Name: "Slice", Type: metadata.FieldTypeString}},
			Resources:  []metadata.Field{{Name: "Total", Type: metadata.FieldTypeNumber}}}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{ir}); err != nil {
			t.Fatal(err)
		}
		s := newSubmitTestServerOn(t, db, nil)
		rep := &report.Report{Name: "Summary", Query: "ВЫБРАТЬ 7 КАК Total", ResultProc: "Render",
			Params: []report.Param{{Name: "NewMode", Type: "bool"}},
			FormActions: &report.FormActions{
				Links: []report.FormActionLink{
					{Label: "Restricted", Target: "inforeg:" + ir.Name, AdminOnly: true},
					{Label: "Ordinary", Target: "inforeg:" + ir.Name},
				},
				Write: &report.FormActionWrite{Label: "Save", Procedure: "Save", Register: ir.Name, EnabledBy: "NewMode"},
			},
		}
		source := `
Функция Render()
    ТД = Новый ТабличныйДокумент;
    ТД.Ячейка(1,1).Значение = Результат[0].Total;
    Возврат ТД;
КонецФункции
Процедура Save()
    Р = РегистрыСведений.SummaryData.СоздатьМенеджерЗаписи();
    Р.Slice = "month";
    Р.Total = Результат[0].Total;
    Р.Записать();
КонецПроцедуры`
		s.reg.Load(runtime.LoadOptions{Reports: []*report.Report{rep}, InfoRegs: []*metadata.InfoRegister{ir},
			Programs: map[string]*ast.Program{rep.Name: mustParse(t, source)}})

		roles := func(regPerms []string) *auth.User {
			return &auth.User{ID: uuid.NewString(), Login: "writer", Roles: []*auth.Role{{
				Name: "Reports", Permissions: auth.Permission{Reports: map[string][]string{rep.Name: {"run"}},
					InfoRegs: map[string][]string{ir.Name: regPerms}},
			}}}
		}
		writer := roles([]string{"read", "write"})
		reader := roles([]string{"read"})
		path := "/ui/report/" + rep.Name
		for _, u := range []*auth.User{writer, {ID: uuid.NewString(), Login: "admin", IsAdmin: true}} {
			w := tabularHTTP(s, u, "session", http.MethodGet, path+"?__ob_report_form=1", nil)
			body := w.Body.String()
			disabled := strings.Contains(body, `disabled>Restricted</button>`)
			ordinary := strings.Contains(body, `href="/ui/inforeg/summarydata">Ordinary</a>`)
			if w.Code != http.StatusOK || disabled == u.IsAdmin || !ordinary ||
				(u.IsAdmin && !strings.Contains(body, `href="/ui/inforeg/summarydata">Restricted</a>`)) {
				t.Fatalf("report form links: status %d, admin %v, restricted disabled %v, ordinary active %v", w.Code, u.IsAdmin, disabled, ordinary)
			}
		}
		const flag = "__ob_report_write"
		for _, tc := range []struct {
			user *auth.User
			url  string
			data url.Values
			want int
		}{
			{writer, path, url.Values{flag: {"1"}}, http.StatusForbidden},
			{reader, path, url.Values{flag: {"1"}, "NewMode": {"true"}}, http.StatusForbidden},
			{writer, path + "?" + flag + "=1", url.Values{"NewMode": {"true"}}, http.StatusSeeOther},
		} {
			w := tabularHTTP(s, tc.user, "session", http.MethodPost, tc.url, tc.data)
			if w.Code != tc.want {
				t.Fatalf("HTTP %d, want %d", w.Code, tc.want)
			}
			rows, err := db.InfoRegList(ctx, ir, storage.RegFilter{})
			if err != nil || len(rows) != 0 {
				t.Fatalf("unexpected stored result: %v, %v", rows, err)
			}
		}
		w := tabularHTTP(s, writer, "session", http.MethodPost, path, url.Values{flag: {"1"}, "NewMode": {"true"}})
		if w.Code != http.StatusSeeOther || !strings.EqualFold(w.Header().Get("Location"), "/ui/inforeg/summarydata") {
			t.Fatalf("write: HTTP %d to %q", w.Code, w.Header().Get("Location"))
		}
		rows, err := db.InfoRegList(ctx, ir, storage.RegFilter{})
		if err != nil || len(rows) != 1 {
			t.Fatalf("expected one stored result: %v, %v", rows, err)
		}

		rep.FormActions.Write.StayOnReport = true
		w = tabularHTTP(s, writer, "session", http.MethodPost, path, url.Values{flag: {"1"}, "NewMode": {"true"}})
		if w.Code != http.StatusOK || w.Header().Get("Location") != "" ||
			!strings.Contains(w.Body.String(), "Данные записаны") {
			t.Fatalf("report form after write: HTTP %d to %q", w.Code, w.Header().Get("Location"))
		}
		rows, err = db.InfoRegList(ctx, ir, storage.RegFilter{})
		if err != nil || len(rows) != 1 {
			t.Fatalf("expected in-place replacement: %v, %v", rows, err)
		}
	})
}
