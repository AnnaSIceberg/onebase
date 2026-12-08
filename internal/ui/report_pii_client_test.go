package ui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/xuri/excelize/v2"
)

func TestReportPIICardHistoryDetailAndListExport(t *testing.T) {
	const current = "79990001001"
	const previous = "79990001002"
	const proof = "PUBLIC_TEST_ROW"
	s, entity := setupManagedEventsServer(t, "Процедура Открыть()\nКонецПроцедуры",
		map[metadata.FormEventType]string{metadata.FormEventOnOpen: "Открыть"}, []*metadata.FormElement{
			{Kind: metadata.FormElementField, Name: "Имя", DataPath: "Объект.Наименование"},
			{Kind: metadata.FormElementField, Name: "Номер", DataPath: "Объект.Телефон"},
		})
	entity.Fields = append(entity.Fields, metadata.Field{Name: "Телефон", Type: metadata.FieldTypeString, ReportPII: true})
	if err := s.store.Migrate(t.Context(), []*metadata.Entity{entity}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.EnsureAuditSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	for _, phone := range []string{previous, current} {
		if err := s.store.Upsert(t.Context(), entity.Name, id, map[string]any{"Наименование": proof, "Телефон": phone}, entity); err != nil {
			t.Fatal(err)
		}
	}
	role := func(name string, fields auth.FieldPolicies) *auth.Role {
		return &auth.Role{Name: name, Permissions: auth.Permission{
			Catalogs:    map[string][]string{entity.Name: {"read", "write"}},
			FieldAccess: auth.FieldAccess{Catalogs: map[string]auth.FieldPolicies{entity.Name: fields}},
		}}
	}
	operator := role("ОператорКЦ", nil)
	messenger := role("ОператорМессенджера", auth.FieldPolicies{"Телефон": {}})
	lead := role("Читатель с разрешением", auth.FieldPolicies{"Телефон": {Read: "full"}})
	for _, tc := range []struct {
		name  string
		roles []*auth.Role
		admin bool
		full  bool
	}{
		{name: "operator", roles: []*auth.Role{operator}},
		{name: "operator-and-messenger", roles: []*auth.Role{operator, messenger}},
		{name: "explicit-permission", roles: []*auth.Role{operator, lead}, full: true},
		{name: "admin", admin: true, full: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &auth.User{ID: uuid.NewString(), Login: tc.name, Roles: tc.roles, IsAdmin: tc.admin}
			router := chi.NewRouter()
			router.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					next.ServeHTTP(w, r.WithContext(auth.ContextWithUser(r.Context(), user)))
				})
			})
			s.Mount(router)
			base := "/ui/catalog/" + url.PathEscape(entity.Name)
			row := base + "/" + id.String()
			request := func(method, path string, body url.Values) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(method, path, strings.NewReader(body.Encode()))
				if method == http.MethodPost {
					r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				}
				w := httptest.NewRecorder()
				router.ServeHTTP(w, r)
				if w.Code != http.StatusOK {
					t.Fatalf("%s %s: HTTP %d: %s", method, path, w.Code, w.Body.String())
				}
				return w
			}
			check := func(path, text string) {
				t.Helper()
				if strings.Contains(text, current) != tc.full {
					t.Errorf("%s: raw phone presence differs from the field policy", path)
				}
				if !strings.Contains(text, proof) && path != "history" {
					t.Errorf("%s: the response omitted the test record", path)
				}
			}
			check("card", request("GET", row, nil).Body.String())
			check("list", request("GET", base, nil).Body.String())
			check("detail", request("GET", row+"/detail-panel", nil).Body.String())
			history := request("GET", row+"/history", nil).Body.String()
			check("history", history)
			if strings.Contains(history, previous) != tc.full {
				t.Error("history: previous phone presence differs from the field policy")
			}
			form := url.Values{
				"_id": {id.String()}, "_kind": {"object"}, "_event": {string(metadata.FormEventOnOpen)},
			}
			response := request("POST", base+"/form-event", form)
			if !decodeFormEventResponse(t, response.Body.Bytes()).OK {
				t.Fatalf("opening event failed: %s", response.Body.String())
			}
			check("form-event", response.Body.String())
			workbook, err := excelize.OpenReader(bytes.NewReader(request("GET", base+"/excel", nil).Body.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			defer workbook.Close()
			rows, err := workbook.GetRows(workbook.GetSheetName(0))
			if err != nil {
				t.Fatal(err)
			}
			var cells []string
			for _, row := range rows {
				cells = append(cells, strings.Join(row, "|"))
			}
			check("Excel", strings.Join(cells, "\n"))
		})
	}
}
