package ui

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestPersonalFiltersRightsAndRows(t *testing.T) {
	ent := &metadata.Entity{Kind: metadata.KindCatalog, Name: "Source", Fields: []metadata.Field{
		{Name: "Title", Type: metadata.FieldTypeString},
		{Name: "Secret", Type: metadata.FieldTypeString, PII: true},
		{Name: "Tenant", Type: metadata.FieldTypeString},
	}}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{ent})
	for _, tenant := range []string{"a", "b"} {
		for _, title := range []string{"До АВИТО%_! после", "Авито"} {
			if err := s.store.Upsert(ctx, ent.Name, uuid.New(), map[string]any{"Title": title, "Tenant": tenant}, ent); err != nil {
				t.Fatal(err)
			}
		}
	}
	req := httptest.NewRequest("GET", "/ui/catalog/source", nil)
	req = req.WithContext(auth.ContextWithUser(req.Context(), &auth.User{ID: "first", Login: "first", IsAdmin: true}))
	raw := `{"Title":{"Field":"Title","Op":"contains","Values":["Авито%_!"]},"Secret":{"Field":"Secret","Op":"eq","Values":["hidden"]}}`
	if err := s.store.SaveListUserSettings(ctx, personalKey(ent), ent.Name, personalOwner(req), raw); err != nil {
		t.Fatal(err)
	}
	p := storage.ListParams{RowFilter: &storage.Predicate{Field: "Tenant", Op: "eq", Value: "a"}, RowFilterEvaluated: true}
	if panel, err := s.personalPanelFor(req, ent, &p); err != nil || panel != nil {
		t.Fatal("feature must be opt-in")
	}
	s.cfg.PersonalFilters = true
	panel, err := s.personalPanelFor(req, ent, &p)
	if err != nil || len(panel.Selected) != 1 || panel.Selected[0].Name != "Title" || len(p.UserComparisons) != 1 {
		t.Fatalf("restored wrong fields: %+v %v", panel, err)
	}
	rows, err := s.store.List(ctx, ent.Name, ent, p)
	if err != nil || len(rows) != 1 || rows[0]["Tenant"] != "a" {
		t.Fatalf("unexpected rows %v %v", rows, err)
	}
	p.Filters = map[string]storage.FilterValue{"Tenant": {Value: "b", Exact: true}}
	if n, err := s.store.CountList(ctx, ent.Name, ent, p); err != nil || n != 0 {
		t.Fatalf("route or mandatory filter bypassed %d %v", n, err)
	}
}

func TestPersonalFiltersSQL(t *testing.T) {
	e := &metadata.Entity{Fields: []metadata.Field{{Name: "Title", Type: metadata.FieldTypeString}, {Name: "Stamp", Type: metadata.FieldTypeDate}, {Name: "Owner", RefEntity: "Staff"}}}
	for _, d := range []storage.Dialect{storage.PgDialect{}, storage.SQLiteDialect{}} {
		for _, c := range []storage.UserComparison{
			{Field: "Title", Op: "not_contains", Values: []string{"Авито%_!"}},
			{Field: "Stamp", Op: "co", Values: []string{"2026-01-01T10:01", "2026-01-02T10:00"}},
			{Field: "Owner", Op: "not_groups", Values: []string{uuid.NewString(), uuid.NewString()}},
		} {
			sql, args, err := c.SQL(d, e, 4)
			if err != nil || len(args) != len(c.Values) || strings.Contains(sql, c.Values[0]) || d.Name() == "postgres" && !strings.Contains(sql, "$4") {
				t.Fatalf("bind: %s %v", sql, err)
			}
		}
		for _, c := range []storage.UserComparison{
			{Field: "Unknown", Op: "eq", Values: []string{"1"}},
			{Field: "Title", Op: "lt", Values: []string{"1"}},
			{Field: "Stamp", Op: "co", Values: []string{"2026-01-01"}},
			{Field: "Owner", Op: "group", Values: []string{"bad"}},
		} {
			if _, _, err := c.SQL(d, e, 1); err == nil {
				t.Fatalf("accepted invalid comparison %+v", c)
			}
		}
	}
}
