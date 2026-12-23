package ui

import (
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
	"net/http/httptest"
	"testing"
)

func TestListQueryExcludeByRole(t *testing.T) {
	e := &metadata.Entity{Kind: metadata.KindCatalog, Name: "Source", Fields: []metadata.Field{
		{Name: "Title", Type: metadata.FieldTypeString}, {Name: "Phone", Type: metadata.FieldTypeString}, {Name: "Tenant", Type: metadata.FieldTypeString}},
		ListFilters: []string{"Title"}, ListQueryExclude: map[string][]string{"Cashier": {"phone"}}}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{e})
	for _, tenant := range []string{"a", "b"} {
		for _, number := range []string{"00000000001", "00000000002"} {
			if err := s.store.Upsert(ctx, e.Name, uuid.New(), map[string]any{"Title": "Public", "Phone": number, "Tenant": tenant}, e); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.cfg.PersonalFilters = true
	for _, restricted := range []bool{true, false} {
		u := &auth.User{ID: "first", Login: "first", Roles: []*auth.Role{{Name: "Reader", Permissions: auth.Permission{Catalogs: map[string][]string{"Source": {"read"}}}}}}
		if restricted {
			u.Roles = append(u.Roles, &auth.Role{Name: "CASHIER"})
		}
		req := httptest.NewRequest("GET", "/ui/catalog/source", nil)
		req = req.WithContext(auth.ContextWithUser(req.Context(), u))
		raw := `{"Phone":{"Field":"Phone","Op":"eq","Values":["00000000001"]}}`
		if err := s.store.SaveListUserSettings(ctx, personalKey(e), e.Name, personalOwner(req), raw); err != nil {
			t.Fatal(err)
		}
		for _, test := range []struct {
			kind, value string
			want        int
		}{
			{"saved", "", 1}, {"q", "Public", 2}, {"q", "00000000001", 1}, {"q", "00000000009", 0},
			{"f.Phone", "00000000001", 1}, {"f.Phone.eq", "00000000001", 1}, {"f.Phone.eq", "00000000009", 0},
		} {
			r := req.Clone(req.Context())
			r.URL.RawQuery = test.kind + "=" + test.value
			p := parseListParams(r, e, 50)
			p, err := s.rowFilterFor(r.Context(), e, "read", p)
			if err != nil {
				t.Fatal(err)
			}
			p.RowFilter = &storage.Predicate{Field: "Tenant", Op: "eq", Value: "a"}
			want := test.want
			if test.kind == "saved" {
				panel, err := s.personalPanelFor(r, e, &p)
				if err != nil || (len(panel.Selected) == 0) != restricted {
					t.Fatalf("saved panel %v err %v", panel, err)
				}
				if restricted {
					want = 2
				}
			} else if restricted && test.value != "Public" {
				want = 0
			}
			rows, err := s.store.List(r.Context(), e.Name, e, p)
			if err != nil || len(rows) != want {
				t.Fatalf("%v %v rows=%d want %d err=%v", restricted, test, len(rows), want, err)
			}
			n, err := s.store.CountList(r.Context(), e.Name, e, p)
			if err != nil || n != want {
				t.Fatalf("%v %v count=%d want %d err=%v", restricted, test, n, want, err)
			}
		}
	}
}
