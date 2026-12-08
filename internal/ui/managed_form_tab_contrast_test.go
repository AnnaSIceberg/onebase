package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestManagedFormTabContrastThroughHTTP(t *testing.T) {
	pages := &metadata.FormElement{
		Kind: metadata.FormElementPages, Name: "Pages",
		Children: []*metadata.FormElement{
			{Kind: metadata.FormElementPage, Name: "Main", TitleColor: "#e65100"},
			{Kind: metadata.FormElementPage, Name: "Other", TitleBold: true},
		},
	}
	form := layoutTestEntity(pages)
	auto := &metadata.Entity{Name: "AutoProbe", Kind: metadata.KindCatalog,
		Fields: []metadata.Field{{Name: "Наименование", Type: metadata.FieldTypeString}}}
	s, _ := newSubmitTestServer(t, []*metadata.Entity{form, auto})
	s.cfg.FormTabContrast = true
	s.cfg.FormTabContrastExceptRoles = []string{"ОператорКЦ"}
	router := chi.NewRouter()
	s.Mount(router)

	for _, test := range []struct {
		name, entity    string
		roles           []string
		admin, contrast bool
	}{
		{"manager", form.Name, []string{"МенеджерНаправления"}, false, true},
		{"operator", form.Name, []string{"ОператорКЦ"}, false, false},
		{"operator and manager", form.Name, []string{"МенеджерНаправления", "ОператорКЦ"}, false, false},
		{"operator and administrator", form.Name, []string{"ОператорКЦ"}, true, false},
		{"messenger", form.Name, []string{"ОператорМессенджера"}, false, true},
		{"administrator", form.Name, nil, true, true},
		{"auto-generated form", auto.Name, []string{"МенеджерНаправления"}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			user := &auth.User{ID: "tab-user", Login: "tab-user", IsAdmin: test.admin}
			for _, name := range test.roles {
				user.Roles = append(user.Roles, &auth.Role{Name: name, Permissions: auth.Permission{
					Catalogs: map[string][]string{test.entity: {"read", "write"}},
				}})
			}
			r := httptest.NewRequest(http.MethodGet, "/ui/catalog/"+test.entity+"/new", nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r.WithContext(auth.ContextWithUser(r.Context(), user)))
			if w.Code != http.StatusOK {
				t.Fatalf("GET %d %.150s", w.Code, w.Body.String())
			}
			body := w.Body.String()
			if got := strings.Contains(body, "--ob-form-tab-active-bg"); got != test.contrast {
				t.Fatalf("contrast rules=%t, want %t", got, test.contrast)
			}
			if test.entity == form.Name && !strings.Contains(body, "--ob-tab-color:#e65100;") {
				t.Fatal("managed form lost its local title style")
			}
		})
	}
}
