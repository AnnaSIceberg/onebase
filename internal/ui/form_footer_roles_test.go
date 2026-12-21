package ui

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestManagedFooterRoleAndDiscard(t *testing.T) {
	srv, ent := setupManagedEventsServer(t, "", nil, nil)
	actions := map[string]*metadata.FormAction{
		"ok":    {ExceptRoles: []string{"Operator"}},
		"close": {ExceptRoles: []string{"Operator"}, Discard: true},
	}
	ent.Forms[0].Actions = actions
	render := func(operator bool) string {
		u := &auth.User{ID: "test", Login: "admin", IsAdmin: true}
		if operator {
			u.Roles = []*auth.Role{{Name: "Other"}, {Name: "operator"}}
		}
		r := reqWithChi("GET", "/ui/catalog/"+ent.Name+"/new", nil, map[string]string{"entity": ent.Name, "kind": "catalog"})
		w := httptest.NewRecorder()
		srv.form(w, r.WithContext(auth.ContextWithUser(r.Context(), u)))
		if w.Code != 200 {
			t.Fatalf("form returned %d", w.Code)
		}
		return w.Body.String()
	}
	for _, excluded := range []bool{false, true, false} {
		body := render(excluded)
		for _, mode := range []string{"save", "discard"} {
			if strings.Contains(body, `data-ob-form-close="`+mode+`"`) == excluded {
				t.Fatalf("excluded=%t mode=%s", excluded, mode)
			}
		}
	}
	actions["close"].Discard = false
	if !strings.Contains(render(false), `data-ob-form-close=""`) {
		t.Fatal("ordinary close must keep its save choice")
	}
}
