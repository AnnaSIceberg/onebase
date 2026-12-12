package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ivantit66/onebase/internal/metadata"
)

func TestRESTCreateInstanceGuard(t *testing.T) {
	const key = "ui.block_interactive_create.catalog-test"
	const reason = "На этом экземпляре создание запрещено."
	block := &metadata.InteractiveCreateBlock{Setting: key, Message: reason, IncludeREST: true}
	catalog := &metadata.Entity{Name: "Товар", Kind: metadata.KindCatalog,
		InteractiveCreateBlock: block, Fields: []metadata.Field{{Name: "Наименование", Type: metadata.FieldTypeString}}}
	h, ctx := newAPITestHandler(t, []*metadata.Entity{catalog}, nil)
	if err := h.store.EnsureSettingsSchema(ctx); err != nil {
		t.Fatal(err)
	}
	for _, path := range []struct {
		name    string
		route   string
		param   string
		created int
		create  http.HandlerFunc
	}{
		{"v1", "/catalogs/Товар", "entity", http.StatusCreated, h.createObject(metadata.KindCatalog)},
		{"v2", "/api/v2/catalog/Товар", "name", http.StatusOK, h.createObjectV2(metadata.KindCatalog)},
	} {
		t.Run(path.name, func(t *testing.T) {
			for _, sample := range []struct {
				value string
				flag  bool
				want  int
			}{
				{"true", true, http.StatusForbidden}, {"invalid", true, http.StatusForbidden},
				{"false", true, path.created}, {"true", false, path.created},
			} {
				block.IncludeREST = sample.flag
				if err := h.store.SaveSetting(ctx, key, sample.value); err != nil {
					t.Fatal(err)
				}
				req := reqWithEntity(http.MethodPost, path.route, []byte(`{"Наименование":"Контроль"}`), map[string]string{path.param: "Товар"}, nil)
				result := httptest.NewRecorder()
				path.create.ServeHTTP(result, req)
				if result.Code != sample.want {
					t.Fatalf("setting=%q, include_rest=%t: status %d, want %d: %s", sample.value, sample.flag, result.Code, sample.want, result.Body)
				}
			}
		})
	}
}
