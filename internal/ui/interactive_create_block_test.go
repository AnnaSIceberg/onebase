package ui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestInteractiveCreateBlockSettingHTTP(t *testing.T) {
	const setting = "ui.block_interactive_create.example"
	const message = "Создание в этой базе отключено"
	path := filepath.Join(t.TempDir(), "ВидыРабот.yaml")
	if err := os.WriteFile(path, []byte(`name: ВидыРабот
interactive_create_block:
  setting: ui.block_interactive_create.example
  message: Создание в этой базе отключено
fields:
  - {name: Наименование, type: string}
  - {name: НеИспользуется, type: bool, default: true}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	ent, err := metadata.LoadFile(path, metadata.KindCatalog)
	if err != nil {
		t.Fatal(err)
	}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{ent})
	if err := s.store.EnsureSettingsSchema(ctx); err != nil {
		t.Fatal(err)
	}
	user := &auth.User{Login: "manager", Roles: []*auth.Role{{Permissions: auth.Permission{
		Catalogs: map[string][]string{ent.Name: {"read", "write", "create"}},
	}}}}
	readOnly := &auth.User{Login: "reader", Roles: []*auth.Role{{Permissions: auth.Permission{
		Catalogs: map[string][]string{ent.Name: {"read"}},
	}}}}
	router := chi.NewRouter()
	s.Mount(router)
	base := "/ui/catalog/" + ent.Name
	request := func(user *auth.User, method, path string, body url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body.Encode()))
		if body != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req.WithContext(auth.ContextWithUser(ctx, user)))
		return rec
	}
	getNew := func(user *auth.User, want int) string {
		t.Helper()
		rec := request(user, http.MethodGet, base+"/new", nil)
		if rec.Code != want {
			t.Fatalf("GET /new: status %d, want %d", rec.Code, want)
		}
		return rec.Body.String()
	}
	set := func(value string) {
		t.Helper()
		if err := s.store.SaveSetting(ctx, setting, value); err != nil {
			t.Fatal(err)
		}
	}

	getNew(user, http.StatusOK)
	getNew(readOnly, http.StatusForbidden)
	set("false")
	getNew(user, http.StatusOK)
	set("true")
	if body := getNew(user, http.StatusForbidden); !strings.Contains(body, message) {
		t.Fatal("configured refusal was not shown")
	}
	getNew(readOnly, http.StatusForbidden)
	rec := request(user, http.MethodPost, base+"/new", url.Values{"Наименование": {"Старая открытая форма"}})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), message) {
		t.Fatalf("POST with prior form: status %d", rec.Code)
	}
	items, err := s.store.List(ctx, ent.Name, ent, storage.ListParams{})
	if err != nil || len(items) != 0 {
		t.Fatalf("blocked submit wrote rows: %v, %v", items, err)
	}
	set("incorrect")
	getNew(user, http.StatusForbidden)
	set("false")
	getNew(user, http.StatusOK)
}
