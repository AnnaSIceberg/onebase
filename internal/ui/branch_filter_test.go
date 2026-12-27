package ui

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestPersonalBranchChoices(t *testing.T) {
	branch := &metadata.Entity{Name: "Branch", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Наименование", Type: metadata.FieldTypeString},
		{Name: "Visible", Type: metadata.FieldTypeBool},
		{Name: "Hidden", Type: metadata.FieldTypeBool},
	}}
	doc := &metadata.Entity{Name: "Source", Kind: metadata.KindCatalog, Fields: []metadata.Field{{Name: "Dept", Type: metadata.FieldType("reference:Branch"), RefEntity: "Branch"}}}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{branch, doc})
	s.cfg.PersonalFilters = true
	router := chi.NewRouter()
	router.Get("/ui/_personal/{entity}", s.personalChoices)
	for i := range 4 {
		if err := s.store.Upsert(ctx, branch.Name, uuid.New(), map[string]any{"Наименование": string(rune('A' + i)), "Visible": i&1 != 0, "Hidden": i&2 != 0}, branch); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		scope map[string]bool
		want  int
	}{
		{nil, 4}, {map[string]bool{"Visible": true}, 2}, {map[string]bool{"Hidden": false}, 2}, {map[string]bool{"Hidden": false, "Visible": true}, 1},
	} {
		branch.PersonalFilterChoices = tc.scope
		req := httptest.NewRequest("GET", "/ui/_personal/source?field=Dept", nil)
		req = req.WithContext(auth.ContextWithUser(req.Context(), &auth.User{ID: "first", Login: "first", IsAdmin: true}))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var items [][2]string
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &items) != nil || len(items) != tc.want {
			t.Fatalf("scope %v: got %d %s", tc.scope, rec.Code, rec.Body.String())
		}
	}
}
