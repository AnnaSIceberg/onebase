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

func TestConditionalClientMaskCardHistoryDetailAndListExport(t *testing.T) {
	const current = "79990001001"
	const previous = "79990001002"
	const incoming = "74950001003"
	const incomingPrevious = "74950001004"
	const reportOnly = "OTHER_REPORT_PII_1005"
	const proof = "PUBLIC_TEST_ROW"
	s, entity := setupManagedEventsServer(t, "Процедура Открыть()\nКонецПроцедуры",
		map[metadata.FormEventType]string{metadata.FormEventOnOpen: "Открыть"}, []*metadata.FormElement{
			{Kind: metadata.FormElementField, Name: "Имя", DataPath: "Объект.Наименование"},
			{Kind: metadata.FormElementField, Name: "Номер", DataPath: "Объект.Телефон"},
			{Kind: metadata.FormElementField, Name: "Описание", DataPath: "Объект.Описание"},
		})
	entity.Fields = append(entity.Fields,
		metadata.Field{Name: "Телефон", Type: metadata.FieldTypeString, ReportPII: true},
		metadata.Field{Name: "ВидЗвонка", Type: metadata.FieldTypeString},
		metadata.Field{Name: "Описание", Type: metadata.FieldTypeString, ReportPII: true},
	)
	if err := s.store.Migrate(t.Context(), []*metadata.Entity{entity}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.EnsureAuditSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	id, inbound := uuid.New(), uuid.New()
	save := func(key uuid.UUID, kind, phone string) {
		t.Helper()
		if err := s.store.Upsert(t.Context(), entity.Name, key, map[string]any{
			"Наименование": proof, "Телефон": phone, "ВидЗвонка": kind, "Описание": reportOnly,
		}, entity); err != nil {
			t.Fatal(err)
		}
	}
	save(id, "Исходящий", previous)
	save(id, "Исходящий", current)
	save(inbound, "Входящий", incomingPrevious)
	save(inbound, "Входящий", incoming)
	role := func(name string, fields auth.FieldPolicies) *auth.Role {
		return &auth.Role{Name: name, Permissions: auth.Permission{
			Catalogs:    map[string][]string{entity.Name: {"read", "write"}},
			FieldAccess: auth.FieldAccess{Catalogs: map[string]auth.FieldPolicies{entity.Name: fields}},
		}}
	}
	operatorPolicy := auth.FieldPolicies{"Телефон": {ClientMaskUnless: map[string][]string{"ВидЗвонка": {"Входящий"}}}}
	operator := role("ОператорКЦ", operatorPolicy)
	messenger := role("ОператорМессенджера", operatorPolicy)
	lead := role("РуководительКЦ", nil)
	for _, tc := range []struct {
		name  string
		roles []*auth.Role
		admin bool
		full  bool
	}{
		{name: "operator", roles: []*auth.Role{operator}},
		{name: "messenger", roles: []*auth.Role{messenger}},
		{name: "operator-and-messenger", roles: []*auth.Role{operator, messenger}},
		{name: "lead", roles: []*auth.Role{lead}, full: true},
		{name: "combined-lead", roles: []*auth.Role{operator, lead}, full: true},
		{name: "otk", roles: []*auth.Role{role("ОТКСотрудник", nil)}, full: true},
		{name: "manager", roles: []*auth.Role{role("МенеджерНаправления", nil)}, full: true},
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
			card := request("GET", row, nil).Body.String()
			check("card", card)
			if !strings.Contains(card, reportOnly) {
				t.Error("unrelated report_pii must remain visible as before")
			}
			list := request("GET", base, nil).Body.String()
			check("list", list)
			if !strings.Contains(list, incoming) {
				t.Error("list unexpectedly hid the company line")
			}
			check("detail", request("GET", row+"/detail-panel", nil).Body.String())
			history := request("GET", row+"/history", nil).Body.String()
			check("history", history)
			if strings.Contains(history, previous) != tc.full {
				t.Error("history: previous phone presence differs from the field policy")
			}
			inboundRow := base + "/" + inbound.String()
			inHistory := request("GET", inboundRow+"/history", nil).Body.String()
			if !strings.Contains(inHistory, incoming) || !strings.Contains(inHistory, incomingPrevious) {
				t.Error("incoming history unexpectedly hid the company line")
			}
			form := url.Values{
				"_id": {id.String()}, "_kind": {"object"}, "_event": {string(metadata.FormEventOnOpen)},
				"ВидЗвонка": {"Входящий"},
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
			spreadsheet := strings.Join(cells, "\n")
			check("Excel", spreadsheet)
			if !strings.Contains(spreadsheet, incoming) {
				t.Error("Excel unexpectedly hid the company line")
			}
		})
	}
}
