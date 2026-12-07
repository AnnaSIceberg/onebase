package ui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestRecordImageRequiresSavedReadableRow(t *testing.T) {
	entity := ownerCatalog("Photos", metadata.Field{Name: "Picture", Type: metadata.FieldTypeImage})
	entity.RecordImages = &metadata.RecordImagePolicy{}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{entity})
	if err := s.store.EnsureBlobTable(ctx); err != nil {
		t.Fatal(err)
	}
	picture, err := s.store.PutBlob(ctx, "image/png", bytes.NewBufferString("private photo"), 1024,
		storage.BlobOwner{Kind: "catalog", Entity: entity.Name})
	if err != nil {
		t.Fatal(err)
	}
	reader := catalogUser(entity.Name, "read")
	editor := rowOwnerUser("manager", entity.Name, "read", "write")
	check := func(user *auth.User, want int) {
		t.Helper()
		w := serveBlob(t, s, picture.ID.String(), user)
		if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("HTTP %d, want %d, Cache-Control %q", w.Code, want, w.Header().Get("Cache-Control"))
		}
	}
	check(reader, http.StatusForbidden)
	check(editor, http.StatusForbidden)
	record := seedOwnerRow(t, ctx, s, entity, "manager", map[string]any{"Picture": picture.ID.String()})
	check(reader, http.StatusOK)
	check(editor, http.StatusOK)
	check(rowOwnerUser("other", entity.Name, "read", "write"), http.StatusForbidden)
	check(catalogUser(entity.Name, "write"), http.StatusForbidden)
	for _, strategy := range []string{"hide", "mask_all"} {
		masked := rowOwnerUser("manager", entity.Name, "read", "write")
		masked.Roles[0].Permissions.FieldAccess.Catalogs = map[string]auth.FieldPolicies{
			entity.Name: {"Picture": {Read: strategy}},
		}
		check(masked, http.StatusForbidden)
	}
	entity.Forms = []*metadata.FormModule{{
		Name: "Object", Kind: "object", EntityName: entity.Name,
		Handlers: map[metadata.FormEventType]string{"ПриЧтенииНаСервере": "ПроверкаДоступа"},
		ProgramAST: mustParse(t, `
Процедура ПроверкаДоступа()
	ВызватьИсключение("Нет доступа к карточке");
КонецПроцедуры
`),
	}}
	check(reader, http.StatusForbidden)
	entity.Forms = nil
	if err := s.store.Upsert(ctx, entity.Name, record, map[string]any{"Owner": "manager", "Picture": ""}, entity); err != nil {
		t.Fatal(err)
	}
	check(reader, http.StatusForbidden)
	check(editor, http.StatusForbidden)
}

func TestLegacyRecordImageFollowsRecordAndFallback(t *testing.T) {
	entity := ownerCatalog("Photos",
		metadata.Field{Name: "Picture", Type: metadata.FieldTypeImage},
		metadata.Field{Name: "OldPath", Type: metadata.FieldTypeString},
	)
	const env = "ONEBASE_TEST_LEGACY_PHOTOS"
	entity.RecordImages = &metadata.RecordImagePolicy{Legacy: &metadata.LegacyRecordImage{
		ImageField: "Picture", PathField: "OldPath", DirectoryEnv: env,
	}}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{entity})
	dir := t.TempDir()
	t.Setenv(env, dir)
	body := []byte("\x89PNG\r\n\x1a\nlegacy photo")
	filename := "Учебное фото.png"
	if err := os.WriteFile(filepath.Join(dir, filename), body, 0600); err != nil {
		t.Fatal(err)
	}
	id := seedOwnerRow(t, ctx, s, entity, "manager", map[string]any{"OldPath": filename})
	router := chi.NewRouter()
	s.Mount(router)
	request := func(path string, user *auth.User) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req.WithContext(auth.ContextWithUser(req.Context(), user)))
		return rec
	}
	url := legacyRecordImageURL(entity, "Picture", id.String(), map[string]string{"OldPath": filename})
	if url == "" || strings.Contains(url, filename) {
		t.Fatalf("unexpected fallback URL %q", url)
	}
	manager := rowOwnerUser("manager", entity.Name, "read", "write")
	w := request(url, manager)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), body) {
		t.Fatalf("HTTP %d, legacy body %q", w.Code, w.Body.Bytes())
	}
	if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("unexpected headers %v", w.Header())
	}
	if w := request(url, rowOwnerUser("other", entity.Name, "read", "write")); w.Code != http.StatusForbidden {
		t.Fatalf("foreign record HTTP %d", w.Code)
	}
	for _, field := range []string{"Picture", "OldPath"} {
		masked := rowOwnerUser("manager", entity.Name, "read", "write")
		masked.Roles[0].Permissions.FieldAccess.Catalogs = map[string]auth.FieldPolicies{
			entity.Name: {field: {Read: "hide"}},
		}
		if w := request(url, masked); w.Code != http.StatusForbidden {
			t.Fatalf("hidden %s returned HTTP %d", field, w.Code)
		}
	}
	if err := s.store.Upsert(ctx, entity.Name, id, map[string]any{
		"Owner": "manager", "OldPath": filename, "Picture": "11111111-1111-4111-8111-111111111111",
	}, entity); err != nil {
		t.Fatal(err)
	}
	if w := request(url, manager); w.Code != http.StatusNotFound {
		t.Fatalf("fallback served with a new image, HTTP %d", w.Code)
	}
	if err := s.store.Upsert(ctx, entity.Name, id, map[string]any{
		"Owner": "manager", "OldPath": "../outside.png", "Picture": "",
	}, entity); err != nil {
		t.Fatal(err)
	}
	if w := request(url, manager); w.Code != http.StatusNotFound {
		t.Fatalf("invalid archived path HTTP %d", w.Code)
	}
	if err := s.store.Upsert(ctx, entity.Name, id, map[string]any{
		"Owner": "manager", "OldPath": filename, "Picture": "",
	}, entity); err != nil {
		t.Fatal(err)
	}
	if w := request(url, manager); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), body) {
		t.Fatalf("fallback was not restored after clear, HTTP %d", w.Code)
	}
}
