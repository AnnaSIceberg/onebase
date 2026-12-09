package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestListSettingsAdditionalFieldsAndReferencePermissionsHTTP(t *testing.T) {
	const label = "Row label"
	ref := &metadata.Entity{Name: "Team", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Наименование", Type: metadata.FieldTypeString},
		{Name: "Region", Type: metadata.FieldTypeString},
	}}
	ent := &metadata.Entity{Name: "Request", Kind: metadata.KindDocument, ListForm: []string{"Number"},
		ListFilters: []string{"Number"}, Fields: []metadata.Field{
			{Name: "Number", Type: metadata.FieldTypeString},
			{Name: "Region", Type: metadata.FieldTypeString},
			{Name: "Team", Type: metadata.FieldType("reference:Team"), RefEntity: "Team"},
			{Name: "Phone", Type: metadata.FieldTypeString, PII: true},
			{Name: "PublicReportPhone", Type: metadata.FieldTypeString, ReportPII: true},
			{Name: "InternalFlag", Type: metadata.FieldTypeBool, ListHidden: true},
			{Name: "SyncKey", Type: metadata.FieldTypeString},
			{Name: "OtherSensitive", Type: metadata.FieldTypeString},
		}}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{ref, ent})
	s.cfg.ListSettingsExcludedFields = map[string][]string{ent.Name: {"SyncKey"}}
	s.cfg.UIExceptRoles = []string{"Legacy"}
	put := func(e *metadata.Entity, f map[string]any) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if err := s.store.Upsert(ctx, e.Name, id, f, e); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ownRef := put(ref, map[string]any{"Наименование": label, "Region": "A"})
	otherRef := put(ref, map[string]any{"Наименование": "Hidden team name", "Region": "B"})
	put(ent, map[string]any{"Number": "WORK-A", "Region": "A", "Team": ownRef, "Phone": "Private phone A",
		"PublicReportPhone": "Private report phone A", "OtherSensitive": "Restricted field A", "SyncKey": "Internal A"})
	put(ent, map[string]any{"Number": "WORK-B", "Region": "A", "Team": otherRef})
	put(ent, map[string]any{"Number": "HIDDEN-ROW", "Region": "B", "Team": ownRef})

	policy := auth.RowPolicy{Field: "Region", Op: "eq", Value: auth.RowValue{Literal: "A"}}
	user := func(login, role string, allowTeam bool) *auth.User {
		perm := auth.Permission{
			Documents: map[string][]string{ent.Name: {"read"}},
			RowAccess: auth.RowAccess{
				Documents: map[string]auth.RowPolicies{ent.Name: {"read": policy}},
				Catalogs:  map[string]auth.RowPolicies{ref.Name: {"read": policy}},
			},
			FieldAccess: auth.FieldAccess{Documents: map[string]auth.FieldPolicies{ent.Name: {"OtherSensitive": {Read: "hide"}}}},
		}
		if allowTeam {
			perm.Catalogs = map[string][]string{ref.Name: {"read"}}
		}
		return &auth.User{ID: uuid.NewString(), Login: login, Roles: []*auth.Role{{Name: role, Permissions: perm}}}
	}
	router := chi.NewRouter()
	s.Mount(router)
	req := func(u *auth.User, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		r = r.WithContext(auth.ContextWithUser(r.Context(), u))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	path := "/ui/document/request"
	save := func(u *auth.User) {
		t.Helper()
		form := url.Values{"__list_settings": {`{"columns":[{"field":"Number","visible":true},{"field":"Team","visible":true},{"field":"Phone","visible":true},{"field":"SyncKey","visible":true},{"field":"OtherSensitive","visible":true},{"field":"id","visible":true}]}`}}
		w := req(u, http.MethodPost, path+"/list-settings/save", form.Encode())
		if w.Code != http.StatusSeeOther {
			t.Fatalf("save HTTP %d: %s", w.Code, w.Body)
		}
	}
	for _, role := range []string{"Manager", "Legacy"} {
		t.Run(role, func(t *testing.T) {
			u := user(role, role, true)
			w := req(u, http.MethodGet, path, "")
			if w.Code != http.StatusOK {
				t.Fatalf("list HTTP %d", w.Code)
			}
			before := w.Body.String()
			if !strings.Contains(before, "data-ob-ls-add") {
				t.Fatal("missing add-column control")
			}
			w = req(u, http.MethodGet, path+"/list-settings/fields", "")
			var fields []EnumOption
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &fields) != nil {
				t.Fatalf("invalid field choices: %d %s", w.Code, w.Body)
			}
			choices := make(map[string]bool)
			for _, field := range fields {
				choices[field.Value] = true
			}
			if !choices["Team"] || strings.Contains(before, `data-ob-ls-field="Team"`) {
				t.Fatal("additional column must be selectable and initially hidden")
			}
			for _, name := range []string{"Phone", "PublicReportPhone", "InternalFlag", "SyncKey", "OtherSensitive", "id"} {
				if choices[name] {
					t.Fatalf("excluded field in choices: %s", name)
				}
			}
			save(u)
			w = req(u, http.MethodGet, path, "")
			body := w.Body.String()
			if w.Code != http.StatusOK || !strings.Contains(body, `data-ob-ls-field="Team"`) || !strings.Contains(body, label) {
				t.Fatal("saved column or readable reference value is missing")
			}
			for _, private := range []string{"Hidden team name", otherRef.String(), "HIDDEN-ROW", "Private phone A", "Restricted field A", `data-ob-ls-field="SyncKey"`, `data-ob-ls-field="Phone"`, `data-ob-ls-field="OtherSensitive"`, `data-ob-ls-field="id"`} {
				if strings.Contains(body, private) {
					t.Fatalf("found protected value or forbidden column: %q", private)
				}
			}
		})
	}
	u := user("target-denied", "Manager", false)
	save(u)
	w := req(u, http.MethodGet, path, "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `data-ob-ls-field="Team"`) || strings.Contains(w.Body.String(), label) {
		t.Fatal("column request must not grant access to target catalog")
	}
}
